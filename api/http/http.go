package http

import (
	"cmp"
	"context"
	"crypto/rsa"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/kurisu1024/ledgerly/internal/audit"
	"github.com/kurisu1024/ledgerly/internal/storage"
)

type Server struct {
	mux          *http.ServeMux
	handler      http.Handler // Wrapped handler with middleware
	storage      storage.Storage
	ruleStore    storage.RuleStore
	queue        chan audit.Event
	worker       audit.Worker
	logger       *slog.Logger
	jwtPublicKey *rsa.PublicKey // Public key for JWT verification
	// allowUnverifiedJWT accepts decode-only tokens when no public key is
	// configured. Dev mode only; never the default.
	allowUnverifiedJWT bool
}

func (t *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	t.handler.ServeHTTP(w, r)
}

// Config holds configuration for the HTTP server.
type Config struct {
	// Storage holds the event chains. Required.
	Storage storage.Storage
	// RuleStore holds the alert rules. Required.
	RuleStore storage.RuleStore
	// Log receives the server's log lines. Nil means no logging.
	Log *slog.Logger
	// QueueSize is how many accepted events can wait for the worker. Zero
	// means 1000.
	QueueSize int
	// ChainSize is the number of events in a full chain. Zero means 100.
	ChainSize int
	// FlushInterval is how often the worker flushes partial chains to storage.
	// Zero means 5 seconds.
	FlushInterval time.Duration
	// WriteTimeout bounds each storage write issued by the worker, including
	// the final drain-and-flush on shutdown. Zero or less means
	// storage.DefaultWriteTimeout. Without a bound, a hung backend at
	// shutdown would block the flush forever and the process never exits.
	WriteTimeout time.Duration
	// JWTPublicKey is the RSA public key for verifying JWT tokens. When set,
	// every token's RS256 signature and expiry are verified.
	JWTPublicKey *rsa.PublicKey
	// AllowUnverifiedJWT accepts tokens without signature verification when
	// no JWTPublicKey is configured. For local development only — with no
	// key and this flag false, every request is rejected with 401.
	AllowUnverifiedJWT bool
}

// withDefaults checks conf and fills its zero fields.
func (conf Config) withDefaults() (Config, error) {
	if conf.Storage == nil {
		return Config{}, errors.New("api/http: Config.Storage is required")
	}
	if conf.RuleStore == nil {
		return Config{}, errors.New("api/http: Config.RuleStore is required")
	}
	if conf.QueueSize < 0 {
		return Config{}, fmt.Errorf("api/http: Config.QueueSize is negative: %d", conf.QueueSize)
	}
	if conf.ChainSize < 0 {
		return Config{}, fmt.Errorf("api/http: Config.ChainSize is negative: %d", conf.ChainSize)
	}
	if conf.FlushInterval < 0 {
		return Config{}, fmt.Errorf("api/http: Config.FlushInterval is negative: %s", conf.FlushInterval)
	}

	conf.QueueSize = cmp.Or(conf.QueueSize, 1000)
	conf.ChainSize = cmp.Or(conf.ChainSize, 100)
	conf.FlushInterval = cmp.Or(conf.FlushInterval, 5*time.Second)
	if conf.WriteTimeout <= 0 {
		conf.WriteTimeout = storage.DefaultWriteTimeout
	}
	if conf.Log == nil {
		conf.Log = slog.New(slog.DiscardHandler)
	}
	return conf, nil
}

// New creates an HTTP server from conf and starts a worker that processes
// events asynchronously. Cancelling ctx makes the worker drain the queue,
// flush and stop. Every error is returned before the worker starts.
func New(ctx context.Context, conf Config) (*Server, error) {
	conf, err := conf.withDefaults()
	if err != nil {
		return nil, err
	}

	queue := make(chan audit.Event, conf.QueueSize)

	// Create chain writer that writes to storage. The writer's ctx must
	// survive cancellation of the run ctx: service.Run cancels ctx to begin
	// shutdown, and the worker's final drain-and-flush happens *after* that
	// — a cancellation-respecting backend (Postgres) would otherwise refuse
	// the flush and silently drop 202-acknowledged events. WriteTimeout
	// bounds each individual write instead, so a hung backend cannot block
	// shutdown forever.
	chainWriter := storage.NewChainWriter(context.WithoutCancel(ctx), conf.Storage, conf.WriteTimeout)

	// Create and start worker
	worker := audit.NewBatchInsertWorker(
		conf.ChainSize,
		conf.FlushInterval,
		chainWriter,
		queue,
		conf.Log,
	).Start(ctx)

	mux := http.NewServeMux()

	t := &Server{
		mux:                mux,
		storage:            conf.Storage,
		ruleStore:          conf.RuleStore,
		queue:              queue,
		worker:             worker,
		logger:             conf.Log,
		jwtPublicKey:       conf.JWTPublicKey,
		allowUnverifiedJWT: conf.AllowUnverifiedJWT,
	}

	if conf.JWTPublicKey == nil {
		if conf.AllowUnverifiedJWT {
			conf.Log.Warn("JWT signature verification DISABLED (AllowUnverifiedJWT) — dev mode only, never run this in production")
		} else {
			conf.Log.Error("no JWT public key configured and AllowUnverifiedJWT is false — every request will be rejected with 401")
		}
	}

	// Register routes with JWT auth middleware
	mux.HandleFunc("POST /v1/events", t.authMiddleware(t.CreateEvent))
	mux.HandleFunc("GET /v1/export", t.authMiddleware(t.ExportEvents))

	mux.HandleFunc("GET /v1/rules", t.authMiddleware(t.ListRules))
	mux.HandleFunc("POST /v1/rules", t.authMiddleware(t.CreateRule))
	mux.HandleFunc("GET /v1/rules/{id}", t.authMiddleware(t.GetRule))
	mux.HandleFunc("PUT /v1/rules/{id}", t.authMiddleware(t.UpdateRule))
	mux.HandleFunc("DELETE /v1/rules/{id}", t.authMiddleware(t.DeleteRule))

	// Wrap mux with logging middleware
	t.handler = loggingMiddleware(conf.Log)(mux)

	return t, nil
}

// Flush persists every event accepted before the call. It blocks until the
// worker has written the events or ctx expires.
func (t *Server) Flush(ctx context.Context) error {
	return t.worker.Flush(ctx)
}

// Close gracefully shuts down the server, stopping the worker and closing the queue.
func (t *Server) Close() error {
	t.logger.Info("shutting down HTTP server")
	t.worker.Stop()
	close(t.queue)
	return nil
}
