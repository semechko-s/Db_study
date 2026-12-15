package backend

import (
	"net/http/httptest"
	"testing"
)

func TestAnonymousRequests(t *testing.T) {
	api := businessAPI{}
	for _, path := range []string{"me", "center", "center/action", "access", "queue/enqueue", "queue/claim", "reports/compatibility", "reports/payments", "reports/queue-load", "reports/repair-progress"} {
		for _, method := range []string{"GET", "POST"} {
			w := httptest.NewRecorder()
			api.ServeHTTP(w, httptest.NewRequest(method, "/api/"+path, nil))
			if w.Code != 401 {
				t.Errorf("%s %s: %d", method, path, w.Code)
			}
		}
	}
}

func TestRoleBoundaries(t *testing.T) {
	for _, tc := range []struct {
		role            string
		allowed, denied []string
	}{
		{operator, []string{"create", "accept", "approve", "close", "assign"}, []string{"access", "staff", "diagnose", "reserve", "ready"}},
		{technician, []string{"claim", "diagnose", "finish", "ready"}, []string{"create", "assign", "approve", "access", "cancel", "close"}},
		{manager, []string{"staff", "part", "access", "disable"}, []string{"approve", "assign", "close", "claim", "ready"}},
	} {
		u := identity{Role: tc.role}
		for _, action := range tc.allowed {
			if !u.allows(action) {
				t.Errorf("%s cannot %s", tc.role, action)
			}
		}
		for _, action := range tc.denied {
			if u.allows(action) {
				t.Errorf("%s can %s", tc.role, action)
			}
		}
		for _, path := range []string{"/api/access", "/api/reports/payments", "/api/reports/repair-progress"} {
			if u.route(path) != (u.Role == manager) {
				t.Errorf("%s unexpected access for %s", tc.role, path)
			}
		}
	}
}

func TestPublicFrontend(t *testing.T) {
	handler := New(nil, nil)
	for _, path := range []string{"/", "/app.js", "/style.css"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || w.Body.Len() == 0 {
			t.Errorf("%s: %d, %d bytes", path, w.Code, w.Body.Len())
		}
	}
}
