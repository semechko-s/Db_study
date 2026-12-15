package backend

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCenterValidation(t *testing.T) {
	for _, c := range []command{{Action: "create"}, {Action: "staff", Name: "Иван", Role: "?"}, {Action: "part", Name: "Блок", Price: "-1"}} {
		if c.apply(nil) == nil {
			t.Fatal("invalid command accepted")
		}
	}
}

func TestCenterLifecycle(t *testing.T) {
	dsn := os.Getenv("CENTER_TEST_DSN")
	if dsn == "" {
		t.Skip("set CENTER_TEST_DSN to run PostgreSQL integration test")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	run := func(q string) {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	run("CREATE SCHEMA center_test")
	defer run("DROP SCHEMA center_test CASCADE")
	run("SET search_path= center_test")
	files, _ := filepath.Glob("../../migrations/*.up.sql")
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		run(string(b))
	}
	api := New(db, Routes{"/api/queue/claim": {Method: "POST", Status: 200, Handle: ClaimHandler(func(*http.Request, int64) (any, error) {
		t.Fatal("unapproved claim reached the queue")
		return nil, nil
	})}})
	hash, err := hashPassword("manager", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO center_account(login,password_hash) VALUES('manager',$1)", hash); err != nil {
		t.Fatal(err)
	}
	var session *http.Cookie
	call := func(path, body string, code int) *httptest.ResponseRecorder {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		r := httptest.NewRequest(method, "/api/"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if session != nil {
			r.AddCookie(session)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return w
	}
	login := func(name string) *http.Cookie {
		return call("login", `{"login":"`+name+`","password":"test-password"}`, 200).Result().Cookies()[0]
	}
	post := func(body string, code int) { t.Helper(); call("center/action", body, code) }
	call("center", "", 401)
	call("login", `{"login":"manager","password":"invalid"}`, 401)
	boss := login("manager")
	session = boss
	post(`{"action":"staff","name":"Иван","role":"Мастер"}`, 200)
	post(`{"action":"part","name":"Экран","price":"300","quantity":1}`, 200)
	post(`{"action":"staff","name":"Анна","role":"Оператор"}`, 200)
	call("access", `{"employee":1,"login":"tech","password":"test-password"}`, 200)
	call("access", `{"employee":2,"login":"operator","password":"test-password"}`, 200)
	tech, op := login("tech"), login("operator")
	session = op
	call("reports/payments", "", 403)
	call("access", `{"employee":1,"disable":true}`, 403)
	post(`{"action":"staff","name":"Анна","role":"Оператор"}`, 403)
	post(`{"action":"create","name":"Елена","phone":"123","type":"Телефон","model":"X","manufacturer":"A","description":"Дисплей"}`, 200)
	post(`{"action":"accept","id":1,"old":"Создана"}`, 200)
	session = tech
	call("queue/claim", `{"employee_id":2}`, 403)
	if strings.Contains(call("center", "", 200).Body.String(), "Дисплей") {
		t.Fatal("unassigned request visible")
	}
	post(`{"action":"start","id":1,"old":"Принята"}`, 403)
	session = op
	post(`{"action":"assign","id":1,"old":"Принята","master":1}`, 200)
	session = tech
	snapshot := call("center", "", 200).Body.String()
	if strings.Contains(snapshot, "Елена") || !strings.Contains(snapshot, "Дисплей") {
		t.Fatal("master visibility")
	}
	post(`{"action":"start","id":1,"old":"Принята"}`, 200)
	post(`{"action":"diagnose","id":1,"old":"На диагностике","description":"Матрица","cost":"100","price":"500","reason":"CLIENT_APPROVAL"}`, 200)
	session = op
	post(`{"action":"approve","id":1,"old":"Ожидание","method":"Телефон"}`, 200)
	session = tech
	post(`{"action":"revise","id":1,"old":"В ремонте","price":"600"}`, 200)
	session = op
	post(`{"action":"approve","id":1,"old":"Ожидание","method":"Лично"}`, 200)
	session = tech
	post(`{"action":"repair","id":1,"old":"В ремонте","cost":"600","description":"Замена"}`, 200)
	post(`{"action":"reserve","id":1,"old":"В ремонте","repair":1,"part":1,"quantity":2}`, 400)
	post(`{"action":"reserve","id":1,"old":"В ремонте","repair":1,"part":1,"quantity":1}`, 200)
	post(`{"action":"release","id":1,"old":"В ремонте","repair":1,"part":1}`, 200)
	post(`{"action":"reserve","id":1,"old":"В ремонте","repair":1,"part":1,"quantity":1}`, 200)
	post(`{"action":"ready","id":1,"old":"В ремонте"}`, 400)
	post(`{"action":"finish","id":1,"old":"В ремонте","repair":1,"description":"Готово"}`, 200)
	post(`{"action":"ready","id":1,"old":"В ремонте"}`, 200)
	session = op
	post(`{"action":"close","id":1,"old":"Готова","method":"Карта"}`, 200)
	session = boss
	call("access", `{"employee":1,"disable":true}`, 200)
	session = tech
	call("center", "", 401)
	session = boss
	w := call("center", "", 200)
	call("logout", "{}", 200)
	call("center", "", 401)
	if w.Code != 200 || !strings.Contains(strings.ReplaceAll(w.Body.String(), " ", ""), `"amount":1000.00`) {
		t.Fatal(w.Body.String())
	}
}
