package main

import "fmt"
import "encoding/json"

func validateToolCall(
	candidate *ToolCallCandidate,
	request *ChatCompletionRequest,
) error {
	if candidate == nil {
		return fmt.Errorf("missing tool call candidate")
	}

	if request == nil {
		return fmt.Errorf("missing request context")
	}

	if candidate.Name == "" {
		return fmt.Errorf("empty tool name")
	}

	for _, tool := range request.Tools {
		if tool.Type == "function" &&
			tool.Function.Name == candidate.Name {
			return nil
		}
	}

	return fmt.Errorf(
		"unknown tool: %s",
		candidate.Name,
	)
}

func validateToolChoice(
	candidate *ToolCallCandidate,
	request *ChatCompletionRequest,
) error {
	if candidate == nil || request == nil {
		return fmt.Errorf("missing candidate or request")
	}

	// Default behavior.
	if len(request.ToolChoice) == 0 {
		return nil
	}

	// String-based policy.
	var policy string

	if err := json.Unmarshal(request.ToolChoice, &policy); err == nil {
		switch policy {
		case "auto", "required":
			return nil

		case "none":
			return fmt.Errorf("tool calls are prohibited")

		default:
			return fmt.Errorf("unsupported tool choice: %q", policy)
		}
	}

	// Object-based policy.
	var specified ToolChoiceFunction

	if err := json.Unmarshal(request.ToolChoice, &specified); err != nil {
		return fmt.Errorf("invalid tool choice: %w", err)
	}

	if specified.Type != "function" {
		return fmt.Errorf("unsupported tool choice type")
	}

	if specified.Function.Name != candidate.Name {
		return fmt.Errorf(
			"expected tool %q, received %q",
			specified.Function.Name,
			candidate.Name,
		)
	}

	return nil
}

func validateToolArguments(candidate *ToolCallCandidate) error {
	if candidate == nil {
		return fmt.Errorf("missing tool call candidate")
	}

	if len(candidate.Arguments) == 0 {
		return fmt.Errorf("missing tool arguments")
	}

	var arguments map[string]json.RawMessage

	if err := json.Unmarshal(candidate.Arguments, &arguments); err != nil {
		return fmt.Errorf("invalid arguments object: %w", err)
	}

	if arguments == nil {
		return fmt.Errorf("arguments must not be null")
	}

	return nil
}