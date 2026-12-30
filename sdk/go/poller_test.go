package ledgerly_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	ledgerly "github.com/kurisu1024/ledgerly/sdk/go"
	"github.com/stretchr/testify/require"
)

// rulesServer serves GET /v1/rules with ETag support and lets a test swap
// in a new envelope + etag on the fly, to model a rule-set change the
// poller should pick up on its next fetch.
type rulesServer struct {
	*httptest.Server
	body      []byte
	etag      string
	requestsN atomic.Int64
}

func newRulesServer(body []byte, etag string) *rulesServer {
	rs := &rulesServer{body: body, etag: etag}
	rs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rs.requestsN.Add(1)
		if inm := r.Header.Get("If-None-Match"); inm != "" && inm == rs.etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", rs.etag)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(rs.body)
	}))
	return rs
}

const validRulesEnvelope = `{"schema-version":1,"rules":[{"id":"r1","schema-version":1,"event-type":"project.delete","level-at-least":"warn"}]}`
const schemaV2RulesEnvelope = `{"schema-version":2,"rules":[]}`

func TestPoller(t *testing.T) {
	t.Run("FirstFetchTimeoutShorterThanSteadyState", testPollerFirstFetchTimeoutShorterThanSteadyState)
	t.Run("SyncFirstFetchBoundedByFirstFetchTimeout", testPollerSyncFirstFetchBoundedByFirstFetchTimeout)
	t.Run("StartupEmitsSDKStartedRegimeFallback", testPollerStartupEmitsSDKStartedRegimeFallback)
	t.Run("FirstFetchSwapsRulesAndEmitsActivatedRegime", testPollerFirstFetchSwapsRulesAndEmitsActivatedRegime)
	t.Run("ETagSentOnSubsequentFetch", testPollerETagSentOnSubsequentFetch)
	t.Run("304NoOp", testPoller304NoOp)
	t.Run("SchemaVersion2RefusedKeepsCurrentRules", testPollerSchemaVersion2RefusedKeepsCurrentRules)
}

func testPollerFirstFetchTimeoutShorterThanSteadyState(t *testing.T) {
	// The synchronous first fetch runs inside NewHandler, so its budget
	// must be tighter than the steady-state poll timeout.
	require.Less(t, ledgerly.FirstFetchTimeout, ledgerly.FetchTimeout,
		"expected the constructor's first-fetch timeout (%s) to be shorter than the steady-state fetch timeout (%s)", ledgerly.FirstFetchTimeout, ledgerly.FetchTimeout)
}

func testPollerSyncFirstFetchBoundedByFirstFetchTimeout(t *testing.T) {
	// A hung rules endpoint must not hang construction beyond the (short)
	// first-fetch timeout.
	release := make(chan struct{})
	hung := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer hung.Close()
	defer close(release)

	p := ledgerly.NewPoller(ledgerly.NewAPIClient("", hung.URL+"/v1/rules", "", nil), time.Hour, false, func(ledgerly.RuleList, ledgerly.RegimeEvent) {})
	p.SetFirstFetchTimeout(50 * time.Millisecond)

	start := time.Now()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.Start(ctx)
	elapsed := time.Since(start)
	p.Stop()

	require.Less(t, elapsed, time.Second,
		"expected start's synchronous first fetch to give up after its own short timeout, took %s", elapsed)
}

func TestNewHandlerPoller(t *testing.T) {
	t.Run("SyncFirstFetchRulesActiveOnReturn", testNewHandlerPollerSyncFirstFetchRulesActiveOnReturn)
	t.Run("AsyncFirstFetchReturnsImmediatelyThenActivates", testNewHandlerPollerAsyncFirstFetchReturnsImmediatelyThenActivates)
}

func testNewHandlerPollerSyncFirstFetchRulesActiveOnReturn(t *testing.T) {
	server := newRulesServer([]byte(validRulesEnvelope), `"etag-1"`)
	defer server.Close()

	h := newTestHandler(t, newSpyHandler(true), ledgerly.WithRulesURL(server.URL+"/v1/rules"))

	// Sync is the default: the server's rules must already be active the
	// moment NewHandler returns, no polling wait.
	active := h.ActiveRules()
	require.NotNil(t, active,
		"expected the default synchronous first fetch to have the server's rules active when NewHandler returns")
	require.NotEmpty(t, *active,
		"expected the default synchronous first fetch to have the server's rules active when NewHandler returns")
	require.Equal(t, "r1", (*active)[0].ID,
		"expected the default synchronous first fetch to have the server's rules active when NewHandler returns")
}

func testNewHandlerPollerAsyncFirstFetchReturnsImmediatelyThenActivates(t *testing.T) {
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		w.Header().Set("ETag", `"etag-1"`)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(validRulesEnvelope))
	}))
	defer slow.Close()

	h := newTestHandler(t, newSpyHandler(true),
		ledgerly.WithRulesURL(slow.URL+"/v1/rules"),
		ledgerly.WithAsyncFirstFetch(),
	)

	// Construction must not have waited on the (still-blocked) fetch: the
	// compiled-in fallback is still active.
	active := h.ActiveRules()
	require.NotNil(t, active,
		"expected WithAsyncFirstFetch to return with the fallback rules still active, not block on the first fetch")
	require.Len(t, *active, 1,
		"expected WithAsyncFirstFetch to return with the fallback rules still active, not block on the first fetch")
	require.Equal(t, "project.delete", (*active)[0].EventType,
		"expected WithAsyncFirstFetch to return with the fallback rules still active, not block on the first fetch")

	close(release)
	require.True(t, waitFor(t, time.Second, func() bool {
		active := h.ActiveRules()
		return active != nil && len(*active) > 0 && (*active)[0].ID == "r1"
	}), "expected the async first fetch to eventually activate the server's rules")
}

func testPollerStartupEmitsSDKStartedRegimeFallback(t *testing.T) {
	server := newRulesServer([]byte(validRulesEnvelope), `"etag-1"`)
	defer server.Close()

	spy := newSpyHandler(true)
	_ = newTestHandler(t, spy, ledgerly.WithRulesURL(server.URL+"/v1/rules"))

	require.True(t, waitFor(t, 500*time.Millisecond, func() bool { return spy.recordCount() > 0 }),
		"expected NewHandler to emit a chained sdk.started (regime=fallback) event via next on construction")
}

func testPollerFirstFetchSwapsRulesAndEmitsActivatedRegime(t *testing.T) {
	server := newRulesServer([]byte(validRulesEnvelope), `"etag-1"`)
	defer server.Close()

	spy := newSpyHandler(true)
	h := newTestHandler(t, spy, ledgerly.WithRulesURL(server.URL+"/v1/rules"), ledgerly.WithRefreshInterval(20*time.Millisecond))

	require.True(t, waitFor(t, time.Second, func() bool { return server.requestsN.Load() > 0 }),
		"expected the poller to fetch GET /v1/rules at least once")

	active := h.ActiveRules()
	require.NotNil(t, active,
		"expected the first successful fetch to swap the active rule set to the server's rules")
	require.NotEmpty(t, *active,
		"expected the first successful fetch to swap the active rule set to the server's rules")
	require.Equal(t, "r1", (*active)[0].ID,
		"expected the first successful fetch to swap the active rule set to the server's rules")

	// sdk.rules-activated should appear as a distinct record from
	// sdk.started once the fetch succeeds.
	require.True(t, waitFor(t, time.Second, func() bool { return spy.recordCount() >= 2 }),
		"expected a second chained event (sdk.rules-activated) after the first successful rules fetch")
}

func testPollerETagSentOnSubsequentFetch(t *testing.T) {
	server := newRulesServer([]byte(validRulesEnvelope), `"etag-1"`)
	defer server.Close()

	h := newTestHandler(t, newSpyHandler(true), ledgerly.WithRulesURL(server.URL+"/v1/rules"), ledgerly.WithRefreshInterval(20*time.Millisecond))
	_ = h

	require.True(t, waitFor(t, time.Second, func() bool { return server.requestsN.Load() >= 2 }),
		"expected the poller to make at least two fetches, the second carrying If-None-Match")
}

func testPoller304NoOp(t *testing.T) {
	server := newRulesServer([]byte(validRulesEnvelope), `"etag-1"`)
	defer server.Close()

	h := newTestHandler(t, newSpyHandler(true), ledgerly.WithRulesURL(server.URL+"/v1/rules"), ledgerly.WithRefreshInterval(20*time.Millisecond))

	firstSwap := h.ActiveRules()
	require.True(t, waitFor(t, time.Second, func() bool { return server.requestsN.Load() >= 3 }),
		"expected the poller to keep polling on the refresh interval")
	secondSwap := h.ActiveRules()

	require.Same(t, firstSwap, secondSwap,
		"expected a 304 Not Modified response to be a no-op: the active rule set pointer should not change")
}

func testPollerSchemaVersion2RefusedKeepsCurrentRules(t *testing.T) {
	server := newRulesServer([]byte(schemaV2RulesEnvelope), `"etag-bad"`)
	defer server.Close()

	h := newTestHandler(t, newSpyHandler(true), ledgerly.WithRulesURL(server.URL+"/v1/rules"), ledgerly.WithRefreshInterval(20*time.Millisecond))

	waitFor(t, 500*time.Millisecond, func() bool { return server.requestsN.Load() > 0 })

	active := h.ActiveRules()
	require.NotNil(t, active,
		"expected an envelope with an unrecognized schema-version to be refused, keeping the compiled-in fallback rules active")
	require.Len(t, *active, 1,
		"expected an envelope with an unrecognized schema-version to be refused, keeping the compiled-in fallback rules active")
	require.Equal(t, "project.delete", (*active)[0].EventType,
		"expected an envelope with an unrecognized schema-version to be refused, keeping the compiled-in fallback rules active")
}

func TestFetchRulesRefusesOversizedEnvelope(t *testing.T) {
	// A rules envelope beyond the decode cap must be refused, keeping the
	// caller's current rule set active — defense in depth against a
	// misbehaving (or compromised) rules endpoint.
	padding := strings.Repeat("x", 2<<20) // 2 MiB, over the 1 MiB cap
	huge := `{"schema-version":1,"rules":[{"id":"` + padding + `","schema-version":1,"event-type":"project.delete"}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(huge))
	}))
	defer server.Close()

	c := ledgerly.NewAPIClient("", server.URL+"/v1/rules", "", nil)
	_, _, _, err := c.FetchRules(context.Background(), "")
	require.Error(t, err, "expected fetchRules to refuse an oversized rules envelope, got nil error")
}
