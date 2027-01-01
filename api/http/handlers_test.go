package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/kurisu1024/ledgerly/internal/storage/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestCreateEvent(t *testing.T) {
	t.Run("Accepted", testCreateEventAccepted)
	t.Run("IgnoresBodyTenantID", testCreateEventIgnoresBodyTenantID)
}

func testCreateEventAccepted(t *testing.T) {
	t.Log("\tGiven an HTTP server with in-memory storage")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	store := memory.New()
	logger, _ := zap.NewDevelopment()
	cfg := testConfig()
	cfg.Storage, cfg.RuleStore, cfg.Log = store, memory.NewRules(), logger
	server := newServer(t, ctx, cfg)
	defer closeServer(t, server)

	tenantID := uuid.New()

	event := Event{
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
			"reason": "test event",
		},
	}

	var createdEvent Event
	{
		t.Log("\tWhen creating an event via POST")
		eventJSON, err := json.Marshal(event)
		require.NoError(t, err, "Failed to marshal event: %v", err)

		req := httptest.NewRequest(http.MethodPost, "/v1/events", bytes.NewReader(eventJSON))
		req.Header.Set("Authorization", "Bearer "+createJWT(tenantID))
		w := httptest.NewRecorder()

		server.ServeHTTP(w, req)

		require.Equal(t, http.StatusAccepted, w.Code,
			"Expected status %d, got %d: %s", http.StatusAccepted, w.Code, w.Body.String())
		t.Logf("\t%s\tSuccessfully queued event with status %d\n", pass, w.Code)

		err = json.NewDecoder(w.Body).Decode(&createdEvent)
		require.NoError(t, err, "Failed to decode response: %v", err)
	}

	{
		t.Log("\tThen the created event should have an ID and tenant ID")
		require.NotEmpty(t, createdEvent.ID, "Event ID is empty")
		require.Equal(t, tenantID.String(), createdEvent.TenantID,
			"Tenant ID mismatch: got %s, want %s", createdEvent.TenantID, tenantID.String())
		require.Equal(t, event.Action, createdEvent.Action,
			"Action mismatch: got %s, want %s", createdEvent.Action, event.Action)
		t.Logf("\t%s\tCreated event has correct fields\n", pass)
	}
}

func TestExportEvents(t *testing.T) {
	t.Run("ReturnsCreatedEvent", testExportEventsReturnsCreatedEvent)
	t.Run("BlockIDOtherTenantEmpty", testExportEventsBlockIDOtherTenantEmpty)
}

func testExportEventsReturnsCreatedEvent(t *testing.T) {
	t.Log("\tGiven an HTTP server with stored events")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	store := memory.New()
	logger, _ := zap.NewDevelopment()
	cfg := testConfig()
	cfg.FlushInterval = 100 * time.Millisecond
	cfg.Storage, cfg.RuleStore, cfg.Log = store, memory.NewRules(), logger
	server := newServer(t, ctx, cfg)
	defer closeServer(t, server)

	tenantID := uuid.New()

	event := Event{
		OccurredAt: time.Now().UTC(),
		Action:     "project.create",
		Actor: map[string]string{
			"id":   "user123",
			"type": "user",
		},
		Resource: map[string]string{
			"type": "project",
			"id":   "proj123",
		},
	}

	{
		t.Log("\tWhen creating an event")
		eventJSON, _ := json.Marshal(event)
		req := httptest.NewRequest(http.MethodPost, "/v1/events", bytes.NewReader(eventJSON))
		req.Header.Set("Authorization", "Bearer "+createJWT(tenantID))
		w := httptest.NewRecorder()
		server.ServeHTTP(w, req)

		require.Equal(t, http.StatusAccepted, w.Code, "Failed to create event: status %d", w.Code)
		t.Logf("\t%s\tSuccessfully created event\n", pass)

		err := server.Flush(ctx)
		require.NoError(t, err, "Failed to flush worker: %v", err)
	}

	var events []Event
	{
		t.Log("\tWhen exporting events via GET")
		req := httptest.NewRequest(http.MethodGet, "/v1/export", nil)
		req.Header.Set("Authorization", "Bearer "+createJWT(tenantID))
		w := httptest.NewRecorder()

		server.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code, "Expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
		t.Logf("\t%s\tSuccessfully exported events with status %d\n", pass, w.Code)

		err := json.NewDecoder(w.Body).Decode(&events)
		require.NoError(t, err, "Failed to decode response: %v", err)
	}

	{
		t.Log("\tThen the response should contain the created event")
		require.NotEmpty(t, events, "Expected at least 1 event, got 0")
		require.Equal(t, event.Action, events[0].Action,
			"Action mismatch: got %s, want %s", events[0].Action, event.Action)
		t.Logf("\t%s\tExported events contain correct data\n", pass)
	}
}

func TestMissingAuthHeader(t *testing.T) {
	t.Log("\tGiven an HTTP server")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	store := memory.New()
	logger, _ := zap.NewDevelopment()
	cfg := testConfig()
	cfg.Storage, cfg.RuleStore, cfg.Log = store, memory.NewRules(), logger
	server := newServer(t, ctx, cfg)
	defer closeServer(t, server)

	{
		t.Log("\tWhen creating an event without Authorization header")
		event := Event{Action: "test"}
		eventJSON, _ := json.Marshal(event)

		req := httptest.NewRequest(http.MethodPost, "/v1/events", bytes.NewReader(eventJSON))
		w := httptest.NewRecorder()

		server.ServeHTTP(w, req)

		require.Equal(t, http.StatusUnauthorized, w.Code, "Expected status %d, got %d", http.StatusUnauthorized, w.Code)
		t.Logf("\t%s\tCorrectly rejected missing auth header with status %d\n", pass, w.Code)
	}
}

func TestInvalidTenantID(t *testing.T) {
	t.Log("\tGiven an HTTP server")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	store := memory.New()
	logger, _ := zap.NewDevelopment()
	cfg := testConfig()
	cfg.Storage, cfg.RuleStore, cfg.Log = store, memory.NewRules(), logger
	server := newServer(t, ctx, cfg)
	defer closeServer(t, server)

	{
		t.Log("\tWhen creating an event with an invalid JWT token")
		event := Event{Action: "test"}
		eventJSON, _ := json.Marshal(event)

		// Properly signed token with an invalid tenant ID, so the failure
		// exercised is the tenant check, not the signature check.
		invalidJWT := signJWT(jwt.MapClaims{
			"tenant_id": "invalid-uuid",
			"sub":       "test-user",
			"exp":       time.Now().Add(time.Hour).Unix(),
		})

		req := httptest.NewRequest(http.MethodPost, "/v1/events", bytes.NewReader(eventJSON))
		req.Header.Set("Authorization", "Bearer "+invalidJWT)
		w := httptest.NewRecorder()

		server.ServeHTTP(w, req)

		require.Equal(t, http.StatusUnauthorized, w.Code, "Expected status %d, got %d", http.StatusUnauthorized, w.Code)
		t.Logf("\t%s\tCorrectly rejected invalid tenant ID with status %d\n", pass, w.Code)
	}
}

// An event is stored under the tenant of the token. A tenant ID in the
// request body is ignored (docs/go-guide.md, section 9).
func testCreateEventIgnoresBodyTenantID(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := testConfig()
	cfg.Storage, cfg.RuleStore, cfg.Log = memory.New(), memory.NewRules(), zap.NewNop()
	server := newServer(t, ctx, cfg)
	defer closeServer(t, server)

	tokenTenant := uuid.New()
	bodyTenant := uuid.New()
	body := []byte(`{"tenant-id":"` + bodyTenant.String() + `","occurred-at":"2026-01-02T03:04:05Z",` +
		`"action":"project.create","actor":{"id":"user1","type":"user"},"resource":{"type":"project","id":"p1"}}`)

	w := doRawJSON(t, server, http.MethodPost, "/v1/events", tokenTenant, body)
	require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())

	var accepted Event
	require.NoError(t, json.NewDecoder(w.Body).Decode(&accepted))
	assert.Equal(t, tokenTenant.String(), accepted.TenantID, "the 202 response does not name the token's tenant")

	require.NoError(t, server.Flush(ctx))

	w = exportAsOf(server, tokenTenant, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var stored []Event
	require.NoError(t, json.NewDecoder(w.Body).Decode(&stored))
	if assert.Len(t, stored, 1, "the event is not stored under the token's tenant") {
		assert.Equal(t, tokenTenant.String(), stored[0].TenantID)
	}

	w = exportAsOf(server, bodyTenant, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var leaked []Event
	require.NoError(t, json.NewDecoder(w.Body).Decode(&leaked))
	assert.Empty(t, leaked, "the event is stored under the tenant ID from the request body")
}

// An export by block ID never returns another tenant's block
// (docs/go-guide.md, section 9).
func testExportEventsBlockIDOtherTenantEmpty(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	store := memory.New()
	cfg := testConfig()
	cfg.Storage, cfg.RuleStore, cfg.Log = store, memory.NewRules(), zap.NewNop()
	server := newServer(t, ctx, cfg)
	defer closeServer(t, server)

	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	tenantA, tenantB := uuid.New(), uuid.New()
	blockA := writeChain(t, ctx, store, tenantA, asOfEventAt(tenantA, at, "project.create"))
	// The store treats a tenant with blocks and a tenant without any differently,
	// so the export is tried as both.
	writeChain(t, ctx, store, tenantB, asOfEventAt(tenantB, at, "project.create"))

	export := func(tenantID uuid.UUID) []Event {
		w := exportAsOf(server, tenantID, "blockID="+blockA.ID.String())
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var got []Event
		require.NoError(t, json.NewDecoder(w.Body).Decode(&got))
		return got
	}

	require.Len(t, export(tenantA), 1, "tenant A cannot export its own block, so the cases below prove nothing")
	assert.Empty(t, export(tenantB), "tenant B, which holds a block of its own, exported tenant A's block")
	assert.Empty(t, export(uuid.New()), "a tenant that holds no block exported tenant A's block")
}
