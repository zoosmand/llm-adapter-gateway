package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
)

func inspectRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {

		if r.Method != http.MethodPost ||
			r.URL.Path != "/v1/chat/completions" {
			next.ServeHTTP(w, r)
			return
		}

		// Read and restore the original request body.
		body, err := io.ReadAll(r.Body)
		r.Body.Close()

		if err != nil {
			http.Error(w, "Cannot read request body",
				http.StatusBadRequest)
			return
		}

		r.Body = io.NopCloser(bytes.NewReader(body))

		// Decode the request.
		var completion ChatCompletionRequest

		if err := json.Unmarshal(body, &completion); err != nil {
			log.Printf("Cannot decode request: %v", err)

			next.ServeHTTP(w, r)
			return
		}

		// Attach the decoded request to the context.
		ctx := context.WithValue(
			r.Context(),
			requestContextKey,
			&completion,
		)

		// Forward the request.
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}