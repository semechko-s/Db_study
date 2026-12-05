package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	reportCacheTTL     = 5 * time.Minute
	reportCacheTimeout = 250 * time.Millisecond
)

type reportCache struct {
	client *redis.Client
	key    string
}

func openReportCache(database string) *reportCache {
	uri := os.Getenv("REDIS_URL")
	if uri == "" {
		return nil
	}
	options, err := redis.ParseURL(uri)
	if err != nil {
		log.Print("compatibility cache bypass: invalid REDIS_URL")
		return nil
	}
	options.MaxRetries = -1
	options.DialTimeout = reportCacheTimeout
	options.ContextTimeoutEnabled = true
	return &reportCache{
		client: redis.NewClient(options),
		key:    "db-study:" + os.Getenv("REDIS_CACHE_NAMESPACE") + ":" + database + ":compatibility-report:v1",
	}
}

type compatibilityCache interface {
	get(context.Context) ([]byte, error)
	set(context.Context, []byte) error
}

func (cache *reportCache) get(ctx context.Context) ([]byte, error) {
	return cache.client.Get(ctx, cache.key).Bytes()
}

func (cache *reportCache) set(ctx context.Context, data []byte) error {
	return cache.client.Set(ctx, cache.key, data, reportCacheTTL).Err()
}

func cachedCompatibilityReport(ctx context.Context, cache compatibilityCache, load func() ([]compatibilityRow, error)) ([]compatibilityRow, error) {
	readCtx, cancel := context.WithTimeout(ctx, reportCacheTimeout)
	data, err := cache.get(readCtx)
	cancel()
	var rows []compatibilityRow
	switch {
	case err == nil && json.Unmarshal(data, &rows) == nil && rows != nil:
		log.Print("compatibility cache hit")
		return rows, nil
	case err == nil:
		log.Print("compatibility cache miss: invalid JSON payload")
	case errors.Is(err, redis.Nil):
		log.Print("compatibility cache miss")
	default:
		log.Printf("compatibility cache bypass: Redis GET failed: %v", err)
		return load()
	}

	rows, err = load()
	if err != nil {
		return nil, err
	}
	data, err = json.Marshal(rows)
	if err != nil {
		log.Printf("compatibility cache fill: %v", err)
		return rows, nil
	}
	writeCtx, cancel := context.WithTimeout(ctx, reportCacheTimeout)
	defer cancel()
	if err := cache.set(writeCtx, data); err != nil {
		log.Printf("compatibility cache fill: Redis SET failed: %v", err)
	}
	return rows, nil
}

func invalidateCompatibilityCache(ctx context.Context, database string) error {
	cache := openReportCache(database)
	if cache == nil {
		if os.Getenv("REDIS_URL") != "" {
			return errors.New("invalid REDIS_URL")
		}
		return nil
	}
	defer cache.client.Close()
	ctx, cancel := context.WithTimeout(ctx, reportCacheTimeout)
	defer cancel()
	if err := cache.client.Del(ctx, cache.key).Err(); err != nil {
		return fmt.Errorf("Redis DEL failed: %w", err)
	}
	return nil
}

func invalidateCatalogWrite(database, collection string) {
	if collection == "equipment_models" || collection == "parts_catalog" {
		if err := invalidateCompatibilityCache(context.Background(), database); err != nil {
			log.Printf("MongoDB write succeeded; compatibility cache invalidation failed: %v", err)
		}
	}
}
