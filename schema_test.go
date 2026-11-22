package main

import (
	"encoding/json"
	"testing"
)

func TestAdditionalProperties(t *testing.T) {
	schema := &JSONSchema{
		Type: "object",
		Properties: map[string]JSONSchema{
			"command": {
				Type: "string",
			},
		},
		AdditionalProperties: json.RawMessage(`false`),
	}

	tests := []struct {
		name      string
		arguments string
		wantError bool
	}{
		{
			name:      "simple command",
			arguments: `{"command":"ls -la"}`,
			wantError: false,
		},
		{
			name:      "complex command",
			arguments: `{"command":"find . -type f -name '*.go' -print0 | xargs -0 -r grep -nwiH -e 'message'"}`,
			wantError: false,
		},
		{
			name:      "unexpected property",
			arguments: `{"command":"ls -la","unexpected":true}`,
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var arguments map[string]json.RawMessage

			if err := json.Unmarshal(
				[]byte(tt.arguments),
				&arguments,
			); err != nil {
				t.Fatalf("invalid test data: %v", err)
			}

			err := validateAdditionalProperties(
				schema,
				arguments,
			)

			if (err != nil) != tt.wantError {
				t.Errorf(
					"wantError=%t, received error: %v",
					tt.wantError,
					err,
				)
			}
		})
	}
}

func TestValidateValue(t *testing.T) {
	rawSchema := json.RawMessage(`{
		"type": "object",
		"properties": {
			"file": {
				"type": "object",
				"properties": {
					"path": {
						"type": "string"
					},
					"line": {
						"type": "integer"
					}
				},
				"required": ["path", "line"],
				"additionalProperties": false
			}
		},
		"required": ["file"],
		"additionalProperties": false
	}`)

	schema, err := parseSchema(rawSchema)

	if err != nil {
		t.Fatalf("cannot parse schema: %v", err)
	}

	tests := []struct {
		name      string
		value     string
		wantError bool
	}{
		{
			name:      "valid nested object",
			value:     `{"file":{"path":"main.go","line":42}}`,
			wantError: false,
		},
		{
			name:      "invalid nested type",
			value:     `{"file":{"path":"main.go","line":"hello"}}`,
			wantError: true,
		},
		{
			name:      "missing nested property",
			value:     `{"file":{"path":"main.go"}}`,
			wantError: true,
		},
		{
			name:      "unexpected nested property",
			value:     `{"file":{"path":"main.go","line":42,"extra":true}}`,
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateValue(
				schema,
				json.RawMessage(tt.value),
			)

			t.Logf("Validation result: %v", err)

			if (err != nil) != tt.wantError {
				t.Errorf(
					"wantError=%t, received error: %v",
					tt.wantError,
					err,
				)
			}
		})
	}
}