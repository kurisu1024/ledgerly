package http_test

// authMiddleware and getSubject are private. This test reaches them through
// export_test.go, because the public routes do not accept a handler from a
// caller.

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	apihttp "github.com/kurisu1024/ledgerly/api/http"
	"github.com/kurisu1024/ledgerly/internal/storage/memory"
	"github.com/stretchr/testify/require"
)

// TestAuthMiddlewarePropagatesSubject pins the ADR-0002 requirement that
// the JWT's sub claim is available to handlers (rule-mutation audit events
// need an actor).
func TestAuthMiddlewarePropagatesSubject(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err, "generating test key: %v", err)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := apihttp.Config{}
	cfg.JWTPublicKey = &key.PublicKey
	cfg.Storage, cfg.RuleStore, cfg.Log = memory.New(), memory.NewRules(), slog.New(slog.DiscardHandler)
	server := newServer(t, ctx, cfg)
	defer closeServer(t, server)

	tenantID := uuid.New()
	wantSubject := "user-42"
	claims := jwt.MapClaims{
		"tenant_id": tenantID.String(),
		"sub":       wantSubject,
		"iat":       time.Now().Unix(),
		"exp":       time.Now().Add(time.Hour).Unix(),
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(key)
	require.NoError(t, err, "signing test token: %v", err)

	var gotSubject string
	var subErr error
	handler := server.AuthMiddleware(func(w http.ResponseWriter, r *http.Request) {
		gotSubject, subErr = apihttp.GetSubject(r.Context())
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	handler(w, req)

	require.Equal(t, http.StatusOK, w.Code,
		"expected middleware to accept the token, got status %d: %s", w.Code, w.Body.String())
	require.NoError(t, subErr, "expected subject to be present in context, got error: %v", subErr)
	require.Equal(t, wantSubject, gotSubject, "expected subject %q, got %q", wantSubject, gotSubject)
}
