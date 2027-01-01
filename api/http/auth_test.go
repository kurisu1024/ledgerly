package http_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	apihttp "github.com/kurisu1024/ledgerly/api/http"
	"github.com/kurisu1024/ledgerly/internal/storage/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustGenerateKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	return k
}

// createUnsignedJWT builds a structurally valid token with a dummy signature,
// mirroring what `make load-events` sends in dev mode.
func createUnsignedJWT(tenantID uuid.UUID) string {
	headerJSON, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	payloadJSON, _ := json.Marshal(map[string]any{
		"tenant_id": tenantID.String(),
		"sub":       "test-user",
		"iat":       time.Now().Unix(),
		"exp":       time.Now().Add(time.Hour).Unix(),
	})
	return fmt.Sprintf("%s.%s.%s",
		base64.RawURLEncoding.EncodeToString(headerJSON),
		base64.RawURLEncoding.EncodeToString(payloadJSON),
		base64.RawURLEncoding.EncodeToString([]byte("dummy-signature")))
}

func postEvent(t *testing.T, server *apihttp.Server, token string) int {
	t.Helper()
	event := Event{
		OccurredAt: time.Now().UTC(),
		Action:     "project.create",
		Actor:      map[string]string{"id": "user1", "type": "user"},
		Resource:   map[string]string{"type": "project", "id": "p1"},
	}
	eventJSON, _ := json.Marshal(event)
	req := httptest.NewRequest(http.MethodPost, "/v1/events", bytes.NewReader(eventJSON))
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	server.ServeHTTP(w, req)
	return w.Code
}

func TestJWT(t *testing.T) {
	t.Run("SignatureVerification", testJWTSignatureVerification)
	t.Run("NoKeyConfigured", testJWTNoKeyConfigured)
	t.Run("OnlyRS256Accepted", testJWTOnlyRS256Accepted)
}

func testJWTSignatureVerification(t *testing.T) {
	t.Log("\tGiven an HTTP server configured with an RSA public key")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := testConfig()
	cfg.Storage, cfg.RuleStore, cfg.Log = memory.New(), memory.NewRules(), slog.New(slog.DiscardHandler)
	server := newServer(t, ctx, cfg)
	defer closeServer(t, server)

	tenantID := uuid.New()
	validClaims := func() jwt.MapClaims {
		return jwt.MapClaims{
			"tenant_id": tenantID.String(),
			"sub":       "test-user",
			"iat":       time.Now().Unix(),
			"exp":       time.Now().Add(time.Hour).Unix(),
		}
	}

	tests := []struct {
		name  string
		token func(t *testing.T) string
		want  int
	}{
		{"ValidRS256SignedToken", func(t *testing.T) string {
			return signJWT(validClaims())
		}, http.StatusAccepted},

		{"SignedWithADifferentKey", func(t *testing.T) string {
			otherKey := mustGenerateKey(t)
			s, err := jwt.NewWithClaims(jwt.SigningMethodRS256, validClaims()).SignedString(otherKey)
			require.NoError(t, err)
			return s
		}, http.StatusUnauthorized},

		{"AlgNone", func(t *testing.T) string {
			s, err := jwt.NewWithClaims(jwt.SigningMethodNone, validClaims()).
				SignedString(jwt.UnsafeAllowNoneSignatureType)
			require.NoError(t, err)
			return s
		}, http.StatusUnauthorized},

		{"HS256SignedWithThePublicKeyBytesAlgConfusion", func(t *testing.T) string {
			der, err := x509.MarshalPKIXPublicKey(&testKey.PublicKey)
			require.NoError(t, err)
			s, err := jwt.NewWithClaims(jwt.SigningMethodHS256, validClaims()).SignedString(der)
			require.NoError(t, err)
			return s
		}, http.StatusUnauthorized},

		{"ExpiredToken", func(t *testing.T) string {
			claims := validClaims()
			claims["exp"] = time.Now().Add(-time.Hour).Unix()
			return signJWT(claims)
		}, http.StatusUnauthorized},

		{"MissingExp", func(t *testing.T) string {
			claims := validClaims()
			delete(claims, "exp")
			return signJWT(claims)
		}, http.StatusUnauthorized},

		{"TamperedPayloadAfterSigning", func(t *testing.T) string {
			// Splice a forged payload onto a genuine signature.
			token := strings.Split(signJWT(validClaims()), ".")
			forged := strings.Split(signJWT(jwt.MapClaims{
				"tenant_id": uuid.New().String(),
				"exp":       time.Now().Add(time.Hour).Unix(),
			}), ".")
			return token[0] + "." + forged[1] + "." + token[2]
		}, http.StatusUnauthorized},

		{"GarbageToken", func(t *testing.T) string {
			return "not.a.jwt"
		}, http.StatusUnauthorized},

		{"IatInTheFuture", func(t *testing.T) string {
			claims := validClaims()
			claims["iat"] = time.Now().Add(time.Hour).Unix()
			return signJWT(claims)
		}, http.StatusUnauthorized},

		{"LifetimeBeyondThe24hCap", func(t *testing.T) string {
			claims := validClaims()
			claims["exp"] = time.Now().Add(10 * 365 * 24 * time.Hour).Unix()
			return signJWT(claims)
		}, http.StatusUnauthorized},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := postEvent(t, server, tt.token(t))
			require.Equal(t, tt.want, got, "Expected status %d, got %d", tt.want, got)
			t.Logf("\t%s\t%s → %d", pass, tt.name, tt.want)
		})
	}
}

func testJWTNoKeyConfigured(t *testing.T) {
	t.Log("\tGiven servers without a public key")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	unsigned := createUnsignedJWT(uuid.New())

	{
		t.Log("\tWhen AllowUnverifiedJWT is false (production default)")
		cfg := apihttp.Config{}
		cfg.Storage, cfg.RuleStore, cfg.Log = memory.New(), memory.NewRules(), slog.New(slog.DiscardHandler)
		server := newServer(t, ctx, cfg)
		defer closeServer(t, server)

		got := postEvent(t, server, unsigned)
		require.Equal(t, http.StatusUnauthorized, got, "Expected 401 with no key and no dev flag, got %d", got)
		t.Logf("\t%s\tRejected token when verification is impossible", pass)
	}

	{
		t.Log("\tWhen AllowUnverifiedJWT is true (dev mode)")
		cfg := apihttp.Config{}
		cfg.AllowUnverifiedJWT = true
		cfg.Storage, cfg.RuleStore, cfg.Log = memory.New(), memory.NewRules(), slog.New(slog.DiscardHandler)
		server := newServer(t, ctx, cfg)
		defer closeServer(t, server)

		got := postEvent(t, server, unsigned)
		require.Equal(t, http.StatusAccepted, got, "Expected 202 in dev mode, got %d", got)
		t.Logf("\t%s\tAccepted unsigned token in explicit dev mode", pass)
	}

	{
		t.Log("\tWhen a key is set, the dev flag must not bypass verification")
		cfg := testConfig()
		cfg.AllowUnverifiedJWT = true
		cfg.Storage, cfg.RuleStore, cfg.Log = memory.New(), memory.NewRules(), slog.New(slog.DiscardHandler)
		server := newServer(t, ctx, cfg)
		defer closeServer(t, server)

		got := postEvent(t, server, unsigned)
		require.Equal(t, http.StatusUnauthorized, got, "Expected 401: key configured must always verify, got %d", got)
		t.Logf("\t%s\tKey configured → verification enforced despite dev flag", pass)
	}
}

// Only RS256 is accepted. Every token here carries a valid signature from
// the configured key, so its signing method is the only reason to refuse it.
func testJWTOnlyRS256Accepted(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := testConfig()
	cfg.Storage, cfg.RuleStore, cfg.Log = memory.New(), memory.NewRules(), slog.New(slog.DiscardHandler)
	server := newServer(t, ctx, cfg)
	defer closeServer(t, server)

	sign := func(t *testing.T, method jwt.SigningMethod) string {
		t.Helper()
		now := time.Now()
		token, err := jwt.NewWithClaims(method, jwt.MapClaims{
			"tenant_id": uuid.New().String(),
			"sub":       "test-user",
			"iat":       now.Unix(),
			"exp":       now.Add(time.Hour).Unix(),
		}).SignedString(testKey)
		require.NoError(t, err)
		return token
	}

	require.Equal(t, http.StatusAccepted, postEvent(t, server, sign(t, jwt.SigningMethodRS256)),
		"an RS256 token from the configured key is refused, so the cases below prove nothing")

	refused := []jwt.SigningMethod{
		jwt.SigningMethodRS384,
		jwt.SigningMethodRS512,
		jwt.SigningMethodPS256,
		jwt.SigningMethodPS384,
		jwt.SigningMethodPS512,
	}
	for _, method := range refused {
		t.Run(method.Alg(), func(t *testing.T) {
			assert.Equal(t, http.StatusUnauthorized, postEvent(t, server, sign(t, method)))
		})
	}
}
