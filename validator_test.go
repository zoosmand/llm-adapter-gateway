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