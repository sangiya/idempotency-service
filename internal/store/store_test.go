package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/sangiya/idempotency-service/internal/store"
)

func newStore(t *testing.T) (*store.Store, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	return store.New(client, "test:", 5*time.Minute), mr
}

func TestGetResponse_ReturnsNilWhenKeyAbsent(t *testing.T) {
	s, _ := newStore(t)
	resp, err := s.GetResponse(context.Background(), "absent-key")
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if resp != nil {
		t.Fatalf("expected nil response, got %+v", resp)
	}
}

func TestTryLock_GrantsLockOnFirstCall(t *testing.T) {
	s, _ := newStore(t)
	acquired, err := s.TryLock(context.Background(), "key-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !acquired {
		t.Fatal("expected lock to be acquired")
	}
}

func TestTryLock_RejectsSecondCaller(t *testing.T) {
	s, _ := newStore(t)
	_, _ = s.TryLock(context.Background(), "key-2")
	_, err := s.TryLock(context.Background(), "key-2")
	if !errors.Is(err, store.ErrInProgress) {
		t.Fatalf("expected ErrInProgress, got %v", err)
	}
}

func TestGetResponse_ReturnsInProgressWhileLocked(t *testing.T) {
	s, _ := newStore(t)
	_, _ = s.TryLock(context.Background(), "key-3")

	resp, err := s.GetResponse(context.Background(), "key-3")
	if !errors.Is(err, store.ErrInProgress) {
		t.Fatalf("expected ErrInProgress, got %v (resp=%v)", err, resp)
	}
}

func TestSaveResponse_StoresAndReleasesLock(t *testing.T) {
	s, _ := newStore(t)
	_, _ = s.TryLock(context.Background(), "key-4")

	expected := store.StoredResponse{
		StatusCode: 201,
		Headers:    map[string]string{"Content-Type": "application/json"},
		Body:       []byte(`{"id":"order-1"}`),
	}
	if err := s.SaveResponse(context.Background(), "key-4", expected); err != nil {
		t.Fatalf("SaveResponse error: %v", err)
	}

	resp, err := s.GetResponse(context.Background(), "key-4")
	if err != nil {
		t.Fatalf("GetResponse error: %v", err)
	}
	if resp == nil {
		t.Fatal("expected stored response, got nil")
	}
	if resp.StatusCode != 201 {
		t.Fatalf("expected status 201, got %d", resp.StatusCode)
	}
	if string(resp.Body) != `{"id":"order-1"}` {
		t.Fatalf("unexpected body: %s", resp.Body)
	}
}

func TestReleaseLock_AllowsSubsequentLock(t *testing.T) {
	s, _ := newStore(t)
	_, _ = s.TryLock(context.Background(), "key-5")
	_ = s.ReleaseLock(context.Background(), "key-5")

	acquired, err := s.TryLock(context.Background(), "key-5")
	if err != nil || !acquired {
		t.Fatalf("expected lock after release; acquired=%v err=%v", acquired, err)
	}
}

func TestSaveResponse_RespectsExpiry(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	s := store.New(client, "test:", 100*time.Millisecond)

	_, _ = s.TryLock(context.Background(), "key-6")
	_ = s.SaveResponse(context.Background(), "key-6", store.StoredResponse{StatusCode: 200})

	mr.FastForward(200 * time.Millisecond)

	resp, err := s.GetResponse(context.Background(), "key-6")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp != nil {
		t.Fatal("expected nil after expiry")
	}
}
