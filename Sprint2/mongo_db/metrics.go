package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

type responseStatus struct {
	http.ResponseWriter
	code int
}

func (s *responseStatus) WriteHeader(code int) {
	if s.code == 0 {
		s.code = code
		s.ResponseWriter.WriteHeader(code)
	}
}

func (s *responseStatus) Write(p []byte) (int, error) {
	if s.code == 0 {
		s.WriteHeader(http.StatusOK)
	}
	return s.ResponseWriter.Write(p)
}

var durationLimits = [...]float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 15}

type httpStats struct {
	classes [6]uint64
	buckets [len(durationLimits) + 1]uint64
	elapsed time.Duration
	active  int
}

func monitored(next http.Handler, pg *sql.DB, monitor *redis.Client) http.Handler {
	var mu sync.Mutex
	var stats httpStats
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/metrics" {
			mu.Lock()
			snapshot := stats
			mu.Unlock()
			w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
			snapshot.write(w)
			if pg != nil {
				pool := pg.Stats()
				metric(w, "service_sql_in_use", "gauge", "Busy SQL connections.", pool.InUse)
				metric(w, "service_sql_idle", "gauge", "Idle SQL connections.", pool.Idle)
			}
			if monitor != nil {
				writeRedisMetrics(w, r, monitor)
			}
			return
		}
		start := time.Now()
		mu.Lock()
		stats.active++
		mu.Unlock()
		s := &responseStatus{ResponseWriter: w}
		defer func() {
			d := time.Since(start)
			code := s.code
			if code == 0 {
				code = 500
			}
			mu.Lock()
			defer mu.Unlock()
			stats.active--
			if code >= 100 && code < 600 {
				stats.classes[code/100]++
			}
			stats.elapsed += d
			i := 0
			for i < len(durationLimits) && d.Seconds() > durationLimits[i] {
				i++
			}
			stats.buckets[i]++
		}()
		next.ServeHTTP(s, r)
		if s.code == 0 {
			s.code = 200
		}
	})
}

func metric(w http.ResponseWriter, name, kind, help string, value any) {
	fmt.Fprintf(w, "# HELP %[1]s %[3]s\n# TYPE %[1]s %[2]s\n%[1]s %[4]v\n", name, kind, help, value)
}

func (s httpStats) write(w http.ResponseWriter) {
	metric(w, "go_goroutines", "gauge", "Current goroutines.", runtime.NumGoroutine())
	metric(w, "service_http_active", "gauge", "Active requests excluding scrapes.", s.active)
	fmt.Fprintln(w, "# HELP service_http_requests_total Completed requests by status class.\n# TYPE service_http_requests_total counter")
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(w, "service_http_requests_total{status=\"%dxx\"} %d\n", i, s.classes[i])
	}
	fmt.Fprintln(w, "# HELP service_http_duration_seconds Request duration in seconds.\n# TYPE service_http_duration_seconds histogram")
	var n uint64
	for i, limit := range durationLimits {
		n += s.buckets[i]
		fmt.Fprintf(w, "service_http_duration_seconds_bucket{le=\"%g\"} %d\n", limit, n)
	}
	n += s.buckets[len(durationLimits)]
	fmt.Fprintf(w, "service_http_duration_seconds_bucket{le=\"+Inf\"} %d\nservice_http_duration_seconds_count %d\nservice_http_duration_seconds_sum %g\n", n, n, s.elapsed.Seconds())
}

func writeRedisMetrics(w http.ResponseWriter, r *http.Request, client *redis.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	info, err := client.Info(ctx, "clients", "memory", "stats").Result()
	up := 0
	if err == nil {
		up = 1
	}
	metric(w, "redis_up", "gauge", "Whether Redis INFO succeeded.", up)
	if err != nil {
		return
	}
	names := map[string]string{"connected_clients": "connected_clients", "used_memory": "memory_used_bytes", "total_commands_processed": "commands_processed_total", "keyspace_hits": "keyspace_hits_total", "keyspace_misses": "keyspace_misses_total", "evicted_keys": "evicted_keys_total"}
	for _, line := range strings.Split(info, "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), ":")
		name, ok := names[key]
		if !ok {
			continue
		}
		kind := "gauge"
		if strings.HasSuffix(name, "_total") {
			kind = "counter"
		}
		if v, err := strconv.ParseUint(value, 10, 64); err == nil {
			metric(w, "redis_"+name, kind, "Redis INFO field "+key+".", v)
		}
	}
}
