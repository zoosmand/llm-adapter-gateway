package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestModifyResponseTransformationPlan(t *testing.T) {
	const textMessage = `{
		"role":"assistant",
		"content":"Hello, world!"
	}`

	const candidateMessage = `{
		"role":"assistant",
		"content":"` + "```json\n" + `{\"name\":\"bash\",\"arguments\":{\"command\":\"ls -la\"}}` + "\n```" + `"
	}`

	_ = candidateMessage

	const nativeMessage = `{
		"role":"assistant",
		"content":null,
		"tool_calls":[{
			"id":"call_existing",
			"type":"function",
			"function":{
				"name":"bash",
				"arguments":"{}"
			}
		}]
	}`

	makeCandidateMessage := func(
		role string,
		content string,
	) string {
		t.Helper()

		data, err := json.Marshal(map[string]string{
			"role":    role,
			"content": content,
		})

		if err != nil {
			t.Fatalf("cannot encode message fixture: %v", err)
		}

		return string(data)
	}

	validCandidate := makeCandidateMessage(
		"assistant",
		"```json\n"+
			`{"name":"bash","arguments":{"command":"ls -la"}}`+
			"\n```",
	)

	unknownFunction := makeCandidateMessage(
		"assistant",
		"```json\n"+
			`{"name":"unknown","arguments":{}}`+
			"\n```",
	)

	invalidArguments := makeCandidateMessage(
		"assistant",
		"```json\n"+
			`{"name":"bash","arguments":{"command":123}}`+
			"\n```",
	)

	missingArguments := makeCandidateMessage(
		"assistant",
		"```json\n"+
			`{"name":"bash","arguments":{}}`+
			"\n```",
	)

	nonassistantCandidate := makeCandidateMessage(
		"user",
		"```json\n"+
			`{"name":"bash","arguments":{"command":"ls -la"}}`+
			"\n```",
	)

	makeChoice := func(
		index string,
		finishReason string,
		message string,
	) string {
		return `{
			"index":` + index + `,
			"finish_reason":` + finishReason + `,
			"message":` + message + `
		}`
	}

	makeResponse := func(choices ...string) string {
		return `{
			"id":"chatcmpl-test",
			"model":"qwen",
			"choices":[` + strings.Join(choices, ",") + `],
			"usage":{"total_tokens":100},
			"metadata":{"preserve":true}
		}`
	}

	_ = candidateMessage

	tools := []Tool{
		{
			Type: "function",
			Function: ToolDefinition{
				Name: "bash",
				Parameters: json.RawMessage(`{
					"type":"object",
					"properties":{
						"command":{"type":"string"}
					},
					"required":["command"],
					"additionalProperties":false
				}`),
			},
		},
	}

	tests := []struct {
		name          string
		data          string
		wantPositions []int
		wantTotal     int
	}{
		{
			name: "Ordinary_text",
			data: makeResponse(
				makeChoice("0", `"stop"`, textMessage),
			),
			wantPositions: nil,
			wantTotal:     1,
		},
		{
			name: "Single_valid_candidate",
			data: makeResponse(
				makeChoice("0", `"stop"`, validCandidate),
			),
			wantPositions: []int{0},
			wantTotal:     1,
		},
		{
			name: "Multiple_valid_candidates",
			data: makeResponse(
				makeChoice("0", `"stop"`, validCandidate),
				makeChoice("1", `"stop"`, validCandidate),
			),
			wantPositions: []int{0, 1},
			wantTotal:     2,
		},
		{
			name: "Mixed_text_and_candidate",
			data: makeResponse(
				makeChoice("0", `"stop"`, textMessage),
				makeChoice("1", `"stop"`, validCandidate),
			),
			wantPositions: []int{1},
			wantTotal:     2,
		},
		{
			name: "Unordered_declared_indices",
			data: makeResponse(
				makeChoice("7", `"stop"`, textMessage),
				makeChoice("2", `"stop"`, validCandidate),
				makeChoice("5", `"stop"`, validCandidate),
			),
			wantPositions: []int{1, 2},
			wantTotal:     3,
		},
		{
			name: "Nonconsecutive_declared_index",
			data: makeResponse(
				makeChoice("50", `"stop"`, validCandidate),
			),
			wantPositions: []int{0},
			wantTotal:     1,
		},
		{
			name: "Unknown_function",
			data: makeResponse(
				makeChoice("0", `"stop"`, unknownFunction),
			),
			wantPositions: nil,
			wantTotal:     1,
		},
		{
			name: "Invalid_argument_type",
			data: makeResponse(
				makeChoice("0", `"stop"`, invalidArguments),
			),
			wantPositions: nil,
			wantTotal:     1,
		},
		{
			name: "Missing_required_argument",
			data: makeResponse(
				makeChoice("0", `"stop"`, missingArguments),
			),
			wantPositions: nil,
			wantTotal:     1,
		},
		{
			name: "Rejected_then_valid_candidate",
			data: makeResponse(
				makeChoice("0", `"stop"`, unknownFunction),
				makeChoice("1", `"stop"`, validCandidate),
			),
			wantPositions: []int{1},
			wantTotal:     2,
		},
		{
			name: "Valid_then_rejected_candidate",
			data: makeResponse(
				makeChoice("0", `"stop"`, validCandidate),
				makeChoice("1", `"stop"`, invalidArguments),
			),
			wantPositions: []int{0},
			wantTotal:     2,
		},
		{
			name: "Existing_native_tool_call",
			data: makeResponse(
				makeChoice("0", `"tool_calls"`, nativeMessage),
			),
			wantPositions: nil,
			wantTotal:     1,
		},
		{
			name: "Native_and_textual_tool_calls",
			data: makeResponse(
				makeChoice("0", `"tool_calls"`, nativeMessage),
				makeChoice("1", `"stop"`, validCandidate),
			),
			wantPositions: []int{1},
			wantTotal:     2,
		},
		{
			name: "Incomplete_candidate",
			data: makeResponse(
				makeChoice("0", `"length"`, validCandidate),
			),
			wantPositions: nil,
			wantTotal:     1,
		},
		{
			name: "Nonassistant_candidate",
			data: makeResponse(
				makeChoice("0", `"stop"`, nonassistantCandidate),
			),
			wantPositions: nil,
			wantTotal:     1,
		},
		{
			name:          "Empty_choices",
			data:          makeResponse(),
			wantPositions: nil,
			wantTotal:     0,
		},
	}

	var logs bytes.Buffer

	originalWriter := log.Writer()
	log.SetOutput(&logs)

	t.Cleanup(func() {
		log.SetOutput(originalWriter)
	})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs.Reset()
			wantSelected := len(tt.wantPositions)

			request := &ChatCompletionRequest{
				Model:  "qwen",
				Tools:  tools,
				Stream: false,
			}

			req := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				nil,
			)

			req = req.WithContext(
				context.WithValue(
					req.Context(),
					requestContextKey,
					request,
				),
			)

			response := &http.Response{
				StatusCode: http.StatusOK,
				Header: http.Header{
					"Content-Type": {
						"application/json",
					},
					"Content-Length": {
						strconv.Itoa(len(tt.data)),
					},
					"X-Upstream-Metadata": {
						"preserve-me",
					},
				},
				Body: io.NopCloser(
					strings.NewReader(tt.data),
				),
				ContentLength: int64(len(tt.data)),
				Request:       req,
			}

			originalHeaders := response.Header.Clone()
			originalLength := response.ContentLength
			originalStatus := response.StatusCode

			err := modifyResponse(
				response,
				NormalizationCompatibility,
			)

			if err != nil {
				t.Fatalf("modifyResponse failed: %v", err)
			}

			body, err := io.ReadAll(response.Body)

			if err != nil {
				t.Fatalf("cannot read response body: %v", err)
			}

			if err := response.Body.Close(); err != nil {
				t.Fatalf("cannot close response body: %v", err)
			}

			if response.StatusCode != originalStatus {
				t.Error("response status was modified")
			}

			if wantSelected == 0 {
				// No transformation must preserve the original
				// HTTP representation exactly.

				assertTransformedResponse(
					t,
					[]byte(tt.data),
					body,
					tt.wantPositions,
				)

				if string(body) != tt.data {
					t.Error("original response body was modified")
				}

				if response.ContentLength != originalLength {
					t.Error("original content length was modified")
				}

				if !reflect.DeepEqual(
					response.Header,
					originalHeaders,
				) {
					t.Error("original response headers were modified")
				}

				if response.TransferEncoding != nil {
					t.Error("transfer encoding was not cleared")
				}

				assertTransformedResponse(
					t,
					[]byte(tt.data),
					body,
					tt.wantPositions,
				)
			} else {
				// A successful transformation must synchronize
				// the HTTP representation metadata.

				if bytes.Equal(body, []byte(tt.data)) {
					t.Error("expected transformed response body")
				}

				if response.ContentLength != int64(len(body)) {
					t.Errorf(
						"expected content length %d, got %d",
						len(body),
						response.ContentLength,
					)
				}

				expectedHeaders := originalHeaders.Clone()

				expectedHeaders.Set(
					"Content-Length",
					strconv.Itoa(len(body)),
				)

				if !reflect.DeepEqual(
					response.Header,
					expectedHeaders,
				) {
					t.Errorf(
						"unexpected response headers:\nwant: %v\ngot:  %v",
						expectedHeaders,
						response.Header,
					)
				}

				if response.TransferEncoding != nil {
					t.Error("transfer encoding was not cleared")
				}
			}
			output := logs.String()

			const marker = "Transformation plan prepared:"
			const reconstructionMarker = "Response reconstructed:"
			const failureMarker = "Response reconstruction failed:"
			const validationMarker = "Transformed response validation passed"
			const integrityFailureMarker = "Transformed response JSON integrity check failed:"
			const validationFailureMarker = "Transformed response validation failed:"
			const commitMarker = "HTTP response transformation committed:"
			const eligibilityFailureMarker = "HTTP transformation eligibility rejected:"

			if strings.Contains(output, failureMarker) {
				t.Fatalf(
					"unexpected reconstruction failure:\n%s",
					output,
				)
			}

			if strings.Contains(output, integrityFailureMarker) ||
				strings.Contains(output, validationFailureMarker) {
				t.Fatalf(
					"unexpected transformed response validation failure:\n%s",
					output,
				)
			}

			if strings.Contains(output, eligibilityFailureMarker) {
				t.Fatalf(
					"unexpected HTTP eligibility rejection:\n%s",
					output,
				)
			}

			if wantSelected == 0 {
				if strings.Contains(output, marker) {
					t.Errorf(
						"unexpected transformation plan:\n%s",
						output,
					)
				}

				if strings.Contains(output, reconstructionMarker) {
					t.Errorf(
						"unexpected response reconstruction:\n%s",
						output,
					)
				}

				if strings.Contains(output, validationMarker) {
					t.Errorf(
						"unexpected transformed response validation:\n%s",
						output,
					)
				}

				if strings.Contains(output, commitMarker) {
					t.Errorf(
						"unexpected HTTP response commit:\n%s",
						output,
					)
				}
				return
			}

			expected := fmt.Sprintf(
				"%s %d of %d choices",
				marker,
				wantSelected,
				tt.wantTotal,
			)

			if !strings.Contains(output, expected) {
				t.Errorf(
					"expected plan log %q, got:\n%s",
					expected,
					output,
				)
			}

			if strings.Count(output, marker) != 1 {
				t.Error("expected exactly one transformation plan")
			}

			if strings.Count(output, reconstructionMarker) != 1 {
				t.Errorf(
					"expected exactly one response reconstruction:\n%s",
					output,
				)
			}

			if strings.Count(output, validationMarker) != 1 {
				t.Errorf(
					"expected exactly one successful transformed response validation:\n%s",
					output,
				)
			}
			if strings.Count(output, commitMarker) != 1 {
				t.Errorf(
					"expected exactly one HTTP response commit:\n%s",
					output,
				)
			}

			expectedCommit := fmt.Sprintf(
				"%s original=%d bytes transformed=%d bytes",
				commitMarker,
				len(tt.data),
				len(body),
			)

			if !strings.Contains(output, expectedCommit) {
				t.Errorf(
					"expected commit log %q, got:\n%s",
					expectedCommit,
					output,
				)
			}

			planPosition := strings.Index(output, marker)

			reconstructionPosition := strings.Index(
				output,
				reconstructionMarker,
			)

			validationPosition := strings.Index(
				output,
				validationMarker,
			)

			commitPosition := strings.Index(
				output,
				commitMarker,
			)

			if !(planPosition >= 0 &&
				planPosition < reconstructionPosition &&
				reconstructionPosition < validationPosition &&
				validationPosition < commitPosition) {
				t.Errorf(
					"incorrect transformation processing order:\n%s",
					output,
				)
			}
		})
	}
}

func TestModifyResponseHTTPSafeguards(t *testing.T) {
	const originalBody = `{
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
		"usage":{"total_tokens":100},
		"metadata":{"preserve":true}
	}`

	tools := []Tool{
		{
			Type: "function",
			Function: ToolDefinition{
				Name: "bash",
				Parameters: json.RawMessage(`{
					"type":"object",
					"properties":{
						"command":{"type":"string"}
					},
					"required":["command"],
					"additionalProperties":false
				}`),
			},
		},
	}

	tests := []struct {
		name           string
		responseHeader http.Header
		requestHeader  http.Header
		trailer        http.Header
		wantRejection  string
	}{
		{
			name: "Ordinary_response",
		},
		{
			name: "Permitted_cache_directives",
			responseHeader: http.Header{
				"Cache-Control": {"private, no-cache"},
			},
			requestHeader: http.Header{
				"Cache-Control": {"no-store"},
			},
		},
		{
			name: "Quoted_no_transform",
			responseHeader: http.Header{
				"Cache-Control": {
					`custom="a, no-transform"`,
				},
			},
		},
		{
			name: "Response_no_transform",
			responseHeader: http.Header{
				"Cache-Control": {"no-transform"},
			},
			wantRejection: "response Cache-Control prohibits transformation",
		},
		{
			name: "Request_no_transform",
			requestHeader: http.Header{
				"Cache-Control": {"no-transform"},
			},
			wantRejection: "request Cache-Control prohibits transformation",
		},
		{
			name: "Response_multiple_cache_values",
			responseHeader: http.Header{
				"Cache-Control": {
					"private",
					"NO-TRANSFORM",
				},
			},
			wantRejection: "response Cache-Control prohibits transformation",
		},
		{
			name: "Request_multiple_cache_values",
			requestHeader: http.Header{
				"Cache-Control": {
					"no-cache",
					"no-transform",
				},
			},
			wantRejection: "request Cache-Control prohibits transformation",
		},
		{
			name: "Malformed_response_cache_control",
			responseHeader: http.Header{
				"Cache-Control": {`custom="abc`},
			},
			wantRejection: "response Cache-Control prohibits transformation",
		},
		{
			name: "Malformed_request_cache_control",
			requestHeader: http.Header{
				"Cache-Control": {`custom="abc`},
			},
			wantRejection: "request Cache-Control prohibits transformation",
		},
		{
			name: "Signed_response",
			responseHeader: http.Header{
				"Signature": {"sig1=:example:"},
			},
			wantRejection: `response contains incompatible header "Signature"`,
		},
		{
			name: "Empty_signature_header",
			responseHeader: http.Header{
				"Signature": {""},
			},
			wantRejection: `response contains incompatible header "Signature"`,
		},
		{
			name: "Signature_input",
			responseHeader: http.Header{
				"Signature-Input": {
					`sig1=("content-digest")`,
				},
			},
			wantRejection: `response contains incompatible header "Signature-Input"`,
		},
		{
			name: "Content_range",
			responseHeader: http.Header{
				"Content-Range": {"bytes 0-99/200"},
			},
			wantRejection: `response contains incompatible header "Content-Range"`,
		},
		{
			name: "Trailer_header",
			responseHeader: http.Header{
				"Trailer": {"Content-Digest"},
			},
			wantRejection: `response contains incompatible header "Trailer"`,
		},
		{
			name: "Populated_trailer",
			trailer: http.Header{
				"Content-Digest": {"sha-256=:example:"},
			},
			wantRejection: "response contains HTTP trailers",
		},
		{
			name: "Unpopulated_trailer",
			trailer: http.Header{
				"Content-Digest": nil,
			},
			wantRejection: "response contains HTTP trailers",
		},
		{
			name: "Unrelated_trailer",
			trailer: http.Header{
				"X-Upstream-Trailer": {"preserve-me"},
			},
			wantRejection: "response contains HTTP trailers",
		},
		{
			name: "No_transform_with_signature",
			responseHeader: http.Header{
				"Cache-Control": {"no-transform"},
				"Signature":     {"sig1=:example:"},
			},
			wantRejection: "response Cache-Control prohibits transformation",
		},
	}

	var logs bytes.Buffer

	originalWriter := log.Writer()
	log.SetOutput(&logs)

	t.Cleanup(func() {
		log.SetOutput(originalWriter)
	})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs.Reset()

			request := &ChatCompletionRequest{
				Model: "qwen",
				Tools: tools,
			}

			req := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				nil,
			)

			for name, values := range tt.requestHeader {
				req.Header[name] = values
			}

			req = req.WithContext(
				context.WithValue(
					req.Context(),
					requestContextKey,
					request,
				),
			)

			response := &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Header: http.Header{
					"Content-Type": {
						"application/json",
					},
					"Content-Length": {
						strconv.Itoa(len(originalBody)),
					},
					"X-Upstream-Metadata": {
						"preserve-me",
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
				},
				Trailer: tt.trailer.Clone(),
				Body: io.NopCloser(
					strings.NewReader(originalBody),
				),
				ContentLength: int64(len(originalBody)),
				Request:       req,
			}

			for name, values := range tt.responseHeader.Clone() {
				response.Header[name] = values
			}

			originalHeaders := response.Header.Clone()
			originalTrailers := response.Trailer.Clone()
			originalRequestHeaders := req.Header.Clone()
			originalLength := response.ContentLength
			originalStatus := response.StatusCode
			originalStatusText := response.Status

			err := modifyResponse(
				response,
				NormalizationCompatibility,
			)

			if err != nil {
				t.Fatalf("modifyResponse failed: %v", err)
			}

			body, err := io.ReadAll(response.Body)

			if err != nil {
				t.Fatalf("cannot read response body: %v", err)
			}

			if err := response.Body.Close(); err != nil {
				t.Fatalf("cannot close response body: %v", err)
			}

			// Common assertions.

			if response.StatusCode != originalStatus ||
				response.Status != originalStatusText {
				t.Error("response status was modified")
			}

			if response.Request != req {
				t.Error("associated request was replaced")
			}

			if !reflect.DeepEqual(
				req.Header,
				originalRequestHeaders,
			) {
				t.Error("request headers were modified")
			}

			if !reflect.DeepEqual(
				response.Trailer,
				originalTrailers,
			) {
				t.Error("response trailers were modified")
			}

			output := logs.String()

			const rejectionMarker = "HTTP transformation eligibility rejected:"
			const planMarker = "Transformation plan prepared:"
			const reconstructionMarker = "Response reconstructed:"
			const validationMarker = "Transformed response validation passed"
			const commitMarker = "HTTP response transformation committed:"

			// -------------------------------------
			// Rejected transformation.
			// -------------------------------------

			if tt.wantRejection != "" {
				if string(body) != originalBody {
					t.Errorf(
						"original body was not preserved:\nwant: %s\ngot:  %s",
						originalBody,
						body,
					)
				}

				if response.ContentLength != originalLength {
					t.Error("original content length was modified")
				}

				if !reflect.DeepEqual(
					response.Header,
					originalHeaders,
				) {
					t.Error("original headers were modified")
				}

				expectedRejection :=
					rejectionMarker + " " + tt.wantRejection

				if !strings.Contains(
					output,
					expectedRejection,
				) {
					t.Errorf(
						"expected rejection %q, got:\n%s",
						expectedRejection,
						output,
					)
				}

				if strings.Count(
					output,
					rejectionMarker,
				) != 1 {
					t.Error("expected exactly one HTTP eligibility rejection")
				}

				for _, marker := range []string{
					planMarker,
					reconstructionMarker,
					validationMarker,
					commitMarker,
				} {
					if strings.Contains(output, marker) {
						t.Errorf(
							"unexpected processing marker %q:\n%s",
							marker,
							output,
						)
					}
				}

				return
			}

			// -------------------------------------
			// Successful transformation.
			// -------------------------------------

			if strings.Contains(output, rejectionMarker) {
				t.Fatalf(
					"unexpected eligibility rejection:\n%s",
					output,
				)
			}

			if strings.Count(output, commitMarker) != 1 {
				t.Errorf(
					"expected exactly one response commit:\n%s",
					output,
				)
			}

			if response.ContentLength != int64(len(body)) {
				t.Error("incorrect transformed content length")
			}

			expectedHeaders := originalHeaders.Clone()

			expectedHeaders.Set(
				"Content-Length",
				strconv.Itoa(len(body)),
			)

			expectedHeaders.Del("ETag")
			expectedHeaders.Del("Content-Digest")
			expectedHeaders.Del("Accept-Ranges")

			if !reflect.DeepEqual(
				response.Header,
				expectedHeaders,
			) {
				t.Errorf(
					"unexpected transformed headers:\nwant: %v\ngot:  %v",
					expectedHeaders,
					response.Header,
				)
			}

			assertTransformedResponse(
				t,
				[]byte(originalBody),
				body,
				[]int{0},
			)
		})
	}
}
