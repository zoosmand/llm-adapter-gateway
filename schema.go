package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
)

type JSONSchema struct {
	Type                 string                `json:"type"`
	Description          string                `json:"description"`
	Properties           map[string]JSONSchema `json:"properties"`
	Required             []string              `json:"required"`
	AdditionalProperties json.RawMessage       `json:"additionalProperties"`
	Items                *JSONSchema           `json:"items"`
}

func parseSchema(data json.RawMessage) (*JSONSchema, error) {
	var schema JSONSchema

	if err := json.Unmarshal(data, &schema); err != nil {
		return nil, err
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
		return fmt.Errorf(
			"unsupported additionalProperties constraint: %s",
			policy,
		)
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

	default:
		return nil
	}
}