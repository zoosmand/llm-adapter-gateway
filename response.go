package main

import (
	"encoding/json"
	"fmt"
)

func validateRawResponse(data json.RawMessage) error {
	var fields map[string]json.RawMessage

	if err := json.Unmarshal(data, &fields); err != nil {
		return fmt.Errorf("invalid response object: %w", err)
	}

	if fields == nil {
		return fmt.Errorf("response must be a JSON object")
	}

	knownFields := []string{
		"id",
		"model",
		"choices",
	}

	if err := validateFieldNames(fields, knownFields); err != nil {
		return fmt.Errorf("invalid response field: %w", err)
	}

	if err := validateResponseFieldTypes(fields); err != nil {
		return err
	}

	return nil
}

func validateResponseFieldTypes(
	fields map[string]json.RawMessage,
) error {
	expectedTypes := []struct {
		name     string
		jsonType string
	}{
		{"id", "string"},
		{"model", "string"},
		{"choices", "array"},
	}

	for _, field := range expectedTypes {
		value, exists := fields[field.name]

		if !exists {
			continue
		}

		if err := validateJSONType(
			field.jsonType,
			value,
		); err != nil {
			return fmt.Errorf(
				"invalid response field %q: %w",
				field.name,
				err,
			)
		}
	}

	return nil
}

func validateRequiredResponseFields(
	fields map[string]json.RawMessage,
) error {
	requiredFields := []string{
		"choices",
	}

	for _, name := range requiredFields {
		if _, exists := fields[name]; !exists {
			return fmt.Errorf(
				"missing mandatory response field: %q",
				name,
			)
		}
	}

	return nil
}