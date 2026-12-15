package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"service-center/interface/backend"
)

// API использует существующие MongoDB-отчёт, cache-aside и очередь Redis.
type businessAPI struct {
	pg    *sql.DB
	mongo *mongo.Database
	cache *reportCache
}

func (api *businessAPI) routes() backend.Routes {
	return backend.Routes{
		"/api/queue/enqueue":           {Method: "POST", Status: 201, Handle: api.enqueue},
		"/api/queue/claim":             {Method: "POST", Status: 200, Handle: backend.ClaimHandler(api.claim)},
		"/api/reports/compatibility":   {Method: "GET", Status: 200, Handle: api.compatibility},
		"/api/reports/payments":        {Method: "GET", Status: 200, Query: []string{"from", "to"}, Handle: api.payments},
		"/api/reports/queue-load":      {Method: "GET", Status: 200, Handle: api.queueLoad},
		"/api/reports/repair-progress": {Method: "GET", Status: 200, Query: []string{"limit"}, Handle: api.repairProgress},
	}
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
	var monitor *redis.Client
	if raw := os.Getenv("REDIS_METRICS_URL"); raw != "" {
		opts, err := redis.ParseURL(raw)
		if err != nil {
			return fmt.Errorf("invalid REDIS_METRICS_URL")
		}
		opts.MaxRetries = -1
		opts.ContextTimeoutEnabled = true
		monitor = redis.NewClient(opts)
		defer monitor.Close()
	}
	server := &http.Server{Addr: address, Handler: monitored(backend.New(pg, api.routes()), pg, monitor), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: time.Minute}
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
