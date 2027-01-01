package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	httpapi "github.com/kurisu1024/ledgerly/api/http"
	"github.com/kurisu1024/ledgerly/db"
	"github.com/kurisu1024/ledgerly/internal/storage"
	"github.com/kurisu1024/ledgerly/internal/storage/memory"
	"github.com/kurisu1024/ledgerly/internal/storage/postgres"
	"go.uber.org/zap"
)

// EnvPostgresDSN names the environment variable that cmd/ledgerly reads into
// Config.PostgresDSN. The schema (db/schema.sql) must already be applied.
const EnvPostgresDSN = "LEDGERLY_POSTGRES_DSN"

// Config holds the settings of a Service.
type Config struct {
	Log                *zap.Logger // nil means zap's development logger
	ListenAddr         string      // empty means ":8080"
	PostgresDSN        string      // empty means the in-memory backend
	AllowUnverifiedJWT bool        // for local development only
}

// Service is the ledgerly server with its storage backend.
type Service struct {
	conf      Config
	pool      *pgxpool.Pool // nil with the in-memory backend
	storage   storage.Storage
	ruleStore storage.RuleStore
}

// New creates a service from conf and opens its storage backend. A caller
// that does not call Run calls Close.
func New(ctx context.Context, conf Config) (*Service, error) {
	conf.ListenAddr = cmp.Or(conf.ListenAddr, ":8080")
	if conf.Log == nil {
		log, err := zap.NewDevelopment()
		if err != nil {
			return nil, fmt.Errorf("during zap.NewDevelopment(): %w", err)
		}
		conf.Log = log
	}

	s := &Service{conf: conf}
	// Pick the storage backend: Postgres when PostgresDSN is set, in-memory
	// otherwise. A set-but-broken DSN is a hard startup error — an audit log
	// must never silently fall back to volatile storage. Opening the pool is
	// the last step that can fail, so no error path has a pool to close.
	if conf.PostgresDSN != "" {
		pool, err := db.NewPool(ctx, conf.PostgresDSN)
		if err != nil {
			return nil, fmt.Errorf("connecting to postgres (%s): %w", EnvPostgresDSN, err)
		}
		s.pool = pool
		s.storage = postgres.New(pool)
		s.ruleStore = postgres.NewRules(pool)
		conf.Log.Info("using postgres storage backend", zap.String("env", EnvPostgresDSN))
	} else {
		s.storage = memory.New()
		s.ruleStore = memory.NewRules()
		conf.Log.Info("using in-memory storage backend", zap.String("env", EnvPostgresDSN+" not set"))
	}
	return s, nil
}

// Close releases the Postgres pool, if New opened one. Run calls it on return.
func (s *Service) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

// Run starts the HTTP server and listens for requests until context is cancelled.
// Call it once: it closes the storage backend when it returns.
func (s *Service) Run(ctx context.Context) error {
	log := s.conf.Log

	// Registered before handler.Close below, so LIFO ordering closes the
	// handler (final worker flush) first, then the pool.
	defer s.Close()

	handler, err := httpapi.New(ctx, httpapi.Config{
		Storage:            s.storage,
		RuleStore:          s.ruleStore,
		Log:                log,
		AllowUnverifiedJWT: s.conf.AllowUnverifiedJWT,
	})
	if err != nil {
		return err
	}
	defer func() {
		if err := handler.Close(); err != nil {
			log.Error("failed to close the HTTP handler", zap.Error(err))
		}
	}()

	// Create HTTP server
	server := &http.Server{
		Addr:    s.conf.ListenAddr,
		Handler: handler,
	}

	// Channel to capture server errors
	errChan := make(chan error, 1)

	// Start server in goroutine
	go func() {
		log.Info("Starting HTTP server", zap.String("addr", server.Addr))
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errChan <- err
		}
	}()

	// Wait for context cancellation or server error
	select {
	case <-ctx.Done():
		log.Info("Shutting down HTTP server")
		// Graceful shutdown with 5 second timeout
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	case err := <-errChan:
		return err
	}
}
