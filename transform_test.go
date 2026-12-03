package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

func TestGenerateToolCallID(t *testing.T) {
	id, err := generateToolCallID()

	if err != nil {
		t.Fatalf("cannot generate tool call ID: %v", err)
	}

	if len(id) != 37 {
		t.Errorf(
			"invalid ID length: want 37, got %d",
			len(id),
		)
	}

	suffix, found := strings.CutPrefix(id, "call_")

	if !found {
		t.Fatalf("invalid ID prefix: %q", id)
	}

	if len(suffix) != 32 {
		t.Errorf(
			"invalid suffix length: want 32, got %d",
			len(suffix),
		)
	}

	for position, ch := range suffix {
		if !strings.ContainsRune("0123456789abcdef", ch) {
			t.Errorf(
				"invalid character %q at position %d",
				ch,
				position,
			)
		}
	}

	decoded, err := hex.DecodeString(suffix)

	if err != nil {
		t.Fatalf("invalid hexadecimal suffix: %v", err)
	}

	if len(decoded) != 16 {
		t.Errorf(
			"invalid decoded length: want 16, got %d",
			len(decoded),
		)
	}

	if err := validateNativeToolCallID(id); err != nil {
		t.Errorf("generated ID failed validation: %v", err)
	}
}

func TestGenerateToolCallIDUniqueness(t *testing.T) {
	const count = 10000

	seen := make(map[string]int, count)

	for i := 0; i < count; i++ {
		id, err := generateToolCallID()

		if err != nil {
			t.Fatalf(
				"generation failed at iteration %d: %v",
				i,
				err,
			)
		}

		if previous, exists := seen[id]; exists {
			t.Fatalf(
				"duplicate ID %q at iterations %d and %d",
				id,
				previous,
				i,
			)
		}

		seen[id] = i
	}

	if len(seen) != count {
		t.Errorf(
			"unexpected unique ID count: want %d, got %d",
			count,
			len(seen),
		)
	}
}

func TestGenerateToolCallIDConcurrent(t *testing.T) {
	const workers = 16
	const perWorker = 1000
	const total = workers * perWorker

	type result struct {
		id  string
		err error
	}

	results := make(chan result, workers)

	var wg sync.WaitGroup

	for i := 0; i < workers; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			for j := 0; j < perWorker; j++ {
				id, err := generateToolCallID()

				results <- result{
					id:  id,
					err: err,
				}
			}
		}()
	}

	go func() {
		wg.Wait()
		close(results)
	}()

	seen := make(map[string]struct{}, total)

	for item := range results {
		if item.err != nil {
			t.Errorf(
				"concurrent generation failed: %v",
				item.err,
			)
			continue
		}

		if _, exists := seen[item.id]; exists {
			t.Errorf("duplicate ID: %q", item.id)
		}

		seen[item.id] = struct{}{}
	}

	if len(seen) != total {
		t.Errorf(
			"unexpected unique ID count: want %d, got %d",
			total,
			len(seen),
		)
	}
}

func TestBuildNativeToolCall(t *testing.T) {
	tests := []struct {
		name      string
		toolName  string
		arguments string
	}{
		{
			name:      "Empty_arguments",
			toolName:  "bash",
			arguments: `{}`,
		},
		{
			name:      "Simple_arguments",
			toolName:  "bash",
			arguments: `{"command":"ls -la"}`,
		},
		{
			name:      "Nested_object",
			toolName:  "write",
			arguments: `{"data":{"enabled":true}}`,
		},
		{
			name:      "Array_argument",
			toolName:  "process",
			arguments: `{"values":[1,2,3]}`,
		},
		{
			name:      "Null_argument",
			toolName:  "process",
			arguments: `{"value":null}`,
		},
		{
			name:      "Boolean_arguments",
			toolName:  "process",
			arguments: `{"enabled":true,"debug":false}`,
		},
		{
			name:      "Large_integer",
			toolName:  "calculate",
			arguments: `{"value":9007199254740993}`,
		},
		{
			name:      "High_precision_decimal",
			toolName:  "calculate",
			arguments: `{"value":1.234567890123456789}`,
		},
		{
			name:      "Exponential_notation",
			toolName:  "calculate",
			arguments: `{"value":1e100}`,
		},
		{
			name:      "Negative_zero",
			toolName:  "calculate",
			arguments: `{"value":-0}`,
		},
		{
			name:      "Unicode_arguments",
			toolName:  "write",
			arguments: `{"text":"Καλημέρα κόσμε"}`,
		},
		{
			name:      "Escaped_unicode",
			toolName:  "write",
			arguments: `{"text":"\u0041\u0042"}`,
		},
		{
			name:      "Escaped_characters",
			toolName:  "write",
			arguments: `{"text":"line1\nline2\t\"quoted\""}`,
		},
		{
			name:      "Windows_path",
			toolName:  "read",
			arguments: `{"path":"C:\\Users\\Public"}`,
		},
		{
			name:      "Internal_whitespace",
			toolName:  "bash",
			arguments: "{\n  \"command\": \"ls\"\n}",
		},
		{
			name:      "Property_order",
			toolName:  "process",
			arguments: `{"z":1,"b":2,"a":3}`,
		},
		{
			name:      "Function_name_with_underscore",
			toolName:  "read_file",
			arguments: `{}`,
		},
		{
			name:      "Function_name_with_hyphen",
			toolName:  "read-file",
			arguments: `{}`,
		},
		{
			name:      "Maximum_function_name_length",
			toolName:  strings.Repeat("a", 64),
			arguments: `{}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			candidate := ToolCallCandidate{
				Name:      tt.toolName,
				Arguments: json.RawMessage(tt.arguments),
			}

			originalArguments := bytes.Clone(
				candidate.Arguments,
			)

			call, err := buildNativeToolCall(candidate)

			if err != nil {
				t.Fatalf(
					"cannot build native tool call: %v",
					err,
				)
			}

			if err := validateNativeToolCallID(call.ID); err != nil {
				t.Errorf("invalid generated ID: %v", err)
			}

			if !strings.HasPrefix(call.ID, "call_") {
				t.Errorf("unexpected ID prefix: %q", call.ID)
			}

			if len(call.ID) != 37 {
				t.Errorf("unexpected ID length: %d", len(call.ID))
			}

			if call.Type != "function" {
				t.Errorf(
					"unexpected tool type: %q",
					call.Type,
				)
			}

			if call.Function.Name != tt.toolName {
				t.Errorf(
					"unexpected function name: want %q, got %q",
					tt.toolName,
					call.Function.Name,
				)
			}

			if call.Function.Arguments != tt.arguments {
				t.Errorf(
					"unexpected arguments: want %q, got %q",
					tt.arguments,
					call.Function.Arguments,
				)
			}

			if candidate.Name != tt.toolName {
				t.Error("candidate name was modified")
			}

			if !bytes.Equal(
				candidate.Arguments,
				originalArguments,
			) {
				t.Error("candidate arguments were modified")
			}
		})
	}
}

func TestBuildNativeToolCallSerialization(t *testing.T) {
	tests := []struct {
		name      string
		arguments string
	}{
		{
			name:      "Empty_object",
			arguments: `{}`,
		},
		{
			name:      "Simple_object",
			arguments: `{"command":"ls -la"}`,
		},
		{
			name:      "Escaped_characters",
			arguments: `{"text":"line1\nline2\t\"quoted\""}`,
		},
		{
			name:      "Unicode",
			arguments: `{"text":"Καλημέρα κόσμε"}`,
		},
		{
			name:      "Large_integer",
			arguments: `{"value":9007199254740993}`,
		},
		{
			name:      "HTML_characters",
			arguments: `{"text":"<tag>&</tag>"}`,
		},
		{
			name:      "Whitespace",
			arguments: "{\n  \"command\": \"ls\"\n}",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			candidate := ToolCallCandidate{
				Name:      "process",
				Arguments: json.RawMessage(tt.arguments),
			}

			call, err := buildNativeToolCall(candidate)

			if err != nil {
				t.Fatalf("cannot build native call: %v", err)
			}

			encoded, err := json.Marshal(call)

			if err != nil {
				t.Fatalf("cannot serialize native call: %v", err)
			}

			if err := validateUniqueObjectKeys(encoded); err != nil {
				t.Fatalf("JSON integrity check failed: %v", err)
			}

			if err := validateRawNativeToolCall(encoded); err != nil {
				t.Fatalf("native call validation failed: %v", err)
			}

			var decoded ToolCall

			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatalf("cannot decode native call: %v", err)
			}

			if decoded != call {
				t.Errorf(
					"round-trip mismatch: want %+v, got %+v",
					call,
					decoded,
				)
			}

			if decoded.Function.Arguments != tt.arguments {
				t.Errorf(
					"arguments changed during serialization: want %q, got %q",
					tt.arguments,
					decoded.Function.Arguments,
				)
			}
		})
	}
}

func TestBuildNativeToolCallArgumentIndependence(t *testing.T) {
	const original = `{"value":1}`

	candidate := ToolCallCandidate{
		Name:      "process",
		Arguments: json.RawMessage(original),
	}

	call, err := buildNativeToolCall(candidate)

	if err != nil {
		t.Fatalf("cannot build native call: %v", err)
	}

	copy(candidate.Arguments, `{"value":2}`)

	if string(candidate.Arguments) != `{"value":2}` {
		t.Fatal("candidate mutation failed")
	}

	if call.Function.Arguments != original {
		t.Errorf(
			"native arguments affected by candidate mutation: %q",
			call.Function.Arguments,
		)
	}
}

func TestTransformRawMessage(t *testing.T) {
	call := ToolCall{
		ID:   "call_test_001",
		Type: "function",
		Function: FunctionCall{
			Name:      "bash",
			Arguments: `{"command":"ls -la"}`,
		},
	}

	tests := []struct {
		name string
		data string
	}{
		{
			name: "Basic_message",
			data: `{
				"role":"assistant",
				"content":"candidate"
			}`,
		},
		{
			name: "Empty_existing_tool_calls",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"tool_calls":[]
			}`,
		},
		{
			name: "Unknown_string_field",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"reasoning_content":"List files"
			}`,
		},
		{
			name: "Unknown_object_field",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"metadata":{"source":"llama.cpp"}
			}`,
		},
		{
			name: "Unknown_array_field",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"metadata":[1,2,3]
			}`,
		},
		{
			name: "Unknown_null_field",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"metadata":null
			}`,
		},
		{
			name: "Unknown_boolean_fields",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"enabled":true,
				"debug":false
			}`,
		},
		{
			name: "Unknown_large_integer",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"value":9007199254740993
			}`,
		},
		{
			name: "Unknown_high_precision_decimal",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"value":1.234567890123456789
			}`,
		},
		{
			name: "Unknown_exponential_number",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"value":1e100
			}`,
		},
		{
			name: "Unknown_unicode_field",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"text":"Καλημέρα κόσμε"
			}`,
		},
		{
			name: "Unknown_HTML_characters",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"text":"<tag>&</tag>"
			}`,
		},
		{
			name: "Unknown_nested_metadata",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"metadata":{
					"nested":{
						"values":[1,true,null,"text"],
						"number":9007199254740993
					}
				}
			}`,
		},
		{
			name: "Unknown_similar_field_names",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"original_content":"preserve me",
				"previous_tool_calls":[1,2]
			}`,
		},
		{
			name: "Escaped_canonical_field_name",
			data: `{
				"role":"assistant",
				"cont\u0065nt":"candidate"
			}`,
		},
		{
			name: "Reversed_field_order",
			data: `{
				"metadata":{"value":1},
				"tool_calls":[],
				"content":"candidate",
				"role":"assistant"
			}`,
		},
		{
			name: "Multiple_unknown_fields",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"tool_calls":[],
				"reasoning_content":"reasoning",
				"refusal":null,
				"metadata":{"source":"llama.cpp"},
				"custom_flag":true,
				"custom_number":9007199254740993
			}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := json.RawMessage(tt.data)
			original := bytes.Clone(input)

			transformed, err := transformRawMessage(
				input,
				call,
			)

			if err != nil {
				t.Fatalf("transformation failed: %v", err)
			}

			if !bytes.Equal(input, original) {
				t.Error("original message was modified")
			}

			if err := validateUniqueObjectKeys(
				transformed,
			); err != nil {
				t.Fatalf("JSON integrity check failed: %v", err)
			}

			if err := validateRawMessage(
				transformed,
			); err != nil {
				t.Fatalf("message validation failed: %v", err)
			}

			var before map[string]json.RawMessage
			var after map[string]json.RawMessage

			if err := json.Unmarshal(original, &before); err != nil {
				t.Fatalf("cannot decode original message: %v", err)
			}

			if err := json.Unmarshal(transformed, &after); err != nil {
				t.Fatalf("cannot decode transformed message: %v", err)
			}

			if string(after["content"]) != "null" {
				t.Errorf(
					"unexpected content: %s",
					after["content"],
				)
			}

			var calls []ToolCall

			if err := json.Unmarshal(
				after["tool_calls"],
				&calls,
			); err != nil {
				t.Fatalf("cannot decode native tool calls: %v", err)
			}

			if len(calls) != 1 {
				t.Fatalf(
					"expected exactly one tool call, got %d",
					len(calls),
				)
			}

			if calls[0] != call {
				t.Errorf(
					"unexpected native tool call: %+v",
					calls[0],
				)
			}

			delete(before, "content")
			delete(before, "tool_calls")

			delete(after, "content")
			delete(after, "tool_calls")

			expected, err := json.Marshal(before)

			if err != nil {
				t.Fatalf("cannot encode expected fields: %v", err)
			}

			actual, err := json.Marshal(after)

			if err != nil {
				t.Fatalf("cannot encode preserved fields: %v", err)
			}

			if !bytes.Equal(expected, actual) {
				t.Errorf(
					"preserved fields differ:\nwant: %s\ngot:  %s",
					expected,
					actual,
				)
			}
		})
	}
}

func TestTransformRawMessageErrors(t *testing.T) {
	call := ToolCall{
		ID:   "call_test_001",
		Type: "function",
		Function: FunctionCall{
			Name:      "bash",
			Arguments: `{}`,
		},
	}

	tests := []struct {
		name    string
		data    string
		wantErr string
	}{
		{
			name:    "Empty_input",
			data:    "",
			wantErr: "cannot decode message for transformation:",
		},
		{
			name:    "Malformed_JSON",
			data:    `{"role":`,
			wantErr: "cannot decode message for transformation:",
		},
		{
			name:    "Null_message",
			data:    `null`,
			wantErr: "message must be a JSON object",
		},
		{
			name:    "Array_message",
			data:    `[]`,
			wantErr: "cannot decode message for transformation:",
		},
		{
			name:    "String_message",
			data:    `"message"`,
			wantErr: "cannot decode message for transformation:",
		},
		{
			name:    "Numeric_message",
			data:    `123`,
			wantErr: "cannot decode message for transformation:",
		},
		{
			name:    "Boolean_message",
			data:    `true`,
			wantErr: "cannot decode message for transformation:",
		},
		{
			name: "Null_tool_calls",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"tool_calls":null
			}`,
			wantErr: "existing tool calls must be a JSON array",
		},
		{
			name: "Object_tool_calls",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"tool_calls":{}
			}`,
			wantErr: "cannot decode existing tool calls:",
		},
		{
			name: "String_tool_calls",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"tool_calls":"invalid"
			}`,
			wantErr: "cannot decode existing tool calls:",
		},
		{
			name: "Numeric_tool_calls",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"tool_calls":123
			}`,
			wantErr: "cannot decode existing tool calls:",
		},
		{
			name: "Boolean_tool_calls",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"tool_calls":false
			}`,
			wantErr: "cannot decode existing tool calls:",
		},
		{
			name: "Existing_native_tool_call",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"tool_calls":[{
					"id":"call_existing",
					"type":"function",
					"function":{
						"name":"bash",
						"arguments":"{}"
					}
				}]
			}`,
			wantErr: "cannot overwrite existing native tool calls",
		},
		{
			name: "Existing_invalid_tool_call",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"tool_calls":[{}]
			}`,
			wantErr: "cannot overwrite existing native tool calls",
		},
		{
			name: "Existing_null_tool_call",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"tool_calls":[null]
			}`,
			wantErr: "cannot overwrite existing native tool calls",
		},
		{
			name: "Existing_multiple_tool_calls",
			data: `{
				"role":"assistant",
				"content":"candidate",
				"tool_calls":[{},{}]
			}`,
			wantErr: "cannot overwrite existing native tool calls",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := json.RawMessage(tt.data)
			original := bytes.Clone(input)

			transformed, err := transformRawMessage(
				input,
				call,
			)

			if err == nil {
				t.Fatal("expected transformation error")
			}

			if !strings.HasPrefix(err.Error(), tt.wantErr) {
				t.Errorf(
					"unexpected error:\nwant: %s\ngot:  %v",
					tt.wantErr,
					err,
				)
			}

			if transformed != nil {
				t.Errorf(
					"unexpected transformation output: %s",
					transformed,
				)
			}

			if !bytes.Equal(input, original) {
				t.Error("original input was modified")
			}
		})
	}
}

func TestTransformRawMessageIndependence(t *testing.T) {
	input := json.RawMessage(`{
		"role":"assistant",
		"content":"candidate",
		"metadata":{"value":123}
	}`)

	call := ToolCall{
		ID:   "call_test_001",
		Type: "function",
		Function: FunctionCall{
			Name:      "bash",
			Arguments: `{}`,
		},
	}

	transformed, err := transformRawMessage(input, call)

	if err != nil {
		t.Fatalf("transformation failed: %v", err)
	}

	expected := bytes.Clone(transformed)

	for i := range input {
		input[i] = 'x'
	}

	if !bytes.Equal(transformed, expected) {
		t.Fatal("transformed message affected by input mutation")
	}
}

func TestTransformRawChoice(t *testing.T) {
	call := ToolCall{
		ID:   "call_test_001",
		Type: "function",
		Function: FunctionCall{
			Name:      "bash",
			Arguments: `{"command":"ls -la"}`,
		},
	}

	const basicMessage = `{
		"role":"assistant",
		"content":"candidate"
	}`

	tests := []struct {
		name string
		data string
	}{
		{
			name: "Basic_choice",
			data: `{
				"index":0,
				"finish_reason":"stop",
				"message":` + basicMessage + `
			}`,
		},
		{
			name: "Nonzero_choice_index",
			data: `{
				"index":5,
				"finish_reason":"stop",
				"message":` + basicMessage + `
			}`,
		},
		{
			name: "Negative_zero_index",
			data: `{
				"index":-0,
				"finish_reason":"stop",
				"message":` + basicMessage + `
			}`,
		},
		{
			name: "Null_logprobs",
			data: `{
				"index":0,
				"finish_reason":"stop",
				"message":` + basicMessage + `,
				"logprobs":null
			}`,
		},
		{
			name: "Object_logprobs",
			data: `{
				"index":0,
				"finish_reason":"stop",
				"message":` + basicMessage + `,
				"logprobs":{
					"content":[
						{"token":"bash","logprob":-0.123}
					]
				}
			}`,
		},
		{
			name: "Unknown_string_field",
			data: `{
				"index":0,
				"finish_reason":"stop",
				"message":` + basicMessage + `,
				"source":"llama.cpp"
			}`,
		},
		{
			name: "Unknown_large_integer",
			data: `{
				"index":0,
				"finish_reason":"stop",
				"message":` + basicMessage + `,
				"value":9007199254740993
			}`,
		},
		{
			name: "Unknown_high_precision_decimal",
			data: `{
				"index":0,
				"finish_reason":"stop",
				"message":` + basicMessage + `,
				"value":1.234567890123456789
			}`,
		},
		{
			name: "Unknown_nested_metadata",
			data: `{
				"index":0,
				"finish_reason":"stop",
				"message":` + basicMessage + `,
				"metadata":{
					"values":[1,true,null,"Καλημέρα"],
					"number":9007199254740993
				}
			}`,
		},
		{
			name: "Unknown_similar_field_names",
			data: `{
				"index":0,
				"finish_reason":"stop",
				"message":` + basicMessage + `,
				"original_finish_reason":"stop",
				"original_message":{"value":123}
			}`,
		},
		{
			name: "Empty_existing_tool_calls",
			data: `{
				"index":0,
				"finish_reason":"stop",
				"message":{
					"role":"assistant",
					"content":"candidate",
					"tool_calls":[]
				}
			}`,
		},
		{
			name: "Message_metadata",
			data: `{
				"index":0,
				"finish_reason":"stop",
				"message":{
					"role":"assistant",
					"content":"candidate",
					"reasoning_content":"List files",
					"metadata":{"number":9007199254740993}
				}
			}`,
		},
		{
			name: "Metadata_at_both_levels",
			data: `{
				"index":7,
				"finish_reason":"stop",
				"logprobs":null,
				"metadata":{"level":"choice"},
				"message":{
					"role":"assistant",
					"content":"candidate",
					"metadata":{"level":"message"},
					"reasoning_content":"List files"
				}
			}`,
		},
		{
			name: "Escaped_finish_reason_value",
			data: `{
				"index":0,
				"finish_reason":"st\u006fp",
				"message":` + basicMessage + `
			}`,
		},
		{
			name: "Escaped_canonical_field_names",
			data: `{
				"index":0,
				"finish_reas\u006fn":"stop",
				"mess\u0061ge":` + basicMessage + `
			}`,
		},
		{
			name: "Reversed_field_order",
			data: `{
				"metadata":{"value":123},
				"message":` + basicMessage + `,
				"finish_reason":"stop",
				"index":3
			}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := json.RawMessage(tt.data)
			original := bytes.Clone(input)

			transformed, err := transformRawChoice(
				input,
				call,
			)

			if err != nil {
				t.Fatalf("transformation failed: %v", err)
			}

			if !bytes.Equal(input, original) {
				t.Error("original choice was modified")
			}

			if err := validateUniqueObjectKeys(
				transformed,
			); err != nil {
				t.Fatalf("JSON integrity check failed: %v", err)
			}

			if err := validateRawChoice(
				transformed,
			); err != nil {
				t.Fatalf("choice validation failed: %v", err)
			}

			var before map[string]json.RawMessage
			var after map[string]json.RawMessage

			if err := json.Unmarshal(original, &before); err != nil {
				t.Fatalf("cannot decode original choice: %v", err)
			}

			if err := json.Unmarshal(transformed, &after); err != nil {
				t.Fatalf("cannot decode transformed choice: %v", err)
			}

			if string(after["finish_reason"]) != `"tool_calls"` {
				t.Errorf(
					"unexpected finish reason: %s",
					after["finish_reason"],
				)
			}

			var beforeMessage map[string]json.RawMessage
			var afterMessage map[string]json.RawMessage

			if err := json.Unmarshal(
				before["message"],
				&beforeMessage,
			); err != nil {
				t.Fatalf("cannot decode original message: %v", err)
			}

			if err := json.Unmarshal(
				after["message"],
				&afterMessage,
			); err != nil {
				t.Fatalf("cannot decode transformed message: %v", err)
			}

			if string(afterMessage["content"]) != "null" {
				t.Errorf(
					"unexpected message content: %s",
					afterMessage["content"],
				)
			}

			var calls []ToolCall

			if err := json.Unmarshal(
				afterMessage["tool_calls"],
				&calls,
			); err != nil {
				t.Fatalf("cannot decode tool calls: %v", err)
			}

			if len(calls) != 1 {
				t.Fatalf(
					"expected exactly one tool call, got %d",
					len(calls),
				)
			}

			if calls[0] != call {
				t.Errorf(
					"unexpected native tool call: %+v",
					calls[0],
				)
			}

			// Remove permitted message-level changes.

			delete(beforeMessage, "content")
			delete(beforeMessage, "tool_calls")

			delete(afterMessage, "content")
			delete(afterMessage, "tool_calls")

			// Remove permitted choice-level changes.

			delete(before, "finish_reason")
			delete(before, "message")

			delete(after, "finish_reason")
			delete(after, "message")

			// Compare preserved fields at both levels.

			compareFields := func(
				level string,
				expectedFields map[string]json.RawMessage,
				actualFields map[string]json.RawMessage,
			) {
				t.Helper()

				expected, err := json.Marshal(expectedFields)

				if err != nil {
					t.Fatalf(
						"cannot encode expected %s fields: %v",
						level,
						err,
					)
				}

				actual, err := json.Marshal(actualFields)

				if err != nil {
					t.Fatalf(
						"cannot encode actual %s fields: %v",
						level,
						err,
					)
				}

				if !bytes.Equal(expected, actual) {
					t.Errorf(
						"preserved %s fields differ:\nwant: %s\ngot:  %s",
						level,
						expected,
						actual,
					)
				}
			}

			compareFields("choice", before, after)

			compareFields(
				"message",
				beforeMessage,
				afterMessage,
			)
		})
	}
}

func TestTransformRawChoiceErrors(t *testing.T) {
	call := ToolCall{
		ID:   "call_test_001",
		Type: "function",
		Function: FunctionCall{
			Name:      "bash",
			Arguments: `{}`,
		},
	}

	const basicMessage = `{
		"role":"assistant",
		"content":"candidate"
	}`

	makeChoice := func(
		finishReason string,
		message string,
	) string {
		return `{
			"index":0,
			"finish_reason":` + finishReason + `,
			"message":` + message + `
		}`
	}

	const messageError = "cannot transform choice message: "

	tests := []struct {
		name    string
		data    string
		wantErr string
	}{
		{
			name:    "Empty_input",
			data:    "",
			wantErr: "cannot decode choice for transformation:",
		},
		{
			name:    "Malformed_JSON",
			data:    `{"index":`,
			wantErr: "cannot decode choice for transformation:",
		},
		{
			name:    "Null_choice",
			data:    `null`,
			wantErr: "choice must be a JSON object",
		},
		{
			name:    "Array_choice",
			data:    `[]`,
			wantErr: "cannot decode choice for transformation:",
		},
		{
			name:    "String_choice",
			data:    `"choice"`,
			wantErr: "cannot decode choice for transformation:",
		},
		{
			name:    "Numeric_choice",
			data:    `123`,
			wantErr: "cannot decode choice for transformation:",
		},
		{
			name:    "Boolean_choice",
			data:    `true`,
			wantErr: "cannot decode choice for transformation:",
		},
		{
			name: "Missing_finish_reason",
			data: `{
				"index":0,
				"message":` + basicMessage + `
			}`,
			wantErr: "missing choice finish reason",
		},
		{
			name:    "Null_finish_reason",
			data:    makeChoice(`null`, basicMessage),
			wantErr: "invalid choice finish reason:",
		},
		{
			name:    "Numeric_finish_reason",
			data:    makeChoice(`123`, basicMessage),
			wantErr: "invalid choice finish reason:",
		},
		{
			name:    "Boolean_finish_reason",
			data:    makeChoice(`true`, basicMessage),
			wantErr: "invalid choice finish reason:",
		},
		{
			name:    "Object_finish_reason",
			data:    makeChoice(`{}`, basicMessage),
			wantErr: "invalid choice finish reason:",
		},
		{
			name:    "Array_finish_reason",
			data:    makeChoice(`[]`, basicMessage),
			wantErr: "invalid choice finish reason:",
		},
		{
			name:    "Length_finish_reason",
			data:    makeChoice(`"length"`, basicMessage),
			wantErr: `cannot transform choice with finish reason "length"`,
		},
		{
			name:    "Tool_calls_finish_reason",
			data:    makeChoice(`"tool_calls"`, basicMessage),
			wantErr: `cannot transform choice with finish reason "tool_calls"`,
		},
		{
			name:    "Content_filter_finish_reason",
			data:    makeChoice(`"content_filter"`, basicMessage),
			wantErr: `cannot transform choice with finish reason "content_filter"`,
		},
		{
			name:    "Function_call_finish_reason",
			data:    makeChoice(`"function_call"`, basicMessage),
			wantErr: `cannot transform choice with finish reason "function_call"`,
		},
		{
			name:    "Unknown_finish_reason",
			data:    makeChoice(`"unknown"`, basicMessage),
			wantErr: `cannot transform choice with finish reason "unknown"`,
		},
		{
			name:    "Empty_finish_reason",
			data:    makeChoice(`""`, basicMessage),
			wantErr: `cannot transform choice with finish reason ""`,
		},
		{
			name:    "Uppercase_finish_reason",
			data:    makeChoice(`"STOP"`, basicMessage),
			wantErr: `cannot transform choice with finish reason "STOP"`,
		},
		{
			name:    "Whitespace_finish_reason",
			data:    makeChoice(`" stop "`, basicMessage),
			wantErr: `cannot transform choice with finish reason " stop "`,
		},
		{
			name: "Missing_message",
			data: `{
				"index":0,
				"finish_reason":"stop"
			}`,
			wantErr: "missing choice message",
		},
		{
			name:    "Null_message",
			data:    makeChoice(`"stop"`, `null`),
			wantErr: messageError + "message must be a JSON object",
		},
		{
			name:    "Array_message",
			data:    makeChoice(`"stop"`, `[]`),
			wantErr: messageError + "cannot decode message for transformation:",
		},
		{
			name:    "String_message",
			data:    makeChoice(`"stop"`, `"message"`),
			wantErr: messageError + "cannot decode message for transformation:",
		},
		{
			name:    "Numeric_message",
			data:    makeChoice(`"stop"`, `123`),
			wantErr: messageError + "cannot decode message for transformation:",
		},
		{
			name:    "Boolean_message",
			data:    makeChoice(`"stop"`, `false`),
			wantErr: messageError + "cannot decode message for transformation:",
		},
		{
			name: "Existing_native_tool_calls",
			data: makeChoice(`"stop"`, `{
				"role":"assistant",
				"content":"candidate",
				"tool_calls":[{
					"id":"call_existing",
					"type":"function",
					"function":{
						"name":"bash",
						"arguments":"{}"
					}
				}]
			}`),
			wantErr: messageError + "cannot overwrite existing native tool calls",
		},
		{
			name: "Null_existing_tool_calls",
			data: makeChoice(`"stop"`, `{
				"role":"assistant",
				"content":"candidate",
				"tool_calls":null
			}`),
			wantErr: messageError + "existing tool calls must be a JSON array",
		},
		{
			name: "Invalid_existing_tool_calls",
			data: makeChoice(`"stop"`, `{
				"role":"assistant",
				"content":"candidate",
				"tool_calls":{}
			}`),
			wantErr: messageError + "cannot decode existing tool calls:",
		},
		{
			name: "Finish_reason_before_invalid_message",
			data: makeChoice(
				`"length"`,
				`null`,
			),
			wantErr: `cannot transform choice with finish reason "length"`,
		},
		{
			name: "Finish_reason_before_missing_message",
			data: `{
				"index":0,
				"finish_reason":"length"
			}`,
			wantErr: `cannot transform choice with finish reason "length"`,
		},
		{
			name:    "Finish_reason_type_before_message",
			data:    makeChoice(`null`, `null`),
			wantErr: "invalid choice finish reason:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := json.RawMessage(tt.data)
			original := bytes.Clone(input)

			transformed, err := transformRawChoice(
				input,
				call,
			)

			if err == nil {
				t.Fatal("expected transformation error")
			}

			if !strings.HasPrefix(err.Error(), tt.wantErr) {
				t.Errorf(
					"unexpected error:\nwant: %s\ngot:  %v",
					tt.wantErr,
					err,
				)
			}

			if transformed != nil {
				t.Errorf(
					"unexpected transformation output: %s",
					transformed,
				)
			}

			if !bytes.Equal(input, original) {
				t.Error("original choice was modified")
			}
		})
	}
}

func TestTransformRawChoiceIndependence(t *testing.T) {
	const originalChoice = `{
		"index":0,
		"finish_reason":"stop",
		"message":{
			"role":"assistant",
			"content":"candidate",
			"metadata":{"value":123}
		},
		"metadata":{"level":"choice"}
	}`

	call := ToolCall{
		ID:   "call_test_001",
		Type: "function",
		Function: FunctionCall{
			Name:      "bash",
			Arguments: `{}`,
		},
	}

	t.Run("Input_mutation", func(t *testing.T) {
		input := json.RawMessage(originalChoice)

		transformed, err := transformRawChoice(input, call)

		if err != nil {
			t.Fatalf("transformation failed: %v", err)
		}

		expected := bytes.Clone(transformed)

		for i := range input {
			input[i] = 'x'
		}

		if !bytes.Equal(transformed, expected) {
			t.Fatal("transformed choice affected by input mutation")
		}
	})

	t.Run("Output_mutation", func(t *testing.T) {
		input := json.RawMessage(originalChoice)
		expected := bytes.Clone(input)

		transformed, err := transformRawChoice(input, call)

		if err != nil {
			t.Fatalf("transformation failed: %v", err)
		}

		for i := range transformed {
			transformed[i] = 'x'
		}

		if !bytes.Equal(input, expected) {
			t.Fatal("original choice affected by output mutation")
		}
	})
}

func TestTransformRawResponse(t *testing.T) {
	call1 := ToolCall{
		ID:   "call_test_001",
		Type: "function",
		Function: FunctionCall{
			Name:      "bash",
			Arguments: `{"command":"ls -la"}`,
		},
	}

	call2 := ToolCall{
		ID:   "call_test_002",
		Type: "function",
		Function: FunctionCall{
			Name:      "read",
			Arguments: `{"path":"/tmp/test.txt"}`,
		},
	}

	const textMessage = `{
		"role":"assistant",
		"content":"Hello, world!"
	}`

	const candidateMessage = `{
		"role":"assistant",
		"content":"candidate",
		"reasoning_content":"reasoning",
		"metadata":{"value":9007199254740993}
	}`

	const nativeMessage = `{
		"role":"assistant",
		"content":null,
		"tool_calls":[{
			"id":"call_existing",
			"type":"function",
			"function":{
				"name":"bash",
				"arguments":"{}"
			}
		}]
	}`

	makeChoice := func(
		index string,
		finishReason string,
		message string,
	) string {
		return `{
			"index":` + index + `,
			"finish_reason":` + finishReason + `,
			"message":` + message + `,
			"logprobs":null,
			"metadata":{"value":1.234567890123456789}
		}`
	}

	makeResponse := func(choices ...string) string {
		return `{
			"id":"chatcmpl-test",
			"model":"qwen",
			"object":"chat.completion",
			"created":1760000000,
			"choices":[` + strings.Join(choices, ",") + `],
			"usage":{
				"prompt_tokens":100,
				"completion_tokens":50,
				"total_tokens":150
			},
			"timings":{"predicted_per_second":12.3456789},
			"metadata":{
				"number":9007199254740993,
				"text":"Καλημέρα",
				"html":"<tag>&</tag>",
				"values":[true,false,null,1e100]
			}
		}`
	}

	tests := []struct {
		name  string
		data  string
		calls map[int]ToolCall
	}{
		{
			name: "Single_choice",
			data: makeResponse(
				makeChoice("0", `"stop"`, candidateMessage),
			),
			calls: map[int]ToolCall{0: call1},
		},
		{
			name: "First_choice_only",
			data: makeResponse(
				makeChoice("0", `"stop"`, candidateMessage),
				makeChoice("1", `"stop"`, textMessage),
			),
			calls: map[int]ToolCall{0: call1},
		},
		{
			name: "Last_choice_only",
			data: makeResponse(
				makeChoice("0", `"stop"`, textMessage),
				makeChoice("1", `"stop"`, candidateMessage),
			),
			calls: map[int]ToolCall{1: call1},
		},
		{
			name: "Middle_choice_only",
			data: makeResponse(
				makeChoice("0", `"stop"`, textMessage),
				makeChoice("1", `"stop"`, candidateMessage),
				makeChoice("2", `"length"`, textMessage),
			),
			calls: map[int]ToolCall{1: call1},
		},
		{
			name: "All_choices",
			data: makeResponse(
				makeChoice("0", `"stop"`, candidateMessage),
				makeChoice("1", `"stop"`, candidateMessage),
			),
			calls: map[int]ToolCall{
				0: call1,
				1: call2,
			},
		},
		{
			name: "Nonadjacent_choices",
			data: makeResponse(
				makeChoice("0", `"stop"`, candidateMessage),
				makeChoice("1", `"stop"`, textMessage),
				makeChoice("2", `"stop"`, candidateMessage),
			),
			calls: map[int]ToolCall{
				0: call1,
				2: call2,
			},
		},
		{
			name: "Unordered_declared_indices",
			data: makeResponse(
				makeChoice("7", `"stop"`, textMessage),
				makeChoice("2", `"stop"`, candidateMessage),
				makeChoice("5", `"stop"`, textMessage),
			),
			calls: map[int]ToolCall{1: call1},
		},
		{
			name: "Nonconsecutive_declared_indices",
			data: makeResponse(
				makeChoice("10", `"stop"`, candidateMessage),
				makeChoice("50", `"stop"`, candidateMessage),
			),
			calls: map[int]ToolCall{
				0: call1,
				1: call2,
			},
		},
		{
			name: "Preserve_existing_native_choice",
			data: makeResponse(
				makeChoice("0", `"tool_calls"`, nativeMessage),
				makeChoice("1", `"stop"`, candidateMessage),
			),
			calls: map[int]ToolCall{1: call1},
		},
		{
			name: "Preserve_incomplete_choice",
			data: makeResponse(
				makeChoice("0", `"length"`, candidateMessage),
				makeChoice("1", `"stop"`, candidateMessage),
			),
			calls: map[int]ToolCall{1: call1},
		},
		{
			name: "Preserve_negative_zero_index",
			data: makeResponse(
				makeChoice("-0", `"stop"`, candidateMessage),
			),
			calls: map[int]ToolCall{0: call1},
		},
		{
			name: "Minimal_response",
			data: `{
				"choices":[
					` + makeChoice(
				"0",
				`"stop"`,
				candidateMessage,
			) + `
				]
			}`,
			calls: map[int]ToolCall{0: call1},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := json.RawMessage(tt.data)
			original := bytes.Clone(input)

			transformed, err := transformRawResponse(
				input,
				tt.calls,
			)

			if err != nil {
				t.Fatalf("transformation failed: %v", err)
			}

			if !bytes.Equal(input, original) {
				t.Error("original response was modified")
			}

			if err := validateUniqueObjectKeys(
				transformed,
			); err != nil {
				t.Fatalf("JSON integrity check failed: %v", err)
			}

			if err := validateRawResponse(
				transformed,
			); err != nil {
				t.Fatalf("response validation failed: %v", err)
			}

			var before map[string]json.RawMessage
			var after map[string]json.RawMessage

			if err := json.Unmarshal(original, &before); err != nil {
				t.Fatalf("cannot decode original response: %v", err)
			}

			if err := json.Unmarshal(transformed, &after); err != nil {
				t.Fatalf("cannot decode transformed response: %v", err)
			}

			var beforeChoices []json.RawMessage
			var afterChoices []json.RawMessage

			if err := json.Unmarshal(
				before["choices"],
				&beforeChoices,
			); err != nil {
				t.Fatalf("cannot decode original choices: %v", err)
			}

			if err := json.Unmarshal(
				after["choices"],
				&afterChoices,
			); err != nil {
				t.Fatalf("cannot decode transformed choices: %v", err)
			}

			if len(beforeChoices) != len(afterChoices) {
				t.Fatalf(
					"choice count changed: %d -> %d",
					len(beforeChoices),
					len(afterChoices),
				)
			}

			compareJSON := func(
				level string,
				expectedValue any,
				actualValue any,
			) {
				t.Helper()

				expected, err := json.Marshal(expectedValue)

				if err != nil {
					t.Fatalf("cannot encode expected %s: %v", level, err)
				}

				actual, err := json.Marshal(actualValue)

				if err != nil {
					t.Fatalf("cannot encode actual %s: %v", level, err)
				}

				if !bytes.Equal(expected, actual) {
					t.Errorf(
						"%s differs:\nwant: %s\ngot:  %s",
						level,
						expected,
						actual,
					)
				}
			}

			for position := range beforeChoices {
				call, selected := tt.calls[position]

				if !selected {
					compareJSON(
						"unselected choice",
						beforeChoices[position],
						afterChoices[position],
					)

					continue
				}

				var beforeChoice map[string]json.RawMessage
				var afterChoice map[string]json.RawMessage

				if err := json.Unmarshal(
					beforeChoices[position],
					&beforeChoice,
				); err != nil {
					t.Fatalf("cannot decode original choice: %v", err)
				}

				if err := json.Unmarshal(
					afterChoices[position],
					&afterChoice,
				); err != nil {
					t.Fatalf("cannot decode transformed choice: %v", err)
				}

				if string(afterChoice["finish_reason"]) != `"tool_calls"` {
					t.Errorf(
						"unexpected finish reason at position %d: %s",
						position,
						afterChoice["finish_reason"],
					)
				}

				var beforeMessage map[string]json.RawMessage
				var afterMessage map[string]json.RawMessage

				if err := json.Unmarshal(
					beforeChoice["message"],
					&beforeMessage,
				); err != nil {
					t.Fatalf("cannot decode original message: %v", err)
				}

				if err := json.Unmarshal(
					afterChoice["message"],
					&afterMessage,
				); err != nil {
					t.Fatalf("cannot decode transformed message: %v", err)
				}

				if string(afterMessage["content"]) != "null" {
					t.Errorf(
						"unexpected content at position %d: %s",
						position,
						afterMessage["content"],
					)
				}

				var calls []ToolCall

				if err := json.Unmarshal(
					afterMessage["tool_calls"],
					&calls,
				); err != nil {
					t.Fatalf("cannot decode tool calls: %v", err)
				}

				if len(calls) != 1 {
					t.Fatalf(
						"expected one tool call at position %d, got %d",
						position,
						len(calls),
					)
				}

				if calls[0] != call {
					t.Errorf(
						"unexpected tool call at position %d: %+v",
						position,
						calls[0],
					)
				}

				delete(beforeMessage, "content")
				delete(beforeMessage, "tool_calls")
				delete(afterMessage, "content")
				delete(afterMessage, "tool_calls")

				compareJSON(
					"preserved message fields",
					beforeMessage,
					afterMessage,
				)

				delete(beforeChoice, "finish_reason")
				delete(beforeChoice, "message")
				delete(afterChoice, "finish_reason")
				delete(afterChoice, "message")

				compareJSON(
					"preserved choice fields",
					beforeChoice,
					afterChoice,
				)
			}

			delete(before, "choices")
			delete(after, "choices")

			compareJSON(
				"preserved response fields",
				before,
				after,
			)
		})
	}
}

func TestTransformRawResponseNoop(t *testing.T) {
	const response = `{
		"id" : "chatcmpl-test",
		"model" : "qwen",
		"choices" : [
			{
				"index" : 0,
				"finish_reason" : "stop",
				"message" : {
					"role" : "assistant",
					"content" : "Hello"
				}
			}
		],
		"metadata" : {
			"number" : 9007199254740993,
			"html" : "<tag>"
		}
	}`

	tests := []struct {
		name  string
		data  string
		calls map[int]ToolCall
	}{
		{
			name:  "Nil_transformation_plan",
			data:  response,
			calls: nil,
		},
		{
			name:  "Empty_transformation_plan",
			data:  response,
			calls: map[int]ToolCall{},
		},
		{
			name:  "Empty_choices",
			data:  `{"choices":[]}`,
			calls: nil,
		},
		{
			name:  "Original_whitespace",
			data:  "\n\t" + response + "\n\n",
			calls: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := json.RawMessage(tt.data)
			original := bytes.Clone(input)

			transformed, err := transformRawResponse(
				input,
				tt.calls,
			)

			if err != nil {
				t.Fatalf("no-op transformation failed: %v", err)
			}

			if !bytes.Equal(input, original) {
				t.Error("original response was modified")
			}

			if !bytes.Equal(transformed, original) {
				t.Errorf(
					"no-op response differs:\nwant: %s\ngot:  %s",
					original,
					transformed,
				)
			}
		})
	}
}

func TestTransformRawResponseErrors(t *testing.T) {
	call := ToolCall{
		ID:   "call_test_001",
		Type: "function",
		Function: FunctionCall{
			Name:      "bash",
			Arguments: `{}`,
		},
	}

	const validResponse = `{
		"choices":[{
			"index":0,
			"finish_reason":"stop",
			"message":{
				"role":"assistant",
				"content":"candidate"
			}
		}]
	}`

	defaultPlan := map[int]ToolCall{0: call}

	tests := []struct {
		name    string
		data    string
		calls   map[int]ToolCall
		wantErr string
	}{
		{
			name:    "Empty_input",
			data:    "",
			calls:   defaultPlan,
			wantErr: "cannot decode response for transformation:",
		},
		{
			name:    "Malformed_JSON",
			data:    `{"choices":`,
			calls:   defaultPlan,
			wantErr: "cannot decode response for transformation:",
		},
		{
			name:    "Null_response",
			data:    `null`,
			calls:   defaultPlan,
			wantErr: "response must be a JSON object",
		},
		{
			name:    "Array_response",
			data:    `[]`,
			calls:   defaultPlan,
			wantErr: "cannot decode response for transformation:",
		},
		{
			name:    "String_response",
			data:    `"response"`,
			calls:   defaultPlan,
			wantErr: "cannot decode response for transformation:",
		},
		{
			name:    "Numeric_response",
			data:    `123`,
			calls:   defaultPlan,
			wantErr: "cannot decode response for transformation:",
		},
		{
			name:    "Boolean_response",
			data:    `true`,
			calls:   defaultPlan,
			wantErr: "cannot decode response for transformation:",
		},
		{
			name:    "Missing_choices",
			data:    `{}`,
			calls:   defaultPlan,
			wantErr: "missing response choices",
		},
		{
			name:    "Null_choices",
			data:    `{"choices":null}`,
			calls:   defaultPlan,
			wantErr: "response choices must be a JSON array",
		},
		{
			name:    "Object_choices",
			data:    `{"choices":{}}`,
			calls:   defaultPlan,
			wantErr: "cannot decode response choices:",
		},
		{
			name:    "String_choices",
			data:    `{"choices":"invalid"}`,
			calls:   defaultPlan,
			wantErr: "cannot decode response choices:",
		},
		{
			name:    "Numeric_choices",
			data:    `{"choices":123}`,
			calls:   defaultPlan,
			wantErr: "cannot decode response choices:",
		},
		{
			name:    "Boolean_choices",
			data:    `{"choices":false}`,
			calls:   defaultPlan,
			wantErr: "cannot decode response choices:",
		},
		{
			name:    "Empty_choices_with_plan",
			data:    `{"choices":[]}`,
			calls:   defaultPlan,
			wantErr: "transformation position 0 out of range for 0 choices",
		},
		{
			name:    "Negative_position",
			data:    validResponse,
			calls:   map[int]ToolCall{-1: call},
			wantErr: "transformation position -1 out of range for 1 choices",
		},
		{
			name:    "Position_equal_to_length",
			data:    validResponse,
			calls:   map[int]ToolCall{1: call},
			wantErr: "transformation position 1 out of range for 1 choices",
		},
		{
			name:    "Position_greater_than_length",
			data:    validResponse,
			calls:   map[int]ToolCall{100: call},
			wantErr: "transformation position 100 out of range for 1 choices",
		},
		{
			name:    "Valid_and_invalid_positions",
			data:    validResponse,
			calls:   map[int]ToolCall{0: call, 5: call},
			wantErr: "transformation position 5 out of range for 1 choices",
		},
		{
			name:    "Null_selected_choice",
			data:    `{"choices":[null]}`,
			calls:   defaultPlan,
			wantErr: "cannot transform choice [0]: choice must be a JSON object",
		},
		{
			name:    "Empty_selected_choice",
			data:    `{"choices":[{}]}`,
			calls:   defaultPlan,
			wantErr: "cannot transform choice [0]: missing choice finish reason",
		},
		{
			name: "Ineligible_finish_reason",
			data: `{
				"choices":[{
					"index":0,
					"finish_reason":"length",
					"message":{
						"role":"assistant",
						"content":"candidate"
					}
				}]
			}`,
			calls:   defaultPlan,
			wantErr: `cannot transform choice [0]: cannot transform choice with finish reason "length"`,
		},
		{
			name: "Nested_message_error",
			data: `{
				"choices":[{
					"index":0,
					"finish_reason":"stop",
					"message":null
				}]
			}`,
			calls:   defaultPlan,
			wantErr: "cannot transform choice [0]: cannot transform choice message: message must be a JSON object",
		},
		{
			name: "Existing_native_tool_calls",
			data: `{
				"choices":[{
					"index":0,
					"finish_reason":"stop",
					"message":{
						"role":"assistant",
						"content":"candidate",
						"tool_calls":[{}]
					}
				}]
			}`,
			calls:   defaultPlan,
			wantErr: "cannot transform choice [0]: cannot transform choice message: cannot overwrite existing native tool calls",
		},
		{
			name:    "Invalid_position_before_nested_error",
			data:    `{"choices":[null]}`,
			calls:   map[int]ToolCall{0: call, 5: call},
			wantErr: "transformation position 5 out of range for 1 choices",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := json.RawMessage(tt.data)
			original := bytes.Clone(input)

			transformed, err := transformRawResponse(
				input,
				tt.calls,
			)

			if err == nil {
				t.Fatal("expected transformation error")
			}

			if !strings.HasPrefix(err.Error(), tt.wantErr) {
				t.Errorf(
					"unexpected error:\nwant: %s\ngot:  %v",
					tt.wantErr,
					err,
				)
			}

			if transformed != nil {
				t.Errorf(
					"unexpected transformation output: %s",
					transformed,
				)
			}

			if !bytes.Equal(input, original) {
				t.Error("original response was modified")
			}
		})
	}
}

func TestTransformRawResponseAtomicity(t *testing.T) {
	call1 := ToolCall{
		ID:   "call_test_001",
		Type: "function",
		Function: FunctionCall{
			Name:      "bash",
			Arguments: `{}`,
		},
	}

	call2 := call1
	call2.ID = "call_test_002"

	call3 := call1
	call3.ID = "call_test_003"

	const validChoice = `{
		"index":0,
		"finish_reason":"stop",
		"message":{
			"role":"assistant",
			"content":"candidate"
		}
	}`

	const invalidChoice1 = `{
		"index":5,
		"finish_reason":"length",
		"message":{
			"role":"assistant",
			"content":"candidate"
		}
	}`

	const invalidChoice2 = `{
		"index":8,
		"finish_reason":"stop",
		"message":{
			"role":"assistant",
			"content":"candidate",
			"tool_calls":[{}]
		}
	}`

	makeResponse := func(choices ...string) string {
		return `{
			"id":"chatcmpl-test",
			"model":"qwen",
			"choices":[` + strings.Join(choices, ",") + `],
			"metadata":{"preserve":true}
		}`
	}

	tests := []struct {
		name    string
		data    string
		calls   map[int]ToolCall
		wantErr string
	}{
		{
			name: "Success_then_finish_reason_failure",
			data: makeResponse(
				validChoice,
				invalidChoice1,
			),
			calls: map[int]ToolCall{
				0: call1,
				1: call2,
			},
			wantErr: `cannot transform choice [1]: cannot transform choice with finish reason "length"`,
		},
		{
			name: "Success_then_nested_message_failure",
			data: makeResponse(
				validChoice,
				invalidChoice2,
			),
			calls: map[int]ToolCall{
				0: call1,
				1: call2,
			},
			wantErr: "cannot transform choice [1]: cannot transform choice message: cannot overwrite existing native tool calls",
		},
		{
			name: "Success_then_multiple_failures",
			data: makeResponse(
				validChoice,
				invalidChoice1,
				invalidChoice2,
			),
			calls: map[int]ToolCall{
				0: call1,
				1: call2,
				2: call3,
			},
			wantErr: `cannot transform choice [1]: cannot transform choice with finish reason "length"`,
		},
		{
			name: "First_failure_before_later_success",
			data: makeResponse(
				invalidChoice1,
				validChoice,
			),
			calls: map[int]ToolCall{
				0: call1,
				1: call2,
			},
			wantErr: `cannot transform choice [0]: cannot transform choice with finish reason "length"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := json.RawMessage(tt.data)
			original := bytes.Clone(input)

			// Repeat to verify deterministic nested error precedence.
			for attempt := 0; attempt < 100; attempt++ {
				transformed, err := transformRawResponse(
					input,
					tt.calls,
				)

				if err == nil {
					t.Fatalf(
						"attempt %d: expected transformation error",
						attempt,
					)
				}

				if !strings.HasPrefix(err.Error(), tt.wantErr) {
					t.Fatalf(
						"attempt %d: unexpected error:\nwant: %s\ngot:  %v",
						attempt,
						tt.wantErr,
						err,
					)
				}

				if transformed != nil {
					t.Fatalf(
						"attempt %d: partial response returned: %s",
						attempt,
						transformed,
					)
				}

				if !bytes.Equal(input, original) {
					t.Fatalf(
						"attempt %d: original response was modified",
						attempt,
					)
				}
			}
		})
	}
}

func TestTransformRawResponseIndependence(t *testing.T) {
	const originalResponse = `{
		"id":"chatcmpl-test",
		"model":"qwen",
		"choices":[{
			"index":0,
			"finish_reason":"stop",
			"message":{
				"role":"assistant",
				"content":"candidate"
			}
		}],
		"metadata":{"value":123}
	}`

	call := ToolCall{
		ID:   "call_test_001",
		Type: "function",
		Function: FunctionCall{
			Name:      "bash",
			Arguments: `{}`,
		},
	}

	calls := map[int]ToolCall{0: call}

	t.Run("Input_mutation", func(t *testing.T) {
		input := json.RawMessage(originalResponse)

		transformed, err := transformRawResponse(input, calls)

		if err != nil {
			t.Fatalf("transformation failed: %v", err)
		}

		expected := bytes.Clone(transformed)

		for i := range input {
			input[i] = 'x'
		}

		if !bytes.Equal(transformed, expected) {
			t.Fatal("transformed response affected by input mutation")
		}
	})

	t.Run("Output_mutation", func(t *testing.T) {
		input := json.RawMessage(originalResponse)
		expected := bytes.Clone(input)

		transformed, err := transformRawResponse(input, calls)

		if err != nil {
			t.Fatalf("transformation failed: %v", err)
		}

		for i := range transformed {
			transformed[i] = 'x'
		}

		if !bytes.Equal(input, expected) {
			t.Fatal("original response affected by output mutation")
		}
	})
}

func TestValidateTransformationCallIDs(t *testing.T) {
	makeCall := func(id string) ToolCall {
		return ToolCall{
			ID:   id,
			Type: "function",
			Function: FunctionCall{
				Name:      "bash",
				Arguments: `{"command":"ls"}`,
			},
		}
	}

	makeCompletion := func(ids ...[]string) ChatCompletion {
		completion := ChatCompletion{
			Choices: make([]Choice, len(ids)),
		}

		for position, choiceIDs := range ids {
			completion.Choices[position] = Choice{
				Index: position,
				Message: Message{
					Role: "assistant",
				},
			}

			for _, id := range choiceIDs {
				completion.Choices[position].Message.ToolCalls =
					append(
						completion.Choices[position].Message.ToolCalls,
						makeCall(id),
					)
			}
		}

		return completion
	}

	tests := []struct {
		name       string
		completion ChatCompletion
		calls      map[int]ToolCall
		wantError  string
	}{
		{
			name:       "Empty_completion",
			completion: makeCompletion(),
		},
		{
			name:       "Nil_transformation_plan",
			completion: makeCompletion(nil),
			calls:      nil,
		},
		{
			name:       "Empty_transformation_plan",
			completion: makeCompletion(nil),
			calls:      map[int]ToolCall{},
		},
		{
			name:       "Single_generated_ID",
			completion: makeCompletion(nil),
			calls: map[int]ToolCall{
				0: makeCall("call_001"),
			},
		},
		{
			name:       "Multiple_unique_generated_IDs",
			completion: makeCompletion(nil, nil, nil),
			calls: map[int]ToolCall{
				0: makeCall("call_001"),
				1: makeCall("call_002"),
				2: makeCall("call_003"),
			},
		},
		{
			name: "Unique_existing_and_generated_IDs",
			completion: makeCompletion(
				[]string{"call_001", "call_002"},
				nil,
				nil,
			),
			calls: map[int]ToolCall{
				1: makeCall("call_003"),
				2: makeCall("call_004"),
			},
		},
		{
			name: "Collision_with_earlier_native_ID",
			completion: makeCompletion(
				[]string{"call_001"},
				nil,
			),
			calls: map[int]ToolCall{
				1: makeCall("call_001"),
			},
			wantError: `tool call ID collision at choice [1]: "call_001"`,
		},
		{
			name: "Collision_with_later_native_ID",
			completion: makeCompletion(
				nil,
				[]string{"call_001"},
			),
			calls: map[int]ToolCall{
				0: makeCall("call_001"),
			},
			wantError: `tool call ID collision at choice [0]: "call_001"`,
		},
		{
			name: "Collision_with_second_native_ID",
			completion: makeCompletion(
				[]string{"call_001", "call_002"},
				nil,
			),
			calls: map[int]ToolCall{
				1: makeCall("call_002"),
			},
			wantError: `tool call ID collision at choice [1]: "call_002"`,
		},
		{
			name:       "Collision_between_generated_IDs",
			completion: makeCompletion(nil, nil),
			calls: map[int]ToolCall{
				0: makeCall("call_001"),
				1: makeCall("call_001"),
			},
			wantError: `tool call ID collision at choice [1]: "call_001"`,
		},
		{
			name:       "Nonadjacent_generated_collision",
			completion: makeCompletion(nil, nil, nil),
			calls: map[int]ToolCall{
				0: makeCall("call_001"),
				2: makeCall("call_001"),
			},
			wantError: `tool call ID collision at choice [2]: "call_001"`,
		},
		{
			name: "Existing_duplicates_without_plan",
			completion: makeCompletion(
				[]string{"call_001"},
				[]string{"call_001"},
			),
		},
		{
			name: "Existing_duplicates_with_unique_plan",
			completion: makeCompletion(
				[]string{"call_001"},
				[]string{"call_001"},
				nil,
			),
			calls: map[int]ToolCall{
				2: makeCall("call_002"),
			},
		},
		{
			name: "Collision_with_existing_duplicates",
			completion: makeCompletion(
				[]string{"call_001"},
				[]string{"call_001"},
				nil,
			),
			calls: map[int]ToolCall{
				2: makeCall("call_001"),
			},
			wantError: `tool call ID collision at choice [2]: "call_001"`,
		},
		{
			name: "Case_sensitive_IDs",
			completion: makeCompletion(
				[]string{"call_ABC"},
				nil,
			),
			calls: map[int]ToolCall{
				1: makeCall("call_abc"),
			},
		},
		{
			name: "Multiple_collisions_error_precedence",
			completion: makeCompletion(
				nil,
				nil,
				nil,
				[]string{"call_001", "call_002"},
			),
			calls: map[int]ToolCall{
				2: makeCall("call_002"),
				0: makeCall("call_001"),
				1: makeCall("call_001"),
			},
			wantError: `tool call ID collision at choice [0]: "call_001"`,
		},
	}

	snapshot := func(t *testing.T, value any) []byte {
		t.Helper()

		data, err := json.Marshal(value)

		if err != nil {
			t.Fatalf("cannot encode test snapshot: %v", err)
		}

		return data
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			originalCompletion := snapshot(t, tt.completion)
			originalCalls := snapshot(t, tt.calls)

			for iteration := 0; iteration < 100; iteration++ {
				err := validateTransformationCallIDs(
					tt.completion,
					tt.calls,
				)

				if tt.wantError == "" {
					if err != nil {
						t.Fatalf("unexpected error: %v", err)
					}
				} else {
					if err == nil {
						t.Fatalf(
							"expected error: %s",
							tt.wantError,
						)
					}

					if err.Error() != tt.wantError {
						t.Fatalf(
							"iteration %d: expected error %q, got %q",
							iteration,
							tt.wantError,
							err.Error(),
						)
					}
				}

				currentCompletion := snapshot(t, tt.completion)
				currentCalls := snapshot(t, tt.calls)

				if !bytes.Equal(
					originalCompletion,
					currentCompletion,
				) {
					t.Fatal("original completion was modified")
				}

				if !bytes.Equal(originalCalls, currentCalls) {
					t.Fatal("transformation plan was modified")
				}
			}
		})
	}
}
