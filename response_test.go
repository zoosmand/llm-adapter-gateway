package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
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
			`missing mandatory response field: "choices"`},

		{"Canonical_fields",
			`{"id":"test","model":"qwen","choices":[]}`,
			""},

		{"ID_only",
			`{"id":"test"}`,
			`missing mandatory response field: "choices"`},

		{"Model_only",
			`{"model":"qwen"}`,
			`missing mandatory response field: "choices"`},

		{"Choices_only",
			`{"choices":[]}`,
			""},

		{"Unknown_fields",
			`{"usage":{},"timings":{},"custom":null}`,
			`missing mandatory response field: "choices"`},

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
			`{"id":null,"choices":[]}`,
			`invalid response field "id":`},

		{"Null_choices",
			`{"choices":null}`,
			`invalid response field "choices":`},

		{"Invalid_choices_type",
			`{"choices":123}`,
			`invalid response field "choices":`},

		{"Invalid_nested_choice",
			`{"choices":[{}]}`,
			`invalid response choices: invalid choice [0]: missing mandatory choice field: "index"`},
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
			`missing mandatory response field: "choices"`},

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
			`missing mandatory response field: "choices"`},

		{"Unknown_metadata",
			`{"choices":[],"usage":{},"timings":{},"custom":null}`,
			""},

		{"Escaped_canonical_field",
			`{"\u0063hoices":[]}`,
			""},

		// Field type errors
		{"Null_id",
			`{"id":null,"choices":[]}`,
			`invalid response field "id":`},

		{"Numeric_id",
			`{"id":123,"choices":[]}`,
			`invalid response field "id":`},

		{"Null_model",
			`{"model":null,"choices":[]}`,
			`invalid response field "model":`},

		{"Boolean_model",
			`{"model":true,"choices":[]}`,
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
			`invalid response choices: invalid choice [0]: missing mandatory choice field: "index"`},

		{"Null_choice",
			`{"choices":[null]}`,
			`invalid response choices: invalid choice [0]: choice must be a JSON object`},

		{"Invalid_nested_field",
			`{"choices":[{"index":"invalid"}]}`,
			`invalid response choices: invalid choice [0]: missing mandatory choice field: "finish_reason"`},

		{"Invalid_nested_field_2",
			`{"choices":[{"index":"invalid","finish_reason":"stop","message":{"role":"assistant"}}]}`,
			`invalid response choices: invalid choice [0]: invalid choice field "index":`},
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

func TestValidateRequiredResponseFields(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid mandatory field presence
		{"Choices_only",
			`{"choices":[]}`,
			""},

		{"All_known_fields",
			`{"id":"test","model":"qwen","choices":[]}`,
			""},

		{"Missing_optional_id",
			`{"model":"qwen","choices":[]}`,
			""},

		{"Missing_optional_model",
			`{"id":"test","choices":[]}`,
			""},

		{"Unknown_metadata",
			`{"choices":[],"usage":{},"timings":{}}`,
			""},

		{"Escaped_canonical_field",
			`{"\u0063hoices":[]}`,
			""},

		// Missing mandatory field
		{"Empty_object",
			`{}`,
			`missing mandatory response field: "choices"`},

		{"ID_only",
			`{"id":"test"}`,
			`missing mandatory response field: "choices"`},

		{"Model_only",
			`{"model":"qwen"}`,
			`missing mandatory response field: "choices"`},

		{"Optional_fields_only",
			`{"id":"test","model":"qwen"}`,
			`missing mandatory response field: "choices"`},

		{"Unknown_fields_only",
			`{"usage":{},"timings":{}}`,
			`missing mandatory response field: "choices"`},

		// Exact field-name matching
		{"Uppercase_choices",
			`{"Choices":[]}`,
			`missing mandatory response field: "choices"`},

		{"Unicode_case_variant",
			`{"choice\u017f":[]}`,
			`missing mandatory response field: "choices"`},

		{"Escaped_noncanonical_field",
			`{"\u0043hoices":[]}`,
			`missing mandatory response field: "choices"`},

		// Current validation boundaries
		{"Null_choices",
			`{"choices":null}`,
			""},

		{"Numeric_choices",
			`{"choices":123}`,
			""},

		{"String_choices",
			`{"choices":"invalid"}`,
			""},

		{"Boolean_choices",
			`{"choices":false}`,
			""},

		{"Object_choices",
			`{"choices":{}}`,
			""},

		{"Invalid_nested_choice",
			`{"choices":[null]}`,
			""},

		{"Canonical_and_noncanonical_fields",
			`{"choices":[],"Choices":[]}`,
			""},

		{"Invalid_optional_field_types",
			`{"choices":[],"id":null,"model":123}`,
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

			err := validateRequiredResponseFields(fields)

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

func TestValidateRawResponseRequiredFields(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid mandatory and optional fields
		{"Choices_only",
			`{"choices":[]}`,
			""},

		{"All_known_fields",
			`{"id":"test","model":"qwen","choices":[]}`,
			""},

		{"Missing_optional_id",
			`{"model":"qwen","choices":[]}`,
			""},

		{"Missing_optional_model",
			`{"id":"test","choices":[]}`,
			""},

		{"Empty_optional_strings",
			`{"id":"","model":"","choices":[]}`,
			""},

		{"Unknown_metadata",
			`{"choices":[],"usage":{},"custom":null}`,
			""},

		{"Escaped_canonical_choices",
			`{"\u0063hoices":[]}`,
			""},

		// Missing mandatory field
		{"Empty_object",
			`{}`,
			`missing mandatory response field: "choices"`},

		{"Optional_fields_only",
			`{"id":"test","model":"qwen"}`,
			`missing mandatory response field: "choices"`},

		{"Unknown_fields_only",
			`{"usage":{},"timings":{}}`,
			`missing mandatory response field: "choices"`},

		// Canonical naming before mandatory presence
		{"Noncanonical_choices",
			`{"Choices":[]}`,
			`invalid response field: invalid field name "Choices":`},

		{"Noncanonical_id_before_missing_choices",
			`{"ID":"test"}`,
			`invalid response field: invalid field name "ID":`},

		{"Unicode_choices_variant",
			`{"choice\u017f":[]}`,
			"invalid response field:"},

		// Mandatory presence before type validation
		{"Missing_choices_before_null_id",
			`{"id":null}`,
			`missing mandatory response field: "choices"`},

		{"Missing_choices_before_invalid_model",
			`{"model":123}`,
			`missing mandatory response field: "choices"`},

		{"Missing_choices_before_invalid_optional_fields",
			`{"id":null,"model":123}`,
			`missing mandatory response field: "choices"`},

		// Mandatory field exists but has an invalid type
		{"Null_choices",
			`{"choices":null}`,
			`invalid response field "choices":`},

		{"Numeric_choices",
			`{"choices":123}`,
			`invalid response field "choices":`},

		{"Object_choices",
			`{"choices":{}}`,
			`invalid response field "choices":`},

		// Optional field types after presence validation
		{"Invalid_id_with_choices",
			`{"id":null,"choices":[]}`,
			`invalid response field "id":`},

		{"Invalid_model_with_choices",
			`{"model":123,"choices":[]}`,
			`invalid response field "model":`},

		{"ID_priority",
			`{"choices":null,"model":123,"id":false}`,
			`invalid response field "id":`},

		// Current nested validation boundaries
		{"Empty_nested_choice",
			`{"choices":[{}]}`,
			`invalid response choices: invalid choice [0]: missing mandatory choice field: "index"`},

		{"Null_nested_choice",
			`{"choices":[null]}`,
			"invalid response choices: invalid choice [0]: choice must be a JSON object"},

		{"Numeric_nested_choice",
			`{"choices":[123]}`,
			"invalid response choices: invalid choice [0]: invalid choice object:"},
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

func TestValidateRawChoice(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid structural cases
		{"Canonical_fields",
			`{"index":0,"finish_reason":"stop","message":{"role":"assistant"}}`,
			""},

		{"Positive_index",
			`{"index":5,"finish_reason":"stop","message":{"role":"assistant"}}`,
			""},

		{"Unknown_metadata",
			`{"index":0,"finish_reason":"stop","message":{"role":"assistant"},"logprobs":null}`,
			""},

		{"Reversed_field_order",
			`{"message":{"role":"assistant"},"finish_reason":"stop","index":0}`,
			""},

		{"Escaped_canonical_field",
			`{"\u0069ndex":0,"finish_reason":"stop","message":{"role":"assistant"}}`,
			""},

		// Invalid root structure
		{"Null",
			`null`,
			"choice must be a JSON object"},

		{"Array",
			`[]`,
			"invalid choice object:"},

		{"String",
			`"choice"`,
			"invalid choice object:"},

		{"Numeric",
			`123`,
			"invalid choice object:"},

		{"Boolean",
			`true`,
			"invalid choice object:"},

		{"Malformed_JSON",
			`{"index":`,
			"invalid choice object:"},

		{"Trailing_JSON",
			`{} {}`,
			"invalid choice object:"},

		{"Empty_body",
			``,
			"invalid choice object:"},

		// Noncanonical field names
		{"Uppercase_index",
			`{"Index":0,"finish_reason":"stop","message":{"role":"assistant"}}`,
			"invalid choice field:"},

		{"Uppercase_finish_reason",
			`{"index":0,"Finish_reason":"stop","message":{"role":"assistant"}}`,
			"invalid choice field:"},

		{"Uppercase_message",
			`{"index":0,"finish_reason":"stop","Message":{"role":"assistant"}}`,
			"invalid choice field:"},

		{"Conflicting_index",
			`{"index":0,"Index":1,"finish_reason":"stop","message":{"role":"assistant"}}`,
			"invalid choice field:"},

		{"Unicode_case_variant",
			`{"index":0,"fini\u017fh_reason":"stop","message":{"role":"assistant"}}`,
			"invalid choice field:"},

		// Missing mandatory fields
		{"Empty_object",
			`{}`,
			`missing mandatory choice field: "index"`},

		{"Missing_index",
			`{"finish_reason":"stop","message":{"role":"assistant"}}`,
			`missing mandatory choice field: "index"`},

		{"Missing_finish_reason",
			`{"index":0,"message":{"role":"assistant"}}`,
			`missing mandatory choice field: "finish_reason"`},

		{"Missing_message",
			`{"index":0,"finish_reason":"stop"}`,
			`missing mandatory choice field: "message"`},

		// Invalid index types
		{"Null_index",
			`{"index":null,"finish_reason":"stop","message":{"role":"assistant"}}`,
			`invalid choice field "index":`},

		{"String_index",
			`{"index":"0","finish_reason":"stop","message":{"role":"assistant"}}`,
			`invalid choice field "index":`},

		{"Fractional_index",
			`{"index":1.5,"finish_reason":"stop","message":{"role":"assistant"}}`,
			`invalid choice field "index":`},

		{"Boolean_index",
			`{"index":false,"finish_reason":"stop","message":{"role":"assistant"}}`,
			`invalid choice field "index":`},

		// Invalid finish_reason types
		{"Null_finish_reason",
			`{"index":0,"finish_reason":null,"message":{"role":"assistant"}}`,
			`invalid choice field "finish_reason":`},

		{"Numeric_finish_reason",
			`{"index":0,"finish_reason":123,"message":{"role":"assistant"}}`,
			`invalid choice field "finish_reason":`},

		{"Object_finish_reason",
			`{"index":0,"finish_reason":{},"message":{"role":"assistant"}}`,
			`invalid choice field "finish_reason":`},

		// Invalid message types
		{"Null_message",
			`{"index":0,"finish_reason":"stop","message":null}`,
			`invalid choice field "message":`},

		{"Array_message",
			`{"index":0,"finish_reason":"stop","message":[]}`,
			`invalid choice field "message":`},

		{"String_message",
			`{"index":0,"finish_reason":"stop","message":"hello"}`,
			`invalid choice field "message":`},

		// Validation priority
		{"Canonical_name_before_presence",
			`{"Index":null}`,
			"invalid choice field:"},

		{"Presence_before_type",
			`{"index":null,"message":{"role":"assistant"}}`,
			`missing mandatory choice field: "finish_reason"`},

		{"Index_type_priority",
			`{"message":null,"finish_reason":null,"index":null}`,
			`invalid choice field "index":`},

		{"Finish_reason_type_priority",
			`{"index":0,"message":null,"finish_reason":123}`,
			`invalid choice field "finish_reason":`},

		// Current semantic validation boundaries
		{"Negative_index",
			`{"index":-1,"finish_reason":"stop","message":{"role":"assistant"}}`,
			"choice index must be non-negative:"},

		{"Decimal_integer_index",
			`{"index":1.0,"finish_reason":"stop","message":{"role":"assistant"}}`,
			"cannot decode choice index:"},

		{"Exponential_integer_index",
			`{"index":1e2,"finish_reason":"stop","message":{"role":"assistant"}}`,
			"cannot decode choice index:"},

		{"Empty_finish_reason",
			`{"index":0,"finish_reason":"","message":{"role":"assistant"}}`,
			""},

		{"Unknown_finish_reason",
			`{"index":0,"finish_reason":"unknown","message":{"role":"assistant"}}`,
			""},

		{"Invalid_nested_message",
			`{"index":0,"finish_reason":"stop","message":{"role":null}}`,
			`invalid nested message: invalid message field "role":`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawChoice(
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

func TestValidateChoiceIndex(t *testing.T) {
	maxIndex := strconv.Itoa(math.MaxInt)
	minIndex := strconv.Itoa(math.MinInt)

	overflowIndex := strconv.FormatUint(
		uint64(math.MaxInt)+1,
		10,
	)

	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid indices
		{"Zero", `0`, ""},
		{"One", `1`, ""},
		{"Positive", `42`, ""},
		{"Negative_zero", `-0`, ""},
		{"Whitespace", ` 42 `, ""},
		{"Maximum_index", maxIndex, ""},

		// Negative indices
		{"Negative_one",
			`-1`,
			"choice index must be non-negative:"},

		{"Negative_integer",
			`-42`,
			"choice index must be non-negative:"},

		{"Minimum_integer",
			minIndex,
			"choice index must be non-negative:"},

		// Mathematically integral but incompatible
		// with Go's int decoder
		{"Decimal_integer",
			`1.0`,
			"cannot decode choice index:"},

		{"Decimal_zero",
			`0.0`,
			"cannot decode choice index:"},

		{"Exponential_integer",
			`1e2`,
			"cannot decode choice index:"},

		{"Exponential_zero",
			`0e0`,
			"cannot decode choice index:"},

		{"Negative_decimal_integer",
			`-1.0`,
			"cannot decode choice index:"},

		// Integer overflow
		{"Positive_overflow",
			overflowIndex,
			"cannot decode choice index:"},

		{"Negative_overflow",
			"-" + overflowIndex + "0",
			"cannot decode choice index:"},

		// Non-integral numbers
		{"Fractional_number",
			`1.5`,
			"invalid choice index type:"},

		{"Negative_fraction",
			`-0.5`,
			"invalid choice index type:"},

		{"Fractional_exponent",
			`1e-2`,
			"invalid choice index type:"},

		// Invalid JSON types
		{"Null",
			`null`,
			"invalid choice index type:"},

		{"String",
			`"42"`,
			"invalid choice index type:"},

		{"Empty_string",
			`""`,
			"invalid choice index type:"},

		{"Boolean_true",
			`true`,
			"invalid choice index type:"},

		{"Boolean_false",
			`false`,
			"invalid choice index type:"},

		{"Object",
			`{}`,
			"invalid choice index type:"},

		{"Array",
			`[]`,
			"invalid choice index type:"},

		// Invalid JSON representations
		{"Empty_body",
			``,
			"invalid choice index type:"},

		{"Explicit_plus_sign",
			`+1`,
			"invalid choice index type:"},

		{"Trailing_JSON",
			`1 2`,
			"cannot decode choice index:"},

		{"Leading_zero",
			`01`,
			"cannot decode choice index:"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateChoiceIndex(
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

func TestValidateRawChoiceIndex(t *testing.T) {
	maxIndex := strconv.Itoa(math.MaxInt)

	overflowIndex := strconv.FormatUint(
		uint64(math.MaxInt)+1,
		10,
	)

	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid indices
		{"Zero_index",
			`{"index":0,"finish_reason":"stop","message":{"role":"assistant"}}`,
			""},

		{"Positive_index",
			`{"index":42,"finish_reason":"stop","message":{"role":"assistant"}}`,
			""},

		{"Negative_zero_index",
			`{"index":-0,"finish_reason":"stop","message":{"role":"assistant"}}`,
			""},

		{"Maximum_index",
			fmt.Sprintf(
				`{"index":%s,"finish_reason":"stop","message":{"role":"assistant"}}`,
				maxIndex,
			),
			""},

		{"Escaped_index_field",
			`{"\u0069ndex":0,"finish_reason":"stop","message":{"role":"assistant"}}`,
			""},

		{"Unknown_metadata",
			`{"index":0,"finish_reason":"stop","message":{"role":"assistant"},"logprobs":null}`,
			""},

		// Invalid semantic values
		{"Negative_index",
			`{"index":-1,"finish_reason":"stop","message":{"role":"assistant"}}`,
			"choice index must be non-negative:"},

		{"Decimal_integer_index",
			`{"index":1.0,"finish_reason":"stop","message":{"role":"assistant"}}`,
			"cannot decode choice index:"},

		{"Exponential_integer_index",
			`{"index":1e2,"finish_reason":"stop","message":{"role":"assistant"}}`,
			"cannot decode choice index:"},

		{"Overflow_index",
			fmt.Sprintf(
				`{"index":%s,"finish_reason":"stop","message":{"role":"assistant"}}`,
				overflowIndex,
			),
			"cannot decode choice index:"},

		// Structural type violations
		{"Fractional_index",
			`{"index":1.5,"finish_reason":"stop","message":{"role":"assistant"}}`,
			`invalid choice field "index":`},

		{"Null_index",
			`{"index":null,"finish_reason":"stop","message":{"role":"assistant"}}`,
			`invalid choice field "index":`},

		{"String_index",
			`{"index":"42","finish_reason":"stop","message":{"role":"assistant"}}`,
			`invalid choice field "index":`},

		// Canonical naming before index semantics
		{"Invalid_name_before_negative_index",
			`{"index":-1,"Finish_reason":"stop","message":{"role":"assistant"}}`,
			"invalid choice field:"},

		{"Invalid_name_before_decimal_index",
			`{"index":1.0,"finish_reason":"stop","Message":{"role":"assistant"}}`,
			"invalid choice field:"},

		// Mandatory fields before index semantics
		{"Missing_message_before_negative_index",
			`{"index":-1,"finish_reason":"stop"}`,
			`missing mandatory choice field: "message"`},

		{"Missing_finish_reason_before_decimal_index",
			`{"index":1.0,"message":{"role":"assistant"}}`,
			`missing mandatory choice field: "finish_reason"`},

		// Structural types before index semantics
		{"Invalid_finish_reason_before_negative_index",
			`{"index":-1,"finish_reason":null,"message":{"role":"assistant"}}`,
			`invalid choice field "finish_reason":`},

		{"Invalid_message_before_decimal_index",
			`{"index":1.0,"finish_reason":"stop","message":null}`,
			`invalid choice field "message":`},

		{"Invalid_message_before_overflow_index",
			fmt.Sprintf(
				`{"index":%s,"finish_reason":"stop","message":[]}`,
				overflowIndex,
			),
			`invalid choice field "message":`},

		// Current validation boundaries
		{"Empty_finish_reason",
			`{"index":0,"finish_reason":"","message":{"role":"assistant"}}`,
			""},

		{"Unknown_finish_reason",
			`{"index":0,"finish_reason":"unknown","message":{"role":"assistant"}}`,
			""},

		{"Invalid_nested_message",
			`{"index":0,"finish_reason":"stop","message":{"role":null}}`,
			`invalid nested message: invalid message field "role":`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawChoice(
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

func TestValidateRawMessage(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid structural cases
		{"Role_only",
			`{"role":"assistant"}`,
			""},

		{"String_content",
			`{"role":"assistant","content":"Hello"}`,
			""},

		{"Empty_content",
			`{"role":"assistant","content":""}`,
			""},

		{"Null_content",
			`{"role":"assistant","content":null}`,
			""},

		{"Empty_tool_calls",
			`{"role":"assistant","tool_calls":[]}`,
			""},

		{"All_known_fields",
			`{"role":"assistant","content":"Hello","tool_calls":[]}`,
			""},

		{"Unknown_metadata",
			`{"role":"assistant","reasoning_content":"Thinking","metadata":null}`,
			""},

		{"Reversed_field_order",
			`{"tool_calls":[],"content":"Hello","role":"assistant"}`,
			""},

		{"Escaped_canonical_role",
			`{"\u0072ole":"assistant"}`,
			""},

		{"Escaped_canonical_content",
			`{"role":"assistant","\u0063ontent":"Hello"}`,
			""},

		// Invalid root structure
		{"Null",
			`null`,
			"message must be a JSON object"},

		{"Array",
			`[]`,
			"invalid message object:"},

		{"String",
			`"message"`,
			"invalid message object:"},

		{"Numeric",
			`123`,
			"invalid message object:"},

		{"Boolean",
			`true`,
			"invalid message object:"},

		{"Malformed_JSON",
			`{"role":`,
			"invalid message object:"},

		{"Trailing_JSON",
			`{} {}`,
			"invalid message object:"},

		{"Empty_body",
			``,
			"invalid message object:"},

		// Noncanonical field names
		{"Uppercase_role",
			`{"Role":"assistant"}`,
			"invalid message field:"},

		{"Uppercase_content",
			`{"role":"assistant","Content":"Hello"}`,
			"invalid message field:"},

		{"Uppercase_tool_calls",
			`{"role":"assistant","Tool_calls":[]}`,
			"invalid message field:"},

		{"Conflicting_role",
			`{"role":"assistant","Role":"user"}`,
			"invalid message field:"},

		{"Conflicting_content",
			`{"role":"assistant","content":"Hello","Content":null}`,
			"invalid message field:"},

		{"Unicode_case_variant",
			`{"role":"assistant","tool_call\u017f":[]}`,
			"invalid message field:"},

		// Missing mandatory fields
		{"Empty_object",
			`{}`,
			`missing mandatory message field: "role"`},

		{"Content_only",
			`{"content":"Hello"}`,
			`missing mandatory message field: "role"`},

		{"Tool_calls_only",
			`{"tool_calls":[]}`,
			`missing mandatory message field: "role"`},

		// Invalid role types
		{"Null_role",
			`{"role":null}`,
			`invalid message field "role":`},

		{"Numeric_role",
			`{"role":123}`,
			`invalid message field "role":`},

		{"Boolean_role",
			`{"role":true}`,
			`invalid message field "role":`},

		{"Object_role",
			`{"role":{}}`,
			`invalid message field "role":`},

		{"Array_role",
			`{"role":[]}`,
			`invalid message field "role":`},

		// Invalid content types
		{"Numeric_content",
			`{"role":"assistant","content":123}`,
			`message field "content" must be a string or null`},

		{"Boolean_content",
			`{"role":"assistant","content":false}`,
			`message field "content" must be a string or null`},

		{"Object_content",
			`{"role":"assistant","content":{}}`,
			`message field "content" must be a string or null`},

		{"Array_content",
			`{"role":"assistant","content":[]}`,
			`message field "content" must be a string or null`},

		// Invalid tool_calls types
		{"Null_tool_calls",
			`{"role":"assistant","tool_calls":null}`,
			`invalid message field "tool_calls":`},

		{"String_tool_calls",
			`{"role":"assistant","tool_calls":"invalid"}`,
			`invalid message field "tool_calls":`},

		{"Numeric_tool_calls",
			`{"role":"assistant","tool_calls":123}`,
			`invalid message field "tool_calls":`},

		{"Boolean_tool_calls",
			`{"role":"assistant","tool_calls":true}`,
			`invalid message field "tool_calls":`},

		{"Object_tool_calls",
			`{"role":"assistant","tool_calls":{}}`,
			`invalid message field "tool_calls":`},

		// Validation priority
		{"Canonical_name_before_presence",
			`{"Content":123}`,
			"invalid message field:"},

		{"Presence_before_type",
			`{"content":123,"tool_calls":null}`,
			`missing mandatory message field: "role"`},

		{"Role_type_priority",
			`{"role":null,"content":123,"tool_calls":null}`,
			`invalid message field "role":`},

		{"Content_type_priority",
			`{"role":"assistant","content":123,"tool_calls":null}`,
			`message field "content" must be a string or null`},

		// Current semantic and nested validation boundaries
		{"Empty_role",
			`{"role":""}`,
			""},

		{"User_role",
			`{"role":"user","content":"Hello"}`,
			""},

		{"Unknown_role",
			`{"role":"unknown"}`,
			""},

		{"Empty_nested_tool_call",
			`{"role":"assistant","tool_calls":[{}]}`,
			`invalid message tool calls: invalid native tool call [0]: missing mandatory native tool call field: "id"`},

		{"Null_nested_tool_call",
			`{"role":"assistant","tool_calls":[null]}`,
			"invalid message tool calls: invalid native tool call [0]: native tool call must be a JSON object"},

		{"Numeric_nested_tool_call",
			`{"role":"assistant","tool_calls":[123]}`,
			"invalid message tool calls: invalid native tool call [0]: invalid native tool call object:"},

		{"Native_tool_call",
			`{
				"role":"assistant",
				"content":null,
				"tool_calls":[{
					"id":"call_001",
					"type":"function",
					"function":{
						"name":"bash",
						"arguments":"{\"command\":\"pwd\"}"
					}
				}]
			}`,
			""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawMessage(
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

func TestValidateRawChoiceMessage(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid nested messages
		{"Role_only",
			`{"index":0,"finish_reason":"stop","message":{"role":"assistant"}}`,
			""},

		{"String_content",
			`{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"Hello"}}`,
			""},

		{"Null_content",
			`{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":null}}`,
			""},

		{"Empty_content",
			`{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":""}}`,
			""},

		{"Empty_tool_calls",
			`{"index":0,"finish_reason":"stop","message":{"role":"assistant","tool_calls":[]}}`,
			""},

		{"Unknown_message_metadata",
			`{"index":0,"finish_reason":"stop","message":{"role":"assistant","metadata":null}}`,
			""},

		{"Escaped_nested_field",
			`{"index":0,"finish_reason":"stop","message":{"\u0072ole":"assistant"}}`,
			""},

		// Invalid nested message structure
		{"Empty_message",
			`{"index":0,"finish_reason":"stop","message":{}}`,
			`invalid nested message: missing mandatory message field: "role"`},

		{"Noncanonical_role",
			`{"index":0,"finish_reason":"stop","message":{"Role":"assistant"}}`,
			"invalid nested message: invalid message field:"},

		{"Conflicting_role",
			`{"index":0,"finish_reason":"stop","message":{"role":"assistant","Role":"user"}}`,
			"invalid nested message: invalid message field:"},

		{"Null_role",
			`{"index":0,"finish_reason":"stop","message":{"role":null}}`,
			`invalid nested message: invalid message field "role":`},

		{"Numeric_role",
			`{"index":0,"finish_reason":"stop","message":{"role":123}}`,
			`invalid nested message: invalid message field "role":`},

		{"Invalid_content",
			`{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":[]}}`,
			`invalid nested message: message field "content" must be a string or null`},

		{"Null_tool_calls",
			`{"index":0,"finish_reason":"stop","message":{"role":"assistant","tool_calls":null}}`,
			`invalid nested message: invalid message field "tool_calls":`},

		{"Invalid_tool_calls",
			`{"index":0,"finish_reason":"stop","message":{"role":"assistant","tool_calls":{}}}`,
			`invalid nested message: invalid message field "tool_calls":`},

		// Outer validation priority
		{"Canonical_choice_name_priority",
			`{"index":0,"Finish_reason":"stop","message":{}}`,
			"invalid choice field:"},

		{"Mandatory_choice_field_priority",
			`{"index":0,"message":{}}`,
			`missing mandatory choice field: "finish_reason"`},

		{"Choice_field_type_priority",
			`{"index":0,"finish_reason":null,"message":{}}`,
			`invalid choice field "finish_reason":`},

		{"Negative_index_priority",
			`{"index":-1,"finish_reason":"stop","message":{}}`,
			"choice index must be non-negative:"},

		{"Decimal_index_priority",
			`{"index":1.0,"finish_reason":"stop","message":{"role":null}}`,
			"cannot decode choice index:"},

		{"Exponential_index_priority",
			`{"index":1e2,"finish_reason":"stop","message":{"Role":"assistant"}}`,
			"cannot decode choice index:"},

		// Nested validation priority
		{"Nested_name_before_presence",
			`{"index":0,"finish_reason":"stop","message":{"Content":123}}`,
			"invalid nested message: invalid message field:"},

		{"Nested_presence_before_type",
			`{"index":0,"finish_reason":"stop","message":{"content":123}}`,
			`invalid nested message: missing mandatory message field: "role"`},

		{"Nested_role_type_priority",
			`{"index":0,"finish_reason":"stop","message":{"role":null,"content":123}}`,
			`invalid nested message: invalid message field "role":`},

		{"Nested_content_type_priority",
			`{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":123,"tool_calls":null}}`,
			`invalid nested message: message field "content" must be a string or null`},

		// Current validation boundaries
		{"Empty_role",
			`{"index":0,"finish_reason":"stop","message":{"role":""}}`,
			""},

		{"Nonassistant_role",
			`{"index":0,"finish_reason":"stop","message":{"role":"user"}}`,
			""},

		{"Unknown_finish_reason",
			`{"index":0,"finish_reason":"unknown","message":{"role":"assistant"}}`,
			""},

		{"Invalid_nested_tool_call",
			`{"index":0,"finish_reason":"stop","message":{"role":"assistant","tool_calls":[null]}}`,
			"invalid nested message: invalid message tool calls: invalid native tool call [0]: native tool call must be a JSON object"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawChoice(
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

func TestValidateRawNativeToolCall(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid structural cases
		{"Canonical_fields",
			`{"id":"call_001","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			""},

		{"Complete_native_tool_call",
			`{
				"id":"call_001",
				"type":"function",
				"function":{
					"name":"bash",
					"arguments":"{\"command\":\"pwd\"}"
				}
			}`,
			""},

		{"Unknown_metadata",
			`{"id":"call_001","type":"function","function":{"name":"bash","arguments":"{}"},"extra":42}`,
			""},

		{"Reversed_field_order",
			`{"function":{"name":"bash","arguments":"{}"},"type":"function","id":"call_001"}`,
			""},

		{"Escaped_canonical_id",
			`{"\u0069d":"call_001","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			""},

		{"Escaped_canonical_function",
			`{"id":"call_001","type":"function","\u0066unction":{"name":"bash","arguments":"{}"}}`,
			""},

		// Invalid root structure
		{"Null",
			`null`,
			"native tool call must be a JSON object"},

		{"Array",
			`[]`,
			"invalid native tool call object:"},

		{"String",
			`"tool call"`,
			"invalid native tool call object:"},

		{"Numeric",
			`123`,
			"invalid native tool call object:"},

		{"Boolean",
			`true`,
			"invalid native tool call object:"},

		{"Malformed_JSON",
			`{"id":`,
			"invalid native tool call object:"},

		{"Trailing_JSON",
			`{} {}`,
			"invalid native tool call object:"},

		{"Empty_body",
			``,
			"invalid native tool call object:"},

		// Noncanonical field names
		{"Uppercase_id",
			`{"ID":"call_001","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call field:"},

		{"Uppercase_type",
			`{"id":"call_001","Type":"function","function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call field:"},

		{"Uppercase_function",
			`{"id":"call_001","type":"function","Function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call field:"},

		{"Conflicting_id",
			`{"id":"call_001","ID":"call_002","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call field:"},

		{"Conflicting_type",
			`{"id":"call_001","type":"function","Type":"unknown","function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call field:"},

		// Mandatory field presence
		{"Empty_object",
			`{}`,
			`missing mandatory native tool call field: "id"`},

		{"Missing_id",
			`{"type":"function","function":{"name":"bash","arguments":"{}"}}`,
			`missing mandatory native tool call field: "id"`},

		{"Missing_type",
			`{"id":"call_001","function":{"name":"bash","arguments":"{}"}}`,
			`missing mandatory native tool call field: "type"`},

		{"Missing_function",
			`{"id":"call_001","type":"function"}`,
			`missing mandatory native tool call field: "function"`},

		// Invalid ID types
		{"Null_id",
			`{"id":null,"type":"function","function":{"name":"bash","arguments":"{}"}}`,
			`invalid native tool call field "id":`},

		{"Numeric_id",
			`{"id":123,"type":"function","function":{"name":"bash","arguments":"{}"}}`,
			`invalid native tool call field "id":`},

		{"Boolean_id",
			`{"id":true,"type":"function","function":{"name":"bash","arguments":"{}"}}`,
			`invalid native tool call field "id":`},

		{"Object_id",
			`{"id":{},"type":"function","function":{"name":"bash","arguments":"{}"}}`,
			`invalid native tool call field "id":`},

		{"Array_id",
			`{"id":[],"type":"function","function":{"name":"bash","arguments":"{}"}}`,
			`invalid native tool call field "id":`},

		// Invalid tool type
		{"Null_type",
			`{"id":"call_001","type":null,"function":{"name":"bash","arguments":"{}"}}`,
			`invalid native tool call field "type":`},

		{"Numeric_type",
			`{"id":"call_001","type":123,"function":{"name":"bash","arguments":"{}"}}`,
			`invalid native tool call field "type":`},

		{"Boolean_type",
			`{"id":"call_001","type":true,"function":{"name":"bash","arguments":"{}"}}`,
			`invalid native tool call field "type":`},

		{"Object_type",
			`{"id":"call_001","type":{},"function":{"name":"bash","arguments":"{}"}}`,
			`invalid native tool call field "type":`},

		{"Array_type",
			`{"id":"call_001","type":[],"function":{"name":"bash","arguments":"{}"}}`,
			`invalid native tool call field "type":`},

		// Invalid function types
		{"Null_function",
			`{"id":"call_001","type":"function","function":null}`,
			`invalid native tool call field "function":`},

		{"String_function",
			`{"id":"call_001","type":"function","function":"bash"}`,
			`invalid native tool call field "function":`},

		{"Numeric_function",
			`{"id":"call_001","type":"function","function":123}`,
			`invalid native tool call field "function":`},

		{"Boolean_function",
			`{"id":"call_001","type":"function","function":true}`,
			`invalid native tool call field "function":`},

		{"Array_function",
			`{"id":"call_001","type":"function","function":[]}`,
			`invalid native tool call field "function":`},

		// Validation priority
		{"Canonical_name_before_presence",
			`{"ID":"call_001"}`,
			"invalid native tool call field:"},

		{"Presence_before_type",
			`{"id":null,"type":123}`,
			`missing mandatory native tool call field: "function"`},

		{"ID_type_priority",
			`{"id":null,"type":123,"function":[]}`,
			`invalid native tool call field "id":`},

		{"Type_priority",
			`{"id":"call_001","type":123,"function":[]}`,
			`invalid native tool call field "type":`},

		{"Reversed_type_priority",
			`{"function":[],"type":123,"id":null}`,
			`invalid native tool call field "id":`},

		// Current validation boundaries
		{"Empty_id",
			`{"id":"","type":"function","function":{}}`,
			"native tool call ID must not be empty or whitespace-only"},

		{"Whitespace_id",
			`{"id":"   ","type":"function","function":{}}`,
			"native tool call ID must not be empty or whitespace-only"},

		{"Empty_type",
			`{"id":"call_001","type":"","function":{}}`,
			"invalid native tool call type:"},

		{"Unknown_type",
			`{"id":"call_001","type":"unknown","function":{}}`,
			"invalid native tool call type:"},

		{"Invalid_nested_function_name",
			`{"id":"call_001","type":"function","function":{"name":null,"arguments":"{}"}}`,
			`invalid nested native tool function: invalid native tool function field "name":`},

		{"Invalid_nested_function_arguments",
			`{"id":"call_001","type":"function","function":{"name":"bash","arguments":{}}}`,
			`invalid nested native tool function: invalid native tool function field "arguments":`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawNativeToolCall(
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

func TestValidateNativeToolCallID(t *testing.T) {
	tests := []struct {
		name      string
		id        string
		wantError string
	}{
		// Valid identifiers
		{"Canonical_id",
			"call_001",
			""},

		{"Alphanumeric_id",
			"abc123",
			""},

		{"Numeric_id",
			"123",
			""},

		{"Single_character",
			"a",
			""},

		{"UUID",
			"550e8400-e29b-41d4-a716-446655440000",
			""},

		{"Uppercase_id",
			"CALL_001",
			""},

		{"Hyphenated_id",
			"call-001",
			""},

		{"Underscore_only",
			"_",
			""},

		{"Unicode_id",
			"调用_001",
			""},

		{"Leading_whitespace",
			" call_001",
			""},

		{"Trailing_whitespace",
			"call_001 ",
			""},

		{"Surrounding_whitespace",
			" call_001 ",
			""},

		{"Internal_whitespace",
			"call 001",
			""},

		{"Unicode_surrounding_whitespace",
			"\u00A0call_001\u2003",
			""},

		{"Long_id",
			strings.Repeat("a", 1024),
			""},

		// Invalid identifiers
		{"Empty_id",
			"",
			"native tool call ID must not be empty or whitespace-only"},

		{"Single_space",
			" ",
			"native tool call ID must not be empty or whitespace-only"},

		{"Multiple_spaces",
			"   ",
			"native tool call ID must not be empty or whitespace-only"},

		{"Tab",
			"\t",
			"native tool call ID must not be empty or whitespace-only"},

		{"Newline",
			"\n",
			"native tool call ID must not be empty or whitespace-only"},

		{"Carriage_return",
			"\r",
			"native tool call ID must not be empty or whitespace-only"},

		{"CRLF",
			"\r\n",
			"native tool call ID must not be empty or whitespace-only"},

		{"Vertical_tab",
			"\v",
			"native tool call ID must not be empty or whitespace-only"},

		{"Form_feed",
			"\f",
			"native tool call ID must not be empty or whitespace-only"},

		{"Mixed_ASCII_whitespace",
			" \t\r\n\v\f ",
			"native tool call ID must not be empty or whitespace-only"},

		{"Nonbreaking_space",
			"\u00A0",
			"native tool call ID must not be empty or whitespace-only"},

		{"Em_space",
			"\u2003",
			"native tool call ID must not be empty or whitespace-only"},

		{"Ideographic_space",
			"\u3000",
			"native tool call ID must not be empty or whitespace-only"},

		{"Mixed_Unicode_whitespace",
			" \t\u00A0\u2003\u3000\n",
			"native tool call ID must not be empty or whitespace-only"},

		// Current semantic boundaries
		{"Zero_width_space",
			"\u200B",
			""},

		{"Null_character",
			"\x00",
			""},

		{"Embedded_control_character",
			"call\t001",
			""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateNativeToolCallID(tt.id)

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

func TestValidateRawNativeToolCallID(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid identifiers
		{"Canonical_id",
			`{"id":"call_001","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			""},

		{"Numeric_string_id",
			`{"id":"123","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			""},

		{"Unicode_id",
			`{"id":"调用_001","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			""},

		{"Escaped_id_value",
			`{"id":"\u0063all_001","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			""},

		{"Escaped_id_field",
			`{"\u0069d":"call_001","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			""},

		{"Surrounding_whitespace",
			`{"id":" call_001 ","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			""},

		{"Unicode_surrounding_whitespace",
			`{"id":"\u00A0call_001\u2003","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			""},

		// Invalid identifier values
		{"Empty_id",
			`{"id":"","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			"native tool call ID must not be empty or whitespace-only"},

		{"ASCII_whitespace",
			`{"id":"   ","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			"native tool call ID must not be empty or whitespace-only"},

		{"Escaped_tab",
			`{"id":"\t","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			"native tool call ID must not be empty or whitespace-only"},

		{"Escaped_CRLF",
			`{"id":"\r\n","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			"native tool call ID must not be empty or whitespace-only"},

		{"Escaped_nonbreaking_space",
			`{"id":"\u00A0","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			"native tool call ID must not be empty or whitespace-only"},

		{"Escaped_em_space",
			`{"id":"\u2003","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			"native tool call ID must not be empty or whitespace-only"},

		{"Mixed_Unicode_whitespace",
			`{"id":" \t\u00A0\u2003\u3000\n","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			"native tool call ID must not be empty or whitespace-only"},

		// Structural validation priority
		{"Canonical_name_before_empty_id",
			`{"id":"","Type":"function","function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call field:"},

		{"Missing_type_before_empty_id",
			`{"id":"","function":{"name":"bash","arguments":"{}"}}`,
			`missing mandatory native tool call field: "type"`},

		{"Missing_function_before_empty_id",
			`{"id":"","type":"function"}`,
			`missing mandatory native tool call field: "function"`},

		{"Null_id_before_semantics",
			`{"id":null,"type":"function","function":{"name":"bash","arguments":"{}"}}`,
			`invalid native tool call field "id":`},

		{"Numeric_id_before_semantics",
			`{"id":123,"type":"function","function":{"name":"bash","arguments":"{}"}}`,
			`invalid native tool call field "id":`},

		{"Invalid_type_before_empty_id",
			`{"id":"","type":null,"function":{"name":"bash","arguments":"{}"}}`,
			`invalid native tool call field "type":`},

		{"Invalid_function_before_empty_id",
			`{"id":"","type":"function","function":[]}`,
			`invalid native tool call field "function":`},

		{"Reversed_structural_priority",
			`{"function":[],"type":null,"id":""}`,
			`invalid native tool call field "type":`},

		// Current validation boundaries
		{"Zero_width_space",
			`{"id":"\u200B","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			""},

		{"Null_character",
			`{"id":"\u0000","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			""},

		{"Embedded_control_character",
			`{"id":"call\t001","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			""},

		{"Unknown_tool_type",
			`{"id":"call_001","type":"unknown","function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call type:"},

		{"Invalid_nested_function",
			`{"id":"call_001","type":"function","function":{"name":null,"arguments":"{}"}}`,
			`invalid nested native tool function: invalid native tool function field "name":`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawNativeToolCall(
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

func TestValidateRawNativeToolCallType(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid tool types
		{"Canonical_type",
			`{"id":"call_001","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			""},

		{"Escaped_type_value",
			`{"id":"call_001","type":"\u0066unction","function":{"name":"bash","arguments":"{}"}}`,
			""},

		{"Escaped_type_field",
			`{"id":"call_001","\u0074ype":"function","function":{"name":"bash","arguments":"{}"}}`,
			""},

		{"Reversed_field_order",
			`{"function":{"name":"bash","arguments":"{}"},"type":"function","id":"call_001"}`,
			""},

		{"Unknown_metadata",
			`{"id":"call_001","type":"function","function":{"name":"bash","arguments":"{}"},"extra":42}`,
			""},

		// Invalid semantic values
		{"Empty_type",
			`{"id":"call_001","type":"","function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call type:"},

		{"Unsupported_custom",
			`{"id":"call_001","type":"custom","function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call type:"},

		{"Unsupported_unknown",
			`{"id":"call_001","type":"unknown","function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call type:"},

		{"Uppercase_function",
			`{"id":"call_001","type":"FUNCTION","function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call type:"},

		{"Mixed_case_function",
			`{"id":"call_001","type":"Function","function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call type:"},

		{"Leading_space",
			`{"id":"call_001","type":" function","function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call type:"},

		{"Trailing_space",
			`{"id":"call_001","type":"function ","function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call type:"},

		{"Whitespace_only",
			`{"id":"call_001","type":"   ","function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call type:"},

		{"Escaped_newline",
			`{"id":"call_001","type":"function\n","function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call type:"},

		{"Escaped_tab",
			`{"id":"call_001","type":"function\t","function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call type:"},

		{"Plural_function",
			`{"id":"call_001","type":"functions","function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call type:"},

		// Structural validation priority
		{"Canonical_name_before_type_semantics",
			`{"id":"call_001","type":"unknown","Function":{"name":"bash","arguments":"{}"}}`,
			"invalid native tool call field:"},

		{"Presence_before_type_semantics",
			`{"id":"call_001","type":"unknown"}`,
			`missing mandatory native tool call field: "function"`},

		{"ID_structure_before_type_semantics",
			`{"id":null,"type":"unknown","function":{"name":"bash","arguments":"{}"}}`,
			`invalid native tool call field "id":`},

		{"Null_type_before_semantics",
			`{"id":"call_001","type":null,"function":{"name":"bash","arguments":"{}"}}`,
			`invalid native tool call field "type":`},

		{"Numeric_type_before_semantics",
			`{"id":"call_001","type":123,"function":{"name":"bash","arguments":"{}"}}`,
			`invalid native tool call field "type":`},

		{"Function_structure_before_type_semantics",
			`{"id":"call_001","type":"unknown","function":[]}`,
			`invalid native tool call field "function":`},

		// Semantic validation priority
		{"Empty_id_before_unknown_type",
			`{"id":"","type":"unknown","function":{"name":"bash","arguments":"{}"}}`,
			"native tool call ID must not be empty or whitespace-only"},

		{"Whitespace_id_before_empty_type",
			`{"id":"\u00A0","type":"","function":{"name":"bash","arguments":"{}"}}`,
			"native tool call ID must not be empty or whitespace-only"},

		{"Reversed_semantic_priority",
			`{"function":{"name":"bash","arguments":"{}"},"type":"unknown","id":""}`,
			"native tool call ID must not be empty or whitespace-only"},

		{"Structural_type_before_ID_semantics",
			`{"id":"","type":123,"function":{"name":"bash","arguments":"{}"}}`,
			`invalid native tool call field "type":`},

		// Current validation boundaries
		{"Empty_nested_function",
			`{"id":"call_001","type":"function","function":{}}`,
			`invalid nested native tool function: missing mandatory native tool function field: "name"`},

		{"Invalid_nested_function_name",
			`{"id":"call_001","type":"function","function":{"name":null,"arguments":"{}"}}`,
			`invalid nested native tool function: invalid native tool function field "name":`},

		{"Invalid_nested_function_arguments",
			`{"id":"call_001","type":"function","function":{"name":"bash","arguments":{}}}`,
			`invalid nested native tool function: invalid native tool function field "arguments":`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawNativeToolCall(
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

func TestValidateRawNativeToolFunction(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid structural representations
		{"Canonical_fields",
			`{"name":"bash","arguments":"{}"}`,
			""},

		{"Complete_arguments",
			`{"name":"bash","arguments":"{\"command\":\"pwd\"}"}`,
			""},

		{"Unknown_metadata",
			`{"name":"bash","arguments":"{}","extra":42}`,
			""},

		{"Null_metadata",
			`{"name":"bash","arguments":"{}","extra":null}`,
			""},

		{"Reversed_field_order",
			`{"arguments":"{}","name":"bash"}`,
			""},

		{"Escaped_canonical_name",
			`{"\u006eame":"bash","arguments":"{}"}`,
			""},

		{"Escaped_canonical_arguments",
			`{"name":"bash","\u0061rguments":"{}"}`,
			""},

		// Invalid root representations
		{"Null",
			`null`,
			"native tool function must be a JSON object"},

		{"Array",
			`[]`,
			"invalid native tool function object:"},

		{"String",
			`"function"`,
			"invalid native tool function object:"},

		{"Numeric",
			`123`,
			"invalid native tool function object:"},

		{"Boolean",
			`true`,
			"invalid native tool function object:"},

		{"Malformed_JSON",
			`{"name":"bash"`,
			"invalid native tool function object:"},

		{"Trailing_JSON",
			`{"name":"bash","arguments":"{}"} {}`,
			"invalid native tool function object:"},

		{"Empty_body",
			``,
			"invalid native tool function object:"},

		// Noncanonical field names
		{"Uppercase_name",
			`{"Name":"bash","arguments":"{}"}`,
			"invalid native tool function field:"},

		{"Uppercase_arguments",
			`{"name":"bash","Arguments":"{}"}`,
			"invalid native tool function field:"},

		{"Conflicting_name",
			`{"name":"bash","Name":"other","arguments":"{}"}`,
			"invalid native tool function field:"},

		{"Conflicting_arguments",
			`{"name":"bash","arguments":"{}","Arguments":"[]"}`,
			"invalid native tool function field:"},

		{"Unicode_case_variant",
			`{"name":"bash","argument\u017f":"{}"}`,
			"invalid native tool function field:"},

		// Mandatory field presence
		{"Empty_object",
			`{}`,
			`missing mandatory native tool function field: "name"`},

		{"Missing_name",
			`{"arguments":"{}"}`,
			`missing mandatory native tool function field: "name"`},

		{"Missing_arguments",
			`{"name":"bash"}`,
			`missing mandatory native tool function field: "arguments"`},

		{"Unknown_fields_only",
			`{"extra":42}`,
			`missing mandatory native tool function field: "name"`},

		// Invalid name types
		{"Null_name",
			`{"name":null,"arguments":"{}"}`,
			`invalid native tool function field "name":`},

		{"Numeric_name",
			`{"name":123,"arguments":"{}"}`,
			`invalid native tool function field "name":`},

		{"Boolean_name",
			`{"name":true,"arguments":"{}"}`,
			`invalid native tool function field "name":`},

		{"Object_name",
			`{"name":{},"arguments":"{}"}`,
			`invalid native tool function field "name":`},

		{"Array_name",
			`{"name":[],"arguments":"{}"}`,
			`invalid native tool function field "name":`},

		// Invalid arguments types
		{"Null_arguments",
			`{"name":"bash","arguments":null}`,
			`invalid native tool function field "arguments":`},

		{"Numeric_arguments",
			`{"name":"bash","arguments":123}`,
			`invalid native tool function field "arguments":`},

		{"Boolean_arguments",
			`{"name":"bash","arguments":true}`,
			`invalid native tool function field "arguments":`},

		{"Object_arguments",
			`{"name":"bash","arguments":{}}`,
			`invalid native tool function field "arguments":`},

		{"Array_arguments",
			`{"name":"bash","arguments":[]}`,
			`invalid native tool function field "arguments":`},

		// Validation priority
		{"Canonical_name_before_presence",
			`{"Arguments":"{}"}`,
			"invalid native tool function field:"},

		{"Presence_before_type",
			`{"name":null}`,
			`missing mandatory native tool function field: "arguments"`},

		{"Name_type_priority",
			`{"name":null,"arguments":123}`,
			`invalid native tool function field "name":`},

		{"Reversed_type_priority",
			`{"arguments":123,"name":null}`,
			`invalid native tool function field "name":`},

		// Current semantic boundaries
		{"Empty_name",
			`{"name":"","arguments":"{}"}`,
			"invalid native tool function name:"},

		{"Whitespace_name",
			`{"name":"   ","arguments":"{}"}`,
			"invalid native tool function name:"},

		{"Invalid_name_characters",
			`{"name":"bash.exe","arguments":"{}"}`,
			"invalid native tool function name:"},

		{"Unicode_name",
			`{"name":"命令","arguments":"{}"}`,
			"invalid native tool function name:"},

		{"Empty_arguments",
			`{"name":"bash","arguments":""}`,
			""},

		{"Whitespace_arguments",
			`{"name":"bash","arguments":"   "}`,
			""},

		{"Malformed_embedded_JSON",
			`{"name":"bash","arguments":"{invalid JSON"}`,
			""},

		{"Embedded_JSON_array",
			`{"name":"bash","arguments":"[]"}`,
			""},

		{"Embedded_JSON_null",
			`{"name":"bash","arguments":"null"}`,
			""},

		{"Embedded_JSON_number",
			`{"name":"bash","arguments":"123"}`,
			""},

		{"Embedded_JSON_duplicate_keys",
			`{"name":"bash","arguments":"{\"x\":1,\"x\":2}"}`,
			""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawNativeToolFunction(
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

func TestValidateRawNativeToolFunctionName(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid function names
		{"Canonical_name",
			`{"name":"bash","arguments":"{}"}`,
			""},

		{"Mixed_ASCII_characters",
			`{"name":"Get_data-123","arguments":"{}"}`,
			""},

		{"Numeric_name",
			`{"name":"123","arguments":"{}"}`,
			""},

		{"Minimum_length",
			`{"name":"a","arguments":"{}"}`,
			""},

		{"Maximum_minus_one",
			`{"name":"` + strings.Repeat("a", 63) + `","arguments":"{}"}`,
			""},

		{"Maximum_length",
			`{"name":"` + strings.Repeat("a", 64) + `","arguments":"{}"}`,
			""},

		{"Escaped_name_value",
			`{"name":"\u0062ash","arguments":"{}"}`,
			""},

		{"Escaped_name_field",
			`{"\u006eame":"bash","arguments":"{}"}`,
			""},

		{"Escaped_maximum_length",
			`{"name":"` + strings.Repeat(`\u0061`, 64) + `","arguments":"{}"}`,
			""},

		// Invalid function names
		{"Empty_name",
			`{"name":"","arguments":"{}"}`,
			"invalid native tool function name:"},

		{"Maximum_plus_one",
			`{"name":"` + strings.Repeat("a", 65) + `","arguments":"{}"}`,
			"invalid native tool function name:"},

		{"Escaped_maximum_plus_one",
			`{"name":"` + strings.Repeat(`\u0061`, 65) + `","arguments":"{}"}`,
			"invalid native tool function name:"},

		{"Leading_space",
			`{"name":" bash","arguments":"{}"}`,
			"invalid native tool function name:"},

		{"Internal_space",
			`{"name":"get data","arguments":"{}"}`,
			"invalid native tool function name:"},

		{"Escaped_space",
			`{"name":"get\u0020data","arguments":"{}"}`,
			"invalid native tool function name:"},

		{"Escaped_newline",
			`{"name":"bash\n","arguments":"{}"}`,
			"invalid native tool function name:"},

		{"Escaped_null_character",
			`{"name":"bash\u0000","arguments":"{}"}`,
			"invalid native tool function name:"},

		{"Dot",
			`{"name":"bash.exe","arguments":"{}"}`,
			"invalid native tool function name:"},

		{"Unicode_name",
			`{"name":"δοκιμή","arguments":"{}"}`,
			"invalid native tool function name:"},

		{"Escaped_unicode_name",
			`{"name":"\u03B1","arguments":"{}"}`,
			"invalid native tool function name:"},

		// Structural validation priority
		{"Canonical_field_before_name_semantics",
			`{"name":"","Arguments":"{}"}`,
			"invalid native tool function field:"},

		{"Presence_before_name_semantics",
			`{"name":""}`,
			`missing mandatory native tool function field: "arguments"`},

		{"Null_name_before_semantics",
			`{"name":null,"arguments":"{}"}`,
			`invalid native tool function field "name":`},

		{"Numeric_name_before_semantics",
			`{"name":123,"arguments":"{}"}`,
			`invalid native tool function field "name":`},

		{"Arguments_type_before_name_semantics",
			`{"name":"","arguments":{}}`,
			`invalid native tool function field "arguments":`},

		{"Reversed_structural_priority",
			`{"arguments":null,"name":""}`,
			`invalid native tool function field "arguments":`},

		// Native arguments remain opaque
		{"Empty_arguments",
			`{"name":"bash","arguments":""}`,
			""},

		{"Malformed_embedded_JSON",
			`{"name":"bash","arguments":"{invalid JSON"}`,
			""},

		{"Embedded_duplicate_keys",
			`{"name":"bash","arguments":"{\"x\":1,\"x\":2}"}`,
			""},

		{"Unknown_metadata",
			`{"name":"bash","arguments":"{}","extra":null}`,
			""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawNativeToolFunction(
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

func TestValidateRawNativeToolCallFunction(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid native tool calls
		{"Canonical_function",
			`{"id":"call_001","type":"function","function":{"name":"bash","arguments":"{}"}}`,
			""},

		{"Complete_arguments",
			`{"id":"call_001","type":"function","function":{"name":"bash","arguments":"{\"command\":\"pwd\"}"}}`,
			""},

		{"Unknown_nested_metadata",
			`{"id":"call_001","type":"function","function":{"name":"bash","arguments":"{}","extra":null}}`,
			""},

		{"Reversed_nested_field_order",
			`{"id":"call_001","type":"function","function":{"arguments":"{}","name":"bash"}}`,
			""},

		{"Escaped_nested_field",
			`{"id":"call_001","type":"function","function":{"\u006eame":"bash","arguments":"{}"}}`,
			""},

		{"Escaped_function_name",
			`{"id":"call_001","type":"function","function":{"name":"\u0062ash","arguments":"{}"}}`,
			""},

		{"Maximum_function_name_length",
			`{"id":"call_001","type":"function","function":{"name":"` + strings.Repeat("a", 64) + `","arguments":"{}"}}`,
			""},

		// Invalid nested field names
		{"Noncanonical_name_field",
			`{"id":"call_001","type":"function","function":{"Name":"bash","arguments":"{}"}}`,
			"invalid nested native tool function: invalid native tool function field:"},

		{"Noncanonical_arguments_field",
			`{"id":"call_001","type":"function","function":{"name":"bash","Arguments":"{}"}}`,
			"invalid nested native tool function: invalid native tool function field:"},

		{"Conflicting_nested_name",
			`{"id":"call_001","type":"function","function":{"name":"bash","Name":"other","arguments":"{}"}}`,
			"invalid nested native tool function: invalid native tool function field:"},

		// Missing mandatory nested fields
		{"Empty_function",
			`{"id":"call_001","type":"function","function":{}}`,
			`invalid nested native tool function: missing mandatory native tool function field: "name"`},

		{"Missing_name",
			`{"id":"call_001","type":"function","function":{"arguments":"{}"}}`,
			`invalid nested native tool function: missing mandatory native tool function field: "name"`},

		{"Missing_arguments",
			`{"id":"call_001","type":"function","function":{"name":"bash"}}`,
			`invalid nested native tool function: missing mandatory native tool function field: "arguments"`},

		// Invalid nested field types
		{"Null_name",
			`{"id":"call_001","type":"function","function":{"name":null,"arguments":"{}"}}`,
			`invalid nested native tool function: invalid native tool function field "name":`},

		{"Numeric_name",
			`{"id":"call_001","type":"function","function":{"name":123,"arguments":"{}"}}`,
			`invalid nested native tool function: invalid native tool function field "name":`},

		{"Null_arguments",
			`{"id":"call_001","type":"function","function":{"name":"bash","arguments":null}}`,
			`invalid nested native tool function: invalid native tool function field "arguments":`},

		{"Object_arguments",
			`{"id":"call_001","type":"function","function":{"name":"bash","arguments":{}}}`,
			`invalid nested native tool function: invalid native tool function field "arguments":`},

		// Invalid nested function-name semantics
		{"Empty_name",
			`{"id":"call_001","type":"function","function":{"name":"","arguments":"{}"}}`,
			"invalid nested native tool function: invalid native tool function name:"},

		{"Invalid_name_characters",
			`{"id":"call_001","type":"function","function":{"name":"bash.exe","arguments":"{}"}}`,
			"invalid nested native tool function: invalid native tool function name:"},

		{"Unicode_name",
			`{"id":"call_001","type":"function","function":{"name":"δοκιμή","arguments":"{}"}}`,
			"invalid nested native tool function: invalid native tool function name:"},

		{"Excessive_name_length",
			`{"id":"call_001","type":"function","function":{"name":"` + strings.Repeat("a", 65) + `","arguments":"{}"}}`,
			"invalid nested native tool function: invalid native tool function name:"},

		// Outer validation priority
		{"Canonical_outer_field_before_nested",
			`{"ID":"call_001","type":"function","function":{}}`,
			"invalid native tool call field:"},

		{"Missing_outer_field_before_nested",
			`{"id":"call_001","function":{}}`,
			`missing mandatory native tool call field: "type"`},

		{"Outer_field_type_before_nested",
			`{"id":123,"type":"function","function":{}}`,
			`invalid native tool call field "id":`},

		{"ID_semantics_before_nested",
			`{"id":"","type":"function","function":{}}`,
			"native tool call ID must not be empty or whitespace-only"},

		{"Tool_type_semantics_before_nested",
			`{"id":"call_001","type":"unknown","function":{}}`,
			"invalid native tool call type:"},

		{"Reversed_outer_priority",
			`{"function":{},"type":"unknown","id":""}`,
			"native tool call ID must not be empty or whitespace-only"},

		// Nested validation priority
		{"Nested_canonical_field_before_presence",
			`{"id":"call_001","type":"function","function":{"Name":null}}`,
			"invalid nested native tool function: invalid native tool function field:"},

		{"Nested_presence_before_type",
			`{"id":"call_001","type":"function","function":{"name":null}}`,
			`invalid nested native tool function: missing mandatory native tool function field: "arguments"`},

		{"Nested_type_before_name_semantics",
			`{"id":"call_001","type":"function","function":{"name":"","arguments":{}}}`,
			`invalid nested native tool function: invalid native tool function field "arguments":`},

		{"Reversed_nested_priority",
			`{"id":"call_001","type":"function","function":{"arguments":{},"name":""}}`,
			`invalid nested native tool function: invalid native tool function field "arguments":`},

		// Opaque native arguments
		{"Empty_arguments",
			`{"id":"call_001","type":"function","function":{"name":"bash","arguments":""}}`,
			""},

		{"Malformed_embedded_JSON",
			`{"id":"call_001","type":"function","function":{"name":"bash","arguments":"{invalid JSON"}}`,
			""},

		{"Embedded_duplicate_keys",
			`{"id":"call_001","type":"function","function":{"name":"bash","arguments":"{\"x\":1,\"x\":2}"}}`,
			""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawNativeToolCall(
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

func TestValidateRawNativeToolCalls(t *testing.T) {
	const validCall1 = `{
		"id":"call_001",
		"type":"function",
		"function":{"name":"bash","arguments":"{}"}
	}`

	const validCall2 = `{
		"id":"call_002",
		"type":"function",
		"function":{"name":"bash","arguments":"{}"}
	}`

	const validCall3 = `{
		"id":"call_003",
		"type":"function",
		"function":{"name":"read","arguments":"{}"}
	}`

	const invalidID = `{
		"id":"",
		"type":"function",
		"function":{"name":"bash","arguments":"{}"}
	}`

	const invalidType = `{
		"id":"call_004",
		"type":"unknown",
		"function":{"name":"bash","arguments":"{}"}
	}`

	const invalidFunction = `{
		"id":"call_005",
		"type":"function",
		"function":{"name":"bash.exe","arguments":"{}"}
	}`

	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid collections
		{"Empty_array",
			`[]`,
			""},

		{"Whitespace_array",
			`[   ]`,
			""},

		{"Single_element",
			`[` + validCall1 + `]`,
			""},

		{"Two_elements",
			`[` + validCall1 + `,` + validCall2 + `]`,
			""},

		{"Three_elements",
			`[` + validCall1 + `,` + validCall2 + `,` + validCall3 + `]`,
			""},

		{"Surrounding_whitespace",
			" \n [" + validCall1 + "] \t ",
			""},

		// Invalid collection structure
		{"Null",
			`null`,
			"native tool calls must be a JSON array"},

		{"Object",
			`{}`,
			"invalid native tool calls array:"},

		{"String",
			`"invalid"`,
			"invalid native tool calls array:"},

		{"Numeric",
			`123`,
			"invalid native tool calls array:"},

		{"Boolean",
			`true`,
			"invalid native tool calls array:"},

		{"Malformed_JSON",
			`[{`,
			"invalid native tool calls array:"},

		{"Trailing_JSON",
			`[] []`,
			"invalid native tool calls array:"},

		{"Empty_body",
			``,
			"invalid native tool calls array:"},

		// Invalid element structure
		{"Null_element",
			`[null]`,
			"invalid native tool call [0]: native tool call must be a JSON object"},

		{"Array_element",
			`[[]]`,
			"invalid native tool call [0]: invalid native tool call object:"},

		{"String_element",
			`["invalid"]`,
			"invalid native tool call [0]: invalid native tool call object:"},

		{"Numeric_element",
			`[123]`,
			"invalid native tool call [0]: invalid native tool call object:"},

		{"Boolean_element",
			`[true]`,
			"invalid native tool call [0]: invalid native tool call object:"},

		{"Empty_object_element",
			`[{}]`,
			`invalid native tool call [0]: missing mandatory native tool call field: "id"`},

		// Element semantic validation
		{"Invalid_element_ID",
			`[` + invalidID + `]`,
			"invalid native tool call [0]: native tool call ID must not be empty or whitespace-only"},

		{"Invalid_element_type",
			`[` + invalidType + `]`,
			"invalid native tool call [0]: invalid native tool call type:"},

		{"Invalid_element_function",
			`[` + invalidFunction + `]`,
			"invalid native tool call [0]: invalid nested native tool function: invalid native tool function name:"},

		// Array index propagation
		{"Invalid_first_element",
			`[null,` + validCall1 + `,` + validCall2 + `]`,
			"invalid native tool call [0]:"},

		{"Invalid_middle_element",
			`[` + validCall1 + `,null,` + validCall2 + `]`,
			"invalid native tool call [1]:"},

		{"Invalid_last_element",
			`[` + validCall1 + `,` + validCall2 + `,null]`,
			"invalid native tool call [2]:"},

		{"Invalid_nested_function_at_index_two",
			`[` + validCall1 + `,` + validCall2 + `,` + invalidFunction + `]`,
			"invalid native tool call [2]: invalid nested native tool function: invalid native tool function name:"},

		// Sequential validation priority
		{"First_invalid_element_priority",
			`[` + invalidID + `,` + invalidType + `]`,
			"invalid native tool call [0]: native tool call ID must not be empty or whitespace-only"},

		{"Reversed_element_priority",
			`[` + invalidType + `,` + invalidID + `]`,
			"invalid native tool call [0]: invalid native tool call type:"},

		{"Valid_prefix_before_multiple_errors",
			`[` + validCall1 + `,` + invalidFunction + `,` + invalidID + `]`,
			"invalid native tool call [1]: invalid nested native tool function: invalid native tool function name:"},

		// Current validation boundaries
		{"Duplicate_IDs",
			`[` + validCall1 + `,` + validCall1 + `]`,
			`duplicate native tool call ID "call_001" at indices 0 and 1`},

		{"Repeated_function_names",
			`[` + validCall1 + `,` + validCall2 + `]`,
			""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawNativeToolCalls(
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

func TestValidateRawNativeToolCallsIDUniqueness(t *testing.T) {
	makeCall := func(rawID string) string {
		return `{"id":` + rawID +
			`,"type":"function","function":{"name":"bash","arguments":"{}"}}`
	}

	makeArray := func(calls ...string) string {
		return "[" + strings.Join(calls, ",") + "]"
	}

	call1 := makeCall(`"call_001"`)
	call2 := makeCall(`"call_002"`)
	call3 := makeCall(`"call_003"`)

	const invalidFunction = `{
		"id":"call_001",
		"type":"function",
		"function":{"name":"bash.exe","arguments":"{}"}
	}`

	const invalidType = `{
		"id":"call_001",
		"type":"unknown",
		"function":{"name":"bash","arguments":"{}"}
	}`

	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Unique identifiers
		{"Empty_collection",
			makeArray(),
			""},

		{"Single_identifier",
			makeArray(call1),
			""},

		{"Distinct_identifiers",
			makeArray(call1, call2, call3),
			""},

		{"Case_sensitive_identifiers",
			makeArray(call1, makeCall(`"CALL_001"`)),
			""},

		{"Leading_whitespace_distinction",
			makeArray(call1, makeCall(`" call_001"`)),
			""},

		{"Trailing_whitespace_distinction",
			makeArray(call1, makeCall(`"call_001 "`)),
			""},

		{"Internal_whitespace_distinction",
			makeArray(call1, makeCall(`"call_ 001"`)),
			""},

		{"Distinct_Unicode_identifiers",
			makeArray(makeCall(`"α"`), makeCall(`"β"`)),
			""},

		{"Unicode_normalization_not_applied",
			makeArray(makeCall(`"\u00e9"`), makeCall(`"e\u0301"`)),
			""},

		{"Numeric_string_identifiers",
			makeArray(makeCall(`"1"`), makeCall(`"01"`)),
			""},

		// Duplicate identifiers
		{"Adjacent_duplicates",
			makeArray(call1, call1),
			`duplicate native tool call ID "call_001" at indices 0 and 1`},

		{"Nonadjacent_duplicates",
			makeArray(call1, call2, call1),
			`duplicate native tool call ID "call_001" at indices 0 and 2`},

		{"Duplicate_at_nonzero_index",
			makeArray(call1, call2, call3, call2),
			`duplicate native tool call ID "call_002" at indices 1 and 3`},

		{"All_identifiers_identical",
			makeArray(call1, call1, call1),
			`duplicate native tool call ID "call_001" at indices 0 and 1`},

		{"Multiple_duplicate_pairs",
			makeArray(call1, call2, call2, call1),
			`duplicate native tool call ID "call_002" at indices 1 and 2`},

		// Decoded identifier equality
		{"Escaped_ASCII_duplicate",
			makeArray(call1, makeCall(`"\u0063all_001"`)),
			`duplicate native tool call ID "call_001" at indices 0 and 1`},

		{"Escaped_numeric_duplicate",
			makeArray(call1, makeCall(`"call_00\u0031"`)),
			`duplicate native tool call ID "call_001" at indices 0 and 1`},

		{"Escaped_Unicode_duplicate",
			makeArray(makeCall(`"α"`), makeCall(`"\u03b1"`)),
			`duplicate native tool call ID "α" at indices 0 and 1`},

		{"Escaped_surrogate_pair_duplicate",
			makeArray(makeCall(`"😀"`), makeCall(`"\ud83d\ude00"`)),
			`duplicate native tool call ID "😀" at indices 0 and 1`},

		{"Escaped_whitespace_duplicate",
			makeArray(makeCall(`"a b"`), makeCall(`"a\u0020b"`)),
			`duplicate native tool call ID "a b" at indices 0 and 1`},

		{"Escaped_control_character_duplicate",
			makeArray(makeCall(`"a\tb"`), makeCall(`"a\u0009b"`)),
			`duplicate native tool call ID "a\tb" at indices 0 and 1`},

		{"Null_character_duplicate",
			makeArray(makeCall(`"\u0000"`), makeCall(`"\u0000"`)),
			`duplicate native tool call ID "\x00" at indices 0 and 1`},

		// Validation priority
		{"Invalid_function_before_duplicate_check",
			makeArray(call1, invalidFunction),
			"invalid native tool call [1]: invalid nested native tool function: invalid native tool function name:"},

		{"Invalid_type_before_duplicate_check",
			makeArray(call1, invalidType),
			"invalid native tool call [1]: invalid native tool call type:"},

		{"Invalid_element_before_later_duplicate",
			makeArray(call1, "null", call1),
			"invalid native tool call [1]: native tool call must be a JSON object"},

		{"Duplicate_before_later_invalid_element",
			makeArray(call1, call1, "null"),
			`duplicate native tool call ID "call_001" at indices 0 and 1`},

		{"Invalid_empty_identifier",
			makeArray(makeCall(`""`), makeCall(`""`)),
			"invalid native tool call [0]: native tool call ID must not be empty or whitespace-only"},

		{"Invalid_whitespace_identifier",
			makeArray(call1, makeCall(`" "`)),
			"invalid native tool call [1]: native tool call ID must not be empty or whitespace-only"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawNativeToolCalls(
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

func TestValidateRawMessageToolCalls(t *testing.T) {
	const call1 = `{
		"id":"call_001",
		"type":"function",
		"function":{"name":"bash","arguments":"{}"}
	}`

	const call2 = `{
		"id":"call_002",
		"type":"function",
		"function":{"name":"bash","arguments":"{}"}
	}`

	const invalidID = `{
		"id":"",
		"type":"function",
		"function":{"name":"bash","arguments":"{}"}
	}`

	const invalidType = `{
		"id":"call_003",
		"type":"unknown",
		"function":{"name":"bash","arguments":"{}"}
	}`

	const invalidFunction = `{
		"id":"call_003",
		"type":"function",
		"function":{"name":"bash.exe","arguments":"{}"}
	}`

	makeArray := func(calls ...string) string {
		return "[" + strings.Join(calls, ",") + "]"
	}

	makeMessage := func(rawCalls string) string {
		return `{"role":"assistant","tool_calls":` +
			rawCalls + `}`
	}

	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid messages
		{"Absent_tool_calls",
			`{"role":"assistant"}`,
			""},

		{"Empty_tool_calls",
			makeMessage(makeArray()),
			""},

		{"Single_native_tool_call",
			makeMessage(makeArray(call1)),
			""},

		{"Multiple_native_tool_calls",
			makeMessage(makeArray(call1, call2)),
			""},

		{"Null_content_with_tool_calls",
			`{"role":"assistant","content":null,"tool_calls":` +
				makeArray(call1) + `}`,
			""},

		{"String_content_with_tool_calls",
			`{"role":"assistant","content":"Running command","tool_calls":` +
				makeArray(call1) + `}`,
			""},

		{"Unknown_message_metadata",
			`{"role":"assistant","extra":null,"tool_calls":` +
				makeArray(call1) + `}`,
			""},

		{"Escaped_tool_calls_field",
			`{"role":"assistant","\u0074ool_calls":` +
				makeArray(call1) + `}`,
			""},

		{"Reversed_message_field_order",
			`{"tool_calls":` + makeArray(call1) +
				`,"role":"assistant"}`,
			""},

		// Invalid collection structure
		{"Null_tool_calls",
			makeMessage(`null`),
			`invalid message field "tool_calls":`},

		{"Object_tool_calls",
			makeMessage(`{}`),
			`invalid message field "tool_calls":`},

		{"String_tool_calls",
			makeMessage(`"invalid"`),
			`invalid message field "tool_calls":`},

		// Invalid collection elements
		{"Null_element",
			makeMessage(makeArray("null")),
			"invalid message tool calls: invalid native tool call [0]: native tool call must be a JSON object"},

		{"Empty_object_element",
			makeMessage(makeArray("{}")),
			`invalid message tool calls: invalid native tool call [0]: missing mandatory native tool call field: "id"`},

		{"Invalid_element_ID",
			makeMessage(makeArray(invalidID)),
			"invalid message tool calls: invalid native tool call [0]: native tool call ID must not be empty or whitespace-only"},

		{"Invalid_element_type",
			makeMessage(makeArray(invalidType)),
			"invalid message tool calls: invalid native tool call [0]: invalid native tool call type:"},

		{"Invalid_element_function",
			makeMessage(makeArray(invalidFunction)),
			"invalid message tool calls: invalid native tool call [0]: invalid nested native tool function: invalid native tool function name:"},

		{"Invalid_second_element",
			makeMessage(makeArray(call1, invalidFunction)),
			"invalid message tool calls: invalid native tool call [1]: invalid nested native tool function: invalid native tool function name:"},

		// Collection uniqueness
		{"Duplicate_identifiers",
			makeMessage(makeArray(call1, call1)),
			`invalid message tool calls: duplicate native tool call ID "call_001" at indices 0 and 1`},

		{"Nonadjacent_duplicate_identifiers",
			makeMessage(makeArray(call1, call2, call1)),
			`invalid message tool calls: duplicate native tool call ID "call_001" at indices 0 and 2`},

		{"Repeated_function_names",
			makeMessage(makeArray(call1, call2)),
			""},

		// Message-level validation priority
		{"Canonical_field_before_nested_validation",
			`{"Role":"assistant","tool_calls":[null]}`,
			"invalid message field:"},

		{"Mandatory_role_before_nested_validation",
			`{"tool_calls":[null]}`,
			`missing mandatory message field: "role"`},

		{"Role_type_before_nested_validation",
			`{"role":null,"tool_calls":[null]}`,
			`invalid message field "role":`},

		{"Content_type_before_nested_validation",
			`{"role":"assistant","content":123,"tool_calls":[null]}`,
			`message field "content" must be a string or null`},

		{"Reversed_message_priority",
			`{"tool_calls":[null],"content":false,"role":null}`,
			`invalid message field "role":`},

		// Collection-level validation priority
		{"Duplicate_before_later_invalid_element",
			makeMessage(makeArray(call1, call1, invalidType)),
			`invalid message tool calls: duplicate native tool call ID "call_001" at indices 0 and 1`},

		{"Invalid_element_before_later_duplicate",
			makeMessage(makeArray(call1, invalidFunction, call1)),
			"invalid message tool calls: invalid native tool call [1]: invalid nested native tool function: invalid native tool function name:"},

		// Current semantic boundaries
		{"Nonassistant_role_with_tool_calls",
			`{"role":"user","tool_calls":` +
				makeArray(call1) + `}`,
			""},

		{"Empty_role_with_tool_calls",
			`{"role":"","tool_calls":` +
				makeArray(call1) + `}`,
			""},

		{"Malformed_embedded_arguments",
			`{"role":"assistant","tool_calls":[
				{
					"id":"call_001",
					"type":"function",
					"function":{
						"name":"bash",
						"arguments":"{invalid JSON"
					}
				}
			]}`,
			""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawMessage(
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

func TestValidateRawChoices(t *testing.T) {
	makeChoice := func(rawIndex string) string {
		return `{"index":` + rawIndex +
			`,"finish_reason":"stop","message":{"role":"assistant"}}`
	}

	makeArray := func(choices ...string) string {
		return "[" + strings.Join(choices, ",") + "]"
	}

	choice0 := makeChoice("0")
	choice1 := makeChoice("1")
	choice2 := makeChoice("2")

	const invalidMessage = `{
		"index":3,
		"finish_reason":"stop",
		"message":{"role":null}
	}`

	const invalidToolCall = `{
		"index":4,
		"finish_reason":"stop",
		"message":{
			"role":"assistant",
			"tool_calls":[null]
		}
	}`

	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid collection structure
		{"Empty_array",
			`[]`,
			""},

		{"Whitespace_array",
			`[  ]`,
			""},

		{"Single_choice",
			makeArray(choice0),
			""},

		{"Two_choices",
			makeArray(choice0, choice1),
			""},

		{"Three_choices",
			makeArray(choice0, choice1, choice2),
			""},

		{"Surrounding_whitespace",
			" \n" + makeArray(choice0) + "\t ",
			""},

		// Invalid collection structure
		{"Null",
			`null`,
			"choices must be a JSON array"},

		{"Object",
			`{}`,
			"invalid choices array:"},

		{"String",
			`"invalid"`,
			"invalid choices array:"},

		{"Numeric",
			`123`,
			"invalid choices array:"},

		{"Boolean",
			`true`,
			"invalid choices array:"},

		{"Malformed_JSON",
			`[`,
			"invalid choices array:"},

		{"Trailing_JSON",
			`[] []`,
			"invalid choices array:"},

		{"Empty_body",
			``,
			"invalid choices array:"},

		// Invalid element structure
		{"Null_element",
			makeArray("null"),
			"invalid choice [0]: choice must be a JSON object"},

		{"Array_element",
			makeArray("[]"),
			"invalid choice [0]: invalid choice object:"},

		{"String_element",
			makeArray(`"invalid"`),
			"invalid choice [0]: invalid choice object:"},

		{"Numeric_element",
			makeArray("123"),
			"invalid choice [0]: invalid choice object:"},

		{"Boolean_element",
			makeArray("false"),
			"invalid choice [0]: invalid choice object:"},

		{"Empty_object_element",
			makeArray("{}"),
			`invalid choice [0]: missing mandatory choice field: "index"`},

		// Individual choice validation
		{"Negative_choice_index",
			makeArray(makeChoice("-1")),
			"invalid choice [0]: choice index must be non-negative:"},

		{"Decimal_choice_index",
			makeArray(makeChoice("1.0")),
			"invalid choice [0]: cannot decode choice index:"},

		{"Exponential_choice_index",
			makeArray(makeChoice("1e0")),
			"invalid choice [0]: cannot decode choice index:"},

		{"Invalid_nested_message",
			makeArray(invalidMessage),
			`invalid choice [0]: invalid nested message: invalid message field "role":`},

		{"Invalid_nested_tool_call",
			makeArray(invalidToolCall),
			"invalid choice [0]: invalid nested message: invalid message tool calls: invalid native tool call [0]: native tool call must be a JSON object"},

		// Array position reporting
		{"Invalid_first_element",
			makeArray("null", choice1, choice2),
			"invalid choice [0]: choice must be a JSON object"},

		{"Invalid_middle_element",
			makeArray(choice0, "null", choice2),
			"invalid choice [1]: choice must be a JSON object"},

		{"Invalid_last_element",
			makeArray(choice0, choice1, "null"),
			"invalid choice [2]: choice must be a JSON object"},

		{"Invalid_nested_message_at_index_two",
			makeArray(choice0, choice1, invalidMessage),
			`invalid choice [2]: invalid nested message: invalid message field "role":`},

		// Validation priority
		{"First_invalid_element_priority",
			makeArray("null", invalidMessage),
			"invalid choice [0]: choice must be a JSON object"},

		{"Reversed_element_priority",
			makeArray(invalidMessage, "null"),
			`invalid choice [0]: invalid nested message: invalid message field "role":`},

		{"Valid_prefix_before_multiple_errors",
			makeArray(choice0, invalidMessage, invalidToolCall),
			`invalid choice [1]: invalid nested message: invalid message field "role":`},

		// Current semantic boundaries
		{"Duplicate_choice_indices",
			makeArray(choice0, choice0),
			"duplicate choice index 0 at positions 0 and 1"},

		{"Unordered_choice_indices",
			makeArray(choice2, choice0, choice1),
			""},

		{"Nonconsecutive_choice_indices",
			makeArray(choice0, makeChoice("5"), makeChoice("10")),
			""},

		{"Nonzero_initial_choice_index",
			makeArray(makeChoice("5")),
			""},

		{"Positive_and_negative_zero",
			makeArray(choice0, makeChoice("-0")),
			"duplicate choice index 0 at positions 0 and 1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawChoices(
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

func TestValidateRawChoicesIndexUniqueness(t *testing.T) {
	makeChoice := func(rawIndex string) string {
		return `{"index":` + rawIndex +
			`,"finish_reason":"stop","message":{"role":"assistant"}}`
	}

	makeArray := func(choices ...string) string {
		return "[" + strings.Join(choices, ",") + "]"
	}

	choice0 := makeChoice("0")
	choice1 := makeChoice("1")
	choice2 := makeChoice("2")
	choice5 := makeChoice("5")

	maxIndex := strconv.Itoa(math.MaxInt)
	maxChoice := makeChoice(maxIndex)

	const escapedIndex = `{
		"\u0069ndex":0,
		"finish_reason":"stop",
		"message":{"role":"assistant"}
	}`

	const invalidMessage = `{
		"index":0,
		"finish_reason":"stop",
		"message":{"role":null}
	}`

	const invalidFinishReason = `{
		"index":0,
		"finish_reason":null,
		"message":{"role":"assistant"}
	}`

	const invalidToolCall = `{
		"index":0,
		"finish_reason":"stop",
		"message":{
			"role":"assistant",
			"tool_calls":[null]
		}
	}`

	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid collections
		{"Empty_collection",
			makeArray(),
			""},

		{"Single_index",
			makeArray(choice0),
			""},

		{"Distinct_indices",
			makeArray(choice0, choice1, choice2),
			""},

		{"Unordered_indices",
			makeArray(choice2, choice0, choice1),
			""},

		{"Nonconsecutive_indices",
			makeArray(choice0, choice2, choice5),
			""},

		{"Nonzero_initial_index",
			makeArray(choice5, choice2),
			""},

		{"Maximum_index",
			makeArray(maxChoice),
			""},

		{"Distinct_boundary_indices",
			makeArray(choice0, maxChoice),
			""},

		{"Negative_zero_as_single_index",
			makeArray(makeChoice("-0")),
			""},

		{"Negative_zero_with_distinct_indices",
			makeArray(makeChoice("-0"), choice1, choice2),
			""},

		// Duplicate indices
		{"Adjacent_duplicates",
			makeArray(choice0, choice0),
			"duplicate choice index 0 at positions 0 and 1"},

		{"Nonadjacent_duplicates",
			makeArray(choice0, choice1, choice0),
			"duplicate choice index 0 at positions 0 and 2"},

		{"Duplicate_at_nonzero_position",
			makeArray(choice0, choice5, choice2, choice5),
			"duplicate choice index 5 at positions 1 and 3"},

		{"All_indices_identical",
			makeArray(choice2, choice2, choice2),
			"duplicate choice index 2 at positions 0 and 1"},

		{"Multiple_duplicate_pairs",
			makeArray(choice0, choice1, choice1, choice0),
			"duplicate choice index 1 at positions 1 and 2"},

		{"Maximum_index_duplicate",
			makeArray(maxChoice, choice0, maxChoice),
			"duplicate choice index " + maxIndex +
				" at positions 0 and 2"},

		// Equivalent decoded representations
		{"Positive_and_negative_zero",
			makeArray(choice0, makeChoice("-0")),
			"duplicate choice index 0 at positions 0 and 1"},

		{"Negative_and_positive_zero",
			makeArray(makeChoice("-0"), choice0),
			"duplicate choice index 0 at positions 0 and 1"},

		{"Negative_zero_duplicates",
			makeArray(makeChoice("-0"), makeChoice("-0")),
			"duplicate choice index 0 at positions 0 and 1"},

		{"Whitespace_around_numeric_index",
			makeArray(choice0, makeChoice(" 0 ")),
			"duplicate choice index 0 at positions 0 and 1"},

		{"Escaped_index_field",
			makeArray(choice0, escapedIndex),
			"duplicate choice index 0 at positions 0 and 1"},

		// Individual validation before uniqueness
		{"Invalid_message_before_duplicate_check",
			makeArray(choice0, invalidMessage),
			`invalid choice [1]: invalid nested message: invalid message field "role":`},

		{"Invalid_finish_reason_before_duplicate_check",
			makeArray(choice0, invalidFinishReason),
			`invalid choice [1]: invalid choice field "finish_reason":`},

		{"Invalid_tool_call_before_duplicate_check",
			makeArray(choice0, invalidToolCall),
			"invalid choice [1]: invalid nested message: invalid message tool calls: invalid native tool call [0]: native tool call must be a JSON object"},

		{"Decimal_index_before_duplicate_check",
			makeArray(choice0, makeChoice("0.0")),
			"invalid choice [1]: cannot decode choice index:"},

		{"Exponential_index_before_duplicate_check",
			makeArray(choice0, makeChoice("0e0")),
			"invalid choice [1]: cannot decode choice index:"},

		// Collection-level validation priority
		{"Invalid_element_before_later_duplicate",
			makeArray(choice0, invalidMessage, choice0),
			`invalid choice [1]: invalid nested message: invalid message field "role":`},

		{"Duplicate_before_later_invalid_element",
			makeArray(choice0, choice0, invalidMessage),
			"duplicate choice index 0 at positions 0 and 1"},

		{"Negative_index_before_later_duplicate",
			makeArray(choice0, makeChoice("-1"), choice0),
			"invalid choice [1]: choice index must be non-negative:"},

		{"Null_element_before_later_duplicate",
			makeArray(choice0, "null", choice0),
			"invalid choice [1]: choice must be a JSON object"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawChoices(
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

func TestValidateRawResponseRecursive(t *testing.T) {
	makeCall := func(rawID, rawType, rawFunction string) string {
		return `{"id":` + rawID +
			`,"type":` + rawType +
			`,"function":` + rawFunction + `}`
	}

	makeFunction := func(rawName, rawArguments string) string {
		return `{"name":` + rawName +
			`,"arguments":` + rawArguments + `}`
	}

	makeArray := func(elements ...string) string {
		return "[" + strings.Join(elements, ",") + "]"
	}

	makeChoice := func(rawIndex, rawMessage string) string {
		return `{"index":` + rawIndex +
			`,"finish_reason":"stop"` +
			`,"message":` + rawMessage + `}`
	}

	makeResponse := func(choices ...string) string {
		return `{"choices":` + makeArray(choices...) + `}`
	}

	makeMessage := func(calls ...string) string {
		return `{"role":"assistant","content":null` +
			`,"tool_calls":` + makeArray(calls...) + `}`
	}

	validFunction := makeFunction(`"bash"`, `"{}"`)

	call1 := makeCall(
		`"call_001"`, `"function"`, validFunction,
	)

	call2 := makeCall(
		`"call_002"`, `"function"`, validFunction,
	)

	invalidID := makeCall(
		`""`, `"function"`, validFunction,
	)

	invalidType := makeCall(
		`"call_003"`, `"unknown"`, validFunction,
	)

	invalidName := makeCall(
		`"call_003"`,
		`"function"`,
		makeFunction(`"bash.exe"`, `"{}"`),
	)

	invalidArguments := makeCall(
		`"call_003"`,
		`"function"`,
		makeFunction(`"bash"`, `{}`),
	)

	const textMessage = `{
		"role":"assistant",
		"content":"Hello"
	}`

	const invalidRole = `{"role":null}`

	choice0 := makeChoice("0", textMessage)
	choice1 := makeChoice("1", textMessage)

	const choicePrefix = "invalid response choices: invalid choice"
	const messagePrefix = ": invalid nested message:"
	const callsPrefix = messagePrefix + " invalid message tool calls:"
	const callPrefix = callsPrefix + " invalid native tool call"
	const functionPrefix = ": invalid nested native tool function:"

	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid recursive structures
		{"Empty_choices",
			makeResponse(),
			""},

		{"Text_completion",
			makeResponse(choice0),
			""},

		{"Multiple_choices",
			makeResponse(choice0, choice1),
			""},

		{"Unordered_choices",
			makeResponse(choice1, choice0),
			""},

		{"Nonconsecutive_choices",
			makeResponse(choice0, makeChoice("5", textMessage)),
			""},

		{"Empty_native_tool_calls",
			makeResponse(makeChoice("0", makeMessage())),
			""},

		{"Single_native_tool_call",
			makeResponse(makeChoice("0", makeMessage(call1))),
			""},

		{"Multiple_native_tool_calls",
			makeResponse(makeChoice("0", makeMessage(call1, call2))),
			""},

		{"Same_tool_ID_in_different_choices",
			makeResponse(
				makeChoice("0", makeMessage(call1)),
				makeChoice("1", makeMessage(call1)),
			),
			""},

		{"Text_and_native_choices",
			makeResponse(
				choice0,
				makeChoice("1", makeMessage(call1)),
			),
			""},

		{"Unknown_metadata_at_multiple_levels",
			`{
				"usage":{"total_tokens":10},
				"choices":[{
					"index":0,
					"finish_reason":"tool_calls",
					"metadata":{},
					"message":{
						"role":"assistant",
						"content":null,
						"metadata":{},
						"tool_calls":[{
							"id":"call_001",
							"type":"function",
							"metadata":{},
							"function":{
								"name":"bash",
								"arguments":"{}",
								"metadata":{}
							}
						}]
					}
				}]
			}`,
			""},

		// Root-level validation priority
		{"Canonical_root_field_before_nested",
			`{"ID":"completion_001","choices":[null]}`,
			"invalid response field:"},

		{"Mandatory_root_field_before_type",
			`{"id":null}`,
			`missing mandatory response field: "choices"`},

		{"Root_ID_type_before_nested",
			`{"id":null,"choices":[null]}`,
			`invalid response field "id":`},

		{"Root_model_type_before_nested",
			`{"model":123,"choices":[null]}`,
			`invalid response field "model":`},

		{"Reversed_root_field_order",
			`{"choices":[null],"model":123,"id":null}`,
			`invalid response field "id":`},

		// Choice collection validation
		{"Null_choice",
			makeResponse("null"),
			choicePrefix + " [0]: choice must be a JSON object"},

		{"Duplicate_choice_indices",
			makeResponse(choice0, choice0),
			"invalid response choices: duplicate choice index 0 at positions 0 and 1"},

		{"Equivalent_choice_indices",
			makeResponse(choice0, makeChoice("-0", textMessage)),
			"invalid response choices: duplicate choice index 0 at positions 0 and 1"},

		{"Negative_choice_index",
			makeResponse(makeChoice("-1", textMessage)),
			choicePrefix + " [0]: choice index must be non-negative:"},

		// Nested message validation
		{"Invalid_nested_role",
			makeResponse(makeChoice("0", invalidRole)),
			choicePrefix + " [0]" + messagePrefix +
				` invalid message field "role":`},

		{"Invalid_second_choice_message",
			makeResponse(choice0, makeChoice("5", invalidRole)),
			choicePrefix + " [1]" + messagePrefix +
				` invalid message field "role":`},

		{"Null_native_tool_calls",
			makeResponse(makeChoice(
				"0",
				`{"role":"assistant","tool_calls":null}`,
			)),
			choicePrefix + " [0]" + messagePrefix +
				` invalid message field "tool_calls":`},

		// Native tool-call validation
		{"Null_native_tool_call",
			makeResponse(makeChoice("0", makeMessage("null"))),
			choicePrefix + " [0]" + callPrefix +
				" [0]: native tool call must be a JSON object"},

		{"Duplicate_native_tool_call_ID",
			makeResponse(makeChoice("0", makeMessage(call1, call1))),
			choicePrefix + " [0]" + callsPrefix +
				` duplicate native tool call ID "call_001" at indices 0 and 1`},

		{"Invalid_native_tool_call_ID",
			makeResponse(makeChoice("0", makeMessage(invalidID))),
			choicePrefix + " [0]" + callPrefix +
				" [0]: native tool call ID must not be empty or whitespace-only"},

		{"Invalid_native_tool_call_type",
			makeResponse(makeChoice("0", makeMessage(invalidType))),
			choicePrefix + " [0]" + callPrefix +
				" [0]: invalid native tool call type:"},

		{"Invalid_native_function_name",
			makeResponse(makeChoice("0", makeMessage(invalidName))),
			choicePrefix + " [0]" + callPrefix +
				" [0]" + functionPrefix +
				" invalid native tool function name:"},

		{"Invalid_native_function_arguments",
			makeResponse(makeChoice("0", makeMessage(invalidArguments))),
			choicePrefix + " [0]" + callPrefix +
				" [0]" + functionPrefix +
				` invalid native tool function field "arguments":`},

		{"Deep_error_at_nonzero_positions",
			makeResponse(
				choice0,
				makeChoice("5", makeMessage(call1, invalidName)),
			),
			choicePrefix + " [1]" + callPrefix +
				" [1]" + functionPrefix +
				" invalid native tool function name:"},

		// Cross-layer validation priority
		{"Invalid_message_before_duplicate_choice",
			makeResponse(choice0, makeChoice("0", invalidRole)),
			choicePrefix + " [1]" + messagePrefix +
				` invalid message field "role":`},

		{"Duplicate_choice_before_later_invalid_choice",
			makeResponse(choice0, choice0, "null"),
			"invalid response choices: duplicate choice index 0 at positions 0 and 1"},

		{"Invalid_native_call_before_later_duplicate_choice",
			makeResponse(
				makeChoice("0", makeMessage(invalidName)),
				choice0,
			),
			choicePrefix + " [0]" + callPrefix +
				" [0]" + functionPrefix +
				" invalid native tool function name:"},

		// Structural validation boundaries
		{"Malformed_embedded_arguments",
			makeResponse(makeChoice("0", makeMessage(
				makeCall(
					`"call_001"`,
					`"function"`,
					makeFunction(`"bash"`, `"{invalid JSON"`),
				),
			))),
			""},

		{"Nonassistant_role",
			makeResponse(makeChoice("0", `{"role":"user"}`)),
			""},

		{"Unknown_finish_reason",
			`{"choices":[{
				"index":0,
				"finish_reason":"unknown",
				"message":{"role":"assistant"}
			}]}`,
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

func TestModifyResponseRawValidation(t *testing.T) {
	const integrityFailure = "Response JSON integrity check failed:"
	const validationFailure = "Response validation failed:"
	const completionDecoded = "Completion:"

	makeArray := func(elements ...string) string {
		return "[" + strings.Join(elements, ",") + "]"
	}

	makeResponse := func(choices ...string) string {
		return `{"choices":` + makeArray(choices...) + `}`
	}

	makeChoice := func(rawIndex, rawMessage string) string {
		return `{"index":` + rawIndex +
			`,"finish_reason":"stop","message":` +
			rawMessage + `}`
	}

	makeMessage := func(calls ...string) string {
		return `{"role":"assistant","content":null` +
			`,"tool_calls":` + makeArray(calls...) + `}`
	}

	const textMessage = `{
		"role":"assistant",
		"content":"Hello"
	}`

	const validCall = `{
		"id":"call_001",
		"type":"function",
		"function":{
			"name":"bash",
			"arguments":"{}"
		}
	}`

	const invalidCall = `{
		"id":"call_001",
		"type":"function",
		"function":{
			"name":"bash.exe",
			"arguments":"{}"
		}
	}`

	const invalidArguments = `{
		"id":"call_001",
		"type":"function",
		"function":{
			"name":"bash",
			"arguments":{}
		}
	}`

	choice0 := makeChoice("0", textMessage)
	choice1 := makeChoice("1", textMessage)

	tests := []struct {
		name    string
		data    string
		wantLog string
	}{
		// Structurally valid responses
		{"Empty_choices",
			makeResponse(),
			completionDecoded},

		{"Valid_text_completion",
			makeResponse(choice0),
			completionDecoded},

		{"Multiple_choices",
			makeResponse(choice0, choice1),
			completionDecoded},

		{"Unordered_choices",
			makeResponse(choice1, choice0),
			completionDecoded},

		{"Valid_native_tool_call",
			makeResponse(makeChoice(
				"0", makeMessage(validCall),
			)),
			completionDecoded},

		{"Empty_native_tool_calls",
			makeResponse(makeChoice(
				"0", makeMessage(),
			)),
			completionDecoded},

		{"Unknown_metadata",
			`{"choices":[],"usage":{"total_tokens":10}}`,
			completionDecoded},

		{"Original_whitespace",
			" \n\t" + makeResponse(choice0) + "\n ",
			completionDecoded},

		{"Nonassistant_role",
			makeResponse(makeChoice(
				"0", `{"role":"user"}`,
			)),
			completionDecoded},

		{"Unknown_finish_reason",
			`{"choices":[{
				"index":0,
				"finish_reason":"unknown",
				"message":{"role":"assistant"}
			}]}`,
			completionDecoded},

		// Invalid root structure
		{"Missing_choices",
			`{}`,
			validationFailure},

		{"Noncanonical_root_field",
			`{"Choices":[]}`,
			validationFailure},

		{"Null_ID",
			`{"id":null,"choices":[]}`,
			validationFailure},

		{"Invalid_model",
			`{"model":123,"choices":[]}`,
			validationFailure},

		{"Null_choices",
			`{"choices":null}`,
			validationFailure},

		{"Invalid_choices_type",
			`{"choices":{}}`,
			validationFailure},

		// Invalid choices
		{"Null_choice",
			makeResponse("null"),
			validationFailure},

		{"Empty_choice",
			makeResponse("{}"),
			validationFailure},

		{"Negative_choice_index",
			makeResponse(makeChoice("-1", textMessage)),
			validationFailure},

		{"Decimal_choice_index",
			makeResponse(makeChoice("0.0", textMessage)),
			validationFailure},

		{"Duplicate_choice_indices",
			makeResponse(choice0, choice0),
			validationFailure},

		{"Equivalent_choice_indices",
			makeResponse(
				choice0,
				makeChoice("-0", textMessage),
			),
			validationFailure},

		// Invalid messages
		{"Null_message_role",
			makeResponse(makeChoice(
				"0", `{"role":null}`,
			)),
			validationFailure},

		{"Noncanonical_message_role",
			makeResponse(makeChoice(
				"0", `{"Role":"assistant"}`,
			)),
			validationFailure},

		{"Invalid_message_content",
			makeResponse(makeChoice(
				"0", `{"role":"assistant","content":123}`,
			)),
			validationFailure},

		{"Null_native_tool_calls",
			makeResponse(makeChoice(
				"0", `{"role":"assistant","tool_calls":null}`,
			)),
			validationFailure},

		// Invalid native tool calls
		{"Null_native_tool_call",
			makeResponse(makeChoice(
				"0", makeMessage("null"),
			)),
			validationFailure},

		{"Duplicate_native_tool_call_ID",
			makeResponse(makeChoice(
				"0", makeMessage(validCall, validCall),
			)),
			validationFailure},

		{"Invalid_native_function_name",
			makeResponse(makeChoice(
				"0", makeMessage(invalidCall),
			)),
			validationFailure},

		{"Invalid_native_function_arguments",
			makeResponse(makeChoice(
				"0", makeMessage(invalidArguments),
			)),
			validationFailure},

		{"Invalid_second_choice",
			makeResponse(
				choice0,
				makeChoice("1", makeMessage(invalidCall)),
			),
			validationFailure},

		// Integrity validation precedence
		{"Duplicate_root_key_before_structure",
			`{"choices":[],"choices":null}`,
			integrityFailure},

		{"Duplicate_nested_key_before_structure",
			`{"choices":[{
				"index":0,
				"finish_reason":"stop",
				"message":{
					"role":"assistant",
					"role":null
				}
			}]}`,
			integrityFailure},

		{"Duplicate_unknown_metadata_before_structure",
			`{"metadata":{"x":1,"x":2}}`,
			integrityFailure},

		{"Malformed_JSON_before_structure",
			`{"choices":[`,
			integrityFailure},

		{"Trailing_JSON_before_structure",
			`{"choices":[]} {}`,
			integrityFailure},
	}

	var logs bytes.Buffer

	originalOutput := log.Writer()
	log.SetOutput(&logs)

	t.Cleanup(func() {
		log.SetOutput(originalOutput)
	})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs.Reset()

			req := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				nil,
			)

			requestContext := &ChatCompletionRequest{
				Model:  "qwen",
				Stream: false,
			}

			req = req.WithContext(context.WithValue(
				req.Context(),
				requestContextKey,
				requestContext,
			))

			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header: http.Header{
					"Content-Type": {
						"application/json",
					},
					"Content-Length": {
						strconv.Itoa(len(tt.data)),
					},
					"X-Upstream-Metadata": {
						"preserve-me",
					},
				},
				Body: io.NopCloser(
					strings.NewReader(tt.data),
				),
				ContentLength: int64(len(tt.data)),
				Request:       req,
			}

			originalHeaders := resp.Header.Clone()

			err := modifyResponse(
				resp,
				NormalizationCompatibility,
			)

			if err != nil {
				t.Fatalf(
					"unexpected proxy error: %v",
					err,
				)
			}

			defer resp.Body.Close()

			// Verify original response body.
			actualBody, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf(
					"cannot read response body: %v",
					err,
				)
			}

			if string(actualBody) != tt.data {
				t.Errorf(
					"response body changed:\nwant: %q\ngot:  %q",
					tt.data,
					string(actualBody),
				)
			}

			// Verify original HTTP metadata.
			if resp.StatusCode != http.StatusOK {
				t.Errorf(
					"unexpected status code: %d",
					resp.StatusCode,
				)
			}

			if resp.ContentLength != int64(len(tt.data)) {
				t.Errorf(
					"content length changed: %d",
					resp.ContentLength,
				)
			}

			if !reflect.DeepEqual(
				resp.Header, originalHeaders,
			) {
				t.Errorf(
					"response headers changed:\nwant: %v\ngot:  %v",
					originalHeaders,
					resp.Header,
				)
			}

			// Verify the processing boundary reached.
			output := logs.String()

			if !strings.Contains(output, tt.wantLog) {
				t.Errorf(
					"expected log marker %q, got:\n%s",
					tt.wantLog,
					output,
				)
			}

			markers := []string{
				integrityFailure,
				validationFailure,
				completionDecoded,
			}

			for _, marker := range markers {
				if marker == tt.wantLog {
					continue
				}

				if strings.Contains(output, marker) {
					t.Errorf(
						"unexpected log marker %q:\n%s",
						marker,
						output,
					)
				}
			}

			if strings.Contains(
				output,
				"Cannot decode completion:",
			) {
				t.Errorf(
					"unexpected typed decoding failure:\n%s",
					output,
				)
			}
		})
	}
}
