package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"encoding/json"
)

func TestInspectRequestJSONIntegrity(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantContext bool
	}{
		{
			"Valid_request",
			`{"model":"test","tool_choice":"required"}`,
			true,
		},
		{
			"Duplicate_tool_choice",
			`{"tool_choice":"none","tool_choice":"required"}`,
			false,
		},
		{
			"Duplicate_stream",
			`{"stream":true,"stream":false}`,
			false,
		},
		{
			"Duplicate_tools",
			`{"tools":[],"tools":[]}`,
			false,
		},
		{
			"Duplicate_nested_name",
			`{"tool_choice":{"type":"function","function":{"name":"bash","name":"read"}}}`,
			false,
		},
		{
			"Malformed_JSON",
			`{"model":"test"`,
			false,
		},
		{
			"Trailing_JSON",
			`{"model":"test"} {}`,
			false,
		},
		{
			"Unknown_field",
			`{"model":"test","custom_field":123}`,
			true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false

			next := http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					called = true

					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Fatalf("cannot read forwarded body: %v", err)
					}

					if string(body) != tt.body {
						t.Errorf("request body changed: expected %q, got %q",
							tt.body, string(body))
					}

					_, ok := r.Context().
						Value(requestContextKey).
						(*ChatCompletionRequest)

					if ok != tt.wantContext {
						t.Errorf("expected context presence %t, got %t",
							tt.wantContext, ok)
					}

					w.WriteHeader(http.StatusOK)
				},
			)

			request := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				strings.NewReader(tt.body),
			)

			request.Header.Set(
				"Content-Type",
				"application/json",
			)

			recorder := httptest.NewRecorder()

			handler := inspectRequest(next)
			handler.ServeHTTP(recorder, request)

			if !called {
				t.Fatal("downstream handler was not called")
			}

			if recorder.Code != http.StatusOK {
				t.Errorf("expected status %d, got %d",
					http.StatusOK, recorder.Code)
			}
		})
	}
}

func TestValidateFieldNames(t *testing.T) {
	knownFields := []string{
		"model",
		"tools",
		"tool_choice",
		"stream",
	}

	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		{"Empty_object",
			`{}`, ""},

		{"Canonical_fields",
			`{"model":"test","tools":[],"tool_choice":"required","stream":false}`,
			""},

		{"Unknown_field",
			`{"custom_field":123}`, ""},

		{"Canonical_and_unknown",
			`{"model":"test","temperature":0}`, ""},

		{"Uppercase_model",
			`{"MODEL":"test"}`,
			`invalid field name "MODEL": expected "model"`},

		{"Mixed_case_tools",
			`{"Tools":[]}`,
			`invalid field name "Tools": expected "tools"`},

		{"Mixed_case_tool_choice",
			`{"Tool_Choice":"required"}`,
			`invalid field name "Tool_Choice": expected "tool_choice"`},

		{"Uppercase_stream",
			`{"STREAM":true}`,
			`invalid field name "STREAM": expected "stream"`},

		{"Conflicting_tool_choice",
			`{"tool_choice":"none","Tool_Choice":"required"}`,
			`invalid field name "Tool_Choice": expected "tool_choice"`},

		{"Conflicting_stream",
			`{"stream":true,"Stream":false}`,
			`invalid field name "Stream": expected "stream"`},

		{"Similar_unknown_field",
			`{"tool_choices":"required"}`, ""},

		{"Unicode_case_variant",
			`{"\u017ftream":true}`,
			`invalid field name "ſtream": expected "stream"`},

		{"Escaped_canonical_field",
			`{"\u0073tream":true}`, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var fields map[string]json.RawMessage

			if err := json.Unmarshal(
				[]byte(tt.data),
				&fields,
			); err != nil {
				t.Fatalf("cannot decode test data: %v", err)
			}

			err := validateFieldNames(fields, knownFields)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("expected error: %q", tt.wantError)
			}

			if err.Error() != tt.wantError {
				t.Errorf("expected error %q, got %q",
					tt.wantError, err.Error())
			}
		})
	}
}

func TestValidateRawRequest(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		{"Empty_object",
			`{}`, ""},

		{"Canonical_fields",
			`{"model":"test","tools":[],"tool_choice":"required","stream":false}`,
			""},

		{"Unknown_fields",
			`{"temperature":0,"max_tokens":256}`, ""},

		{"Canonical_and_unknown",
			`{"model":"test","temperature":0}`, ""},

		{"Invalid_model",
			`{"Model":"test"}`,
			"invalid request field:"},

		{"Invalid_tools",
			`{"Tools":[]}`,
			"invalid request field:"},

		{"Invalid_tool_choice",
			`{"Tool_Choice":"required"}`,
			"invalid request field:"},

		{"Invalid_stream",
			`{"Stream":false}`,
			"invalid request field:"},

		{"Conflicting_tool_choice",
			`{"tool_choice":"none","Tool_Choice":"required"}`,
			"invalid request field:"},

		{"Conflicting_stream",
			`{"stream":true,"Stream":false}`,
			"invalid request field:"},

		{"Unicode_case_variant",
			`{"\u017ftream":true}`,
			"invalid request field:"},

		{"Escaped_canonical_field",
			`{"\u0073tream":true}`, ""},

		{"Null",
			`null`,
			"request must be a JSON object"},

		{"Array",
			`[]`,
			"invalid request object:"},

		{"String",
			`"request"`,
			"invalid request object:"},

		{"Numeric",
			`42`,
			"invalid request object:"},

		{"Boolean",
			`true`,
			"invalid request object:"},

		{"Malformed_JSON",
			`{"model":"test"`,
			"invalid request object:"},

		{"Trailing_JSON",
			`{} {}`,
			"invalid request object:"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawRequest(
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

func TestValidateRequestFieldTypes(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Optional fields
		{"Empty_object",
			`{}`, ""},

		{"Unknown_field",
			`{"custom_field":null}`, ""},

		{"All_valid_fields",
			`{"model":"test","stream":false,"tools":[],"tool_choice":"required"}`,
			""},

		// Model
		{"Model_string",
			`{"model":"test"}`, ""},

		{"Model_empty_string",
			`{"model":""}`, ""},

		{"Model_null",
			`{"model":null}`,
			`invalid request field "model":`},

		{"Model_number",
			`{"model":123}`,
			`invalid request field "model":`},

		{"Model_object",
			`{"model":{}}`,
			`invalid request field "model":`},

		// Stream
		{"Stream_true",
			`{"stream":true}`, ""},

		{"Stream_false",
			`{"stream":false}`, ""},

		{"Stream_null",
			`{"stream":null}`,
			`invalid request field "stream":`},

		{"Stream_string",
			`{"stream":"false"}`,
			`invalid request field "stream":`},

		{"Stream_number",
			`{"stream":0}`,
			`invalid request field "stream":`},

		// Tools
		{"Tools_empty_array",
			`{"tools":[]}`, ""},

		{"Tools_nonempty_array",
			`{"tools":[{}]}`, ""},

		{"Tools_null",
			`{"tools":null}`,
			`invalid request field "tools":`},

		{"Tools_object",
			`{"tools":{}}`,
			`invalid request field "tools":`},

		{"Tools_string",
			`{"tools":"bash"}`,
			`invalid request field "tools":`},

		// Tool choice
		{"Tool_choice_string",
			`{"tool_choice":"required"}`, ""},

		{"Tool_choice_object",
			`{"tool_choice":{"type":"function","function":{"name":"bash"}}}`,
			""},

		{"Tool_choice_empty_object",
			`{"tool_choice":{}}`, ""},

		{"Tool_choice_unknown_policy",
			`{"tool_choice":"unsupported"}`, ""},

		{"Tool_choice_null",
			`{"tool_choice":null}`,
			`request field "tool_choice" must be a string or object`},

		{"Tool_choice_array",
			`{"tool_choice":[]}`,
			`request field "tool_choice" must be a string or object`},

		{"Tool_choice_number",
			`{"tool_choice":123}`,
			`request field "tool_choice" must be a string or object`},

		{"Tool_choice_boolean",
			`{"tool_choice":true}`,
			`request field "tool_choice" must be a string or object`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var fields map[string]json.RawMessage

			if err := json.Unmarshal(
				[]byte(tt.data),
				&fields,
			); err != nil {
				t.Fatalf("cannot decode test data: %v", err)
			}

			err := validateRequestFieldTypes(fields)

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

func TestValidateRawRequestFieldTypes(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		{
			"Empty_request",
			`{}`,
			"",
		},
		{
			"Valid_request",
			`{"model":"test","stream":false,"tools":[],"tool_choice":"required"}`,
			"",
		},
		{
			"Null_model",
			`{"model":null}`,
			`invalid request field "model":`,
		},
		{
			"Null_stream",
			`{"stream":null}`,
			`invalid request field "stream":`,
		},
		{
			"Null_tools",
			`{"tools":null}`,
			`invalid request field "tools":`,
		},
		{
			"Null_tool_choice",
			`{"tool_choice":null}`,
			`request field "tool_choice" must be a string or object`,
		},
		{
			"Invalid_stream_type",
			`{"stream":"false"}`,
			`invalid request field "stream":`,
		},
		{
			"Invalid_tools_type",
			`{"tools":{}}`,
			`invalid request field "tools":`,
		},
		{
			"Invalid_tool_choice_type",
			`{"tool_choice":123}`,
			`request field "tool_choice" must be a string or object`,
		},
		{
			"Invalid_name_and_type",
			`{"Stream":null}`,
			`invalid request field:`,
		},
		{
			"Field_name_validation_priority",
			`{"Stream":false,"model":null}`,
			`invalid request field:`,
		},
		{
			"Unknown_null_field",
			`{"custom_field":null}`,
			"",
		},
		{
			"Named_tool_choice",
			`{"tool_choice":{"type":"function","function":{"name":"bash"}}}`,
			"",
		},
		{
			"Nested_tool_not_validated_yet",
			`{"tools":[{}]}`,
			"",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawRequest(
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

func TestValidateRawTool(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid structures
		{"Valid_tool",
			`{"type":"function","function":{"name":"bash"}}`,
			""},

		{"Empty_function_object",
			`{"type":"function","function":{}}`,
			""},

		{"Unknown_tool_type",
			`{"type":"custom","function":{}}`,
			""},

		{"Empty_tool_type",
			`{"type":"","function":{}}`,
			""},

		{"Unknown_field",
			`{"type":"function","function":{},"custom":null}`,
			""},

		// Mandatory fields
		{"Missing_type",
			`{"function":{}}`,
			`missing mandatory tool field: "type"`},

		{"Missing_function",
			`{"type":"function"}`,
			`missing mandatory tool field: "function"`},

		{"Empty_object",
			`{}`,
			`missing mandatory tool field: "type"`},

		// Canonical field names
		{"Invalid_type_name",
			`{"Type":"function","function":{}}`,
			"invalid tool field:"},

		{"Invalid_function_name",
			`{"type":"function","Function":{}}`,
			"invalid tool field:"},

		{"Conflicting_type",
			`{"type":"function","Type":"custom","function":{}}`,
			"invalid tool field:"},

		{"Conflicting_function",
			`{"type":"function","function":{},"Function":{}}`,
			"invalid tool field:"},

		// Type field
		{"Null_type",
			`{"type":null,"function":{}}`,
			"invalid tool type:"},

		{"Numeric_type",
			`{"type":123,"function":{}}`,
			"invalid tool type:"},

		{"Object_type",
			`{"type":{},"function":{}}`,
			"invalid tool type:"},

		// Function field
		{"Null_function",
			`{"type":"function","function":null}`,
			"invalid tool function:"},

		{"String_function",
			`{"type":"function","function":"bash"}`,
			"invalid tool function:"},

		{"Array_function",
			`{"type":"function","function":[]}`,
			"invalid tool function:"},

		{"Boolean_function",
			`{"type":"function","function":true}`,
			"invalid tool function:"},

		// Invalid root structures
		{"Null_tool",
			`null`,
			"tool must be a JSON object"},

		{"Array_tool",
			`[]`,
			"invalid tool object:"},

		{"String_tool",
			`"bash"`,
			"invalid tool object:"},

		{"Numeric_tool",
			`123`,
			"invalid tool object:"},

		{"Boolean_tool",
			`true`,
			"invalid tool object:"},

		{"Malformed_JSON",
			`{"type":"function"`,
			"invalid tool object:"},

		{"Trailing_JSON",
			`{"type":"function","function":{}} {}`,
			"invalid tool object:"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawTool(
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

func TestValidateToolType(t *testing.T) {
	tests := []struct {
		name      string
		toolType  string
		wantError string
	}{
		{"Supported_function",
			"function", ""},

		{"Unsupported_custom",
			"custom", `unsupported tool type: "custom"`},

		{"Unsupported_unknown",
			"unknown", `unsupported tool type: "unknown"`},

		{"Empty_type",
			"", `unsupported tool type: ""`},

		{"Uppercase_function",
			"FUNCTION", `unsupported tool type: "FUNCTION"`},

		{"Mixed_case_function",
			"Function", `unsupported tool type: "Function"`},

		{"Leading_space",
			" function", `unsupported tool type: " function"`},

		{"Trailing_space",
			"function ", `unsupported tool type: "function "`},

		{"Whitespace_only",
			" ", `unsupported tool type: " "`},

		{"Trailing_newline",
			"function\n", `unsupported tool type: "function\n"`},

		{"Trailing_tab",
			"function\t", `unsupported tool type: "function\t"`},

		{"Plural_function",
			"functions", `unsupported tool type: "functions"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateToolType(tt.toolType)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("expected error: %q", tt.wantError)
			}

			if err.Error() != tt.wantError {
				t.Errorf("expected error %q, got %q",
					tt.wantError, err.Error())
			}
		})
	}
}