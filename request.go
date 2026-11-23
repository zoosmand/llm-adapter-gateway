package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"fmt"
	"strings"
)

func inspectRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {

		if r.Method != http.MethodPost ||
			r.URL.Path != "/v1/chat/completions" {
			next.ServeHTTP(w, r)
			return
		}

		// Read and restore the original request body.
		body, err := io.ReadAll(r.Body)
		r.Body.Close()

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