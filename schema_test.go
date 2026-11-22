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

func TestValidateArray(t *testing.T) {
	rawSchema := json.RawMessage(`{
		"type": "array",
		"items": {
			"type": "string"
		}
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
			name:      "valid array",
			value:     `["main.go","schema.go","validator.go"]`,
			wantError: false,
		},
		{
			name:      "invalid item type",
			value:     `["main.go",42,"validator.go"]`,
			wantError: true,
		},
		{
			name:      "empty array",
			value:     `[]`,
			wantError: false,
		},
		{
			name:      "null item",
			value:     `["main.go",null]`,
			wantError: true,
		},
		{
			name:      "not an array",
			value:     `{"file":"main.go"}`,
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

func TestValidateArrayOfObjects(t *testing.T) {
	rawSchema := json.RawMessage(`{
		"type": "object",
		"properties": {
			"files": {
				"type": "array",
				"items": {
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
			}
		},
		"required": ["files"],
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
			name: "valid objects",
			value: `{
				"files": [
					{"path":"main.go","line":42},
					{"path":"schema.go","line":128}
				]
			}`,
			wantError: false,
		},
		{
			name: "invalid nested type",
			value: `{
				"files": [
					{"path":"main.go","line":42},
					{"path":"schema.go","line":"hello"}
				]
			}`,
			wantError: true,
		},
		{
			name: "missing nested property",
			value: `{
				"files": [
					{"path":"main.go"}
				]
			}`,
			wantError: true,
		},
		{
			name: "unexpected nested property",
			value: `{
				"files": [
					{"path":"main.go","line":42,"extra":true}
				]
			}`,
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

func TestAdditionalPropertiesSchema(t *testing.T) {
	rawSchema := json.RawMessage(`{
		"type": "object",
		"properties": {
			"command": {
				"type": "string"
			}
		},
		"required": ["command"],
		"additionalProperties": {
			"type": "integer"
		}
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
			name:      "no additional properties",
			value:     `{"command":"ls -la"}`,
			wantError: false,
		},
		{
			name:      "valid additional property",
			value:     `{"command":"ls -la","timeout":30}`,
			wantError: false,
		},
		{
			name:      "multiple additional properties",
			value:     `{"command":"ls -la","timeout":30,"retries":3}`,
			wantError: false,
		},
		{
			name:      "invalid additional property",
			value:     `{"command":"ls -la","timeout":"30"}`,
			wantError: true,
		},
		{
			name:      "null additional property",
			value:     `{"command":"ls -la","timeout":null}`,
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

func TestParseSchema(t *testing.T) {
	tests := []struct {
		name      string
		schema    string
		wantError bool
	}{
		{
			name: "supported schema",
			schema: `{
				"type": "string",
				"description": "Shell command"
			}`,
			wantError: false,
		},
		{
			name: "unsupported root constraint",
			schema: `{
				"type": "string",
				"minLength": 5
			}`,
			wantError: true,
		},
		{
			name: "unsupported nested constraint",
			schema: `{
				"type": "object",
				"properties": {
					"command": {
						"type": "string",
						"minLength": 5
					}
				}
			}`,
			wantError: true,
		},
		{
			name: "unsupported array item constraint",
			schema: `{
				"type": "array",
				"items": {
					"type": "integer",
					"minimum": 1
				}
			}`,
			wantError: true,
		},
		{
			name: "unsupported raw constraint",
			schema: `{
				"type": "object",
				"additionalProperties": {
					"type": "string",
					"minLength": 5
				}
			}`,
			wantError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseSchema(
				json.RawMessage(tt.schema),
			)

			t.Logf("Parsing result: %v", err)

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

func TestValidateSchema(t *testing.T) {
	tests := []struct {
		name      string
		schema    string
		wantError bool
	}{
		{
			name: "supported schema",
			schema: `{
				"type": "object",
				"additionalProperties": {
					"type": "integer"
				}
			}`,
			wantError: false,
		},
		{
			name: "unsupported additional constraint",
			schema: `{
				"type": "object",
				"additionalProperties": {
					"type": "string",
					"minLength": 5
				}
			}`,
			wantError: true,
		},
		{
			name: "unsupported nested property constraint",
			schema: `{
				"type": "object",
				"properties": {
					"options": {
						"type": "object",
						"additionalProperties": {
							"type": "integer",
							"minimum": 1
						}
					}
				}
			}`,
			wantError: true,
		},
		{
			name: "unsupported array item constraint",
			schema: `{
				"type": "array",
				"items": {
					"type": "object",
					"additionalProperties": {
						"type": "string",
						"minLength": 5
					}
				}
			}`,
			wantError: true,
		},
		{
			name: "invalid additional properties",
			schema: `{
				"type": "object",
				"additionalProperties": 42
			}`,
			wantError: true,
		},
		{
			name: "recursive additional properties",
			schema: `{
				"type": "object",
				"additionalProperties": {
					"type": "object",
					"additionalProperties": {
						"type": "string",
						"minLength": 5
					}
				}
			}`,
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			schema, err := parseSchema(
				json.RawMessage(tt.schema),
			)

			if err != nil {
				t.Fatalf("cannot parse schema: %v", err)
			}

			err = validateSchema(schema)

			t.Logf("Schema validation result: %v", err)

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

func TestValidateSchemaType(t *testing.T) {
	tests := []struct {
		name      string
		schema    string
		wantError bool
	}{
		{
			name:      "string type",
			schema:    `{"type":"string"}`,
			wantError: false,
		},
		{
			name:      "integer type",
			schema:    `{"type":"integer"}`,
			wantError: false,
		},
		{
			name:      "empty schema",
			schema:    `{}`,
			wantError: false,
		},
		{
			name:      "unsupported type",
			schema:    `{"type":"something"}`,
			wantError: true,
		},
		{
			name:      "incorrect type capitalization",
			schema:    `{"type":"String"}`,
			wantError: true,
		},
		{
			name: "unsupported property type",
			schema: `{
				"type": "object",
				"properties": {
					"command": {
						"type": "something"
					}
				}
			}`,
			wantError: true,
		},
		{
			name: "unsupported array item type",
			schema: `{
				"type": "array",
				"items": {
					"type": "something"
				}
			}`,
			wantError: true,
		},
		{
			name: "unsupported additional property type",
			schema: `{
				"type": "object",
				"additionalProperties": {
					"type": "something"
				}
			}`,
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			schema, err := parseSchema(
				json.RawMessage(tt.schema),
			)

			if err != nil {
				t.Fatalf("cannot parse schema: %v", err)
			}

			err = validateSchema(schema)

			t.Logf("Schema validation result: %v", err)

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

func TestValidateSchemaStructure(t *testing.T) {
	tests := []struct {
		name      string
		schema    string
		wantError bool
	}{
		{
			name:      "empty schema",
			schema:    `{}`,
			wantError: false,
		},
		{
			name: "valid object structure",
			schema: `{
				"type": "object",
				"properties": {
					"command": {
						"type": "string"
					}
				},
				"required": ["command"],
				"additionalProperties": false
			}`,
			wantError: false,
		},
		{
			name: "valid array structure",
			schema: `{
				"type": "array",
				"items": {
					"type": "string"
				}
			}`,
			wantError: false,
		},
		{
			name: "properties without type",
			schema: `{
				"properties": {}
			}`,
			wantError: true,
		},
		{
			name: "required without type",
			schema: `{
				"required": ["command"]
			}`,
			wantError: true,
		},
		{
			name: "additional properties without type",
			schema: `{
				"additionalProperties": false
			}`,
			wantError: true,
		},
		{
			name: "object constraints on string",
			schema: `{
				"type": "string",
				"properties": {}
			}`,
			wantError: true,
		},
		{
			name: "items without type",
			schema: `{
				"items": {
					"type": "string"
				}
			}`,
			wantError: true,
		},
		{
			name: "items on object",
			schema: `{
				"type": "object",
				"items": {
					"type": "string"
				}
			}`,
			wantError: true,
		},
		{
			name: "invalid nested structure",
			schema: `{
				"type": "object",
				"properties": {
					"files": {
						"items": {
							"type": "string"
						}
					}
				}
			}`,
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			schema, err := parseSchema(
				json.RawMessage(tt.schema),
			)

			if err != nil {
				t.Fatalf("cannot parse schema: %v", err)
			}

			err = validateSchema(schema)

			t.Logf("Schema validation result: %v", err)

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

func TestValidateRawSchema(t *testing.T) {
	tests := []struct {
		name      string
		schema    string
		wantError bool
	}{
		{
			name:      "empty schema",
			schema:    `{}`,
			wantError: false,
		},
		{
			name:      "valid explicit type",
			schema:    `{"type":"string"}`,
			wantError: false,
		},
		{
			name:      "null schema",
			schema:    `null`,
			wantError: true,
		},
		{
			name:      "array instead of schema",
			schema:    `[]`,
			wantError: true,
		},
		{
			name:      "null type",
			schema:    `{"type":null}`,
			wantError: true,
		},
		{
			name:      "empty explicit type",
			schema:    `{"type":""}`,
			wantError: true,
		},
		{
			name:      "numeric type",
			schema:    `{"type":42}`,
			wantError: true,
		},
		{
			name:      "null properties",
			schema:    `{"type":"object","properties":null}`,
			wantError: true,
		},
		{
			name:      "null required",
			schema:    `{"type":"object","required":null}`,
			wantError: true,
		},
		{
			name:      "null items",
			schema:    `{"type":"array","items":null}`,
			wantError: true,
		},
		{
			name:      "null additional properties",
			schema:    `{"type":"object","additionalProperties":null}`,
			wantError: true,
		},
		{
			name:      "null description",
			schema:    `{"type":"string","description":null}`,
			wantError: true,
		},
		{
			name:      "trailing JSON document",
			schema:    `{"type":"string"} {}`,
			wantError: true,
		},
		{
			name:      "malformed JSON",
			schema:    `{"type":`,
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawSchema(
				json.RawMessage(tt.schema),
			)

			t.Logf("Raw schema validation result: %v", err)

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

func TestValidateRawSchemaRecursive(t *testing.T) {
	tests := []struct {
		name      string
		schema    string
		wantError bool
	}{
		{
			name: "valid nested object",
			schema: `{
				"type": "object",
				"properties": {
					"command": {
						"type": "string"
					}
				}
			}`,
			wantError: false,
		},
		{
			name: "valid array items",
			schema: `{
				"type": "array",
				"items": {
					"type": "integer"
				}
			}`,
			wantError: false,
		},
		{
			name: "null property schema",
			schema: `{
				"type": "object",
				"properties": {
					"command": null
				}
			}`,
			wantError: true,
		},
		{
			name: "null nested type",
			schema: `{
				"type": "object",
				"properties": {
					"command": {
						"type": null
					}
				}
			}`,
			wantError: true,
		},
		{
			name: "empty nested type",
			schema: `{
				"type": "object",
				"properties": {
					"command": {
						"type": ""
					}
				}
			}`,
			wantError: true,
		},
		{
			name: "invalid properties object",
			schema: `{
				"type": "object",
				"properties": []
			}`,
			wantError: true,
		},
		{
			name: "null array item type",
			schema: `{
				"type": "array",
				"items": {
					"type": null
				}
			}`,
			wantError: true,
		},
		{
			name: "deeply nested malformed schema",
			schema: `{
				"type": "object",
				"properties": {
					"files": {
						"type": "array",
						"items": {
							"type": "object",
							"properties": {
								"path": {
									"type": null
								}
							}
						}
					}
				}
			}`,
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawSchema(
				json.RawMessage(tt.schema),
			)

			t.Logf("Raw schema validation result: %v", err)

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

func TestValidateSchemaKeyword(t *testing.T) {
	tests := []struct {
		name      string
		schema    string
		wantError bool
	}{
		{
			name:      "valid keyword",
			schema:    `{"type":"string"}`,
			wantError: false,
		},
		{
			name:      "capitalized keyword",
			schema:    `{"Type":"string"}`,
			wantError: true,
		},
		{
			name:      "uppercase keyword",
			schema:    `{"TYPE":"string"}`,
			wantError: true,
		},
		{
			name:      "unsupported keyword",
			schema:    `{"type":"string","minLength":5}`,
			wantError: true,
		},
		{
			name: "valid camel case keyword",
			schema: `{
				"type": "object",
				"additionalProperties": false
			}`,
			wantError: false,
		},
		{
			name: "incorrect camel case keyword",
			schema: `{
				"type": "object",
				"AdditionalProperties": false
			}`,
			wantError: true,
		},
		{
			name: "capitalized property name",
			schema: `{
				"type": "object",
				"properties": {
					"FileName": {
						"type": "string"
					}
				}
			}`,
			wantError: false,
		},
		{
			name: "invalid nested keyword",
			schema: `{
				"type": "object",
				"properties": {
					"FileName": {
						"Type": "string"
					}
				}
			}`,
			wantError: true,
		},
		{
			name: "invalid array item keyword",
			schema: `{
				"type": "array",
				"items": {
					"TYPE": "integer"
				}
			}`,
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawSchema(
				json.RawMessage(tt.schema),
			)

			t.Logf("Raw schema validation result: %v", err)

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