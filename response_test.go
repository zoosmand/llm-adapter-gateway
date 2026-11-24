package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidateRawResponse(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid root objects
		{"Empty_object",
			`{}`,
			""},

		{"Canonical_fields",
			`{"id":"test","model":"qwen","choices":[]}`,
			""},

		{"ID_only",
			`{"id":"test"}`,
			""},

		{"Model_only",
			`{"model":"qwen"}`,
			""},

		{"Choices_only",
			`{"choices":[]}`,
			""},

		{"Unknown_fields",
			`{"usage":{},"timings":{},"custom":null}`,
			""},

		{"Canonical_and_unknown",
			`{"id":"test","model":"qwen","choices":[],"usage":{}}`,
			""},

		// Noncanonical field names
		{"Invalid_id",
			`{"ID":"test"}`,
			`invalid response field: invalid field name "ID": expected "id"`},

		{"Invalid_model",
			`{"Model":"qwen"}`,
			`invalid response field: invalid field name "Model": expected "model"`},

		{"Invalid_choices",
			`{"Choices":[]}`,
			`invalid response field: invalid field name "Choices": expected "choices"`},

		{"Conflicting_id",
			`{"id":"first","ID":"second"}`,
			`invalid response field: invalid field name "ID": expected "id"`},

		{"Conflicting_model",
			`{"model":"first","Model":"second"}`,
			`invalid response field: invalid field name "Model": expected "model"`},

		{"Conflicting_choices",
			`{"choices":[],"Choices":[]}`,
			`invalid response field: invalid field name "Choices": expected "choices"`},

		// Unicode and escaped field names
		{"Unicode_case_variant",
			`{"choice\u017f":[]}`,
			"invalid response field:"},

		{"Escaped_canonical_field",
			`{"\u0063hoices":[]}`,
			""},

		{"Escaped_noncanonical_field",
			`{"\u0043hoices":[]}`,
			`invalid response field: invalid field name "Choices": expected "choices"`},

		// Invalid root values
		{"Null",
			`null`,
			"response must be a JSON object"},

		{"Array",
			`[]`,
			"invalid response object:"},

		{"String",
			`"completion"`,
			"invalid response object:"},

		{"Numeric",
			`123`,
			"invalid response object:"},

		{"Boolean",
			`true`,
			"invalid response object:"},

		{"Malformed_JSON",
			`{"choices":[`,
			"invalid response object:"},

		{"Trailing_JSON",
			`{} {}`,
			"invalid response object:"},

		{"Empty_body",
			"",
			"invalid response object:"},

		// Current validation boundaries
		{"Null_id",
			`{"id":null}`,
			`invalid response field "id":`},

		{"Null_choices",
			`{"choices":null}`,
			`invalid response field "choices":`},

		{"Invalid_choices_type",
			`{"choices":123}`,
			`invalid response field "choices":`},

		{"Nested_fields_not_validated_yet",
			`{"choices":[{"Finish_Reason":"stop"}]}`,
			""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawResponse(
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
				t.Errorf(
					"expected error prefix %q, got %q",
					tt.wantError,
					err.Error(),
				)
			}
		})
	}
}

func TestValidateResponseFieldTypes(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid field types
		{"Empty_object",
			`{}`,
			""},

		{"Valid_fields",
			`{"id":"test","model":"qwen","choices":[]}`,
			""},

		{"ID_only",
			`{"id":"test"}`,
			""},

		{"Model_only",
			`{"model":"qwen"}`,
			""},

		{"Choices_only",
			`{"choices":[]}`,
			""},

		{"Empty_id",
			`{"id":""}`,
			""},

		{"Empty_model",
			`{"model":""}`,
			""},

		{"Unknown_field",
			`{"custom":null}`,
			""},

		{"Known_and_unknown_fields",
			`{"id":"test","usage":{},"custom":null}`,
			""},

		// Explicit null values
		{"Null_id",
			`{"id":null}`,
			`invalid response field "id":`},

		{"Null_model",
			`{"model":null}`,
			`invalid response field "model":`},

		{"Null_choices",
			`{"choices":null}`,
			`invalid response field "choices":`},

		// Invalid ID types
		{"Numeric_id",
			`{"id":123}`,
			`invalid response field "id":`},

		{"Boolean_id",
			`{"id":true}`,
			`invalid response field "id":`},

		{"Object_id",
			`{"id":{}}`,
			`invalid response field "id":`},

		{"Array_id",
			`{"id":[]}`,
			`invalid response field "id":`},

		// Invalid model types
		{"Numeric_model",
			`{"model":123}`,
			`invalid response field "model":`},

		{"Boolean_model",
			`{"model":false}`,
			`invalid response field "model":`},

		{"Object_model",
			`{"model":{}}`,
			`invalid response field "model":`},

		{"Array_model",
			`{"model":[]}`,
			`invalid response field "model":`},

		// Invalid choices types
		{"String_choices",
			`{"choices":"invalid"}`,
			`invalid response field "choices":`},

		{"Numeric_choices",
			`{"choices":123}`,
			`invalid response field "choices":`},

		{"Boolean_choices",
			`{"choices":false}`,
			`invalid response field "choices":`},

		{"Object_choices",
			`{"choices":{}}`,
			`invalid response field "choices":`},

		// Deterministic validation priority
		{"ID_priority",
			`{"id":null,"model":123,"choices":{}}`,
			`invalid response field "id":`},

		{"ID_priority_reversed_JSON_order",
			`{"choices":{},"model":123,"id":null}`,
			`invalid response field "id":`},

		{"Model_priority",
			`{"id":"test","model":null,"choices":{}}`,
			`invalid response field "model":`},

		{"Model_priority_without_id",
			`{"choices":{},"model":null}`,
			`invalid response field "model":`},

		{"Choices_after_valid_strings",
			`{"id":"test","model":"qwen","choices":null}`,
			`invalid response field "choices":`},

		// Current validation boundaries
		{"Nested_empty_choice",
			`{"choices":[{}]}`,
			""},

		{"Nested_null_choice",
			`{"choices":[null]}`,
			""},

		{"Nested_invalid_choice_type",
			`{"choices":[123]}`,
			""},

		{"Noncanonical_field_not_validated_here",
			`{"Choices":null}`,
			""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var fields map[string]json.RawMessage

			if err := json.Unmarshal(
				[]byte(tt.data),
				&fields,
			); err != nil {
				t.Fatalf("invalid test fixture: %v", err)
			}

			err := validateResponseFieldTypes(fields)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}

			if err == nil {
				t.Fatalf(
					"expected error: %q",
					tt.wantError,
				)
			}

			if !strings.HasPrefix(err.Error(), tt.wantError) {
				t.Errorf(
					"expected error prefix %q, got %q",
					tt.wantError,
					err.Error(),
				)
			}
		})
	}
}

func TestValidateRawResponseFieldTypes(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid responses
		{"Empty_object",
			`{}`,
			""},

		{"Valid_completion",
			`{"id":"test","model":"qwen","choices":[]}`,
			""},

		{"Optional_id",
			`{"model":"qwen","choices":[]}`,
			""},

		{"Optional_model",
			`{"id":"test","choices":[]}`,
			""},

		{"Optional_choices",
			`{"id":"test","model":"qwen"}`,
			""},

		{"Unknown_metadata",
			`{"choices":[],"usage":{},"timings":{},"custom":null}`,
			""},

		{"Escaped_canonical_field",
			`{"\u0063hoices":[]}`,
			""},

		// Field type errors
		{"Null_id",
			`{"id":null}`,
			`invalid response field "id":`},

		{"Numeric_id",
			`{"id":123}`,
			`invalid response field "id":`},

		{"Null_model",
			`{"model":null}`,
			`invalid response field "model":`},

		{"Boolean_model",
			`{"model":true}`,
			`invalid response field "model":`},

		{"Null_choices",
			`{"choices":null}`,
			`invalid response field "choices":`},

		{"Object_choices",
			`{"choices":{}}`,
			`invalid response field "choices":`},

		{"String_choices",
			`{"choices":"invalid"}`,
			`invalid response field "choices":`},

		// Canonical field-name priority
		{"Invalid_name_before_invalid_id",
			`{"Choices":[],"id":null}`,
			`invalid response field: invalid field name "Choices":`},

		{"Invalid_name_before_invalid_model",
			`{"ID":"test","model":null}`,
			`invalid response field: invalid field name "ID":`},

		{"Invalid_name_before_invalid_choices",
			`{"Model":"qwen","choices":null}`,
			`invalid response field: invalid field name "Model":`},

		{"Unicode_name_priority",
			`{"choice\u017f":[],"id":null}`,
			"invalid response field:"},

		// Field type priority
		{"ID_before_model_and_choices",
			`{"id":null,"model":123,"choices":{}}`,
			`invalid response field "id":`},

		{"ID_priority_reversed_order",
			`{"choices":{},"model":123,"id":null}`,
			`invalid response field "id":`},

		{"Model_before_choices",
			`{"id":"test","model":null,"choices":{}}`,
			`invalid response field "model":`},

		// Current validation boundaries
		{"Empty_choice_object",
			`{"choices":[{}]}`,
			""},

		{"Null_choice",
			`{"choices":[null]}`,
			""},

		{"Invalid_nested_field",
			`{"choices":[{"Finish_Reason":"stop"}]}`,
			""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawResponse(
				json.RawMessage(tt.data),
			)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}

			if err == nil {
				t.Fatalf(
					"expected error: %q",
					tt.wantError,
				)
			}

			if !strings.HasPrefix(err.Error(), tt.wantError) {
				t.Errorf(
					"expected error prefix %q, got %q",
					tt.wantError,
					err.Error(),
				)
			}
		})
	}
}