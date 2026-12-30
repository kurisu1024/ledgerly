package ledgerly_test

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	ledgerly "github.com/kurisu1024/ledgerly/sdk/go"
	"github.com/stretchr/testify/require"
)

// spyHandler is a minimal slog.Handler that records every record it
// receives, for asserting tee behavior without a real sink.
type spyHandler struct {
	mu      sync.Mutex
	records []slog.Record
	enabled bool
	groups  []string
	attrs   []slog.Attr
}

func newSpyHandler(enabled bool) *spyHandler {
	return &spyHandler{enabled: enabled}
}

func (s *spyHandler) Enabled(ctx context.Context, level slog.Level) bool { return s.enabled }

func (s *spyHandler) Handle(ctx context.Context, r slog.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, r)
	return nil
}

func (s *spyHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	clone := &spyHandler{enabled: s.enabled, groups: s.groups}
	clone.attrs = append(append([]slog.Attr{}, s.attrs...), attrs...)
	return clone
}

func (s *spyHandler) WithGroup(name string) slog.Handler {
	clone := &spyHandler{enabled: s.enabled, attrs: s.attrs}
	clone.groups = append(append([]string{}, s.groups...), name)
	return clone
}

func (s *spyHandler) recordCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.records)
}

func fallbackRules() []ledgerly.Rule {
	return []ledgerly.Rule{
		{SchemaVersion: ledgerly.SchemaVersion, EventType: "project.delete", LevelAtLeast: "debug"},
	}
}

func newTestHandler(t *testing.T, next slog.Handler, opts ...ledgerly.Option) *ledgerly.Handler {
	t.Helper()
	allOpts := append([]ledgerly.Option{ledgerly.WithBufferDir(t.TempDir())}, opts...)
	h, err := ledgerly.NewHandler(fallbackRules(), next, allOpts...)
	require.NoError(t, err, "NewHandler: %v", err)
	return h
}

func TestNewHandler(t *testing.T) {
	t.Run("ErrorsOnEmptyFallback", testNewHandlerErrorsOnEmptyFallback)
	t.Run("ErrorsOnMissingBufferDir", testNewHandlerErrorsOnMissingBufferDir)
	t.Run("ErrorsOnNilNext", testNewHandlerErrorsOnNilNext)
}

func testNewHandlerErrorsOnEmptyFallback(t *testing.T) {
	_, err := ledgerly.NewHandler(nil, newSpyHandler(true), ledgerly.WithBufferDir(t.TempDir()))
	require.Error(t, err, "expected an error for an empty fallback rule-set, got nil")
}

func testNewHandlerErrorsOnMissingBufferDir(t *testing.T) {
	_, err := ledgerly.NewHandler(fallbackRules(), newSpyHandler(true))
	require.Error(t, err, "expected an error when WithBufferDir is not supplied, got nil")
}

func testNewHandlerErrorsOnNilNext(t *testing.T) {
	_, err := ledgerly.NewHandler(fallbackRules(), nil, ledgerly.WithBufferDir(t.TempDir()))
	require.Error(t, err, "expected an error for a nil next handler, got nil")
}

func TestHandler(t *testing.T) {
	t.Run("TeeAlwaysReachesNext", testHandlerTeeAlwaysReachesNext)
	t.Run("TeeSkipsRecordsNextDisabledCaptureStillDelivers", testHandlerTeeSkipsRecordsNextDisabledCaptureStillDelivers)
	t.Run("EnabledTrueWhenOnlyRulesWantLevel", testHandlerEnabledTrueWhenOnlyRulesWantLevel)
	t.Run("SelfSuppressionInternalLogNeverReachesCapture", testHandlerSelfSuppressionInternalLogNeverReachesCapture)
	t.Run("UserInternalAttrHasNoSuppressionSemantics", testHandlerUserInternalAttrHasNoSuppressionSemantics)
	t.Run("InternalDiagnosticsNeverEnterCaptureEvenWithMatchingRules", testHandlerInternalDiagnosticsNeverEnterCaptureEvenWithMatchingRules)
	t.Run("WithAttrsVisibleOnNext", testHandlerWithAttrsVisibleOnNext)
	t.Run("WithGroupVisibleOnNext", testHandlerWithGroupVisibleOnNext)
}

func testHandlerTeeAlwaysReachesNext(t *testing.T) {
	spy := newSpyHandler(true)
	h := newTestHandler(t, spy)

	logger := slog.New(h)
	logger.Info("plain log line, no event-type attr")
	logger.Info("matcher-eligible line", "event-type", "project.delete")

	got := spy.recordCount()
	require.Equal(t, 2, got, "expected next to receive both records regardless of matcher outcome, got %d", got)
}

// minLevelSpyHandler is a spyHandler whose Enabled applies a level
// threshold, modeling an app handler configured at e.g. INFO.
type minLevelSpyHandler struct {
	*spyHandler
	min slog.Level
}

func (m *minLevelSpyHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= m.min
}

func testHandlerTeeSkipsRecordsNextDisabledCaptureStillDelivers(t *testing.T) {
	// next is configured at INFO; the active rule set wants project.delete
	// down to debug. A matching DEBUG record must be captured and delivered
	// to the server, but must NOT be forwarded to next — a server-pushed
	// rule may never widen the app's own log output.
	server := newCountingEventsServer(0)
	defer server.Close()

	next := &minLevelSpyHandler{spyHandler: newSpyHandler(true), min: slog.LevelInfo}
	h := newTestHandler(t, next, ledgerly.WithEventsURL(server.URL+"/v1/events"))
	logger := slog.New(h)

	logger.Debug("delete", "event-type", "project.delete")

	require.True(t, waitFor(t, time.Second, func() bool { return server.acceptedCount() >= 1 }),
		"expected the DEBUG record to be captured and delivered despite next disabling debug")
	got := next.recordCount()
	require.Equal(t, 0, got,
		"expected the DEBUG record NOT to be teed to next (next.Enabled(debug) is false), got %d records", got)

	// An INFO record still tees normally.
	logger.Info("delete", "event-type", "project.delete")
	got = next.recordCount()
	require.Equal(t, 1, got, "expected the INFO record to tee to next, got %d records", got)
	require.True(t, waitFor(t, time.Second, func() bool { return server.acceptedCount() >= 2 }),
		"expected the INFO record to also be captured and delivered")

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := h.Close(ctx)
	require.NoError(t, err, "Close: %v", err)
}

func testHandlerEnabledTrueWhenOnlyRulesWantLevel(t *testing.T) {
	// next only enables Warn and above; the fallback rule set asks for
	// debug. The SDK should still report Enabled(debug) == true so a
	// matching debug-level record is not filtered out before Handle ever
	// sees it.
	spy := newSpyHandler(false) // next disables everything by default in this test
	h := newTestHandler(t, spy)

	require.True(t, h.Enabled(context.Background(), slog.LevelDebug),
		"expected Enabled(debug) to be true because the active rule set wants debug, even though next does not enable it")
}

func testHandlerSelfSuppressionInternalLogNeverReachesCapture(t *testing.T) {
	spy := newSpyHandler(true)
	h := newTestHandler(t, spy)

	h.LogInternal(context.Background(), slog.LevelInfo, "sdk internal diagnostic")

	got := spy.recordCount()
	require.Equal(t, 1, got,
		"expected the internal diagnostic to still reach next (guard #1 bypasses Handle, not next), got %d records", got)
	attempts := h.CaptureAttempts()
	require.Equal(t, int64(0), attempts,
		"expected logInternal to bypass the capture pipeline entirely, got %d capture attempts", attempts)
}

func testHandlerUserInternalAttrHasNoSuppressionSemantics(t *testing.T) {
	// A host application setting ledgerly.internal=true on its own record
	// must NOT exempt that record from capture: the attr would otherwise be
	// an unauthenticated audit-evasion switch (no seq burned, no gap).
	server := newCountingEventsServer(0)
	defer server.Close()

	spy := newSpyHandler(true)
	h := newTestHandler(t, spy, ledgerly.WithEventsURL(server.URL+"/v1/events"))

	logger := slog.New(h)
	logger.Info("evasion attempt", "event-type", "project.delete", ledgerly.InternalAttr, true)

	attempts := h.CaptureAttempts()
	require.Equal(t, int64(1), attempts,
		"expected a user record carrying %q to reach the capture pipeline like any other, got %d capture attempts", ledgerly.InternalAttr, attempts)
	require.True(t, waitFor(t, time.Second, func() bool { return server.acceptedCount() >= 1 }),
		"expected the record carrying %q to be captured and delivered normally, got none", ledgerly.InternalAttr)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := h.Close(ctx)
	require.NoError(t, err, "Close: %v", err)
}

func testHandlerInternalDiagnosticsNeverEnterCaptureEvenWithMatchingRules(t *testing.T) {
	// Recursion guard: rules crafted to match the SDK's own regime events
	// must not cause the internal diagnostics to be re-captured — internal
	// diagnostics are written directly to next, never entering Handle. The
	// only chained events are the two directly-enqueued regime events.
	rules := newRulesServer([]byte(validRulesEnvelope), `"etag-1"`)
	defer rules.Close()
	events := newCountingEventsServer(0)
	defer events.Close()

	fallback := []ledgerly.Rule{
		{SchemaVersion: ledgerly.SchemaVersion, EventType: ledgerly.ActionSDKStarted},
		{SchemaVersion: ledgerly.SchemaVersion, EventType: ledgerly.ActionSDKRulesActivated},
	}
	spy := newSpyHandler(true)
	h, err := ledgerly.NewHandler(fallback, spy,
		ledgerly.WithBufferDir(t.TempDir()),
		ledgerly.WithEventsURL(events.URL+"/v1/events"),
		ledgerly.WithRulesURL(rules.URL+"/v1/rules"),
	)
	require.NoError(t, err, "NewHandler: %v", err)

	// Both regime transitions (sdk.started, sdk.rules-activated) have fired
	// by the time NewHandler returns; drain delivery via Close.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err = h.Close(ctx)
	require.NoError(t, err, "Close: %v", err)

	attempts := h.CaptureAttempts()
	require.Equal(t, int64(0), attempts,
		"expected internal diagnostics to bypass Handle entirely (no recursion path), got %d capture attempts", attempts)
	got := events.acceptedCount()
	require.Equal(t, 2, got,
		"expected exactly the 2 directly-enqueued regime events (no recursive re-capture), got %d", got)
}

func testHandlerWithAttrsVisibleOnNext(t *testing.T) {
	spy := newSpyHandler(true)
	h := newTestHandler(t, spy)

	derived, ok := h.WithAttrs([]slog.Attr{slog.String("component", "billing")}).(*ledgerly.Handler)
	require.True(t, ok, "expected WithAttrs to return a *Handler, got %T", derived)
	derivedSpy, ok := derived.Next().(*spyHandler)
	require.True(t, ok, "expected the derived handler's next to be a *spyHandler, got %T", derived.Next())

	logger := slog.New(derived)
	logger.Info("attributed line")

	got := derivedSpy.recordCount()
	require.Equal(t, 1, got,
		"expected the derived handler's record to reach its (attribute-carrying) next, got %d", got)
}

func testHandlerWithGroupVisibleOnNext(t *testing.T) {
	spy := newSpyHandler(true)
	h := newTestHandler(t, spy)

	derived, ok := h.WithGroup("billing").(*ledgerly.Handler)
	require.True(t, ok, "expected WithGroup to return a *Handler, got %T", derived)
	derivedSpy, ok := derived.Next().(*spyHandler)
	require.True(t, ok, "expected the derived handler's next to be a *spyHandler, got %T", derived.Next())

	logger := slog.New(derived)
	logger.Info("grouped line", "amount", 100)

	got := derivedSpy.recordCount()
	require.Equal(t, 1, got, "expected the grouped handler's record to reach its (grouped) next, got %d", got)
}
