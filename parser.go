package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

type ToolCallCandidate struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// func extractMarkdownJSON(content string) (string, bool) {
// 	content = strings.TrimSpace(content)

// 	const prefix = "```json\n"
// 	const suffix = "```"

// 	if !strings.HasPrefix(content, prefix) {
// 		return "", false
// 	}

// 	if !strings.HasSuffix(content, suffix) {
// 		return "", false
// 	}

// 	content = strings.TrimPrefix(content, prefix)
// 	content = strings.TrimSuffix(content, suffix)

// 	return strings.TrimSpace(content), true
// }

func extractMarkdownJSON(content string) (string, bool) {
	content = strings.TrimSpace(content)

	const fence = "```"

	if !strings.HasPrefix(content, fence) {
		return "", false
	}

	if !strings.HasSuffix(content, "\n"+fence) {
		return "", false
	}
	
	header, payload, found := strings.Cut(content, "\n")

	if !found {
		return "", false
	}

	if strings.Contains(strings.TrimPrefix(header, fence), "`") {
		return "", false
	}

	payload = strings.TrimSuffix(payload, fence)
	payload = strings.TrimSpace(payload)

	if !strings.HasPrefix(payload, "{") {
		return "", false
	}

	if !json.Valid([]byte(payload)) {
		return "", false
	}

	return payload, true
}

func parseToolCall(content string) (*ToolCallCandidate, error) {
	data := json.RawMessage(content)

	if err := validateUniqueObjectKeys(data); err != nil {
		return nil, fmt.Errorf("invalid tool call JSON: %w", err)
	}

	if err := validateRawToolCall(data); err != nil {
		return nil, err
	}

	var candidate ToolCallCandidate

	if err := json.Unmarshal(data, &candidate); err != nil {
		return nil, err
	}

	return &candidate, nil
}

func validateRawToolCall(data json.RawMessage) error {
	var fields map[string]json.RawMessage

	if err := json.Unmarshal(data, &fields); err != nil {
		return fmt.Errorf("invalid tool call object: %w", err)
	}

	if fields == nil {
		return fmt.Errorf("tool call must be a JSON object")
	}

	for name := range fields {
		switch name {
		case "name", "arguments":
			continue

		default:
			return fmt.Errorf(
				"unsupported tool call field: %q",
				name,
			)
		}
	}

	for _, name := range []string{"name", "arguments"} {
		value, exists := fields[name]

		if !exists {
			return fmt.Errorf(
				"missing mandatory tool call field: %q",
				name,
			)
		}

		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fmt.Errorf(
				"tool call field %q must not be null",
				name,
			)
		}
	}

	if err := validateJSONType("string", fields["name"]); err != nil {
		return fmt.Errorf("invalid tool call name: %w", err)
	}

	if err := validateJSONType("object", fields["arguments"]); err != nil {
		return fmt.Errorf("invalid tool call arguments: %w", err)
	}
	
	return nil
}