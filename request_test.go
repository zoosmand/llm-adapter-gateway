package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type trackedRequestBody struct {
	reader     io.Reader
	readCalls  int
	closeCalls int
}

func (b *trackedRequestBody) Read(
	p []byte,
) (int, error) {
	b.readCalls++

	return b.reader.Read(p)
}

func (b *trackedRequestBody) Close() error {
	b.closeCalls++

	return nil
}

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
						Value(requestContextKey).(*ChatCompletionRequest)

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
		{"Invalid_nested_tool",
			`{"tools":[{}]}`,
			`invalid request tools: invalid tool [0]: missing mandatory tool field: "type"`},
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
			`{"type":"function","function":{"name":"bash","parameters":{}}}`,
			""},

		{"Empty_function_object",
			`{"type":"function","function":{}}`,
			`invalid nested tool function: missing mandatory tool function field: "name"`},

		{"Unknown_tool_type",
			`{"type":"custom","function":{}}`,
			`unsupported tool type: "custom"`},

		{"Empty_tool_type",
			`{"type":"","function":{}}`,
			`unsupported tool type: ""`},

		{"Unknown_field",
			`{"type":"function","function":{"name":"bash","parameters":{}},"custom":null}`,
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

func TestValidateRawToolSemantics(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Supported tool types
		{"Supported_function",
			`{"type":"function","function":{"name":"bash","parameters":{}}}`,
			""},

		{"Escaped_function_type",
			`{"type":"\u0066unction","function":{"name":"bash","parameters":{}}}`,
			""},

		// Unsupported tool types
		{"Uppercase_type",
			`{"type":"FUNCTION","function":{}}`,
			`unsupported tool type: "FUNCTION"`},

		{"Mixed_case_type",
			`{"type":"Function","function":{}}`,
			`unsupported tool type: "Function"`},

		{"Leading_space",
			`{"type":" function","function":{}}`,
			`unsupported tool type: " function"`},

		{"Trailing_space",
			`{"type":"function ","function":{}}`,
			`unsupported tool type: "function "`},

		{"Trailing_newline",
			`{"type":"function\n","function":{}}`,
			`unsupported tool type: "function\n"`},

		// Validation priority
		{"Canonical_name_priority",
			`{"type":"custom","Function":{}}`,
			"invalid tool field:"},

		{"Mandatory_field_priority",
			`{"type":"custom"}`,
			`missing mandatory tool field: "function"`},

		{"Structural_validation_priority",
			`{"type":"custom","function":null}`,
			"invalid tool function:"},

		{"Type_validation_priority",
			`{"type":123,"function":null}`,
			"invalid tool type:"},

		// Current validation boundary
		{"Unknown_field_preserved",
			`{"type":"function","function":{"name":"bash","parameters":{}},"custom":null}`,
			""},

		{"Invalid_nested_function",
			`{"type":"function","function":{"name":null}}`,
			`invalid nested tool function: missing mandatory tool function field: "parameters"`},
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

func TestValidateRawToolFunction(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid structures
		{"Valid_minimal_function",
			`{"name":"bash","parameters":{}}`,
			""},

		{"Valid_complete_function",
			`{"name":"bash","description":"Execute command","parameters":{"type":"object"}}`,
			""},

		{"Empty_name",
			`{"name":"","parameters":{}}`,
			"empty tool function name"},

		{"Empty_description",
			`{"name":"bash","description":"","parameters":{}}`,
			""},

		{"Unknown_field",
			`{"name":"bash","parameters":{},"custom":null}`,
			""},

		{"Escaped_field_name",
			`{"\u006eame":"bash","parameters":{}}`,
			""},

		// Mandatory fields
		{"Missing_name",
			`{"parameters":{}}`,
			`missing mandatory tool function field: "name"`},

		{"Missing_parameters",
			`{"name":"bash"}`,
			`missing mandatory tool function field: "parameters"`},

		{"Empty_object",
			`{}`,
			`missing mandatory tool function field: "name"`},

		// Canonical field names
		{"Invalid_name_field",
			`{"Name":"bash","parameters":{}}`,
			"invalid tool function field:"},

		{"Invalid_description_field",
			`{"name":"bash","Description":"Execute","parameters":{}}`,
			"invalid tool function field:"},

		{"Invalid_parameters_field",
			`{"name":"bash","Parameters":{}}`,
			"invalid tool function field:"},

		{"Conflicting_name",
			`{"name":"bash","Name":"read","parameters":{}}`,
			"invalid tool function field:"},

		// Name type
		{"Null_name",
			`{"name":null,"parameters":{}}`,
			"invalid tool function name:"},

		{"Numeric_name",
			`{"name":123,"parameters":{}}`,
			"invalid tool function name:"},

		{"Object_name",
			`{"name":{},"parameters":{}}`,
			"invalid tool function name:"},

		// Description type
		{"Null_description",
			`{"name":"bash","description":null,"parameters":{}}`,
			"invalid tool function description:"},

		{"Numeric_description",
			`{"name":"bash","description":123,"parameters":{}}`,
			"invalid tool function description:"},

		{"Array_description",
			`{"name":"bash","description":[],"parameters":{}}`,
			"invalid tool function description:"},

		// Parameters type
		{"Null_parameters",
			`{"name":"bash","parameters":null}`,
			"invalid tool function parameters:"},

		{"Array_parameters",
			`{"name":"bash","parameters":[]}`,
			"invalid tool function parameters:"},

		{"String_parameters",
			`{"name":"bash","parameters":"object"}`,
			"invalid tool function parameters:"},

		{"Boolean_parameters",
			`{"name":"bash","parameters":true}`,
			"invalid tool function parameters:"},

		// Invalid root structures
		{"Null_function",
			`null`,
			"tool function must be a JSON object"},

		{"Array_function",
			`[]`,
			"invalid tool function object:"},

		{"String_function",
			`"bash"`,
			"invalid tool function object:"},

		{"Numeric_function",
			`123`,
			"invalid tool function object:"},

		{"Boolean_function",
			`true`,
			"invalid tool function object:"},

		{"Malformed_JSON",
			`{"name":"bash"`,
			"invalid tool function object:"},

		{"Trailing_JSON",
			`{"name":"bash","parameters":{}} {}`,
			"invalid tool function object:"},

		// Current validation boundary
		{"Schema_contents_not_validated_yet",
			`{"name":"bash","parameters":{"type":null}}`,
			""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawToolFunction(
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

func TestValidateToolFunctionName(t *testing.T) {
	tests := []struct {
		name      string
		value     string
		wantError string
	}{
		// Valid names
		{"Simple_name", "bash", ""},
		{"Lowercase_letters", "abcdefghijklmnopqrstuvwxyz", ""},
		{"Uppercase_letters", "ABCDEFGHIJKLMNOPQRSTUVWXYZ", ""},
		{"Digits", "0123456789", ""},
		{"Underscore", "read_file", ""},
		{"Hyphen", "read-file", ""},
		{"Mixed_characters", "Read_File-123", ""},
		{"Leading_digit", "1bash", ""},
		{"Leading_underscore", "_bash", ""},
		{"Leading_hyphen", "-bash", ""},

		// Length boundaries
		{"Minimum_length", "a", ""},
		{"Maximum_minus_one", strings.Repeat("a", 63), ""},
		{"Maximum_length", strings.Repeat("a", 64), ""},

		{"Empty_name", "",
			"empty tool function name"},

		{"Maximum_plus_one", strings.Repeat("a", 65),
			"tool function name exceeds maximum length: 64"},

		// Whitespace
		{"Leading_space", " bash",
			"invalid character in tool function name:"},

		{"Trailing_space", "bash ",
			"invalid character in tool function name:"},

		{"Internal_space", "read file",
			"invalid character in tool function name:"},

		{"Whitespace_only", " ",
			"invalid character in tool function name:"},

		{"Newline", "bash\n",
			"invalid character in tool function name:"},

		{"Tab", "bash\t",
			"invalid character in tool function name:"},

		// Invalid punctuation
		{"Dot", "read.file",
			"invalid character in tool function name:"},

		{"Slash", "read/file",
			"invalid character in tool function name:"},

		{"Backslash", `read\file`,
			"invalid character in tool function name:"},

		{"Colon", "tool:bash",
			"invalid character in tool function name:"},

		{"At_sign", "tool@bash",
			"invalid character in tool function name:"},

		// Unicode and control characters
		{"Greek_letters", "δοκιμή",
			"invalid character in tool function name:"},

		{"Cyrillic_letters", "тест",
			"invalid character in tool function name:"},

		{"Mixed_ASCII_Unicode", "bashα",
			"invalid character in tool function name:"},

		{"Emoji", "bash🚀",
			"invalid character in tool function name:"},

		{"Null_character", "bash\x00",
			"invalid character in tool function name:"},

		{"Invalid_UTF8", "bash\xff",
			"invalid character in tool function name:"},

		// Validation priority
		{"Length_validation_priority",
			strings.Repeat("a", 64) + "!",
			"tool function name exceeds maximum length: 64"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateToolFunctionName(tt.value)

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

func TestValidateRawToolFunctionSemantics(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid function names
		{"Valid_function_name",
			`{"name":"bash","parameters":{}}`,
			""},

		{"Mixed_case_name",
			`{"name":"Read_File-123","parameters":{}}`,
			""},

		{"Escaped_valid_name",
			`{"name":"\u0062ash","parameters":{}}`,
			""},

		{"Maximum_length",
			`{"name":"` + strings.Repeat("a", 64) + `","parameters":{}}`,
			""},

		// Invalid function names
		{"Empty_name",
			`{"name":"","parameters":{}}`,
			"empty tool function name"},

		{"Excessive_length",
			`{"name":"` + strings.Repeat("a", 65) + `","parameters":{}}`,
			"tool function name exceeds maximum length: 64"},

		{"Leading_space",
			`{"name":" bash","parameters":{}}`,
			"invalid character in tool function name:"},

		{"Trailing_space",
			`{"name":"bash ","parameters":{}}`,
			"invalid character in tool function name:"},

		{"Invalid_punctuation",
			`{"name":"read.file","parameters":{}}`,
			"invalid character in tool function name:"},

		{"Unicode_name",
			`{"name":"δοκιμή","parameters":{}}`,
			"invalid character in tool function name:"},

		{"Escaped_space",
			`{"name":"read\u0020file","parameters":{}}`,
			"invalid character in tool function name:"},

		{"Escaped_null_character",
			`{"name":"bash\u0000","parameters":{}}`,
			"invalid character in tool function name:"},

		{"Escaped_newline",
			`{"name":"bash\n","parameters":{}}`,
			"invalid character in tool function name:"},

		// Validation priority
		{"Canonical_name_priority",
			`{"name":"","Description":"Execute","parameters":{}}`,
			"invalid tool function field:"},

		{"Mandatory_field_priority",
			`{"name":""}`,
			`missing mandatory tool function field: "parameters"`},

		{"Name_type_priority",
			`{"name":null,"parameters":null}`,
			"invalid tool function name:"},

		{"Description_type_priority",
			`{"name":"","description":null,"parameters":{}}`,
			"invalid tool function description:"},

		{"Parameters_type_priority",
			`{"name":"","parameters":null}`,
			"invalid tool function parameters:"},

		// Current validation boundaries
		{"Unknown_field_accepted",
			`{"name":"bash","parameters":{},"custom":null}`,
			""},

		{"Schema_contents_not_validated_yet",
			`{"name":"bash","parameters":{"type":null}}`,
			""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawToolFunction(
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

func TestValidateRawToolNestedFunction(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid nested definitions
		{"Valid_minimal_tool",
			`{"type":"function","function":{"name":"bash","parameters":{}}}`,
			""},

		{"Valid_complete_tool",
			`{"type":"function","function":{"name":"bash","description":"Execute command","parameters":{"type":"object"}}}`,
			""},

		{"Escaped_type_and_name",
			`{"type":"\u0066unction","function":{"name":"\u0062ash","parameters":{}}}`,
			""},

		{"Unknown_fields_at_both_levels",
			`{"type":"function","custom":null,"function":{"name":"bash","parameters":{},"custom":123}}`,
			""},

		// Nested structural validation
		{"Missing_nested_name",
			`{"type":"function","function":{"parameters":{}}}`,
			`invalid nested tool function: missing mandatory tool function field: "name"`},

		{"Missing_nested_parameters",
			`{"type":"function","function":{"name":"bash"}}`,
			`invalid nested tool function: missing mandatory tool function field: "parameters"`},

		{"Invalid_nested_field_name",
			`{"type":"function","function":{"Name":"bash","parameters":{}}}`,
			"invalid nested tool function: invalid tool function field:"},

		{"Null_nested_name",
			`{"type":"function","function":{"name":null,"parameters":{}}}`,
			"invalid nested tool function: invalid tool function name:"},

		{"Null_nested_description",
			`{"type":"function","function":{"name":"bash","description":null,"parameters":{}}}`,
			"invalid nested tool function: invalid tool function description:"},

		{"Invalid_nested_parameters",
			`{"type":"function","function":{"name":"bash","parameters":[]}}`,
			"invalid nested tool function: invalid tool function parameters:"},

		// Nested semantic validation
		{"Empty_nested_name",
			`{"type":"function","function":{"name":"","parameters":{}}}`,
			"invalid nested tool function: empty tool function name"},

		{"Invalid_nested_name_character",
			`{"type":"function","function":{"name":"read.file","parameters":{}}}`,
			"invalid nested tool function: invalid character in tool function name:"},

		{"Excessive_nested_name_length",
			`{"type":"function","function":{"name":"` + strings.Repeat("a", 65) + `","parameters":{}}}`,
			"invalid nested tool function: tool function name exceeds maximum length: 64"},

		{"Unicode_nested_name",
			`{"type":"function","function":{"name":"δοκιμή","parameters":{}}}`,
			"invalid nested tool function: invalid character in tool function name:"},

		// Parent validation priority
		{"Parent_field_name_priority",
			`{"Type":"function","function":{}}`,
			"invalid tool field:"},

		{"Parent_field_type_priority",
			`{"type":123,"function":{}}`,
			"invalid tool type:"},

		{"Parent_semantic_priority",
			`{"type":"custom","function":{}}`,
			`unsupported tool type: "custom"`},

		// Nested validation priority
		{"Nested_structure_priority",
			`{"type":"function","function":{"name":"","parameters":null}}`,
			"invalid nested tool function: invalid tool function parameters:"},

		// Current validation boundary
		{"Schema_contents_not_validated_yet",
			`{"type":"function","function":{"name":"bash","parameters":{"type":null}}}`,
			""},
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
				t.Errorf(
					"expected error prefix %q, got %q",
					tt.wantError,
					err.Error(),
				)
			}
		})
	}
}

func TestValidateRawTools(t *testing.T) {
	const validTool = `{"type":"function","function":{"name":"bash","parameters":{}}}`
	const secondTool = `{"type":"function","function":{"name":"read","parameters":{}}}`
	const invalidTool = `{"type":"function","function":{"name":"","parameters":{}}}`

	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid arrays
		{"Empty_array",
			`[]`,
			""},

		{"Single_tool",
			`[` + validTool + `]`,
			""},

		{"Multiple_tools",
			`[` + validTool + `,` + secondTool + `]`,
			""},

		{"Array_with_whitespace",
			`  [ ` + validTool + ` ]  `,
			""},

		// Invalid array structure
		{"Null_array",
			`null`,
			"tools must be a JSON array"},

		{"Object_instead_of_array",
			`{}`,
			"invalid tools array:"},

		{"String_instead_of_array",
			`"tools"`,
			"invalid tools array:"},

		{"Numeric_value",
			`123`,
			"invalid tools array:"},

		{"Boolean_value",
			`true`,
			"invalid tools array:"},

		{"Malformed_JSON",
			`[`,
			"invalid tools array:"},

		{"Trailing_JSON",
			`[] {}`,
			"invalid tools array:"},

		{"Empty_input",
			``,
			"invalid tools array:"},

		// Invalid array elements
		{"Null_element",
			`[null]`,
			"invalid tool [0]: tool must be a JSON object"},

		{"Empty_object_element",
			`[{}]`,
			`invalid tool [0]: missing mandatory tool field: "type"`},

		{"String_element",
			`["bash"]`,
			"invalid tool [0]: invalid tool object:"},

		{"Numeric_element",
			`[123]`,
			"invalid tool [0]: invalid tool object:"},

		{"Boolean_element",
			`[true]`,
			"invalid tool [0]: invalid tool object:"},

		{"Nested_array_element",
			`[[]]`,
			"invalid tool [0]: invalid tool object:"},

		// Element indexing
		{"Invalid_first_tool",
			`[` + invalidTool + `,` + validTool + `]`,
			"invalid tool [0]: invalid nested tool function: empty tool function name"},

		{"Invalid_second_tool",
			`[` + validTool + `,` + invalidTool + `]`,
			"invalid tool [1]: invalid nested tool function: empty tool function name"},

		{"Invalid_third_tool",
			`[` + validTool + `,` + secondTool + `,` + invalidTool + `]`,
			"invalid tool [2]: invalid nested tool function: empty tool function name"},

		// First-error priority
		{"Multiple_invalid_tools",
			`[` + validTool + `,` + invalidTool + `,null]`,
			"invalid tool [1]: invalid nested tool function: empty tool function name"},

		// Current validation boundaries
		{"Duplicate_names",
			`[` + validTool + `,` + validTool + `]`,
			`duplicate tool function name "bash" at indices 0 and 1`},

		{"Case_sensitive_names",
			`[` + validTool + `,{"type":"function","function":{"name":"Bash","parameters":{}}}]`,
			""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawTools(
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

func TestValidateRawToolsDuplicateNames(t *testing.T) {
	const bashTool = `{"type":"function","function":{"name":"bash","parameters":{}}}`
	const readTool = `{"type":"function","function":{"name":"read","parameters":{}}}`
	const writeTool = `{"type":"function","function":{"name":"write","parameters":{}}}`

	const escapedBash = `{"type":"function","function":{"name":"\u0062ash","parameters":{}}}`
	const uppercaseBash = `{"type":"function","function":{"name":"Bash","parameters":{}}}`
	const invalidBash = `{"type":"function","function":{"name":"bash","parameters":null}}`

	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid collections
		{"Empty_array",
			`[]`,
			""},

		{"Single_tool",
			`[` + bashTool + `]`,
			""},

		{"Unique_names",
			`[` + bashTool + `,` + readTool + `,` + writeTool + `]`,
			""},

		{"Case_sensitive_names",
			`[` + bashTool + `,` + uppercaseBash + `]`,
			""},

		{"Unique_escaped_name",
			`[` + escapedBash + `,` + readTool + `]`,
			""},

		// Duplicate names
		{"Adjacent_duplicates",
			`[` + bashTool + `,` + bashTool + `]`,
			`duplicate tool function name "bash" at indices 0 and 1`},

		{"Non_adjacent_duplicates",
			`[` + bashTool + `,` + readTool + `,` + bashTool + `]`,
			`duplicate tool function name "bash" at indices 0 and 2`},

		{"Duplicate_after_first_element",
			`[` + bashTool + `,` + readTool + `,` + readTool + `]`,
			`duplicate tool function name "read" at indices 1 and 2`},

		{"Repeated_three_times",
			`[` + bashTool + `,` + bashTool + `,` + bashTool + `]`,
			`duplicate tool function name "bash" at indices 0 and 1`},

		{"Multiple_duplicate_pairs",
			`[` + bashTool + `,` + readTool + `,` + readTool + `,` + bashTool + `]`,
			`duplicate tool function name "read" at indices 1 and 2`},

		// Decoded name equivalence
		{"Escaped_duplicate",
			`[` + bashTool + `,` + escapedBash + `]`,
			`duplicate tool function name "bash" at indices 0 and 1`},

		{"Escaped_first_occurrence",
			`[` + escapedBash + `,` + bashTool + `]`,
			`duplicate tool function name "bash" at indices 0 and 1`},

		{"Both_names_escaped",
			`[` + escapedBash + `,` + escapedBash + `]`,
			`duplicate tool function name "bash" at indices 0 and 1`},

		// Same name, different definitions
		{"Different_descriptions",
			`[` + bashTool + `,{"type":"function","function":{"name":"bash","description":"Alternative implementation","parameters":{}}}]`,
			`duplicate tool function name "bash" at indices 0 and 1`},

		{"Different_parameter_schemas",
			`[` + bashTool + `,{"type":"function","function":{"name":"bash","parameters":{"type":"object"}}}]`,
			`duplicate tool function name "bash" at indices 0 and 1`},

		// Validation priority
		{"Invalid_current_tool_before_duplicate_check",
			`[` + bashTool + `,` + invalidBash + `]`,
			"invalid tool [1]: invalid nested tool function: invalid tool function parameters:"},

		{"Earlier_invalid_tool_before_later_duplicate",
			`[` + bashTool + `,null,` + bashTool + `]`,
			"invalid tool [1]: tool must be a JSON object"},

		{"Earlier_duplicate_before_later_invalid_tool",
			`[` + bashTool + `,` + bashTool + `,null]`,
			`duplicate tool function name "bash" at indices 0 and 1`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRawTools(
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

func TestValidateRawRequestTools(t *testing.T) {
	const bashTool = `{"type":"function","function":{"name":"bash","parameters":{}}}`
	const readTool = `{"type":"function","function":{"name":"read","parameters":{}}}`

	tests := []struct {
		name      string
		data      string
		wantError string
	}{
		// Valid requests
		{"Tools_absent",
			`{"model":"qwen","stream":false}`,
			""},

		{"Empty_tools",
			`{"tools":[]}`,
			""},

		{"Single_tool",
			`{"tools":[` + bashTool + `]}`,
			""},

		{"Multiple_tools",
			`{"tools":[` + bashTool + `,` + readTool + `]}`,
			""},

		{"Complete_request",
			`{"model":"qwen","stream":false,"tool_choice":"auto","tools":[` + bashTool + `]}`,
			""},

		{"Unknown_request_field",
			`{"tools":[` + bashTool + `],"custom":null}`,
			""},

		{"Escaped_tools_field",
			`{"\u0074ools":[` + bashTool + `]}`,
			""},

		// Invalid tools field
		{"Null_tools",
			`{"tools":null}`,
			`invalid request field "tools":`},

		{"Object_instead_of_tools_array",
			`{"tools":{}}`,
			`invalid request field "tools":`},

		{"Noncanonical_tools_field",
			`{"Tools":[` + bashTool + `]}`,
			"invalid request field:"},

		// Invalid individual tools
		{"Null_tool",
			`{"tools":[null]}`,
			"invalid request tools: invalid tool [0]: tool must be a JSON object"},

		{"Empty_tool",
			`{"tools":[{}]}`,
			`invalid request tools: invalid tool [0]: missing mandatory tool field: "type"`},

		{"Unsupported_tool_type",
			`{"tools":[{"type":"custom","function":{}}]}`,
			`invalid request tools: invalid tool [0]: unsupported tool type: "custom"`},

		// Invalid nested function definitions
		{"Missing_function_name",
			`{"tools":[{"type":"function","function":{"parameters":{}}}]}`,
			`invalid request tools: invalid tool [0]: invalid nested tool function: missing mandatory tool function field: "name"`},

		{"Invalid_function_name",
			`{"tools":[{"type":"function","function":{"name":"read.file","parameters":{}}}]}`,
			"invalid request tools: invalid tool [0]: invalid nested tool function: invalid character in tool function name:"},

		{"Invalid_second_tool",
			`{"tools":[` + bashTool + `,null]}`,
			"invalid request tools: invalid tool [1]: tool must be a JSON object"},

		// Collection-level uniqueness
		{"Duplicate_tool_names",
			`{"tools":[` + bashTool + `,` + bashTool + `]}`,
			`invalid request tools: duplicate tool function name "bash" at indices 0 and 1`},

		{"Escaped_duplicate_name",
			`{"tools":[` + bashTool + `,{"type":"function","function":{"name":"\u0062ash","parameters":{}}}]}`,
			`invalid request tools: duplicate tool function name "bash" at indices 0 and 1`},

		{"Case_sensitive_names",
			`{"tools":[` + bashTool + `,{"type":"function","function":{"name":"Bash","parameters":{}}}]}`,
			""},

		// Validation priority
		{"Root_field_name_priority",
			`{"Stream":false,"tools":[null]}`,
			"invalid request field:"},

		{"Root_field_type_priority",
			`{"stream":"false","tools":[null]}`,
			`invalid request field "stream":`},

		{"Tool_choice_type_priority",
			`{"tool_choice":123,"tools":[null]}`,
			`request field "tool_choice" must be a string or object`},

		// Current validation boundaries
		{"Schema_contents_not_validated_yet",
			`{"tools":[{"type":"function","function":{"name":"bash","parameters":{"type":null}}}]}`,
			""},

		{"Tool_choice_semantics_not_validated_here",
			`{"tool_choice":"unsupported","tools":[` + bashTool + `]}`,
			""},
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
				t.Errorf(
					"expected error prefix %q, got %q",
					tt.wantError,
					err.Error(),
				)
			}
		})
	}
}

func TestInspectRequestRawValidation(t *testing.T) {
	const bashTool = `{"type":"function","function":{"name":"bash","parameters":{}}}`
	const readTool = `{"type":"function","function":{"name":"read","parameters":{}}}`

	tests := []struct {
		name        string
		body        string
		wantContext bool
	}{
		// Valid requests
		{"Empty_request",
			`{}`,
			true},

		{"Valid_request",
			`{"model":"qwen","stream":false}`,
			true},

		{"Empty_tools",
			`{"tools":[]}`,
			true},

		{"Single_tool",
			`{"tools":[` + bashTool + `]}`,
			true},

		{"Multiple_tools",
			`{"tools":[` + bashTool + `,` + readTool + `]}`,
			true},

		{"Complete_request",
			`{"model":"qwen","stream":false,"tool_choice":"auto","tools":[` + bashTool + `]}`,
			true},

		{"Unknown_metadata",
			`{"model":"qwen","custom":null,"tools":[` + bashTool + `]}`,
			true},

		{"Original_whitespace",
			" \n\t" + `{"tools":[` + bashTool + `]}` + "\n ",
			true},

		// Invalid root field names
		{"Noncanonical_stream",
			`{"Stream":false}`,
			false},

		{"Noncanonical_tools",
			`{"Tools":[]}`,
			false},

		{"Conflicting_field_names",
			`{"stream":false,"Stream":true}`,
			false},

		// Invalid root field types
		{"Null_model",
			`{"model":null}`,
			false},

		{"Null_stream",
			`{"stream":null}`,
			false},

		{"Null_tools",
			`{"tools":null}`,
			false},

		{"Null_tool_choice",
			`{"tool_choice":null}`,
			false},

		{"Invalid_stream_type",
			`{"stream":"false"}`,
			false},

		{"Invalid_tools_type",
			`{"tools":{}}`,
			false},

		// Invalid nested tool definitions
		{"Null_tool",
			`{"tools":[null]}`,
			false},

		{"Empty_tool",
			`{"tools":[{}]}`,
			false},

		{"Unsupported_tool_type",
			`{"tools":[{"type":"custom","function":{}}]}`,
			false},

		{"Invalid_function_name",
			`{"tools":[{"type":"function","function":{"name":"read.file","parameters":{}}}]}`,
			false},

		{"Invalid_second_tool",
			`{"tools":[` + bashTool + `,null]}`,
			false},

		// Collection-level uniqueness
		{"Duplicate_tool_names",
			`{"tools":[` + bashTool + `,` + bashTool + `]}`,
			false},

		{"Escaped_duplicate_name",
			`{"tools":[` + bashTool + `,{"type":"function","function":{"name":"\u0062ash","parameters":{}}}]}`,
			false},

		{"Case_sensitive_names",
			`{"tools":[` + bashTool + `,{"type":"function","function":{"name":"Bash","parameters":{}}}]}`,
			true},

		// JSON integrity
		{"Duplicate_JSON_keys",
			`{"stream":false,"stream":true}`,
			false},

		{"Malformed_JSON",
			`{"tools":[`,
			false},

		// Current validation boundaries
		{"Unsupported_tool_choice",
			`{"tool_choice":"unsupported","tools":[` + bashTool + `]}`,
			true},

		{"Invalid_schema_contents",
			`{"tools":[{"type":"function","function":{"name":"bash","parameters":{"type":null}}}]}`,
			true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0

			next := http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					calls++

					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Fatalf(
							"cannot read forwarded body: %v",
							err,
						)
					}

					if string(body) != tt.body {
						t.Errorf(
							"request body changed: expected %q, got %q",
							tt.body,
							string(body),
						)
					}

					completion, exists := r.Context().
						Value(requestContextKey).(*ChatCompletionRequest)

					if exists != tt.wantContext {
						t.Errorf(
							"expected context presence %t, got %t",
							tt.wantContext,
							exists,
						)
					}

					if exists && completion == nil {
						t.Error("unexpected nil request context")
					}

					w.WriteHeader(http.StatusOK)
				},
			)

			handler := inspectRequest(next)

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

			handler.ServeHTTP(recorder, request)

			if calls != 1 {
				t.Errorf(
					"expected next handler to be called once, got %d",
					calls,
				)
			}

			if recorder.Code != http.StatusOK {
				t.Errorf(
					"expected HTTP status %d, got %d",
					http.StatusOK,
					recorder.Code,
				)
			}
		})
	}
}

func TestInspectRequestOriginalCacheControl(
	t *testing.T,
) {
	tests := []struct {
		name         string
		cacheControl []string
		connection   string
	}{
		{
			name: "Ordinary_prohibition",
			cacheControl: []string{
				"no-transform",
			},
		},
		{
			name: "Multiple_directives",
			cacheControl: []string{
				"private, no-transform",
			},
		},
		{
			name: "Multiple_header_values",
			cacheControl: []string{
				"max-age=60",
				"no-transform",
			},
		},
		{
			name: "Case_insensitive_directive",
			cacheControl: []string{
				"NO-TRANSFORM",
			},
		},
		{
			name: "Malformed_quoted_directive",
			cacheControl: []string{
				`extension="unterminated`,
			},
		},
		{
			name: "Connection_nominated_protection",
			cacheControl: []string{
				"no-transform",
			},
			connection: "Cache-Control",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := &trackedRequestBody{
				reader: strings.NewReader(
					gatewayTestRequestBody,
				),
			}

			request := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				body,
			)

			request.ContentLength = int64(
				len(gatewayTestRequestBody),
			)

			request.Header.Set(
				"Content-Type",
				"application/json",
			)

			for _, value := range tt.cacheControl {
				request.Header.Add(
					"Cache-Control",
					value,
				)
			}

			if tt.connection != "" {
				request.Header.Set(
					"Connection",
					tt.connection,
				)
			}

			originalHeaders := request.Header.Clone()
			originalLength := request.ContentLength

			downstreamCalls := 0

			next := http.HandlerFunc(func(
				w http.ResponseWriter,
				r *http.Request,
			) {
				downstreamCalls++

				if r != request {
					t.Error("original request was replaced")
				}

				if r.Body != body {
					t.Error("original request body was replaced")
				}

				if body.readCalls != 0 {
					t.Errorf(
						"middleware performed %d body reads",
						body.readCalls,
					)
				}

				if body.closeCalls != 0 {
					t.Errorf(
						"middleware performed %d body closes",
						body.closeCalls,
					)
				}

				if r.Context().Value(requestContextKey) != nil {
					t.Error("normalization context was attached")
				}

				if !reflect.DeepEqual(
					r.Header,
					originalHeaders,
				) {
					t.Error("request headers changed")
				}

				if r.ContentLength != originalLength {
					t.Error("request ContentLength changed")
				}

				data, err := io.ReadAll(r.Body)

				if err != nil {
					t.Fatalf(
						"cannot read forwarded body: %v",
						err,
					)
				}

				if string(data) != gatewayTestRequestBody {
					t.Error("forwarded request body changed")
				}

				if err := r.Body.Close(); err != nil {
					t.Fatalf(
						"cannot close forwarded body: %v",
						err,
					)
				}

				w.WriteHeader(http.StatusNoContent)
			})

			handler := inspectRequest(next)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			if downstreamCalls != 1 {
				t.Errorf(
					"expected one downstream invocation, got %d",
					downstreamCalls,
				)
			}

			if recorder.Code != http.StatusNoContent {
				t.Errorf(
					"unexpected status: %d",
					recorder.Code,
				)
			}

			if body.readCalls == 0 {
				t.Error("downstream handler did not read body")
			}

			if body.closeCalls != 1 {
				t.Errorf(
					"expected one downstream body close, got %d",
					body.closeCalls,
				)
			}

			if !reflect.DeepEqual(
				request.Header,
				originalHeaders,
			) {
				t.Error("original request headers changed")
			}
		})
	}
}

func TestValidateOriginalResponseProtection(
	t *testing.T,
) {
	tests := []struct {
		name         string
		nilResponse  bool
		header       http.Header
		trailer      http.Header
		uncompressed bool
		wantError    string
	}{
		{
			name:        "Nil_response",
			nilResponse: true,
			wantError:   "HTTP response is nil",
		},
		{
			name: "Nil_headers",
		},
		{
			name:   "Empty_headers",
			header: http.Header{},
		},
		{
			name: "Ordinary_response",
			header: http.Header{
				"Content-Type": {"application/json"},
			},
		},
		{
			name: "Removable_and_unrelated_metadata",
			header: http.Header{
				"Etag":                {`"original"`},
				"Content-Digest":      {"sha-256=:example:"},
				"Accept-Ranges":       {"bytes"},
				"X-Upstream-Metadata": {"preserve-me"},
			},
		},
		{
			name:         "Automatically_decompressed",
			uncompressed: true,
			wantError:    "upstream response automatically decompressed",
		},
		{
			name: "Gzip_encoding",
			header: http.Header{
				"Content-Encoding": {"gzip"},
			},
			wantError: `upstream Content-Encoding="gzip"`,
		},
		{
			name: "Multiple_encodings",
			header: http.Header{
				"Content-Encoding": {"gzip", "br"},
			},
			wantError: `upstream Content-Encoding="gzip"`,
		},
		{
			name: "Empty_first_encoding",
			header: http.Header{
				"Content-Encoding": {"", "gzip"},
			},
			wantError: `upstream Content-Encoding="gzip"`,
		},
		{
			name: "Empty_encoding",
			header: http.Header{
				"Content-Encoding": {""},
			},
		},
		{
			name: "Connection_nominated_encoding",
			header: http.Header{
				"Content-Encoding": {"gzip"},
				"Connection":       {"Content-Encoding"},
			},
			wantError: `upstream Content-Encoding="gzip"`,
		},
		{
			name: "Response_no_transform",
			header: http.Header{
				"Cache-Control": {"no-transform"},
			},
			wantError: "original response Cache-Control prohibits transformation",
		},
		{
			name: "Multiple_cache_directives",
			header: http.Header{
				"Cache-Control": {"private, no-transform"},
			},
			wantError: "original response Cache-Control prohibits transformation",
		},
		{
			name: "Multiple_cache_values",
			header: http.Header{
				"Cache-Control": {"private", "no-transform"},
			},
			wantError: "original response Cache-Control prohibits transformation",
		},
		{
			name: "Malformed_cache_control",
			header: http.Header{
				"Cache-Control": {`extension="unterminated`},
			},
			wantError: "original response Cache-Control prohibits transformation",
		},
		{
			name: "Permitted_cache_directives",
			header: http.Header{
				"Cache-Control": {"private, max-age=60"},
			},
		},
		{
			name: "Connection_nominated_no_transform",
			header: http.Header{
				"Cache-Control": {"no-transform"},
				"Connection":    {"Cache-Control"},
			},
			wantError: "original response Cache-Control prohibits transformation",
		},
		{
			name: "Signature",
			header: http.Header{
				"Signature": {"sig1=:example:"},
			},
			wantError: `original response contains incompatible header "Signature"`,
		},
		{
			name: "Empty_signature",
			header: http.Header{
				"Signature": {""},
			},
			wantError: `original response contains incompatible header "Signature"`,
		},
		{
			name: "Signature_input",
			header: http.Header{
				"Signature-Input": {`sig1=("content-type")`},
			},
			wantError: `original response contains incompatible header "Signature-Input"`,
		},
		{
			name: "Content_range",
			header: http.Header{
				"Content-Range": {"bytes 0-99/100"},
			},
			wantError: `original response contains incompatible header "Content-Range"`,
		},
		{
			name: "Trailer_header",
			header: http.Header{
				"Trailer": {"Content-Digest"},
			},
			wantError: `original response contains incompatible header "Trailer"`,
		},
		{
			name: "Connection_nominated_signature",
			header: http.Header{
				"Signature":  {"sig1=:example:"},
				"Connection": {"Signature"},
			},
			wantError: `original response contains incompatible header "Signature"`,
		},
		{
			name: "Announced_trailer",
			trailer: http.Header{
				"Content-Digest": nil,
			},
			wantError: "original response contains HTTP trailers",
		},
		{
			name: "Populated_trailer",
			trailer: http.Header{
				"X-Upstream-Trailer": {"preserve-me"},
			},
			wantError: "original response contains HTTP trailers",
		},
		{
			name:         "Decompression_precedence",
			uncompressed: true,
			header: http.Header{
				"Content-Encoding": {"gzip"},
				"Cache-Control":    {"no-transform"},
				"Signature":        {"sig1=:example:"},
			},
			wantError: "upstream response automatically decompressed",
		},
		{
			name: "Cache_control_precedence",
			header: http.Header{
				"Cache-Control": {"no-transform"},
				"Signature":     {"sig1=:example:"},
				"Content-Range": {"bytes 0-99/100"},
			},
			wantError: "original response Cache-Control prohibits transformation",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var response *http.Response

			if tt.nilResponse {
				err := validateOriginalResponseProtection(
					response,
				)

				if err == nil {
					t.Fatal("expected nil response rejection")
				}

				if err.Error() != tt.wantError {
					t.Errorf(
						"want error %q, got %q",
						tt.wantError,
						err.Error(),
					)
				}

				return
			}

			const originalBody = `{"original":true}`

			body := &trackedRequestBody{
				reader: strings.NewReader(originalBody),
			}

			response = &http.Response{
				Status:        "200 OK",
				StatusCode:    http.StatusOK,
				Proto:         "HTTP/1.1",
				ProtoMajor:    1,
				ProtoMinor:    1,
				Header:        tt.header.Clone(),
				Trailer:       tt.trailer.Clone(),
				Body:          body,
				ContentLength: int64(len(originalBody)),
				Uncompressed:  tt.uncompressed,
			}

			original := *response

			originalHeaders := response.Header.Clone()
			originalTrailers := response.Trailer.Clone()

			originalTransferEncoding := slices.Clone(
				response.TransferEncoding,
			)

			err := validateOriginalResponseProtection(
				response,
			)

			if tt.wantError == "" {
				if err != nil {
					t.Errorf(
						"unexpected rejection: %v",
						err,
					)
				}
			} else {
				if err == nil {
					t.Errorf(
						"expected rejection: %q",
						tt.wantError,
					)
				} else if err.Error() != tt.wantError {
					t.Errorf(
						"want error %q, got %q",
						tt.wantError,
						err.Error(),
					)
				}
			}

			if response.Body != original.Body {
				t.Error("response body was replaced")
			}

			if body.readCalls != 0 {
				t.Errorf(
					"validator performed %d body reads",
					body.readCalls,
				)
			}

			if body.closeCalls != 0 {
				t.Errorf(
					"validator performed %d body closes",
					body.closeCalls,
				)
			}

			if !reflect.DeepEqual(
				response.Header,
				originalHeaders,
			) {
				t.Error("response headers changed")
			}

			if !reflect.DeepEqual(
				response.Trailer,
				originalTrailers,
			) {
				t.Error("response trailers changed")
			}

			if !reflect.DeepEqual(
				response.TransferEncoding,
				originalTransferEncoding,
			) {
				t.Error("response transfer encoding changed")
			}

			if response.ContentLength != original.ContentLength {
				t.Error("response ContentLength changed")
			}

			if response.StatusCode != original.StatusCode ||
				response.Status != original.Status {

				t.Error("response status changed")
			}

			if response.Proto != original.Proto ||
				response.ProtoMajor != original.ProtoMajor ||
				response.ProtoMinor != original.ProtoMinor {

				t.Error("response protocol changed")
			}

			if response.Uncompressed != original.Uncompressed {
				t.Error("response Uncompressed changed")
			}

			if response.Request != original.Request {
				t.Error("associated request changed")
			}

			data, err := io.ReadAll(response.Body)

			if err != nil {
				t.Fatal(err)
			}

			if string(data) != originalBody {
				t.Error("original response body changed")
			}

			if err := response.Body.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestInspectRequestRoutingBypass(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
	}{
		{
			name:   "GET_chat_completions",
			method: http.MethodGet,
			path:   "/v1/chat/completions",
		},
		{
			name:   "HEAD_chat_completions",
			method: http.MethodHead,
			path:   "/v1/chat/completions",
		},
		{
			name:   "PUT_chat_completions",
			method: http.MethodPut,
			path:   "/v1/chat/completions",
		},
		{
			name:   "DELETE_chat_completions",
			method: http.MethodDelete,
			path:   "/v1/chat/completions",
		},
		{
			name:   "OPTIONS_chat_completions",
			method: http.MethodOptions,
			path:   "/v1/chat/completions",
		},
		{
			name:   "GET_models",
			method: http.MethodGet,
			path:   "/v1/models",
		},
		{
			name:   "POST_embeddings",
			method: http.MethodPost,
			path:   "/v1/embeddings",
		},
		{
			name:   "POST_completions",
			method: http.MethodPost,
			path:   "/v1/completions",
		},
		{
			name:   "Trailing_slash",
			method: http.MethodPost,
			path:   "/v1/chat/completions/",
		},
		{
			name:   "Case_sensitive_path",
			method: http.MethodPost,
			path:   "/v1/chat/Completions",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			originalBody := &trackedRequestBody{
				reader: strings.NewReader(
					gatewayTestRequestBody,
				),
			}

			request := httptest.NewRequest(
				tt.method,
				tt.path,
				originalBody,
			)

			request.ContentLength = int64(
				len(gatewayTestRequestBody),
			)

			request.Header.Set(
				"Content-Type",
				"application/json",
			)

			request.Header.Set(
				"X-Request-Metadata",
				"preserve-me",
			)

			originalContext := request.Context()
			originalHeaders := request.Header.Clone()
			originalRequest := *request

			calls := 0

			next := http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					calls++

					if r != request {
						t.Error("request pointer changed")
					}

					if r.Body != originalBody {
						t.Error("request body replaced")
					}

					if r.Context() != originalContext {
						t.Error("request context changed")
					}

					if r.Context().Value(
						requestContextKey,
					) != nil {
						t.Error("unexpected completion context")
					}

					w.Header().Set(
						"X-Downstream-Metadata",
						"preserve-me",
					)

					w.WriteHeader(http.StatusAccepted)
				},
			)

			recorder := httptest.NewRecorder()

			inspectRequest(next).ServeHTTP(
				recorder,
				request,
			)

			if calls != 1 {
				t.Errorf(
					"want downstream calls 1, got %d",
					calls,
				)
			}

			if originalBody.readCalls != 0 {
				t.Errorf(
					"unexpected body reads: %d",
					originalBody.readCalls,
				)
			}

			if originalBody.closeCalls != 0 {
				t.Errorf(
					"unexpected body closes: %d",
					originalBody.closeCalls,
				)
			}

			if !reflect.DeepEqual(
				request.Header,
				originalHeaders,
			) {
				t.Error("request headers changed")
			}

			if !reflect.DeepEqual(
				*request,
				originalRequest,
			) {
				t.Error("request structure changed")
			}

			if recorder.Code != http.StatusAccepted {
				t.Errorf(
					"want status %d, got %d",
					http.StatusAccepted,
					recorder.Code,
				)
			}

			if recorder.Header().Get(
				"X-Downstream-Metadata",
			) != "preserve-me" {
				t.Error("downstream header not preserved")
			}

			t.Logf(
				"Forwarded=%d reads=%d closes=%d status=%d",
				calls,
				originalBody.readCalls,
				originalBody.closeCalls,
				recorder.Code,
			)
		})
	}
}

func TestInspectRequestReadFailure(t *testing.T) {
	completeBody := gatewayTestRequestBody
	partialBody := completeBody[:len(completeBody)/2]

	customReadError := errors.New("request read failed")
	customCloseError := errors.New("request close failed")

	tests := []struct {
		name         string
		input        string
		readErr      error
		closeErr     error
		failWithData bool
	}{
		{
			name:    "Immediate_failure",
			readErr: io.ErrUnexpectedEOF,
		},
		{
			name:    "Truncated_JSON",
			input:   partialBody,
			readErr: io.ErrUnexpectedEOF,
		},
		{
			name:         "Partial_data_with_error",
			input:        partialBody,
			readErr:      io.ErrUnexpectedEOF,
			failWithData: true,
		},
		{
			name:    "Complete_JSON_followed_by_error",
			input:   completeBody,
			readErr: io.ErrUnexpectedEOF,
		},
		{
			name:         "Complete_JSON_with_error",
			input:        completeBody,
			readErr:      io.ErrUnexpectedEOF,
			failWithData: true,
		},
		{
			name:    "Custom_read_failure",
			input:   completeBody,
			readErr: customReadError,
		},
		{
			name:    "Context_cancellation",
			input:   partialBody,
			readErr: context.Canceled,
		},
		{
			name:    "Deadline_exceeded",
			input:   partialBody,
			readErr: context.DeadlineExceeded,
		},
		{
			name:     "Read_and_close_failure",
			input:    partialBody,
			readErr:  io.ErrUnexpectedEOF,
			closeErr: customCloseError,
		},
		{
			name:  "Successful_read_control",
			input: completeBody,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var reader io.Reader = strings.NewReader(
				tt.input,
			)

			if tt.readErr != nil {
				reader = &failingReader{
					reader:       reader,
					readErr:      tt.readErr,
					failWithData: tt.failWithData,
				}
			}

			originalBody := &failingCloseBody{
				trackedRequestBody: trackedRequestBody{
					reader: reader,
				},
				closeErr: tt.closeErr,
			}

			request := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				originalBody,
			)

			request.ContentLength = int64(
				len(completeBody),
			)

			request.Header.Set(
				"Content-Type",
				"application/json",
			)

			request.Header.Set(
				"X-Request-Metadata",
				"preserve-me",
			)

			originalHeaders := request.Header.Clone()
			originalContext := request.Context()
			originalRequest := *request

			calls := 0

			next := http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					calls++

					if tt.readErr != nil {
						t.Error(
							"request forwarded after read failure",
						)

						return
					}

					if r.Body == originalBody {
						t.Error("original body not replaced")
					}

					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Fatalf(
							"cannot read restored body: %v",
							err,
						)
					}

					if string(body) != completeBody {
						t.Error("restored body differs from original")
					}

					completion, ok := r.Context().Value(
						requestContextKey,
					).(*ChatCompletionRequest)

					if !ok || completion == nil {
						t.Error("missing completion context")
					} else if completion.Model != "qwen" {
						t.Errorf(
							"unexpected model: %q",
							completion.Model,
						)
					}

					if !reflect.DeepEqual(
						r.Header,
						originalHeaders,
					) {
						t.Error("forwarded headers changed")
					}

					if r.ContentLength != int64(
						len(completeBody),
					) {
						t.Error("content length changed")
					}

					w.WriteHeader(http.StatusAccepted)
				},
			)

			recorder := httptest.NewRecorder()

			inspectRequest(next).ServeHTTP(
				recorder,
				request,
			)

			if originalBody.readCalls == 0 {
				t.Error("original body was not read")
			}

			if originalBody.closeCalls != 0 {
				t.Errorf(
					"middleware must not close the original request body: got %d closes",
					originalBody.closeCalls,
				)
			}
			if request.Context() != originalContext {
				t.Error("original request context changed")
			}

			if request.Context().Value(
				requestContextKey,
			) != nil {
				t.Error("original request gained completion context")
			}

			if !reflect.DeepEqual(
				request.Header,
				originalHeaders,
			) {
				t.Error("original request headers changed")
			}

			if tt.readErr != nil {
				if calls != 0 {
					t.Errorf(
						"want downstream calls 0, got %d",
						calls,
					)
				}

				if recorder.Code != http.StatusBadRequest {
					t.Errorf(
						"want status 400, got %d",
						recorder.Code,
					)
				}

				if recorder.Body.String() !=
					"Cannot read request body\n" {
					t.Errorf(
						"unexpected response body: %q",
						recorder.Body.String(),
					)
				}

				if request.Body != originalBody {
					t.Error("failed request body replaced")
				}

				if !reflect.DeepEqual(
					*request,
					originalRequest,
				) {
					t.Error("failed request structure changed")
				}
			} else {
				if calls != 1 {
					t.Errorf(
						"want downstream calls 1, got %d",
						calls,
					)
				}

				if recorder.Code != http.StatusAccepted {
					t.Errorf(
						"want status 202, got %d",
						recorder.Code,
					)
				}
			}

			t.Logf(
				"Forwarded=%d reads=%d closes=%d status=%d",
				calls,
				originalBody.readCalls,
				originalBody.closeCalls,
				recorder.Code,
			)
			// Simulate cleanup by the owner of the original request body.
			err := originalBody.Close()

			if err != tt.closeErr {
				t.Errorf(
					"want cleanup error %v, got %v",
					tt.closeErr,
					err,
				)
			}

			if originalBody.closeCalls != 1 {
				t.Errorf(
					"want total body closes 1, got %d",
					originalBody.closeCalls,
				)
			}
		})
	}
}
