package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	apihttp "github.com/kurisu1024/ledgerly/api/http"
	apirules "github.com/kurisu1024/ledgerly/api/rules"
	"github.com/kurisu1024/ledgerly/internal/audit"
	domainrules "github.com/kurisu1024/ledgerly/internal/rules"
	"github.com/kurisu1024/ledgerly/internal/storage"
	"github.com/kurisu1024/ledgerly/internal/storage/memory"
	"github.com/stretchr/testify/require"
)

// newRuleServer builds a server wired with both event and rule storage,
// signature-verified JWTs (testConfig), and returns the rule store
// directly so tests can assert on it without another round-trip through
// the HTTP API.
func newRuleServer(t *testing.T, ctx context.Context, cfg apihttp.Config) (*apihttp.Server, *memory.InMemory, *memory.Rules) {
	store := memory.New()
	ruleStore := memory.NewRules()
	logger := slog.Default()
	cfg.Storage, cfg.RuleStore, cfg.Log = store, ruleStore, logger
	server := newServer(t, ctx, cfg)
	return server, store, ruleStore
}

func doJSON(t *testing.T, server *apihttp.Server, method, path string, tenantID uuid.UUID, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		require.NoError(t, err, "marshaling request body: %v", err)
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Authorization", "Bearer "+createJWT(tenantID))
	w := httptest.NewRecorder()
	server.ServeHTTP(w, req)
	return w
}

func newTestRule(eventType string) apirules.Rule {
	return apirules.Rule{
		SchemaVersion: domainrules.SchemaVersion,
		EventType:     eventType,
		LevelAtLeast:  "error",
	}
}

func TestRules(t *testing.T) {
	t.Run("CRUDRoundTrip", testRulesCRUDRoundTrip)
	t.Run("CrossTenant404", testRulesCrossTenant404)
	t.Run("ETagIfNoneMatch", testRulesETagIfNoneMatch)
	t.Run("ChainedAuditEventOnCreate", testRulesChainedAuditEventOnCreate)
	t.Run("PerTenantCap", testRulesPerTenantCap)
}

func testRulesCRUDRoundTrip(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	server, _, _ := newRuleServer(t, ctx, testConfig())
	defer closeServer(t, server)
	tenantID := uuid.New()

	t.Log("\tWhen creating a rule via POST /v1/rules")
	createW := doJSON(t, server, http.MethodPost, "/v1/rules", tenantID, newTestRule("project.delete"))
	require.Equal(t, http.StatusCreated, createW.Code,
		"Expected 201 creating rule, got %d: %s", createW.Code, createW.Body.String())
	var created apirules.Rule
	err := json.NewDecoder(createW.Body).Decode(&created)
	require.NoError(t, err, "Decoding created rule: %v", err)
	require.NotEmpty(t, created.ID, "Expected created rule to have an ID")
	t.Logf("\t%s\tRule created with id %s", pass, created.ID)

	t.Log("\tWhen fetching the rule via GET /v1/rules/{id}")
	getW := doJSON(t, server, http.MethodGet, "/v1/rules/"+created.ID, tenantID, nil)
	require.Equal(t, http.StatusOK, getW.Code,
		"Expected 200 fetching rule, got %d: %s", getW.Code, getW.Body.String())

	t.Log("\tWhen listing rules via GET /v1/rules")
	listW := doJSON(t, server, http.MethodGet, "/v1/rules", tenantID, nil)
	require.Equal(t, http.StatusOK, listW.Code,
		"Expected 200 listing rules, got %d: %s", listW.Code, listW.Body.String())
	var list apirules.RuleList
	err = json.NewDecoder(listW.Body).Decode(&list)
	require.NoError(t, err, "Decoding rule list: %v", err)
	require.Equal(t, domainrules.SchemaVersion, list.SchemaVersion,
		"Expected envelope schema-version %d, got %d", domainrules.SchemaVersion, list.SchemaVersion)
	require.Len(t, list.Rules, 1, "Expected 1 rule in list, got %d", len(list.Rules))

	t.Log("\tWhen updating the rule via PUT /v1/rules/{id}")
	updated := created
	updated.LevelAtLeast = "warn"
	updateW := doJSON(t, server, http.MethodPut, "/v1/rules/"+created.ID, tenantID, updated)
	require.Equal(t, http.StatusOK, updateW.Code,
		"Expected 200 updating rule, got %d: %s", updateW.Code, updateW.Body.String())

	t.Log("\tWhen deleting the rule via DELETE /v1/rules/{id}")
	deleteW := doJSON(t, server, http.MethodDelete, "/v1/rules/"+created.ID, tenantID, nil)
	require.Contains(t, []int{http.StatusOK, http.StatusNoContent}, deleteW.Code,
		"Expected 200/204 deleting rule, got %d: %s", deleteW.Code, deleteW.Body.String())

	t.Log("\tThen fetching the deleted rule should 404")
	goneW := doJSON(t, server, http.MethodGet, "/v1/rules/"+created.ID, tenantID, nil)
	require.Equal(t, http.StatusNotFound, goneW.Code, "Expected 404 after delete, got %d", goneW.Code)
	t.Logf("\t%s\tFull CRUD round trip verified", pass)
}

func testRulesCrossTenant404(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	server, _, _ := newRuleServer(t, ctx, testConfig())
	defer closeServer(t, server)

	owner := uuid.New()
	intruder := uuid.New()

	createW := doJSON(t, server, http.MethodPost, "/v1/rules", owner, newTestRule("project.delete"))
	require.Equal(t, http.StatusCreated, createW.Code,
		"Expected 201 creating rule, got %d: %s", createW.Code, createW.Body.String())
	var created apirules.Rule
	err := json.NewDecoder(createW.Body).Decode(&created)
	require.NoError(t, err, "Decoding created rule: %v", err)

	t.Log("\tWhen a different tenant fetches the owner's rule by ID")
	getW := doJSON(t, server, http.MethodGet, "/v1/rules/"+created.ID, intruder, nil)
	require.Equal(t, http.StatusNotFound, getW.Code,
		"Expected 404 for cross-tenant GET, got %d: %s", getW.Code, getW.Body.String())

	t.Log("\tWhen a different tenant tries to update the owner's rule")
	updateW := doJSON(t, server, http.MethodPut, "/v1/rules/"+created.ID, intruder, created)
	require.Equal(t, http.StatusNotFound, updateW.Code,
		"Expected 404 for cross-tenant PUT, got %d: %s", updateW.Code, updateW.Body.String())

	t.Log("\tWhen a different tenant tries to delete the owner's rule")
	deleteW := doJSON(t, server, http.MethodDelete, "/v1/rules/"+created.ID, intruder, nil)
	require.Equal(t, http.StatusNotFound, deleteW.Code,
		"Expected 404 for cross-tenant DELETE, got %d: %s", deleteW.Code, deleteW.Body.String())
	t.Logf("\t%s\tCross-tenant rule access correctly 404s", pass)
}

func testRulesETagIfNoneMatch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	server, _, _ := newRuleServer(t, ctx, testConfig())
	defer closeServer(t, server)
	tenantID := uuid.New()

	createW := doJSON(t, server, http.MethodPost, "/v1/rules", tenantID, newTestRule("project.delete"))
	require.Equal(t, http.StatusCreated, createW.Code,
		"Expected 201 creating rule, got %d: %s", createW.Code, createW.Body.String())

	t.Log("\tWhen listing rules without If-None-Match")
	req := httptest.NewRequest(http.MethodGet, "/v1/rules", nil)
	req.Header.Set("Authorization", "Bearer "+createJWT(tenantID))
	w := httptest.NewRecorder()
	server.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, "Expected 200, got %d: %s", w.Code, w.Body.String())
	etag := w.Header().Get("ETag")
	require.NotEmpty(t, etag, "Expected an ETag header on the rule list response")

	t.Log("\tWhen re-listing with a matching If-None-Match")
	req2 := httptest.NewRequest(http.MethodGet, "/v1/rules", nil)
	req2.Header.Set("Authorization", "Bearer "+createJWT(tenantID))
	req2.Header.Set("If-None-Match", etag)
	w2 := httptest.NewRecorder()
	server.ServeHTTP(w2, req2)
	require.Equal(t, http.StatusNotModified, w2.Code,
		"Expected 304 for matching ETag, got %d: %s", w2.Code, w2.Body.String())

	t.Log("\tWhen re-listing with a stale If-None-Match")
	req3 := httptest.NewRequest(http.MethodGet, "/v1/rules", nil)
	req3.Header.Set("Authorization", "Bearer "+createJWT(tenantID))
	req3.Header.Set("If-None-Match", `"stale-etag"`)
	w3 := httptest.NewRecorder()
	server.ServeHTTP(w3, req3)
	require.Equal(t, http.StatusOK, w3.Code, "Expected 200 for stale ETag, got %d", w3.Code)
	t.Logf("\t%s\tETag / If-None-Match semantics verified", pass)
}

func TestRuleMutation(t *testing.T) {
	t.Run("QueueFull503StoreUnchanged", testRuleMutationQueueFull503StoreUnchanged)
	t.Run("OversizedBody413", testRuleMutationOversizedBody413)
}

// TestRuleMutation/QueueFull503StoreUnchanged pins the ADR-0002
// invariant: a rule mutation is never accepted without its audit event.
// The worker is stopped (by cancelling its context) so the queue's single
// slot fills deterministically, forcing the handler's internal enqueue —
// and therefore the whole mutation — to fail.
func testRuleMutationQueueFull503StoreUnchanged(t *testing.T) {
	workerCtx, cancelWorker := context.WithCancel(context.Background())

	cfg := testConfig()
	cfg.QueueSize = 1
	server, _, ruleStore := newRuleServer(t, workerCtx, cfg)
	defer closeServer(t, server)

	tenantID := uuid.New()

	seeded := domainrules.Rule{
		ID:            uuid.New(),
		TenantID:      tenantID,
		SchemaVersion: domainrules.SchemaVersion,
		EventType:     "project.delete",
		LevelAtLeast:  "error",
	}
	_, err := ruleStore.MutateRules(context.Background(), tenantID, func(current []domainrules.Rule) ([]domainrules.Rule, error) {
		return append(current, seeded), nil
	})
	require.NoError(t, err, "Seeding rule store: %v", err)

	t.Log("\tGiven the worker has stopped draining the queue")
	cancelWorker()
	flushCtx, flushCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer flushCancel()
	for {
		err := server.Flush(flushCtx)
		if errors.Is(err, audit.ErrWorkerStopped) {
			break
		}
		require.NoError(t, err, "Waiting for worker to stop: %v", err)
		time.Sleep(time.Millisecond)
	}

	t.Log("\tWhen the queue's only slot is filled by an unrelated event")
	fillW := doJSON(t, server, http.MethodPost, "/v1/events", tenantID, map[string]any{
		"action":   "noise",
		"actor":    map[string]string{"id": "u", "type": "user"},
		"resource": map[string]string{"type": "x", "id": "y"},
	})
	require.Equal(t, http.StatusAccepted, fillW.Code,
		"Expected the filler event to be queued (202), got %d: %s", fillW.Code, fillW.Body.String())

	t.Log("\tAnd a rule mutation is attempted")
	mutW := doJSON(t, server, http.MethodPost, "/v1/rules", tenantID, newTestRule("project.create"))
	require.Equal(t, http.StatusServiceUnavailable, mutW.Code,
		"Expected 503 when the audit queue is full, got %d: %s", mutW.Code, mutW.Body.String())

	t.Log("\tThen the rule store must be unchanged")
	got, err := ruleStore.ListRules(context.Background(), tenantID)
	require.NoError(t, err, "ListRules: %v", err)
	require.Len(t, got, 1, "Expected only the seeded rule to remain, got %+v", got)
	require.Equal(t, seeded.ID, got[0].ID, "Expected only the seeded rule to remain, got %+v", got)
	t.Logf("\t%s\tQueue-full mutation correctly aborted, store unchanged", pass)
}

// sharedSliceRuleStore hands the mutate function its own slice, not a copy.
// The storage.RuleStore interface allows that. The embedded interface is nil:
// only MutateRules is called.
type sharedSliceRuleStore struct {
	storage.RuleStore
	rules []domainrules.Rule
}

func (s *sharedSliceRuleStore) MutateRules(_ context.Context, _ uuid.UUID, fn storage.MutateRulesFunc) ([]domainrules.Rule, error) {
	updated, err := fn(s.rules)
	if err != nil {
		return nil, err
	}
	s.rules = updated
	return updated, nil
}

// TestCreateRuleRejectedLeavesStoreSliceUnchanged pins one rule: a rejected
// create writes nothing into the slice the store shared, spare capacity included.
func TestCreateRuleRejectedLeavesStoreSliceUnchanged(t *testing.T) {
	workerCtx, cancelWorker := context.WithCancel(context.Background())

	// Length 1 and capacity 2: an append to this slice writes into its array.
	backing := make([]domainrules.Rule, 2)
	backing[0] = domainrules.Rule{ID: uuid.New(), SchemaVersion: domainrules.SchemaVersion}
	ruleStore := &sharedSliceRuleStore{rules: backing[:1]}

	// One slot and no worker to receive: once an event fills the slot, every
	// audit enqueue finds a full queue.
	cfg := testConfig()
	cfg.QueueSize = 1
	cfg.Storage, cfg.RuleStore, cfg.Log = memory.New(), ruleStore, slog.New(slog.DiscardHandler)
	server := newServer(t, workerCtx, cfg)
	defer closeServer(t, server)

	cancelWorker()
	flushCtx, cancelFlush := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelFlush()
	for {
		err := server.Flush(flushCtx)
		if errors.Is(err, audit.ErrWorkerStopped) {
			break
		}
		require.NoError(t, err, "waiting for the worker to stop: %v", err)
	}

	fill := doJSON(t, server, http.MethodPost, "/v1/events", uuid.New(), map[string]any{
		"action":   "noise",
		"actor":    map[string]string{"id": "u", "type": "user"},
		"resource": map[string]string{"type": "x", "id": "y"},
	})
	require.Equal(t, http.StatusAccepted, fill.Code,
		"expected the filler event to take the queue's only slot (202), got %d: %s", fill.Code, fill.Body.String())

	w := doJSON(t, server, http.MethodPost, "/v1/rules", uuid.New(), newTestRule("project.create"))
	require.Equal(t, http.StatusServiceUnavailable, w.Code,
		"expected 503 when the audit queue is full, got %d: %s", w.Code, w.Body.String())

	got := backing[1]
	require.Equal(t, uuid.Nil, got.ID,
		"rejected rule %s (event type %q) was written into the store's slice", got.ID, got.EventType)
}

// TestRules/ChainedAuditEventOnCreate pins the ADR-0002 requirement that
// every rule mutation is itself a chained audit event: actor is the JWT
// subject, resource identifies the rule, metadata carries old/new
// canonical JSON and the post-mutation ETag, and the resulting chain still
// verifies.
func testRulesChainedAuditEventOnCreate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := testConfig()
	cfg.ChainSize = 100
	cfg.FlushInterval = time.Hour
	server, store, _ := newRuleServer(t, ctx, cfg)
	defer closeServer(t, server)

	tenantID := uuid.New()

	createW := doJSON(t, server, http.MethodPost, "/v1/rules", tenantID, newTestRule("project.delete"))
	require.Equal(t, http.StatusCreated, createW.Code,
		"Expected 201 creating rule, got %d: %s", createW.Code, createW.Body.String())
	var created apirules.Rule
	err := json.NewDecoder(createW.Body).Decode(&created)
	require.NoError(t, err, "Decoding created rule: %v", err)

	err = server.Flush(ctx)
	require.NoError(t, err, "Flush: %v", err)

	exportW := doJSON(t, server, http.MethodGet, "/v1/export", tenantID, nil)
	require.Equal(t, http.StatusOK, exportW.Code,
		"Expected 200 exporting events, got %d: %s", exportW.Code, exportW.Body.String())
	var exported []Event
	err = json.NewDecoder(exportW.Body).Decode(&exported)
	require.NoError(t, err, "Decoding exported events: %v", err)

	var ruleEvent *Event
	for i := range exported {
		if exported[i].Action == domainrules.ActionRuleCreated {
			ruleEvent = &exported[i]
		}
	}
	require.NotNil(t, ruleEvent,
		"Expected a %s event in the export, got actions: %+v", domainrules.ActionRuleCreated, exported)
	require.Equal(t, "test-user", ruleEvent.Actor["sub"],
		"Expected actor sub %q, got %+v", "test-user", ruleEvent.Actor)
	require.Equal(t, "trigger-rule", ruleEvent.Resource["type"],
		"Expected resource {trigger-rule, %s}, got %+v", created.ID, ruleEvent.Resource)
	require.Equal(t, created.ID, ruleEvent.Resource["id"],
		"Expected resource {trigger-rule, %s}, got %+v", created.ID, ruleEvent.Resource)
	require.NotEmpty(t, ruleEvent.Metadata["new-rule"],
		"Expected metadata[new-rule] to carry the created rule's canonical JSON")
	require.Empty(t, ruleEvent.Metadata["old-rule"],
		"Expected no old-rule metadata on create, got %q", ruleEvent.Metadata["old-rule"])
	require.NotEmpty(t, ruleEvent.Metadata["etag"], "Expected metadata[etag] to carry the post-mutation ETag")

	blocks, err := store.FetchBlocks(ctx, tenantID, storage.FetchOptions{})
	require.NoError(t, err, "FetchBlocks: %v", err)
	for _, block := range blocks {
		require.True(t, audit.VerifyChain(block.Chain),
			"Expected chain %s to verify after rule-mutation event", block.Chain.ID)
	}
	t.Logf("\t%s\tRule creation chained as a verifiable audit event", pass)
}

// doRawJSON sends a raw (pre-marshaled) body so tests can exceed the
// transport limit without json.Marshal getting in the way.
func doRawJSON(t *testing.T, server *apihttp.Server, method, path string, tenantID uuid.UUID, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+createJWT(tenantID))
	w := httptest.NewRecorder()
	server.ServeHTTP(w, req)
	return w
}

// TestRuleMutation/OversizedBody413 pins the issue #24 transport limit on
// rule mutations: bodies over 64 KiB are rejected with 413 before decoding,
// the rule store is unchanged, and no audit event is chained.
func testRuleMutationOversizedBody413(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := testConfig()
	cfg.ChainSize = 1000
	cfg.FlushInterval = time.Hour
	server, store, ruleStore := newRuleServer(t, ctx, cfg)
	defer closeServer(t, server)

	tenantID := uuid.New()

	t.Log("\tGiven one valid rule already exists")
	createW := doJSON(t, server, http.MethodPost, "/v1/rules", tenantID, newTestRule("project.delete"))
	require.Equal(t, http.StatusCreated, createW.Code,
		"Expected 201 creating seed rule, got %d: %s", createW.Code, createW.Body.String())
	var created apirules.Rule
	err := json.NewDecoder(createW.Body).Decode(&created)
	require.NoError(t, err, "Decoding created rule: %v", err)

	oversized := []byte(`{"schema-version":1,"event-type":"project.delete","level-at-least":"` +
		strings.Repeat("a", 65<<10) + `"}`)

	t.Log("\tWhen POSTing a rule body larger than 64 KiB")
	postW := doRawJSON(t, server, http.MethodPost, "/v1/rules", tenantID, oversized)
	require.Equal(t, http.StatusRequestEntityTooLarge, postW.Code,
		"Expected 413 for oversized create, got %d: %s", postW.Code, postW.Body.String())

	t.Log("\tAnd PUTting a rule body larger than 64 KiB")
	putW := doRawJSON(t, server, http.MethodPut, "/v1/rules/"+created.ID, tenantID, oversized)
	require.Equal(t, http.StatusRequestEntityTooLarge, putW.Code,
		"Expected 413 for oversized update, got %d: %s", putW.Code, putW.Body.String())

	t.Log("\tThen the rule store must be unchanged")
	rs, err := ruleStore.ListRules(context.Background(), tenantID)
	require.NoError(t, err, "ListRules: %v", err)
	require.Len(t, rs, 1, "Expected only the unmodified seed rule, got %+v", rs)
	require.Equal(t, created.ID, rs[0].ID.String(), "Expected only the unmodified seed rule, got %+v", rs)
	require.Equal(t, "error", rs[0].LevelAtLeast, "Expected only the unmodified seed rule, got %+v", rs)

	t.Log("\tAnd no audit event was chained for the rejected mutations")
	err = server.Flush(ctx)
	require.NoError(t, err, "Flush: %v", err)
	blocks, err := store.FetchBlocks(ctx, tenantID, storage.FetchOptions{})
	require.NoError(t, err, "FetchBlocks: %v", err)
	var creates, updates int
	for _, block := range blocks {
		for _, e := range block.Chain.Events {
			switch e.Action {
			case domainrules.ActionRuleCreated:
				creates++
			case domainrules.ActionRuleUpdated:
				updates++
			}
		}
	}
	require.Equal(t, 1, creates,
		"Expected exactly 1 rule.created and 0 rule.updated events, got %d/%d", creates, updates)
	require.Equal(t, 0, updates,
		"Expected exactly 1 rule.created and 0 rule.updated events, got %d/%d", creates, updates)
	t.Logf("\t%s\tOversized bodies rejected with 413, store and chain untouched", pass)
}

// TestRules/PerTenantCap pins the issue #24 rules-per-tenant cap: once a
// tenant holds MaxRulesPerTenant rules, further creates fail with 409 and
// the store stays at the cap.
func testRulesPerTenantCap(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	server, _, ruleStore := newRuleServer(t, ctx, testConfig())
	defer closeServer(t, server)

	tenantID := uuid.New()

	t.Logf("\tGiven a tenant filled to the cap of %d rules", domainrules.MaxRulesPerTenant)
	for i := 0; i < domainrules.MaxRulesPerTenant; i++ {
		w := doJSON(t, server, http.MethodPost, "/v1/rules", tenantID, newTestRule(fmt.Sprintf("event.%d", i)))
		require.Equal(t, http.StatusCreated, w.Code,
			"Expected 201 creating rule %d, got %d: %s", i, w.Code, w.Body.String())
	}

	t.Log("\tWhen creating one rule past the cap")
	overW := doJSON(t, server, http.MethodPost, "/v1/rules", tenantID, newTestRule("event.overflow"))
	require.Equal(t, http.StatusConflict, overW.Code,
		"Expected 409 past the cap, got %d: %s", overW.Code, overW.Body.String())

	t.Log("\tThen the store must still hold exactly the cap")
	rs, err := ruleStore.ListRules(context.Background(), tenantID)
	require.NoError(t, err, "ListRules: %v", err)
	require.Len(t, rs, domainrules.MaxRulesPerTenant,
		"Expected %d rules at the cap, got %d", domainrules.MaxRulesPerTenant, len(rs))
	t.Logf("\t%s\tRules-per-tenant cap enforced with 409, store unchanged at cap", pass)
}
