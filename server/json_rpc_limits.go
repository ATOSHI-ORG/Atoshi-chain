package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

const (
	// maxRequestBytes is the body limit go-ethereum's own HTTP handler applies.
	maxRequestBytes = 5 * 1024 * 1024
	// maxBatchItems is the default newer go-ethereum versions ship with. The
	// version used here runs a batch of any length.
	maxBatchItems = 1000
)

// limitBatch refuses JSON-RPC batches with more than maxBatchItems calls. The
// WebSocket server forwards its requests here, so it is covered as well.
func limitBatch(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
		if err != nil {
			status := http.StatusBadRequest
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				status = http.StatusRequestEntityTooLarge
			}
			http.Error(w, err.Error(), status)
			return
		}
		if batchExceeds(body, maxBatchItems) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32600,"message":"batch too large"}}`))
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.ContentLength = int64(len(body))
		next.ServeHTTP(w, r)
	})
}

// batchExceeds reports whether body is a JSON array of more than limit items.
// It stops at the first item over the limit. Malformed input is left for the RPC
// server to report.
func batchExceeds(body []byte, limit int) bool {
	dec := json.NewDecoder(bytes.NewReader(body))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return false
	}
	for n := 0; dec.More(); n++ {
		if n == limit {
			return true
		}
		var item json.RawMessage
		if err := dec.Decode(&item); err != nil {
			return false
		}
	}
	return false
}
