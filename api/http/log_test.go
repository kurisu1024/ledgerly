package http_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	apihttp "github.com/kurisu1024/ledgerly/api/http"
	"github.com/kurisu1024/ledgerly/internal/storage"
	"github.com/kurisu1024/ledgerly/internal/storage/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// remoteAddr is the client address that httptest.NewRequest sets.
const remoteAddr = "192.0.2.1:1234"

// jsonLogger returns a logger that writes one JSON object for each log line
// to buf. Read buf only while no request and no worker write is running.
func jsonLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// logLines decodes the lines in buf. It drops the time, so that a test can
// compare a whole line: the level, the message and every field.
func logLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var lines []map[string]any
	for raw := range strings.Lines(buf.String()) {
		var line map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &line), "log line: %s", raw)
		delete(line, "time")
		lines = append(lines, line)
	}
	return lines
}

// logServer creates a server that logs to the returned buffer.
func logServer(t *testing.T, conf apihttp.Config) (*apihttp.Server, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	conf.Log = jsonLogger(&buf)
	if conf.Storage == nil {
		conf.Storage = memory.New()
	}
	conf.RuleStore = memory.NewRules()
	return newServer(t, t.Context(), conf), &buf
}

func TestLog(t *testing.T) {
	t.Run("RequestAndResponse", testLogRequestAndResponse)
	t.Run("RejectedToken", testLogRejectedToken)
	t.Run("TokenSettingAtStartup", testLogTokenSettingAtStartup)
	t.Run("Close", testLogClose)
	t.Run("WriteFailure", testLogWriteFailure)
}

func testLogRequestAndResponse(t *testing.T) {
	server, buf := logServer(t, testConfig())
	defer closeServer(t, server)

	req := httptest.NewRequest(http.MethodGet, "/v1/export?limit=5", nil)
	req.Header.Set("Authorization", "Bearer "+createJWT(uuid.New()))
	req.Header.Set("User-Agent", "log-test/1.0")
	w := httptest.NewRecorder()
	server.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	lines := logLines(t, buf)
	require.Len(t, lines, 2)
	assert.Equal(t, map[string]any{
		"level": "INFO", "msg": "HTTP request",
		"method": "GET", "path": "/v1/export", "remote_addr": remoteAddr, "user_agent": "log-test/1.0",
	}, lines[0])

	// The JSON handler prints a duration as a number of nanoseconds.
	assert.IsType(t, float64(0), lines[1]["duration"])
	delete(lines[1], "duration")
	assert.Equal(t, map[string]any{
		"level": "INFO", "msg": "HTTP response",
		"method": "GET", "path": "/v1/export", "status": float64(http.StatusOK), "bytes": float64(w.Body.Len()),
	}, lines[1])
}

func testLogRejectedToken(t *testing.T) {
	now := time.Now()
	wrongKey, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"tenant_id": uuid.New().String(), "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	}).SignedString(mustGenerateKey(t))
	require.NoError(t, err)

	// The libraries choose these texts, so the test asks them.
	_, wrongKeyErr := jwt.Parse(wrongKey, func(*jwt.Token) (any, error) { return &testKey.PublicKey, nil })
	require.Error(t, wrongKeyErr)
	_, tenantErr := uuid.Parse("nope")
	require.Error(t, tenantErr)
	_, base64Err := base64.RawURLEncoding.DecodeString("c2Vjcm!V0Ym9keQ")
	require.Error(t, base64Err)
	jsonErr := json.Unmarshal([]byte("secretbody"), &struct{}{})
	require.Error(t, jsonErr)

	unsigned := apihttp.Config{AllowUnverifiedJWT: true}
	for _, tt := range []struct {
		name      string
		conf      apihttp.Config
		token     string
		wantMsg   string
		wantError string
	}{
		{
			name: "WrongKey", conf: testConfig(), token: wrongKey,
			wantMsg: "rejected JWT", wantError: "verifying token: " + wrongKeyErr.Error(),
		},
		{
			name: "LifetimeTooLong", conf: testConfig(),
			token: signJWT(jwt.MapClaims{
				"tenant_id": uuid.New().String(), "iat": now.Unix(), "exp": now.Add(48 * time.Hour).Unix(),
			}),
			wantMsg: "rejected JWT", wantError: "token lifetime exceeds 24h0m0s",
		},
		{
			name: "InvalidTenantID", conf: testConfig(),
			token: signJWT(jwt.MapClaims{
				"tenant_id": "nope", "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
			}),
			wantMsg: "rejected JWT: invalid tenant ID claim", wantError: tenantErr.Error(),
		},
		{
			name: "NoKey", conf: apihttp.Config{}, token: "c2VjcmV0aGVhZA.c2VjcmV0Ym9keQ.c2VjcmV0c2ln",
			wantMsg: "rejected JWT", wantError: "no JWT public key configured and unverified tokens are not allowed",
		},
		{
			name: "UnsignedNotThreeParts", conf: unsigned, token: "c2VjcmV0aGVhZA",
			wantMsg: "rejected JWT", wantError: "invalid token format",
		},
		{
			name: "UnsignedPayloadNotBase64", conf: unsigned, token: "c2VjcmV0aGVhZA.c2Vjcm!V0Ym9keQ.c2VjcmV0c2ln",
			wantMsg: "rejected JWT", wantError: "failed to decode payload: " + base64Err.Error(),
		},
		{
			name: "UnsignedPayloadNotJSON", conf: unsigned, token: "c2VjcmV0aGVhZA.c2VjcmV0Ym9keQ.c2VjcmV0c2ln",
			wantMsg: "rejected JWT", wantError: "failed to parse claims: " + jsonErr.Error(),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server, buf := logServer(t, tt.conf)
			defer closeServer(t, server)
			buf.Reset() // drops the startup line of a server with no key
			require.Equal(t, http.StatusUnauthorized, postEvent(t, server, tt.token))

			lines := logLines(t, buf)
			require.Len(t, lines, 3)
			assert.Equal(t, map[string]any{
				"level": "WARN", "msg": tt.wantMsg, "error": tt.wantError, "remote_addr": remoteAddr,
			}, lines[1])
			delete(lines[2], "duration")
			delete(lines[2], "bytes")
			assert.Equal(t, map[string]any{
				"level": "INFO", "msg": "HTTP response",
				"method": "POST", "path": "/v1/events", "status": float64(http.StatusUnauthorized),
			}, lines[2])

			// Each part of the token is checked, so logging only one part fails too.
			for _, part := range strings.Split(tt.token, ".") {
				assert.NotContains(t, buf.String(), part)
			}
		})
	}
}

func testLogTokenSettingAtStartup(t *testing.T) {
	t.Run("NoKeyUnsignedAllowed", func(t *testing.T) {
		server, buf := logServer(t, apihttp.Config{AllowUnverifiedJWT: true})
		defer closeServer(t, server)
		assert.Equal(t, []map[string]any{{
			"level": "WARN",
			"msg":   "JWT signature verification DISABLED (AllowUnverifiedJWT) — dev mode only, never run this in production",
		}}, logLines(t, buf))
	})
	t.Run("NoKeyUnsignedRejected", func(t *testing.T) {
		server, buf := logServer(t, apihttp.Config{})
		defer closeServer(t, server)
		assert.Equal(t, []map[string]any{{
			"level": "ERROR",
			"msg":   "no JWT public key configured and AllowUnverifiedJWT is false — every request will be rejected with 401",
		}}, logLines(t, buf))
	})
	t.Run("KeySet", func(t *testing.T) {
		server, buf := logServer(t, testConfig())
		defer closeServer(t, server)
		assert.Empty(t, logLines(t, buf))
	})
}

func testLogClose(t *testing.T) {
	server, buf := logServer(t, testConfig())
	require.NoError(t, server.Close())

	lines := logLines(t, buf)
	require.Len(t, lines, 2)
	assert.Equal(t, map[string]any{"level": "INFO", "msg": "shutting down HTTP server"}, lines[0])
	requireWorkerCategory(t, lines[1])
	assert.Equal(t, map[string]any{"level": "INFO", "msg": "stopping worker"}, lines[1])
}

func testLogWriteFailure(t *testing.T) {
	conf := testConfig()
	conf.Storage, conf.ChainSize = failingStorage{Storage: memory.New()}, 1
	server, buf := logServer(t, conf)
	require.Equal(t, http.StatusAccepted, postEvent(t, server, createJWT(uuid.New())))
	flushCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	require.NoError(t, server.Flush(flushCtx))
	require.NoError(t, server.Close())

	var failures []map[string]any
	for _, line := range logLines(t, buf) {
		if line["msg"] == "failed to write batch" {
			failures = append(failures, line)
		}
	}
	require.Len(t, failures, 1)
	requireWorkerCategory(t, failures[0])
	assert.Equal(t, map[string]any{"level": "ERROR", "msg": "failed to write batch", "error": "disk full"}, failures[0])
}

// requireWorkerCategory checks the category field that every line of the
// worker carries, and removes it from line.
func requireWorkerCategory(t *testing.T, line map[string]any) {
	t.Helper()
	category, _ := line["category"].(string)
	id, found := strings.CutPrefix(category, "worker-")
	require.True(t, found, "category = %q", category)
	require.NoError(t, uuid.Validate(id), "category = %q", category)
	delete(line, "category")
}

// failingStorage refuses every write.
type failingStorage struct {
	storage.Storage
}

func (failingStorage) WriteBlock(context.Context, uuid.UUID, storage.Block) error {
	return errors.New("disk full")
}
