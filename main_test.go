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
		name         string
		data         string
		wantSelected int
		wantTotal    int
	}{
		{
			name: "Ordinary_text",
			data: makeResponse(
				makeChoice("0", `"stop"`, textMessage),
			),
			wantSelected: 0,
			wantTotal:    1,
		},
		{
			name: "Single_valid_candidate",
			data: makeResponse(
				makeChoice("0", `"stop"`, validCandidate),
			),
			wantSelected: 1,
			wantTotal:    1,
		},
		{
			name: "Multiple_valid_candidates",
			data: makeResponse(
				makeChoice("0", `"stop"`, validCandidate),
				makeChoice("1", `"stop"`, validCandidate),
			),
			wantSelected: 2,
			wantTotal:    2,
		},
		{
			name: "Mixed_text_and_candidate",
			data: makeResponse(
				makeChoice("0", `"stop"`, textMessage),
				makeChoice("1", `"stop"`, validCandidate),
			),
			wantSelected: 1,
			wantTotal:    2,
		},
		{
			name: "Unordered_declared_indices",
			data: makeResponse(
				makeChoice("7", `"stop"`, textMessage),
				makeChoice("2", `"stop"`, validCandidate),
				makeChoice("5", `"stop"`, validCandidate),
			),
			wantSelected: 2,
			wantTotal:    3,
		},
		{
			name: "Nonconsecutive_declared_index",
			data: makeResponse(
				makeChoice("50", `"stop"`, validCandidate),
			),
			wantSelected: 1,
			wantTotal:    1,
		},
		{
			name: "Unknown_function",
			data: makeResponse(
				makeChoice("0", `"stop"`, unknownFunction),
			),
			wantSelected: 0,
			wantTotal:    1,
		},
		{
			name: "Invalid_argument_type",
			data: makeResponse(
				makeChoice("0", `"stop"`, invalidArguments),
			),
			wantSelected: 0,
			wantTotal:    1,
		},
		{
			name: "Missing_required_argument",
			data: makeResponse(
				makeChoice("0", `"stop"`, missingArguments),
			),
			wantSelected: 0,
			wantTotal:    1,
		},
		{
			name: "Rejected_then_valid_candidate",
			data: makeResponse(
				makeChoice("0", `"stop"`, unknownFunction),
				makeChoice("1", `"stop"`, validCandidate),
			),
			wantSelected: 1,
			wantTotal:    2,
		},
		{
			name: "Valid_then_rejected_candidate",
			data: makeResponse(
				makeChoice("0", `"stop"`, validCandidate),
				makeChoice("1", `"stop"`, invalidArguments),
			),
			wantSelected: 1,
			wantTotal:    2,
		},
		{
			name: "Existing_native_tool_call",
			data: makeResponse(
				makeChoice("0", `"tool_calls"`, nativeMessage),
			),
			wantSelected: 0,
			wantTotal:    1,
		},
		{
			name: "Native_and_textual_tool_calls",
			data: makeResponse(
				makeChoice("0", `"tool_calls"`, nativeMessage),
				makeChoice("1", `"stop"`, validCandidate),
			),
			wantSelected: 1,
			wantTotal:    2,
		},
		{
			name: "Incomplete_candidate",
			data: makeResponse(
				makeChoice("0", `"length"`, validCandidate),
			),
			wantSelected: 0,
			wantTotal:    1,
		},
		{
			name: "Nonassistant_candidate",
			data: makeResponse(
				makeChoice("0", `"stop"`, nonassistantCandidate),
			),
			wantSelected: 0,
			wantTotal:    1,
		},
		{
			name:         "Empty_choices",
			data:         makeResponse(),
			wantSelected: 0,
			wantTotal:    0,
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

			if string(body) != tt.data {
				t.Error("response body was modified during preparation")
			}

			if response.ContentLength != originalLength {
				t.Error("response content length was modified")
			}

			if response.StatusCode != originalStatus {
				t.Error("response status was modified")
			}

			if !reflect.DeepEqual(
				response.Header,
				originalHeaders,
			) {
				t.Error("response headers were modified")
			}

			output := logs.String()

			const marker = "Transformation plan prepared:"

			if tt.wantSelected == 0 {
				if strings.Contains(output, marker) {
					t.Errorf(
						"unexpected transformation plan:\n%s",
						output,
					)
				}

				return
			}

			expected := fmt.Sprintf(
				"%s %d of %d choices",
				marker,
				tt.wantSelected,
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
		})
	}
}
