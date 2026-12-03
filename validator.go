package main

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
)

func validateToolCall(
	candidate *ToolCallCandidate,
	request *ChatCompletionRequest,
) error {
	if candidate == nil {
		return fmt.Errorf("missing tool call candidate")
	}

	if candidate.Name == "" {
		return fmt.Errorf("empty tool name")
	}

	_, err := findToolDefinition(candidate.Name, request)

	return err
}

func validateToolChoice(
	candidate *ToolCallCandidate,
	request *ChatCompletionRequest,
) error {
	if candidate == nil || request == nil {
		return fmt.Errorf("missing candidate or request")
	}

	if len(request.ToolChoice) == 0 {
		return nil
	}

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

	specified, err := parseToolChoiceFunction(request.ToolChoice)

	if err != nil {
		return fmt.Errorf("invalid tool choice: %w", err)
	}

	if specified.Function.Name != candidate.Name {
		return fmt.Errorf("expected tool %q, received %q",
			specified.Function.Name, candidate.Name)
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

	if err := validateUniqueObjectKeys(candidate.Arguments); err != nil {
		return fmt.Errorf("invalid arguments JSON: %w", err)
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

func findToolDefinition(
	name string,
	request *ChatCompletionRequest,
) (*ToolDefinition, error) {
	if request == nil {
		return nil, fmt.Errorf("missing request context")
	}

	for i := range request.Tools {
		tool := &request.Tools[i]

		if tool.Type == "function" &&
			tool.Function.Name == name {
			return &tool.Function, nil
		}
	}

	return nil, fmt.Errorf("unknown tool: %s", name)
}

func validateToolSchema(
	candidate *ToolCallCandidate,
	request *ChatCompletionRequest,
) error {
	if candidate == nil {
		return fmt.Errorf("missing tool call candidate")
	}

	definition, err := findToolDefinition(
		candidate.Name,
		request,
	)
	if err != nil {
		return err
	}

	schema, err := parseSchema(definition.Parameters)
	if err != nil {
		return fmt.Errorf("cannot parse tool schema: %w", err)
	}

	if err := validateSchema(schema); err != nil {
		return fmt.Errorf("invalid tool schema: %w", err)
	}

	if schema.Type != "object" {
		return fmt.Errorf(
			"tool schema must have root type %q, received %q",
			"object",
			schema.Type,
		)
	}

	log.Printf(
		"Tool schema: name=%s type=%s properties=%d required=%v",
		candidate.Name,
		schema.Type,
		len(schema.Properties),
		schema.Required,
	)

	for name, property := range schema.Properties {
		log.Printf(
			"Schema property: name=%s type=%s",
			name,
			property.Type,
		)
	}

	if err := validateValue(schema, candidate.Arguments); err != nil {
		return fmt.Errorf("invalid tool arguments: %w", err)
	}

	log.Printf("Tool schema validation passed: %s", candidate.Name)

	return nil
}

func validateCandidate(
	candidate *ToolCallCandidate,
	request *ChatCompletionRequest,
) error {
	if err := validateToolCall(candidate, request); err != nil {
		return fmt.Errorf("tool name: %w", err)
	}

	if err := validateToolChoice(candidate, request); err != nil {
		return fmt.Errorf("tool choice: %w", err)
	}

	if err := validateToolArguments(candidate); err != nil {
		return fmt.Errorf("tool arguments: %w", err)
	}

	if err := validateToolSchema(candidate, request); err != nil {
		return fmt.Errorf("tool schema: %w", err)
	}

	return nil
}

func validateChoiceEligibility(choice Choice) error {
	if choice.Message.Role != "assistant" {
		return fmt.Errorf("unexpected message role: %q",
			choice.Message.Role)
	}

	if choice.FinishReason != "stop" {
		return fmt.Errorf("ineligible finish reason: %q",
			choice.FinishReason)
	}

	if len(choice.Message.ToolCalls) != 0 {
		return fmt.Errorf("native tool calls already present")
	}

	if choice.Message.Content == nil {
		return fmt.Errorf("missing message content")
	}

	if strings.TrimSpace(*choice.Message.Content) == "" {
		return fmt.Errorf("empty message content")
	}

	return nil
}
