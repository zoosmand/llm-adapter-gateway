package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

func generateToolCallID() (string, error) {
	var randomBytes [16]byte

	if _, err := rand.Read(randomBytes[:]); err != nil {
		return "", fmt.Errorf(
			"cannot generate tool call ID: %w",
			err,
		)
	}

	return "call_" + hex.EncodeToString(randomBytes[:]), nil
}

func buildNativeToolCall(
	candidate ToolCallCandidate,
) (ToolCall, error) {
	id, err := generateToolCallID()

	if err != nil {
		return ToolCall{}, err
	}

	return ToolCall{
		ID:   id,
		Type: "function",
		Function: FunctionCall{
			Name:      candidate.Name,
			Arguments: string(candidate.Arguments),
		},
	}, nil
}

func transformRawMessage(
	data json.RawMessage,
	call ToolCall,
) (json.RawMessage, error) {
	var fields map[string]json.RawMessage

	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, fmt.Errorf(
			"cannot decode message for transformation: %w",
			err,
		)
	}

	if fields == nil {
		return nil, fmt.Errorf(
			"message must be a JSON object",
		)
	}

	if value, exists := fields["tool_calls"]; exists {
		var existingCalls []json.RawMessage

		if err := json.Unmarshal(value, &existingCalls); err != nil {
			return nil, fmt.Errorf(
				"cannot decode existing tool calls: %w",
				err,
			)
		}

		if existingCalls == nil {
			return nil, fmt.Errorf(
				"existing tool calls must be a JSON array",
			)
		}

		if len(existingCalls) != 0 {
			return nil, fmt.Errorf(
				"cannot overwrite existing native tool calls",
			)
		}
	}

	encodedCalls, err := json.Marshal([]ToolCall{call})

	if err != nil {
		return nil, fmt.Errorf(
			"cannot encode native tool calls: %w",
			err,
		)
	}

	fields["content"] = json.RawMessage("null")
	fields["tool_calls"] = encodedCalls

	transformed, err := json.Marshal(fields)

	if err != nil {
		return nil, fmt.Errorf(
			"cannot encode transformed message: %w",
			err,
		)
	}

	return transformed, nil
}

func transformRawChoice(
	data json.RawMessage,
	call ToolCall,
) (json.RawMessage, error) {
	var fields map[string]json.RawMessage

	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, fmt.Errorf(
			"cannot decode choice for transformation: %w",
			err,
		)
	}

	if fields == nil {
		return nil, fmt.Errorf(
			"choice must be a JSON object",
		)
	}

	rawFinishReason, exists := fields["finish_reason"]

	if !exists {
		return nil, fmt.Errorf(
			"missing choice finish reason",
		)
	}

	if err := validateJSONType(
		"string",
		rawFinishReason,
	); err != nil {
		return nil, fmt.Errorf(
			"invalid choice finish reason: %w",
			err,
		)
	}

	var finishReason string

	if err := json.Unmarshal(
		rawFinishReason,
		&finishReason,
	); err != nil {
		return nil, fmt.Errorf(
			"cannot decode choice finish reason: %w",
			err,
		)
	}

	if finishReason != "stop" {
		return nil, fmt.Errorf(
			"cannot transform choice with finish reason %q",
			finishReason,
		)
	}

	rawMessage, exists := fields["message"]

	if !exists {
		return nil, fmt.Errorf(
			"missing choice message",
		)
	}

	transformedMessage, err := transformRawMessage(
		rawMessage,
		call,
	)

	if err != nil {
		return nil, fmt.Errorf(
			"cannot transform choice message: %w",
			err,
		)
	}

	fields["message"] = transformedMessage
	fields["finish_reason"] = json.RawMessage(`"tool_calls"`)

	transformed, err := json.Marshal(fields)

	if err != nil {
		return nil, fmt.Errorf(
			"cannot encode transformed choice: %w",
			err,
		)
	}

	return transformed, nil
}

func transformRawResponse(
	data json.RawMessage,
	calls map[int]ToolCall,
) (json.RawMessage, error) {
	if len(calls) == 0 {
		return data, nil
	}

	var fields map[string]json.RawMessage

	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, fmt.Errorf(
			"cannot decode response for transformation: %w",
			err,
		)
	}

	if fields == nil {
		return nil, fmt.Errorf(
			"response must be a JSON object",
		)
	}

	rawChoices, exists := fields["choices"]

	if !exists {
		return nil, fmt.Errorf(
			"missing response choices",
		)
	}

	var choices []json.RawMessage

	if err := json.Unmarshal(
		rawChoices,
		&choices,
	); err != nil {
		return nil, fmt.Errorf(
			"cannot decode response choices: %w",
			err,
		)
	}

	if choices == nil {
		return nil, fmt.Errorf(
			"response choices must be a JSON array",
		)
	}

	for position := range calls {
		if position < 0 || position >= len(choices) {
			return nil, fmt.Errorf(
				"transformation position %d out of range for %d choices",
				position,
				len(choices),
			)
		}
	}

	for position, choice := range choices {
		call, exists := calls[position]

		if !exists {
			continue
		}

		transformedChoice, err := transformRawChoice(
			choice,
			call,
		)

		if err != nil {
			return nil, fmt.Errorf(
				"cannot transform choice [%d]: %w",
				position,
				err,
			)
		}

		choices[position] = transformedChoice
	}

	encodedChoices, err := json.Marshal(choices)

	if err != nil {
		return nil, fmt.Errorf(
			"cannot encode transformed choices: %w",
			err,
		)
	}

	fields["choices"] = encodedChoices

	transformed, err := json.Marshal(fields)

	if err != nil {
		return nil, fmt.Errorf(
			"cannot encode transformed response: %w",
			err,
		)
	}

	return transformed, nil
}

func validateTransformationCallIDs(
	completion ChatCompletion,
	calls map[int]ToolCall,
) error {
	seen := make(map[string]struct{})

	for _, choice := range completion.Choices {
		for _, call := range choice.Message.ToolCalls {
			seen[call.ID] = struct{}{}
		}
	}

	for position := range completion.Choices {
		call, exists := calls[position]

		if !exists {
			continue
		}

		if _, exists := seen[call.ID]; exists {
			return fmt.Errorf(
				"tool call ID collision at choice [%d]: %q",
				position,
				call.ID,
			)
		}

		seen[call.ID] = struct{}{}
	}

	return nil
}
