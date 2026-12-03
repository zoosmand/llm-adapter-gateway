package main

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

type roundTripperFunc func(
	*http.Request,
) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(
	request *http.Request,
) (*http.Response, error) {
	return f(request)
}

var _ http.RoundTripper = roundTripperFunc(nil)

type failingCloseBody struct {
	trackedRequestBody
	closeErr error
}

func (b *failingCloseBody) Close() error {
	b.closeCalls++

	return b.closeErr
}

var _ io.ReadCloser = (*failingCloseBody)(nil)

type failingReader struct {
	reader       io.Reader
	readErr      error
	failWithData bool
}

func (r *failingReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)

	if r.failWithData && n > 0 {
		return n, r.readErr
	}

	if err == io.EOF {
		return n, r.readErr
	}

	return n, err
}

var _ io.Reader = (*failingReader)(nil)

func TestTransportAutomaticDecompression(t *testing.T) {
	const originalBody = `{"message":"Hello, my friend."}`

	upstreamServer := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			t.Logf(
				"Upstream request Accept-Encoding: %q",
				r.Header.Get("Accept-Encoding"),
			)

			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			w.Header().Set(
				"Content-Encoding",
				"gzip",
			)

			writer := gzip.NewWriter(w)

			if _, err := io.WriteString(
				writer,
				originalBody,
			); err != nil {
				t.Errorf(
					"cannot write compressed body: %v",
					err,
				)
			}

			if err := writer.Close(); err != nil {
				t.Errorf(
					"cannot close gzip writer: %v",
					err,
				)
			}
		}),
	)

	defer upstreamServer.Close()

	client := upstreamServer.Client()
	client.Timeout = 5 * time.Second

	response, err := client.Get(upstreamServer.URL)

	if err != nil {
		t.Fatalf("HTTP request failed: %v", err)
	}

	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)

	if err != nil {
		t.Fatalf("cannot read response: %v", err)
	}

	// Observe the resulting HTTP representation.

	t.Logf("Response status: %d", response.StatusCode)

	t.Logf(
		"Content-Encoding: %q",
		response.Header.Get("Content-Encoding"),
	)

	t.Logf(
		"Content-Length header: %q",
		response.Header.Get("Content-Length"),
	)

	t.Logf(
		"ContentLength field: %d",
		response.ContentLength,
	)

	t.Logf(
		"Uncompressed: %t",
		response.Uncompressed,
	)

	t.Logf("Response body: %s", body)

	// Verify automatic decompression.

	if response.StatusCode != http.StatusOK {
		t.Errorf(
			"unexpected status: %d",
			response.StatusCode,
		)
	}

	if !response.Uncompressed {
		t.Error("expected automatic decompression")
	}

	if response.Header.Get("Content-Encoding") != "" {
		t.Error("expected Content-Encoding removal")
	}

	if response.Header.Get("Content-Length") != "" {
		t.Error("expected Content-Length removal")
	}

	if response.ContentLength != -1 {
		t.Errorf(
			"expected unknown content length, got %d",
			response.ContentLength,
		)
	}

	if string(body) != originalBody {
		t.Errorf(
			"body: want %q, got %q",
			originalBody,
			body,
		)
	}
}

func TestModifyResponseAutomaticallyDecompressed(
	t *testing.T,
) {
	upstreamServer := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			if r.Header.Get("Accept-Encoding") != "gzip" {
				t.Error("expected automatic gzip negotiation")
			}

			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			w.Header().Set(
				"Content-Encoding",
				"gzip",
			)

			w.Header().Set(
				"ETag",
				`"original-representation"`,
			)

			writer := gzip.NewWriter(w)

			if _, err := io.WriteString(
				writer,
				gatewayTestUpstreamBody,
			); err != nil {
				t.Errorf(
					"cannot write compressed body: %v",
					err,
				)
			}

			if err := writer.Close(); err != nil {
				t.Errorf(
					"cannot finalize gzip body: %v",
					err,
				)
			}
		}),
	)

	defer upstreamServer.Close()

	var completion ChatCompletionRequest

	if err := json.Unmarshal(
		[]byte(gatewayTestRequestBody),
		&completion,
	); err != nil {
		t.Fatal(err)
	}

	request, err := http.NewRequest(
		http.MethodPost,
		upstreamServer.URL+"/v1/chat/completions",
		strings.NewReader(gatewayTestRequestBody),
	)

	if err != nil {
		t.Fatal(err)
	}

	request.Header.Set(
		"Content-Type",
		"application/json",
	)

	ctx := context.WithValue(
		request.Context(),
		requestContextKey,
		&completion,
	)

	request = request.WithContext(ctx)

	client := upstreamServer.Client()
	client.Timeout = 5 * time.Second

	response, err := client.Do(request)

	if err != nil {
		t.Fatal(err)
	}

	defer response.Body.Close()

	// Verify experimental preconditions.

	if response.StatusCode != http.StatusOK {
		t.Fatal("expected successful upstream response")
	}

	if !response.Uncompressed {
		t.Fatal("expected automatic decompression")
	}

	if response.Header.Get("Content-Encoding") != "" {
		t.Fatal("expected Content-Encoding removal")
	}

	if response.ContentLength != -1 {
		t.Fatal("expected unknown content length")
	}

	// Capture the original response state.

	original := *response
	originalHeaders := response.Header.Clone()
	originalRequestHeaders := response.Request.Header.Clone()

	// Invoke our normalization engine.

	if err := modifyResponse(
		response,
		NormalizationCompatibility,
	); err != nil {
		t.Fatalf("modifyResponse failed: %v", err)
	}

	// Verify response identity and metadata preservation.

	if response.Body != original.Body {
		t.Error("response body object was replaced")
	}

	if response.Request != original.Request {
		t.Error("associated request was replaced")
	}

	if !reflect.DeepEqual(
		response.Header,
		originalHeaders,
	) {
		t.Error("response headers changed")
	}

	if !reflect.DeepEqual(
		response.Request.Header,
		originalRequestHeaders,
	) {
		t.Error("request headers changed")
	}

	if response.ContentLength != original.ContentLength {
		t.Error("response ContentLength changed")
	}

	if response.StatusCode != original.StatusCode {
		t.Error("response status code changed")
	}

	if response.Status != original.Status {
		t.Error("response status changed")
	}

	if response.Uncompressed != original.Uncompressed {
		t.Error("Uncompressed field changed")
	}

	if !reflect.DeepEqual(
		response.TransferEncoding,
		original.TransferEncoding,
	) {
		t.Error("TransferEncoding changed")
	}

	// Verify that the original body is still readable.

	body, err := io.ReadAll(response.Body)

	if err != nil {
		t.Fatalf("cannot read preserved body: %v", err)
	}

	if string(body) != gatewayTestUpstreamBody {
		t.Error("automatically decompressed body changed")
	}
}

func TestReverseProxyConnectionNominatedHeaders(
	t *testing.T,
) {
	upstreamServer := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			t.Logf(
				"Upstream request Cache-Control: %q",
				r.Header.Get("Cache-Control"),
			)

			t.Logf(
				"Upstream request Connection: %q",
				r.Header.Get("Connection"),
			)

			if r.Header.Get("Cache-Control") != "" {
				t.Error("expected nominated header removal")
			}

			if r.Header.Get("Connection") != "" {
				t.Error("expected Connection header removal")
			}

			if r.Header.Get("X-End-To-End") != "preserve-me" {
				t.Error("unrelated request header changed")
			}

			w.Header().Set(
				"Connection",
				"Cache-Control",
			)

			w.Header().Set(
				"Cache-Control",
				"no-transform",
			)

			w.Header().Set(
				"X-End-To-End",
				"preserve-me",
			)

			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			if _, err := io.WriteString(
				w,
				`{"message":"original response"}`,
			); err != nil {
				t.Errorf(
					"cannot write response: %v",
					err,
				)
			}
		}),
	)

	defer upstreamServer.Close()

	upstreamURL, err := url.Parse(upstreamServer.URL)

	if err != nil {
		t.Fatal(err)
	}

	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			t.Logf(
				"Rewrite In Cache-Control: %q",
				r.In.Header.Get("Cache-Control"),
			)

			t.Logf(
				"Rewrite Out Cache-Control: %q",
				r.Out.Header.Get("Cache-Control"),
			)

			if r.In.Header.Get("Cache-Control") !=
				"no-transform" {
				t.Error("original request header was lost")
			}

			if r.Out.Header.Get("Cache-Control") != "" {
				t.Error("expected outbound header removal")
			}

			r.SetURL(upstreamURL)
		},

		ModifyResponse: func(resp *http.Response) error {
			t.Logf(
				"ModifyResponse request Cache-Control: %q",
				resp.Request.Header.Get("Cache-Control"),
			)

			t.Logf(
				"ModifyResponse response Cache-Control: %q",
				resp.Header.Get("Cache-Control"),
			)

			t.Logf(
				"ModifyResponse response Connection: %q",
				resp.Header.Get("Connection"),
			)

			if resp.Request.Header.Get("Cache-Control") != "" {
				t.Error("expected outbound request header removal")
			}

			if resp.Header.Get("Cache-Control") != "" {
				t.Error("expected nominated response header removal")
			}

			if resp.Header.Get("Connection") != "" {
				t.Error("expected response Connection removal")
			}

			if resp.Header.Get("X-End-To-End") != "preserve-me" {
				t.Error("unrelated response header changed")
			}

			return nil
		},
	}

	proxyServer := httptest.NewServer(proxy)

	defer proxyServer.Close()

	request, err := http.NewRequest(
		http.MethodGet,
		proxyServer.URL,
		nil,
	)

	if err != nil {
		t.Fatal(err)
	}

	request.Header.Set(
		"Connection",
		"Cache-Control",
	)

	request.Header.Set(
		"Cache-Control",
		"no-transform",
	)

	request.Header.Set(
		"X-End-To-End",
		"preserve-me",
	)

	client := proxyServer.Client()

	client.Timeout = 5 * time.Second

	response, err := client.Do(request)

	if err != nil {
		t.Fatal(err)
	}

	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)

	if err != nil {
		t.Fatal(err)
	}

	if response.StatusCode != http.StatusOK {
		t.Errorf(
			"unexpected status: %d",
			response.StatusCode,
		)
	}

	if response.Header.Get("Cache-Control") != "" {
		t.Error("unexpected downstream Cache-Control")
	}

	if response.Header.Get("Connection") != "" {
		t.Error("unexpected downstream Connection")
	}

	if response.Header.Get("X-End-To-End") != "preserve-me" {
		t.Error("downstream metadata changed")
	}

	if string(body) != `{"message":"original response"}` {
		t.Error("response body changed")
	}
}

func TestAttachResponseProtection(t *testing.T) {
	const protectionReason = "original response Cache-Control prohibits transformation"

	tests := []struct {
		name           string
		associated     bool
		fallback       bool
		reason         string
		wantProtection bool
	}{
		{
			name:           "Existing_associated_request",
			associated:     true,
			fallback:       true,
			reason:         protectionReason,
			wantProtection: true,
		},
		{
			name:           "Associated_request_only",
			associated:     true,
			reason:         protectionReason,
			wantProtection: true,
		},
		{
			name:           "Fallback_request",
			fallback:       true,
			reason:         protectionReason,
			wantProtection: true,
		},
		{
			name:   "Missing_both_requests",
			reason: protectionReason,
		},
		{
			name:       "Empty_protection_reason",
			associated: true,
			fallback:   true,
		},
		{
			name:     "Empty_reason_without_associated_request",
			fallback: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			completion := &ChatCompletionRequest{
				Model: "qwen",
			}

			newRequest := func(source string) *http.Request {
				request := httptest.NewRequest(
					http.MethodPost,
					"/v1/chat/completions",
					nil,
				)

				request.Header.Set("X-Request-Source", source)

				ctx := context.WithValue(
					request.Context(),
					requestContextKey,
					completion,
				)

				return request.WithContext(ctx)
			}

			var associatedRequest *http.Request
			var fallbackRequest *http.Request

			if tt.associated {
				associatedRequest = newRequest("associated")
			}

			if tt.fallback {
				fallbackRequest = newRequest("fallback")
			}

			response := &http.Response{
				StatusCode: http.StatusOK,
				Request:    associatedRequest,
			}

			originalRequest := response.Request

			selectedRequest := associatedRequest

			if selectedRequest == nil {
				selectedRequest = fallbackRequest
			}

			var originalContext context.Context
			var originalHeaders http.Header

			if selectedRequest != nil {
				originalContext = selectedRequest.Context()
				originalHeaders = selectedRequest.Header.Clone()
			}

			attachResponseProtection(
				response,
				fallbackRequest,
				tt.reason,
			)

			if !tt.wantProtection {
				if response.Request != originalRequest {
					t.Error("associated request changed")
				}

				if reason := getResponseProtection(response); reason != "" {
					t.Errorf(
						"unexpected protection reason: %q",
						reason,
					)
				}

				return
			}

			if response.Request == nil {
				t.Fatal("associated request is missing")
			}

			if response.Request == selectedRequest {
				t.Error("expected a derived request")
			}

			if reason := getResponseProtection(response); reason != tt.reason {
				t.Errorf(
					"want protection %q, got %q",
					tt.reason,
					reason,
				)
			}

			if selectedRequest.Context() != originalContext {
				t.Error("original request context changed")
			}

			if selectedRequest.Context().
				Value(responseProtectionContextKey) != nil {

				t.Error("original context contains protection value")
			}

			retainedCompletion, ok := response.Request.Context().
				Value(requestContextKey).(*ChatCompletionRequest)

			if !ok || retainedCompletion != completion {
				t.Error("normalization context was lost or replaced")
			}

			if !reflect.DeepEqual(
				response.Request.Header,
				originalHeaders,
			) {
				t.Error("derived request headers changed")
			}

			if !reflect.DeepEqual(
				selectedRequest.Header,
				originalHeaders,
			) {
				t.Error("original request headers changed")
			}

			if response.Request.Method != selectedRequest.Method {
				t.Error("request method changed")
			}

			if response.Request.URL != selectedRequest.URL {
				t.Error("request URL pointer changed")
			}

			if response.Request.Body != selectedRequest.Body {
				t.Error("request body changed")
			}

			if fallbackRequest != nil &&
				fallbackRequest.Context().
					Value(responseProtectionContextKey) != nil {

				t.Error("fallback request context was modified")
			}
		})
	}
}

func TestGetResponseProtection(t *testing.T) {
	const protectionReason = "transformation prohibited"

	tests := []struct {
		name        string
		nilResponse bool
		nilRequest  bool
		attachValue bool
		value       any
		wantReason  string
	}{
		{
			name:        "Nil_response",
			nilResponse: true,
		},
		{
			name:       "Nil_request",
			nilRequest: true,
		},
		{
			name: "Missing_context_value",
		},
		{
			name:        "Empty_string",
			attachValue: true,
			value:       "",
		},
		{
			name:        "Valid_protection_reason",
			attachValue: true,
			value:       protectionReason,
			wantReason:  protectionReason,
		},
		{
			name:        "Unexpected_boolean",
			attachValue: true,
			value:       true,
		},
		{
			name:        "Unexpected_integer",
			attachValue: true,
			value:       42,
		},
		{
			name:        "Nil_context_value",
			attachValue: true,
			value:       nil,
		},
		{
			name:        "Unexpected_error_type",
			attachValue: true,
			value:       errors.New(protectionReason),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var response *http.Response

			if !tt.nilResponse {
				response = &http.Response{}

				if !tt.nilRequest {
					request := httptest.NewRequest(
						http.MethodPost,
						"/v1/chat/completions",
						nil,
					)

					if tt.attachValue {
						ctx := context.WithValue(
							request.Context(),
							responseProtectionContextKey,
							tt.value,
						)

						request = request.WithContext(ctx)
					}

					response.Request = request
				}
			}

			reason := getResponseProtection(response)

			if reason != tt.wantReason {
				t.Errorf(
					"want reason %q, got %q",
					tt.wantReason,
					reason,
				)
			}
		})
	}
}

func TestAttachResponseProtectionContextLifecycle(
	t *testing.T,
) {
	deadline := time.Now().Add(time.Hour)

	parentContext, cancel := context.WithDeadline(
		context.Background(),
		deadline,
	)

	defer cancel()

	completion := &ChatCompletionRequest{
		Model: "qwen",
	}

	requestContext := context.WithValue(
		parentContext,
		requestContextKey,
		completion,
	)

	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	).WithContext(requestContext)

	response := &http.Response{
		Request: request,
	}

	const protectionReason = "transformation prohibited"

	attachResponseProtection(
		response,
		request,
		protectionReason,
	)

	derivedContext := response.Request.Context()

	actualDeadline, ok := derivedContext.Deadline()

	if !ok {
		t.Fatal("derived context has no deadline")
	}

	if !actualDeadline.Equal(deadline) {
		t.Errorf(
			"want deadline %v, got %v",
			deadline,
			actualDeadline,
		)
	}

	if err := derivedContext.Err(); err != nil {
		t.Fatalf(
			"context cancelled prematurely: %v",
			err,
		)
	}

	if derivedContext.Value(requestContextKey) != completion {
		t.Error("normalization context was lost")
	}

	if getResponseProtection(response) != protectionReason {
		t.Error("protection reason was lost")
	}

	cancel()

	select {
	case <-derivedContext.Done():
		// Expected cancellation.

	case <-time.After(time.Second):
		t.Fatal("derived context cancellation was not propagated")
	}

	if !errors.Is(
		derivedContext.Err(),
		context.Canceled,
	) {
		t.Errorf(
			"unexpected context error: %v",
			derivedContext.Err(),
		)
	}

	if !errors.Is(
		request.Context().Err(),
		context.Canceled,
	) {
		t.Error("original request cancellation was lost")
	}

	if getResponseProtection(response) != protectionReason {
		t.Error("protection reason was lost after cancellation")
	}

	if derivedContext.Value(requestContextKey) != completion {
		t.Error("normalization value was lost after cancellation")
	}
}

func TestProtectiveTransportRoundTrip(t *testing.T) {
	transportError := errors.New("simulated upstream failure")

	tests := []struct {
		name              string
		header            http.Header
		trailer           http.Header
		uncompressed      bool
		missingAssociated bool
		nilRequest        bool
		nilResponse       bool
		upstreamError     error
		wantError         string
		wantProtection    string
	}{
		{
			name: "Ordinary_response",
			header: http.Header{
				"Content-Type": {"application/json"},
			},
		},
		{
			name: "Permitted_cache_control",
			header: http.Header{
				"Cache-Control": {"private, max-age=60"},
			},
		},
		{
			name: "Cache_control_prohibition",
			header: http.Header{
				"Cache-Control": {"no-transform"},
			},
			wantProtection: "original response Cache-Control prohibits transformation",
		},
		{
			name: "Connection_nominated_prohibition",
			header: http.Header{
				"Cache-Control": {"no-transform"},
				"Connection":    {"Cache-Control"},
			},
			wantProtection: "original response Cache-Control prohibits transformation",
		},
		{
			name: "Compressed_response",
			header: http.Header{
				"Content-Encoding": {"gzip"},
			},
			wantProtection: `upstream Content-Encoding="gzip"`,
		},
		{
			name:           "Automatically_decompressed",
			uncompressed:   true,
			wantProtection: "upstream response automatically decompressed",
		},
		{
			name: "Signed_response",
			header: http.Header{
				"Signature": {"sig1=:example:"},
			},
			wantProtection: `original response contains incompatible header "Signature"`,
		},
		{
			name: "Announced_trailer",
			trailer: http.Header{
				"Content-Digest": nil,
			},
			wantProtection: "original response contains HTTP trailers",
		},
		{
			name:              "Missing_associated_request",
			missingAssociated: true,
			header: http.Header{
				"Cache-Control": {"no-transform"},
			},
			wantProtection: "original response Cache-Control prohibits transformation",
		},
		{
			name:          "Underlying_transport_error",
			upstreamError: transportError,
			wantError:     transportError.Error(),
		},
		{
			name:        "Unexpected_nil_response",
			nilResponse: true,
			wantError:   "upstream transport returned a nil response without an error",
		},
		{
			name:       "Nil_input_request",
			nilRequest: true,
			wantError:  "HTTP request is nil",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			completion := &ChatCompletionRequest{
				Model: "qwen",
			}

			var request *http.Request

			if !tt.nilRequest {
				request = httptest.NewRequest(
					http.MethodPost,
					"/v1/chat/completions",
					nil,
				)

				request.Header.Set(
					"X-Request-Metadata",
					"preserve-me",
				)

				ctx := context.WithValue(
					request.Context(),
					requestContextKey,
					completion,
				)

				request = request.WithContext(ctx)
			}

			const originalBody = `{"original":true}`

			body := &trackedRequestBody{
				reader: strings.NewReader(originalBody),
			}

			upstreamResponse := &http.Response{
				Status:        "200 OK",
				StatusCode:    http.StatusOK,
				Header:        tt.header.Clone(),
				Trailer:       tt.trailer.Clone(),
				Body:          body,
				ContentLength: int64(len(originalBody)),
				Uncompressed:  tt.uncompressed,
				Request:       request,
			}

			if tt.missingAssociated {
				upstreamResponse.Request = nil
			}

			originalRequest := upstreamResponse.Request
			originalHeaders := upstreamResponse.Header.Clone()
			originalTrailers := upstreamResponse.Trailer.Clone()

			var originalContext context.Context
			var originalRequestHeaders http.Header

			if request != nil {
				originalContext = request.Context()
				originalRequestHeaders = request.Header.Clone()
			}

			calls := 0

			mock := roundTripperFunc(
				func(actualRequest *http.Request) (*http.Response, error) {
					calls++

					if actualRequest != request {
						t.Error("delegated request pointer changed")
					}

					if tt.upstreamError != nil {
						return nil, tt.upstreamError
					}

					if tt.nilResponse {
						return nil, nil
					}

					return upstreamResponse, nil
				},
			)

			transport := &protectiveTransport{
				next: mock,
			}

			response, err := transport.RoundTrip(request)

			wantCalls := 1

			if tt.nilRequest {
				wantCalls = 0
			}

			if calls != wantCalls {
				t.Errorf(
					"want %d transport calls, got %d",
					wantCalls,
					calls,
				)
			}

			if tt.wantError != "" {
				if err == nil {
					t.Fatal("expected transport error")
				}

				if err.Error() != tt.wantError {
					t.Errorf(
						"want error %q, got %q",
						tt.wantError,
						err.Error(),
					)
				}

				if response != nil {
					t.Error("unexpected response after transport failure")
				}

				if tt.upstreamError != nil &&
					err != tt.upstreamError {

					t.Error("original transport error was replaced")
				}

				return
			}

			if err != nil {
				t.Fatalf("unexpected transport error: %v", err)
			}

			if response == nil {
				t.Fatal("response is missing")
			}

			if response != upstreamResponse {
				t.Error("upstream response pointer changed")
			}

			if reason := getResponseProtection(response); reason != tt.wantProtection {
				t.Errorf(
					"want protection %q, got %q",
					tt.wantProtection,
					reason,
				)
			}

			if tt.wantProtection == "" {
				if response.Request != originalRequest {
					t.Error("ordinary associated request changed")
				}
			} else {
				if response.Request == nil {
					t.Fatal("protected response has no associated request")
				}

				if response.Request == request {
					t.Error("expected a derived associated request")
				}

				retainedCompletion, ok := response.Request.Context().
					Value(requestContextKey).(*ChatCompletionRequest)

				if !ok || retainedCompletion != completion {
					t.Error("normalization context was lost")
				}

				if !reflect.DeepEqual(
					response.Request.Header,
					originalRequestHeaders,
				) {
					t.Error("derived request headers changed")
				}
			}

			if request.Context() != originalContext {
				t.Error("original request context changed")
			}

			if request.Context().Value(
				responseProtectionContextKey,
			) != nil {
				t.Error("original request received protection context")
			}

			if !reflect.DeepEqual(
				request.Header,
				originalRequestHeaders,
			) {
				t.Error("original request headers changed")
			}

			if response.Body != body {
				t.Error("response body was replaced")
			}

			if body.readCalls != 0 {
				t.Errorf(
					"transport performed %d body reads",
					body.readCalls,
				)
			}

			if body.closeCalls != 0 {
				t.Errorf(
					"transport performed %d body closes",
					body.closeCalls,
				)
			}

			if !reflect.DeepEqual(
				response.Header,
				originalHeaders,
			) {
				t.Error("upstream response headers changed")
			}

			if !reflect.DeepEqual(
				response.Trailer,
				originalTrailers,
			) {
				t.Error("upstream response trailers changed")
			}

			if response.ContentLength != int64(len(originalBody)) {
				t.Error("response ContentLength changed")
			}

			if response.StatusCode != http.StatusOK ||
				response.Status != "200 OK" {

				t.Error("response status changed")
			}

			if response.Uncompressed != tt.uncompressed {
				t.Error("response Uncompressed changed")
			}

			data, err := io.ReadAll(response.Body)

			if err != nil {
				t.Fatal(err)
			}

			if string(data) != originalBody {
				t.Error("original response body changed")
			}

			if err := response.Body.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestConnectionNominatesHeader(t *testing.T) {
	tests := []struct {
		name   string
		header http.Header
		target string
		want   bool
	}{
		{
			name:   "Nil_headers",
			target: "Content-Encoding",
		},
		{
			name:   "Empty_headers",
			header: http.Header{},
			target: "Content-Encoding",
		},
		{
			name: "Missing_connection_header",
			header: http.Header{
				"Content-Encoding": {"gzip"},
			},
			target: "Content-Encoding",
		},
		{
			name: "Nil_connection_values",
			header: http.Header{
				"Connection": nil,
			},
			target: "Content-Encoding",
		},
		{
			name: "Empty_connection_value",
			header: http.Header{
				"Connection": {""},
			},
			target: "Content-Encoding",
		},
		{
			name: "Whitespace_only",
			header: http.Header{
				"Connection": {" \t "},
			},
			target: "Content-Encoding",
		},
		{
			name: "Exact_nomination",
			header: http.Header{
				"Connection": {"Content-Encoding"},
			},
			target: "Content-Encoding",
			want:   true,
		},
		{
			name: "Lowercase_nomination",
			header: http.Header{
				"Connection": {"content-encoding"},
			},
			target: "Content-Encoding",
			want:   true,
		},
		{
			name: "Uppercase_nomination",
			header: http.Header{
				"Connection": {"CONTENT-ENCODING"},
			},
			target: "Content-Encoding",
			want:   true,
		},
		{
			name: "Lowercase_target",
			header: http.Header{
				"Connection": {"Content-Encoding"},
			},
			target: "content-encoding",
			want:   true,
		},
		{
			name: "Surrounding_whitespace",
			header: http.Header{
				"Connection": {" \tContent-Encoding\t "},
			},
			target: "Content-Encoding",
			want:   true,
		},
		{
			name: "First_token",
			header: http.Header{
				"Connection": {
					"Content-Encoding, keep-alive, Upgrade",
				},
			},
			target: "Content-Encoding",
			want:   true,
		},
		{
			name: "Middle_token",
			header: http.Header{
				"Connection": {
					"keep-alive, Content-Encoding, Upgrade",
				},
			},
			target: "Content-Encoding",
			want:   true,
		},
		{
			name: "Last_token",
			header: http.Header{
				"Connection": {
					"keep-alive, Upgrade, Content-Encoding",
				},
			},
			target: "Content-Encoding",
			want:   true,
		},
		{
			name: "Multiple_header_values",
			header: http.Header{
				"Connection": {
					"keep-alive",
					"Upgrade",
					"Content-Encoding",
				},
			},
			target: "Content-Encoding",
			want:   true,
		},
		{
			name: "Multiple_values_and_tokens",
			header: http.Header{
				"Connection": {
					"keep-alive, Upgrade",
					"content-encoding, X-Metadata",
				},
			},
			target: "Content-Encoding",
			want:   true,
		},
		{
			name: "Empty_tokens",
			header: http.Header{
				"Connection": {
					", , Content-Encoding, ,",
				},
			},
			target: "Content-Encoding",
			want:   true,
		},
		{
			name: "Only_empty_tokens",
			header: http.Header{
				"Connection": {", , ,"},
			},
			target: "Content-Encoding",
		},
		{
			name: "Duplicate_nomination",
			header: http.Header{
				"Connection": {
					"Content-Encoding, content-encoding",
				},
			},
			target: "Content-Encoding",
			want:   true,
		},
		{
			name: "Unrelated_tokens",
			header: http.Header{
				"Connection": {"keep-alive, Upgrade"},
			},
			target: "Content-Encoding",
		},
		{
			name: "False_prefix_match",
			header: http.Header{
				"Connection": {"X-Content-Encoding"},
			},
			target: "Content-Encoding",
		},
		{
			name: "False_suffix_match",
			header: http.Header{
				"Connection": {"Content-Encoding-Extra"},
			},
			target: "Content-Encoding",
		},
		{
			name: "Quoted_token",
			header: http.Header{
				"Connection": {`"Content-Encoding"`},
			},
			target: "Content-Encoding",
		},
		{
			name: "Token_with_assignment",
			header: http.Header{
				"Connection": {"Content-Encoding=gzip"},
			},
			target: "Content-Encoding",
		},
		{
			name: "Empty_target",
			header: http.Header{
				"Connection": {"", ", ,"},
			},
			target: "",
		},
		{
			name: "Content_range_nomination",
			header: http.Header{
				"Connection": {"Content-Range"},
			},
			target: "Content-Range",
			want:   true,
		},
		{
			name: "Content_type_nomination",
			header: http.Header{
				"Connection": {"Content-Type"},
			},
			target: "Content-Type",
			want:   true,
		},
		{
			name: "Cache_control_nomination",
			header: http.Header{
				"Connection": {"Cache-Control"},
			},
			target: "Cache-Control",
			want:   true,
		},
		{
			name: "Arbitrary_header_nomination",
			header: http.Header{
				"Connection": {"keep-alive, X-Custom"},
			},
			target: "X-Custom",
			want:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			originalHeaders := tt.header.Clone()

			got := connectionNominatesHeader(
				tt.header,
				tt.target,
			)

			if got != tt.want {
				t.Errorf(
					"connectionNominatesHeader(%v, %q) = %t; want %t",
					tt.header,
					tt.target,
					got,
					tt.want,
				)
			}

			if !reflect.DeepEqual(
				tt.header,
				originalHeaders,
			) {
				t.Error("original headers were modified")
			}
		})
	}
}

func TestValidateOriginalResponseForwarding(t *testing.T) {
	tests := []struct {
		name        string
		nilResponse bool
		header      http.Header
		wantHeader  string
	}{
		{
			name:        "Nil_response",
			nilResponse: true,
		},
		{
			name: "Nil_headers",
		},
		{
			name:   "Empty_headers",
			header: http.Header{},
		},
		{
			name: "Ordinary_response",
			header: http.Header{
				"Content-Type": {"application/json"},
			},
		},
		{
			name: "Ordinary_compressed_response",
			header: http.Header{
				"Content-Type":     {"application/json"},
				"Content-Encoding": {"gzip"},
			},
		},
		{
			name: "Ordinary_partial_response",
			header: http.Header{
				"Content-Range": {"bytes 0-499/2000"},
			},
		},
		{
			name: "Unrelated_nomination",
			header: http.Header{
				"Connection":       {"X-Metadata"},
				"Content-Encoding": {"gzip"},
				"X-Metadata":       {"example"},
			},
		},
		{
			name: "Nominated_encoding",
			header: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {"gzip"},
			},
			wantHeader: "Content-Encoding",
		},
		{
			name: "Nominated_content_type",
			header: http.Header{
				"Connection":   {"Content-Type"},
				"Content-Type": {"application/json"},
			},
			wantHeader: "Content-Type",
		},
		{
			name: "Nominated_content_range",
			header: http.Header{
				"Connection":    {"Content-Range"},
				"Content-Range": {"bytes 0-499/2000"},
			},
			wantHeader: "Content-Range",
		},
		{
			name: "Nominated_identity_encoding",
			header: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {"identity"},
			},
			wantHeader: "Content-Encoding",
		},
		{
			name: "Nominated_missing_encoding",
			header: http.Header{
				"Connection": {"Content-Encoding"},
			},
		},
		{
			name: "Nominated_nil_encoding_values",
			header: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": nil,
			},
		},
		{
			name: "Nominated_empty_encoding",
			header: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {""},
			},
		},
		{
			name: "Nominated_whitespace_encoding",
			header: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {" \t "},
			},
		},
		{
			name: "Nominated_empty_first_encoding",
			header: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {"", "gzip"},
			},
			wantHeader: "Content-Encoding",
		},
		{
			name: "Nominated_multiple_encodings",
			header: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {"gzip", "br"},
			},
			wantHeader: "Content-Encoding",
		},
		{
			name: "Nominated_empty_content_type",
			header: http.Header{
				"Connection":   {"Content-Type"},
				"Content-Type": {""},
			},
		},
		{
			name: "Nominated_empty_content_range",
			header: http.Header{
				"Connection":    {"Content-Range"},
				"Content-Range": {""},
			},
		},
		{
			name: "Case_insensitive_nomination",
			header: http.Header{
				"Connection":       {"CONTENT-ENCODING"},
				"Content-Encoding": {"gzip"},
			},
			wantHeader: "Content-Encoding",
		},
		{
			name: "Multiple_connection_tokens",
			header: http.Header{
				"Connection": {
					"keep-alive, Content-Type, X-Metadata",
				},
				"Content-Type": {"application/json"},
			},
			wantHeader: "Content-Type",
		},
		{
			name: "Multiple_connection_values",
			header: http.Header{
				"Connection": {
					"keep-alive",
					"X-Metadata, content-range",
				},
				"Content-Range": {"bytes 0-499/2000"},
			},
			wantHeader: "Content-Range",
		},
		{
			name: "Nominated_cache_control",
			header: http.Header{
				"Connection":    {"Cache-Control"},
				"Cache-Control": {"no-transform"},
			},
		},
		{
			name: "Nominated_signature",
			header: http.Header{
				"Connection": {"Signature"},
				"Signature":  {"sig1=:example:"},
			},
		},
		{
			name: "Encoding_rejection_precedence",
			header: http.Header{
				"Connection": {
					"Content-Range, Content-Type, Content-Encoding",
				},
				"Content-Type":     {"application/json"},
				"Content-Encoding": {"gzip"},
				"Content-Range":    {"bytes 0-499/2000"},
			},
			wantHeader: "Content-Encoding",
		},
		{
			name: "Content_type_rejection_precedence",
			header: http.Header{
				"Connection": {
					"Content-Range, Content-Type",
				},
				"Content-Type":  {"application/json"},
				"Content-Range": {"bytes 0-499/2000"},
			},
			wantHeader: "Content-Type",
		},
		{
			name: "Empty_encoding_does_not_mask_content_type",
			header: http.Header{
				"Connection": {
					"Content-Encoding, Content-Type",
				},
				"Content-Encoding": {""},
				"Content-Type":     {"application/json"},
			},
			wantHeader: "Content-Type",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.nilResponse {
				err := validateOriginalResponseForwarding(nil)

				if err == nil || err.Error() != "HTTP response is nil" {
					t.Fatalf("unexpected error: %v", err)
				}

				return
			}

			const originalBody = `{"original":true}`

			body := &trackedRequestBody{
				reader: strings.NewReader(originalBody),
			}

			response := &http.Response{
				Status:        "200 OK",
				StatusCode:    http.StatusOK,
				Proto:         "HTTP/1.1",
				ProtoMajor:    1,
				ProtoMinor:    1,
				Header:        tt.header.Clone(),
				Body:          body,
				ContentLength: int64(len(originalBody)),
				Trailer: http.Header{
					"X-Upstream-Trailer": {"preserve-me"},
				},
			}

			original := *response
			originalHeaders := response.Header.Clone()
			originalTrailers := response.Trailer.Clone()

			err := validateOriginalResponseForwarding(response)

			if tt.wantHeader == "" {
				if err != nil {
					t.Errorf(
						"unexpected forwarding rejection: %v",
						err,
					)
				}
			} else {
				wantError := fmt.Sprintf(
					"original response contains connection-nominated representation header %q",
					tt.wantHeader,
				)

				if err == nil {
					t.Error("expected forwarding rejection")
				} else if err.Error() != wantError {
					t.Errorf(
						"want error %q, got %q",
						wantError,
						err.Error(),
					)
				}
			}

			if response.Body != body {
				t.Error("response body was replaced")
			}

			if body.readCalls != 0 {
				t.Errorf(
					"validator performed %d body reads",
					body.readCalls,
				)
			}

			if body.closeCalls != 0 {
				t.Errorf(
					"validator performed %d body closes",
					body.closeCalls,
				)
			}

			if !reflect.DeepEqual(
				response.Header,
				originalHeaders,
			) {
				t.Error("response headers changed")
			}

			if !reflect.DeepEqual(
				response.Trailer,
				originalTrailers,
			) {
				t.Error("response trailers changed")
			}

			if !reflect.DeepEqual(*response, original) {
				t.Error("response structure changed")
			}

			data, err := io.ReadAll(response.Body)

			if err != nil {
				t.Fatal(err)
			}

			if string(data) != originalBody {
				t.Error("original response body changed")
			}

			if err := response.Body.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestProtectiveTransportForwardingRejection(t *testing.T) {
	closeError := errors.New("simulated close failure")

	tests := []struct {
		name       string
		header     http.Header
		nilBody    bool
		closeErr   error
		wantHeader string
	}{
		{
			name: "Nominated_encoding",
			header: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {"gzip"},
			},
			wantHeader: "Content-Encoding",
		},
		{
			name: "Nominated_content_type",
			header: http.Header{
				"Connection":   {"Content-Type"},
				"Content-Type": {"application/json"},
			},
			wantHeader: "Content-Type",
		},
		{
			name: "Nominated_content_range",
			header: http.Header{
				"Connection":    {"Content-Range"},
				"Content-Range": {"bytes 0-499/2000"},
			},
			wantHeader: "Content-Range",
		},
		{
			name: "Multiple_nominated_headers",
			header: http.Header{
				"Connection": {
					"Content-Range, Content-Type, Content-Encoding",
				},
				"Content-Encoding": {"gzip"},
				"Content-Type":     {"application/json"},
				"Content-Range":    {"bytes 0-499/2000"},
			},
			wantHeader: "Content-Encoding",
		},
		{
			name: "Forwarding_rejection_precedence",
			header: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {"gzip"},
				"Cache-Control":    {"no-transform"},
				"Signature":        {"sig1=:example:"},
			},
			wantHeader: "Content-Encoding",
		},
		{
			name: "Nonempty_secondary_encoding",
			header: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {"", "gzip"},
			},
			wantHeader: "Content-Encoding",
		},
		{
			name: "Body_close_failure",
			header: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {"gzip"},
			},
			closeErr:   closeError,
			wantHeader: "Content-Encoding",
		},
		{
			name: "Missing_body",
			header: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {"gzip"},
			},
			nilBody:    true,
			wantHeader: "Content-Encoding",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			completion := &ChatCompletionRequest{
				Model: "qwen",
			}

			request := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				nil,
			)

			request.Header.Set(
				"X-Request-Metadata",
				"preserve-me",
			)

			ctx := context.WithValue(
				request.Context(),
				requestContextKey,
				completion,
			)

			request = request.WithContext(ctx)

			originalContext := request.Context()
			originalRequestHeaders := request.Header.Clone()

			const originalBody = `{"original":true}`

			body := &failingCloseBody{
				trackedRequestBody: trackedRequestBody{
					reader: strings.NewReader(originalBody),
				},
				closeErr: tt.closeErr,
			}

			upstreamResponse := &http.Response{
				Status:        "200 OK",
				StatusCode:    http.StatusOK,
				Header:        tt.header.Clone(),
				Body:          body,
				ContentLength: int64(len(originalBody)),
				Request:       request,
			}

			if tt.nilBody {
				upstreamResponse.Body = nil
				upstreamResponse.ContentLength = 0
			}

			original := *upstreamResponse
			originalHeaders := upstreamResponse.Header.Clone()

			calls := 0

			mock := roundTripperFunc(
				func(actualRequest *http.Request) (*http.Response, error) {
					calls++

					if actualRequest != request {
						t.Error("delegated request pointer changed")
					}

					return upstreamResponse, nil
				},
			)

			transport := &protectiveTransport{
				next: mock,
			}

			response, err := transport.RoundTrip(request)

			if calls != 1 {
				t.Errorf(
					"want one transport call, got %d",
					calls,
				)
			}

			if response != nil {
				t.Error("rejected response was returned")
			}

			wantError := fmt.Sprintf(
				"original response contains connection-nominated representation header %q",
				tt.wantHeader,
			)

			if err == nil {
				t.Error("expected forwarding error")
			} else if err.Error() != wantError {
				t.Errorf(
					"want error %q, got %q",
					wantError,
					err.Error(),
				)
			}

			if body.readCalls != 0 {
				t.Errorf(
					"rejected body received %d read calls",
					body.readCalls,
				)
			}

			wantCloseCalls := 1

			if tt.nilBody {
				wantCloseCalls = 0
			}

			if body.closeCalls != wantCloseCalls {
				t.Errorf(
					"want %d close calls, got %d",
					wantCloseCalls,
					body.closeCalls,
				)
			}

			if upstreamResponse.Request != request {
				t.Error("associated request pointer changed")
			}

			if reason := getResponseProtection(upstreamResponse); reason != "" {
				t.Errorf(
					"unexpected transformation protection: %q",
					reason,
				)
			}

			if request.Context() != originalContext {
				t.Error("original request context changed")
			}

			if request.Context().Value(
				responseProtectionContextKey,
			) != nil {
				t.Error("original request received protection context")
			}

			retainedCompletion, ok := request.Context().
				Value(requestContextKey).(*ChatCompletionRequest)

			if !ok || retainedCompletion != completion {
				t.Error("normalization context changed")
			}

			if !reflect.DeepEqual(
				request.Header,
				originalRequestHeaders,
			) {
				t.Error("original request headers changed")
			}

			if !reflect.DeepEqual(
				upstreamResponse.Header,
				originalHeaders,
			) {
				t.Error("upstream response headers changed")
			}

			if upstreamResponse.Body != original.Body {
				t.Error("upstream response body was replaced")
			}

			if !reflect.DeepEqual(*upstreamResponse, original) {
				t.Error("upstream response structure changed")
			}
		})
	}
}

func TestModifyResponseOriginalProtection(t *testing.T) {
	tests := []struct {
		name              string
		mode              NormalizationMode
		reason            string
		missingCompletion bool
		missingRequest    bool
		nilResponse       bool
	}{
		{
			name:   "Protected_compatibility_response",
			mode:   NormalizationCompatibility,
			reason: "original response Cache-Control prohibits transformation",
		},
		{
			name:   "Protected_strict_response",
			mode:   NormalizationStrict,
			reason: "original response Cache-Control prohibits transformation",
		},
		{
			name:   "Protected_disabled_response",
			mode:   NormalizationDisabled,
			reason: "original response Cache-Control prohibits transformation",
		},
		{
			name:   "Original_encoding_protection",
			mode:   NormalizationCompatibility,
			reason: `upstream Content-Encoding="gzip"`,
		},
		{
			name:   "Original_signature_protection",
			mode:   NormalizationCompatibility,
			reason: `original response contains incompatible header "Signature"`,
		},
		{
			name:   "Original_trailer_protection",
			mode:   NormalizationCompatibility,
			reason: "original response contains HTTP trailers",
		},
		{
			name:              "Missing_completion_context",
			mode:              NormalizationCompatibility,
			missingCompletion: true,
			reason:            "original response Cache-Control prohibits transformation",
		},
		{
			name:           "Missing_associated_request",
			mode:           NormalizationCompatibility,
			missingRequest: true,
		},
		{
			name:        "Nil_response",
			mode:        NormalizationCompatibility,
			nilResponse: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.nilResponse {
				err := modifyResponse(nil, tt.mode)

				if err == nil ||
					err.Error() != "HTTP response is nil" {

					t.Fatalf("unexpected error: %v", err)
				}

				return
			}

			var completion ChatCompletionRequest

			if err := json.Unmarshal(
				[]byte(gatewayTestRequestBody),
				&completion,
			); err != nil {
				t.Fatal(err)
			}

			if tt.mode == NormalizationStrict {
				completion.ToolChoice = json.RawMessage(
					`"required"`,
				)
			}

			request := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				nil,
			)

			request.Header.Set(
				"X-Request-Metadata",
				"preserve-me",
			)

			if !tt.missingCompletion {
				ctx := context.WithValue(
					request.Context(),
					requestContextKey,
					&completion,
				)

				request = request.WithContext(ctx)
			}

			body := &trackedRequestBody{
				reader: strings.NewReader(
					gatewayTestUpstreamBody,
				),
			}

			response := &http.Response{
				Status:     "200 OK",
				StatusCode: http.StatusOK,
				Proto:      "HTTP/1.1",
				ProtoMajor: 1,
				ProtoMinor: 1,
				Header: http.Header{
					"Content-Type": {
						"application/json",
					},
					"Content-Length": {
						fmt.Sprint(len(gatewayTestUpstreamBody)),
					},
					"Etag": {
						`"original-representation"`,
					},
					"X-Upstream-Metadata": {
						"preserve-me",
					},
				},
				Body: body,
				ContentLength: int64(
					len(gatewayTestUpstreamBody),
				),
				Request: request,
			}

			if tt.reason != "" {
				attachResponseProtection(
					response,
					request,
					tt.reason,
				)
			}

			if tt.missingRequest {
				response.Request = nil
			}

			original := *response
			originalHeaders := response.Header.Clone()
			originalRequestHeaders := request.Header.Clone()
			originalContext := request.Context()

			if err := modifyResponse(
				response,
				tt.mode,
			); err != nil {
				t.Fatalf(
					"unexpected modification error: %v",
					err,
				)
			}

			if response.Body != body {
				t.Error("response body was replaced")
			}

			if body.readCalls != 0 {
				t.Errorf(
					"modifyResponse performed %d body reads",
					body.readCalls,
				)
			}

			if body.closeCalls != 0 {
				t.Errorf(
					"modifyResponse performed %d body closes",
					body.closeCalls,
				)
			}

			if !reflect.DeepEqual(
				response.Header,
				originalHeaders,
			) {
				t.Error("response headers changed")
			}

			if response.Request != original.Request {
				t.Error("associated request pointer changed")
			}

			if reason := getResponseProtection(response); reason != tt.reason {
				t.Errorf(
					"want protection %q, got %q",
					tt.reason,
					reason,
				)
			}

			if request.Context() != originalContext {
				t.Error("original request context changed")
			}

			if !reflect.DeepEqual(
				request.Header,
				originalRequestHeaders,
			) {
				t.Error("original request headers changed")
			}

			if !reflect.DeepEqual(*response, original) {
				t.Error("response structure changed")
			}

			data, err := io.ReadAll(response.Body)

			if err != nil {
				t.Fatal(err)
			}

			if string(data) != gatewayTestUpstreamBody {
				t.Error("original response body changed")
			}

			if err := response.Body.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestFailingReader(t *testing.T) {
	const originalBody = `{"original":true}`

	customError := errors.New("simulated read failure")

	tests := []struct {
		name         string
		input        string
		readErr      error
		failWithData bool
		wantBody     string
	}{
		{
			name:    "Immediate_failure",
			readErr: io.ErrUnexpectedEOF,
		},
		{
			name:     "Failure_after_data",
			input:    originalBody,
			readErr:  io.ErrUnexpectedEOF,
			wantBody: originalBody,
		},
		{
			name:         "Failure_with_data",
			input:        originalBody,
			readErr:      io.ErrUnexpectedEOF,
			failWithData: true,
			wantBody:     originalBody,
		},
		{
			name:     "Custom_error",
			input:    originalBody,
			readErr:  customError,
			wantBody: originalBody,
		},
		{
			name:     "Context_cancellation",
			input:    originalBody,
			readErr:  context.Canceled,
			wantBody: originalBody,
		},
		{
			name:     "Context_deadline_exceeded",
			input:    originalBody,
			readErr:  context.DeadlineExceeded,
			wantBody: originalBody,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := &failingReader{
				reader: strings.NewReader(
					tt.input,
				),
				readErr:      tt.readErr,
				failWithData: tt.failWithData,
			}

			body, err := io.ReadAll(reader)

			if err != tt.readErr {
				t.Errorf(
					"want error %v, got %v",
					tt.readErr,
					err,
				)
			}

			if string(body) != tt.wantBody {
				t.Errorf(
					"want body %q, got %q",
					tt.wantBody,
					body,
				)
			}
		})
	}
}

func TestModifyResponseReadFailure(t *testing.T) {
	customReadError := errors.New(
		"simulated upstream read failure",
	)

	customCloseError := errors.New(
		"simulated upstream close failure",
	)

	completeBody := gatewayTestUpstreamBody

	partialBody := completeBody[:len(completeBody)/2]

	tests := []struct {
		name         string
		input        string
		readErr      error
		closeErr     error
		failWithData bool
	}{
		{
			name:    "Immediate_failure",
			readErr: io.ErrUnexpectedEOF,
		},
		{
			name:    "Truncated_representation",
			input:   partialBody,
			readErr: io.ErrUnexpectedEOF,
		},
		{
			name:         "Partial_data_with_error",
			input:        partialBody,
			readErr:      io.ErrUnexpectedEOF,
			failWithData: true,
		},
		{
			name:    "Complete_JSON_followed_by_error",
			input:   completeBody,
			readErr: io.ErrUnexpectedEOF,
		},
		{
			name:         "Complete_JSON_with_error",
			input:        completeBody,
			readErr:      io.ErrUnexpectedEOF,
			failWithData: true,
		},
		{
			name:    "Custom_read_failure",
			input:   completeBody,
			readErr: customReadError,
		},
		{
			name:    "Context_cancellation",
			input:   partialBody,
			readErr: context.Canceled,
		},
		{
			name:    "Deadline_exceeded",
			input:   partialBody,
			readErr: context.DeadlineExceeded,
		},
		{
			name:     "Read_and_close_failure",
			input:    partialBody,
			readErr:  io.ErrUnexpectedEOF,
			closeErr: customCloseError,
		},
		{
			name:  "Successful_read_control",
			input: completeBody,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var completion ChatCompletionRequest

			if err := json.Unmarshal(
				[]byte(gatewayTestRequestBody),
				&completion,
			); err != nil {
				t.Fatal(err)
			}

			request := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				nil,
			)

			request.Header.Set(
				"X-Request-Metadata",
				"preserve-me",
			)

			ctx := context.WithValue(
				request.Context(),
				requestContextKey,
				&completion,
			)

			request = request.WithContext(ctx)

			var reader io.Reader = strings.NewReader(
				tt.input,
			)

			if tt.readErr != nil {
				reader = &failingReader{
					reader:       reader,
					readErr:      tt.readErr,
					failWithData: tt.failWithData,
				}
			}

			body := &failingCloseBody{
				trackedRequestBody: trackedRequestBody{
					reader: reader,
				},
				closeErr: tt.closeErr,
			}

			response := &http.Response{
				Status:     "200 OK",
				StatusCode: http.StatusOK,
				Proto:      "HTTP/1.1",
				ProtoMajor: 1,
				ProtoMinor: 1,
				Header: http.Header{
					"Content-Type": {
						"application/json",
					},
					"Content-Length": {
						fmt.Sprint(len(completeBody)),
					},
					"Etag": {
						`"original-representation"`,
					},
					"Content-Digest": {
						"sha-256=:example:",
					},
					"Accept-Ranges": {
						"bytes",
					},
					"X-Upstream-Metadata": {
						"preserve-me",
					},
				},
				Body:          body,
				ContentLength: int64(len(completeBody)),
				Request:       request,
			}

			original := *response

			originalHeaders := response.Header.Clone()

			originalRequestHeaders := request.Header.Clone()

			originalContext := request.Context()

			err := modifyResponse(
				response,
				NormalizationCompatibility,
			)

			if err != tt.readErr {
				t.Fatalf(
					"want error %v, got %v",
					tt.readErr,
					err,
				)
			}

			if body.readCalls == 0 {
				t.Error("original body was not read")
			}

			wantCloseCalls := 1

			if tt.readErr != nil {
				wantCloseCalls = 0
			}

			if body.closeCalls != wantCloseCalls {
				t.Errorf(
					"want %d body close calls, got %d",
					wantCloseCalls,
					body.closeCalls,
				)
			}

			if response.Request != original.Request {
				t.Error("associated request changed")
			}

			if request.Context() != originalContext {
				t.Error("request context changed")
			}

			if !reflect.DeepEqual(
				request.Header,
				originalRequestHeaders,
			) {
				t.Error("request headers changed")
			}

			if tt.readErr != nil {
				if response.Body != body {
					t.Error(
						"replacement body installed after read failure",
					)
				}

				if !reflect.DeepEqual(
					response.Header,
					originalHeaders,
				) {
					t.Error(
						"headers changed after read failure",
					)
				}

				if !reflect.DeepEqual(
					*response,
					original,
				) {
					t.Error(
						"response structure changed after read failure",
					)
				}

				closeErr := response.Body.Close()

				if closeErr != tt.closeErr {
					t.Errorf(
						"want close error %v, got %v",
						tt.closeErr,
						closeErr,
					)
				}

				if body.closeCalls != 1 {
					t.Errorf(
						"want exactly one close after caller cleanup, got %d",
						body.closeCalls,
					)
				}
				return
			}

			// Positive transformation control.

			if response.Body == body {
				t.Fatal("original body was not replaced")
			}

			defer response.Body.Close()

			transformed, err := io.ReadAll(response.Body)

			if err != nil {
				t.Fatal(err)
			}

			if string(transformed) == completeBody {
				t.Error("eligible response was not transformed")
			}

			expectedHeaders := originalHeaders.Clone()

			expectedHeaders.Set(
				"Content-Length",
				fmt.Sprint(len(transformed)),
			)

			for _, name := range []string{
				"ETag",
				"Content-Digest",
				"Accept-Ranges",
			} {
				expectedHeaders.Del(name)
			}

			if !reflect.DeepEqual(
				response.Header,
				expectedHeaders,
			) {
				t.Errorf(
					"unexpected transformed headers: %v",
					response.Header,
				)
			}

			if response.ContentLength != int64(
				len(transformed),
			) {
				t.Errorf(
					"unexpected ContentLength: %d",
					response.ContentLength,
				)
			}

			if response.StatusCode != original.StatusCode {
				t.Error("response status changed")
			}

			if len(response.TransferEncoding) != 0 {
				t.Error("unexpected transfer encoding")
			}

			assertTransformedResponse(
				t,
				[]byte(completeBody),
				transformed,
				[]int{0},
			)
		})
	}
}

func TestReverseProxyResponseBodyOwnership(t *testing.T) {
	tests := []struct {
		name           string
		readErr        error
		closeErr       error
		responseHeader http.Header
		wantStatus     int
	}{
		{
			name:       "Successful_normalization",
			wantStatus: http.StatusOK,
		},
		{
			name:       "Normalization_read_failure",
			readErr:    io.ErrUnexpectedEOF,
			wantStatus: http.StatusBadGateway,
		},
		{
			name:       "Read_and_close_failure",
			readErr:    io.ErrUnexpectedEOF,
			closeErr:   errors.New("body close failed"),
			wantStatus: http.StatusBadGateway,
		},
		{
			name: "Protected_response",
			responseHeader: http.Header{
				"Cache-Control": {"no-transform"},
			},
			wantStatus: http.StatusOK,
		},
		{
			name: "Forwarding_rejection",
			responseHeader: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {"gzip"},
			},
			wantStatus: http.StatusBadGateway,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var reader io.Reader = strings.NewReader(
				gatewayTestUpstreamBody,
			)

			if tt.readErr != nil {
				reader = &failingReader{
					reader:  reader,
					readErr: tt.readErr,
				}
			}

			body := &failingCloseBody{
				trackedRequestBody: trackedRequestBody{
					reader: reader,
				},
				closeErr: tt.closeErr,
			}

			upstreamURL, err := url.Parse(
				"http://upstream.example",
			)

			if err != nil {
				t.Fatal(err)
			}

			proxy := newReverseProxy(
				upstreamURL,
				NormalizationCompatibility,
			)

			transportCalls := 0

			proxy.Transport = &protectiveTransport{
				next: roundTripperFunc(
					func(r *http.Request) (*http.Response, error) {
						transportCalls++

						header := http.Header{
							"Content-Type": {
								"application/json",
							},
							"Etag": {
								`"original-representation"`,
							},
							"X-Upstream-Metadata": {
								"preserve-me",
							},
						}

						for name, values := range tt.responseHeader {
							for _, value := range values {
								header.Add(name, value)
							}
						}

						header.Set(
							"Content-Length",
							strconv.Itoa(
								len(gatewayTestUpstreamBody),
							),
						)

						return &http.Response{
							Status:     "200 OK",
							StatusCode: http.StatusOK,
							Proto:      "HTTP/1.1",
							ProtoMajor: 1,
							ProtoMinor: 1,
							Header:     header,
							Body:       body,
							ContentLength: int64(
								len(gatewayTestUpstreamBody),
							),
							Request: r,
						}, nil
					},
				),
			}

			handler := inspectRequest(proxy)

			request := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				strings.NewReader(gatewayTestRequestBody),
			)

			request.Header.Set(
				"Content-Type",
				"application/json",
			)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			response := recorder.Result()

			defer response.Body.Close()

			if transportCalls != 1 {
				t.Errorf(
					"want one transport call, got %d",
					transportCalls,
				)
			}

			if response.StatusCode != tt.wantStatus {
				t.Errorf(
					"want status %d, got %d",
					tt.wantStatus,
					response.StatusCode,
				)
			}

			if body.closeCalls != 1 {
				t.Errorf(
					"want exactly one original body close, got %d",
					body.closeCalls,
				)
			}

			t.Logf(
				"status=%d transport_calls=%d body_reads=%d body_closes=%d",
				response.StatusCode,
				transportCalls,
				body.readCalls,
				body.closeCalls,
			)
		})
	}
}
