package main

import (
	"encoding/json"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"bytes"
	"io"
	"mime"
)

type contextKey uint8

const requestContextKey contextKey = iota

func healthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	json.NewEncoder(w).Encode(map[string]string{
		"service": "llm-adapter-gateway",
		"status":  "ok",
	})
}

func main() {
	upstream, err := url.Parse("http://172.18.10.6:8080")
	if err != nil {
		log.Fatal(err)
	}

	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(upstream)

			// ctx := context.WithValue(
			// 	r.Out.Context(),
			// 	requestContextKey,
			// 	"Hello from the gateway!",
			// )

			// r.Out = r.Out.WithContext(ctx)
		},	
		ModifyResponse: modifyResponse,
	}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", healthHandler)
	// mux.Handle("/v1/", proxy)
	mux.Handle("/v1/", inspectRequest(proxy))
	
	addr := "172.18.10.6:8081"

	log.Printf("Starting llm-adapter-gateway on %s", addr)
	log.Printf("Upstream: %s", upstream)

	log.Fatal(http.ListenAndServe(addr, mux))
}

func modifyResponse(resp *http.Response) error {
	ctx := resp.Request.Context()

	request, ok := ctx.Value(requestContextKey).
		(*ChatCompletionRequest)

	if ok {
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
	if resp.Header.Get("Content-Encoding") != "" {
		return nil
	}

	// Read the original response body.
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()

	if err != nil {
		return err
	}

	// Inspect the response body.
	var completion ChatCompletion

	if err := json.Unmarshal(body, &completion); err != nil {
		log.Printf("Cannot decode completion: %v", err)
	} else {
		log.Printf(
			"Completion: id=%s model=%s choices=%d",
			completion.ID,
			completion.Model,
			len(completion.Choices),
		)

		for _, choice := range completion.Choices {
			log.Printf(
				"Choice: index=%d role=%s finish_reason=%s tool_calls=%d",
				choice.Index,
				choice.Message.Role,
				choice.FinishReason,
				len(choice.Message.ToolCalls),
			)

			if choice.Message.Content != nil {
				extracted, ok := extractMarkdownJSON(
					*choice.Message.Content,
				)

				if ok {
					log.Printf("Extracted JSON: %s", extracted)

					candidate, err := parseToolCall(extracted)

					if err != nil {
						log.Printf("Cannot parse tool call: %v", err)
					} else {
						log.Printf(
							"Tool call candidate: name=%s arguments=%s",
							candidate.Name,
							candidate.Arguments,
						)
					}

					// if err := validateToolCall(candidate, request); err != nil {
					// 	log.Printf("Tool call rejected: %v", err)
					// } else {
					// 	log.Printf("Tool name validated: %s", candidate.Name)

					// 	if err := validateToolChoice(candidate, request); err != nil {
					// 		log.Printf("Tool choice rejected: %v", err)
					// 	} else {
					// 		log.Printf("Tool choice validated: %s", candidate.Name)
					// 	}
					// }
					// switch {
					// case validateToolCall(candidate, request) != nil:
					// 	log.Printf("Tool name rejected")

					// case validateToolChoice(candidate, request) != nil:
					// 	log.Printf("Tool choice rejected")

					// case validateToolArguments(candidate) != nil:
					// 	log.Printf("Tool arguments rejected")

					// default:
					// 	log.Printf("Tool call validation passed: %s", candidate.Name)
					// }
					
					if err := validateCandidate(candidate, request); err != nil {
						log.Printf("Tool call rejected: %v", err)
					} else {
						log.Printf("Tool call validation passed: %s", candidate.Name)

						if err := validateToolSchema(candidate, request); err != nil {
							log.Printf("Schema inspection failed: %v", err)
						}
					}

				}
			}		
		}
	}

	// Restore the response body.
	resp.Body = io.NopCloser(bytes.NewReader(body))

	return nil
}