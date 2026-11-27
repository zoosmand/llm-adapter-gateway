package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNormalizationModeValidate(t *testing.T) {
	tests := []struct {
		name      string
		mode      NormalizationMode
		wantError string
	}{
		{"Disabled", NormalizationDisabled, ""},
		{"Strict", NormalizationStrict, ""},
		{"Compatibility", NormalizationCompatibility, ""},
		{"Unknown_mode", NormalizationMode(3),
			"unsupported normalization mode:"},
		{"Arbitrary_mode", NormalizationMode(42),
			"unsupported normalization mode:"},
		{"Maximum_value", NormalizationMode(255),
			"unsupported normalization mode:"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.mode.Validate()

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("expected error: %q", tt.wantError)
			}

			if !strings.HasPrefix(err.Error(), tt.wantError) {
				t.Errorf("expected error prefix %q, got %q",
					tt.wantError, err.Error())
			}
		})
	}
}

func TestValidateNormalizationPolicyInitial(t *testing.T) {
	tests := []struct {
		name      string
		mode      NormalizationMode
		request   *ChatCompletionRequest
		wantError string
	}{
		{
			"Unknown_mode",
			NormalizationMode(42),
			&ChatCompletionRequest{},
			"unsupported normalization mode:",
		},
		{
			"Disabled",
			NormalizationDisabled,
			&ChatCompletionRequest{},
			"normalization is disabled",
		},
		{
			"Missing_request",
			NormalizationStrict,
			nil,
			"missing request context",
		},
		{
			"Strict_streaming",
			NormalizationStrict,
			&ChatCompletionRequest{Stream: true},
			"streaming normalization is not supported",
		},
		{
			"Compatibility_streaming",
			NormalizationCompatibility,
			&ChatCompletionRequest{Stream: true},
			"streaming normalization is not supported",
		},
		{
			"Strict_unspecified",
			NormalizationStrict,
			&ChatCompletionRequest{},
			"strict mode requires explicit tool choice",
		},
		{
			"Compatibility_unspecified",
			NormalizationCompatibility,
			&ChatCompletionRequest{},
			"",
		},
		{
			"Explicit_required",
			NormalizationStrict,
			&ChatCompletionRequest{
				ToolChoice: json.RawMessage(`"required"`),
			},
			"",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateNormalizationPolicy(
				tt.mode,
				tt.request,
			)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("expected error: %q", tt.wantError)
			}

			if !strings.HasPrefix(err.Error(), tt.wantError) {
				t.Errorf("expected error prefix %q, got %q",
					tt.wantError, err.Error())
			}
		})
	}
}

func TestValidateNormalizationPolicyStringChoice(t *testing.T) {
	tests := []struct {
		name       string
		mode       NormalizationMode
		toolChoice string
		wantError  string
	}{
		{"Disabled_none",
			NormalizationDisabled, `"none"`,
			"normalization is disabled"},
		{"Disabled_auto",
			NormalizationDisabled, `"auto"`,
			"normalization is disabled"},
		{"Disabled_required",
			NormalizationDisabled, `"required"`,
			"normalization is disabled"},

		{"Strict_none",
			NormalizationStrict, `"none"`,
			"tool calls are prohibited"},
		{"Strict_auto",
			NormalizationStrict, `"auto"`,
			"strict mode prohibits automatic tool choice"},
		{"Strict_required",
			NormalizationStrict, `"required"`, ""},

		{"Compatibility_none",
			NormalizationCompatibility, `"none"`,
			"tool calls are prohibited"},
		{"Compatibility_auto",
			NormalizationCompatibility, `"auto"`, ""},
		{"Compatibility_required",
			NormalizationCompatibility, `"required"`, ""},

		{"Unknown_choice",
			NormalizationCompatibility, `"unknown"`,
			"unsupported tool choice:"},
		{"Empty_choice",
			NormalizationCompatibility, `""`,
			"unsupported tool choice:"},
		{"Null_choice",
			NormalizationCompatibility, `null`,
			"unsupported tool choice:"},
		{"Uppercase_choice",
			NormalizationCompatibility, `"AUTO"`,
			"unsupported tool choice:"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := &ChatCompletionRequest{
				ToolChoice: json.RawMessage(tt.toolChoice),
			}

			err := validateNormalizationPolicy(
				tt.mode,
				request,
			)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("expected error: %q", tt.wantError)
			}

			if !strings.HasPrefix(err.Error(), tt.wantError) {
				t.Errorf("expected error prefix %q, got %q",
					tt.wantError, err.Error())
			}
		})
	}
}

func TestValidateRawToolChoice(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		{
			"Valid",
			`{"type":"function","function":{"name":"bash"}}`,
			"",
		},
		{
			"Duplicate_type",
			`{"type":"function","type":"function"}`,
			"invalid tool choice JSON:",
		},
		{
			"Duplicate_nested_name",
			`{"type":"function","function":{"name":"bash","name":"read"}}`,
			"invalid tool choice JSON:",
		},
		{
			"Capitalized_type",
			`{"Type":"function","function":{"name":"bash"}}`,
			"unsupported tool choice field:",
		},
		{
			"Capitalized_function",
			`{"type":"function","Function":{"name":"bash"}}`,
			"unsupported tool choice field:",
		},
		{
			"Unknown_field",
			`{"type":"function","function":{"name":"bash"},"extra":true}`,
			"unsupported tool choice field:",
		},
		{
			"Array",
			`[]`,
			"invalid tool choice JSON:",
		},
		{
			"Null",
			`null`,
			"invalid tool choice JSON:",
		},
		{
			"Trailing_object",
			`{} {}`,
			"invalid tool choice JSON:",
		},
		{
			"Empty_object",
			`{}`,
			"missing mandatory tool choice field:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawToolChoice(
				json.RawMessage(tt.data),
			)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("expected error: %q", tt.wantError)
			}

			if !strings.HasPrefix(err.Error(), tt.wantError) {
				t.Errorf("expected error prefix %q, got %q",
					tt.wantError, err.Error())
			}
		})
	}
}

func TestValidateRawToolChoiceRootFields(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		{
			"Valid",
			`{"type":"function","function":{"name":"bash"}}`,
			"",
		},
		{
			"Missing_type",
			`{"function":{"name":"bash"}}`,
			"missing mandatory tool choice field:",
		},
		{
			"Missing_function",
			`{"type":"function"}`,
			"missing mandatory tool choice field:",
		},
		{
			"Null_type",
			`{"type":null,"function":{}}`,
			"invalid tool choice type:",
		},
		{
			"Numeric_type",
			`{"type":42,"function":{}}`,
			"invalid tool choice type:",
		},
		{
			"Boolean_type",
			`{"type":true,"function":{}}`,
			"invalid tool choice type:",
		},
		{
			"Object_type",
			`{"type":{},"function":{}}`,
			"invalid tool choice type:",
		},
		{
			"Array_type",
			`{"type":[],"function":{}}`,
			"invalid tool choice type:",
		},
		{
			"Null_function",
			`{"type":"function","function":null}`,
			"invalid tool choice function:",
		},
		{
			"String_function",
			`{"type":"function","function":"bash"}`,
			"invalid tool choice function:",
		},
		{
			"Numeric_function",
			`{"type":"function","function":42}`,
			"invalid tool choice function:",
		},
		{
			"Boolean_function",
			`{"type":"function","function":true}`,
			"invalid tool choice function:",
		},
		{
			"Array_function",
			`{"type":"function","function":[]}`,
			"invalid tool choice function:",
		},
		{
			"Unknown_type",
			`{"type":"unknown","function":{"name":"bash"}}`,
			"",
		},
		{
			"Empty_type",
			`{"type":"","function":{"name":"bash"}}`,
			"",
		},
		{
			"Empty_function",
			`{"type":"function","function":{}}`,
			"invalid nested function: missing mandatory function name",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawToolChoice(
				json.RawMessage(tt.data),
			)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("expected error: %q", tt.wantError)
			}

			if !strings.HasPrefix(err.Error(), tt.wantError) {
				t.Errorf("expected error prefix %q, got %q",
					tt.wantError, err.Error())
			}
		})
	}
}

func TestValidateRawToolChoiceFunction(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		{"Valid_bash",
			`{"name":"bash"}`, ""},
		{"Valid_read",
			`{"name":"read"}`, ""},
		{"Empty_name",
			`{"name":""}`, ""},

		{"Missing_name",
			`{}`,
			"missing mandatory function name"},
		{"Capitalized_name",
			`{"Name":"bash"}`,
			"unsupported function field:"},
		{"Unknown_field",
			`{"name":"bash","extra":true}`,
			"unsupported function field:"},

		{"Null_name",
			`{"name":null}`,
			"invalid function name:"},
		{"Numeric_name",
			`{"name":42}`,
			"invalid function name:"},
		{"Boolean_name",
			`{"name":true}`,
			"invalid function name:"},
		{"Array_name",
			`{"name":[]}`,
			"invalid function name:"},
		{"Object_name",
			`{"name":{}}`,
			"invalid function name:"},

		{"Duplicate_name",
			`{"name":"bash","name":"read"}`,
			"invalid function JSON:"},
		{"Case_variant_name",
			`{"name":"bash","Name":"read"}`,
			"unsupported function field:"},
		{"Null_object",
			`null`,
			"invalid function JSON:"},
		{"Array_object",
			`[]`,
			"invalid function JSON:"},
		{"String_object",
			`"bash"`,
			"invalid function JSON:"},
		{"Trailing_object",
			`{"name":"bash"} {}`,
			"invalid function JSON:"},
		{"Malformed_JSON",
			`{"name":"bash"`,
			"invalid function JSON:"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawToolChoiceFunction(
				json.RawMessage(tt.data),
			)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("expected error: %q", tt.wantError)
			}

			if !strings.HasPrefix(err.Error(), tt.wantError) {
				t.Errorf("expected error prefix %q, got %q",
					tt.wantError, err.Error())
			}
		})
	}
}

func TestParseToolChoiceFunction(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantName  string
		wantError string
	}{
		{
			"Valid_bash",
			`{"type":"function","function":{"name":"bash"}}`,
			"bash", "",
		},
		{
			"Valid_read",
			`{"type":"function","function":{"name":"read"}}`,
			"read", "",
		},
		{
			"Unknown_type",
			`{"type":"unknown","function":{"name":"bash"}}`,
			"", "unsupported tool choice type:",
		},
		{
			"Uppercase_type",
			`{"type":"FUNCTION","function":{"name":"bash"}}`,
			"", "unsupported tool choice type:",
		},
		{
			"Empty_type",
			`{"type":"","function":{"name":"bash"}}`,
			"", "unsupported tool choice type:",
		},
		{
			"Empty_name",
			`{"type":"function","function":{"name":""}}`,
			"", "empty function name",
		},
		{
			"Missing_name",
			`{"type":"function","function":{}}`,
			"", "invalid nested function:",
		},
		{
			"Null_name",
			`{"type":"function","function":{"name":null}}`,
			"", "invalid nested function:",
		},
		{
			"Numeric_name",
			`{"type":"function","function":{"name":42}}`,
			"", "invalid nested function:",
		},
		{
			"Case_variant_name",
			`{"type":"function","function":{"name":"bash","Name":"read"}}`,
			"", "invalid nested function:",
		},
		{
			"Duplicate_name",
			`{"type":"function","function":{"name":"bash","name":"read"}}`,
			"", "invalid tool choice JSON:",
		},
		{
			"Malformed_JSON",
			`{"type":"function"`,
			"", "invalid tool choice JSON:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			choice, err := parseToolChoiceFunction(
				json.RawMessage(tt.data),
			)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}

				if choice == nil {
					t.Fatal("expected non-nil tool choice")
				}

				if choice.Type != "function" {
					t.Errorf("unexpected type: %q", choice.Type)
				}

				if choice.Function.Name != tt.wantName {
					t.Errorf("expected name %q, got %q",
						tt.wantName, choice.Function.Name)
				}

				return
			}

			if err == nil {
				t.Fatalf("expected error: %q", tt.wantError)
			}

			if !strings.HasPrefix(err.Error(), tt.wantError) {
				t.Errorf("expected error prefix %q, got %q",
					tt.wantError, err.Error())
			}

			if choice != nil {
				t.Error("expected nil tool choice on error")
			}
		})
	}
}

func TestValidateNormalizationPolicyNamedChoice(t *testing.T) {
	const validChoice = `{"type":"function","function":{"name":"bash"}}`

	tests := []struct {
		name       string
		mode       NormalizationMode
		toolChoice string
		wantError  string
	}{
		{"Disabled_valid",
			NormalizationDisabled, validChoice,
			"normalization is disabled"},

		{"Strict_valid",
			NormalizationStrict, validChoice, ""},

		{"Compatibility_valid",
			NormalizationCompatibility, validChoice, ""},

		{"Strict_unknown_type",
			NormalizationStrict,
			`{"type":"unknown","function":{"name":"bash"}}`,
			"invalid tool choice: unsupported tool choice type:"},

		{"Compatibility_unknown_type",
			NormalizationCompatibility,
			`{"type":"unknown","function":{"name":"bash"}}`,
			"invalid tool choice: unsupported tool choice type:"},

		{"Strict_empty_name",
			NormalizationStrict,
			`{"type":"function","function":{"name":""}}`,
			"invalid tool choice: empty function name"},

		{"Compatibility_empty_name",
			NormalizationCompatibility,
			`{"type":"function","function":{"name":""}}`,
			"invalid tool choice: empty function name"},

		{"Missing_function",
			NormalizationStrict,
			`{"type":"function"}`,
			"invalid tool choice: missing mandatory tool choice field:"},

		{"Missing_name",
			NormalizationCompatibility,
			`{"type":"function","function":{}}`,
			"invalid tool choice: invalid nested function:"},

		{"Duplicate_name",
			NormalizationStrict,
			`{"type":"function","function":{"name":"bash","name":"read"}}`,
			"invalid tool choice: invalid tool choice JSON:"},

		{"Case_variant_name",
			NormalizationCompatibility,
			`{"type":"function","function":{"name":"bash","Name":"read"}}`,
			"invalid tool choice: invalid nested function:"},

		{"Empty_object",
			NormalizationStrict, `{}`,
			"invalid tool choice: missing mandatory tool choice field:"},

		{"Array",
			NormalizationCompatibility, `[]`,
			"invalid tool choice: invalid tool choice JSON:"},

		{"Numeric",
			NormalizationStrict, `42`,
			"invalid tool choice: invalid tool choice JSON:"},

		{"Boolean",
			NormalizationCompatibility, `true`,
			"invalid tool choice: invalid tool choice JSON:"},

		{"Malformed_JSON",
			NormalizationStrict, `{"type":"function"`,
			"invalid tool choice: invalid tool choice JSON:"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := &ChatCompletionRequest{
				ToolChoice: json.RawMessage(tt.toolChoice),
			}

			err := validateNormalizationPolicy(
				tt.mode,
				request,
			)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("expected error: %q", tt.wantError)
			}

			if !strings.HasPrefix(err.Error(), tt.wantError) {
				t.Errorf("expected error prefix %q, got %q",
					tt.wantError, err.Error())
			}
		})
	}
}

func TestParseNormalizationMode(t *testing.T) {
	tests := []struct {
		name      string
		value     string
		wantMode  NormalizationMode
		wantError string
	}{
		{"Empty", "", NormalizationDisabled, ""},
		{"Disabled", "disabled", NormalizationDisabled, ""},
		{"Strict", "strict", NormalizationStrict, ""},
		{"Compatibility", "compatibility", NormalizationCompatibility, ""},

		{"Unknown", "unknown", NormalizationDisabled,
			"unsupported normalization mode:"},

		{"Uppercase", "STRICT", NormalizationDisabled,
			"unsupported normalization mode:"},

		{"Mixed_case", "Strict", NormalizationDisabled,
			"unsupported normalization mode:"},

		{"Leading_space", " strict", NormalizationDisabled,
			"unsupported normalization mode:"},

		{"Trailing_space", "strict ", NormalizationDisabled,
			"unsupported normalization mode:"},

		{"Whitespace", " ", NormalizationDisabled,
			"unsupported normalization mode:"},

		{"Numeric", "1", NormalizationDisabled,
			"unsupported normalization mode:"},

		{"Tab", "\t", NormalizationDisabled,
			"unsupported normalization mode:"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mode, err := parseNormalizationMode(tt.value)

			if mode != tt.wantMode {
				t.Errorf("expected mode %d, got %d",
					tt.wantMode, mode)
			}

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("expected error: %q", tt.wantError)
			}

			if !strings.HasPrefix(err.Error(), tt.wantError) {
				t.Errorf("expected error prefix %q, got %q",
					tt.wantError, err.Error())
			}
		})
	}
}

func TestNormalizationModeString(t *testing.T) {
	tests := []struct {
		name string
		mode NormalizationMode
		want string
	}{
		{"Disabled", NormalizationDisabled, "disabled"},
		{"Strict", NormalizationStrict, "strict"},
		{"Compatibility", NormalizationCompatibility, "compatibility"},
		{"Unknown_3", NormalizationMode(3), "unknown(3)"},
		{"Unknown_100", NormalizationMode(100), "unknown(100)"},
		{"Unknown_255", NormalizationMode(255), "unknown(255)"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.mode.String()

			if got != tt.want {
				t.Errorf("expected %q, got %q",
					tt.want, got)
			}
		})
	}
}
