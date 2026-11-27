package main

import (
	"encoding/json"
	"fmt"
)

type NormalizationMode uint8

const (
	NormalizationDisabled NormalizationMode = iota
	NormalizationStrict
	NormalizationCompatibility
)

func (mode NormalizationMode) Validate() error {
	switch mode {
	case NormalizationDisabled,
		NormalizationStrict,
		NormalizationCompatibility:
		return nil

	default:
		return fmt.Errorf("unsupported normalization mode: %d", mode)
	}
}

func validateNormalizationPolicy(
	mode NormalizationMode,
	request *ChatCompletionRequest,
) error {
	if err := mode.Validate(); err != nil {
		return err
	}

	if mode == NormalizationDisabled {
		return fmt.Errorf("normalization is disabled")
	}

	if request == nil {
		return fmt.Errorf("missing request context")
	}

	if request.Stream {
		return fmt.Errorf("streaming normalization is not supported")
	}

	if len(request.ToolChoice) == 0 {
		if mode == NormalizationCompatibility {
			return nil
		}

		return fmt.Errorf("strict mode requires explicit tool choice")
	}

	var policy string

	if err := json.Unmarshal(request.ToolChoice, &policy); err == nil {
		switch policy {
		case "none":
			return fmt.Errorf("tool calls are prohibited")

		case "auto":
			if mode == NormalizationCompatibility {
				return nil
			}

			return fmt.Errorf("strict mode prohibits automatic tool choice")

		case "required":
			return nil

		default:
			return fmt.Errorf("unsupported tool choice: %q", policy)
		}
	}

	if _, err := parseToolChoiceFunction(request.ToolChoice); err != nil {
		return fmt.Errorf("invalid tool choice: %w", err)
	}

	return nil
}

func validateRawToolChoice(data json.RawMessage) error {
	if err := validateUniqueObjectKeys(data); err != nil {
		return fmt.Errorf("invalid tool choice JSON: %w", err)
	}

	var fields map[string]json.RawMessage

	if err := json.Unmarshal(data, &fields); err != nil {
		return fmt.Errorf("invalid tool choice object: %w", err)
	}

	for name := range fields {
		switch name {
		case "type", "function":
			continue
		default:
			return fmt.Errorf(
				"unsupported tool choice field: %q", name,
			)
		}
	}

	for _, name := range []string{"type", "function"} {
		if _, exists := fields[name]; !exists {
			return fmt.Errorf(
				"missing mandatory tool choice field: %q", name,
			)
		}
	}

	if err := validateJSONType("string", fields["type"]); err != nil {
		return fmt.Errorf("invalid tool choice type: %w", err)
	}

	if err := validateJSONType("object", fields["function"]); err != nil {
		return fmt.Errorf("invalid tool choice function: %w", err)
	}

	if err := validateRawToolChoiceFunction(fields["function"]); err != nil {
		return fmt.Errorf("invalid nested function: %w", err)
	}

	return nil
}

func validateRawToolChoiceFunction(data json.RawMessage) error {
	if err := validateUniqueObjectKeys(data); err != nil {
		return fmt.Errorf("invalid function JSON: %w", err)
	}

	var fields map[string]json.RawMessage

	if err := json.Unmarshal(data, &fields); err != nil {
		return fmt.Errorf("invalid function object: %w", err)
	}

	for name := range fields {
		if name != "name" {
			return fmt.Errorf(
				"unsupported function field: %q", name,
			)
		}
	}

	name, exists := fields["name"]

	if !exists {
		return fmt.Errorf("missing mandatory function name")
	}

	if err := validateJSONType("string", name); err != nil {
		return fmt.Errorf("invalid function name: %w", err)
	}

	return nil
}

func parseToolChoiceFunction(
	data json.RawMessage,
) (*ToolChoiceFunction, error) {
	if err := validateRawToolChoice(data); err != nil {
		return nil, err
	}

	var choice ToolChoiceFunction

	if err := json.Unmarshal(data, &choice); err != nil {
		return nil, fmt.Errorf("cannot decode tool choice: %w", err)
	}

	if choice.Type != "function" {
		return nil, fmt.Errorf(
			"unsupported tool choice type: %q", choice.Type,
		)
	}

	if choice.Function.Name == "" {
		return nil, fmt.Errorf("empty function name")
	}

	return &choice, nil
}

func parseNormalizationMode(value string) (NormalizationMode, error) {
	switch value {
	case "", "disabled":
		return NormalizationDisabled, nil

	case "strict":
		return NormalizationStrict, nil

	case "compatibility":
		return NormalizationCompatibility, nil

	default:
		return NormalizationDisabled,
			fmt.Errorf("unsupported normalization mode: %q", value)
	}
}

func (mode NormalizationMode) String() string {
	switch mode {
	case NormalizationDisabled:
		return "disabled"

	case NormalizationStrict:
		return "strict"

	case NormalizationCompatibility:
		return "compatibility"

	default:
		return fmt.Sprintf("unknown(%d)", uint8(mode))
	}
}
