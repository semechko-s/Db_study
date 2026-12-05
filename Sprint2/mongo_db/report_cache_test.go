package main

import (
	"context"
	"errors"
	"testing"

	"github.com/redis/go-redis/v9"
)

type fakeReportCache struct {
	data   []byte
	getErr error
	setErr error
	writes int
}

func (cache *fakeReportCache) get(context.Context) ([]byte, error) {
	return cache.data, cache.getErr
}

func (cache *fakeReportCache) set(_ context.Context, data []byte) error {
	cache.writes++
	if cache.setErr == nil {
		cache.data = data
		cache.getErr = nil
	}
	return cache.setErr
}

func TestCachedCompatibilityReport(t *testing.T) {
	ctx := context.Background()
	cache := &fakeReportCache{getErr: redis.Nil}
	loads := 0
	load := func() ([]compatibilityRow, error) {
		loads++
		return []compatibilityRow{}, nil
	}
	for _, state := range []string{"miss", "hit", "invalid payload"} {
		if state == "invalid payload" {
			cache.data = []byte("null")
		}
		rows, err := cachedCompatibilityReport(ctx, cache, load)
		if err != nil || rows == nil || len(rows) != 0 || string(cache.data) != "[]" {
			t.Fatalf("%s: rows=%v error=%v cache=%q", state, rows, err, cache.data)
		}
	}
	if loads != 2 || cache.writes != 2 {
		t.Fatalf("loads=%d writes=%d, want 2 each", loads, cache.writes)
	}
}

func TestCompatibilityReportFailures(t *testing.T) {
	redisFailure := errors.New("Redis unavailable")
	mongoFailure := errors.New("MongoDB unavailable")
	for _, test := range []struct {
		name       string
		getErr     error
		setErr     error
		loadErr    error
		wantWrites int
	}{
		{name: "Redis unavailable", getErr: redisFailure},
		{name: "SET fails", getErr: redis.Nil, setErr: redisFailure, wantWrites: 1},
		{name: "MongoDB fails", getErr: redis.Nil, loadErr: mongoFailure},
	} {
		t.Run(test.name, func(t *testing.T) {
			cache := &fakeReportCache{getErr: test.getErr, setErr: test.setErr}
			rows, err := cachedCompatibilityReport(context.Background(), cache, func() ([]compatibilityRow, error) {
				return []compatibilityRow{{Model: "demo", PartCount: 2}}, test.loadErr
			})
			if !errors.Is(err, test.loadErr) || cache.writes != test.wantWrites {
				t.Fatalf("error=%v writes=%d", err, cache.writes)
			}
			if test.loadErr == nil && (len(rows) != 1 || rows[0].PartCount != 2) {
				t.Fatalf("expected source rows, got %v", rows)
			}
		})
	}
}
