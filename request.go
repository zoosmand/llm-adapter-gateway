package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
)

func inspectRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {

		if r.Method != http.MethodPost ||
			r.URL.Path != "/v1/chat/completions" {
			next.ServeHTTP(w, r)
			return
		}

		if hasNoTransformDirective(
			r.Header.Values("Cache-Control"),
		) {
			log.Printf(
				"Request normalization skipped: original Cache-Control prohibits transformation",
			)

			next.ServeHTTP(w, r)
			return
		}

		// Read and restore the original request body.
		// The HTTP server owns and closes it.
		body, err := io.ReadAll(r.Body)

		if err != nil {
			http.Error(w, "Cannot read request body",
				http.StatusBadRequest)
			return
		}

		r.Body = io.NopCloser(bytes.NewReader(body))

		if err := validateUniqueObjectKeys(body); err != nil {
			log.Printf("Request JSON integrity check failed: %v", err)
			next.ServeHTTP(w, r)
			return
		}

		if err := validateRawRequest(body); err != nil {
			log.Printf("Request validation failed: %v", err)
			next.ServeHTTP(w, r)
			return
		}

		// Decode the request.
		var completion ChatCompletionRequest

		if err := json.Unmarshal(body, &completion); err != nil {
			log.Printf("Cannot decode request: %v", err)

			next.ServeHTTP(w, r)
			return
		}

		// Attach the decoded request to the context.
		ctx := context.WithValue(
			r.Context(),
			requestContextKey,
			&completion,
		)

		// Forward the request.
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func validateFieldNames(
	fields map[string]json.RawMessage,
	knownFields []string,
) error {
	for name := range fields {
		for _, known := range knownFields {
			if name == known {
				break
			}

			if strings.EqualFold(name, known) {
				return fmt.Errorf(
					"invalid field name %q: expected %q",
					name,
					known,
				)
			}
		}
	}

	return nil
}

func validateRawRequest(data json.RawMessage) error {
	var fields map[string]json.RawMessage

	if err := json.Unmarshal(data, &fields); err != nil {
		return fmt.Errorf("invalid request object: %w", err)
	}

	if fields == nil {
		return fmt.Errorf("request must be a JSON object")
	}

	knownFields := []string{
		"model",
		"tools",
		"tool_choice",
		"stream",
	}

	if err := validateFieldNames(fields, knownFields); err != nil {
		return fmt.Errorf("invalid request field: %w", err)
	}

	if err := validateRequestFieldTypes(fields); err != nil {
		return err
	}

	if value, exists := fields["tools"]; exists {
		if err := validateRawTools(value); err != nil {
			return fmt.Errorf("invalid request tools: %w", err)
		}
	}

	return nil
}

func validateRequestFieldTypes(
	fields map[string]json.RawMessage,
) error {
	expectedTypes := map[string]string{
		"model":  "string",
		"stream": "boolean",
		"tools":  "array",
	}

	for name, expected := range expectedTypes {
		value, exists := fields[name]

		if !exists {
			continue
		}

		if err := validateJSONType(expected, value); err != nil {
			return fmt.Errorf(
				"invalid request field %q: %w",
				name,
				err,
			)
		}
	}

	if value, exists := fields["tool_choice"]; exists {
		if err := validateJSONType("string", value); err != nil {
			if err := validateJSONType("object", value); err != nil {
				return fmt.Errorf(
					"request field %q must be a string or object",
					"tool_choice",
				)
			}
		}
	}

	return nil
}

func validateRawTool(data json.RawMessage) error {
	var fields map[string]json.RawMessage

	if err := json.Unmarshal(data, &fields); err != nil {
		return fmt.Errorf("invalid tool object: %w", err)
	}

	if fields == nil {
		return fmt.Errorf("tool must be a JSON object")
	}

	knownFields := []string{
		"type",
		"function",
	}

	if err := validateFieldNames(fields, knownFields); err != nil {
		return fmt.Errorf("invalid tool field: %w", err)
	}

	for _, name := range knownFields {
		if _, exists := fields[name]; !exists {
			return fmt.Errorf(
				"missing mandatory tool field: %q",
				name,
			)
		}
	}

	if err := validateJSONType("string", fields["type"]); err != nil {
		return fmt.Errorf("invalid tool type: %w", err)
	}

	if err := validateJSONType("object", fields["function"]); err != nil {
		return fmt.Errorf("invalid tool function: %w", err)
	}

	var toolType string

	if err := json.Unmarshal(fields["type"], &toolType); err != nil {
		return fmt.Errorf("cannot decode tool type: %w", err)
	}

	if err := validateToolType(toolType); err != nil {
		return err
	}

	if err := validateRawToolFunction(fields["function"]); err != nil {
		return fmt.Errorf("invalid nested tool function: %w", err)
	}

	return nil
}

func validateToolType(toolType string) error {
	switch toolType {
	case "function":
		return nil
	default:
		return fmt.Errorf(
			"unsupported tool type: %q",
			toolType,
		)
	}
}

func validateRawToolFunction(data json.RawMessage) error {
	var fields map[string]json.RawMessage

	if err := json.Unmarshal(data, &fields); err != nil {
		return fmt.Errorf("invalid tool function object: %w", err)
	}

	if fields == nil {
		return fmt.Errorf("tool function must be a JSON object")
	}

	knownFields := []string{
		"name",
		"description",
		"parameters",
	}

	if err := validateFieldNames(fields, knownFields); err != nil {
		return fmt.Errorf("invalid tool function field: %w", err)
	}

	requiredFields := []string{
		"name",
		"parameters",
	}

	for _, name := range requiredFields {
		if _, exists := fields[name]; !exists {
			return fmt.Errorf(
				"missing mandatory tool function field: %q",
				name,
			)
		}
	}

	if err := validateJSONType("string", fields["name"]); err != nil {
		return fmt.Errorf("invalid tool function name: %w", err)
	}

	if value, exists := fields["description"]; exists {
		if err := validateJSONType("string", value); err != nil {
			return fmt.Errorf(
				"invalid tool function description: %w",
				err,
			)
		}
	}

	if err := validateJSONType("object", fields["parameters"]); err != nil {
		return fmt.Errorf("invalid tool function parameters: %w", err)
	}

	var functionName string

	if err := json.Unmarshal(fields["name"], &functionName); err != nil {
		return fmt.Errorf("cannot decode tool function name: %w", err)
	}

	if err := validateToolFunctionName(functionName); err != nil {
		return err
	}

	return nil
}

const maxToolFunctionNameLength = 64

func validateToolFunctionName(name string) error {
	if len(name) == 0 {
		return fmt.Errorf("empty tool function name")
	}

	if len(name) > maxToolFunctionNameLength {
		return fmt.Errorf(
			"tool function name exceeds maximum length: %d",
			maxToolFunctionNameLength,
		)
	}

	for _, ch := range name {
		switch {
		case ch >= 'a' && ch <= 'z':
			continue

		case ch >= 'A' && ch <= 'Z':
			continue

		case ch >= '0' && ch <= '9':
			continue

		case ch == '_' || ch == '-':
			continue

		default:
			return fmt.Errorf(
				"invalid character in tool function name: %q",
				ch,
			)
		}
	}

	return nil
}

func validateRawTools(data json.RawMessage) error {
	var tools []json.RawMessage

	if err := json.Unmarshal(data, &tools); err != nil {
		return fmt.Errorf("invalid tools array: %w", err)
	}

	if tools == nil {
		return fmt.Errorf("tools must be a JSON array")
	}

	seen := make(map[string]int, len(tools))

	for index, tool := range tools {
		if err := validateRawTool(tool); err != nil {
			return fmt.Errorf(
				"invalid tool [%d]: %w",
				index,
				err,
			)
		}

		var definition Tool

		if err := json.Unmarshal(tool, &definition); err != nil {
			return fmt.Errorf(
				"cannot decode tool [%d]: %w",
				index,
				err,
			)
		}

		name := definition.Function.Name

		if previousIndex, exists := seen[name]; exists {
			return fmt.Errorf(
				"duplicate tool function name %q at indices %d and %d",
				name,
				previousIndex,
				index,
			)
		}

		seen[name] = index
	}

	return nil
}
