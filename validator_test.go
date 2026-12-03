package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidateToolSchemaSemantic(t *testing.T) {
	tests := []struct {
		name       string
		parameters string
		arguments  string
		wantError  bool
	}{
		{
			name: "valid schema and arguments",
			parameters: `{
				"type":"object",
				"properties":{
					"command":{"type":"string"}
				},
				"required":["command"]
			}`,
			arguments: `{"command":"pwd"}`,
			wantError: false,
		},
		{
			name: "unsupported optional property type",
			parameters: `{
				"type":"object",
				"properties":{
					"command":{"type":"string"},
					"timeout":{"type":"something"}
				},
				"required":["command"]
			}`,
			arguments: `{"command":"pwd"}`,
			wantError: true,
		},
		{
			name: "unsupported additional properties constraint",
			parameters: `{
				"type":"object",
				"properties":{
					"command":{"type":"string"}
				},
				"additionalProperties":{
					"type":"integer",
					"minimum":1
				}
			}`,
			arguments: `{"command":"pwd"}`,
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := &ChatCompletionRequest{
				Tools: []Tool{
					{
						Type: "function",
						Function: ToolDefinition{
							Name: "bash",
							Parameters: json.RawMessage(
								tt.parameters,
							),
						},
					},
				},
			}

			candidate := &ToolCallCandidate{
				Name: "bash",
				Arguments: json.RawMessage(
					tt.arguments,
				),
			}

			err := validateToolSchema(candidate, request)

			t.Logf("Validation result: %v", err)

			if (err != nil) != tt.wantError {
				t.Fatalf(
					"wantError=%t, received error: %v",
					tt.wantError,
					err,
				)
			}

			if tt.wantError {
				if !strings.Contains(
					err.Error(),
					"invalid tool schema:",
				) {
					t.Errorf("unexpected error: %v", err)
				}
			}
		})
	}
}

func TestValidateToolSchemaRootType(t *testing.T) {
	tests := []struct {
		name       string
		parameters string
		wantError  bool
	}{
		{"object", `{"type":"object"}`, false},
		{"array", `{"type":"array"}`, true},
		{"string", `{"type":"string"}`, true},
		{"integer", `{"type":"integer"}`, true},
		{"number", `{"type":"number"}`, true},
		{"boolean", `{"type":"boolean"}`, true},
		{"null", `{"type":"null"}`, true},
		{"unspecified type", `{}`, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := &ChatCompletionRequest{
				Tools: []Tool{
					{
						Type: "function",
						Function: ToolDefinition{
							Name: "bash",
							Parameters: json.RawMessage(
								tt.parameters,
							),
						},
					},
				},
			}

			candidate := &ToolCallCandidate{
				Name:      "bash",
				Arguments: json.RawMessage(`{}`),
			}

			err := validateToolSchema(candidate, request)

			t.Logf("Validation result: %v", err)

			if (err != nil) != tt.wantError {
				t.Fatalf(
					"wantError=%t, received error: %v",
					tt.wantError,
					err,
				)
			}

			if tt.wantError {
				if !strings.Contains(
					err.Error(),
					"tool schema must have root type",
				) {
					t.Errorf("unexpected error: %v", err)
				}
			}
		})
	}
}

func TestValidateToolArgumentsJSON(t *testing.T) {
	tests := []struct {
		name      string
		arguments string
		wantError string
	}{
		{
			name:      "valid arguments",
			arguments: `{"command":"pwd"}`,
		},
		{
			name:      "empty arguments object",
			arguments: `{}`,
		},
		{
			name:      "duplicate root key",
			arguments: `{"command":"pwd","command":"ls"}`,
			wantError: "duplicate JSON key",
		},
		{
			name:      "duplicate nested key",
			arguments: `{"file":{"path":"a.go","path":"b.go"}}`,
			wantError: "duplicate JSON key",
		},
		{
			name:      "duplicate key inside array",
			arguments: `{"files":[{"path":"a.go","path":"b.go"}]}`,
			wantError: "duplicate JSON key",
		},
		{
			name:      "valid repeated keys in separate objects",
			arguments: `{"files":[{"path":"a.go"},{"path":"b.go"}]}`,
		},
		{
			name:      "null arguments",
			arguments: `null`,
			wantError: "expected JSON object",
		},
		{
			name:      "array arguments",
			arguments: `[]`,
			wantError: "expected JSON object",
		},
		{
			name:      "trailing JSON document",
			arguments: `{"command":"pwd"}{}`,
			wantError: "unexpected trailing JSON token",
		},
		{
			name: "excessive nesting depth",
			arguments: strings.Repeat(`{"child":`, maxJSONDepth+1) +
				`42` +
				strings.Repeat(`}`, maxJSONDepth+1),
			wantError: "maximum JSON nesting depth exceeded",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			candidate := &ToolCallCandidate{
				Name:      "bash",
				Arguments: json.RawMessage(tt.arguments),
			}

			err := validateToolArguments(candidate)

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

func TestValidateToolSchemaArguments(t *testing.T) {
	request := &ChatCompletionRequest{
		Tools: []Tool{
			{
				Type: "function",
				Function: ToolDefinition{
					Name: "bash",
					Parameters: json.RawMessage(`{
						"type":"object",
						"properties":{
							"command":{"type":"string"},
							"timeout":{"type":"integer"}
						},
						"required":["command"],
						"additionalProperties":false
					}`),
				},
			},
		},
	}

	tests := []struct {
		name      string
		arguments string
		wantError string
	}{
		{
			name:      "valid arguments",
			arguments: `{"command":"pwd","timeout":30}`,
		},
		{
			name:      "valid mandatory argument only",
			arguments: `{"command":"pwd"}`,
		},
		{
			name:      "missing required property",
			arguments: `{"timeout":30}`,
			wantError: `missing required property: "command"`,
		},
		{
			name:      "incorrect command type",
			arguments: `{"command":42}`,
			wantError: `property "command"`,
		},
		{
			name:      "incorrect timeout type",
			arguments: `{"command":"pwd","timeout":"30"}`,
			wantError: `property "timeout"`,
		},
		{
			name:      "prohibited additional property",
			arguments: `{"command":"pwd","unexpected":true}`,
			wantError: `additional property "unexpected" is prohibited`,
		},
		{
			name:      "array instead of object",
			arguments: `[]`,
			wantError: `expected JSON type "object"`,
		},
		{
			name:      "null instead of object",
			arguments: `null`,
			wantError: `expected JSON type "object"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			candidate := &ToolCallCandidate{
				Name:      "bash",
				Arguments: json.RawMessage(tt.arguments),
			}

			err := validateToolSchema(candidate, request)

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

			t.Logf("Validation behaved as expected: %v", err)
		})
	}
}

func TestValidateCandidateComplete(t *testing.T) {
	request := &ChatCompletionRequest{
		ToolChoice: json.RawMessage(`"auto"`),
		Tools: []Tool{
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
		},
	}

	tests := []struct {
		name       string
		toolName   string
		toolChoice string
		arguments  string
		wantError  string
	}{
		{
			name:       "valid candidate",
			toolName:   "bash",
			toolChoice: `"auto"`,
			arguments:  `{"command":"pwd"}`,
		},
		{
			name:       "unknown tool",
			toolName:   "unknown",
			toolChoice: `"auto"`,
			arguments:  `{"command":"pwd"}`,
			wantError:  "tool name:",
		},
		{
			name:       "prohibited tool choice",
			toolName:   "bash",
			toolChoice: `"none"`,
			arguments:  `{"command":"pwd"}`,
			wantError:  "tool choice:",
		},
		{
			name:       "duplicate argument",
			toolName:   "bash",
			toolChoice: `"auto"`,
			arguments:  `{"command":"pwd","command":"ls"}`,
			wantError:  "tool arguments:",
		},
		{
			name:       "missing required argument",
			toolName:   "bash",
			toolChoice: `"auto"`,
			arguments:  `{}`,
			wantError:  "tool schema:",
		},
		{
			name:       "incorrect argument type",
			toolName:   "bash",
			toolChoice: `"auto"`,
			arguments:  `{"command":42}`,
			wantError:  "tool schema:",
		},
		{
			name:       "unexpected argument",
			toolName:   "bash",
			toolChoice: `"auto"`,
			arguments:  `{"command":"pwd","timeout":30}`,
			wantError:  "tool schema:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testRequest := *request
			testRequest.ToolChoice = json.RawMessage(
				tt.toolChoice,
			)

			candidate := &ToolCallCandidate{
				Name:      tt.toolName,
				Arguments: json.RawMessage(tt.arguments),
			}

			err := validateCandidate(candidate, &testRequest)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else {
				if err == nil {
					t.Fatalf(
						"expected error prefix %q",
						tt.wantError,
					)
				}

				if !strings.HasPrefix(err.Error(), tt.wantError) {
					t.Fatalf("unexpected error: %v", err)
				}
			}

			t.Logf("Validation behaved as expected: %v", err)
		})
	}
}

func TestValidateChoiceEligibility(t *testing.T) {
	content := `{"name":"bash","arguments":{"command":"pwd"}}`
	emptyContent := ""
	whitespaceContent := " \t\r\n"

	tests := []struct {
		name         string
		role         string
		finishReason string
		content      *string
		toolCalls    []ToolCall
		wantError    string
	}{
		{
			"Valid",
			"assistant", "stop", &content, nil, "",
		},
		{
			"User_role",
			"user", "stop", &content, nil,
			"unexpected message role:",
		},
		{
			"Truncated_response",
			"assistant", "length", &content, nil,
			"ineligible finish reason:",
		},
		{
			"Tool_calls_finish_reason",
			"assistant", "tool_calls", &content, nil,
			"ineligible finish reason:",
		},
		{
			"Content_filter",
			"assistant", "content_filter", &content, nil,
			"ineligible finish reason:",
		},
		{
			"Missing_finish_reason",
			"assistant", "", &content, nil,
			"ineligible finish reason:",
		},
		{
			"Existing_tool_call",
			"assistant", "stop", &content, []ToolCall{{}},
			"native tool calls already present",
		},
		{
			"Nil_content",
			"assistant", "stop", nil, nil,
			"missing message content",
		},
		{
			"Empty_content",
			"assistant", "stop", &emptyContent, nil,
			"empty message content",
		},
		{
			"Whitespace_content",
			"assistant", "stop", &whitespaceContent, nil,
			"empty message content",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			choice := Choice{
				FinishReason: tt.finishReason,
				Message: Message{
					Role:      tt.role,
					Content:   tt.content,
					ToolCalls: tt.toolCalls,
				},
			}

			err := validateChoiceEligibility(choice)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("expected error: %q", tt.wantError)
			}

			if !strings.HasPrefix(err.Error(), tt.wantError) {
				t.Errorf("expected error prefix %q, got %q",
					tt.wantError, err.Error())
			}
		})
	}
}

func TestValidateToolCall(t *testing.T) {
	validRequest := &ChatCompletionRequest{
		Tools: []Tool{
			{
				Type: "function",
				Function: ToolDefinition{
					Name: "bash",
				},
			},
		},
	}

	validCandidate := &ToolCallCandidate{
		Name: "bash",
	}

	tests := []struct {
		name      string
		candidate *ToolCallCandidate
		request   *ChatCompletionRequest
		wantErr   string
	}{
		{
			name:    "Missing_candidate",
			request: validRequest,
			wantErr: "missing tool call candidate",
		},
		{
			name:    "Missing_candidate_and_request",
			wantErr: "missing tool call candidate",
		},
		{
			name:      "Empty_tool_name",
			candidate: &ToolCallCandidate{},
			request:   validRequest,
			wantErr:   "empty tool name",
		},
		{
			name:      "Empty_name_and_missing_request",
			candidate: &ToolCallCandidate{},
			wantErr:   "empty tool name",
		},
		{
			name:      "Missing_request",
			candidate: validCandidate,
			wantErr:   "missing request context",
		},
		{
			name:      "Empty_tools_list",
			candidate: validCandidate,
			request:   &ChatCompletionRequest{},
			wantErr:   "unknown tool: bash",
		},
		{
			name: "Unknown_tool",
			candidate: &ToolCallCandidate{
				Name: "python",
			},
			request: validRequest,
			wantErr: "unknown tool: python",
		},
		{
			name:      "Incorrect_tool_type",
			candidate: validCandidate,
			request: &ChatCompletionRequest{
				Tools: []Tool{
					{
						Type: "custom",
						Function: ToolDefinition{
							Name: "bash",
						},
					},
				},
			},
			wantErr: "unknown tool: bash",
		},
		{
			name: "Case_sensitive_name",
			candidate: &ToolCallCandidate{
				Name: "Bash",
			},
			request: validRequest,
			wantErr: "unknown tool: Bash",
		},
		{
			name:      "Valid_tool",
			candidate: validCandidate,
			request:   validRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateToolCall(
				tt.candidate,
				tt.request,
			)

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf(
						"unexpected error: %v",
						err,
					)
				}

				return
			}

			if err == nil {
				t.Fatalf(
					"expected error %q, got nil",
					tt.wantErr,
				)
			}

			if err.Error() != tt.wantErr {
				t.Errorf(
					"want error %q, got %q",
					tt.wantErr,
					err.Error(),
				)
			}
		})
	}
}

func TestValidateToolChoice(t *testing.T) {
	candidate := &ToolCallCandidate{
		Name: "bash",
	}

	tests := []struct {
		name        string
		toolChoice  json.RawMessage
		noCandidate bool
		noRequest   bool
		wantErr     string
		matchPrefix bool
	}{
		{
			name:        "Missing_candidate",
			noCandidate: true,
			wantErr:     "missing candidate or request",
		},
		{
			name:      "Missing_request",
			noRequest: true,
			wantErr:   "missing candidate or request",
		},
		{
			name:        "Missing_candidate_and_request",
			noCandidate: true,
			noRequest:   true,
			wantErr:     "missing candidate or request",
		},
		{
			name: "Omitted_policy",
		},
		{
			name:       "Null_policy",
			toolChoice: json.RawMessage(`null`),
			wantErr:    `unsupported tool choice: ""`,
		},
		{
			name:       "Empty_string",
			toolChoice: json.RawMessage(`""`),
			wantErr:    `unsupported tool choice: ""`,
		},
		{
			name:       "Auto_policy",
			toolChoice: json.RawMessage(`"auto"`),
		},
		{
			name:       "Required_policy",
			toolChoice: json.RawMessage(`"required"`),
		},
		{
			name:       "Prohibited_policy",
			toolChoice: json.RawMessage(`"none"`),
			wantErr:    "tool calls are prohibited",
		},
		{
			name:       "Unsupported_policy",
			toolChoice: json.RawMessage(`"unsupported"`),
			wantErr:    `unsupported tool choice: "unsupported"`,
		},
		{
			name:       "Case_sensitive_policy",
			toolChoice: json.RawMessage(`"AUTO"`),
			wantErr:    `unsupported tool choice: "AUTO"`,
		},
		{
			name:        "Boolean_policy",
			toolChoice:  json.RawMessage(`true`),
			wantErr:     "invalid tool choice:",
			matchPrefix: true,
		},
		{
			name:        "Numeric_policy",
			toolChoice:  json.RawMessage(`42`),
			wantErr:     "invalid tool choice:",
			matchPrefix: true,
		},
		{
			name:        "Array_policy",
			toolChoice:  json.RawMessage(`[]`),
			wantErr:     "invalid tool choice:",
			matchPrefix: true,
		},
		{
			name:        "Empty_object",
			toolChoice:  json.RawMessage(`{}`),
			wantErr:     "invalid tool choice:",
			matchPrefix: true,
		},
		{
			name:        "Malformed_JSON",
			toolChoice:  json.RawMessage(`{"type":`),
			wantErr:     "invalid tool choice:",
			matchPrefix: true,
		},
		{
			name: "Matching_named_function",
			toolChoice: json.RawMessage(`{
                "type": "function",
                "function": {
                    "name": "bash"
                }
            }`),
		},
		{
			name: "Different_named_function",
			toolChoice: json.RawMessage(`{
                "type": "function",
                "function": {
                    "name": "python"
                }
            }`),
			wantErr: `expected tool "python", received "bash"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			currentCandidate := candidate

			request := &ChatCompletionRequest{
				ToolChoice: tt.toolChoice,
			}

			if tt.noCandidate {
				currentCandidate = nil
			}

			if tt.noRequest {
				request = nil
			}

			err := validateToolChoice(
				currentCandidate,
				request,
			)

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}

				return
			}

			if err == nil {
				t.Fatalf(
					"expected error %q, got nil",
					tt.wantErr,
				)
			}

			if tt.matchPrefix {
				if !strings.HasPrefix(
					err.Error(),
					tt.wantErr,
				) {
					t.Errorf(
						"want error prefix %q, got %q",
						tt.wantErr,
						err.Error(),
					)
				}

				return
			}

			if err.Error() != tt.wantErr {
				t.Errorf(
					"want error %q, got %q",
					tt.wantErr,
					err.Error(),
				)
			}
		})
	}
}

func TestValidateToolArgumentsGuards(t *testing.T) {
	tests := []struct {
		name      string
		candidate *ToolCallCandidate
		wantErr   string
	}{
		{
			name:    "Missing_candidate",
			wantErr: "missing tool call candidate",
		},
		{
			name: "Nil_arguments",
			candidate: &ToolCallCandidate{
				Name:      "bash",
				Arguments: nil,
			},
			wantErr: "missing tool arguments",
		},
		{
			name: "Empty_arguments",
			candidate: &ToolCallCandidate{
				Name:      "bash",
				Arguments: json.RawMessage{},
			},
			wantErr: "missing tool arguments",
		},
		{
			name: "Empty_object",
			candidate: &ToolCallCandidate{
				Name:      "bash",
				Arguments: json.RawMessage(`{}`),
			},
		},
		{
			name: "Valid_arguments",
			candidate: &ToolCallCandidate{
				Name: "bash",
				Arguments: json.RawMessage(
					`{"command":"ls -la"}`,
				),
			},
		},
		{
			name: "Valid_arguments_without_tool_name",
			candidate: &ToolCallCandidate{
				Arguments: json.RawMessage(
					`{"command":"ls -la"}`,
				),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateToolArguments(tt.candidate)

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf(
						"unexpected error: %v",
						err,
					)
				}

				return
			}

			if err == nil {
				t.Fatalf(
					"expected error %q, got nil",
					tt.wantErr,
				)
			}

			if err.Error() != tt.wantErr {
				t.Errorf(
					"want error %q, got %q",
					tt.wantErr,
					err.Error(),
				)
			}
		})
	}
}

func TestValidateToolSchemaGuards(t *testing.T) {
	candidate := &ToolCallCandidate{
		Name:      "bash",
		Arguments: json.RawMessage(`{}`),
	}

	validSchema := json.RawMessage(`{
        "type": "object",
        "properties": {},
        "additionalProperties": false
    }`)

	tests := []struct {
		name        string
		parameters  json.RawMessage
		noCandidate bool
		noRequest   bool
		unknownTool bool
		wantErr     string
		matchPrefix bool
	}{
		{
			name:        "Missing_candidate",
			parameters:  validSchema,
			noCandidate: true,
			wantErr:     "missing tool call candidate",
		},
		{
			name:        "Missing_candidate_and_request",
			noCandidate: true,
			noRequest:   true,
			wantErr:     "missing tool call candidate",
		},
		{
			name:      "Missing_request",
			noRequest: true,
			wantErr:   "missing request context",
		},
		{
			name:        "Unknown_tool",
			parameters:  validSchema,
			unknownTool: true,
			wantErr:     "unknown tool: bash",
		},
		{
			name:        "Missing_schema",
			parameters:  nil,
			wantErr:     "cannot parse tool schema:",
			matchPrefix: true,
		},
		{
			name:        "Empty_schema_representation",
			parameters:  json.RawMessage{},
			wantErr:     "cannot parse tool schema:",
			matchPrefix: true,
		},
		{
			name:        "Null_schema",
			parameters:  json.RawMessage(`null`),
			wantErr:     "cannot parse tool schema:",
			matchPrefix: true,
		},
		{
			name:        "Array_schema",
			parameters:  json.RawMessage(`[]`),
			wantErr:     "cannot parse tool schema:",
			matchPrefix: true,
		},
		{
			name:        "Malformed_schema",
			parameters:  json.RawMessage(`{"type":`),
			wantErr:     "cannot parse tool schema:",
			matchPrefix: true,
		},
		{
			name: "Duplicate_schema_keys",
			parameters: json.RawMessage(`{
                "type": "object",
                "type": "array"
            }`),
			wantErr:     "cannot parse tool schema:",
			matchPrefix: true,
		},
		{
			name: "Unsupported_schema_keyword",
			parameters: json.RawMessage(`{
                "type": "object",
                "unsupported": true
            }`),
			wantErr:     "cannot parse tool schema:",
			matchPrefix: true,
		},
		{
			name:       "Valid_schema",
			parameters: validSchema,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			currentCandidate := candidate

			request := &ChatCompletionRequest{
				Tools: []Tool{
					{
						Type: "function",
						Function: ToolDefinition{
							Name:       "bash",
							Parameters: tt.parameters,
						},
					},
				},
			}

			if tt.noCandidate {
				currentCandidate = nil
			}

			if tt.unknownTool {
				request.Tools[0].Function.Name = "python"
			}

			if tt.noRequest {
				request = nil
			}

			err := validateToolSchema(
				currentCandidate,
				request,
			)

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf(
						"unexpected error: %v",
						err,
					)
				}

				return
			}

			if err == nil {
				t.Fatalf(
					"expected error %q, got nil",
					tt.wantErr,
				)
			}

			if tt.matchPrefix {
				if !strings.HasPrefix(
					err.Error(),
					tt.wantErr,
				) {
					t.Errorf(
						"want error prefix %q, got %q",
						tt.wantErr,
						err.Error(),
					)
				}

				return
			}

			if err.Error() != tt.wantErr {
				t.Errorf(
					"want error %q, got %q",
					tt.wantErr,
					err.Error(),
				)
			}
		})
	}
}
