package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMonitored(t *testing.T) {
	h := monitored(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail" {
			w.WriteHeader(503)
			return
		}
		w.Write([]byte("ok"))
	}), nil, nil)
	for _, path := range []string{"/?secret=private", "/fail", "/metrics", "/metrics"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if path != "/metrics" {
			continue
		}
		body := w.Body.String()
		for _, line := range []string{`service_http_requests_total{status="2xx"} 1`, `service_http_requests_total{status="5xx"} 1`, `service_http_duration_seconds_bucket{le="+Inf"} 2`, "service_http_duration_seconds_count 2", "service_http_active 0"} {
			if !strings.Contains(body, line+"\n") {
				t.Errorf("missing %s", line)
			}
		}
		if strings.Contains(body, "private") {
			t.Error("query string in metrics")
		}
	}
}
