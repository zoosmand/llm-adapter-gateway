package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const gatewayTestRequestBody = `{
	"model":"qwen",
	"stream":false,
	"messages":[{
		"role":"user",
		"content":"List the current directory"
	}],
	"tools":[{
		"type":"function",
		"function":{
			"name":"bash",
			"description":"Execute a shell command",
			"parameters":{
				"type":"object",
				"properties":{
					"command":{"type":"string"}
				},
				"required":["command"],
				"additionalProperties":false
			}
		}
	}]
}`

const gatewayTestUpstreamBody = `{
	"id":"chatcmpl-test",
	"model":"qwen",
	"choices":[{
		"index":0,
		"finish_reason":"stop",
		"message":{
			"role":"assistant",
			"content":"` + "```json" +
	`\n{\"name\":\"bash\",\"arguments\":{\"command\":\"ls -la\"}}\n` +
	"```" + `",
			"reasoning_content":"preserve reasoning",
			"metadata":{"message":true}
		},
		"logprobs":null,
		"metadata":{"choice":true}
	}],
	"usage":{
		"prompt_tokens":80,
		"completion_tokens":20,
		"total_tokens":100
	},
	"metadata":{"preserve":true}
}`

func TestGatewayEndToEndTransformation(t *testing.T) {

	var upstreamRequests atomic.Int32
	const requestBody = gatewayTestRequestBody
	const upstreamBody = gatewayTestUpstreamBody

	// ---------------------------------------------
	// Simulated upstream server.
	// ---------------------------------------------

	upstreamServer := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			upstreamRequests.Add(1)

			if r.Method != http.MethodPost {
				t.Errorf(
					"unexpected upstream method: %s",
					r.Method,
				)
			}

			if r.URL.Path != "/v1/chat/completions" {
				t.Errorf(
					"unexpected upstream path: %s",
					r.URL.Path,
				)
			}

			if r.Header.Get("Content-Type") !=
				"application/json" {
				t.Error("request content type was modified")
			}

			if r.Header.Get("X-Test-Request") !=
				"preserve-me" {
				t.Error("custom request header was not preserved")
			}

			body, err := io.ReadAll(r.Body)

			if err != nil {
				t.Errorf(
					"cannot read upstream request: %v",
					err,
				)

				http.Error(
					w,
					"Cannot read request",
					http.StatusBadRequest,
				)

				return
			}

			if !bytes.Equal(body, []byte(requestBody)) {
				t.Errorf(
					"upstream request body changed:\nwant: %s\ngot:  %s",
					requestBody,
					body,
				)
			}

			if r.ContentLength != int64(len(requestBody)) {
				t.Errorf(
					"unexpected upstream request content length: %d",
					r.ContentLength,
				)
			}

			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			w.Header().Set(
				"Content-Length",
				strconv.Itoa(len(upstreamBody)),
			)

			w.Header().Set(
				"ETag",
				`"original-representation"`,
			)

			w.Header().Set(
				"Content-Digest",
				"sha-256=:example:",
			)

			w.Header().Set(
				"Accept-Ranges",
				"bytes",
			)

			w.Header().Set(
				"X-Upstream-Metadata",
				"preserve-me",
			)

			w.WriteHeader(http.StatusOK)

			if _, err := io.WriteString(
				w,
				upstreamBody,
			); err != nil {
				t.Errorf(
					"cannot write upstream response: %v",
					err,
				)
			}
		}),
	)

	defer upstreamServer.Close()

	// ---------------------------------------------
	// Production gateway configuration.
	// ---------------------------------------------

	upstreamURL, err := url.Parse(upstreamServer.URL)

	if err != nil {
		t.Fatalf("cannot parse upstream URL: %v", err)
	}

	gatewayServer := httptest.NewServer(
		newGatewayHandler(
			upstreamURL,
			NormalizationCompatibility,
		),
	)

	defer gatewayServer.Close()

	// ---------------------------------------------
	// Downstream HTTP client.
	// ---------------------------------------------

	client := gatewayServer.Client()
	client.Timeout = 5 * time.Second

	request, err := http.NewRequest(
		http.MethodPost,
		gatewayServer.URL+"/v1/chat/completions",
		strings.NewReader(requestBody),
	)

	if err != nil {
		t.Fatalf("cannot create HTTP request: %v", err)
	}

	request.Header.Set(
		"Content-Type",
		"application/json",
	)

	request.Header.Set(
		"X-Test-Request",
		"preserve-me",
	)

	response, err := client.Do(request)

	if err != nil {
		t.Fatalf("gateway request failed: %v", err)
	}

	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)

	if err != nil {
		t.Fatalf("cannot read gateway response: %v", err)
	}

	// ---------------------------------------------
	// Downstream HTTP assertions.
	// ---------------------------------------------

	if response.StatusCode != http.StatusOK {
		t.Fatalf(
			"unexpected gateway status: %d\nbody: %s",
			response.StatusCode,
			body,
		)
	}

	if response.Header.Get("Content-Type") !=
		"application/json" {
		t.Error("response content type was modified")
	}

	if bytes.Equal(body, []byte(upstreamBody)) {
		t.Fatal("expected response transformation")
	}

	if response.ContentLength != int64(len(body)) {
		t.Errorf(
			"content length mismatch: want %d, got %d",
			len(body),
			response.ContentLength,
		)
	}

	if response.Header.Get("Content-Length") !=
		strconv.Itoa(len(body)) {
		t.Error("incorrect Content-Length header")
	}

	if len(response.TransferEncoding) != 0 {
		t.Errorf(
			"unexpected transfer encoding: %v",
			response.TransferEncoding,
		)
	}

	if response.Header.Get("X-Upstream-Metadata") !=
		"preserve-me" {
		t.Error("upstream metadata header was not preserved")
	}

	for _, name := range []string{
		"ETag",
		"Content-Digest",
		"Accept-Ranges",
	} {
		if _, exists := response.Header[http.CanonicalHeaderKey(name)]; exists {
			t.Errorf(
				"stale response header was preserved: %s",
				name,
			)
		}
	}

	// ---------------------------------------------
	// JSON transformation assertions.
	// ---------------------------------------------

	assertTransformedResponse(
		t,
		[]byte(upstreamBody),
		body,
		[]int{0},
	)

	// ---------------------------------------------
	// Upstream interaction assertions.
	// ---------------------------------------------

	if count := upstreamRequests.Load(); count != 1 {
		t.Errorf(
			"expected one upstream request, got %d",
			count,
		)
	}
}

func TestGatewayEndToEndNormalizationPolicy(t *testing.T) {
	const namedBash = `{
		"type":"function",
		"function":{"name":"bash"}
	}`

	const namedOther = `{
		"type":"function",
		"function":{"name":"other"}
	}`

	tests := []struct {
		name          string
		mode          NormalizationMode
		toolChoice    string
		stream        bool
		wantTransform bool
	}{
		// Disabled mode.

		{
			name: "Disabled_omitted",
			mode: NormalizationDisabled,
		},
		{
			name:       "Disabled_auto",
			mode:       NormalizationDisabled,
			toolChoice: `"auto"`,
		},
		{
			name:       "Disabled_required",
			mode:       NormalizationDisabled,
			toolChoice: `"required"`,
		},
		{
			name:       "Disabled_none",
			mode:       NormalizationDisabled,
			toolChoice: `"none"`,
		},
		{
			name:       "Disabled_named_bash",
			mode:       NormalizationDisabled,
			toolChoice: namedBash,
		},
		{
			name:       "Disabled_named_other",
			mode:       NormalizationDisabled,
			toolChoice: namedOther,
		},

		// Strict mode.

		{
			name: "Strict_omitted",
			mode: NormalizationStrict,
		},
		{
			name:       "Strict_auto",
			mode:       NormalizationStrict,
			toolChoice: `"auto"`,
		},
		{
			name:          "Strict_required",
			mode:          NormalizationStrict,
			toolChoice:    `"required"`,
			wantTransform: true,
		},
		{
			name:       "Strict_none",
			mode:       NormalizationStrict,
			toolChoice: `"none"`,
		},
		{
			name:          "Strict_named_bash",
			mode:          NormalizationStrict,
			toolChoice:    namedBash,
			wantTransform: true,
		},
		{
			name:       "Strict_named_other",
			mode:       NormalizationStrict,
			toolChoice: namedOther,
		},

		// Compatibility mode.

		{
			name:          "Compatibility_omitted",
			mode:          NormalizationCompatibility,
			wantTransform: true,
		},
		{
			name:          "Compatibility_auto",
			mode:          NormalizationCompatibility,
			toolChoice:    `"auto"`,
			wantTransform: true,
		},
		{
			name:          "Compatibility_required",
			mode:          NormalizationCompatibility,
			toolChoice:    `"required"`,
			wantTransform: true,
		},
		{
			name:       "Compatibility_none",
			mode:       NormalizationCompatibility,
			toolChoice: `"none"`,
		},
		{
			name:          "Compatibility_named_bash",
			mode:          NormalizationCompatibility,
			toolChoice:    namedBash,
			wantTransform: true,
		},
		{
			name:       "Compatibility_named_other",
			mode:       NormalizationCompatibility,
			toolChoice: namedOther,
		},

		// Streaming restrictions.

		{
			name:       "Strict_streaming",
			mode:       NormalizationStrict,
			toolChoice: `"required"`,
			stream:     true,
		},
		{
			name:       "Compatibility_streaming",
			mode:       NormalizationCompatibility,
			toolChoice: `"required"`,
			stream:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			// -------------------------------------
			// Prepare the client request.
			// -------------------------------------

			var requestFields map[string]json.RawMessage

			if err := json.Unmarshal(
				[]byte(gatewayTestRequestBody),
				&requestFields,
			); err != nil {
				t.Fatalf(
					"cannot decode request fixture: %v",
					err,
				)
			}

			if tt.toolChoice == "" {
				delete(requestFields, "tool_choice")
			} else {
				requestFields["tool_choice"] =
					json.RawMessage(tt.toolChoice)
			}

			requestFields["stream"] =
				json.RawMessage(strconv.FormatBool(tt.stream))

			requestBody, err := json.Marshal(requestFields)

			if err != nil {
				t.Fatalf(
					"cannot encode request fixture: %v",
					err,
				)
			}

			// -------------------------------------
			// Simulated upstream server.
			// -------------------------------------

			var upstreamRequests atomic.Int32

			upstreamServer := httptest.NewServer(
				http.HandlerFunc(func(
					w http.ResponseWriter,
					r *http.Request,
				) {
					upstreamRequests.Add(1)

					if r.Method != http.MethodPost {
						t.Errorf(
							"unexpected upstream method: %s",
							r.Method,
						)
					}

					if r.URL.Path != "/v1/chat/completions" {
						t.Errorf(
							"unexpected upstream path: %s",
							r.URL.Path,
						)
					}

					body, err := io.ReadAll(r.Body)

					if err != nil {
						t.Errorf(
							"cannot read upstream request: %v",
							err,
						)

						http.Error(
							w,
							"Cannot read request",
							http.StatusBadRequest,
						)

						return
					}

					if !bytes.Equal(body, requestBody) {
						t.Error("forwarded request body was modified")
					}

					w.Header().Set(
						"Content-Type",
						"application/json",
					)

					w.Header().Set(
						"Content-Length",
						strconv.Itoa(len(gatewayTestUpstreamBody)),
					)

					w.Header().Set(
						"ETag",
						`"original-representation"`,
					)

					w.Header().Set(
						"X-Upstream-Metadata",
						"preserve-me",
					)

					w.WriteHeader(http.StatusOK)

					if _, err := io.WriteString(
						w,
						gatewayTestUpstreamBody,
					); err != nil {
						t.Errorf(
							"cannot write upstream response: %v",
							err,
						)
					}
				}),
			)

			defer upstreamServer.Close()

			// -------------------------------------
			// Production gateway.
			// -------------------------------------

			upstreamURL, err := url.Parse(
				upstreamServer.URL,
			)

			if err != nil {
				t.Fatalf(
					"cannot parse upstream URL: %v",
					err,
				)
			}

			gatewayServer := httptest.NewServer(
				newGatewayHandler(upstreamURL, tt.mode),
			)

			defer gatewayServer.Close()

			// -------------------------------------
			// Downstream HTTP client.
			// -------------------------------------

			client := gatewayServer.Client()
			client.Timeout = 5 * time.Second

			request, err := http.NewRequest(
				http.MethodPost,
				gatewayServer.URL+"/v1/chat/completions",
				bytes.NewReader(requestBody),
			)

			if err != nil {
				t.Fatalf(
					"cannot create request: %v",
					err,
				)
			}

			request.Header.Set(
				"Content-Type",
				"application/json",
			)

			response, err := client.Do(request)

			if err != nil {
				t.Fatalf(
					"gateway request failed: %v",
					err,
				)
			}

			defer response.Body.Close()

			body, err := io.ReadAll(response.Body)

			if err != nil {
				t.Fatalf(
					"cannot read gateway response: %v",
					err,
				)
			}

			// -------------------------------------
			// Common HTTP assertions.
			// -------------------------------------

			if response.StatusCode != http.StatusOK {
				t.Fatalf(
					"unexpected response status: %d\nbody: %s",
					response.StatusCode,
					body,
				)
			}

			if response.Header.Get("Content-Type") !=
				"application/json" {
				t.Error("response content type was modified")
			}

			if response.ContentLength != int64(len(body)) {
				t.Error("response content length mismatch")
			}

			if response.Header.Get("Content-Length") !=
				strconv.Itoa(len(body)) {
				t.Error("incorrect Content-Length header")
			}

			if response.Header.Get("X-Upstream-Metadata") !=
				"preserve-me" {
				t.Error("upstream metadata was not preserved")
			}

			if count := upstreamRequests.Load(); count != 1 {
				t.Errorf(
					"expected one upstream request, got %d",
					count,
				)
			}

			// -------------------------------------
			// Successful transformation.
			// -------------------------------------

			if tt.wantTransform {
				if bytes.Equal(
					body,
					[]byte(gatewayTestUpstreamBody),
				) {
					t.Fatal("expected response transformation")
				}

				if _, exists := response.Header["Etag"]; exists {
					t.Error("stale ETag was preserved")
				}

				assertTransformedResponse(
					t,
					[]byte(gatewayTestUpstreamBody),
					body,
					[]int{0},
				)

				return
			}

			// -------------------------------------
			// Original response preservation.
			// -------------------------------------

			if !bytes.Equal(
				body,
				[]byte(gatewayTestUpstreamBody),
			) {
				t.Errorf(
					"original response changed:\nwant: %s\ngot:  %s",
					gatewayTestUpstreamBody,
					body,
				)
			}

			if response.Header.Get("ETag") !=
				`"original-representation"` {
				t.Error("original ETag was modified")
			}

			if response.ContentLength !=
				int64(len(gatewayTestUpstreamBody)) {
				t.Error("original content length was modified")
			}
		})
	}
}

func TestGatewayEndToEndHTTPSafeguards(t *testing.T) {
	const ordinaryBody = `{
		"id":"chatcmpl-test",
		"model":"qwen",
		"choices":[{
			"index":0,
			"finish_reason":"stop",
			"message":{
				"role":"assistant",
				"content":"Hello, my friend."
			}
		}]
	}`

	const nativeBody = `{
		"id":"chatcmpl-test",
		"model":"qwen",
		"choices":[{
			"index":0,
			"finish_reason":"tool_calls",
			"message":{
				"role":"assistant",
				"content":null,
				"tool_calls":[{
					"id":"call_existing",
					"type":"function",
					"function":{
						"name":"bash",
						"arguments":"{\"command\":\"ls -la\"}"
					}
				}]
			}
		}]
	}`

	tests := []struct {
		name           string
		requestHeader  http.Header
		responseHeader http.Header
		status         int
		body           string
		wantTransform  bool
	}{
		{
			name:          "Ordinary_response",
			wantTransform: true,
		},
		{
			name: "Permitted_cache_directives",
			requestHeader: http.Header{
				"Cache-Control": {"no-cache"},
			},
			responseHeader: http.Header{
				"Cache-Control": {"private, max-age=60"},
			},
			wantTransform: true,
		},
		{
			name: "Request_no_transform",
			requestHeader: http.Header{
				"Cache-Control": {"no-transform"},
			},
		},
		{
			name: "Response_no_transform",
			responseHeader: http.Header{
				"Cache-Control": {"private, no-transform"},
			},
		},
		{
			name: "Malformed_response_cache_control",
			responseHeader: http.Header{
				"Cache-Control": {`extension="unterminated`},
			},
		},
		{
			name: "Signed_response",
			responseHeader: http.Header{
				"Signature": {"sig1=:YWJj:"},
			},
		},
		{
			name: "Signature_input",
			responseHeader: http.Header{
				"Signature-Input": {
					`sig1=("content-digest")`,
				},
			},
		},
		{
			name: "Content_range",
			responseHeader: http.Header{
				"Content-Range": {"bytes 0-99/1000"},
			},
		},
		{
			name:   "Upstream_bad_request",
			status: http.StatusBadRequest,
		},
		{
			name:   "Upstream_internal_server_error",
			status: http.StatusInternalServerError,
		},
		{
			name: "Non_JSON_content_type",
			responseHeader: http.Header{
				"Content-Type": {"text/plain"},
			},
		},
		{
			name: "Ordinary_assistant_text",
			body: ordinaryBody,
		},
		{
			name: "Existing_native_tool_call",
			body: nativeBody,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			// -------------------------------------
			// Prepare the upstream response.
			// -------------------------------------

			upstreamBody := tt.body

			if upstreamBody == "" {
				upstreamBody = gatewayTestUpstreamBody
			}

			status := tt.status

			if status == 0 {
				status = http.StatusOK
			}

			expectedHeaders := tt.responseHeader.Clone()

			if expectedHeaders == nil {
				expectedHeaders = make(http.Header)
			}

			if expectedHeaders.Get("Content-Type") == "" {
				expectedHeaders.Set(
					"Content-Type",
					"application/json",
				)
			}

			expectedHeaders.Set(
				"Content-Length",
				strconv.Itoa(len(upstreamBody)),
			)

			expectedHeaders.Set(
				"ETag",
				`"original-representation"`,
			)

			expectedHeaders.Set(
				"Content-Digest",
				"sha-256=:example:",
			)

			expectedHeaders.Set(
				"Accept-Ranges",
				"bytes",
			)

			expectedHeaders.Set(
				"X-Upstream-Metadata",
				"preserve-me",
			)

			// -------------------------------------
			// Simulated upstream.
			// -------------------------------------

			var upstreamRequests atomic.Int32

			upstreamServer := httptest.NewServer(
				http.HandlerFunc(func(
					w http.ResponseWriter,
					r *http.Request,
				) {
					upstreamRequests.Add(1)

					if r.Method != http.MethodPost {
						t.Errorf(
							"unexpected upstream method: %s",
							r.Method,
						)
					}

					if r.URL.Path != "/v1/chat/completions" {
						t.Errorf(
							"unexpected upstream path: %s",
							r.URL.Path,
						)
					}

					body, err := io.ReadAll(r.Body)

					if err != nil {
						t.Errorf(
							"cannot read upstream request: %v",
							err,
						)

						http.Error(
							w,
							"Cannot read request",
							http.StatusBadRequest,
						)

						return
					}

					if !bytes.Equal(
						body,
						[]byte(gatewayTestRequestBody),
					) {
						t.Error("forwarded request body changed")
					}

					for name, values := range tt.requestHeader {
						got := r.Header.Values(name)

						if !slices.Equal(got, values) {
							t.Errorf(
								"request header %s: want %v, got %v",
								name,
								values,
								got,
							)
						}
					}

					for name, values := range expectedHeaders {
						for _, value := range values {
							w.Header().Add(name, value)
						}
					}

					w.WriteHeader(status)

					if _, err := io.WriteString(
						w,
						upstreamBody,
					); err != nil {
						t.Errorf(
							"cannot write upstream response: %v",
							err,
						)
					}
				}),
			)

			defer upstreamServer.Close()

			// -------------------------------------
			// Production gateway.
			// -------------------------------------

			upstreamURL, err := url.Parse(upstreamServer.URL)

			if err != nil {
				t.Fatalf("cannot parse upstream URL: %v", err)
			}

			gatewayServer := httptest.NewServer(
				newGatewayHandler(
					upstreamURL,
					NormalizationCompatibility,
				),
			)

			defer gatewayServer.Close()

			// -------------------------------------
			// Downstream HTTP client.
			// -------------------------------------

			client := gatewayServer.Client()
			client.Timeout = 5 * time.Second

			request, err := http.NewRequest(
				http.MethodPost,
				gatewayServer.URL+"/v1/chat/completions",
				strings.NewReader(gatewayTestRequestBody),
			)

			if err != nil {
				t.Fatalf("cannot create request: %v", err)
			}

			request.Header.Set(
				"Content-Type",
				"application/json",
			)

			for name, values := range tt.requestHeader {
				for _, value := range values {
					request.Header.Add(name, value)
				}
			}

			response, err := client.Do(request)

			if err != nil {
				t.Fatalf("gateway request failed: %v", err)
			}

			defer response.Body.Close()

			body, err := io.ReadAll(response.Body)

			if err != nil {
				t.Fatalf("cannot read gateway response: %v", err)
			}

			// -------------------------------------
			// Common assertions.
			// -------------------------------------

			if response.StatusCode != status {
				t.Errorf(
					"status: want %d, got %d",
					status,
					response.StatusCode,
				)
			}

			if response.ContentLength != int64(len(body)) {
				t.Error("response content length mismatch")
			}

			if len(response.TransferEncoding) != 0 {
				t.Errorf(
					"unexpected transfer encoding: %v",
					response.TransferEncoding,
				)
			}

			if count := upstreamRequests.Load(); count != 1 {
				t.Errorf(
					"expected one upstream request, got %d",
					count,
				)
			}

			// -------------------------------------
			// Expected response metadata.
			// -------------------------------------

			wantHeaders := expectedHeaders.Clone()

			if tt.wantTransform {
				wantHeaders.Set(
					"Content-Length",
					strconv.Itoa(len(body)),
				)

				for _, name := range []string{
					"ETag",
					"Content-Digest",
					"Accept-Ranges",
				} {
					wantHeaders.Del(name)

					if _, exists := response.Header[http.CanonicalHeaderKey(name)]; exists {
						t.Errorf(
							"stale header preserved: %s",
							name,
						)
					}
				}
			}

			for name, values := range wantHeaders {
				got := response.Header.Values(name)

				if !slices.Equal(got, values) {
					t.Errorf(
						"response header %s: want %v, got %v",
						name,
						values,
						got,
					)
				}
			}

			// -------------------------------------
			// Body assertions.
			// -------------------------------------

			if tt.wantTransform {
				if bytes.Equal(body, []byte(upstreamBody)) {
					t.Fatal("expected response transformation")
				}

				assertTransformedResponse(
					t,
					[]byte(upstreamBody),
					body,
					[]int{0},
				)

				return
			}

			if !bytes.Equal(body, []byte(upstreamBody)) {
				t.Errorf(
					"protected response changed:\nwant: %s\ngot:  %s",
					upstreamBody,
					body,
				)
			}
		})
	}
}

func TestGatewayEndToEndChunkedResponse(t *testing.T) {
	const upstreamBody = gatewayTestUpstreamBody

	var upstreamRequests atomic.Int32

	// ---------------------------------------------
	// Simulated chunked upstream response.
	// ---------------------------------------------

	upstreamServer := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			upstreamRequests.Add(1)

			body, err := io.ReadAll(r.Body)

			if err != nil {
				t.Errorf(
					"cannot read upstream request: %v",
					err,
				)

				http.Error(
					w,
					"Cannot read request",
					http.StatusBadRequest,
				)

				return
			}

			if !bytes.Equal(
				body,
				[]byte(gatewayTestRequestBody),
			) {
				t.Error("forwarded request body changed")
			}

			flusher, ok := w.(http.Flusher)

			if !ok {
				t.Error("upstream does not support flushing")

				http.Error(
					w,
					"Flushing unavailable",
					http.StatusInternalServerError,
				)

				return
			}

			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			w.Header().Set(
				"ETag",
				`"original-representation"`,
			)

			w.Header().Set(
				"X-Upstream-Metadata",
				"preserve-me",
			)

			w.WriteHeader(http.StatusOK)

			// Force the headers to be transmitted
			// without an automatically calculated length.

			flusher.Flush()

			const chunkSize = 64

			for offset := 0; offset < len(upstreamBody); {
				end := min(
					offset+chunkSize,
					len(upstreamBody),
				)

				if _, err := io.WriteString(
					w,
					upstreamBody[offset:end],
				); err != nil {
					t.Errorf(
						"cannot write upstream chunk: %v",
						err,
					)

					return
				}

				flusher.Flush()

				offset = end
			}
		}),
	)

	defer upstreamServer.Close()

	// ---------------------------------------------
	// Verify actual upstream HTTP framing.
	// ---------------------------------------------

	directClient := upstreamServer.Client()
	directClient.Timeout = 5 * time.Second

	directResponse, err := directClient.Post(
		upstreamServer.URL+"/v1/chat/completions",
		"application/json",
		strings.NewReader(gatewayTestRequestBody),
	)

	if err != nil {
		t.Fatalf("direct upstream request failed: %v", err)
	}

	directBody, err := io.ReadAll(directResponse.Body)

	directResponse.Body.Close()

	if err != nil {
		t.Fatalf("cannot read direct response: %v", err)
	}

	if directResponse.StatusCode != http.StatusOK {
		t.Fatalf(
			"unexpected direct response status: %d",
			directResponse.StatusCode,
		)
	}

	if directResponse.ContentLength != -1 {
		t.Errorf(
			"expected unknown upstream content length, got %d",
			directResponse.ContentLength,
		)
	}

	if !slices.Equal(
		directResponse.TransferEncoding,
		[]string{"chunked"},
	) {
		t.Errorf(
			"expected chunked upstream response, got %v",
			directResponse.TransferEncoding,
		)
	}

	if !bytes.Equal(directBody, []byte(upstreamBody)) {
		t.Fatal("direct upstream response body changed")
	}

	// ---------------------------------------------
	// Production gateway.
	// ---------------------------------------------

	upstreamURL, err := url.Parse(upstreamServer.URL)

	if err != nil {
		t.Fatalf("cannot parse upstream URL: %v", err)
	}

	gatewayServer := httptest.NewServer(
		newGatewayHandler(
			upstreamURL,
			NormalizationCompatibility,
		),
	)

	defer gatewayServer.Close()

	// ---------------------------------------------
	// Downstream HTTP client.
	// ---------------------------------------------

	client := gatewayServer.Client()
	client.Timeout = 5 * time.Second

	response, err := client.Post(
		gatewayServer.URL+"/v1/chat/completions",
		"application/json",
		strings.NewReader(gatewayTestRequestBody),
	)

	if err != nil {
		t.Fatalf("gateway request failed: %v", err)
	}

	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)

	if err != nil {
		t.Fatalf("cannot read gateway response: %v", err)
	}

	// ---------------------------------------------
	// Downstream HTTP assertions.
	// ---------------------------------------------

	if response.StatusCode != http.StatusOK {
		t.Fatalf(
			"unexpected response status: %d",
			response.StatusCode,
		)
	}

	if response.Header.Get("Content-Type") !=
		"application/json" {
		t.Error("response content type changed")
	}

	if response.ContentLength != int64(len(body)) {
		t.Errorf(
			"content length: want %d, got %d",
			len(body),
			response.ContentLength,
		)
	}

	if response.Header.Get("Content-Length") !=
		strconv.Itoa(len(body)) {
		t.Error("incorrect Content-Length header")
	}

	if len(response.TransferEncoding) != 0 {
		t.Errorf(
			"unexpected downstream transfer encoding: %v",
			response.TransferEncoding,
		)
	}

	if _, exists := response.Header["Etag"]; exists {
		t.Error("stale ETag was preserved")
	}

	if response.Header.Get("X-Upstream-Metadata") !=
		"preserve-me" {
		t.Error("upstream metadata was not preserved")
	}

	if bytes.Equal(body, []byte(upstreamBody)) {
		t.Fatal("expected response transformation")
	}

	assertTransformedResponse(
		t,
		[]byte(upstreamBody),
		body,
		[]int{0},
	)

	// One direct verification request and
	// one request through the gateway.

	if count := upstreamRequests.Load(); count != 2 {
		t.Errorf(
			"expected two upstream requests, got %d",
			count,
		)
	}
}

func TestGatewayEndToEndTrailers(t *testing.T) {
	tests := []struct {
		name      string
		announced []string
		trailers  http.Header
	}{
		{
			name:      "Announced_content_digest",
			announced: []string{"Content-Digest"},
			trailers: http.Header{
				"Content-Digest": {"sha-256=:example:"},
			},
		},
		{
			name:      "Announced_unrelated_trailer",
			announced: []string{"X-Upstream-Trailer"},
			trailers: http.Header{
				"X-Upstream-Trailer": {"preserve-me"},
			},
		},
		{
			name: "Multiple_announced_trailers",
			announced: []string{
				"Content-Digest",
				"X-Upstream-Trailer",
			},
			trailers: http.Header{
				"Content-Digest": {"sha-256=:example:"},
				"X-Upstream-Trailer": {
					"first",
					"second",
				},
			},
		},
		{
			name:      "Announced_trailer_without_value",
			announced: []string{"Content-Digest"},
		},
		{
			name: "Unannounced_content_digest",
			trailers: http.Header{
				"Content-Digest": {"sha-256=:example:"},
			},
		},
		{
			name: "Unannounced_unrelated_trailer",
			trailers: http.Header{
				"X-Upstream-Trailer": {"preserve-me"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const upstreamBody = gatewayTestUpstreamBody

			var upstreamRequests atomic.Int32

			// -------------------------------------
			// Simulated upstream server.
			// -------------------------------------

			upstreamServer := httptest.NewServer(
				http.HandlerFunc(func(
					w http.ResponseWriter,
					r *http.Request,
				) {
					upstreamRequests.Add(1)

					body, err := io.ReadAll(r.Body)

					if err != nil {
						t.Errorf(
							"cannot read upstream request: %v",
							err,
						)

						http.Error(
							w,
							"Cannot read request",
							http.StatusBadRequest,
						)

						return
					}

					if !bytes.Equal(
						body,
						[]byte(gatewayTestRequestBody),
					) {
						t.Error("forwarded request body changed")
					}

					flusher, ok := w.(http.Flusher)

					if !ok {
						t.Error("upstream flushing unavailable")

						http.Error(
							w,
							"Flushing unavailable",
							http.StatusInternalServerError,
						)

						return
					}

					w.Header().Set(
						"Content-Type",
						"application/json",
					)

					w.Header().Set(
						"ETag",
						`"original-representation"`,
					)

					w.Header().Set(
						"X-Upstream-Metadata",
						"preserve-me",
					)

					// Announce known trailer names.

					for _, name := range tt.announced {
						w.Header().Add("Trailer", name)
					}

					w.WriteHeader(http.StatusOK)

					flusher.Flush()

					if _, err := io.WriteString(
						w,
						upstreamBody,
					); err != nil {
						t.Errorf(
							"cannot write upstream body: %v",
							err,
						)

						return
					}

					flusher.Flush()

					// Populate trailing metadata.

					for name, values := range tt.trailers {
						key := name

						if !slices.Contains(
							tt.announced,
							name,
						) {
							key = http.TrailerPrefix + name
						}

						for _, value := range values {
							w.Header().Add(key, value)
						}
					}
				}),
			)

			defer upstreamServer.Close()

			// -------------------------------------
			// Verify upstream preconditions.
			// -------------------------------------

			directClient := upstreamServer.Client()
			directClient.Timeout = 5 * time.Second

			directResponse, err := directClient.Post(
				upstreamServer.URL+"/v1/chat/completions",
				"application/json",
				strings.NewReader(gatewayTestRequestBody),
			)

			if err != nil {
				t.Fatalf(
					"direct upstream request failed: %v",
					err,
				)
			}

			defer directResponse.Body.Close()

			if directResponse.StatusCode != http.StatusOK {
				t.Fatalf(
					"unexpected upstream status: %d",
					directResponse.StatusCode,
				)
			}

			if !slices.Equal(
				directResponse.TransferEncoding,
				[]string{"chunked"},
			) {
				t.Fatal("upstream response is not chunked")
			}

			// Inspect trailers before reading the body.

			for _, name := range tt.announced {
				key := http.CanonicalHeaderKey(name)

				values, exists := directResponse.Trailer[key]

				if !exists {
					t.Errorf(
						"announced trailer missing: %s",
						name,
					)
				}

				if len(values) != 0 {
					t.Errorf(
						"premature trailer values: %s=%v",
						name,
						values,
					)
				}
			}

			for name := range tt.trailers {
				if slices.Contains(tt.announced, name) {
					continue
				}

				key := http.CanonicalHeaderKey(name)

				if _, exists := directResponse.Trailer[key]; exists {
					t.Errorf(
						"unannounced trailer visible before EOF: %s",
						name,
					)
				}
			}

			directBody, err := io.ReadAll(
				directResponse.Body,
			)

			if err != nil {
				t.Fatalf(
					"cannot read direct response: %v",
					err,
				)
			}

			if !bytes.Equal(
				directBody,
				[]byte(upstreamBody),
			) {
				t.Fatal("direct response body changed")
			}

			// Construct expected trailer metadata.

			expectedTrailers := make(http.Header)

			for _, name := range tt.announced {
				key := http.CanonicalHeaderKey(name)
				expectedTrailers[key] = nil
			}

			for name, values := range tt.trailers {
				key := http.CanonicalHeaderKey(name)
				expectedTrailers[key] = slices.Clone(values)
			}

			if len(directResponse.Trailer) !=
				len(expectedTrailers) {
				t.Errorf(
					"upstream trailers: want %v, got %v",
					expectedTrailers,
					directResponse.Trailer,
				)
			}

			for name, values := range expectedTrailers {
				got, exists := directResponse.Trailer[name]

				if !exists || !slices.Equal(got, values) {
					t.Errorf(
						"upstream trailer %s: want %v, got %v",
						name,
						values,
						got,
					)
				}
			}

			// -------------------------------------
			// Production gateway.
			// -------------------------------------

			upstreamURL, err := url.Parse(
				upstreamServer.URL,
			)

			if err != nil {
				t.Fatalf("cannot parse upstream URL: %v", err)
			}

			gatewayServer := httptest.NewServer(
				newGatewayHandler(
					upstreamURL,
					NormalizationCompatibility,
				),
			)

			defer gatewayServer.Close()

			// -------------------------------------
			// Downstream HTTP client.
			// -------------------------------------

			client := gatewayServer.Client()
			client.Timeout = 5 * time.Second

			response, err := client.Post(
				gatewayServer.URL+"/v1/chat/completions",
				"application/json",
				strings.NewReader(gatewayTestRequestBody),
			)

			if err != nil {
				t.Fatalf("gateway request failed: %v", err)
			}

			defer response.Body.Close()

			body, err := io.ReadAll(response.Body)

			if err != nil {
				t.Fatalf(
					"cannot read gateway response: %v",
					err,
				)
			}

			// -------------------------------------
			// Response preservation assertions.
			// -------------------------------------

			if response.StatusCode != http.StatusOK {
				t.Errorf(
					"unexpected response status: %d",
					response.StatusCode,
				)
			}

			if !bytes.Equal(body, []byte(upstreamBody)) {
				t.Error("response containing trailers was transformed")
			}

			if response.Header.Get("Content-Type") !=
				"application/json" {
				t.Error("response content type changed")
			}

			if response.Header.Get("ETag") !=
				`"original-representation"` {
				t.Error("original ETag was not preserved")
			}

			if response.Header.Get("X-Upstream-Metadata") !=
				"preserve-me" {
				t.Error("upstream metadata was not preserved")
			}

			if response.ContentLength != -1 {
				t.Errorf(
					"expected unknown content length, got %d",
					response.ContentLength,
				)
			}

			if !slices.Equal(
				response.TransferEncoding,
				[]string{"chunked"},
			) {
				t.Errorf(
					"expected chunked downstream response, got %v",
					response.TransferEncoding,
				)
			}

			// -------------------------------------
			// Trailer preservation assertions.
			// -------------------------------------

			if len(response.Trailer) != len(expectedTrailers) {
				t.Errorf(
					"downstream trailers: want %v, got %v",
					expectedTrailers,
					response.Trailer,
				)
			}

			for name, values := range expectedTrailers {
				got, exists := response.Trailer[name]

				if !exists || !slices.Equal(got, values) {
					t.Errorf(
						"downstream trailer %s: want %v, got %v",
						name,
						values,
						got,
					)
				}

				key := http.CanonicalHeaderKey(name)

				if _, exists := response.Header[key]; exists {
					t.Errorf(
						"trailer became an ordinary header: %s",
						name,
					)
				}
			}

			if count := upstreamRequests.Load(); count != 2 {
				t.Errorf(
					"expected two upstream requests, got %d",
					count,
				)
			}
		})
	}
}

func TestGatewayEndToEndCompression(t *testing.T) {
	var compressed bytes.Buffer

	writer := gzip.NewWriter(&compressed)

	if _, err := io.WriteString(
		writer,
		gatewayTestUpstreamBody,
	); err != nil {
		t.Fatalf("cannot compress fixture: %v", err)
	}

	if err := writer.Close(); err != nil {
		t.Fatalf("cannot finalize gzip fixture: %v", err)
	}

	compressedBody := compressed.Bytes()

	tests := []struct {
		name           string
		acceptEncoding string
		forceGzip      bool
		negotiateGzip  bool
		wantCompressed bool
	}{
		{
			name:          "Implicit_negotiation",
			negotiateGzip: true,
		},
		{
			name:           "Explicit_negotiation",
			acceptEncoding: "gzip",
			negotiateGzip:  true,
			wantCompressed: true,
		},
		{
			name:           "Unexpected_compression",
			forceGzip:      true,
			wantCompressed: true,
		},
		{
			name:           "Compression_declined",
			acceptEncoding: "gzip",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var upstreamRequests atomic.Int32

			upstreamServer := httptest.NewServer(
				http.HandlerFunc(func(
					w http.ResponseWriter,
					r *http.Request,
				) {
					upstreamRequests.Add(1)

					encoding := r.Header.Get(
						"Accept-Encoding",
					)

					if encoding != tt.acceptEncoding {
						t.Errorf(
							"upstream Accept-Encoding: want %q, got %q",
							tt.acceptEncoding,
							encoding,
						)
					}

					body, err := io.ReadAll(r.Body)

					if err != nil {
						t.Errorf(
							"cannot read request: %v",
							err,
						)

						http.Error(
							w,
							"Cannot read request",
							http.StatusBadRequest,
						)

						return
					}

					if string(body) != gatewayTestRequestBody {
						t.Error("upstream request body changed")
					}

					responseBody := []byte(
						gatewayTestUpstreamBody,
					)

					useGzip := tt.forceGzip ||
						(tt.negotiateGzip && encoding == "gzip")

					if useGzip {
						responseBody = compressedBody

						w.Header().Set(
							"Content-Encoding",
							"gzip",
						)
					}

					w.Header().Set(
						"Content-Type",
						"application/json",
					)

					w.Header().Set(
						"Content-Length",
						strconv.Itoa(len(responseBody)),
					)

					w.Header().Set(
						"ETag",
						`"original-representation"`,
					)

					w.Header().Set(
						"X-Upstream-Metadata",
						"preserve-me",
					)

					w.WriteHeader(http.StatusOK)

					if _, err := w.Write(responseBody); err != nil {
						t.Errorf(
							"cannot write response: %v",
							err,
						)
					}
				}),
			)

			defer upstreamServer.Close()

			upstreamURL, err := url.Parse(
				upstreamServer.URL,
			)

			if err != nil {
				t.Fatal(err)
			}

			gatewayServer := httptest.NewServer(
				newGatewayHandler(
					upstreamURL,
					NormalizationCompatibility,
				),
			)

			defer gatewayServer.Close()

			transport := http.DefaultTransport.(*http.Transport).Clone()

			transport.DisableCompression = true

			defer transport.CloseIdleConnections()

			client := &http.Client{
				Transport: transport,
				Timeout:   5 * time.Second,
			}

			request, err := http.NewRequest(
				http.MethodPost,
				gatewayServer.URL+"/v1/chat/completions",
				strings.NewReader(gatewayTestRequestBody),
			)

			if err != nil {
				t.Fatal(err)
			}

			request.Header.Set(
				"Content-Type",
				"application/json",
			)

			if tt.acceptEncoding != "" {
				request.Header.Set(
					"Accept-Encoding",
					tt.acceptEncoding,
				)
			}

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

			if response.Uncompressed {
				t.Error("test client decompressed response")
			}

			if response.ContentLength != int64(len(body)) {
				t.Error("incorrect response ContentLength")
			}

			if response.Header.Get("Content-Length") !=
				strconv.Itoa(len(body)) {
				t.Error("incorrect Content-Length header")
			}

			if len(response.TransferEncoding) != 0 {
				t.Error("unexpected transfer encoding")
			}

			if response.Header.Get("Content-Type") !=
				"application/json" {
				t.Error("Content-Type changed")
			}

			if response.Header.Get("X-Upstream-Metadata") !=
				"preserve-me" {
				t.Error("upstream metadata changed")
			}

			if tt.wantCompressed {
				if response.Header.Get("Content-Encoding") !=
					"gzip" {
					t.Error("Content-Encoding was not preserved")
				}

				if !bytes.Equal(body, compressedBody) {
					t.Error("compressed representation changed")
				}

				if response.Header.Get("ETag") !=
					`"original-representation"` {
					t.Error("ETag was not preserved")
				}
			} else {
				if response.Header.Get("Content-Encoding") != "" {
					t.Error("unexpected Content-Encoding")
				}

				if _, exists := response.Header["Etag"]; exists {
					t.Error("stale ETag was preserved")
				}

				if bytes.Equal(
					body,
					[]byte(gatewayTestUpstreamBody),
				) {
					t.Error("expected response transformation")
				}

				assertTransformedResponse(
					t,
					[]byte(gatewayTestUpstreamBody),
					body,
					[]int{0},
				)
			}

			if count := upstreamRequests.Load(); count != 1 {
				t.Errorf(
					"expected one upstream request, got %d",
					count,
				)
			}
		})
	}
}

func TestGatewayEndToEndOriginalCacheControl(
	t *testing.T,
) {
	tests := []struct {
		name             string
		cacheControl     []string
		connection       string
		wantCacheControl []string
		wantTransform    bool
	}{
		{
			name: "Ordinary_prohibition",
			cacheControl: []string{
				"no-transform",
			},
			wantCacheControl: []string{
				"no-transform",
			},
		},
		{
			name: "Nominated_prohibition",
			cacheControl: []string{
				"no-transform",
			},
			connection: "Cache-Control",
		},
		{
			name: "Multiple_header_values",
			cacheControl: []string{
				"private",
				"no-transform",
			},
			connection: "Cache-Control",
		},
		{
			name: "Malformed_directive",
			cacheControl: []string{
				`extension="unterminated`,
			},
			connection: "Cache-Control",
		},
		{
			name: "Permitted_directive",
			cacheControl: []string{
				"max-age=60",
			},
			wantCacheControl: []string{
				"max-age=60",
			},
			wantTransform: true,
		},
		{
			name: "Nominated_permitted_directive",
			cacheControl: []string{
				"max-age=60",
			},
			connection:    "Cache-Control",
			wantTransform: true,
		},
		{
			name: "Unrelated_nomination",
			cacheControl: []string{
				"max-age=60",
			},
			connection: "X-Hop-Metadata",
			wantCacheControl: []string{
				"max-age=60",
			},
			wantTransform: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var upstreamRequests atomic.Int32

			upstreamServer := httptest.NewServer(
				http.HandlerFunc(func(
					w http.ResponseWriter,
					r *http.Request,
				) {
					upstreamRequests.Add(1)

					if r.Method != http.MethodPost {
						t.Error("upstream method changed")
					}

					if r.URL.Path != "/v1/chat/completions" {
						t.Error("upstream path changed")
					}

					if !slices.Equal(
						r.Header.Values("Cache-Control"),
						tt.wantCacheControl,
					) {
						t.Errorf(
							"upstream Cache-Control: want %q, got %q",
							tt.wantCacheControl,
							r.Header.Values("Cache-Control"),
						)
					}

					if r.Header.Get("Connection") != "" {
						t.Error("Connection header was forwarded")
					}

					if r.Header.Get("X-Hop-Metadata") != "" {
						t.Error("nominated metadata was forwarded")
					}

					if r.Header.Get("X-End-To-End") !=
						"preserve-me" {
						t.Error("end-to-end metadata changed")
					}

					body, err := io.ReadAll(r.Body)

					if err != nil {
						t.Errorf(
							"cannot read request: %v",
							err,
						)

						http.Error(
							w,
							"Cannot read request",
							http.StatusBadRequest,
						)

						return
					}

					if string(body) != gatewayTestRequestBody {
						t.Error("upstream request body changed")
					}

					w.Header().Set(
						"Content-Type",
						"application/json",
					)

					w.Header().Set(
						"Content-Length",
						strconv.Itoa(len(gatewayTestUpstreamBody)),
					)

					w.Header().Set(
						"ETag",
						`"original-representation"`,
					)

					w.Header().Set(
						"X-Upstream-Metadata",
						"preserve-me",
					)

					w.WriteHeader(http.StatusOK)

					if _, err := io.WriteString(
						w,
						gatewayTestUpstreamBody,
					); err != nil {
						t.Errorf(
							"cannot write response: %v",
							err,
						)
					}
				}),
			)

			defer upstreamServer.Close()

			upstreamURL, err := url.Parse(
				upstreamServer.URL,
			)

			if err != nil {
				t.Fatal(err)
			}

			gatewayServer := httptest.NewServer(
				newGatewayHandler(
					upstreamURL,
					NormalizationCompatibility,
				),
			)

			defer gatewayServer.Close()

			client := gatewayServer.Client()
			client.Timeout = 5 * time.Second

			request, err := http.NewRequest(
				http.MethodPost,
				gatewayServer.URL+"/v1/chat/completions",
				strings.NewReader(gatewayTestRequestBody),
			)

			if err != nil {
				t.Fatal(err)
			}

			request.Header.Set(
				"Content-Type",
				"application/json",
			)

			request.Header.Set(
				"X-End-To-End",
				"preserve-me",
			)

			for _, value := range tt.cacheControl {
				request.Header.Add(
					"Cache-Control",
					value,
				)
			}

			if tt.connection != "" {
				request.Header.Set(
					"Connection",
					tt.connection,
				)
			}

			if tt.connection == "X-Hop-Metadata" {
				request.Header.Set(
					"X-Hop-Metadata",
					"remove-me",
				)
			}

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

			if response.Header.Get("Content-Type") !=
				"application/json" {
				t.Error("Content-Type changed")
			}

			if response.ContentLength != int64(len(body)) {
				t.Error("incorrect response ContentLength")
			}

			if response.Header.Get("Content-Length") !=
				strconv.Itoa(len(body)) {
				t.Error("incorrect Content-Length header")
			}

			if len(response.TransferEncoding) != 0 {
				t.Error("unexpected transfer encoding")
			}

			if response.Header.Get("X-Upstream-Metadata") !=
				"preserve-me" {
				t.Error("upstream metadata changed")
			}

			if tt.wantTransform {
				if bytes.Equal(
					body,
					[]byte(gatewayTestUpstreamBody),
				) {
					t.Error("expected response transformation")
				}

				if _, exists := response.Header["Etag"]; exists {
					t.Error("stale ETag was preserved")
				}

				assertTransformedResponse(
					t,
					[]byte(gatewayTestUpstreamBody),
					body,
					[]int{0},
				)
			} else {
				if !bytes.Equal(
					body,
					[]byte(gatewayTestUpstreamBody),
				) {
					t.Error("protected response body changed")
				}

				if response.Header.Get("ETag") !=
					`"original-representation"` {
					t.Error("original ETag changed")
				}
			}

			if count := upstreamRequests.Load(); count != 1 {
				t.Errorf(
					"expected one upstream request, got %d",
					count,
				)
			}
		})
	}
}

func TestGatewayEndToEndOriginalResponseProtection(t *testing.T) {
	tests := []struct {
		name            string
		headers         http.Header
		removedHeaders  []string
		wantTransformed bool
	}{
		{
			name:            "Ordinary_response",
			wantTransformed: true,
		},
		{
			name: "Ordinary_no_transform",
			headers: http.Header{
				"Cache-Control": {"no-transform"},
			},
		},
		{
			name: "Nominated_no_transform",
			headers: http.Header{
				"Connection":    {"Cache-Control"},
				"Cache-Control": {"no-transform"},
			},
			removedHeaders: []string{
				"Cache-Control",
			},
		},
		{
			name: "Multiple_cache_control_values",
			headers: http.Header{
				"Connection": {"Cache-Control"},
				"Cache-Control": {
					"private",
					"max-age=60, no-transform",
				},
			},
			removedHeaders: []string{
				"Cache-Control",
			},
		},
		{
			name: "Malformed_nominated_cache_control",
			headers: http.Header{
				"Connection": {"Cache-Control"},
				"Cache-Control": {
					`extension="unterminated`,
				},
			},
			removedHeaders: []string{
				"Cache-Control",
			},
		},
		{
			name: "Permitted_nominated_cache_control",
			headers: http.Header{
				"Connection":    {"Cache-Control"},
				"Cache-Control": {"private, max-age=60"},
			},
			removedHeaders: []string{
				"Cache-Control",
			},
			wantTransformed: true,
		},
		{
			name: "Nominated_signature",
			headers: http.Header{
				"Connection": {"Signature"},
				"Signature":  {"sig1=:example:"},
			},
			removedHeaders: []string{
				"Signature",
			},
		},
		{
			name: "Nominated_signature_input",
			headers: http.Header{
				"Connection": {"Signature-Input"},
				"Signature-Input": {
					`sig1=("content-digest")`,
				},
			},
			removedHeaders: []string{
				"Signature-Input",
			},
		},
		{
			name: "Nominated_empty_signature",
			headers: http.Header{
				"Connection": {"Signature"},
				"Signature":  {""},
			},
			removedHeaders: []string{
				"Signature",
			},
		},
		{
			name: "Unrelated_nomination",
			headers: http.Header{
				"Connection":     {"X-Hop-Metadata"},
				"X-Hop-Metadata": {"remove-me"},
			},
			removedHeaders: []string{
				"X-Hop-Metadata",
			},
			wantTransformed: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var upstreamCalls atomic.Int32

			upstream := httptest.NewServer(
				http.HandlerFunc(
					func(w http.ResponseWriter, r *http.Request) {
						upstreamCalls.Add(1)

						if r.Method != http.MethodPost {
							t.Errorf(
								"unexpected method: %q",
								r.Method,
							)
						}

						if r.URL.Path != "/v1/chat/completions" {
							t.Errorf(
								"unexpected path: %q",
								r.URL.Path,
							)
						}

						data, err := io.ReadAll(r.Body)

						if err != nil {
							t.Errorf(
								"cannot read upstream request: %v",
								err,
							)

							w.WriteHeader(
								http.StatusBadRequest,
							)

							return
						}

						if string(data) != gatewayTestRequestBody {
							t.Error("upstream request body changed")
						}

						w.Header().Set(
							"Content-Type",
							"application/json",
						)

						w.Header().Set(
							"Content-Length",
							strconv.Itoa(
								len(gatewayTestUpstreamBody),
							),
						)

						w.Header().Set(
							"ETag",
							`"original-representation"`,
						)

						w.Header().Set(
							"X-Upstream-Metadata",
							"preserve-me",
						)

						for name, values := range tt.headers {
							for _, value := range values {
								w.Header().Add(name, value)
							}
						}

						w.WriteHeader(http.StatusOK)

						if _, err := io.WriteString(
							w,
							gatewayTestUpstreamBody,
						); err != nil {
							t.Errorf(
								"cannot write upstream response: %v",
								err,
							)
						}
					},
				),
			)

			defer upstream.Close()

			upstreamURL, err := url.Parse(upstream.URL)

			if err != nil {
				t.Fatal(err)
			}

			gateway := httptest.NewServer(
				newGatewayHandler(
					upstreamURL,
					NormalizationCompatibility,
				),
			)

			defer gateway.Close()

			client := &http.Client{
				Timeout: 5 * time.Second,
			}

			request, err := http.NewRequest(
				http.MethodPost,
				gateway.URL+"/v1/chat/completions",
				strings.NewReader(gatewayTestRequestBody),
			)

			if err != nil {
				t.Fatal(err)
			}

			request.Header.Set(
				"Content-Type",
				"application/json",
			)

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
				t.Fatalf(
					"want status 200, got %d",
					response.StatusCode,
				)
			}

			if got := response.Header.Get(
				"Content-Type",
			); got != "application/json" {
				t.Errorf(
					"unexpected Content-Type: %q",
					got,
				)
			}

			if got := response.Header.Get(
				"X-Upstream-Metadata",
			); got != "preserve-me" {
				t.Errorf(
					"unexpected upstream metadata: %q",
					got,
				)
			}

			if response.ContentLength != int64(len(body)) {
				t.Errorf(
					"want ContentLength %d, got %d",
					len(body),
					response.ContentLength,
				)
			}

			if got := response.Header.Get(
				"Content-Length",
			); got != strconv.Itoa(len(body)) {
				t.Errorf(
					"unexpected Content-Length: %q",
					got,
				)
			}

			if len(response.TransferEncoding) != 0 {
				t.Errorf(
					"unexpected transfer encoding: %v",
					response.TransferEncoding,
				)
			}

			if _, exists := response.Header["Connection"]; exists {
				t.Error("Connection header was forwarded")
			}

			for _, name := range tt.removedHeaders {
				key := http.CanonicalHeaderKey(name)

				if _, exists := response.Header[key]; exists {
					t.Errorf(
						"connection-nominated header %q was forwarded",
						name,
					)
				}
			}

			for name, values := range tt.headers {
				if name == "Connection" {
					continue
				}

				if slices.Contains(tt.removedHeaders, name) {
					continue
				}

				actual := response.Header.Values(name)

				if !slices.Equal(actual, values) {
					t.Errorf(
						"header %q: want %v, got %v",
						name,
						values,
						actual,
					)
				}
			}

			if tt.wantTransformed {
				if string(body) == gatewayTestUpstreamBody {
					t.Error("eligible response was not transformed")
				}

				if _, exists := response.Header["Etag"]; exists {
					t.Error("stale ETag was retained")
				}

				assertTransformedResponse(
					t,
					[]byte(gatewayTestUpstreamBody),
					body,
					[]int{0},
				)
			} else {
				if string(body) != gatewayTestUpstreamBody {
					t.Error("protected response body changed")
				}

				if got := response.Header.Get(
					"ETag",
				); got != `"original-representation"` {
					t.Errorf(
						"original ETag changed: %q",
						got,
					)
				}
			}

			if calls := upstreamCalls.Load(); calls != 1 {
				t.Errorf(
					"want one upstream call, got %d",
					calls,
				)
			}
		})
	}
}

func TestGatewayEndToEndForwardingRejection(t *testing.T) {
	tests := []struct {
		name            string
		mode            NormalizationMode
		headers         http.Header
		wantRejected    bool
		wantTransformed bool
	}{
		{
			name: "Nominated_encoding",
			mode: NormalizationCompatibility,
			headers: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {"gzip"},
			},
			wantRejected: true,
		},
		{
			name: "Nominated_content_type",
			mode: NormalizationCompatibility,
			headers: http.Header{
				"Connection":   {"Content-Type"},
				"Content-Type": {"application/json"},
			},
			wantRejected: true,
		},
		{
			name: "Nominated_content_range",
			mode: NormalizationCompatibility,
			headers: http.Header{
				"Connection":    {"Content-Range"},
				"Content-Range": {"bytes 0-469/2000"},
			},
			wantRejected: true,
		},
		{
			name: "Nominated_identity_encoding",
			mode: NormalizationCompatibility,
			headers: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {"identity"},
			},
			wantRejected: true,
		},
		{
			name: "Secondary_nonempty_encoding",
			mode: NormalizationCompatibility,
			headers: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {"", "gzip"},
			},
			wantRejected: true,
		},
		{
			name: "Multiple_nominated_headers",
			mode: NormalizationCompatibility,
			headers: http.Header{
				"Connection": {
					"Content-Range, Content-Type, Content-Encoding",
				},
				"Content-Encoding": {"gzip"},
				"Content-Type":     {"application/json"},
				"Content-Range":    {"bytes 0-469/2000"},
			},
			wantRejected: true,
		},
		{
			name: "Forwarding_and_protection_conflict",
			mode: NormalizationCompatibility,
			headers: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {"gzip"},
				"Cache-Control":    {"no-transform"},
				"Signature":        {"sig1=:example:"},
			},
			wantRejected: true,
		},
		{
			name: "Strict_mode_rejection",
			mode: NormalizationStrict,
			headers: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {"gzip"},
			},
			wantRejected: true,
		},
		{
			name: "Disabled_mode_rejection",
			mode: NormalizationDisabled,
			headers: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {"gzip"},
			},
			wantRejected: true,
		},
		{
			name: "Nominated_missing_encoding",
			mode: NormalizationCompatibility,
			headers: http.Header{
				"Connection": {"Content-Encoding"},
			},
			wantTransformed: true,
		},
		{
			name: "Nominated_empty_encoding",
			mode: NormalizationCompatibility,
			headers: http.Header{
				"Connection":       {"Content-Encoding"},
				"Content-Encoding": {""},
			},
			wantTransformed: true,
		},
		{
			name: "Ordinary_identity_encoding",
			mode: NormalizationCompatibility,
			headers: http.Header{
				"Content-Encoding": {"identity"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var upstreamCalls atomic.Int32

			upstream := httptest.NewServer(
				http.HandlerFunc(
					func(w http.ResponseWriter, r *http.Request) {
						upstreamCalls.Add(1)

						if r.Method != http.MethodPost {
							t.Errorf(
								"unexpected method: %q",
								r.Method,
							)
						}

						if r.URL.Path != "/v1/chat/completions" {
							t.Errorf(
								"unexpected path: %q",
								r.URL.Path,
							)
						}

						data, err := io.ReadAll(r.Body)

						if err != nil {
							t.Errorf(
								"cannot read upstream request: %v",
								err,
							)

							w.WriteHeader(
								http.StatusBadRequest,
							)

							return
						}

						if string(data) != gatewayTestRequestBody {
							t.Error("upstream request body changed")
						}

						w.Header().Set(
							"Content-Type",
							"application/json",
						)

						w.Header().Set(
							"Content-Length",
							strconv.Itoa(
								len(gatewayTestUpstreamBody),
							),
						)

						w.Header().Set(
							"ETag",
							`"original-representation"`,
						)

						w.Header().Set(
							"X-Upstream-Metadata",
							"preserve-me",
						)

						for name, values := range tt.headers {
							w.Header().Del(name)

							for _, value := range values {
								w.Header().Add(name, value)
							}
						}

						w.WriteHeader(http.StatusOK)

						if _, err := io.WriteString(
							w,
							gatewayTestUpstreamBody,
						); err != nil {
							t.Errorf(
								"cannot write upstream response: %v",
								err,
							)
						}
					},
				),
			)

			defer upstream.Close()

			upstreamURL, err := url.Parse(upstream.URL)

			if err != nil {
				t.Fatal(err)
			}

			gateway := httptest.NewServer(
				newGatewayHandler(
					upstreamURL,
					tt.mode,
				),
			)

			defer gateway.Close()

			client := &http.Client{
				Timeout: 5 * time.Second,
			}

			request, err := http.NewRequest(
				http.MethodPost,
				gateway.URL+"/v1/chat/completions",
				strings.NewReader(gatewayTestRequestBody),
			)

			if err != nil {
				t.Fatal(err)
			}

			request.Header.Set(
				"Content-Type",
				"application/json",
			)

			response, err := client.Do(request)

			if err != nil {
				t.Fatal(err)
			}

			defer response.Body.Close()

			body, err := io.ReadAll(response.Body)

			if err != nil {
				t.Fatal(err)
			}

			if calls := upstreamCalls.Load(); calls != 1 {
				t.Errorf(
					"want one upstream call, got %d",
					calls,
				)
			}

			if tt.wantRejected {
				if response.StatusCode != http.StatusBadGateway {
					t.Errorf(
						"want status 502, got %d",
						response.StatusCode,
					)
				}

				if len(body) != 0 {
					t.Errorf(
						"unexpected rejection body: %q",
						body,
					)
				}

				forbiddenHeaders := []string{
					"Connection",
					"Content-Encoding",
					"Content-Range",
					"ETag",
					"Cache-Control",
					"Signature",
					"X-Upstream-Metadata",
				}

				for _, name := range forbiddenHeaders {
					key := http.CanonicalHeaderKey(name)

					if _, exists := response.Header[key]; exists {
						t.Errorf(
							"rejected upstream header %q reached client",
							name,
						)
					}
				}

				return
			}

			if response.StatusCode != http.StatusOK {
				t.Fatalf(
					"want status 200, got %d",
					response.StatusCode,
				)
			}

			if got := response.Header.Get(
				"Content-Type",
			); got != "application/json" {
				t.Errorf(
					"unexpected Content-Type: %q",
					got,
				)
			}

			if got := response.Header.Get(
				"X-Upstream-Metadata",
			); got != "preserve-me" {
				t.Errorf(
					"unexpected upstream metadata: %q",
					got,
				)
			}

			if response.ContentLength != int64(len(body)) {
				t.Errorf(
					"want ContentLength %d, got %d",
					len(body),
					response.ContentLength,
				)
			}

			if got := response.Header.Get(
				"Content-Length",
			); got != strconv.Itoa(len(body)) {
				t.Errorf(
					"unexpected Content-Length: %q",
					got,
				)
			}

			if len(response.TransferEncoding) != 0 {
				t.Errorf(
					"unexpected transfer encoding: %v",
					response.TransferEncoding,
				)
			}

			if _, exists := response.Header["Connection"]; exists {
				t.Error("Connection header was forwarded")
			}

			if tt.wantTransformed {
				if string(body) == gatewayTestUpstreamBody {
					t.Error("eligible response was not transformed")
				}

				if _, exists := response.Header["Etag"]; exists {
					t.Error("stale ETag was retained")
				}

				if _, exists := response.Header["Content-Encoding"]; exists {
					t.Error("nominated Content-Encoding was forwarded")
				}

				assertTransformedResponse(
					t,
					[]byte(gatewayTestUpstreamBody),
					body,
					[]int{0},
				)
			} else {
				if string(body) != gatewayTestUpstreamBody {
					t.Error("protected response body changed")
				}

				if got := response.Header.Get(
					"ETag",
				); got != `"original-representation"` {
					t.Errorf(
						"original ETag changed: %q",
						got,
					)
				}

				if got := response.Header.Get(
					"Content-Encoding",
				); got != "identity" {
					t.Errorf(
						"unexpected Content-Encoding: %q",
						got,
					)
				}
			}
		})
	}
}

func TestGatewayEndToEndTruncatedResponse(t *testing.T) {
	completeBody := gatewayTestUpstreamBody

	partialBody := completeBody[:len(completeBody)/2]

	tests := []struct {
		name            string
		body            string
		declaredLength  int
		wantRejected    bool
		wantTransformed bool
	}{
		{
			name:           "Empty_truncated_body",
			declaredLength: len(completeBody),
			wantRejected:   true,
		},
		{
			name:           "Half_representation",
			body:           partialBody,
			declaredLength: len(completeBody),
			wantRejected:   true,
		},
		{
			name:           "Missing_final_byte",
			body:           completeBody[:len(completeBody)-1],
			declaredLength: len(completeBody),
			wantRejected:   true,
		},
		{
			name:           "Complete_JSON_incomplete_HTTP",
			body:           completeBody,
			declaredLength: len(completeBody) + 100,
			wantRejected:   true,
		},
		{
			name:           "Complete_invalid_JSON",
			body:           partialBody,
			declaredLength: len(partialBody),
		},
		{
			name:            "Complete_valid_JSON",
			body:            completeBody,
			declaredLength:  len(completeBody),
			wantTransformed: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var upstreamCalls atomic.Int32

			upstream := httptest.NewServer(
				http.HandlerFunc(
					func(w http.ResponseWriter, r *http.Request) {
						upstreamCalls.Add(1)

						if r.Method != http.MethodPost {
							t.Errorf(
								"unexpected method: %q",
								r.Method,
							)
						}

						if r.URL.Path != "/v1/chat/completions" {
							t.Errorf(
								"unexpected path: %q",
								r.URL.Path,
							)
						}

						data, err := io.ReadAll(r.Body)

						if err != nil {
							t.Errorf(
								"cannot read upstream request: %v",
								err,
							)

							w.WriteHeader(
								http.StatusBadRequest,
							)

							return
						}

						if string(data) != gatewayTestRequestBody {
							t.Error("upstream request body changed")
						}

						w.Header().Set(
							"Content-Type",
							"application/json",
						)

						w.Header().Set(
							"Content-Length",
							strconv.Itoa(tt.declaredLength),
						)

						w.Header().Set(
							"ETag",
							`"original-representation"`,
						)

						w.Header().Set(
							"X-Upstream-Metadata",
							"preserve-me",
						)

						w.WriteHeader(http.StatusOK)

						if tt.body != "" {
							n, err := io.WriteString(
								w,
								tt.body,
							)

							if err != nil {
								t.Errorf(
									"cannot write upstream body: %v",
									err,
								)
							}

							if n != len(tt.body) {
								t.Errorf(
									"want to write %d bytes, wrote %d",
									len(tt.body),
									n,
								)
							}
						}

						// Returning from the handler with fewer
						// bytes than Content-Length makes the
						// HTTP/1.1 connection non-reusable.
					},
				),
			)

			defer upstream.Close()

			upstreamURL, err := url.Parse(upstream.URL)

			if err != nil {
				t.Fatal(err)
			}

			gateway := httptest.NewServer(
				newGatewayHandler(
					upstreamURL,
					NormalizationCompatibility,
				),
			)

			defer gateway.Close()

			client := &http.Client{
				Timeout: 5 * time.Second,
			}

			request, err := http.NewRequest(
				http.MethodPost,
				gateway.URL+"/v1/chat/completions",
				strings.NewReader(gatewayTestRequestBody),
			)

			if err != nil {
				t.Fatal(err)
			}

			request.Header.Set(
				"Content-Type",
				"application/json",
			)

			response, err := client.Do(request)

			if err != nil {
				t.Fatal(err)
			}

			defer response.Body.Close()

			body, err := io.ReadAll(response.Body)

			if err != nil {
				t.Fatalf(
					"cannot read gateway response: %v",
					err,
				)
			}

			if calls := upstreamCalls.Load(); calls != 1 {
				t.Errorf(
					"want one upstream call, got %d",
					calls,
				)
			}

			if tt.wantRejected {
				if response.StatusCode != http.StatusBadGateway {
					t.Errorf(
						"want status 502, got %d",
						response.StatusCode,
					)
				}

				if len(body) != 0 {
					t.Errorf(
						"unexpected rejection body: %q",
						body,
					)
				}

				for _, name := range []string{
					"ETag",
					"Content-Type",
					"X-Upstream-Metadata",
				} {
					key := http.CanonicalHeaderKey(name)

					if _, exists := response.Header[key]; exists {
						t.Errorf(
							"upstream header %q reached client",
							name,
						)
					}
				}

				return
			}

			if response.StatusCode != http.StatusOK {
				t.Fatalf(
					"want status 200, got %d",
					response.StatusCode,
				)
			}

			if got := response.Header.Get(
				"Content-Type",
			); got != "application/json" {
				t.Errorf(
					"unexpected Content-Type: %q",
					got,
				)
			}

			if got := response.Header.Get(
				"X-Upstream-Metadata",
			); got != "preserve-me" {
				t.Errorf(
					"unexpected upstream metadata: %q",
					got,
				)
			}

			if response.ContentLength != int64(len(body)) {
				t.Errorf(
					"want ContentLength %d, got %d",
					len(body),
					response.ContentLength,
				)
			}

			if got := response.Header.Get(
				"Content-Length",
			); got != strconv.Itoa(len(body)) {
				t.Errorf(
					"unexpected Content-Length: %q",
					got,
				)
			}

			if len(response.TransferEncoding) != 0 {
				t.Errorf(
					"unexpected transfer encoding: %v",
					response.TransferEncoding,
				)
			}

			if tt.wantTransformed {
				if string(body) == tt.body {
					t.Error("eligible response was not transformed")
				}

				if _, exists := response.Header["Etag"]; exists {
					t.Error("stale ETag was retained")
				}

				assertTransformedResponse(
					t,
					[]byte(tt.body),
					body,
					[]int{0},
				)
			} else {
				if string(body) != tt.body {
					t.Error("original invalid JSON body changed")
				}

				if got := response.Header.Get(
					"ETag",
				); got != `"original-representation"` {
					t.Errorf(
						"original ETag changed: %q",
						got,
					)
				}
			}
		})
	}
}

func TestGatewayEndToEndPassThroughReadFailure(t *testing.T) {
	completeBody := strings.Repeat(
		gatewayTestUpstreamBody,
		1024,
	)

	partialBody := completeBody[:len(completeBody)/2]

	tests := []struct {
		name            string
		mode            NormalizationMode
		requestHeaders  http.Header
		responseHeaders http.Header
	}{
		{
			name: "Disabled_normalization",
			mode: NormalizationDisabled,
		},
		{
			name: "Response_no_transform",
			mode: NormalizationCompatibility,
			responseHeaders: http.Header{
				"Cache-Control": {"no-transform"},
			},
		},
		{
			name: "Request_no_transform",
			mode: NormalizationCompatibility,
			requestHeaders: http.Header{
				"Cache-Control": {"no-transform"},
			},
		},
		{
			name: "Non_JSON_content_type",
			mode: NormalizationCompatibility,
			responseHeaders: http.Header{
				"Content-Type": {"text/plain"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, truncated := range []bool{false, true} {
				name := "Complete_body"

				transmittedBody := completeBody

				if truncated {
					name = "Truncated_body"

					transmittedBody = partialBody
				}

				t.Run(name, func(t *testing.T) {
					var upstreamCalls atomic.Int32

					upstream := httptest.NewServer(
						http.HandlerFunc(
							func(w http.ResponseWriter, r *http.Request) {
								upstreamCalls.Add(1)

								if r.Method != http.MethodPost {
									t.Errorf(
										"unexpected method: %q",
										r.Method,
									)
								}

								if r.URL.Path != "/v1/chat/completions" {
									t.Errorf(
										"unexpected path: %q",
										r.URL.Path,
									)
								}

								data, err := io.ReadAll(r.Body)

								if err != nil {
									t.Errorf(
										"cannot read upstream request: %v",
										err,
									)

									w.WriteHeader(
										http.StatusBadRequest,
									)

									return
								}

								if string(data) != gatewayTestRequestBody {
									t.Error("upstream request body changed")
								}

								for name, values := range tt.requestHeaders {
									if !slices.Equal(
										r.Header.Values(name),
										values,
									) {
										t.Errorf(
											"unexpected request header %q: %v",
											name,
											r.Header.Values(name),
										)
									}
								}

								w.Header().Set(
									"Content-Type",
									"application/json",
								)

								w.Header().Set(
									"Content-Length",
									strconv.Itoa(len(completeBody)),
								)

								w.Header().Set(
									"ETag",
									`"original-representation"`,
								)

								w.Header().Set(
									"X-Upstream-Metadata",
									"preserve-me",
								)

								for name, values := range tt.responseHeaders {
									w.Header().Del(name)

									for _, value := range values {
										w.Header().Add(
											name,
											value,
										)
									}
								}

								w.WriteHeader(http.StatusOK)

								n, err := io.WriteString(
									w,
									transmittedBody,
								)

								if err != nil {
									t.Errorf(
										"cannot write upstream body: %v",
										err,
									)
								}

								if n != len(transmittedBody) {
									t.Errorf(
										"want to write %d bytes, wrote %d",
										len(transmittedBody),
										n,
									)
								}
							},
						),
					)

					defer upstream.Close()

					upstreamURL, err := url.Parse(
						upstream.URL,
					)

					if err != nil {
						t.Fatal(err)
					}

					gateway := httptest.NewServer(
						newGatewayHandler(
							upstreamURL,
							tt.mode,
						),
					)

					defer gateway.Close()

					client := &http.Client{
						Timeout: 5 * time.Second,
					}

					request, err := http.NewRequest(
						http.MethodPost,
						gateway.URL+"/v1/chat/completions",
						strings.NewReader(gatewayTestRequestBody),
					)

					if err != nil {
						t.Fatal(err)
					}

					request.Header.Set(
						"Content-Type",
						"application/json",
					)

					for name, values := range tt.requestHeaders {
						for _, value := range values {
							request.Header.Add(
								name,
								value,
							)
						}
					}

					response, err := client.Do(request)

					if err != nil {
						t.Fatalf(
							"cannot obtain response headers: %v",
							err,
						)
					}

					defer response.Body.Close()

					if response.StatusCode != http.StatusOK {
						t.Fatalf(
							"want status 200, got %d",
							response.StatusCode,
						)
					}

					if response.ContentLength != int64(
						len(completeBody),
					) {
						t.Errorf(
							"unexpected ContentLength: %d",
							response.ContentLength,
						)
					}

					if got := response.Header.Get(
						"Content-Length",
					); got != strconv.Itoa(len(completeBody)) {
						t.Errorf(
							"unexpected Content-Length: %q",
							got,
						)
					}

					if got := response.Header.Get(
						"ETag",
					); got != `"original-representation"` {
						t.Errorf(
							"original ETag changed: %q",
							got,
						)
					}

					if got := response.Header.Get(
						"X-Upstream-Metadata",
					); got != "preserve-me" {
						t.Errorf(
							"unexpected upstream metadata: %q",
							got,
						)
					}

					expectedContentType := "application/json"

					if value := tt.responseHeaders.Get(
						"Content-Type",
					); value != "" {
						expectedContentType = value
					}

					if got := response.Header.Get(
						"Content-Type",
					); got != expectedContentType {
						t.Errorf(
							"unexpected Content-Type: %q",
							got,
						)
					}

					for name, values := range tt.responseHeaders {
						if !slices.Equal(
							response.Header.Values(name),
							values,
						) {
							t.Errorf(
								"unexpected response header %q: %v",
								name,
								response.Header.Values(name),
							)
						}
					}

					body, err := io.ReadAll(
						response.Body,
					)

					if truncated {
						if !errors.Is(
							err,
							io.ErrUnexpectedEOF,
						) {
							t.Errorf(
								"want unexpected EOF, got %v",
								err,
							)
						}

						if len(body) == 0 {
							t.Error(
								"no partial response bytes received",
							)
						}

						if len(body) > len(transmittedBody) {
							t.Errorf(
								"received %d bytes, upstream sent %d",
								len(body),
								len(transmittedBody),
							)
						}

						if !strings.HasPrefix(
							transmittedBody,
							string(body),
						) {
							t.Error(
								"received bytes differ from upstream prefix",
							)
						}
					} else {
						if err != nil {
							t.Fatalf(
								"cannot read complete response: %v",
								err,
							)
						}

						if string(body) != completeBody {
							t.Error(
								"complete upstream body changed",
							)
						}
					}

					t.Logf(
						"status=%d declared=%d transmitted=%d received=%d read_error=%v",
						response.StatusCode,
						response.ContentLength,
						len(transmittedBody),
						len(body),
						err,
					)

					if calls := upstreamCalls.Load(); calls != 1 {
						t.Errorf(
							"want one upstream call, got %d",
							calls,
						)
					}
				})
			}
		})
	}
}

func TestGatewayEndToEndHealth(t *testing.T) {
	var upstreamCalls atomic.Int32

	upstream := httptest.NewServer(
		http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {
				upstreamCalls.Add(1)

				w.WriteHeader(http.StatusServiceUnavailable)
			},
		),
	)

	defer upstream.Close()

	upstreamURL, err := url.Parse(upstream.URL)

	if err != nil {
		t.Fatal(err)
	}

	gateway := httptest.NewServer(
		newGatewayHandler(
			upstreamURL,
			NormalizationCompatibility,
		),
	)

	defer gateway.Close()

	client := &http.Client{
		Timeout: 5 * time.Second,
	}

	defer client.CloseIdleConnections()

	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
		wantJSON   bool
	}{
		{
			name:       "GET_health",
			method:     http.MethodGet,
			path:       "/health",
			wantStatus: http.StatusOK,
			wantJSON:   true,
		},
		{
			name:       "HEAD_health",
			method:     http.MethodHead,
			path:       "/health",
			wantStatus: http.StatusOK,
		},
		{
			name:       "POST_health",
			method:     http.MethodPost,
			path:       "/health",
			wantStatus: http.StatusMethodNotAllowed,
		},
		{
			name:       "PUT_health",
			method:     http.MethodPut,
			path:       "/health",
			wantStatus: http.StatusMethodNotAllowed,
		},
		{
			name:       "DELETE_health",
			method:     http.MethodDelete,
			path:       "/health",
			wantStatus: http.StatusMethodNotAllowed,
		},
		{
			name:       "Trailing_slash",
			method:     http.MethodGet,
			path:       "/health/",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "Query_parameters",
			method:     http.MethodGet,
			path:       "/health?probe=liveness",
			wantStatus: http.StatusOK,
			wantJSON:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request, err := http.NewRequest(
				tt.method,
				gateway.URL+tt.path,
				nil,
			)

			if err != nil {
				t.Fatal(err)
			}

			response, err := client.Do(request)

			if err != nil {
				t.Fatal(err)
			}

			defer response.Body.Close()

			body, err := io.ReadAll(response.Body)

			if err != nil {
				t.Fatal(err)
			}

			if response.StatusCode != tt.wantStatus {
				t.Errorf(
					"want status %d, got %d",
					tt.wantStatus,
					response.StatusCode,
				)
			}

			if tt.wantStatus == http.StatusOK {
				if got := response.Header.Get(
					"Content-Type",
				); got != "application/json" {
					t.Errorf(
						"want application/json, got %q",
						got,
					)
				}
			}

			if tt.wantJSON {
				var health map[string]string

				if err := json.Unmarshal(body, &health); err != nil {
					t.Fatalf(
						"cannot decode health response: %v",
						err,
					)
				}

				expected := map[string]string{
					"service": "llm-adapter-gateway",
					"status":  "ok",
				}

				if !reflect.DeepEqual(health, expected) {
					t.Errorf(
						"want health response %v, got %v",
						expected,
						health,
					)
				}
			}

			if tt.method == http.MethodHead {
				if len(body) != 0 {
					t.Errorf(
						"HEAD response must be empty, got %d bytes",
						len(body),
					)
				}
			}

			if tt.wantStatus == http.StatusMethodNotAllowed {
				if got := response.Header.Get(
					"Allow",
				); got != "GET, HEAD" {
					t.Errorf(
						"want Allow header %q, got %q",
						"GET, HEAD",
						got,
					)
				}
			}

			if got := upstreamCalls.Load(); got != 0 {
				t.Errorf(
					"health endpoint contacted upstream %d times",
					got,
				)
			}

			t.Logf(
				"method=%s path=%s status=%d body_bytes=%d upstream_calls=%d",
				tt.method,
				tt.path,
				response.StatusCode,
				len(body),
				upstreamCalls.Load(),
			)
		})
	}
}

func TestGatewayEndToEndTruncatedRequest(t *testing.T) {
	completeBody := gatewayTestRequestBody
	partialBody := completeBody[:len(completeBody)/2]

	tests := []struct {
		name           string
		input          string
		declaredLength int
		wantStatus     int
		wantUpstream   int32
		wantTransform  bool
	}{
		{
			name:           "Missing_body",
			declaredLength: len(completeBody),
			wantStatus:     http.StatusBadRequest,
		},
		{
			name:           "Truncated_JSON",
			input:          partialBody,
			declaredLength: len(completeBody),
			wantStatus:     http.StatusBadRequest,
		},
		{
			name:           "Complete_JSON_incomplete_HTTP_body",
			input:          completeBody,
			declaredLength: len(completeBody) + 100,
			wantStatus:     http.StatusBadRequest,
		},
		{
			name:           "Complete_malformed_JSON",
			input:          partialBody,
			declaredLength: len(partialBody),
			wantStatus:     http.StatusOK,
			wantUpstream:   1,
		},
		{
			name:           "Complete_valid_JSON",
			input:          completeBody,
			declaredLength: len(completeBody),
			wantStatus:     http.StatusOK,
			wantUpstream:   1,
			wantTransform:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var upstreamCalls atomic.Int32

			upstream := httptest.NewServer(
				http.HandlerFunc(
					func(w http.ResponseWriter, r *http.Request) {
						upstreamCalls.Add(1)

						body, err := io.ReadAll(r.Body)
						if err != nil {
							t.Errorf(
								"upstream body read failed: %v",
								err,
							)

							w.WriteHeader(
								http.StatusInternalServerError,
							)

							return
						}

						if string(body) != tt.input {
							t.Error("upstream request body changed")
						}

						if r.Method != http.MethodPost {
							t.Errorf(
								"unexpected method: %q",
								r.Method,
							)
						}

						if r.URL.Path != "/v1/chat/completions" {
							t.Errorf(
								"unexpected path: %q",
								r.URL.Path,
							)
						}

						if r.ContentLength != int64(
							tt.declaredLength,
						) {
							t.Errorf(
								"unexpected content length: %d",
								r.ContentLength,
							)
						}

						if r.Header.Get(
							"X-Request-Metadata",
						) != "preserve-me" {
							t.Error("request metadata not preserved")
						}

						w.Header().Set(
							"Content-Type",
							"application/json",
						)

						w.Header().Set(
							"X-Upstream-Metadata",
							"preserve-me",
						)

						w.Header().Set(
							"ETag",
							`"original-representation"`,
						)

						w.Header().Set(
							"Content-Length",
							strconv.Itoa(
								len(gatewayTestUpstreamBody),
							),
						)

						w.WriteHeader(http.StatusOK)

						_, err = io.WriteString(
							w,
							gatewayTestUpstreamBody,
						)

						if err != nil {
							t.Errorf(
								"upstream response write failed: %v",
								err,
							)
						}
					},
				),
			)

			defer upstream.Close()

			upstreamURL, err := url.Parse(upstream.URL)
			if err != nil {
				t.Fatal(err)
			}

			gateway := httptest.NewServer(
				newGatewayHandler(
					upstreamURL,
					NormalizationCompatibility,
				),
			)

			defer gateway.Close()

			address, err := net.ResolveTCPAddr(
				"tcp",
				gateway.Listener.Addr().String(),
			)
			if err != nil {
				t.Fatal(err)
			}

			conn, err := net.DialTCP(
				"tcp",
				nil,
				address,
			)
			if err != nil {
				t.Fatal(err)
			}

			defer conn.Close()

			if err := conn.SetDeadline(
				time.Now().Add(5 * time.Second),
			); err != nil {
				t.Fatal(err)
			}

			rawRequest := strings.Join(
				[]string{
					"POST /v1/chat/completions HTTP/1.1",
					"Host: " + address.String(),
					"Content-Type: application/json",
					"Content-Length: " +
						strconv.Itoa(tt.declaredLength),
					"X-Request-Metadata: preserve-me",
					"Connection: close",
					"",
					"",
				},
				"\r\n",
			) + tt.input

			n, err := io.WriteString(conn, rawRequest)
			if err != nil {
				t.Fatalf(
					"cannot transmit request: %v",
					err,
				)
			}

			if n != len(rawRequest) {
				t.Fatalf(
					"incomplete write: %d/%d",
					n,
					len(rawRequest),
				)
			}

			// Signal EOF for incomplete representations.
			// Keep the receiving direction available.
			if len(tt.input) < tt.declaredLength {
				if err := conn.CloseWrite(); err != nil {
					t.Fatalf(
						"cannot half-close connection: %v",
						err,
					)
				}
			}

			response, err := http.ReadResponse(
				bufio.NewReader(conn),
				nil,
			)
			if err != nil {
				t.Fatalf(
					"cannot read gateway response: %v",
					err,
				)
			}

			defer response.Body.Close()

			body, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatalf(
					"cannot consume gateway response: %v",
					err,
				)
			}

			if response.StatusCode != tt.wantStatus {
				t.Errorf(
					"want status %d, got %d",
					tt.wantStatus,
					response.StatusCode,
				)
			}

			if calls := upstreamCalls.Load(); calls != tt.wantUpstream {
				t.Errorf(
					"want upstream calls %d, got %d",
					tt.wantUpstream,
					calls,
				)
			}

			if tt.wantStatus == http.StatusBadRequest {
				if string(body) != "Cannot read request body\n" {
					t.Errorf(
						"unexpected error response: %q",
						body,
					)
				}

				if response.Header.Get(
					"X-Upstream-Metadata",
				) != "" {
					t.Error("unexpected upstream metadata")
				}

				if response.Header.Get("ETag") != "" {
					t.Error("unexpected upstream ETag")
				}
			} else {
				if response.Header.Get(
					"X-Upstream-Metadata",
				) != "preserve-me" {
					t.Error("upstream metadata not preserved")
				}

				if response.ContentLength != int64(len(body)) {
					t.Error("response content length mismatch")
				}

				if tt.wantTransform {
					assertTransformedResponse(
						t,
						[]byte(gatewayTestUpstreamBody),
						body,
						[]int{0},
					)

					if response.Header.Get("ETag") != "" {
						t.Error("original ETag retained")
					}
				} else {
					if string(body) != gatewayTestUpstreamBody {
						t.Error("original response body changed")
					}

					if response.Header.Get("ETag") !=
						`"original-representation"` {
						t.Error("original ETag not preserved")
					}
				}
			}

			t.Logf(
				"Transmitted=%d declared=%d upstream=%d status=%d response=%d bytes",
				len(tt.input),
				tt.declaredLength,
				upstreamCalls.Load(),
				response.StatusCode,
				len(body),
			)
		})
	}
}
