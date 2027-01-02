package http_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/kurisu1024/ledgerly/internal/storage/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// failingWriter is a response writer whose client has gone away.
type failingWriter struct {
	header http.Header
}

func (w *failingWriter) Header() http.Header { return w.header }

func (w *failingWriter) WriteHeader(int) {}

func (w *failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("client went away")
}

func TestResponseWriteFailureIsLogged(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var buf bytes.Buffer
	cfg := testConfig()
	cfg.Storage, cfg.RuleStore, cfg.Log = memory.New(), memory.NewRules(), jsonLogger(&buf)
	server := newServer(t, ctx, cfg)
	defer closeServer(t, server)

	req := httptest.NewRequest(http.MethodGet, "/v1/export?as-of=2026-01-01T00:00:00Z", nil)
	token := createJWT(uuid.New())
	req.Header.Set("Authorization", "Bearer "+token)
	server.ServeHTTP(&failingWriter{header: http.Header{}}, req)

	lines := logLines(t, &buf)
	require.Len(t, lines, 3)
	assert.Equal(t, map[string]any{
		"level": "WARN", "msg": "failed to write response body",
		"path": "/v1/export", "error": "client went away",
	}, lines[1])

	// Each part of the token is checked, so logging only one part fails too.
	for _, secret := range append(strings.Split(token, "."), req.URL.RawQuery) {
		assert.NotContains(t, buf.String(), secret, "the log contains %q from the request", secret)
	}
}
