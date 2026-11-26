package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

func commitTransformedResponse(
	response *http.Response,
	body []byte,
) {
	response.Body = io.NopCloser(
		bytes.NewReader(body),
	)

	response.ContentLength = int64(len(body))

	if response.Header == nil {
		response.Header = make(http.Header)
	}

	response.Header.Set(
		"Content-Length",
		strconv.Itoa(len(body)),
	)

	response.TransferEncoding = nil

	staleHeaders := []string{
		"Transfer-Encoding",
		"ETag",
		"Content-MD5",
		"Digest",
		"Content-Digest",
		"Repr-Digest",
		"Last-Modified",
		"Accept-Ranges",
	}

	for _, name := range staleHeaders {
		response.Header.Del(name)
	}
}

func hasNoTransformDirective(values []string) bool {
	for _, value := range values {
		start := 0
		quoted := false
		escaped := false

		for position := 0; position < len(value); position++ {
			current := value[position]

			if escaped {
				escaped = false
				continue
			}

			if quoted {
				switch current {
				case '\\':
					escaped = true
				case '"':
					quoted = false
				}

				continue
			}

			switch current {
			case '"':
				quoted = true

			case ',':
				directive := value[start:position]

				if isNoTransformDirective(directive) {
					return true
				}

				start = position + 1
			}
		}

		if quoted || escaped {
			// Malformed quoted value:
			// conservatively prohibit transformation.
			return true
		}

		if isNoTransformDirective(value[start:]) {
			return true
		}
	}

	return false
}

func isNoTransformDirective(directive string) bool {
	name, _, _ := strings.Cut(directive, "=")

	return strings.EqualFold(
		strings.TrimSpace(name),
		"no-transform",
	)
}

func validateHTTPTransformationEligibility(
	response *http.Response,
) error {
	if response == nil {
		return fmt.Errorf("HTTP response is nil")
	}

	if response.Request == nil {
		return fmt.Errorf("associated HTTP request is nil")
	}

	if hasNoTransformDirective(
		response.Header.Values("Cache-Control"),
	) {
		return fmt.Errorf(
			"response Cache-Control prohibits transformation",
		)
	}

	if hasNoTransformDirective(
		response.Request.Header.Values("Cache-Control"),
	) {
		return fmt.Errorf(
			"request Cache-Control prohibits transformation",
		)
	}

	incompatibleHeaders := []string{
		"Signature",
		"Signature-Input",
		"Content-Range",
		"Trailer",
	}

	for _, name := range incompatibleHeaders {
		key := http.CanonicalHeaderKey(name)

		if _, exists := response.Header[key]; exists {
			return fmt.Errorf(
				"response contains incompatible header %q",
				name,
			)
		}
	}

	if len(response.Trailer) != 0 {
		return fmt.Errorf(
			"response contains HTTP trailers",
		)
	}

	return nil
}
