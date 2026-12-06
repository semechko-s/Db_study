package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	_ "github.com/lib/pq"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// API использует существующие MongoDB-отчёт, cache-aside и очередь Redis.
type businessAPI struct {
	pg    *sql.DB
	mongo *mongo.Database
	cache *reportCache
}

type apiError struct {
	Status  int               `json:"-"`
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Details map[string]string `json:"details,omitempty"`
}

func (err *apiError) Error() string { return err.Message }

func invalidInput(field, message string) error {
	return &apiError{Status: 400, Code: "validation_error", Message: "Некорректные входные данные", Details: map[string]string{field: message}}
}

func unavailable(storage string, cause error) error {
	log.Printf("API %s: %v", storage, cause)
	return &apiError{Status: 503, Code: "storage_unavailable", Message: "Хранилище временно недоступно", Details: map[string]string{"storage": storage}}
}

func writeAPIJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("API response: %v", err)
	}
}

func writeAPIError(w http.ResponseWriter, err error) {
	var known *apiError
	if !errors.As(err, &known) {
		log.Printf("API unexpected error: %v", err)
		known = &apiError{Status: 500, Code: "internal_error", Message: "Внутренняя ошибка сервера"}
	}
	writeAPIJSON(w, known.Status, map[string]any{"error": known})
}

// Один JSON-объект, без неизвестных полей и без второго документа в теле.
func decodeAPIBody(r *http.Request, target any) error {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return &apiError{Status: 415, Code: "unsupported_media_type", Message: "Нужен Content-Type: application/json"}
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
		return &apiError{Status: 413, Code: "body_too_large", Message: "Тело запроса больше 1 MiB"}
	}
	return invalidInput("body", "Нужен один JSON-объект с полями из OpenAPI")
}

func (api *businessAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	type route struct {
		method string
		status int
		query  []string
		handle func(*http.Request) (any, error)
	}
	routes := map[string]route{
		"/api/queue/enqueue":           {"POST", 201, nil, api.enqueue},
		"/api/queue/claim":             {"POST", 200, nil, api.claim},
		"/api/reports/compatibility":   {"GET", 200, nil, api.compatibility},
		"/api/reports/payments":        {"GET", 200, []string{"from", "to"}, api.payments},
		"/api/reports/queue-load":      {"GET", 200, nil, api.queueLoad},
		"/api/reports/repair-progress": {"GET", 200, []string{"limit"}, api.repairProgress},
	}
	endpoint, found := routes[r.URL.Path]
	if r.URL.Path == "/openapi.yaml" {
		endpoint, found = route{method: "GET"}, true
	}
	if !found {
		writeAPIError(w, &apiError{Status: 404, Code: "not_found", Message: "Маршрут не найден"})
		return
	}
	if r.Method != endpoint.method {
		w.Header().Set("Allow", endpoint.method)
		writeAPIError(w, &apiError{Status: 405, Code: "method_not_allowed", Message: "Метод не поддерживается"})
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
		writeAPIError(w, invalidInput("query", "Некорректная строка параметров"))
		return
	}
	for key, values := range query {
		if !slices.Contains(endpoint.query, key) || len(values) != 1 {
			writeAPIError(w, invalidInput(key, "Неизвестный или повторяющийся параметр"))
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	defer r.Body.Close()
	result, err := endpoint.handle(r)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeAPIJSON(w, endpoint.status, result)
}

func mongoDatabaseName() string {
	if name := os.Getenv("MONGO_APP_DATABASE"); name != "" {
		return name
	}
	return "service_center"
}

func serveBusinessAPI() error {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return fmt.Errorf("set DATABASE_URL for the service_app PostgreSQL user")
	}
	pg, err := sql.Open("postgres", dsn)
	if err != nil {
		return fmt.Errorf("invalid DATABASE_URL")
	}
	defer pg.Close()
	pg.SetMaxOpenConns(10)
	pg.SetMaxIdleConns(2)
	pg.SetConnMaxLifetime(5 * time.Minute)
	uri := os.Getenv("MONGODB_URI")
	if uri == "" {
		uri = "mongodb://127.0.0.1:27017"
	}
	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(uri).SetServerSelectionTimeout(2*time.Second))
	if err != nil {
		return fmt.Errorf("invalid MONGODB_URI")
	}
	defer client.Disconnect(context.Background())
	database := mongoDatabaseName()
	cache := openReportCache(database)
	if cache != nil {
		defer cache.client.Close()
	}
	api := &businessAPI{pg: pg, mongo: client.Database(database), cache: cache}
	address := os.Getenv("HTTP_ADDR")
	if address == "" {
		address = "127.0.0.1:8080"
	}
	server := &http.Server{Addr: address, Handler: api, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: time.Minute}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("API shutdown: %v", err)
		}
	}()
	log.Printf("Business API: http://%s; OpenAPI: /openapi.yaml", address)
	// Хранилища проверяются по запросу: отказ Redis не блокирует PostgreSQL-отчёт.
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}
