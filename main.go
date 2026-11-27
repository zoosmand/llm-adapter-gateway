package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
)

type contextKey uint8

const (
	requestContextKey contextKey = iota
	responseProtectionContextKey
)

func healthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	json.NewEncoder(w).Encode(map[string]string{
		"service": "llm-adapter-gateway",
		"status":  "ok",
	})
}

func newReverseProxy(
	upstream *url.URL,
	normalizationMode NormalizationMode,
) *httputil.ReverseProxy {
	transport := http.DefaultTransport.(*http.Transport).Clone()

	transport.DisableCompression = true

	return &httputil.ReverseProxy{
		Transport: &protectiveTransport{
			next: transport,
		},

		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(upstream)
		},

		ModifyResponse: func(resp *http.Response) error {
			return modifyResponse(resp, normalizationMode)
		},
	}
}

func newGatewayHandler(
	upstream *url.URL,
	normalizationMode NormalizationMode,
) http.Handler {
	proxy := newReverseProxy(
		upstream,
		normalizationMode,
	)

	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", healthHandler)
	mux.Handle("/v1/", inspectRequest(proxy))

	return mux
}

func main() {
	normalizationMode, err := parseNormalizationMode(
		os.Getenv("NORMALIZATION_MODE"),
	)

	if err != nil {
		log.Fatal(err)
	}

	upstream, err := url.Parse("http://172.18.10.6:8080")

	if err != nil {
		log.Fatal(err)
	}

	handler := newGatewayHandler(
		upstream,
		normalizationMode,
	)

	addr := "172.18.10.6:8081"

	log.Printf("Starting llm-adapter-gateway on %s", addr)
	log.Printf("Upstream: %s", upstream)
	log.Printf("Normalization mode: %s", normalizationMode)

	log.Fatal(http.ListenAndServe(addr, handler))
}

func modifyResponse(
	resp *http.Response,
	normalizationMode NormalizationMode,
) error {
	if resp == nil {
		return fmt.Errorf("HTTP response is nil")
	}

	if reason := getResponseProtection(resp); reason != "" {
		log.Printf(
			"Response normalization skipped: %s",
			reason,
		)

		return nil
	}

	if resp.Request == nil {
		log.Printf(
			"Response normalization skipped: associated HTTP request is nil",
		)

		return nil
	}

	ctx := resp.Request.Context()

	if resp == nil {
		return fmt.Errorf("HTTP response is nil")
	}

	if resp.Request == nil || resp.Request.URL == nil {
		return nil
	}

	request, ok := ctx.Value(requestContextKey).(*ChatCompletionRequest)

	if ok && request != nil {
		log.Printf(
			"Request: model=%s tools=%d tool_choice=%s stream=%t",
			request.Model,
			len(request.Tools),
			request.ToolChoice,
			request.Stream,
		)

		for _, tool := range request.Tools {
			log.Printf(
				"Available tool: type=%s name=%s",
				tool.Type,
				tool.Function.Name,
			)
		}
	}

	log.Printf(
		"Upstream response: method=%s path=%s status=%d content-type=%s",
		resp.Request.Method,
		resp.Request.URL.Path,
		resp.StatusCode,
		resp.Header.Get("Content-Type"),
	)

	// Process chat completions only.
	if resp.Request.URL.Path != "/v1/chat/completions" {
		return nil
	}

	if resp.StatusCode != http.StatusOK {
		return nil
	}

	// Process JSON responses only.
	mediaType, _, err := mime.ParseMediaType(
		resp.Header.Get("Content-Type"),
	)

	if err != nil || mediaType != "application/json" {
		return nil
	}

	// Skip explicitly compressed responses.
	if resp.Uncompressed {
		log.Printf(
			"Response normalization skipped: upstream response automatically decompressed",
		)

		return nil
	}

	if resp.Header.Get("Content-Encoding") != "" {
		log.Printf(
			"Response normalization skipped: Content-Encoding=%q",
			resp.Header.Get("Content-Encoding"),
		)

		return nil
	}

	if err := validateNormalizationPolicy(
		normalizationMode,
		request,
	); err != nil {
		log.Printf("Normalization policy rejected: %v", err)
		return nil
	}

	// Read the original response body.
	body, err := io.ReadAll(resp.Body)

	if err != nil {
		// ReverseProxy closes the original body on callback failure.
		return err
	}

	resp.Body.Close()

	resp.Body = io.NopCloser(bytes.NewReader(body))

	if err := validateHTTPTransformationEligibility(resp); err != nil {
		log.Printf(
			"HTTP transformation eligibility rejected: %v",
			err,
		)
		return nil
	}

	if err := validateUniqueObjectKeys(body); err != nil {
		log.Printf("Response JSON integrity check failed: %v", err)
		return nil
	}

	if err := validateRawResponse(body); err != nil {
		log.Printf(
			"Response validation failed: %v",
			err,
		)
		return nil
	}

	// Inspect the response body.
	var completion ChatCompletion
	calls := make(map[int]ToolCall)

	if err := json.Unmarshal(body, &completion); err != nil {
		log.Printf("Cannot decode completion: %v", err)
	} else {
		log.Printf(
			"Completion: id=%s model=%s choices=%d",
			completion.ID,
			completion.Model,
			len(completion.Choices),
		)

		for position, choice := range completion.Choices {
			log.Printf(
				"Choice: index=%d role=%s finish_reason=%s tool_calls=%d",
				choice.Index,
				choice.Message.Role,
				choice.FinishReason,
				len(choice.Message.ToolCalls),
			)

			if err := validateChoiceEligibility(choice); err != nil {
				log.Printf("Choice %d skipped: %v", choice.Index, err)
				continue
			}

			extracted, ok := extractMarkdownJSON(*choice.Message.Content)
			if !ok {
				continue
			}

			log.Printf("Extracted JSON: %s", extracted)

			candidate, err := parseToolCall(extracted)
			if err != nil {
				log.Printf("Cannot parse tool call: %v", err)
				continue
			}

			log.Printf(
				"Tool call candidate: name=%s arguments=%s",
				candidate.Name,
				candidate.Arguments,
			)

			if err := validateCandidate(candidate, request); err != nil {
				log.Printf("Tool call rejected: %v", err)
				continue
			}

			call, err := buildNativeToolCall(*candidate)

			if err != nil {
				log.Printf(
					"Cannot construct native tool call for choice [%d]: %v",
					position,
					err,
				)

				return nil
			}

			calls[position] = call

			log.Printf("Tool call validation passed: %s", candidate.Name)
		}
	}

	if len(calls) == 0 {
		return nil
	}

	if err := validateTransformationCallIDs(
		completion,
		calls,
	); err != nil {
		log.Printf(
			"Transformation plan rejected: %v",
			err,
		)

		return nil
	}

	log.Printf(
		"Transformation plan prepared: %d of %d choices",
		len(calls),
		len(completion.Choices),
	)

	transformed, err := transformRawResponse(body, calls)

	if err != nil {
		log.Printf(
			"Response reconstruction failed: %v",
			err,
		)

		return nil
	}

	log.Printf(
		"Response reconstructed: original=%d bytes transformed=%d bytes",
		len(body),
		len(transformed),
	)

	if err := validateUniqueObjectKeys(transformed); err != nil {
		log.Printf(
			"Transformed response JSON integrity check failed: %v",
			err,
		)

		return nil
	}

	if err := validateRawResponse(transformed); err != nil {
		log.Printf(
			"Transformed response validation failed: %v",
			err,
		)

		return nil
	}

	log.Printf("Transformed response validation passed")

	commitTransformedResponse(resp, transformed)

	log.Printf(
		"HTTP response transformation committed: original=%d bytes transformed=%d bytes",
		len(body),
		len(transformed),
	)

	return nil
}
