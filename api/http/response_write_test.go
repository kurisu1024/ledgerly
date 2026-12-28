package http_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	apihttp "github.com/kurisu1024/ledgerly/api/http"
	"github.com/kurisu1024/ledgerly/internal/storage/memory"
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
	server := apihttp.New(ctx, memory.New(), memory.NewRules(), testConfig(), zap.New(core))
	defer closeServer(t, server)

	req := httptest.NewRequest(http.MethodGet, "/v1/export", nil)
	req.Header.Set("Authorization", "Bearer "+createJWT(uuid.New()))
	server.ServeHTTP(&failingWriter{header: http.Header{}}, req)

	if got := logs.FilterMessageSnippet("response body").Len(); got != 1 {
		t.Fatalf("expected 1 log entry for the failed response write, got %d", got)
	}
}
