// Package store manages idempotency key lifecycle in Redis.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	statusProcessing = "processing"
	lockTTL          = 30 * time.Second
)

// ErrInProgress is returned when an identical request is currently being processed.
var ErrInProgress = errors.New("idempotent request is in progress")

// StoredResponse is the payload persisted against an idempotency key.
type StoredResponse struct {
	StatusCode int               `json:"statusCode"`
	Headers    map[string]string `json:"headers"`
	Body       []byte            `json:"body"`
}

// Store manages idempotency keys in Redis.
type Store struct {
	client redis.Cmdable
	prefix string
	ttl    time.Duration
}

// New creates a Store using the given Redis client.
func New(client redis.Cmdable, prefix string, ttl time.Duration) *Store {
	return &Store{client: client, prefix: prefix, ttl: ttl}
}

func (s *Store) resultKey(key string) string { return s.prefix + "result:" + key }
func (s *Store) lockKey(key string) string   { return s.prefix + "lock:" + key }

// TryLock attempts to acquire a processing lock for key.
// Returns true if lock was acquired (this request should proceed).
// Returns false + ErrInProgress if another request is processing the same key.
func (s *Store) TryLock(ctx context.Context, key string) (bool, error) {
	ok, err := s.client.SetNX(ctx, s.lockKey(key), statusProcessing, lockTTL).Result()
	if err != nil {
		return false, err
	}
	if !ok {
		return false, ErrInProgress
	}
	return true, nil
}

// ReleaseLock removes the processing lock so that retries after failure can proceed.
func (s *Store) ReleaseLock(ctx context.Context, key string) error {
	return s.client.Del(ctx, s.lockKey(key)).Err()
}

// SaveResponse stores the completed response, then deletes the lock.
func (s *Store) SaveResponse(ctx context.Context, key string, resp StoredResponse) error {
	data, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	pipe := s.client.Pipeline()
	pipe.Set(ctx, s.resultKey(key), data, s.ttl)
	pipe.Del(ctx, s.lockKey(key))
	_, err = pipe.Exec(ctx)
	return err
}

// GetResponse looks up a previously stored response.
// Returns (nil, nil) when the key is not found.
// Returns (nil, ErrInProgress) when the request is still in flight.
func (s *Store) GetResponse(ctx context.Context, key string) (*StoredResponse, error) {
	// Check completed result first.
	raw, err := s.client.Get(ctx, s.resultKey(key)).Bytes()
	if err == nil {
		var resp StoredResponse
		if jsonErr := json.Unmarshal(raw, &resp); jsonErr != nil {
			return nil, jsonErr
		}
		return &resp, nil
	}
	if !errors.Is(err, redis.Nil) {
		return nil, err
	}

	// Check if another goroutine/process is still working on it.
	exists, err := s.client.Exists(ctx, s.lockKey(key)).Result()
	if err != nil {
		return nil, err
	}
	if exists > 0 {
		return nil, ErrInProgress
	}

	return nil, nil
}
