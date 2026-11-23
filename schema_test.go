package main

import (
    "encoding/json"
    "io"
    "strings"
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

func TestExploreJSONTokens(t *testing.T) {
    data := `{
        "type": "integer",
        "type": "string"
    }`

    decoder := json.NewDecoder(
        strings.NewReader(data),
    )

    for {
        token, err := decoder.Token()

        if err == io.EOF {
            break
        }

        if err != nil {
            t.Fatal(err)
        }

        t.Logf("Token: %v, Go type: %T", token, token)
    }
}

func TestExploreJSONObject(t *testing.T) {
	data := `{
		"type": "integer",
		"type": "string",
		"description": "Example schema"
	}`

	decoder := json.NewDecoder(
		strings.NewReader(data),
	)

	// Read the opening delimiter.
	token, err := decoder.Token()
	if err != nil {
		t.Fatal(err)
	}

	t.Logf("Opening delimiter: %v", token)

	// Read the object members.
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			t.Fatal(err)
		}

		var value json.RawMessage

		if err := decoder.Decode(&value); err != nil {
			t.Fatal(err)
		}

		t.Logf("Key: %v, Value: %s", key, value)
	}

	// Read the closing delimiter.
	token, err = decoder.Token()
	if err != nil {
		t.Fatal(err)
	}

	t.Logf("Closing delimiter: %v", token)
}

func TestValidateUniqueObjectKeys(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError bool
	}{
		{
			name:      "empty object",
			data:      `{}`,
			wantError: false,
		},
		{
			name:      "unique keys",
			data:      `{"type":"string","description":"Example"}`,
			wantError: false,
		},
		{
			name:      "duplicate keys",
			data:      `{"type":"integer","type":"string"}`,
			wantError: true,
		},
		{
			name:      "duplicate keys with identical values",
			data:      `{"type":"string","type":"string"}`,
			wantError: true,
		},
		{
			name:      "identical values with different keys",
			data:      `{"first":"string","second":"string"}`,
			wantError: false,
		},
		{
			name:      "key identical to value",
			data:      `{"type":"type"}`,
			wantError: false,
		},
		{
			name:      "case sensitive keys",
			data:      `{"name":"first","Name":"second"}`,
			wantError: false,
		},
		{
			name:      "escaped duplicate key",
			data:      `{"type":"string","\u0074ype":"integer"}`,
			wantError: true,
		},
		{
			name:      "array instead of object",
			data:      `[]`,
			wantError: true,
		},
		{
			name:      "null instead of object",
			data:      `null`,
			wantError: true,
		},
		{
			name:      "malformed object",
			data:      `{"type":`,
			wantError: true,
		},
		{
			name:      "trailing whitespace",
			data:      "{\"type\":\"string\"} \n\t",
			wantError: false,
		},
		{
			name:      "trailing object",
			data:      `{"type":"string"} {}`,
			wantError: true,
		},
		{
			name:      "trailing array",
			data:      `{"type":"string"} []`,
			wantError: true,
		},
		{
			name:      "trailing scalar",
			data:      `{"type":"string"} true`,
			wantError: true,
		},
		{
			name:      "trailing malformed data",
			data:      `{"type":"string"} garbage`,
			wantError: true,
		},	
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateUniqueObjectKeys(
				json.RawMessage(tt.data),
			)

			t.Logf("Unique key validation result: %v", err)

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

func TestValidateUniqueObjectKeysRecursive(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError bool
	}{
		{
			name:      "valid nested object",
			data:      `{"file":{"path":"main.go","line":42}}`,
			wantError: false,
		},
		{
			name:      "duplicate nested key",
			data:      `{"file":{"path":"main.go","path":"schema.go"}}`,
			wantError: true,
		},
		{
			name:      "same key at different levels",
			data:      `{"name":"outer","child":{"name":"inner"}}`,
			wantError: false,
		},
		{
			name:      "same key in sibling objects",
			data:      `{"first":{"name":"one"},"second":{"name":"two"}}`,
			wantError: false,
		},
		{
			name:      "valid array of objects",
			data:      `{"files":[{"path":"main.go"},{"path":"schema.go"}]}`,
			wantError: false,
		},
		{
			name:      "duplicate key inside array",
			data:      `{"files":[{"path":"main.go","path":"schema.go"}]}`,
			wantError: true,
		},
		{
			name:      "duplicate key inside nested arrays",
			data:      `{"items":[[{"id":1,"id":2}]]}`,
			wantError: true,
		},
		{
			name:      "array with scalar values",
			data:      `{"items":[1,"hello",true,false,null]}`,
			wantError: false,
		},
		{
			name:      "empty nested containers",
			data:      `{"object":{},"array":[]}`,
			wantError: false,
		},
		{
			name:      "large numeric value",
			data:      `{"number":1e1000}`,
			wantError: false,
		},
		{
			name:      "malformed nested object",
			data:      `{"file":{"path":"main.go"}`,
			wantError: true,
		},
		{
			name:      "malformed nested array",
			data:      `{"items":[1,2,]}`,
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateUniqueObjectKeys(
				json.RawMessage(tt.data),
			)

			t.Logf("Recursive validation result: %v", err)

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

func TestValidateJSONDepth(t *testing.T) {
	tests := []struct {
		name      string
		depth     int
		wantError bool
	}{
		{
			name:      "root object",
			depth:     1,
			wantError: false,
		},
		{
			name:      "below maximum depth",
			depth:     maxJSONDepth - 1,
			wantError: false,
		},
		{
			name:      "exact maximum depth",
			depth:     maxJSONDepth,
			wantError: false,
		},
		{
			name:      "above maximum depth",
			depth:     maxJSONDepth + 1,
			wantError: true,
		},
		{
			name:      "excessive depth",
			depth:     1000,
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := strings.Repeat(`{"child":`, tt.depth) +
				`42` +
				strings.Repeat(`}`, tt.depth)

			err := validateUniqueObjectKeys(
				json.RawMessage(data),
			)

			t.Logf("Depth: %d, result: %v", tt.depth, err)

			if (err != nil) != tt.wantError {
				t.Errorf(
					"wantError=%t, received error: %v",
					tt.wantError,
					err,
				)
			}

			if tt.wantError && err != nil {
				if !strings.Contains(
					err.Error(),
					"maximum JSON nesting depth exceeded",
				) {
					t.Errorf("unexpected error: %v", err)
				}
			}
		})
	}
}

func TestValidateJSONContainerDepth(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError bool
	}{
		{
			name: "array at maximum depth",
			data: `{"items":` +
				strings.Repeat("[", maxJSONDepth-1) +
				`42` +
				strings.Repeat("]", maxJSONDepth-1) +
				`}`,
			wantError: false,
		},
		{
			name: "array above maximum depth",
			data: `{"items":` +
				strings.Repeat("[", maxJSONDepth) +
				`42` +
				strings.Repeat("]", maxJSONDepth) +
				`}`,
			wantError: true,
		},
		{
			name: "mixed containers at maximum depth",
			data: strings.Repeat(
				`{"items":[`, maxJSONDepth/2,
			) +
				`42` +
				strings.Repeat(`]}`, maxJSONDepth/2),
			wantError: false,
		},
		{
			name: "mixed containers above maximum depth",
			data: strings.Repeat(
				`{"items":[`, maxJSONDepth/2,
			) +
				`{}` +
				strings.Repeat(`]}`, maxJSONDepth/2),
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateUniqueObjectKeys(
				json.RawMessage(tt.data),
			)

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
					"maximum JSON nesting depth exceeded",
				) {
					t.Fatalf("unexpected error: %v", err)
				}
			}

			t.Log("Validation behaved as expected")
		})
	}
}

func TestParseSchemaJSONValidation(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError bool
	}{
		{
			name:      "valid schema",
			data:      `{"type":"string"}`,
			wantError: false,
		},
		{
			name:      "duplicate root keyword",
			data:      `{"type":"string","type":"integer"}`,
			wantError: true,
		},
		{
			name: "duplicate property name",
			data: `{
				"type":"object",
				"properties":{
					"command":{"type":"string"},
					"command":{"type":"integer"}
				}
			}`,
			wantError: true,
		},
		{
			name: "duplicate nested keyword",
			data: `{
				"type":"object",
				"properties":{
					"command":{
						"type":"string",
						"type":"integer"
					}
				}
			}`,
			wantError: true,
		},
		{
			name: "duplicate additional properties keyword",
			data: `{
				"type":"object",
				"additionalProperties":{
					"type":"string",
					"type":"integer"
				}
			}`,
			wantError: true,
		},
		{
			name: "duplicate items keyword",
			data: `{
				"type":"array",
				"items":{
					"type":"string",
					"type":"integer"
				}
			}`,
			wantError: true,
		},
		{
			name: "valid repeated keywords in separate objects",
			data: `{
				"type":"object",
				"properties":{
					"command":{"type":"string"},
					"timeout":{"type":"integer"}
				}
			}`,
			wantError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			schema, err := parseSchema(
				json.RawMessage(tt.data),
			)

			t.Logf("Schema parsing result: %v", err)

			if (err != nil) != tt.wantError {
				t.Fatalf(
					"wantError=%t, received error: %v",
					tt.wantError,
					err,
				)
			}

			if tt.wantError {
				if schema != nil {
					t.Error("rejected schema must be nil")
				}

				if !strings.Contains(
					err.Error(),
					"duplicate JSON key",
				) {
					t.Errorf("unexpected error: %v", err)
				}
			} else if schema == nil {
				t.Error("expected a parsed schema")
			}
		})
	}
}

func TestParseSchemaDepth(t *testing.T) {
	tests := []struct {
		name      string
		depth     int
		wantError bool
	}{
		{
			name:      "schema at maximum depth",
			depth:     maxJSONDepth,
			wantError: false,
		},
		{
			name:      "schema above maximum depth",
			depth:     maxJSONDepth + 1,
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := strings.Repeat(
				`{"type":"array","items":`,
				tt.depth-1,
			) +
				`{"type":"integer"}` +
				strings.Repeat(`}`, tt.depth-1)

			schema, err := parseSchema(
				json.RawMessage(data),
			)

			if (err != nil) != tt.wantError {
				t.Fatalf(
					"wantError=%t, received error: %v",
					tt.wantError,
					err,
				)
			}

			if tt.wantError {
				if schema != nil {
					t.Error("rejected schema must be nil")
				}

				if !strings.Contains(
					err.Error(),
					"maximum JSON nesting depth exceeded",
				) {
					t.Fatalf("unexpected error: %v", err)
				}
			} else if schema == nil {
				t.Error("expected a parsed schema")
			}

			t.Logf(
				"Schema depth %d: validation behaved as expected",
				tt.depth,
			)
		})
	}
}

func TestValidateRawRequired(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		wantError string
	}{
		{
			name:    "empty array",
			content: `[]`,
		},
		{
			name:    "single property",
			content: `["command"]`,
		},
		{
			name:    "multiple properties",
			content: `["command","timeout"]`,
		},
		{
			name:      "duplicate property",
			content:   `["command","command"]`,
			wantError: "duplicate required property",
		},
		{
			name:      "null element",
			content:   `["command",null]`,
			wantError: "required element [1]",
		},
		{
			name:      "numeric element",
			content:   `["command",42]`,
			wantError: "required element [1]",
		},
		{
			name:      "boolean element",
			content:   `["command",true]`,
			wantError: "required element [1]",
		},
		{
			name:      "object element",
			content:   `["command",{}]`,
			wantError: "required element [1]",
		},
		{
			name:      "array element",
			content:   `["command",[]]`,
			wantError: "required element [1]",
		},
		{
			name:    "case sensitive properties",
			content: `["command","Command"]`,
		},
		{
			name:    "empty property name",
			content: `[""]`,
		},
		{
			name:      "null required",
			content:   `null`,
			wantError: "required must be a JSON array",
		},
		{
			name:      "object instead of array",
			content:   `{}`,
			wantError: "invalid required array",
		},
		{
			name:      "escaped duplicate property",
			content:   `["command","\u0063ommand"]`,
			wantError: "duplicate required property",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawRequired(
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

			t.Logf("Validation behaved as expected: %v", err)
		})
	}
}

func TestParseSchemaRequired(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		wantError string
	}{
		{
			name: "valid required",
			content: `{
				"type":"object",
				"required":["command"]
			}`,
		},
		{
			name: "duplicate root required",
			content: `{
				"type":"object",
				"required":["command","command"]
			}`,
			wantError: "duplicate required property",
		},
		{
			name: "null root required element",
			content: `{
				"type":"object",
				"required":["command",null]
			}`,
			wantError: "required element [1]",
		},
		{
			name: "invalid nested property required",
			content: `{
				"type":"object",
				"properties":{
					"config":{
						"type":"object",
						"required":["host","host"]
					}
				}
			}`,
			wantError: `raw property schema "config"`,
		},
		{
			name: "invalid array items required",
			content: `{
				"type":"array",
				"items":{
					"type":"object",
					"required":["host",null]
				}
			}`,
			wantError: "raw items schema",
		},
		{
			name: "valid nested required",
			content: `{
				"type":"object",
				"required":["config"],
				"properties":{
					"config":{
						"type":"object",
						"required":["host","port"]
					}
				}
			}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			schema, err := parseSchema(
				json.RawMessage(tt.content),
			)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}

				if schema == nil {
					t.Fatal("expected a valid schema")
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

				if schema != nil {
					t.Fatal("rejected schema must be nil")
				}
			}

			t.Logf("Validation behaved as expected: %v", err)
		})
	}
}

func TestValidateSchemaAdditionalRequired(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		wantError string
	}{
		{
			name: "valid additional required",
			content: `{
				"type":"object",
				"additionalProperties":{
					"type":"object",
					"required":["host","port"]
				}
			}`,
		},
		{
			name: "duplicate additional required",
			content: `{
				"type":"object",
				"additionalProperties":{
					"type":"object",
					"required":["host","host"]
				}
			}`,
			wantError: "duplicate required property",
		},
		{
			name: "null additional required element",
			content: `{
				"type":"object",
				"additionalProperties":{
					"type":"object",
					"required":["host",null]
				}
			}`,
			wantError: "required element [1]",
		},
		{
			name: "numeric additional required element",
			content: `{
				"type":"object",
				"additionalProperties":{
					"type":"object",
					"required":["host",42]
				}
			}`,
			wantError: "required element [1]",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			schema, err := parseSchema(
				json.RawMessage(tt.content),
			)

			if err != nil {
				t.Fatalf("unexpected parsing error: %v", err)
			}

			if schema == nil {
				t.Fatal("expected a parsed schema")
			}

			err = validateSchema(schema)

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