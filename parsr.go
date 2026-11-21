package main

import (
	"encoding/json"
	"strings"
)

type ToolCallCandidate struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func extractMarkdownJSON(content string) (string, bool) {
	content = strings.TrimSpace(content)

	const prefix = "```json\n"
	const suffix = "```"

	if !strings.HasPrefix(content, prefix) {
		return "", false
	}

	if !strings.HasSuffix(content, suffix) {
		return "", false
	}

	content = strings.TrimPrefix(content, prefix)
	content = strings.TrimSuffix(content, suffix)

	return strings.TrimSpace(content), true
}

func parseToolCall(content string) (*ToolCallCandidate, error) {
	var candidate ToolCallCandidate

	if err := json.Unmarshal([]byte(content), &candidate); err != nil {
		return nil, err
	}

	return &candidate, nil
}