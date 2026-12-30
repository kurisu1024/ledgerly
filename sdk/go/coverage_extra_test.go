package ledgerly_test

// Supplementary unit tests for surfaces the issue-#26 spec suite exercises
// only indirectly: record flattening, option plumbing, and buffer
// crash-recovery details.

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	ledgerly "github.com/kurisu1024/ledgerly/sdk/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLevelNameBucketsAllLevels(t *testing.T) {
	cases := []struct {
		level slog.Level
		want  string
	}{
		{slog.LevelDebug, "debug"},
		{slog.LevelInfo, "info"},
		{slog.LevelInfo + 2, "info"},
		{slog.LevelWarn, "warn"},
		{slog.LevelError, "error"},
		{slog.LevelError + 4, "error"},
	}
	for _, c := range cases {
		got := ledgerly.LevelName(c.level)
		assert.Equal(t, c.want, got, "levelName(%v) = %q, want %q", c.level, got, c.want)
	}
}

func TestFlattenForHandler(t *testing.T) {
	t.Run("GroupsAndBoundAttrs", testFlattenForHandlerGroupsAndBoundAttrs)
	t.Run("HandlerGroupPrefixesRecordAttrs", testFlattenForHandlerHandlerGroupPrefixesRecordAttrs)
}

func testFlattenForHandlerGroupsAndBoundAttrs(t *testing.T) {
	r := slog.NewRecord(time.Now(), slog.LevelWarn, "delete", 0)
	r.Add(
		"event-type", "project.delete",
		slog.Group("actor", "type", "admin", "id", "u-1"),
		slog.Group("resource", "id", "proj-1"),
		slog.Group("metadata", "reason", "cleanup"),
		slog.Group("billing", "amount", 100),
		"plain", "value",
	)

	cr := ledgerly.FlattenForHandler(r, nil, []slog.Attr{slog.String("component", "api")})

	require.Equal(t, "project.delete", cr.EventType, "EventType = %q", cr.EventType)
	require.Equal(t, "warn", cr.Level, "Level = %q", cr.Level)
	require.Equal(t, "admin", cr.Actor["type"], "Actor = %v", cr.Actor)
	require.Equal(t, "u-1", cr.Actor["id"], "Actor = %v", cr.Actor)
	require.Equal(t, "proj-1", cr.Resource["id"], "Resource = %v", cr.Resource)
	require.Equal(t, "cleanup", cr.Metadata["reason"], "Metadata = %v", cr.Metadata)
	require.Equal(t, "100", cr.Fields["billing.amount"], "nested group field = %v", cr.Fields)
	require.Equal(t, "value", cr.Fields["plain"], "Fields = %v", cr.Fields)
	require.Equal(t, "api", cr.Fields["component"], "Fields = %v", cr.Fields)

	in := cr.MatchInput()
	require.Equal(t, "admin", in.Fields["actor.type"], "matchInput fields = %v", in.Fields)
	require.Equal(t, "proj-1", in.Fields["resource.id"], "matchInput fields = %v", in.Fields)
}

func testFlattenForHandlerHandlerGroupPrefixesRecordAttrs(t *testing.T) {
	r := slog.NewRecord(time.Now(), slog.LevelInfo, "grouped", 0)
	r.Add("amount", 100)

	cr := ledgerly.FlattenForHandler(r, []string{"billing"}, nil)

	require.Equal(t, "100", cr.Fields["billing.amount"],
		"expected record attrs to flatten under the handler's group path, got %v", cr.Fields)
}

func TestWithAttrsAndWithGroupEmptyInputsReturnSameHandler(t *testing.T) {
	h := newTestHandler(t, newSpyHandler(true))

	require.Same(t, h, h.WithAttrs(nil), "expected WithAttrs(nil) to return the same handler")
	require.Same(t, h, h.WithGroup(""), "expected WithGroup(\"\") to return the same handler")
}

func TestDeliveryOptionsPlumbingAPIKeyClientAndBody(t *testing.T) {
	type seen struct {
		auth string
		body []byte
	}
	var mu sync.Mutex
	var got []seen

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(body)
		mu.Lock()
		got = append(got, seen{auth: r.Header.Get("Authorization"), body: body})
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	h := newTestHandler(t, newSpyHandler(true),
		ledgerly.WithEventsURL(server.URL+"/v1/events"),
		ledgerly.WithAPIKey("secret-key"),
		ledgerly.WithHTTPClient(&http.Client{Timeout: 5 * time.Second}),
		ledgerly.WithQueueSize(4),
	)
	logger := slog.New(h)
	logger.Warn("delete",
		"event-type", "project.delete",
		slog.Group("actor", "type", "admin"),
		ledgerly.MetaSeq, "spoofed",
	)

	require.True(t, waitFor(t, time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return len(got) > 0 }),
		"expected the event to reach the server")

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := h.Close(ctx)
	require.NoError(t, err, "Close: %v", err)

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, "Bearer secret-key", got[0].auth, "Authorization = %q", got[0].auth)

	var ev struct {
		Action   string            `json:"action"`
		Actor    map[string]string `json:"actor"`
		Metadata map[string]string `json:"metadata"`
	}
	err = json.Unmarshal(got[0].body, &ev)
	require.NoError(t, err, "decoding delivered event: %v", err)
	require.Equal(t, "project.delete", ev.Action, "action = %q", ev.Action)
	require.Equal(t, "admin", ev.Actor["type"], "actor = %v", ev.Actor)
	require.NotEmpty(t, ev.Metadata[ledgerly.MetaInstanceID],
		"expected %s stamp, metadata = %v", ledgerly.MetaInstanceID, ev.Metadata)
	require.NotEqual(t, "spoofed", ev.Metadata[ledgerly.MetaSeq],
		"expected the spoofed %s to be overwritten, got %q", ledgerly.MetaSeq, ev.Metadata[ledgerly.MetaSeq])
	require.NotEmpty(t, ev.Metadata[ledgerly.MetaSeq],
		"expected the spoofed %s to be overwritten, got %q", ledgerly.MetaSeq, ev.Metadata[ledgerly.MetaSeq])
}

// deliverAndDecodeMetadata drives one record through log → capture →
// delivery against a live test server and returns the delivered event's
// metadata, for pinning the reserved-stamp overwrite end to end.
func deliverAndDecodeMetadata(t *testing.T, logIt func(*slog.Logger)) map[string]string {
	t.Helper()

	var mu sync.Mutex
	var bodies [][]byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	h := newTestHandler(t, newSpyHandler(true), ledgerly.WithEventsURL(server.URL+"/v1/events"))
	logIt(slog.New(h))

	require.True(t, waitFor(t, time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return len(bodies) > 0 }),
		"expected the record to be captured and delivered")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := h.Close(ctx)
	require.NoError(t, err, "Close: %v", err)

	mu.Lock()
	defer mu.Unlock()
	var ev struct {
		Metadata map[string]string `json:"metadata"`
	}
	err = json.Unmarshal(bodies[0], &ev)
	require.NoError(t, err, "decoding delivered event: %v", err)
	return ev.Metadata
}

func TestReservedStamps(t *testing.T) {
	t.Run("SpoofInsideMetadataGroupOverwritten", testReservedStampsSpoofInsideMetadataGroupOverwritten)
	t.Run("SpoofViaBoundLoggerWithOverwritten", testReservedStampsSpoofViaBoundLoggerWithOverwritten)
	t.Run("SpoofViaBoundMetadataGroupAttrOverwritten", testReservedStampsSpoofViaBoundMetadataGroupAttrOverwritten)
	t.Run("SpoofViaWithGroupMetadataBoundAttrOverwritten", testReservedStampsSpoofViaWithGroupMetadataBoundAttrOverwritten)
}

func testReservedStampsSpoofInsideMetadataGroupOverwritten(t *testing.T) {
	meta := deliverAndDecodeMetadata(t, func(logger *slog.Logger) {
		logger.Warn("delete",
			"event-type", "project.delete",
			slog.Group("metadata", ledgerly.MetaSeq, "spoofed-nested"),
		)
	})

	require.NotEqual(t, "spoofed-nested", meta[ledgerly.MetaSeq],
		"expected a %s spoof nested in the metadata group to be overwritten by the real stamp, got %q", ledgerly.MetaSeq, meta[ledgerly.MetaSeq])
	require.NotEmpty(t, meta[ledgerly.MetaSeq],
		"expected a %s spoof nested in the metadata group to be overwritten by the real stamp, got %q", ledgerly.MetaSeq, meta[ledgerly.MetaSeq])
	require.NotEmpty(t, meta[ledgerly.MetaInstanceID],
		"expected the real %s stamp to be present, metadata = %v", ledgerly.MetaInstanceID, meta)
}

func testReservedStampsSpoofViaBoundLoggerWithOverwritten(t *testing.T) {
	meta := deliverAndDecodeMetadata(t, func(logger *slog.Logger) {
		logger.With(ledgerly.MetaSeq, "spoofed-bound").Warn("delete", "event-type", "project.delete")
	})

	require.NotEqual(t, "spoofed-bound", meta[ledgerly.MetaSeq],
		"expected a %s spoof bound via logger.With to be overwritten by the real stamp, got %q", ledgerly.MetaSeq, meta[ledgerly.MetaSeq])
	require.NotEmpty(t, meta[ledgerly.MetaSeq],
		"expected a %s spoof bound via logger.With to be overwritten by the real stamp, got %q", ledgerly.MetaSeq, meta[ledgerly.MetaSeq])
	require.NotEmpty(t, meta[ledgerly.MetaInstanceID],
		"expected the real %s stamp to be present, metadata = %v", ledgerly.MetaInstanceID, meta)
}

func testReservedStampsSpoofViaBoundMetadataGroupAttrOverwritten(t *testing.T) {
	meta := deliverAndDecodeMetadata(t, func(logger *slog.Logger) {
		logger.With(slog.Group("metadata", ledgerly.MetaSeq, "spoofed-bound-group")).
			Warn("delete", "event-type", "project.delete")
	})

	require.NotEqual(t, "spoofed-bound-group", meta[ledgerly.MetaSeq],
		"expected a %s spoof bound inside a metadata group attr to be overwritten by the real stamp, got %q", ledgerly.MetaSeq, meta[ledgerly.MetaSeq])
	require.NotEmpty(t, meta[ledgerly.MetaSeq],
		"expected a %s spoof bound inside a metadata group attr to be overwritten by the real stamp, got %q", ledgerly.MetaSeq, meta[ledgerly.MetaSeq])
	require.NotEmpty(t, meta[ledgerly.MetaInstanceID],
		"expected the real %s stamp to be present, metadata = %v", ledgerly.MetaInstanceID, meta)
}

func testReservedStampsSpoofViaWithGroupMetadataBoundAttrOverwritten(t *testing.T) {
	// The WithGroup("metadata").With(MetaSeq, ...) shape: the bound attr is
	// group-qualified into cr.Metadata, and the reserved-key overwrite must
	// still win when the event is stamped.
	base := newTestHandler(t, newSpyHandler(true))
	derived, ok := base.WithGroup(ledgerly.MetadataGroup).WithAttrs([]slog.Attr{slog.String(ledgerly.MetaSeq, "spoofed-withgroup")}).(*ledgerly.Handler)
	require.True(t, ok, "expected WithAttrs to return a *Handler")

	r := slog.NewRecord(time.Now(), slog.LevelWarn, "delete", 0)
	cr := ledgerly.FlattenForHandler(r, derived.Groups(), derived.Attrs())

	require.Equal(t, "spoofed-withgroup", cr.Metadata[ledgerly.MetaSeq],
		"expected the group-bound spoof routed into Metadata pre-stamping, got Metadata = %v, Fields = %v", cr.Metadata, cr.Fields)

	stamped := ledgerly.ApplyReservedStamps(ledgerly.MergeMeta(cr.Metadata, cr.Fields), "real-instance", 7)
	require.Equal(t, "7", stamped[ledgerly.MetaSeq],
		"expected the group-bound %s spoof to be overwritten by the real stamp, got %q", ledgerly.MetaSeq, stamped[ledgerly.MetaSeq])
	require.Equal(t, "real-instance", stamped[ledgerly.MetaInstanceID],
		"expected the real %s stamp, got %q", ledgerly.MetaInstanceID, stamped[ledgerly.MetaInstanceID])
}

func TestHandlerEnabledFallsBackToNextForUnwantedLevels(t *testing.T) {
	spy := newSpyHandler(false)
	fallback := []ledgerly.Rule{{SchemaVersion: ledgerly.SchemaVersion, EventType: "project.delete", LevelAtLeast: "error"}}
	h, err := ledgerly.NewHandler(fallback, spy, ledgerly.WithBufferDir(t.TempDir()))
	require.NoError(t, err, "NewHandler: %v", err)

	require.False(t, h.Enabled(context.Background(), slog.LevelDebug),
		"expected Enabled(debug) to be false: next disables it and no rule wants below error")
	require.True(t, h.Enabled(context.Background(), slog.LevelError),
		"expected Enabled(error) to be true: the rule wants error")
}

func TestBuffer(t *testing.T) {
	t.Run("AppendReplayAckAcrossReopen", testBufferAppendReplayAckAcrossReopen)
	t.Run("CorruptTailTruncatedOnOpen", testBufferCorruptTailTruncatedOnOpen)
	t.Run("TornCompactionStaleCursorClampedOnReopen", testBufferTornCompactionStaleCursorClampedOnReopen)
}

func testBufferAppendReplayAckAcrossReopen(t *testing.T) {
	dir := t.TempDir()

	b, err := ledgerly.OpenBuffer(dir)
	require.NoError(t, err, "openBuffer: %v", err)
	for _, rec := range []string{`{"n":1}`, `{"n":2}`, `{"n":3}`} {
		err := b.Append([]byte(rec))
		require.NoError(t, err, "append: %v", err)
	}
	err = b.Ack(2)
	require.NoError(t, err, "ack: %v", err)
	err = b.Close()
	require.NoError(t, err, "close: %v", err)
	err = b.Close()
	require.NoError(t, err, "second close should be a no-op, got %v", err)

	reopened, err := ledgerly.OpenBuffer(dir)
	require.NoError(t, err, "re-openBuffer: %v", err)
	records, err := reopened.Replay()
	require.NoError(t, err, "replay: %v", err)
	require.Len(t, records, 1, "expected only the unacked record to survive reopen, got %q", records)
	require.Equal(t, `{"n":3}`, string(records[0]),
		"expected only the unacked record to survive reopen, got %q", records)

	empty, err := reopened.IsEmpty()
	require.NoError(t, err, "isEmpty = %v, %v; want false, nil", empty, err)
	require.False(t, empty, "isEmpty = %v, %v; want false, nil", empty, err)
	err = reopened.Ack(1)
	require.NoError(t, err, "ack after reopen: %v", err)
	empty, err = reopened.IsEmpty()
	require.NoError(t, err, "isEmpty after full ack = %v, %v; want true, nil", empty, err)
	require.True(t, empty, "isEmpty after full ack = %v, %v; want true, nil", empty, err)
}

func testBufferCorruptTailTruncatedOnOpen(t *testing.T) {
	dir := t.TempDir()
	segment := filepath.Join(dir, ledgerly.SegmentFile)
	err := os.WriteFile(segment, []byte("{\"n\":1}\n{\"n\":2}\n{\"partial"), 0o600)
	require.NoError(t, err, "seeding segment: %v", err)

	b, err := ledgerly.OpenBuffer(dir)
	require.NoError(t, err, "openBuffer: %v", err)
	records, err := b.Replay()
	require.NoError(t, err, "replay: %v", err)
	require.Len(t, records, 2,
		"expected the partial tail record to be truncated away, got %d records: %q", len(records), records)
}

func testBufferTornCompactionStaleCursorClampedOnReopen(t *testing.T) {
	dir := t.TempDir()

	// Simulate a crash between compaction's Truncate(0) and its cursor
	// rewrite: an empty segment on disk with a cursor still holding the
	// pre-compaction ack count.
	err := os.WriteFile(filepath.Join(dir, ledgerly.SegmentFile), nil, 0o600)
	require.NoError(t, err, "seeding empty segment: %v", err)
	cf, err := os.OpenFile(filepath.Join(dir, ledgerly.CursorFile), os.O_CREATE|os.O_RDWR, 0o600)
	require.NoError(t, err, "seeding cursor: %v", err)
	err = ledgerly.WriteCounter(cf, 3)
	require.NoError(t, err, "writing stale cursor: %v", err)
	err = cf.Close()
	require.NoError(t, err, "closing seeded cursor: %v", err)

	b, err := ledgerly.OpenBuffer(dir)
	require.NoError(t, err, "openBuffer: %v", err)
	for _, rec := range []string{`{"n":1}`, `{"n":2}`} {
		err := b.Append([]byte(rec))
		require.NoError(t, err, "append: %v", err)
	}

	records, err := b.Replay()
	require.NoError(t, err, "replay: %v", err)
	require.Len(t, records, 2,
		"expected the stale cursor to be clamped so post-restart spills replay, got %d records: %q", len(records), records)
	err = b.Close()
	require.NoError(t, err, "close: %v", err)

	// The clamp must be persisted: a further reopen must still replay both.
	reopened, err := ledgerly.OpenBuffer(dir)
	require.NoError(t, err, "re-openBuffer: %v", err)
	records, err = reopened.Replay()
	require.NoError(t, err, "replay after reopen: %v", err)
	require.Len(t, records, 2,
		"expected the clamped cursor to persist across reopen, got %d records: %q", len(records), records)
	err = reopened.Close()
	require.NoError(t, err, "close after reopen: %v", err)
}

func TestJitteredStaysWithinHalfToFullRange(t *testing.T) {
	d := 100 * time.Millisecond
	for range 100 {
		got := ledgerly.Jittered(d)
		require.GreaterOrEqual(t, got, d/2, "jittered(%s) = %s, want in [%s, %s)", d, got, d/2, d)
		require.Less(t, got, d, "jittered(%s) = %s, want in [%s, %s)", d, got, d/2, d)
	}
	got := ledgerly.Jittered(1)
	require.Equal(t, time.Duration(1), got, "jittered(1) = %d, want 1", got)
}

func TestSequencerDoubleCloseAndNextAfterClose(t *testing.T) {
	dir := t.TempDir()
	s, err := ledgerly.OpenSequencer(dir, testBlockSize)
	require.NoError(t, err, "openSequencer: %v", err)
	_, err = s.Next()
	require.NoError(t, err, "next: %v", err)
	err = s.Close()
	require.NoError(t, err, "close: %v", err)
	err = s.Close()
	require.NoError(t, err, "second close should be a no-op, got %v", err)
	_, err = s.Next()
	require.Error(t, err, "expected next() after close to error")
}
