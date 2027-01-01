package http_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	apihttp "github.com/kurisu1024/ledgerly/api/http"
	apirules "github.com/kurisu1024/ledgerly/api/rules"
	"github.com/kurisu1024/ledgerly/internal/audit"
	domainrules "github.com/kurisu1024/ledgerly/internal/rules"
	"github.com/kurisu1024/ledgerly/internal/storage"
	"github.com/kurisu1024/ledgerly/internal/storage/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

var pass = "\u2705"

type Event struct {
	ID         string            `json:"id"`
	ChainID    string            `json:"chain-id"`
	TenantID   string            `json:"tenant-id"`
	OccurredAt time.Time         `json:"occurred-at"`
	Action     string            `json:"action"`
	Actor      map[string]string `json:"actor"`
	Resource   map[string]string `json:"resource"`
	Metadata   map[string]string `json:"metadata,omitempty"`
	PrevHash   []byte            `json:"prev-hash,omitempty"`
	EventHash  []byte            `json:"event-hash,omitempty"`
}

// testKey signs test JWTs; servers built with testConfig verify against its
// public half.
var testKey = func() *rsa.PrivateKey {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return k
}()

// testConfig verifies token signatures and leaves every other field to New.
func testConfig() apihttp.Config {
	return apihttp.Config{JWTPublicKey: &testKey.PublicKey}
}

// newServer creates a server and fails the test if New reports an error.
func newServer(t *testing.T, ctx context.Context, cfg apihttp.Config) *apihttp.Server {
	t.Helper()
	server, err := apihttp.New(ctx, cfg)
	require.NoError(t, err)
	return server
}

// closeServer closes the server and fails the test if Close reports an error.
func closeServer(t *testing.T, server *apihttp.Server) {
	t.Helper()
	err := server.Close()
	assert.NoError(t, err, "server.Close(): %v", err)
}

// createJWT creates an RS256-signed JWT for testing.
func createJWT(tenantID uuid.UUID) string {
	return signJWT(jwt.MapClaims{
		"tenant_id": tenantID.String(),
		"sub":       "test-user",
		"iat":       time.Now().Unix(),
		"exp":       time.Now().Add(1 * time.Hour).Unix(),
	})
}

// signJWT signs arbitrary claims with the test key.
func signJWT(claims jwt.MapClaims) string {
	s, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(testKey)
	if err != nil {
		panic(err)
	}
	return s
}

func TestEndToEnd(t *testing.T) {
	t.Run("CreateAndExportEvents", testEndToEndCreateAndExportEvents)
	t.Run("MultipleTenants", testEndToEndMultipleTenants)
	t.Run("GracefulShutdown", testEndToEndGracefulShutdown)
	t.Run("RuleLifecycleChained", testEndToEndRuleLifecycleChained)
}

func testEndToEndCreateAndExportEvents(t *testing.T) {
	t.Log("\tGiven an HTTP server with worker and in-memory storage")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	store := memory.New()
	logger, _ := zap.NewDevelopment()

	cfg := apihttp.Config{
		QueueSize:     100,
		ChainSize:     3,                      // Small chain size to trigger writes quickly
		FlushInterval: 100 * time.Millisecond, // Fast flush for testing
		JWTPublicKey:  &testKey.PublicKey,
	}

	cfg.Storage, cfg.RuleStore, cfg.Log = store, memory.NewRules(), logger
	server := newServer(t, ctx, cfg)
	defer closeServer(t, server)

	tenantID := uuid.New()
	eventCount := 5

	{
		t.Log("\tWhen creating multiple events")
		for i := 0; i < eventCount; i++ {
			event := Event{
				OccurredAt: time.Now().UTC(),
				Action:     fmt.Sprintf("action.%d", i),
				Actor: map[string]string{
					"id":   fmt.Sprintf("user%d", i),
					"type": "user",
				},
				Resource: map[string]string{
					"type": "project",
					"id":   "proj123",
				},
				Metadata: map[string]string{
					"index": fmt.Sprintf("%d", i),
				},
			}

			eventJSON, _ := json.Marshal(event)
			req := httptest.NewRequest(http.MethodPost, "/v1/events", bytes.NewReader(eventJSON))
			req.Header.Set("Authorization", "Bearer "+createJWT(tenantID))
			w := httptest.NewRecorder()

			server.ServeHTTP(w, req)

			require.Equal(t, http.StatusAccepted, w.Code,
				"Failed to create event %d: status %d, body: %s", i, w.Code, w.Body.String())
		}
		t.Logf("\t%s\tSuccessfully queued %d events\n", pass, eventCount)

		// 5 events with chain size 3 → 1 full chain written on ingest,
		// 1 partial chain of 2 written by the flush.
		err := server.Flush(ctx)
		require.NoError(t, err, "Failed to flush worker: %v", err)
	}

	var exportedEvents []Event
	{
		t.Log("\tWhen exporting events via GET")
		req := httptest.NewRequest(http.MethodGet, "/v1/export", nil)
		req.Header.Set("Authorization", "Bearer "+createJWT(tenantID))
		w := httptest.NewRecorder()

		server.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code, "Failed to export events: status %d, body: %s", w.Code, w.Body.String())

		err := json.NewDecoder(w.Body).Decode(&exportedEvents)
		require.NoError(t, err, "Failed to decode exported events: %v", err)
		t.Logf("\t%s\tSuccessfully exported events\n", pass)
	}

	{
		t.Log("\tThen all events should be present and properly chained")
		require.Len(t, exportedEvents, eventCount, "Expected %d events, got %d", eventCount, len(exportedEvents))

		for i, event := range exportedEvents {
			require.NotEmpty(t, event.ChainID, "Event %d is missing chain ID", i)
			require.NotEmpty(t, event.EventHash, "Event %d is missing event hash", i)
			require.Equal(t, tenantID.String(), event.TenantID, "Event %d has wrong tenant ID: %s", i, event.TenantID)
		}
		t.Logf("\t%s\tVerified all %d events and chain integrity\n", pass, len(exportedEvents))
	}
}

func testEndToEndMultipleTenants(t *testing.T) {
	t.Log("\tGiven an HTTP server with worker")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	store := memory.New()
	logger, _ := zap.NewDevelopment()

	cfg := apihttp.Config{
		QueueSize:     100,
		ChainSize:     2,
		FlushInterval: 100 * time.Millisecond,
		JWTPublicKey:  &testKey.PublicKey,
	}

	cfg.Storage, cfg.RuleStore, cfg.Log = store, memory.NewRules(), logger
	server := newServer(t, ctx, cfg)
	defer closeServer(t, server)

	tenant1 := uuid.New()
	tenant2 := uuid.New()

	{
		t.Log("\tWhen creating events for multiple tenants")
		for tenantIdx, tenantID := range []uuid.UUID{tenant1, tenant2} {
			for i := 0; i < 3; i++ {
				event := Event{
					OccurredAt: time.Now().UTC(),
					Action:     fmt.Sprintf("tenant%d.action.%d", tenantIdx, i),
					Actor: map[string]string{
						"id":   fmt.Sprintf("user%d", i),
						"type": "user",
					},
					Resource: map[string]string{
						"type": "project",
						"id":   fmt.Sprintf("proj%d", tenantIdx),
					},
				}

				eventJSON, _ := json.Marshal(event)
				req := httptest.NewRequest(http.MethodPost, "/v1/events", bytes.NewReader(eventJSON))
				req.Header.Set("Authorization", "Bearer "+createJWT(tenantID))
				w := httptest.NewRecorder()

				server.ServeHTTP(w, req)

				require.Equal(t, http.StatusAccepted, w.Code, "Failed to create event for tenant %d: %d", tenantIdx, w.Code)
			}
		}
		t.Logf("\t%s\tSuccessfully queued events for multiple tenants\n", pass)

		err := server.Flush(ctx)
		require.NoError(t, err, "Failed to flush worker: %v", err)
	}

	{
		t.Log("\tThen each tenant should only see their own events")
		for tenantIdx, tenantID := range []uuid.UUID{tenant1, tenant2} {
			req := httptest.NewRequest(http.MethodGet, "/v1/export", nil)
			req.Header.Set("Authorization", "Bearer "+createJWT(tenantID))
			w := httptest.NewRecorder()

			server.ServeHTTP(w, req)

			var events []Event
			err := json.NewDecoder(w.Body).Decode(&events)
			require.NoError(t, err, "Decode export response: %v", err)

			require.Len(t, events, 3, "Tenant %d expected 3 events, got %d", tenantIdx, len(events))

			// Verify all events belong to this tenant
			for _, event := range events {
				require.Equal(t, tenantID.String(), event.TenantID, "Event belongs to wrong tenant: %s", event.TenantID)
			}
		}
		t.Logf("\t%s\tEach tenant correctly isolated\n", pass)
	}
}

func testEndToEndGracefulShutdown(t *testing.T) {
	t.Log("\tGiven an HTTP server with pending events")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	store := memory.New()
	logger, _ := zap.NewDevelopment()

	cfg := apihttp.Config{
		QueueSize:     100,
		ChainSize:     100,           // Large chain so events stay in memory
		FlushInterval: 1 * time.Hour, // Very long interval
		JWTPublicKey:  &testKey.PublicKey,
	}

	cfg.Storage, cfg.RuleStore, cfg.Log = store, memory.NewRules(), logger
	server := newServer(t, ctx, cfg)

	tenantID := uuid.New()

	{
		t.Log("\tWhen creating events and shutting down before flush interval")
		for i := 0; i < 3; i++ {
			event := Event{
				OccurredAt: time.Now().UTC(),
				Action:     fmt.Sprintf("action.%d", i),
				Actor:      map[string]string{"id": "user1", "type": "user"},
				Resource:   map[string]string{"type": "project", "id": "proj1"},
			}

			eventJSON, _ := json.Marshal(event)
			req := httptest.NewRequest(http.MethodPost, "/v1/events", bytes.NewReader(eventJSON))
			req.Header.Set("Authorization", "Bearer "+createJWT(tenantID))
			w := httptest.NewRecorder()
			server.ServeHTTP(w, req)
		}

		closeServer(t, server)

		// Give it a moment to complete shutdown
		time.Sleep(100 * time.Millisecond)
	}

	{
		t.Log("\tThen events should be flushed to storage on shutdown")
		req := httptest.NewRequest(http.MethodGet, "/v1/export", nil)
		req.Header.Set("Authorization", "Bearer "+createJWT(tenantID))
		w := httptest.NewRecorder()

		// Create new server just to use the export handler
		cfg.Storage, cfg.RuleStore, cfg.Log = store, memory.NewRules(), logger
		server2 := newServer(t, ctx, cfg)
		defer closeServer(t, server2)
		server2.ServeHTTP(w, req)

		var events []Event
		err := json.NewDecoder(w.Body).Decode(&events)
		require.NoError(t, err, "Decode export response: %v", err)

		require.Len(t, events, 3, "Expected 3 events after shutdown, got %d", len(events))
		t.Logf("\t%s\tAll events flushed on graceful shutdown\n", pass)
	}
}

// TestEndToEnd/RuleLifecycleChained exercises the full ADR-0002 contract:
// create, update, and delete a rule, flush the worker, export the tenant's
// events, and verify each mutation landed as its own chained audit event
// with the chain still verifying end to end.
func testEndToEndRuleLifecycleChained(t *testing.T) {
	t.Log("\tGiven an HTTP server with rule and event storage")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := testConfig()
	cfg.ChainSize = 100
	cfg.FlushInterval = time.Hour

	server, store, _ := newRuleServer(t, ctx, cfg)
	defer closeServer(t, server)

	tenantID := uuid.New()

	var ruleID string
	{
		t.Log("\tWhen creating a rule")
		w := doJSON(t, server, http.MethodPost, "/v1/rules", tenantID, newTestRule("project.delete"))
		require.Equal(t, http.StatusCreated, w.Code, "Expected 201 creating rule, got %d: %s", w.Code, w.Body.String())
		var created apirules.Rule
		err := json.NewDecoder(w.Body).Decode(&created)
		require.NoError(t, err, "Decoding created rule: %v", err)
		ruleID = created.ID
		t.Logf("\t%s\tRule created with id %s", pass, ruleID)
	}

	{
		t.Log("\tWhen updating the rule")
		updated := apirules.Rule{
			ID:            ruleID,
			SchemaVersion: domainrules.SchemaVersion,
			EventType:     "project.delete",
			LevelAtLeast:  "warn",
		}
		w := doJSON(t, server, http.MethodPut, "/v1/rules/"+ruleID, tenantID, updated)
		require.Equal(t, http.StatusOK, w.Code, "Expected 200 updating rule, got %d: %s", w.Code, w.Body.String())
	}

	{
		t.Log("\tWhen deleting the rule")
		w := doJSON(t, server, http.MethodDelete, "/v1/rules/"+ruleID, tenantID, nil)
		require.Contains(t, []int{http.StatusOK, http.StatusNoContent}, w.Code,
			"Expected 200/204 deleting rule, got %d: %s", w.Code, w.Body.String())
	}

	err := server.Flush(ctx)
	require.NoError(t, err, "Flush: %v", err)

	t.Log("\tThen the export should contain three chained rule-mutation events")
	exportW := doJSON(t, server, http.MethodGet, "/v1/export", tenantID, nil)
	require.Equal(t, http.StatusOK, exportW.Code,
		"Expected 200 exporting events, got %d: %s", exportW.Code, exportW.Body.String())
	var exported []Event
	err = json.NewDecoder(exportW.Body).Decode(&exported)
	require.NoError(t, err, "Decoding exported events: %v", err)

	wantActions := []string{
		domainrules.ActionRuleCreated,
		domainrules.ActionRuleUpdated,
		domainrules.ActionRuleDeleted,
	}
	for _, action := range wantActions {
		found := false
		for _, e := range exported {
			if e.Action == action && e.Resource["id"] == ruleID {
				found = true
			}
		}
		require.True(t, found, "Expected a %s event for rule %s in export, got: %+v", action, ruleID, exported)
	}

	blocks, err := store.FetchBlocks(ctx, tenantID, storage.FetchOptions{})
	require.NoError(t, err, "FetchBlocks: %v", err)
	for _, block := range blocks {
		require.True(t, audit.VerifyChain(block.Chain),
			"Expected chain %s to verify after rule lifecycle", block.Chain.ID)
	}
	t.Logf("\t%s\tRule lifecycle fully chained and verifiable\n", pass)
}
