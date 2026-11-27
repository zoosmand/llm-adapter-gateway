package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestCommitTransformedResponse(t *testing.T) {
	tests := []struct {
		name             string
		originalBody     string
		transformedBody  string
		header           http.Header
		transferEncoding []string
	}{
		{
			name:            "Basic_replacement",
			originalBody:    `{"original":true}`,
			transformedBody: `{"transformed":true}`,
			header: http.Header{
				"Content-Type": {"application/json"},
			},
		},
		{
			name:            "Shorter_body",
			originalBody:    `{"original":"long original content"}`,
			transformedBody: `{"ok":true}`,
			header: http.Header{
				"Content-Length": {"36"},
			},
		},
		{
			name:            "Longer_body",
			originalBody:    `{}`,
			transformedBody: `{"transformed":"longer content"}`,
			header: http.Header{
				"Content-Length": {"2"},
			},
		},
		{
			name:            "Equal_length_body",
			originalBody:    `{"a":1}`,
			transformedBody: `{"b":2}`,
		},
		{
			name:            "Unicode_body",
			originalBody:    `{}`,
			transformedBody: `{"text":"Καλημέρα 世界 🚀"}`,
		},
		{
			name:            "Empty_body",
			originalBody:    `{"original":true}`,
			transformedBody: "",
		},
		{
			name:            "Preserve_body_whitespace",
			originalBody:    `{}`,
			transformedBody: "{\n  \"ok\": true\n}\n",
		},
		{
			name:            "Nil_header_map",
			originalBody:    `{}`,
			transformedBody: `{"ok":true}`,
			header:          nil,
		},
		{
			name:            "Empty_header_map",
			originalBody:    `{}`,
			transformedBody: `{"ok":true}`,
			header:          http.Header{},
		},
		{
			name:            "Chunked_transfer_encoding",
			originalBody:    `{}`,
			transformedBody: `{"ok":true}`,
			header: http.Header{
				"Transfer-Encoding": {"chunked"},
			},
			transferEncoding: []string{"chunked"},
		},
		{
			name:            "Transfer_encoding_field_only",
			originalBody:    `{}`,
			transformedBody: `{"ok":true}`,
			transferEncoding: []string{
				"chunked",
			},
		},
		{
			name:            "Transfer_encoding_header_only",
			originalBody:    `{}`,
			transformedBody: `{"ok":true}`,
			header: http.Header{
				"Transfer-Encoding": {"chunked"},
			},
		},
		{
			name:            "Remove_stale_metadata",
			originalBody:    `{}`,
			transformedBody: `{"ok":true}`,
			header: http.Header{
				"Etag":           {`"original-etag"`},
				"Content-Md5":    {"original-md5"},
				"Digest":         {"original-digest"},
				"Content-Digest": {"original-content-digest"},
				"Repr-Digest":    {"original-repr-digest"},
				"Last-Modified":  {"Wed, 25 Nov 2026 10:00:00 GMT"},
				"Accept-Ranges":  {"bytes"},
			},
		},
		{
			name:            "Preserve_unrelated_headers",
			originalBody:    `{}`,
			transformedBody: `{"ok":true}`,
			header: http.Header{
				"Content-Type":        {"application/json"},
				"Cache-Control":       {"no-store"},
				"X-Request-Id":        {"request-123"},
				"X-Upstream-Metadata": {"preserve-me"},
				"X-Custom":            {"first", "second"},
				"Set-Cookie":          {"a=1", "b=2"},
			},
		},
		{
			name:            "Replace_multiple_content_lengths",
			originalBody:    `{}`,
			transformedBody: `{"ok":true}`,
			header: http.Header{
				"Content-Length": {"2", "2"},
			},
		},
		{
			name:            "Mixed_response_metadata",
			originalBody:    `{}`,
			transformedBody: `{"ok":true}`,
			header: http.Header{
				"Content-Type":        {"application/json"},
				"Content-Length":      {"2"},
				"Transfer-Encoding":   {"chunked"},
				"Etag":                {`"original-etag"`},
				"Content-Digest":      {"original-digest"},
				"Cache-Control":       {"no-store"},
				"X-Upstream-Metadata": {"preserve-me"},
			},
			transferEncoding: []string{"chunked"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request, err := http.NewRequest(
				http.MethodPost,
				"http://localhost/v1/chat/completions",
				nil,
			)

			if err != nil {
				t.Fatal(err)
			}

			response := &http.Response{
				Status:           "200 OK",
				StatusCode:       http.StatusOK,
				Proto:            "HTTP/1.1",
				ProtoMajor:       1,
				ProtoMinor:       1,
				Header:           tt.header.Clone(),
				ContentLength:    int64(len(tt.originalBody)),
				TransferEncoding: tt.transferEncoding,
				Body: io.NopCloser(
					strings.NewReader(tt.originalBody),
				),
				Request: request,
			}

			expectedHeaders := make(http.Header)

			for name, values := range tt.header {
				switch http.CanonicalHeaderKey(name) {
				case "Content-Length",
					"Transfer-Encoding",
					"Etag",
					"Content-Md5",
					"Digest",
					"Content-Digest",
					"Repr-Digest",
					"Last-Modified",
					"Accept-Ranges":
					continue
				}

				expectedHeaders[name] =
					append([]string(nil), values...)
			}

			expectedLength := len(tt.transformedBody)

			expectedHeaders.Set(
				"Content-Length",
				strconv.Itoa(expectedLength),
			)

			body := []byte(tt.transformedBody)
			originalBytes := bytes.Clone(body)

			commitTransformedResponse(response, body)

			if response.Body == nil {
				t.Fatal("response body is nil")
			}

			actualBody, err := io.ReadAll(response.Body)

			if err != nil {
				t.Fatalf("cannot read response body: %v", err)
			}

			if err := response.Body.Close(); err != nil {
				t.Fatalf("cannot close response body: %v", err)
			}

			if !bytes.Equal(actualBody, originalBytes) {
				t.Errorf(
					"unexpected body: expected %q, got %q",
					originalBytes,
					actualBody,
				)
			}

			if !bytes.Equal(body, originalBytes) {
				t.Error("supplied body bytes were modified")
			}

			if response.ContentLength != int64(expectedLength) {
				t.Errorf(
					"incorrect content length: expected %d, got %d",
					expectedLength,
					response.ContentLength,
				)
			}

			if response.TransferEncoding != nil {
				t.Errorf(
					"transfer encoding was not cleared: %v",
					response.TransferEncoding,
				)
			}

			if !reflect.DeepEqual(
				expectedHeaders,
				response.Header,
			) {
				t.Errorf(
					"unexpected headers:\nexpected: %#v\nactual:   %#v",
					expectedHeaders,
					response.Header,
				)
			}

			if response.StatusCode != http.StatusOK {
				t.Errorf(
					"status code was modified: %d",
					response.StatusCode,
				)
			}

			if response.Status != "200 OK" {
				t.Errorf(
					"status was modified: %q",
					response.Status,
				)
			}

			if response.Request != request {
				t.Error("associated request was replaced")
			}

			if response.Proto != "HTTP/1.1" ||
				response.ProtoMajor != 1 ||
				response.ProtoMinor != 1 {
				t.Error("HTTP protocol information was modified")
			}
		})
	}
}

func TestHasNoTransformDirective(t *testing.T) {
	tests := []struct {
		name   string
		values []string
		want   bool
	}{
		// Empty inputs.

		{
			name:   "Nil_values",
			values: nil,
		},
		{
			name:   "Empty_values",
			values: []string{},
		},
		{
			name:   "Empty_header",
			values: []string{""},
		},
		{
			name:   "Whitespace_only",
			values: []string{" \t "},
		},
		{
			name:   "Empty_directives",
			values: []string{", , ,"},
		},

		// Exact directive recognition.

		{
			name:   "Exact_directive",
			values: []string{"no-transform"},
			want:   true,
		},
		{
			name:   "Uppercase_directive",
			values: []string{"NO-TRANSFORM"},
			want:   true,
		},
		{
			name:   "Mixed_case_directive",
			values: []string{"No-TrAnSfOrM"},
			want:   true,
		},
		{
			name:   "Surrounding_whitespace",
			values: []string{" \tno-transform\t "},
			want:   true,
		},

		// Multiple directives.

		{
			name:   "First_directive",
			values: []string{"no-transform, private"},
			want:   true,
		},
		{
			name:   "Middle_directive",
			values: []string{"private, no-transform, no-store"},
			want:   true,
		},
		{
			name:   "Last_directive",
			values: []string{"private, no-transform"},
			want:   true,
		},
		{
			name:   "Repeated_directive",
			values: []string{"no-transform, no-transform"},
			want:   true,
		},
		{
			name:   "Directive_without_spaces",
			values: []string{"private,no-transform,no-store"},
			want:   true,
		},
		{
			name:   "Directive_among_empty_elements",
			values: []string{", , no-transform, ,"},
			want:   true,
		},

		// Multiple header values.

		{
			name: "First_header_value",
			values: []string{
				"no-transform",
				"private",
			},
			want: true,
		},
		{
			name: "Last_header_value",
			values: []string{
				"private",
				"no-transform",
			},
			want: true,
		},
		{
			name: "Multiple_permitted_values",
			values: []string{
				"private",
				"no-cache",
				"max-age=3600",
			},
		},
		{
			name: "Empty_and_nonempty_values",
			values: []string{
				"",
				"private",
				"",
				"no-transform",
			},
			want: true,
		},

		// Similar names and ordinary directives.

		{
			name:   "No_cache",
			values: []string{"no-cache"},
		},
		{
			name:   "No_store",
			values: []string{"no-store"},
		},
		{
			name:   "Prefixed_name",
			values: []string{"x-no-transform"},
		},
		{
			name:   "Suffixed_name",
			values: []string{"no-transform-extra"},
		},
		{
			name:   "Unhyphenated_name",
			values: []string{"notransform"},
		},
		{
			name:   "Unquoted_argument",
			values: []string{"custom=no-transform"},
		},

		// Quoted values.

		{
			name:   "Quoted_argument",
			values: []string{`custom="no-transform"`},
		},
		{
			name:   "Quoted_comma",
			values: []string{`custom="value, no-transform"`},
		},
		{
			name:   "Multiple_quoted_commas",
			values: []string{`custom="a, no-transform, b"`},
		},
		{
			name: "Quoted_value_followed_by_directive",
			values: []string{
				`custom="a, b", no-transform`,
			},
			want: true,
		},
		{
			name: "Quoted_value_followed_by_permitted_directive",
			values: []string{
				`custom="a, b", no-cache`,
			},
		},
		{
			name: "Multiple_quoted_values",
			values: []string{
				`custom="a,b", other="no-transform"`,
			},
		},
		{
			name:   "Empty_quoted_value",
			values: []string{`custom="", no-transform`},
			want:   true,
		},
		{
			name: "Equals_inside_quoted_value",
			values: []string{
				`custom="name=no-transform"`,
			},
		},

		// Escaped characters.

		{
			name: "Escaped_quote",
			values: []string{
				`custom="a\", no-transform"`,
			},
		},
		{
			name: "Escaped_quote_then_directive",
			values: []string{
				`custom="a\"b", no-transform`,
			},
			want: true,
		},
		{
			name: "Escaped_backslash",
			values: []string{
				`custom="a\\", no-transform`,
			},
			want: true,
		},
		{
			name: "Escaped_comma",
			values: []string{
				`custom="a\, no-transform"`,
			},
		},
		{
			name: "Multiple_escaped_characters",
			values: []string{
				`custom="a\\\"b, no-transform"`,
			},
		},
		{
			name: "Escaped_character_then_permitted_directive",
			values: []string{
				`custom="a\"b", no-store`,
			},
		},

		// Unterminated quoted values.

		{
			name:   "Unterminated_quote",
			values: []string{`custom="abc`},
			want:   true,
		},
		{
			name:   "Unterminated_escape",
			values: []string{`custom="abc\`},
			want:   true,
		},
		{
			name: "Escaped_closing_quote",
			values: []string{
				`custom="abc\"`,
			},
			want: true,
		},
		{
			name: "Malformed_later_header_value",
			values: []string{
				"private",
				`custom="abc`,
			},
			want: true,
		},
		{
			name: "Malformed_earlier_header_value",
			values: []string{
				`custom="abc`,
				"private",
			},
			want: true,
		},

		// Unexpected no-transform arguments.

		{
			name:   "Boolean_argument",
			values: []string{"no-transform=true"},
			want:   true,
		},
		{
			name:   "False_argument",
			values: []string{"no-transform=false"},
			want:   true,
		},
		{
			name:   "Empty_argument",
			values: []string{"no-transform="},
			want:   true,
		},
		{
			name:   "Quoted_argument_on_directive",
			values: []string{`no-transform="false"`},
			want:   true,
		},
		{
			name:   "Whitespace_before_equals",
			values: []string{"no-transform = true"},
			want:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var originalValues []string

			if tt.values != nil {
				originalValues = make(
					[]string,
					len(tt.values),
				)

				copy(originalValues, tt.values)
			}

			actual := hasNoTransformDirective(tt.values)

			if actual != tt.want {
				t.Errorf(
					"values %q: expected %t, got %t",
					tt.values,
					tt.want,
					actual,
				)
			}

			if !reflect.DeepEqual(
				originalValues,
				tt.values,
			) {
				t.Error("original header values were modified")
			}
		})
	}
}

func TestValidateHTTPTransformationEligibility(t *testing.T) {
	tests := []struct {
		name           string
		nilResponse    bool
		nilRequest     bool
		responseHeader http.Header
		requestHeader  http.Header
		trailer        http.Header
		wantError      string
	}{
		// Response and request existence.

		{
			name:        "Nil_response",
			nilResponse: true,
			wantError:   "HTTP response is nil",
		},
		{
			name:       "Nil_request",
			nilRequest: true,
			wantError:  "associated HTTP request is nil",
		},

		// Ordinary responses.

		{
			name: "Nil_header_maps",
		},
		{
			name:           "Empty_header_maps",
			responseHeader: http.Header{},
			requestHeader:  http.Header{},
		},
		{
			name: "Ordinary_response",
			responseHeader: http.Header{
				"Content-Type": {"application/json"},
			},
		},
		{
			name: "Unrelated_headers",
			responseHeader: http.Header{
				"X-Upstream-Metadata": {"preserve-me"},
				"X-Request-Id":        {"request-123"},
			},
		},

		// Response Cache-Control.

		{
			name: "Response_no_transform",
			responseHeader: http.Header{
				"Cache-Control": {"no-transform"},
			},
			wantError: "response Cache-Control prohibits transformation",
		},
		{
			name: "Response_multiple_cache_directives",
			responseHeader: http.Header{
				"Cache-Control": {
					"private, no-transform",
				},
			},
			wantError: "response Cache-Control prohibits transformation",
		},
		{
			name: "Response_multiple_cache_values",
			responseHeader: http.Header{
				"Cache-Control": {
					"private",
					"no-transform",
				},
			},
			wantError: "response Cache-Control prohibits transformation",
		},
		{
			name: "Response_malformed_cache_control",
			responseHeader: http.Header{
				"Cache-Control": {`custom="abc`},
			},
			wantError: "response Cache-Control prohibits transformation",
		},
		{
			name: "Response_permitted_cache_directives",
			responseHeader: http.Header{
				"Cache-Control": {
					"private, no-store, no-cache",
				},
			},
		},
		{
			name: "Response_quoted_directive",
			responseHeader: http.Header{
				"Cache-Control": {
					`custom="a, no-transform"`,
				},
			},
		},

		// Request Cache-Control.

		{
			name: "Request_no_transform",
			requestHeader: http.Header{
				"Cache-Control": {"no-transform"},
			},
			wantError: "request Cache-Control prohibits transformation",
		},
		{
			name: "Request_multiple_cache_values",
			requestHeader: http.Header{
				"Cache-Control": {
					"no-cache",
					"NO-TRANSFORM",
				},
			},
			wantError: "request Cache-Control prohibits transformation",
		},
		{
			name: "Request_malformed_cache_control",
			requestHeader: http.Header{
				"Cache-Control": {`custom="abc`},
			},
			wantError: "request Cache-Control prohibits transformation",
		},
		{
			name: "Request_permitted_cache_directives",
			requestHeader: http.Header{
				"Cache-Control": {
					"no-cache, no-store",
				},
			},
		},
		{
			name: "Request_quoted_directive",
			requestHeader: http.Header{
				"Cache-Control": {
					`custom="no-transform"`,
				},
			},
		},

		// HTTP message signatures.

		{
			name: "Signature_header",
			responseHeader: http.Header{
				"Signature": {"sig1=:example:"},
			},
			wantError: `response contains incompatible header "Signature"`,
		},
		{
			name: "Empty_signature_header",
			responseHeader: http.Header{
				"Signature": {""},
			},
			wantError: `response contains incompatible header "Signature"`,
		},
		{
			name: "Nil_signature_values",
			responseHeader: http.Header{
				"Signature": nil,
			},
			wantError: `response contains incompatible header "Signature"`,
		},
		{
			name: "Empty_signature_values",
			responseHeader: http.Header{
				"Signature": {},
			},
			wantError: `response contains incompatible header "Signature"`,
		},
		{
			name: "Signature_input_header",
			responseHeader: http.Header{
				"Signature-Input": {
					`sig1=("content-digest")`,
				},
			},
			wantError: `response contains incompatible header "Signature-Input"`,
		},
		{
			name: "Empty_signature_input_header",
			responseHeader: http.Header{
				"Signature-Input": {""},
			},
			wantError: `response contains incompatible header "Signature-Input"`,
		},

		// Partial representations.

		{
			name: "Content_range_header",
			responseHeader: http.Header{
				"Content-Range": {
					"bytes 0-99/200",
				},
			},
			wantError: `response contains incompatible header "Content-Range"`,
		},
		{
			name: "Empty_content_range_header",
			responseHeader: http.Header{
				"Content-Range": {""},
			},
			wantError: `response contains incompatible header "Content-Range"`,
		},

		// HTTP trailers.

		{
			name: "Announced_trailer",
			responseHeader: http.Header{
				"Trailer": {"Content-Digest"},
			},
			wantError: `response contains incompatible header "Trailer"`,
		},
		{
			name: "Empty_trailer_header",
			responseHeader: http.Header{
				"Trailer": {""},
			},
			wantError: `response contains incompatible header "Trailer"`,
		},
		{
			name: "Populated_trailer_map",
			trailer: http.Header{
				"Content-Digest": {
					"sha-256=:example:",
				},
			},
			wantError: "response contains HTTP trailers",
		},
		{
			name: "Unpopulated_trailer_value",
			trailer: http.Header{
				"Content-Digest": nil,
			},
			wantError: "response contains HTTP trailers",
		},
		{
			name: "Empty_trailer_value",
			trailer: http.Header{
				"Content-Digest": {""},
			},
			wantError: "response contains HTTP trailers",
		},
		{
			name: "Unrelated_trailer",
			trailer: http.Header{
				"X-Upstream-Metadata": {"example"},
			},
			wantError: "response contains HTTP trailers",
		},
		{
			name:    "Empty_trailer_map",
			trailer: http.Header{},
		},

		// Metadata handled by the commit helper.

		{
			name: "Removable_representation_metadata",
			responseHeader: http.Header{
				"Etag":           {`"original"`},
				"Content-Md5":    {"example"},
				"Digest":         {"example"},
				"Content-Digest": {"example"},
				"Repr-Digest":    {"example"},
				"Accept-Ranges":  {"bytes"},
				"Last-Modified":  {"Wed, 25 Nov 2026 10:00:00 GMT"},
			},
		},
		{
			name: "Chunked_transfer_encoding",
			responseHeader: http.Header{
				"Transfer-Encoding": {"chunked"},
			},
		},

		// Deterministic error precedence.

		{
			name:       "Missing_request_precedes_response_policy",
			nilRequest: true,
			responseHeader: http.Header{
				"Cache-Control": {"no-transform"},
			},
			wantError: "associated HTTP request is nil",
		},
		{
			name: "Response_policy_precedes_request_policy",
			responseHeader: http.Header{
				"Cache-Control": {"no-transform"},
			},
			requestHeader: http.Header{
				"Cache-Control": {"no-transform"},
			},
			wantError: "response Cache-Control prohibits transformation",
		},
		{
			name: "Request_policy_precedes_signature",
			requestHeader: http.Header{
				"Cache-Control": {"no-transform"},
			},
			responseHeader: http.Header{
				"Signature": {"example"},
			},
			wantError: "request Cache-Control prohibits transformation",
		},
		{
			name: "Signature_precedes_signature_input",
			responseHeader: http.Header{
				"Signature":       {"example"},
				"Signature-Input": {"example"},
			},
			wantError: `response contains incompatible header "Signature"`,
		},
		{
			name: "Signature_input_precedes_content_range",
			responseHeader: http.Header{
				"Signature-Input": {"example"},
				"Content-Range":   {"bytes 0-99/200"},
			},
			wantError: `response contains incompatible header "Signature-Input"`,
		},
		{
			name: "Content_range_precedes_trailer_header",
			responseHeader: http.Header{
				"Content-Range": {"bytes 0-99/200"},
				"Trailer":       {"Content-Digest"},
			},
			wantError: `response contains incompatible header "Content-Range"`,
		},
		{
			name: "Trailer_header_precedes_trailer_map",
			responseHeader: http.Header{
				"Trailer": {"Content-Digest"},
			},
			trailer: http.Header{
				"Content-Digest": {"example"},
			},
			wantError: `response contains incompatible header "Trailer"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const originalBody = `{"original":true}`

			var response *http.Response

			if !tt.nilResponse {
				response = &http.Response{
					Status:        "200 OK",
					StatusCode:    http.StatusOK,
					Header:        tt.responseHeader.Clone(),
					Trailer:       tt.trailer.Clone(),
					ContentLength: int64(len(originalBody)),
					Body: io.NopCloser(
						strings.NewReader(originalBody),
					),
				}

				if !tt.nilRequest {
					request, err := http.NewRequest(
						http.MethodPost,
						"http://localhost/v1/chat/completions",
						nil,
					)

					if err != nil {
						t.Fatal(err)
					}

					request.Header = tt.requestHeader.Clone()
					response.Request = request
				}
			}

			var originalResponse http.Response
			var originalRequestHeader http.Header

			if response != nil {
				originalResponse = *response

				originalResponse.Header =
					response.Header.Clone()

				originalResponse.Trailer =
					response.Trailer.Clone()

				if response.Request != nil {
					originalRequestHeader =
						response.Request.Header.Clone()
				}
			}

			err := validateHTTPTransformationEligibility(
				response,
			)

			if tt.wantError == "" {
				if err != nil {
					t.Errorf(
						"unexpected validation error: %v",
						err,
					)
				}
			} else {
				if err == nil {
					t.Errorf(
						"expected error %q, got nil",
						tt.wantError,
					)
				} else if err.Error() != tt.wantError {
					t.Errorf(
						"expected error %q, got %q",
						tt.wantError,
						err.Error(),
					)
				}
			}

			if response == nil {
				return
			}

			if response.Body != originalResponse.Body {
				t.Fatal("response body reader was replaced")
			}

			if response.Request != originalResponse.Request {
				t.Fatal("associated request was replaced")
			}

			if !reflect.DeepEqual(
				originalResponse,
				*response,
			) {
				t.Error("response was modified during validation")
			}

			if response.Request != nil {
				if !reflect.DeepEqual(
					originalRequestHeader,
					response.Request.Header,
				) {
					t.Error("request headers were modified")
				}
			}

			actualBody, err := io.ReadAll(response.Body)

			if err != nil {
				t.Fatalf("cannot read response body: %v", err)
			}

			if err := response.Body.Close(); err != nil {
				t.Fatalf("cannot close response body: %v", err)
			}

			if string(actualBody) != originalBody {
				t.Errorf(
					"response body was consumed or modified: %q",
					actualBody,
				)
			}
		})
	}
}

func assertTransformedResponse(
	t *testing.T,
	original []byte,
	transformed []byte,
	wantPositions []int,
) {
	t.Helper()

	if err := validateUniqueObjectKeys(transformed); err != nil {
		t.Fatalf("transformed JSON integrity failure: %v", err)
	}

	if err := validateRawResponse(transformed); err != nil {
		t.Fatalf("transformed response validation failure: %v", err)
	}

	decodeObject := func(
		data json.RawMessage,
	) map[string]json.RawMessage {
		t.Helper()

		var fields map[string]json.RawMessage

		if err := json.Unmarshal(data, &fields); err != nil {
			t.Fatalf("cannot decode JSON object: %v", err)
		}

		if fields == nil {
			t.Fatal("expected non-nil JSON object")
		}

		return fields
	}

	decodeChoices := func(
		data json.RawMessage,
	) []json.RawMessage {
		t.Helper()

		var choices []json.RawMessage

		if err := json.Unmarshal(data, &choices); err != nil {
			t.Fatalf("cannot decode choices: %v", err)
		}

		if choices == nil {
			t.Fatal("expected non-nil choices array")
		}

		return choices
	}

	compareJSON := func(
		level string,
		expected any,
		actual any,
	) {
		t.Helper()

		expectedJSON, err := json.Marshal(expected)
		if err != nil {
			t.Fatalf(
				"%s: cannot encode expected JSON: %v",
				level,
				err,
			)
		}

		actualJSON, err := json.Marshal(actual)
		if err != nil {
			t.Fatalf(
				"%s: cannot encode actual JSON: %v",
				level,
				err,
			)
		}

		if !bytes.Equal(expectedJSON, actualJSON) {
			t.Errorf(
				"%s changed:\nwant: %s\ngot:  %s",
				level,
				expectedJSON,
				actualJSON,
			)
		}
	}

	// ---------------------------------------------
	// Response-level assertions.
	// ---------------------------------------------

	originalFields := decodeObject(original)
	transformedFields := decodeObject(transformed)

	originalChoices := decodeChoices(
		originalFields["choices"],
	)

	transformedChoices := decodeChoices(
		transformedFields["choices"],
	)

	if len(originalChoices) != len(transformedChoices) {
		t.Fatalf(
			"choice count changed: expected %d, got %d",
			len(originalChoices),
			len(transformedChoices),
		)
	}

	delete(originalFields, "choices")
	delete(transformedFields, "choices")

	compareJSON(
		"response metadata",
		originalFields,
		transformedFields,
	)

	// ---------------------------------------------
	// Expected physical transformation positions.
	// ---------------------------------------------

	selected := make(map[int]struct{})

	for _, position := range wantPositions {
		if position < 0 || position >= len(originalChoices) {
			t.Fatalf(
				"invalid expected position: %d",
				position,
			)
		}

		if _, exists := selected[position]; exists {
			t.Fatalf(
				"duplicate expected position: %d",
				position,
			)
		}

		selected[position] = struct{}{}
	}

	// ---------------------------------------------
	// Reserve all existing native tool-call IDs.
	// ---------------------------------------------

	var originalCompletion ChatCompletion

	if err := json.Unmarshal(
		original,
		&originalCompletion,
	); err != nil {
		t.Fatalf("cannot decode original completion: %v", err)
	}

	seenIDs := make(map[string]struct{})

	for _, choice := range originalCompletion.Choices {
		for _, call := range choice.Message.ToolCalls {
			seenIDs[call.ID] = struct{}{}
		}
	}

	// ---------------------------------------------
	// Choice-level and message-level assertions.
	// ---------------------------------------------

	for position, originalChoice := range originalChoices {
		transformedChoice := transformedChoices[position]

		if _, exists := selected[position]; !exists {
			compareJSON(
				fmt.Sprintf(
					"unselected choice [%d]",
					position,
				),
				originalChoice,
				transformedChoice,
			)

			continue
		}

		beforeChoice := decodeObject(originalChoice)
		afterChoice := decodeObject(transformedChoice)

		if string(afterChoice["finish_reason"]) != `"tool_calls"` {
			t.Errorf(
				"choice [%d]: unexpected finish_reason %s",
				position,
				afterChoice["finish_reason"],
			)
		}

		beforeMessage := decodeObject(
			beforeChoice["message"],
		)

		afterMessage := decodeObject(
			afterChoice["message"],
		)

		delete(beforeChoice, "finish_reason")
		delete(afterChoice, "finish_reason")

		delete(beforeChoice, "message")
		delete(afterChoice, "message")

		compareJSON(
			fmt.Sprintf(
				"choice [%d] metadata",
				position,
			),
			beforeChoice,
			afterChoice,
		)

		// Transformed content must explicitly be null.

		if string(afterMessage["content"]) != "null" {
			t.Errorf(
				"choice [%d]: expected null content, got %s",
				position,
				afterMessage["content"],
			)
		}

		var calls []ToolCall

		if err := json.Unmarshal(
			afterMessage["tool_calls"],
			&calls,
		); err != nil {
			t.Fatalf(
				"choice [%d]: cannot decode tool calls: %v",
				position,
				err,
			)
		}

		if len(calls) != 1 {
			t.Fatalf(
				"choice [%d]: expected one tool call, got %d",
				position,
				len(calls),
			)
		}

		call := calls[0]

		// Verify the generated identifier.

		if !strings.HasPrefix(call.ID, "call_") {
			t.Errorf(
				"choice [%d]: invalid call ID prefix: %q",
				position,
				call.ID,
			)
		}

		encodedID := strings.TrimPrefix(
			call.ID,
			"call_",
		)

		decodedID, err := hex.DecodeString(encodedID)

		if err != nil ||
			len(decodedID) != 16 ||
			encodedID != strings.ToLower(encodedID) {
			t.Errorf(
				"choice [%d]: invalid generated call ID: %q",
				position,
				call.ID,
			)
		}

		if _, exists := seenIDs[call.ID]; exists {
			t.Errorf(
				"choice [%d]: duplicate tool call ID: %q",
				position,
				call.ID,
			)
		}

		seenIDs[call.ID] = struct{}{}

		// Verify the native tool-call contract.

		if call.Type != "function" {
			t.Errorf(
				"choice [%d]: invalid call type: %q",
				position,
				call.Type,
			)
		}

		if call.Function.Name != "bash" {
			t.Errorf(
				"choice [%d]: unexpected function name: %q",
				position,
				call.Function.Name,
			)
		}

		const expectedArguments = `{"command":"ls -la"}`

		if call.Function.Arguments != expectedArguments {
			t.Errorf(
				"choice [%d]: unexpected function arguments:\nwant: %s\ngot:  %s",
				position,
				expectedArguments,
				call.Function.Arguments,
			)
		}

		// Verify all unrelated message fields.

		delete(beforeMessage, "content")
		delete(afterMessage, "content")

		delete(beforeMessage, "tool_calls")
		delete(afterMessage, "tool_calls")

		compareJSON(
			fmt.Sprintf(
				"choice [%d] message metadata",
				position,
			),
			beforeMessage,
			afterMessage,
		)
	}
}
