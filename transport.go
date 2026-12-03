package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

type protectiveTransport struct {
	next http.RoundTripper
}

var _ http.RoundTripper = (*protectiveTransport)(nil)

func (t *protectiveTransport) RoundTrip(
	request *http.Request,
) (*http.Response, error) {
	if request == nil {
		return nil, fmt.Errorf("HTTP request is nil")
	}

	response, err := t.next.RoundTrip(request)

	if err != nil {
		return response, err
	}

	if response == nil {
		return nil, fmt.Errorf(
			"upstream transport returned a nil response without an error",
		)
	}

	// Reject responses that cannot safely be forwarded.
	if err := validateOriginalResponseForwarding(response); err != nil {
		if response.Body != nil {
			response.Body.Close()
		}

		return nil, err
	}

	// Protect representations that must not be transformed.
	if err := validateOriginalResponseProtection(response); err != nil {
		attachResponseProtection(
			response,
			request,
			err.Error(),
		)
	}

	return response, nil
}

func validateOriginalResponseProtection(
	response *http.Response,
) error {
	if response == nil {
		return fmt.Errorf("HTTP response is nil")
	}

	if response.Uncompressed {
		return fmt.Errorf(
			"upstream response automatically decompressed",
		)
	}

	for _, value := range response.Header.Values(
		"Content-Encoding",
	) {
		if value != "" {
			return fmt.Errorf(
				"upstream Content-Encoding=%q",
				value,
			)
		}
	}

	if hasNoTransformDirective(
		response.Header.Values("Cache-Control"),
	) {
		return fmt.Errorf(
			"original response Cache-Control prohibits transformation",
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
				"original response contains incompatible header %q",
				name,
			)
		}
	}

	if len(response.Trailer) != 0 {
		return fmt.Errorf(
			"original response contains HTTP trailers",
		)
	}

	return nil
}

func attachResponseProtection(
	response *http.Response,
	request *http.Request,
	reason string,
) {
	if response == nil || reason == "" {
		return
	}

	associatedRequest := response.Request

	if associatedRequest == nil {
		associatedRequest = request
	}

	if associatedRequest == nil {
		return
	}

	ctx := context.WithValue(
		associatedRequest.Context(),
		responseProtectionContextKey,
		reason,
	)

	response.Request = associatedRequest.WithContext(ctx)
}

func getResponseProtection(
	response *http.Response,
) string {
	if response == nil || response.Request == nil {
		return ""
	}

	reason, _ := response.Request.Context().
		Value(responseProtectionContextKey).(string)

	return reason
}

func connectionNominatesHeader(
	header http.Header,
	name string,
) bool {
	if name == "" {
		return false
	}

	for _, value := range header.Values("Connection") {
		for _, token := range strings.Split(value, ",") {
			if strings.EqualFold(
				strings.TrimSpace(token),
				name,
			) {
				return true
			}
		}
	}

	return false
}

func validateOriginalResponseForwarding(
	response *http.Response,
) error {
	if response == nil {
		return fmt.Errorf("HTTP response is nil")
	}

	protectedHeaders := []string{
		"Content-Encoding",
		"Content-Type",
		"Content-Range",
	}

	for _, name := range protectedHeaders {
		if !connectionNominatesHeader(
			response.Header,
			name,
		) {
			continue
		}

		for _, value := range response.Header.Values(name) {
			if strings.TrimSpace(value) != "" {
				return fmt.Errorf(
					"original response contains connection-nominated representation header %q",
					name,
				)
			}
		}
	}

	return nil
}
