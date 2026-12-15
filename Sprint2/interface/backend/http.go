package backend

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"slices"
	"time"

	"service-center/interface"
)

type businessAPI struct {
	pg     *sql.DB
	routes Routes
}

type Route struct {
	Method string
	Status int
	Query  []string
	Handle func(*http.Request) (any, error)
}
type Routes map[string]Route

// New wraps both the shared RGR routes and the UI routes with session checks.
func New(pg *sql.DB, shared Routes) http.Handler {
	api := &businessAPI{pg: pg, routes: make(Routes)}
	for path, route := range shared {
		api.routes[path] = route
	}
	api.routes["/api/access"] = Route{Method: "POST", Status: 200, Handle: api.access}
	api.routes["/api/center"] = Route{Method: "GET", Status: 200, Handle: api.center}
	api.routes["/api/center/action"] = Route{Method: "POST", Status: 200, Handle: api.action}
	return api
}

var uiFiles = webui.Frontend()

func ClaimHandler(claim func(*http.Request, int64) (any, error)) func(*http.Request) (any, error) {
	return func(r *http.Request) (any, error) {
		var input struct {
			EmployeeID int64 `json:"employee_id"`
		}
		if err := DecodeAPIBody(r, &input); err != nil {
			return nil, err
		}
		if u := current(r); u.Role == technician && input.EmployeeID != u.Employee {
			return nil, forbidden()
		}
		if input.EmployeeID <= 0 {
			return nil, InvalidInput("employee_id", "Нужен положительный целый ID сотрудника")
		}
		return claim(r, input.EmployeeID)
	}
}

type APIError struct {
	Status  int               `json:"-"`
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Details map[string]string `json:"details,omitempty"`
}

func (err *APIError) Error() string { return err.Message }

func InvalidInput(field, message string) error {
	return &APIError{Status: 400, Code: "validation_error", Message: "Некорректные входные данные", Details: map[string]string{field: message}}
}

func Unavailable(storage string, cause error) error {
	log.Printf("API %s: %v", storage, cause)
	return &APIError{Status: 503, Code: "storage_unavailable", Message: "Хранилище временно недоступно", Details: map[string]string{"storage": storage}}
}

func writeAPIJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("API response: %v", err)
	}
}

func writeAPIError(w http.ResponseWriter, err error) {
	var known *APIError
	if !errors.As(err, &known) {
		log.Printf("API unexpected error: %v", err)
		known = &APIError{Status: 500, Code: "internal_error", Message: "Внутренняя ошибка сервера"}
	}
	writeAPIJSON(w, known.Status, map[string]any{"error": known})
}

// Один JSON-объект, без неизвестных полей и без второго документа в теле.
func DecodeAPIBody(r *http.Request, target any) error {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return &APIError{Status: 415, Code: "unsupported_media_type", Message: "Нужен Content-Type: application/json"}
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	err = decoder.Decode(target)
	if err == nil {
		err = decoder.Decode(new(any))
		if err == io.EOF {
			return nil
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return &APIError{Status: 413, Code: "body_too_large", Message: "Тело запроса больше 1 MiB"}
	}
	return InvalidInput("body", "Нужен один JSON-объект с полями из OpenAPI")
}

// PostgreSQL сам собирает строки отчёта в JSON. Суммы остаются строками NUMERIC.
func SQLReport(pg *sql.DB, r *http.Request, query string, args ...any) (json.RawMessage, error) {
	var data json.RawMessage
	if err := pg.QueryRowContext(r.Context(), query, args...).Scan(&data); err != nil {
		return nil, Unavailable("postgresql", err)
	}
	return data, nil
}

func (routes Routes) Dispatch(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/" || r.URL.Path == "/app.js" || r.URL.Path == "/style.css" {
		uiFiles.ServeHTTP(w, r)
		return
	}
	endpoint, found := routes[r.URL.Path]
	if r.URL.Path == "/openapi.yaml" {
		endpoint, found = Route{Method: "GET"}, true
	}
	if !found {
		writeAPIError(w, &APIError{Status: 404, Code: "not_found", Message: "Маршрут не найден"})
		return
	}
	if r.Method != endpoint.Method {
		w.Header().Set("Allow", endpoint.Method)
		writeAPIError(w, &APIError{Status: 405, Code: "method_not_allowed", Message: "Метод не поддерживается"})
		return
	}
	if r.URL.Path == "/openapi.yaml" {
		data, err := os.ReadFile("../api/openapi.yaml")
		if err != nil {
			writeAPIError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		_, _ = w.Write(data)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeAPIError(w, InvalidInput("query", "Некорректная строка параметров"))
		return
	}
	for key, values := range query {
		if !slices.Contains(endpoint.Query, key) || len(values) != 1 {
			writeAPIError(w, InvalidInput(key, "Неизвестный или повторяющийся параметр"))
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	defer r.Body.Close()
	result, err := endpoint.Handle(r)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeAPIJSON(w, endpoint.Status, result)
}
