package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
)

const maxJSONDepth = 64

type JSONSchema struct {
	Type                 string                `json:"type"`
	Description          string                `json:"description"`
	Properties           map[string]JSONSchema `json:"properties"`
	Required             []string              `json:"required"`
	AdditionalProperties json.RawMessage       `json:"additionalProperties"`
	Items                *JSONSchema           `json:"items"`
}

func parseSchema(data json.RawMessage) (*JSONSchema, error) {
	if err := validateUniqueObjectKeys(data); err != nil {
	return nil, fmt.Errorf("invalid schema JSON: %w", err)
	}

	if err := validateRawSchema(data); err != nil {
		return nil, err
	}
		var schema JSONSchema

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&schema); err != nil {
		return nil, fmt.Errorf("invalid or unsupported schema: %w", err)
	}

	return &schema, nil
}

func validateRequiredProperties(
	schema *JSONSchema,
	arguments map[string]json.RawMessage,
) error {
	if schema == nil {
		return fmt.Errorf("missing JSON schema")
	}

	for _, name := range schema.Required {
		if _, exists := arguments[name]; !exists {
			return fmt.Errorf(
				"missing required property: %q",
				name,
			)
		}
	}

	return nil
}

func validateJSONType(
	expected string,
	raw json.RawMessage,
) error {
	var value any

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()

	if err := decoder.Decode(&value); err != nil {
		return fmt.Errorf("invalid JSON value: %w", err)
	}

	var valid bool

	switch expected {
	case "":
		return nil

	case "string":
		_, valid = value.(string)

	case "boolean":
		_, valid = value.(bool)

	case "number":
		_, valid = value.(json.Number)

	case "integer":
		if number, ok := value.(json.Number); ok {
			rational, parsed := new(big.Rat).SetString(
				number.String(),
			)

			valid = parsed && rational.IsInt()
		}

	case "object":
		_, valid = value.(map[string]any)

	case "array":
		_, valid = value.([]any)

	case "null":
		valid = value == nil

	default:
		return fmt.Errorf(
			"unsupported JSON schema type: %q",
			expected,
		)
	}

	if !valid {
		return fmt.Errorf(
			"expected JSON type %q, received %T",
			expected,
			value,
		)
	}

	return nil
}

func validatePropertyTypes(
	schema *JSONSchema,
	arguments map[string]json.RawMessage,
) error {
	if schema == nil {
		return fmt.Errorf("missing JSON schema")
	}

	for name, property := range schema.Properties {
		value, exists := arguments[name]

		if !exists {
			continue
		}

		if err := validateValue(&property, value); err != nil {
			return fmt.Errorf(
				"property %q: %w",
				name,
				err,
			)
		}
	}

	return nil
}

func validateAdditionalProperties(
	schema *JSONSchema,
	arguments map[string]json.RawMessage,
) error {
	if schema == nil {
		return fmt.Errorf("missing JSON schema")
	}

	policy := bytes.TrimSpace(schema.AdditionalProperties)

	switch string(policy) {
	case "", "true":
		return nil

	case "false":
		for name := range arguments {
			if _, exists := schema.Properties[name]; !exists {
				return fmt.Errorf(
					"additional property %q is prohibited",
					name,
				)
			}
		}

	default:
		if len(policy) == 0 || policy[0] != '{' {
			return fmt.Errorf(
				"invalid additionalProperties constraint: %s",
				policy,
			)
		}

		additionalSchema, err := parseSchema(policy)

		if err != nil {
			return fmt.Errorf(
				"cannot parse additional properties schema: %w",
				err,
			)
		}

		for name, value := range arguments {
			if _, exists := schema.Properties[name]; exists {
				continue
			}

			if err := validateValue(additionalSchema, value); err != nil {
				return fmt.Errorf(
					"additional property %q: %w",
					name,
					err,
				)
			}
		}
	}

	return nil
}

func validateObject(
	schema *JSONSchema,
	arguments map[string]json.RawMessage,
) error {
	if err := validateRequiredProperties(schema, arguments); err != nil {
		return err
	}

	if err := validatePropertyTypes(schema, arguments); err != nil {
		return err
	}

	if err := validateAdditionalProperties(schema, arguments); err != nil {
		return err
	}

	return nil
}

func validateValue(
	schema *JSONSchema,
	value json.RawMessage,
) error {
	if schema == nil {
		return fmt.Errorf("missing JSON schema")
	}

	if err := validateJSONType(schema.Type, value); err != nil {
		return err
	}

	switch schema.Type {
	case "object":
		var arguments map[string]json.RawMessage

		if err := json.Unmarshal(value, &arguments); err != nil {
			return fmt.Errorf("cannot decode object: %w", err)
		}

		return validateObject(schema, arguments)
	
	case "array":
		return validateArray(schema, value)

	default:
		return nil
	}
}

func validateArray(
	schema *JSONSchema,
	value json.RawMessage,
) error {
	if schema == nil {
		return fmt.Errorf("missing JSON schema")
	}

	var items []json.RawMessage

	if err := json.Unmarshal(value, &items); err != nil {
		return fmt.Errorf("cannot decode array: %w", err)
	}

	if items == nil {
		return fmt.Errorf("expected JSON array")
	}

	if schema.Items == nil {
		return nil
	}

	for index, item := range items {
		if err := validateValue(schema.Items, item); err != nil {
			return fmt.Errorf("array item [%d]: %w", index, err)
		}
	}

	return nil
}

func validateSchema(schema *JSONSchema) error {
	if err := validateSchemaType(schema); err != nil {
		return err
	}

	if err := validateSchemaStructure(schema); err != nil {
		return err
	}

	// Inspect declared property schemas.
	for name, property := range schema.Properties {
		if err := validateSchema(&property); err != nil {
			return fmt.Errorf(
				"property schema %q: %w",
				name,
				err,
			)
		}
	}

	// Inspect array item schema.
	if schema.Items != nil {
		if err := validateSchema(schema.Items); err != nil {
			return fmt.Errorf("items schema: %w", err)
		}
	}

	// Inspect additional properties schema.
	policy := bytes.TrimSpace(schema.AdditionalProperties)

	switch string(policy) {
	case "", "true", "false":
		return nil

	default:
		if policy[0] != '{' {
			return fmt.Errorf(
				"invalid additionalProperties constraint: %s",
				policy,
			)
		}

		additionalSchema, err := parseSchema(policy)

		if err != nil {
			return fmt.Errorf(
				"additionalProperties schema: %w",
				err,
			)
		}

		if err := validateSchema(additionalSchema); err != nil {
			return fmt.Errorf(
				"additionalProperties schema: %w",
				err,
			)
		}
	}

	return nil
}

func validateSchemaType(schema *JSONSchema) error {
	if schema == nil {
		return fmt.Errorf("missing JSON schema")
	}

	switch schema.Type {
	case "",
		"string",
		"boolean",
		"number",
		"integer",
		"object",
		"array",
		"null":
		return nil

	default:
		return fmt.Errorf(
			"unsupported JSON schema type: %q",
			schema.Type,
		)
	}
}

func validateSchemaStructure(schema *JSONSchema) error {
	if schema == nil {
		return fmt.Errorf("missing JSON schema")
	}

	hasObjectConstraints :=
		schema.Properties != nil ||
			schema.Required != nil ||
			len(schema.AdditionalProperties) > 0

	if hasObjectConstraints && schema.Type != "object" {
		return fmt.Errorf(
			"object constraints require type %q, received %q",
			"object",
			schema.Type,
		)
	}

	if schema.Items != nil && schema.Type != "array" {
		return fmt.Errorf(
			"items constraint requires type %q, received %q",
			"array",
			schema.Type,
		)
	}

	return nil
}

func validateRawSchema(data json.RawMessage) error {
	var fields map[string]json.RawMessage

	if err := json.Unmarshal(data, &fields); err != nil {
		return fmt.Errorf("invalid schema object: %w", err)
	}

	if fields == nil {
		return fmt.Errorf("schema must be a JSON object")
	}

	for name, value := range fields {
		if err := validateSchemaKeyword(name); err != nil {
			return err
		}

		if bytes.Equal(
			bytes.TrimSpace(value),
			[]byte("null"),
		) {
			return fmt.Errorf(
				"schema keyword %q must not be null",
				name,
			)
		}
	}
	
	if rawRequired, exists := fields["required"]; exists {
		if err := validateRawRequired(rawRequired); err != nil {
			return fmt.Errorf("invalid required constraint: %w", err)
		}
	}

	if rawType, exists := fields["type"]; exists {
		var schemaType string

		if err := json.Unmarshal(rawType, &schemaType); err != nil {
			return fmt.Errorf("invalid schema type: %w", err)
		}

		if schemaType == "" {
			return fmt.Errorf("explicit schema type must not be empty")
		}
	}

		if rawProperties, exists := fields["properties"]; exists {
		var properties map[string]json.RawMessage

		if err := json.Unmarshal(rawProperties, &properties); err != nil {
			return fmt.Errorf("invalid properties object: %w", err)
		}

		for name, property := range properties {
			if err := validateRawSchema(property); err != nil {
				return fmt.Errorf(
					"raw property schema %q: %w",
					name,
					err,
				)
			}
		}
	}

	if rawItems, exists := fields["items"]; exists {
		if err := validateRawSchema(rawItems); err != nil {
			return fmt.Errorf("raw items schema: %w", err)
		}
	}

	return nil
}

func validateSchemaKeyword(name string) error {
	switch name {
	case "type",
		"description",
		"properties",
		"required",
		"additionalProperties",
		"items":
		return nil

	default:
		return fmt.Errorf(
			"unsupported schema keyword: %q",
			name,
		)
	}
}

func validateUniqueObjectKeys(data json.RawMessage) error {
	decoder := json.NewDecoder(bytes.NewReader(data))

	decoder.UseNumber()

	token, err := decoder.Token()
	if err != nil {
		return err
	}

	if token != json.Delim('{') {
		return fmt.Errorf("expected JSON object")
	}

	if err := walkJSONObject(decoder, 1); err != nil {
		return err
	}

	token, err = decoder.Token()

	if err == io.EOF {
		return nil
	}

	if err != nil {
		return fmt.Errorf("invalid trailing JSON data: %w", err)
	}

	return fmt.Errorf("unexpected trailing JSON token: %v", token)
}

func walkJSONObject(decoder *json.Decoder, depth int) error {
	seen := make(map[string]struct{})

	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}

		key, ok := token.(string)
		if !ok {
			return fmt.Errorf("expected JSON object key")
		}

		if _, exists := seen[key]; exists {
			return fmt.Errorf("duplicate JSON key: %q", key)
		}

		seen[key] = struct{}{}

		// var value json.RawMessage

		// if err := decoder.Decode(&value); err != nil {
		// 	return fmt.Errorf("invalid value for key %q: %w", key, err)
		// }
		if err := walkJSONValue(decoder, depth); err != nil {
			return fmt.Errorf(
				"invalid value for key %q: %w",
				key,
				err,
			)
		}
	}

	token, err := decoder.Token()
	if err != nil {
		return err
	}

	if token != json.Delim('}') {
		return fmt.Errorf("expected closing object delimiter")
	}

	return nil
}

func walkJSONValue(decoder *json.Decoder, depth int) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}

	delimiter, ok := token.(json.Delim)

	if !ok {
		return nil
	}

	if depth >= maxJSONDepth {
		return fmt.Errorf(
			"maximum JSON nesting depth exceeded: %d",
			maxJSONDepth,
		)
	}

	switch delimiter {
	case '{':
		return walkJSONObject(decoder, depth+1)

	case '[':
		return walkJSONArray(decoder, depth+1)

	default:
		return fmt.Errorf(
			"unexpected JSON delimiter: %q",
			delimiter,
		)
	}
}

func walkJSONArray(decoder *json.Decoder, depth int) error {
	index := 0

	for decoder.More() {
		if err := walkJSONValue(decoder, depth); err != nil {
			return fmt.Errorf(
				"array item [%d]: %w",
				index,
				err,
			)
		}

		index++
	}

	token, err := decoder.Token()
	if err != nil {
		return err
	}

	if token != json.Delim(']') {
		return fmt.Errorf("expected closing array delimiter")
	}

	return nil
}

func validateRawRequired(data json.RawMessage) error {
    var elements []json.RawMessage
    if err := json.Unmarshal(data, &elements); err != nil {
        return fmt.Errorf("invalid required array: %w", err)
    }
    if elements == nil {
        return fmt.Errorf("required must be a JSON array")
    }
    seen := make(map[string]struct{})
    for index, element := range elements {
        if err := validateJSONType("string", element); err != nil {
            return fmt.Errorf("required element [%d]: %w", index, err)
        }
        var name string
        if err := json.Unmarshal(element, &name); err != nil {
            return fmt.Errorf("invalid required element [%d]: %w", index, err)
        }
        if _, exists := seen[name]; exists {
            return fmt.Errorf("duplicate required property: %q", name)
        }
        seen[name] = struct{}{}
    }
    return nil
}