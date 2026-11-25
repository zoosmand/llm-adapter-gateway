package main

import (
	"encoding/json"
	"fmt"
	"strings"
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

	if err := validateRequiredResponseFields(fields); err != nil {
		return err
	}

	if err := validateResponseFieldTypes(fields); err != nil {
		return err
	}

	if err := validateRawChoices(fields["choices"]); err != nil {
		return fmt.Errorf(
			"invalid response choices: %w",
			err,
		)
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

func validateRawChoice(data json.RawMessage) error {
	var fields map[string]json.RawMessage

	if err := json.Unmarshal(data, &fields); err != nil {
		return fmt.Errorf("invalid choice object: %w", err)
	}

	if fields == nil {
		return fmt.Errorf("choice must be a JSON object")
	}

	knownFields := []string{
		"index",
		"finish_reason",
		"message",
	}

	if err := validateFieldNames(fields, knownFields); err != nil {
		return fmt.Errorf("invalid choice field: %w", err)
	}

	for _, name := range knownFields {
		if _, exists := fields[name]; !exists {
			return fmt.Errorf(
				"missing mandatory choice field: %q",
				name,
			)
		}
	}

	expectedTypes := []struct {
		name     string
		jsonType string
	}{
		{"index", "integer"},
		{"finish_reason", "string"},
		{"message", "object"},
	}

	for _, field := range expectedTypes {
		if err := validateJSONType(
			field.jsonType,
			fields[field.name],
		); err != nil {
			return fmt.Errorf(
				"invalid choice field %q: %w",
				field.name,
				err,
			)
		}
	}
	
	if err := validateChoiceIndex(fields["index"]); err != nil {
		return err
	}

	if err := validateRawMessage(fields["message"]); err != nil {
		return fmt.Errorf("invalid nested message: %w", err)
	}

	return nil
}

func validateChoiceIndex(data json.RawMessage) error {
	if err := validateJSONType("integer", data); err != nil {
		return fmt.Errorf("invalid choice index type: %w", err)
	}

	var index int

	if err := json.Unmarshal(data, &index); err != nil {
		return fmt.Errorf("cannot decode choice index: %w", err)
	}

	if index < 0 {
		return fmt.Errorf("choice index must be non-negative: %d", index)
	}

	return nil
}

func validateRawMessage(data json.RawMessage) error {
	var fields map[string]json.RawMessage

	if err := json.Unmarshal(data, &fields); err != nil {
		return fmt.Errorf("invalid message object: %w", err)
	}

	if fields == nil {
		return fmt.Errorf("message must be a JSON object")
	}

	knownFields := []string{
		"role",
		"content",
		"tool_calls",
	}

	if err := validateFieldNames(fields, knownFields); err != nil {
		return fmt.Errorf("invalid message field: %w", err)
	}

	if _, exists := fields["role"]; !exists {
		return fmt.Errorf("missing mandatory message field: %q", "role")
	}

	if err := validateJSONType("string", fields["role"]); err != nil {
		return fmt.Errorf("invalid message field %q: %w", "role", err)
	}

	if value, exists := fields["content"]; exists {
		if err := validateJSONType("string", value); err != nil {
			if err := validateJSONType("null", value); err != nil {
				return fmt.Errorf(
					"message field %q must be a string or null",
					"content",
				)
			}
		}
	}

	if value, exists := fields["tool_calls"]; exists {
		if err := validateJSONType("array", value); err != nil {
			return fmt.Errorf(
				"invalid message field %q: %w",
				"tool_calls",
				err,
			)
		}
	}

	if value, exists := fields["tool_calls"]; exists {
		if err := validateRawNativeToolCalls(value); err != nil {
			return fmt.Errorf(
				"invalid message tool calls: %w",
				err,
			)
		}
	}

	return nil
}

func validateRawNativeToolCall(data json.RawMessage) error {
	var fields map[string]json.RawMessage

	if err := json.Unmarshal(data, &fields); err != nil {
		return fmt.Errorf("invalid native tool call object: %w", err)
	}

	if fields == nil {
		return fmt.Errorf("native tool call must be a JSON object")
	}

	knownFields := []string{
		"id",
		"type",
		"function",
	}

	if err := validateFieldNames(fields, knownFields); err != nil {
		return fmt.Errorf("invalid native tool call field: %w", err)
	}

	for _, name := range knownFields {
		if _, exists := fields[name]; !exists {
			return fmt.Errorf(
				"missing mandatory native tool call field: %q",
				name,
			)
		}
	}

	expectedTypes := []struct {
		name     string
		jsonType string
	}{
		{"id", "string"},
		{"type", "string"},
		{"function", "object"},
	}

	for _, field := range expectedTypes {
		if err := validateJSONType(
			field.jsonType,
			fields[field.name],
		); err != nil {
			return fmt.Errorf(
				"invalid native tool call field %q: %w",
				field.name,
				err,
			)
		}
	}

	var id string

	if err := json.Unmarshal(fields["id"], &id); err != nil {
		return fmt.Errorf(
			"cannot decode native tool call ID: %w",
			err,
		)
	}

	if err := validateNativeToolCallID(id); err != nil {
		return err
	}

	var toolType string

	if err := json.Unmarshal(fields["type"], &toolType); err != nil {
		return fmt.Errorf(
			"cannot decode native tool call type: %w",
			err,
		)
	}

	if err := validateToolType(toolType); err != nil {
		return fmt.Errorf(
			"invalid native tool call type: %w",
			err,
		)
	}	

	if err := validateRawNativeToolFunction(
		fields["function"],
	); err != nil {
		return fmt.Errorf(
			"invalid nested native tool function: %w",
			err,
		)
	}

	return nil
}

func validateNativeToolCallID(id string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf(
			"native tool call ID must not be empty or whitespace-only",
		)
	}

	return nil
}

func validateRawNativeToolFunction(data json.RawMessage) error {
	var fields map[string]json.RawMessage

	if err := json.Unmarshal(data, &fields); err != nil {
		return fmt.Errorf(
			"invalid native tool function object: %w",
			err,
		)
	}

	if fields == nil {
		return fmt.Errorf(
			"native tool function must be a JSON object",
		)
	}

	knownFields := []string{
		"name",
		"arguments",
	}

	if err := validateFieldNames(fields, knownFields); err != nil {
		return fmt.Errorf(
			"invalid native tool function field: %w",
			err,
		)
	}

	for _, name := range knownFields {
		if _, exists := fields[name]; !exists {
			return fmt.Errorf(
				"missing mandatory native tool function field: %q",
				name,
			)
		}
	}

	expectedTypes := []struct {
		name     string
		jsonType string
	}{
		{"name", "string"},
		{"arguments", "string"},
	}

	for _, field := range expectedTypes {
		if err := validateJSONType(
			field.jsonType,
			fields[field.name],
		); err != nil {
			return fmt.Errorf(
				"invalid native tool function field %q: %w",
				field.name,
				err,
			)
		}
	}

	var name string

	if err := json.Unmarshal(fields["name"], &name); err != nil {
		return fmt.Errorf(
			"cannot decode native tool function name: %w",
			err,
		)
	}

	if err := validateToolFunctionName(name); err != nil {
		return fmt.Errorf(
			"invalid native tool function name: %w",
			err,
		)
	}

	return nil
}

func validateRawNativeToolCalls(data json.RawMessage) error {
	var toolCalls []json.RawMessage

	if err := json.Unmarshal(data, &toolCalls); err != nil {
		return fmt.Errorf(
			"invalid native tool calls array: %w",
			err,
		)
	}

	if toolCalls == nil {
		return fmt.Errorf(
			"native tool calls must be a JSON array",
		)
	}

	seen := make(map[string]int)

	for index, toolCall := range toolCalls {
		if err := validateRawNativeToolCall(toolCall); err != nil {
			return fmt.Errorf(
				"invalid native tool call [%d]: %w",
				index,
				err,
			)
		}

		var call ToolCall

		if err := json.Unmarshal(toolCall, &call); err != nil {
			return fmt.Errorf(
				"cannot decode native tool call [%d]: %w",
				index,
				err,
			)
		}

		if previousIndex, exists := seen[call.ID]; exists {
			return fmt.Errorf(
				"duplicate native tool call ID %q at indices %d and %d",
				call.ID,
				previousIndex,
				index,
			)
		}

		seen[call.ID] = index
	}

	return nil
}

func validateRawChoices(data json.RawMessage) error {
	var choices []json.RawMessage

	if err := json.Unmarshal(data, &choices); err != nil {
		return fmt.Errorf(
			"invalid choices array: %w",
			err,
		)
	}

	if choices == nil {
		return fmt.Errorf(
			"choices must be a JSON array",
		)
	}

	seen := make(map[int]int)

	for position, choice := range choices {
		if err := validateRawChoice(choice); err != nil {
			return fmt.Errorf(
				"invalid choice [%d]: %w",
				position,
				err,
			)
		}

		var decoded Choice

		if err := json.Unmarshal(choice, &decoded); err != nil {
			return fmt.Errorf(
				"cannot decode choice [%d]: %w",
				position,
				err,
			)
		}

		if previousPosition, exists := seen[decoded.Index]; exists {
			return fmt.Errorf(
				"duplicate choice index %d at positions %d and %d",
				decoded.Index,
				previousPosition,
				position,
			)
		}

		seen[decoded.Index] = position
	}

	return nil
}