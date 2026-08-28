// Package idempotency provides an HTTP middleware that enforces idempotency
// using a client-supplied Idempotency-Key header and a Redis-backed store.
package idempotency

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/sangiya/idempotency-service/internal/store"
)

const idempotencyKeyHeader = "Idempotency-Key"

// Middleware wraps an http.Handler and enforces idempotency.
func Middleware(s *store.Store) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := r.Header.Get(idempotencyKeyHeader)
			if key == "" {
				next.ServeHTTP(w, r)
				return
			}

			ctx := r.Context()

			// Check for an existing response.
			existing, err := s.GetResponse(ctx, key)
			if err != nil {
				if errors.Is(err, store.ErrInProgress) {
					http.Error(w, "request in progress, retry after a moment", http.StatusConflict)
					return
				}
				http.Error(w, "idempotency store error", http.StatusInternalServerError)
				return
			}
			if existing != nil {
				replayResponse(w, existing)
				return
			}

			// Acquire lock so concurrent retries don't double-process.
			_, lockErr := s.TryLock(ctx, key)
			if lockErr != nil {
				if errors.Is(lockErr, store.ErrInProgress) {
					http.Error(w, "request in progress, retry after a moment", http.StatusConflict)
					return
				}
				http.Error(w, "idempotency lock error", http.StatusInternalServerError)
				return
			}

			// Capture the downstream response.
			rec := &responseRecorder{header: make(http.Header), code: http.StatusOK}
			next.ServeHTTP(rec, r)

			resp := store.StoredResponse{
				StatusCode: rec.code,
				Body:       rec.body.Bytes(),
				Headers:    headersToMap(rec.header),
			}

			if saveErr := s.SaveResponse(ctx, key, resp); saveErr != nil {
				_ = s.ReleaseLock(context.Background(), key)
			}

			replayResponse(w, &resp)
		})
	}
}

func replayResponse(w http.ResponseWriter, resp *store.StoredResponse) {
	for k, v := range resp.Headers {
		w.Header().Set(k, v)
	}
	w.Header().Set("Idempotent-Replayed", "true")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(resp.Body)
}

func headersToMap(h http.Header) map[string]string {
	m := make(map[string]string, len(h))
	for k, v := range h {
		if len(v) > 0 {
			m[k] = v[0]
		}
	}
	return m
}

// responseRecorder captures status code, headers and body.
type responseRecorder struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (r *responseRecorder) Header() http.Header        { return r.header }
func (r *responseRecorder) WriteHeader(code int)       { r.code = code }
func (r *responseRecorder) Write(b []byte) (int, error) { return io.MultiWriter(&r.body).Write(b) }
