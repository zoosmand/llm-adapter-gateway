package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseToolCall(t *testing.T) {
	command := `find . -type f -name "*.go" -print0 | xargs -0 -r grep -nwiH -e 'message'`

	content := `{
		"name": "bash",
		"arguments": {
			"command": "find . -type f -name \"*.go\" -print0 | xargs -0 -r grep -nwiH -e 'message'"
		}
	}`

	candidate, err := parseToolCall(content)

	if err != nil {
		t.Fatalf("cannot parse tool call: %v", err)
	}

	if candidate.Name != "bash" {
		t.Errorf("unexpected tool name: %q", candidate.Name)
	}

	var arguments struct {
		Command string `json:"command"`
	}

	if err := json.Unmarshal(candidate.Arguments, &arguments); err != nil {
		t.Fatalf("cannot decode arguments: %v", err)
	}

	if arguments.Command != command {
		t.Errorf(
			"command mismatch:\nwant: %q\n got: %q",
			command,
			arguments.Command,
		)
	}
}

func TestParseToolCallJSON(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		wantError string
	}{
		{
			name:    "valid candidate",
			content: `{"name":"bash","arguments":{"command":"pwd"}}`,
		},
		{
			name: "duplicate tool name",
			content: `{
				"name":"read",
				"name":"bash",
				"arguments":{"command":"pwd"}
			}`,
			wantError: "duplicate JSON key",
		},
		{
			name: "duplicate arguments field",
			content: `{
				"name":"bash",
				"arguments":{"command":"pwd"},
				"arguments":{"command":"ls"}
			}`,
			wantError: "duplicate JSON key",
		},
		{
			name: "duplicate key inside arguments",
			content: `{
				"name":"bash",
				"arguments":{
					"command":"pwd",
					"command":"ls"
				}
			}`,
			wantError: "duplicate JSON key",
		},
		{
			name:      "null candidate",
			content:   `null`,
			wantError: "expected JSON object",
		},
		{
			name:      "array candidate",
			content:   `[]`,
			wantError: "expected JSON object",
		},
		{
			name: "trailing JSON document",
			content: `{"name":"bash","arguments":{}}` +
				`{"name":"read","arguments":{}}`,
			wantError: "unexpected trailing JSON token",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			candidate, err := parseToolCall(tt.content)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}

				if candidate == nil {
					t.Fatal("expected a parsed candidate")
				}
			} else {
				if err == nil {
					t.Fatalf(
						"expected error containing %q",
						tt.wantError,
					)
				}

				if !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("unexpected error: %v", err)
				}

				if candidate != nil {
					t.Error("rejected candidate must be nil")
				}
			}

			t.Log("Parsing behaved as expected")
		})
	}
}

func TestValidateRawToolCall(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		wantError string
	}{
		{
			name:    "valid fields",
			content: `{"name":"bash","arguments":{}}`,
		},
		{
			name:      "capitalized name",
			content:   `{"Name":"bash","arguments":{}}`,
			wantError: `unsupported tool call field: "Name"`,
		},
		{
			name:      "uppercase name",
			content:   `{"NAME":"bash","arguments":{}}`,
			wantError: `unsupported tool call field: "NAME"`,
		},
		{
			name:      "capitalized arguments",
			content:   `{"name":"bash","Arguments":{}}`,
			wantError: `unsupported tool call field: "Arguments"`,
		},
		{
			name: "ambiguous field names",
			content: `{
				"name":"read",
				"Name":"bash",
				"arguments":{}
			}`,
			wantError: `unsupported tool call field: "Name"`,
		},
		{
			name: "unknown field",
			content: `{
				"name":"bash",
				"arguments":{},
				"id":"call_001"
			}`,
			wantError: `unsupported tool call field: "id"`,
		},
		{
			name: "capitalized argument property",
			content: `{
				"name":"read",
				"arguments":{"FileName":"main.go"}
			}`,
		},
		{
			name:      "null candidate",
			content:   `null`,
			wantError: "tool call must be a JSON object",
		},
		{
			name:      "array candidate",
			content:   `[]`,
			wantError: "invalid tool call object",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawToolCall(
				json.RawMessage(tt.content),
			)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else {
				if err == nil {
					t.Fatalf(
						"expected error containing %q",
						tt.wantError,
					)
				}

				if !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("unexpected error: %v", err)
				}
			}

			t.Log("Validation behaved as expected")
		})
	}
}

func TestParseToolCallFields(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		wantError string
	}{
		{
			name:    "valid candidate",
			content: `{"name":"bash","arguments":{}}`,
		},
		{
			name:      "capitalized name",
			content:   `{"Name":"bash","arguments":{}}`,
			wantError: `unsupported tool call field: "Name"`,
		},
		{
			name:      "capitalized arguments",
			content:   `{"name":"bash","Arguments":{}}`,
			wantError: `unsupported tool call field: "Arguments"`,
		},
		{
			name: "ambiguous name",
			content: `{
				"name":"read",
				"Name":"bash",
				"arguments":{}
			}`,
			wantError: `unsupported tool call field: "Name"`,
		},
		{
			name: "unknown field",
			content: `{
				"name":"bash",
				"arguments":{},
				"type":"function"
			}`,
			wantError: `unsupported tool call field: "type"`,
		},
		{
			name: "valid capitalized argument property",
			content: `{
				"name":"read",
				"arguments":{"FileName":"main.go"}
			}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			candidate, err := parseToolCall(tt.content)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}

				if candidate == nil {
					t.Fatal("expected a parsed candidate")
				}
			} else {
				if err == nil {
					t.Fatalf(
						"expected error containing %q",
						tt.wantError,
					)
				}

				if !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("unexpected error: %v", err)
				}

				if candidate != nil {
					t.Error("rejected candidate must be nil")
				}
			}

			t.Log("Parsing behaved as expected")
		})
	}
}

func TestValidateRawToolCallMandatoryFields(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		wantError string
	}{
		{
			name:    "valid candidate",
			content: `{"name":"bash","arguments":{}}`,
		},
		{
			name:      "empty candidate",
			content:   `{}`,
			wantError: `missing mandatory tool call field: "name"`,
		},
		{
			name:      "missing name",
			content:   `{"arguments":{}}`,
			wantError: `missing mandatory tool call field: "name"`,
		},
		{
			name:      "missing arguments",
			content:   `{"name":"bash"}`,
			wantError: `missing mandatory tool call field: "arguments"`,
		},
		{
			name:      "null name",
			content:   `{"name":null,"arguments":{}}`,
			wantError: `tool call field "name" must not be null`,
		},
		{
			name:      "null arguments",
			content:   `{"name":"bash","arguments":null}`,
			wantError: `tool call field "arguments" must not be null`,
		},
		{
			name:    "empty name",
			content: `{"name":"","arguments":{}}`,
		},
		{
			name:    "empty arguments object",
			content: `{"name":"bash","arguments":{}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawToolCall(
				json.RawMessage(tt.content),
			)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else {
				if err == nil {
					t.Fatalf(
						"expected error containing %q",
						tt.wantError,
					)
				}

				if !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("unexpected error: %v", err)
				}
			}

			t.Log("Validation behaved as expected")
		})
	}
}

func TestParseToolCallMandatoryFields(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		wantError string
	}{
		{
			name:      "missing name",
			content:   `{"arguments":{}}`,
			wantError: `missing mandatory tool call field: "name"`,
		},
		{
			name:      "missing arguments",
			content:   `{"name":"bash"}`,
			wantError: `missing mandatory tool call field: "arguments"`,
		},
		{
			name:      "null name",
			content:   `{"name":null,"arguments":{}}`,
			wantError: `tool call field "name" must not be null`,
		},
		{
			name:      "null arguments",
			content:   `{"name":"bash","arguments":null}`,
			wantError: `tool call field "arguments" must not be null`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			candidate, err := parseToolCall(tt.content)

			if err == nil {
				t.Fatalf(
					"expected error containing %q",
					tt.wantError,
				)
			}

			if !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("unexpected error: %v", err)
			}

			if candidate != nil {
				t.Fatal("rejected candidate must be nil")
			}

			t.Logf("Candidate correctly rejected: %v", err)
		})
	}
}

func TestValidateRawToolCallFieldTypes(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		wantError string
	}{
		{
			name:    "valid field types",
			content: `{"name":"bash","arguments":{"command":"pwd"}}`,
		},
		{
			name:    "empty name",
			content: `{"name":"","arguments":{}}`,
		},
		{
			name:      "numeric name",
			content:   `{"name":42,"arguments":{}}`,
			wantError: "invalid tool call name",
		},
		{
			name:      "boolean name",
			content:   `{"name":true,"arguments":{}}`,
			wantError: "invalid tool call name",
		},
		{
			name:      "object name",
			content:   `{"name":{},"arguments":{}}`,
			wantError: "invalid tool call name",
		},
		{
			name:      "array name",
			content:   `{"name":[],"arguments":{}}`,
			wantError: "invalid tool call name",
		},
		{
			name:      "array arguments",
			content:   `{"name":"bash","arguments":[]}`,
			wantError: "invalid tool call arguments",
		},
		{
			name:      "string arguments",
			content:   `{"name":"bash","arguments":"pwd"}`,
			wantError: "invalid tool call arguments",
		},
		{
			name:      "numeric arguments",
			content:   `{"name":"bash","arguments":42}`,
			wantError: "invalid tool call arguments",
		},
		{
			name:      "boolean arguments",
			content:   `{"name":"bash","arguments":true}`,
			wantError: "invalid tool call arguments",
		},
		{
			name:    "empty argument object",
			content: `{"name":"bash","arguments":{}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawToolCall(
				json.RawMessage(tt.content),
			)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else {
				if err == nil {
					t.Fatalf(
						"expected error containing %q",
						tt.wantError,
					)
				}

				if !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("unexpected error: %v", err)
				}
			}

			t.Log("Validation behaved as expected")
		})
	}
}

func TestParseToolCallFieldTypes(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		wantError string
	}{
		{
			name:      "numeric name",
			content:   `{"name":42,"arguments":{}}`,
			wantError: "invalid tool call name",
		},
		{
			name:      "array arguments",
			content:   `{"name":"bash","arguments":[]}`,
			wantError: "invalid tool call arguments",
		},
		{
			name:      "string arguments",
			content:   `{"name":"bash","arguments":"pwd"}`,
			wantError: "invalid tool call arguments",
		},
		{
			name:      "boolean arguments",
			content:   `{"name":"bash","arguments":true}`,
			wantError: "invalid tool call arguments",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			candidate, err := parseToolCall(tt.content)

			if err == nil {
				t.Fatalf(
					"expected error containing %q",
					tt.wantError,
				)
			}

			if !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("unexpected error: %v", err)
			}

			if candidate != nil {
				t.Fatal("rejected candidate must be nil")
			}

			t.Logf("Candidate correctly rejected: %v", err)
		})
	}
}

func TestExtractMarkdownJSONLanguages(t *testing.T) {
	const payload = `{"name":"bash","arguments":{"command":"pwd"}}`

	tests := []struct {
		name    string
		header  string
		payload string
		wantOK  bool
	}{
		{"JSON", "json", payload, true},
		{"XML", "xml", payload, true},
		{"Text", "text", payload, true},
		{"JavaScript", "javascript", payload, true},
		{"No_language", "", payload, true},
		{"Uppercase_JSON", "JSON", payload, true},
		{"Actual_XML", "xml", `<command>pwd</command>`, false},
		{"Shell_command", "bash", "pwd", false},
		{"Malformed_JSON", "json", `{"name":}`, false},
		{"JSON_array", "json", `["bash","pwd"]`, false},
		{"JSON_string", "json", `"pwd"`, false},
		{"Empty_payload", "json", "", false},
		{"Empty_object", "json", `{}`, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := "```" + tt.header + "\n" +
				tt.payload + "\n```"

			extracted, ok := extractMarkdownJSON(content)

			if ok != tt.wantOK {
				t.Fatalf("expected ok=%t, got %t",
					tt.wantOK, ok)
			}

			if tt.wantOK && extracted != tt.payload {
				t.Errorf("expected payload %q, got %q",
					tt.payload, extracted)
			}

			if !tt.wantOK && extracted != "" {
				t.Errorf("expected empty payload, got %q",
					extracted)
			}
		})
	}
}

func TestExtractMarkdownJSONBoundaries(t *testing.T) {
	const payload = `{"name":"bash","arguments":{"command":"pwd"}}`

	const fenced = "```json\n" + payload + "\n```"

	tests := []struct {
		name    string
		content string
		wantOK  bool
	}{
		{"Valid_fence", fenced, true},
		{"Outer_whitespace", " \n" + fenced + "\n ", true},
		{"Inner_whitespace", "```json\n\n" + payload + "\n\n```", true},
		{"CRLF", "```json\r\n" + payload + "\r\n```", true},
		{"Missing_opening", payload + "\n```", false},
		{"Missing_closing", "```json\n" + payload, false},
		{"Leading_prose", "Here is the command:\n" + fenced, false},
		{"Trailing_prose", fenced + "\nDone.", false},
		{"Multiple_blocks", fenced + "\n" + fenced, false},
		{"Bare_JSON", payload, false},
		{"Empty_content", "", false},
		{"Inline_closing", "```json\n" + payload + "```", false},
		{"Four_backticks", "````json\n" + payload + "\n```", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			extracted, ok := extractMarkdownJSON(tt.content)

			if ok != tt.wantOK {
				t.Fatalf("expected ok=%t, got %t",
					tt.wantOK, ok)
			}

			if tt.wantOK && extracted != payload {
				t.Errorf("unexpected payload: %q", extracted)
			}

			if !tt.wantOK && extracted != "" {
				t.Errorf("expected empty payload, got %q",
					extracted)
			}
		})
	}
}

func TestModifyResponseJSONIntegrity(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		wantError bool
	}{
		// Valid JSON responses
		{"Empty_object",
			`{}`,
			false},

		{"Empty_choices",
			`{"id":"test","model":"qwen","choices":[]}`,
			false},

		{"Valid_completion",
			`{"id":"test","model":"qwen","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"Hello"}}]}`,
			false},

		{"Unknown_metadata",
			`{"id":"test","choices":[],"custom":{"value":null}}`,
			false},

		{"Original_whitespace",
			" \n\t" + `{"id":"test","choices":[]}` + "\n ",
			false},

		// Duplicate root keys
		{"Duplicate_id",
			`{"id":"first","id":"second","choices":[]}`,
			true},

		{"Duplicate_model",
			`{"model":"first","model":"second","choices":[]}`,
			true},

		{"Duplicate_choices",
			`{"choices":[],"choices":[]}`,
			true},

		// Duplicate nested keys
		{"Duplicate_finish_reason",
			`{"choices":[{"finish_reason":"length","finish_reason":"stop"}]}`,
			true},

		{"Duplicate_message",
			`{"choices":[{"message":{},"message":{}}]}`,
			true},

		{"Duplicate_role",
			`{"choices":[{"message":{"role":"user","role":"assistant"}}]}`,
			true},

		{"Duplicate_content",
			`{"choices":[{"message":{"content":"first","content":"second"}}]}`,
			true},

		{"Duplicate_tool_calls",
			`{"choices":[{"message":{"tool_calls":[],"tool_calls":[]}}]}`,
			true},

		{"Escaped_duplicate_key",
			`{"choices":[],"\u0063hoices":[]}`,
			true},

		{"Duplicate_unknown_metadata",
			`{"choices":[],"metadata":{"value":1,"value":2}}`,
			true},

		// Invalid JSON documents
		{"Malformed_JSON",
			`{"choices":[`,
			true},

		{"Trailing_JSON",
			`{"choices":[]} {}`,
			true},

		{"Null_root",
			`null`,
			true},

		{"Array_root",
			`[]`,
			true},

		{"String_root",
			`"completion"`,
			true},

		{"Empty_body",
			"",
			true},

		// Current validation boundaries
		{"Case_variant_field",
			`{"Choices":[]}`,
			false},

		{"Null_choices",
			`{"choices":null}`,
			false},

		{"Invalid_choices_type",
			`{"choices":"invalid"}`,
			false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer

			originalWriter := log.Writer()
			log.SetOutput(&logs)

			t.Cleanup(func() {
				log.SetOutput(originalWriter)
			})

			completionRequest := &ChatCompletionRequest{
				Model:  "qwen",
				Stream: false,
			}

			request := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				nil,
			)

			ctx := context.WithValue(
				request.Context(),
				requestContextKey,
				completionRequest,
			)

			response := &http.Response{
				StatusCode: http.StatusOK,
				Header: http.Header{
					"Content-Type": []string{"application/json"},
				},
				Body: io.NopCloser(
					strings.NewReader(tt.body),
				),
				ContentLength: int64(len(tt.body)),
				Request:       request.WithContext(ctx),
			}

			err := modifyResponse(
				response,
				NormalizationCompatibility,
			)

			if err != nil {
				t.Fatalf("unexpected response error: %v", err)
			}

			defer response.Body.Close()

			body, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatalf("cannot read response body: %v", err)
			}

			if string(body) != tt.body {
				t.Errorf(
					"response body changed: expected %q, got %q",
					tt.body,
					string(body),
				)
			}

			if response.ContentLength != int64(len(tt.body)) {
				t.Errorf(
					"response content length changed: %d",
					response.ContentLength,
				)
			}

			rejected := strings.Contains(
				logs.String(),
				"Response JSON integrity check failed:",
			)

			if rejected != tt.wantError {
				t.Errorf(
					"expected integrity rejection %t, got %t\nLogs:\n%s",
					tt.wantError,
					rejected,
					logs.String(),
				)
			}

			if tt.wantError {
				if strings.Contains(logs.String(), "Completion:") ||
					strings.Contains(logs.String(), "Cannot decode completion:") {
					t.Errorf(
						"completion processing continued after integrity rejection:\n%s",
						logs.String(),
					)
				}
			}
		})
	}
}
