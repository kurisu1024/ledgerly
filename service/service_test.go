package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/kurisu1024/ledgerly/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// discard is a logger that writes nothing.
var discard = slog.New(slog.DiscardHandler)

func TestNew(t *testing.T) {
	t.Run("DefaultListenAddr", testNewDefaultListenAddr)
	t.Run("ListenAddrKept", testNewListenAddrKept)
	t.Run("BrokenPostgresDSN", testNewBrokenPostgresDSN)
	t.Run("DefaultLogger", testNewDefaultLogger)
	t.Run("MemoryBackendLogged", testNewMemoryBackendLogged)
}

func testNewDefaultListenAddr(t *testing.T) {
	svc, err := service.New(context.Background(), service.Config{Log: discard})
	require.NoError(t, err)
	defer svc.Close()
	assert.Equal(t, ":8080", svc.ListenAddr())
}

func testNewListenAddrKept(t *testing.T) {
	svc, err := service.New(context.Background(), service.Config{Log: discard, ListenAddr: "127.0.0.1:0"})
	require.NoError(t, err)
	defer svc.Close()
	assert.Equal(t, "127.0.0.1:0", svc.ListenAddr())
}

func testNewBrokenPostgresDSN(t *testing.T) {
	svc, err := service.New(context.Background(), service.Config{
		Log:         discard,
		PostgresDSN: "postgres://ledgerly:S3cretPw@localhost:notaport/ledgerly",
	})
	require.ErrorContains(t, err, "connecting to postgres (LEDGERLY_POSTGRES_DSN): ")
	require.ErrorContains(t, err, "notaport")
	assert.Nil(t, svc)
}

func testNewDefaultLogger(t *testing.T) {
	svc, err := service.New(context.Background(), service.Config{})
	require.NoError(t, err)
	defer svc.Close()
	assert.Same(t, slog.Default(), svc.Log())
}

func testNewMemoryBackendLogged(t *testing.T) {
	var out lockedBuffer
	svc, err := service.New(context.Background(), service.Config{Log: jsonLogger(&out)})
	require.NoError(t, err)
	defer svc.Close()
	assert.Equal(t, []map[string]any{{
		"level": "INFO", "msg": "using in-memory storage backend", "env": "LEDGERLY_POSTGRES_DSN not set",
	}}, logLines(t, &out))
}

func TestRun(t *testing.T) {
	t.Run("UnsignedTokensOffByDefault", testRunUnsignedTokensOffByDefault)
	t.Run("UnsignedTokensOnWhenAsked", testRunUnsignedTokensOnWhenAsked)
}

func testRunUnsignedTokensOffByDefault(t *testing.T) {
	assert.Contains(t, runLogs(t, service.Config{}), map[string]any{
		"level": "ERROR",
		"msg":   "no JWT public key configured and AllowUnverifiedJWT is false — every request will be rejected with 401",
	})
}

func testRunUnsignedTokensOnWhenAsked(t *testing.T) {
	assert.Contains(t, runLogs(t, service.Config{AllowUnverifiedJWT: true}), map[string]any{
		"level": "WARN",
		"msg":   "JWT signature verification DISABLED (AllowUnverifiedJWT) — dev mode only, never run this in production",
	})
}

// runLogs runs a service whose context is already cancelled, so Run sets up and
// stops, and returns what the service logged.
func runLogs(t *testing.T, conf service.Config) []map[string]any {
	t.Helper()
	var out lockedBuffer
	conf.Log, conf.ListenAddr = jsonLogger(&out), "127.0.0.1:0"
	svc, err := service.New(context.Background(), conf)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.NoError(t, svc.Run(ctx))
	return logLines(t, &out)
}

// lockedBuffer collects log output. Run's listen goroutine can still log
// while the test reads, so each access takes the lock.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// jsonLogger returns a logger that writes one JSON object for each log line to out.
func jsonLogger(out *lockedBuffer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(out, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// logLines decodes the lines in out. It drops the time, so that a test can
// compare a whole line: the level, the message and every field.
func logLines(t *testing.T, out *lockedBuffer) []map[string]any {
	t.Helper()
	var lines []map[string]any
	for raw := range strings.Lines(out.String()) {
		var line map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &line), "log line: %s", raw)
		delete(line, "time")
		lines = append(lines, line)
	}
	return lines
}
