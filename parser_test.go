package main

import (
	"encoding/json"
	"testing"
)

func TestParseToolCall(t *testing.T) {
	command := `find . -type f -name "*.go" -print0 | xargs -0 -r grep -nwiH -e 'message'`

	content := `{
		"name": "bash",
		"arguments": {
			"command": "find . -type f -name \"*.go\" -print0 | xargs -0 -r grep -nwiH -e 'message'"
		}
	}`

	candidate, err := parseToolCall(content)

	if err != nil {
		t.Fatalf("cannot parse tool call: %v", err)
	}

	if candidate.Name != "bash" {
		t.Errorf("unexpected tool name: %q", candidate.Name)
	}

	var arguments struct {
		Command string `json:"command"`
	}

	if err := json.Unmarshal(candidate.Arguments, &arguments); err != nil {
		t.Fatalf("cannot decode arguments: %v", err)
	}

	if arguments.Command != command {
		t.Errorf(
			"command mismatch:\nwant: %q\n got: %q",
			command,
			arguments.Command,
		)
	}
}