package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"service-center/interface/backend"
)

func callAPI(t *testing.T, api *businessAPI, method, path, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	api.routes().Dispatch(response, request)
	if response.Code != status {
		t.Fatalf("%s %s: %d %s", method, path, response.Code, response.Body)
	}
	if status >= 400 {
		var envelope struct {
			Error backend.APIError `json:"error"`
		}
		mustAPI(t, json.Unmarshal(response.Body.Bytes(), &envelope))
		if envelope.Error.Code == "" || envelope.Error.Message == "" {
			t.Fatalf("invalid error: %s", response.Body)
		}
	}
	return response
}

// Входные ошибки проверяются до обращения к хранилищам: подключений здесь нет.
func TestAPIValidation(t *testing.T) {
	tests := []struct {
		name, method, path, body string
		status                   int
	}{
		{"missing ID", "POST", "/api/queue/enqueue", `{"priority":1}`, 400},
		{"negative ID", "POST", "/api/queue/enqueue", `{"request_id":-1,"priority":1}`, 400},
		{"wrong ID type", "POST", "/api/queue/enqueue", `{"request_id":"1","priority":1}`, 400},
		{"fractional ID", "POST", "/api/queue/enqueue", `{"request_id":1.5,"priority":1}`, 400},
		{"priority outside range", "POST", "/api/queue/enqueue", `{"request_id":1,"priority":6}`, 400},
		{"unknown field", "POST", "/api/queue/enqueue", `{"request_id":1,"priority":1,"extra":true}`, 400},
		{"broken JSON", "POST", "/api/queue/enqueue", `{`, 400},
		{"two JSON values", "POST", "/api/queue/enqueue", `{} {}`, 400},
		{"null", "POST", "/api/queue/claim", `null`, 400},
		{"empty body", "POST", "/api/queue/claim", ``, 400},
		{"missing employee", "POST", "/api/queue/claim", `{}`, 400},
		{"oversized body", "POST", "/api/queue/claim", strings.Repeat(" ", 1<<20) + `{}`, 413},
		{"missing dates", "GET", "/api/reports/payments", ``, 400},
		{"invalid calendar date", "GET", "/api/reports/payments?from=2026-02-30&to=2026-03-10", ``, 400},
		{"zero year", "GET", "/api/reports/payments?from=0000-01-01&to=0000-02-01", ``, 400},
		{"reversed period", "GET", "/api/reports/payments?from=2026-03-10&to=2026-03-01", ``, 400},
		{"too long period", "GET", "/api/reports/payments?from=2025-01-01&to=2027-01-01", ``, 400},
		{"invalid limit", "GET", "/api/reports/repair-progress?limit=101", ``, 400},
		{"empty limit", "GET", "/api/reports/repair-progress?limit=", ``, 400},
		{"repeated query", "GET", "/api/reports/repair-progress?limit=1&limit=2", ``, 400},
		{"unknown query", "GET", "/api/reports/compatibility?extra=1", ``, 400},
		{"unknown route", "GET", "/missing", ``, 404},
		{"wrong method", "DELETE", "/api/queue/claim", ``, 405},
		{"OpenAPI method", "POST", "/openapi.yaml", ``, 405},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			callAPI(t, &businessAPI{}, test.method, test.path, test.body, test.status)
		})
	}
	t.Run("content type", func(t *testing.T) {
		response := httptest.NewRecorder()
		request := httptest.NewRequest("POST", "/api/queue/claim", strings.NewReader(`{}`))
		(&businessAPI{}).routes().Dispatch(response, request)
		if response.Code != 415 {
			t.Fatalf("status=%d", response.Code)
		}
	})
}

// Только отдельные тестовые БД и пустая очередь: тест добавляет демонстрационные данные.
func TestAPIIntegration(t *testing.T) {
	if os.Getenv("API_INTEGRATION") != "1" {
		t.Skip("set API_INTEGRATION=1 with dedicated test databases and Redis")
	}
	ctx := context.Background()
	pg, err := sql.Open("postgres", os.Getenv("DATABASE_URL"))
	mustAPI(t, err)
	defer pg.Close()
	mustAPI(t, pg.PingContext(ctx))
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(os.Getenv("MONGODB_URI")))
	mustAPI(t, err)
	defer client.Disconnect(ctx)
	database := os.Getenv("MONGO_APP_DATABASE")
	if database == "" {
		t.Fatal("set MONGO_APP_DATABASE to a test database")
	}
	db := client.Database(database)
	mustAPI(t, createBaselineIndexes(ctx, db))
	queue, err := openTaskQueue()
	mustAPI(t, err)
	defer queue.Close()
	if count, err := queue.client.ZCard(ctx, taskQueueKey).Result(); err != nil || count != 0 {
		t.Fatalf("test requires an empty queue: count=%d error=%v", count, err)
	}
	// Используем тот же генератор, что и при ручной демонстрации.
	output, err := exec.Command("python3", "../api/seed_demo.py").CombinedOutput()
	if err != nil {
		t.Fatalf("seed: %v: %s", err, output)
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	var ids struct {
		RequestID  int64 `json:"request_id"`
		EmployeeID int64 `json:"employee_id"`
	}
	mustAPI(t, json.Unmarshal([]byte(lines[len(lines)-1]), &ids))
	defer queue.client.Del(ctx, taskKeyPrefix+strconvID(ids.RequestID))
	defer queue.client.ZRem(ctx, taskQueueKey, strconvID(ids.RequestID))

	api := &businessAPI{pg: pg, mongo: db, cache: openReportCache(database)}
	if api.cache == nil {
		t.Fatal("REDIS_URL is required")
	}
	defer api.cache.client.Close()
	mustAPI(t, invalidateCompatibilityCache(ctx, database))
	check := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return callAPI(t, api, method, path, body, status)
	}
	check("POST", "/api/queue/enqueue", `{"request_id":9223372036854775807,"priority":1}`, 404)
	check("POST", "/api/queue/claim", `{"employee_id":9223372036854775807}`, 404)
	var cancelledID int64
	if err := pg.QueryRowContext(ctx, `
		INSERT INTO request(equipment_id, description)
		SELECT equipment_id, 'Cancelled API fixture' FROM request WHERE id=$1 RETURNING id`,
		ids.RequestID).Scan(&cancelledID); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.ExecContext(ctx, "UPDATE request SET status='Отменена' WHERE id=$1", cancelledID); err != nil {
		t.Fatal(err)
	}
	check("POST", "/api/queue/enqueue", `{"request_id":`+strconvID(cancelledID)+`,"priority":1}`, 409)
	if _, err := pg.ExecContext(ctx, "UPDATE employee SET specialization='Оператор' WHERE id=$1", ids.EmployeeID); err != nil {
		t.Fatal(err)
	}
	check("POST", "/api/queue/claim", `{"employee_id":`+strconvID(ids.EmployeeID)+`}`, 409)
	if _, err := pg.ExecContext(ctx, "UPDATE employee SET specialization='Мастер' WHERE id=$1", ids.EmployeeID); err != nil {
		t.Fatal(err)
	}
	var queueInput = `{"request_id":` + strconvID(ids.RequestID) + `,"priority":1}`
	check("POST", "/api/queue/enqueue", queueInput, 201)
	check("POST", "/api/queue/enqueue", queueInput, 409)
	load := check("GET", "/api/reports/queue-load", "", 200)
	if !strings.Contains(load.Body.String(), `"pending_total":1`) {
		t.Fatal(load.Body)
	}
	check("POST", "/api/queue/claim", `{"employee_id":`+strconvID(ids.EmployeeID)+`}`, 200)
	check("POST", "/api/queue/claim", `{"employee_id":`+strconvID(ids.EmployeeID)+`}`, 409)
	var assignedEmployee int64
	if err := pg.QueryRowContext(ctx, `
		SELECT employee_id FROM master_assignment WHERE request_id=$1 AND is_active`,
		ids.RequestID).Scan(&assignedEmployee); err != nil || assignedEmployee != ids.EmployeeID {
		t.Fatalf("PostgreSQL assignment: employee=%d error=%v", assignedEmployee, err)
	}
	afterClaim := check("GET", "/api/reports/queue-load", "", 200)
	if !strings.Contains(afterClaim.Body.String(), `"pending_total":0`) {
		t.Fatal(afterClaim.Body)
	}
	task, err := queue.getTask(ctx, ids.RequestID)
	if err != nil || task.Status != "claimed" || task.EmployeeID != ids.EmployeeID {
		t.Fatalf("task=%+v error=%v", task, err)
	}
	for i := 0; i < 2; i++ {
		response := check("GET", "/api/reports/compatibility", "", 200)
		if !strings.Contains(response.Body.String(), `"part_count":1`) {
			t.Fatal(response.Body)
		}
	}
	payments := check("GET", "/api/reports/payments?from=2026-01-01&to=2027-01-01", "", 200)
	if !strings.Contains(payments.Body.String(), `"revenue":"100.00"`) {
		t.Fatal(payments.Body)
	}
	progress := check("GET", "/api/reports/repair-progress?limit=1", "", 200)
	for _, expected := range []string{`"work_count":1`, `"repair_count":1`, `"completed_repairs":1`, `"diagnostic_report_count":1`, `"event_count":1`} {
		if !strings.Contains(progress.Body.String(), expected) {
			t.Fatalf("missing %s: %s", expected, progress.Body)
		}
	}
	// Ошибка Redis: отчёт доступен из MongoDB, очередь возвращает контролируемый 503.
	t.Setenv("REDIS_URL", "redis://127.0.0.1:1/0")
	api.cache = openReportCache(database)
	defer api.cache.client.Close()
	check("GET", "/api/reports/compatibility", "", 200)
	check("GET", "/api/reports/queue-load", "", 503)
	// Ошибка PostgreSQL не выдаётся клиенту как SQL или строка подключения.
	brokenPG, err := sql.Open("postgres", "postgres://invalid@127.0.0.1:1/invalid?sslmode=disable&connect_timeout=1")
	mustAPI(t, err)
	defer brokenPG.Close()
	api.pg = brokenPG
	check("GET", "/api/reports/payments?from=2026-01-01&to=2027-01-01", "", 503)
	brokenMongo, err := mongo.Connect(ctx, options.Client().ApplyURI("mongodb://127.0.0.1:1").SetServerSelectionTimeout(100*time.Millisecond))
	mustAPI(t, err)
	defer brokenMongo.Disconnect(ctx)
	api.mongo, api.cache = brokenMongo.Database(database), nil
	check("GET", "/api/reports/compatibility", "", 503)
	t.Log("PASS: six endpoints, duplicate/empty queue, cache miss/hit, SQL+Mongo counts, Redis fallback and storage errors")
}

func strconvID(id int64) string {
	return strconv.FormatInt(id, 10)
}

func mustAPI(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
