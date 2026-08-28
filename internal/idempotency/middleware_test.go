package idempotency_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/sangiya/idempotency-service/internal/idempotency"
	"github.com/sangiya/idempotency-service/internal/store"
)

func newMiddleware(t *testing.T) (func(http.Handler) http.Handler, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	s := store.New(client, "idem:", 5*time.Minute)
	return idempotency.Middleware(s), mr
}

func echoHandler(code int, body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	})
}

func callWith(t *testing.T, mw func(http.Handler) http.Handler, key string) *httptest.ResponseRecorder {
	t.Helper()
	calls := 0
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"id":"ord-1"}`))
	}))
	req := httptest.NewRequest(http.MethodPost, "/orders", strings.NewReader(`{}`))
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	return rr
}

func TestPassThroughWithoutKey(t *testing.T) {
	mw, _ := newMiddleware(t)
	calls := 0
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(200)
	}))
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if calls != 1 {
		t.Fatalf("expected handler called once without key, got %d", calls)
	}
}

func TestFirstRequestProcessesNormally(t *testing.T) {
	mw, _ := newMiddleware(t)
	rr := callWith(t, mw, "key-A")

	if rr.Code != 201 {
		t.Fatalf("expected 201, got %d", rr.Code)
	}
	body, _ := io.ReadAll(rr.Body)
	if string(body) != `{"id":"ord-1"}` {
		t.Fatalf("unexpected body: %s", body)
	}
	if rr.Header().Get("Idempotent-Replayed") == "true" {
		t.Fatal("first request should not be marked as replayed")
	}
}

func TestSecondRequestReplaysStoredResponse(t *testing.T) {
	mw, _ := newMiddleware(t)
	calls := 0
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"id":"ord-2"}`))
	}))

	makeReq := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.Header.Set("Idempotency-Key", "key-B")
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		return rr
	}

	first := makeReq()
	second := makeReq()

	if first.Code != 201 || second.Code != 201 {
		t.Fatalf("expected 201 both times; got %d and %d", first.Code, second.Code)
	}
	if calls != 1 {
		t.Fatalf("handler should be called once; got %d", calls)
	}
	if second.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatal("second response should be marked as replayed")
	}
}

func TestDifferentKeysInvokeHandlerSeparately(t *testing.T) {
	mw, _ := newMiddleware(t)
	calls := 0
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(200)
	}))

	for _, key := range []string{"key-C", "key-D", "key-E"} {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.Header.Set("Idempotency-Key", key)
		handler.ServeHTTP(httptest.NewRecorder(), req)
	}
	if calls != 3 {
		t.Fatalf("expected 3 handler calls for 3 different keys, got %d", calls)
	}
}

func TestHandlerPassthrough(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	s := store.New(client, "idem:", 5*time.Minute)
	mw := idempotency.Middleware(s)

	handler := mw(echoHandler(200, `{"ok":true}`))
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != 200 {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
}
