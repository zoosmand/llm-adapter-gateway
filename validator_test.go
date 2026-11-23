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