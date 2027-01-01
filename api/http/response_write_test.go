package http_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/kurisu1024/ledgerly/internal/storage/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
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

	core, logs := observer.New(zap.WarnLevel)
	cfg := testConfig()
	cfg.Storage, cfg.RuleStore, cfg.Log = memory.New(), memory.NewRules(), zap.New(core)
	server := newServer(t, ctx, cfg)
	defer closeServer(t, server)

	req := httptest.NewRequest(http.MethodGet, "/v1/export?as-of=2026-01-01T00:00:00Z", nil)
	token := createJWT(uuid.New())
	req.Header.Set("Authorization", "Bearer "+token)
	server.ServeHTTP(&failingWriter{header: http.Header{}}, req)

	entries := logs.FilterMessageSnippet("response body").All()
	require.Len(t, entries, 1, "expected 1 log entry for the failed response write, got %d", len(entries))
	fields := entries[0].ContextMap()
	got := fields["path"]
	assert.Equal(t, "/v1/export", got, "path field = %v, want /v1/export", got)
	got, want := slices.Sorted(maps.Keys(fields)), []string{"error", "path"}
	assert.Equal(t, want, got, "log fields = %v, want exactly %v", got, want)

	// Each part of the token is checked, so logging only one part fails too.
	logged := entries[0].Message + fmt.Sprint(fields)
	for _, secret := range append(strings.Split(token, "."), req.URL.RawQuery) {
		assert.NotContains(t, logged, secret, "log entry contains %q from the request: %s", secret, logged)
	}
}
