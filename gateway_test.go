package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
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
