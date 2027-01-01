package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kurisu1024/ledgerly/internal/storage/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// eventBodyCapBytes mirrors the transport limit issue #33 asks for on
// POST /v1/events: 1 MiB, an order of magnitude above any legitimate event
// payload. The production constant is maxEventBodyBytes beside CreateEvent
// in handlers.go (unexported, so mirrored here from the external test
// package), which mirrors maxRuleBodyBytes in rules.go.
const eventBodyCapBytes = 1 << 20 // 1 MiB, per issue #33

// bloatedEvent returns a structurally valid event whose Metadata field pads
// the JSON body past n bytes, so the oversized-ness of the payload — not an
// unrelated validation failure — is what should trip the transport limit.
func bloatedEvent(n int) Event {
	return Event{
		OccurredAt: time.Now().UTC(),
		Action:     "project.create",
		Actor: map[string]string{
			"id":   "user123",
			"type": "user",
			"ip":   "127.0.0.1",
		},
		Resource: map[string]string{
			"type": "project",
			"id":   "proj123",
		},
		Metadata: map[string]string{
			"padding": strings.Repeat("a", n),
		},
	}
}

func TestCreateEventBodyLimit(t *testing.T) {
	t.Run("OversizedBody413", testCreateEventBodyLimitOversizedBody413)
	t.Run("NormalBody202", testCreateEventBodyLimitNormalBody202)
}

// TestCreateEventBodyLimit/OversizedBody413 pins the issue #33 transport limit on
// POST /v1/events: a body over eventBodyCapBytes must be rejected with 413
// before decoding, and the event must never reach the audit chain (no
// enqueue, so it can never appear in an export, however long we wait or how
// many times we flush).
//
// RED: CreateEvent (api/http/handlers.go) currently decodes the request body
// unbounded, so this oversized body is accepted (202) and the event is
// enqueued and later exported. Both assertions below are expected to fail
// until a MaxBytesReader-style cap lands on this route.
func testCreateEventBodyLimitOversizedBody413(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	store := memory.New()
	logger, _ := zap.NewDevelopment()
	cfg := testConfig()
	cfg.FlushInterval = 50 * time.Millisecond
	cfg.Storage, cfg.RuleStore, cfg.Log = store, memory.NewRules(), logger
	server := newServer(t, ctx, cfg)
	defer closeServer(t, server)

	tenantID := uuid.New()

	t.Log("\tGiven an event body larger than the 1 MiB transport cap")
	oversized := bloatedEvent(eventBodyCapBytes + 1)
	oversizedJSON, err := json.Marshal(oversized)
	require.NoError(t, err, "Failed to marshal oversized event: %v", err)
	require.Greater(t, len(oversizedJSON), eventBodyCapBytes,
		"Test fixture is not actually oversized: %d bytes", len(oversizedJSON))

	t.Log("\tWhen POSTing it to /v1/events")
	req := httptest.NewRequest(http.MethodPost, "/v1/events", bytes.NewReader(oversizedJSON))
	req.Header.Set("Authorization", "Bearer "+createJWT(tenantID))
	w := httptest.NewRecorder()
	server.ServeHTTP(w, req)

	t.Log("\tThen the response must be 413 Request Entity Too Large")
	if assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code,
		"Expected status %d, got %d: %s", http.StatusRequestEntityTooLarge, w.Code, w.Body.String()) {
		t.Logf("\t%s\tOversized body correctly rejected with 413\n", pass)
	}

	t.Log("\tAnd no event may ever appear in the tenant's export, however long we wait")
	err = server.Flush(ctx)
	require.NoError(t, err, "Flush: %v", err)

	exportReq := httptest.NewRequest(http.MethodGet, "/v1/export", nil)
	exportReq.Header.Set("Authorization", "Bearer "+createJWT(tenantID))
	exportW := httptest.NewRecorder()
	server.ServeHTTP(exportW, exportReq)

	require.Equal(t, http.StatusOK, exportW.Code,
		"Export request failed: status %d: %s", exportW.Code, exportW.Body.String())

	var exported []Event
	err = json.NewDecoder(exportW.Body).Decode(&exported)
	if exportW.Body.Len() > 0 {
		require.NoError(t, err, "Failed to decode export response: %v", err)
	}

	if assert.Empty(t, exported, "Expected 0 events after a rejected oversized body, got %d", len(exported)) {
		t.Logf("\t%s\tNo event was enqueued for the rejected body\n", pass)
	}
}

// TestCreateEventBodyLimit/NormalBody202 is the accompanying happy-path pin: a
// normal-size event must still be accepted (202) once a cap exists. This is
// expected to PASS both before and after the fix — it guards against an
// overzealous limit implementation breaking legitimate traffic.
func testCreateEventBodyLimitNormalBody202(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	store := memory.New()
	logger, _ := zap.NewDevelopment()
	cfg := testConfig()
	cfg.Storage, cfg.RuleStore, cfg.Log = store, memory.NewRules(), logger
	server := newServer(t, ctx, cfg)
	defer closeServer(t, server)

	tenantID := uuid.New()

	t.Log("\tGiven a normal, well-under-the-cap event body")
	normal := bloatedEvent(0)
	normalJSON, err := json.Marshal(normal)
	require.NoError(t, err, "Failed to marshal event: %v", err)
	require.Less(t, len(normalJSON), eventBodyCapBytes,
		"Test fixture is unexpectedly large: %d bytes", len(normalJSON))

	t.Log("\tWhen POSTing it to /v1/events")
	req := httptest.NewRequest(http.MethodPost, "/v1/events", bytes.NewReader(normalJSON))
	req.Header.Set("Authorization", "Bearer "+createJWT(tenantID))
	w := httptest.NewRecorder()
	server.ServeHTTP(w, req)

	t.Log("\tThen it must still be accepted")
	require.Equal(t, http.StatusAccepted, w.Code,
		"Expected status %d, got %d: %s", http.StatusAccepted, w.Code, w.Body.String())
	t.Logf("\t%s\tNormal-size event still accepted with 202\n", pass)
}
