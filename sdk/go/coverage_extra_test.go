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
)

func TestLevelName_BucketsAllLevels(t *testing.T) {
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
		if got := ledgerly.LevelName(c.level); got != c.want {
			t.Errorf("levelName(%v) = %q, want %q", c.level, got, c.want)
		}
	}
}

func TestFlattenForHandler_GroupsAndBoundAttrs(t *testing.T) {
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

	if cr.EventType != "project.delete" {
		t.Fatalf("EventType = %q", cr.EventType)
	}
	if cr.Level != "warn" {
		t.Fatalf("Level = %q", cr.Level)
	}
	if cr.Actor["type"] != "admin" || cr.Actor["id"] != "u-1" {
		t.Fatalf("Actor = %v", cr.Actor)
	}
	if cr.Resource["id"] != "proj-1" {
		t.Fatalf("Resource = %v", cr.Resource)
	}
	if cr.Metadata["reason"] != "cleanup" {
		t.Fatalf("Metadata = %v", cr.Metadata)
	}
	if cr.Fields["billing.amount"] != "100" {
		t.Fatalf("nested group field = %v", cr.Fields)
	}
	if cr.Fields["plain"] != "value" || cr.Fields["component"] != "api" {
		t.Fatalf("Fields = %v", cr.Fields)
	}

	in := cr.MatchInput()
	if in.Fields["actor.type"] != "admin" || in.Fields["resource.id"] != "proj-1" {
		t.Fatalf("matchInput fields = %v", in.Fields)
	}
}

func TestFlattenForHandler_HandlerGroupPrefixesRecordAttrs(t *testing.T) {
	r := slog.NewRecord(time.Now(), slog.LevelInfo, "grouped", 0)
	r.Add("amount", 100)

	cr := ledgerly.FlattenForHandler(r, []string{"billing"}, nil)

	if cr.Fields["billing.amount"] != "100" {
		t.Fatalf("expected record attrs to flatten under the handler's group path, got %v", cr.Fields)
	}
}

func TestWithAttrsAndWithGroup_EmptyInputsReturnSameHandler(t *testing.T) {
	h := newTestHandler(t, newSpyHandler(true))

	if got := h.WithAttrs(nil); got != slog.Handler(h) {
		t.Fatal("expected WithAttrs(nil) to return the same handler")
	}
	if got := h.WithGroup(""); got != slog.Handler(h) {
		t.Fatal("expected WithGroup(\"\") to return the same handler")
	}
}

func TestDelivery_OptionsPlumbing_APIKeyClientAndBody(t *testing.T) {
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

	if !waitFor(t, time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return len(got) > 0 }) {
		t.Fatal("expected the event to reach the server")
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := h.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if got[0].auth != "Bearer secret-key" {
		t.Fatalf("Authorization = %q", got[0].auth)
	}

	var ev struct {
		Action   string            `json:"action"`
		Actor    map[string]string `json:"actor"`
		Metadata map[string]string `json:"metadata"`
	}
	if err := json.Unmarshal(got[0].body, &ev); err != nil {
		t.Fatalf("decoding delivered event: %v", err)
	}
	if ev.Action != "project.delete" {
		t.Fatalf("action = %q", ev.Action)
	}
	if ev.Actor["type"] != "admin" {
		t.Fatalf("actor = %v", ev.Actor)
	}
	if ev.Metadata[ledgerly.MetaInstanceID] == "" {
		t.Fatalf("expected %s stamp, metadata = %v", ledgerly.MetaInstanceID, ev.Metadata)
	}
	if ev.Metadata[ledgerly.MetaSeq] == "spoofed" || ev.Metadata[ledgerly.MetaSeq] == "" {
		t.Fatalf("expected the spoofed %s to be overwritten, got %q", ledgerly.MetaSeq, ev.Metadata[ledgerly.MetaSeq])
	}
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

	if !waitFor(t, time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return len(bodies) > 0 }) {
		t.Fatal("expected the record to be captured and delivered")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := h.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	var ev struct {
		Metadata map[string]string `json:"metadata"`
	}
	if err := json.Unmarshal(bodies[0], &ev); err != nil {
		t.Fatalf("decoding delivered event: %v", err)
	}
	return ev.Metadata
}

func TestReservedStamps_SpoofInsideMetadataGroup_Overwritten(t *testing.T) {
	meta := deliverAndDecodeMetadata(t, func(logger *slog.Logger) {
		logger.Warn("delete",
			"event-type", "project.delete",
			slog.Group("metadata", ledgerly.MetaSeq, "spoofed-nested"),
		)
	})

	if meta[ledgerly.MetaSeq] == "spoofed-nested" || meta[ledgerly.MetaSeq] == "" {
		t.Fatalf("expected a %s spoof nested in the metadata group to be overwritten by the real stamp, got %q", ledgerly.MetaSeq, meta[ledgerly.MetaSeq])
	}
	if meta[ledgerly.MetaInstanceID] == "" {
		t.Fatalf("expected the real %s stamp to be present, metadata = %v", ledgerly.MetaInstanceID, meta)
	}
}

func TestReservedStamps_SpoofViaBoundLoggerWith_Overwritten(t *testing.T) {
	meta := deliverAndDecodeMetadata(t, func(logger *slog.Logger) {
		logger.With(ledgerly.MetaSeq, "spoofed-bound").Warn("delete", "event-type", "project.delete")
	})

	if meta[ledgerly.MetaSeq] == "spoofed-bound" || meta[ledgerly.MetaSeq] == "" {
		t.Fatalf("expected a %s spoof bound via logger.With to be overwritten by the real stamp, got %q", ledgerly.MetaSeq, meta[ledgerly.MetaSeq])
	}
	if meta[ledgerly.MetaInstanceID] == "" {
		t.Fatalf("expected the real %s stamp to be present, metadata = %v", ledgerly.MetaInstanceID, meta)
	}
}

func TestReservedStamps_SpoofViaBoundMetadataGroupAttr_Overwritten(t *testing.T) {
	meta := deliverAndDecodeMetadata(t, func(logger *slog.Logger) {
		logger.With(slog.Group("metadata", ledgerly.MetaSeq, "spoofed-bound-group")).
			Warn("delete", "event-type", "project.delete")
	})

	if meta[ledgerly.MetaSeq] == "spoofed-bound-group" || meta[ledgerly.MetaSeq] == "" {
		t.Fatalf("expected a %s spoof bound inside a metadata group attr to be overwritten by the real stamp, got %q", ledgerly.MetaSeq, meta[ledgerly.MetaSeq])
	}
	if meta[ledgerly.MetaInstanceID] == "" {
		t.Fatalf("expected the real %s stamp to be present, metadata = %v", ledgerly.MetaInstanceID, meta)
	}
}

func TestReservedStamps_SpoofViaWithGroupMetadataBoundAttr_Overwritten(t *testing.T) {
	// The WithGroup("metadata").With(MetaSeq, ...) shape: the bound attr is
	// group-qualified into cr.Metadata, and the reserved-key overwrite must
	// still win when the event is stamped.
	base := newTestHandler(t, newSpyHandler(true))
	derived, ok := base.WithGroup(ledgerly.MetadataGroup).WithAttrs([]slog.Attr{slog.String(ledgerly.MetaSeq, "spoofed-withgroup")}).(*ledgerly.Handler)
	if !ok {
		t.Fatal("expected WithAttrs to return a *Handler")
	}

	r := slog.NewRecord(time.Now(), slog.LevelWarn, "delete", 0)
	cr := ledgerly.FlattenForHandler(r, derived.Groups(), derived.Attrs())

	if cr.Metadata[ledgerly.MetaSeq] != "spoofed-withgroup" {
		t.Fatalf("expected the group-bound spoof routed into Metadata pre-stamping, got Metadata = %v, Fields = %v", cr.Metadata, cr.Fields)
	}

	stamped := ledgerly.ApplyReservedStamps(ledgerly.MergeMeta(cr.Metadata, cr.Fields), "real-instance", 7)
	if stamped[ledgerly.MetaSeq] != "7" {
		t.Fatalf("expected the group-bound %s spoof to be overwritten by the real stamp, got %q", ledgerly.MetaSeq, stamped[ledgerly.MetaSeq])
	}
	if stamped[ledgerly.MetaInstanceID] != "real-instance" {
		t.Fatalf("expected the real %s stamp, got %q", ledgerly.MetaInstanceID, stamped[ledgerly.MetaInstanceID])
	}
}

func TestHandler_Enabled_FallsBackToNextForUnwantedLevels(t *testing.T) {
	spy := newSpyHandler(false)
	fallback := []ledgerly.Rule{{SchemaVersion: ledgerly.SchemaVersion, EventType: "project.delete", LevelAtLeast: "error"}}
	h, err := ledgerly.NewHandler(fallback, spy, ledgerly.WithBufferDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	if h.Enabled(context.Background(), slog.LevelDebug) {
		t.Fatal("expected Enabled(debug) to be false: next disables it and no rule wants below error")
	}
	if !h.Enabled(context.Background(), slog.LevelError) {
		t.Fatal("expected Enabled(error) to be true: the rule wants error")
	}
}

func TestBuffer_AppendReplayAckAcrossReopen(t *testing.T) {
	dir := t.TempDir()

	b, err := ledgerly.OpenBuffer(dir)
	if err != nil {
		t.Fatalf("openBuffer: %v", err)
	}
	for _, rec := range []string{`{"n":1}`, `{"n":2}`, `{"n":3}`} {
		if err := b.Append([]byte(rec)); err != nil {
			t.Fatalf("append: %v", err)
		}
	}
	if err := b.Ack(2); err != nil {
		t.Fatalf("ack: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatalf("second close should be a no-op, got %v", err)
	}

	reopened, err := ledgerly.OpenBuffer(dir)
	if err != nil {
		t.Fatalf("re-openBuffer: %v", err)
	}
	records, err := reopened.Replay()
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if len(records) != 1 || string(records[0]) != `{"n":3}` {
		t.Fatalf("expected only the unacked record to survive reopen, got %q", records)
	}

	empty, err := reopened.IsEmpty()
	if err != nil || empty {
		t.Fatalf("isEmpty = %v, %v; want false, nil", empty, err)
	}
	if err := reopened.Ack(1); err != nil {
		t.Fatalf("ack after reopen: %v", err)
	}
	empty, err = reopened.IsEmpty()
	if err != nil || !empty {
		t.Fatalf("isEmpty after full ack = %v, %v; want true, nil", empty, err)
	}
}

func TestBuffer_CorruptTailTruncatedOnOpen(t *testing.T) {
	dir := t.TempDir()
	segment := filepath.Join(dir, ledgerly.SegmentFile)
	if err := os.WriteFile(segment, []byte("{\"n\":1}\n{\"n\":2}\n{\"partial"), 0o600); err != nil {
		t.Fatalf("seeding segment: %v", err)
	}

	b, err := ledgerly.OpenBuffer(dir)
	if err != nil {
		t.Fatalf("openBuffer: %v", err)
	}
	records, err := b.Replay()
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("expected the partial tail record to be truncated away, got %d records: %q", len(records), records)
	}
}

func TestBuffer_TornCompactionStaleCursor_ClampedOnReopen(t *testing.T) {
	dir := t.TempDir()

	// Simulate a crash between compaction's Truncate(0) and its cursor
	// rewrite: an empty segment on disk with a cursor still holding the
	// pre-compaction ack count.
	if err := os.WriteFile(filepath.Join(dir, ledgerly.SegmentFile), nil, 0o600); err != nil {
		t.Fatalf("seeding empty segment: %v", err)
	}
	cf, err := os.OpenFile(filepath.Join(dir, ledgerly.CursorFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("seeding cursor: %v", err)
	}
	if err := ledgerly.WriteCounter(cf, 3); err != nil {
		t.Fatalf("writing stale cursor: %v", err)
	}
	if err := cf.Close(); err != nil {
		t.Fatalf("closing seeded cursor: %v", err)
	}

	b, err := ledgerly.OpenBuffer(dir)
	if err != nil {
		t.Fatalf("openBuffer: %v", err)
	}
	for _, rec := range []string{`{"n":1}`, `{"n":2}`} {
		if err := b.Append([]byte(rec)); err != nil {
			t.Fatalf("append: %v", err)
		}
	}

	records, err := b.Replay()
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("expected the stale cursor to be clamped so post-restart spills replay, got %d records: %q", len(records), records)
	}
	if err := b.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// The clamp must be persisted: a further reopen must still replay both.
	reopened, err := ledgerly.OpenBuffer(dir)
	if err != nil {
		t.Fatalf("re-openBuffer: %v", err)
	}
	records, err = reopened.Replay()
	if err != nil {
		t.Fatalf("replay after reopen: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("expected the clamped cursor to persist across reopen, got %d records: %q", len(records), records)
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("close after reopen: %v", err)
	}
}

func TestJittered_StaysWithinHalfToFullRange(t *testing.T) {
	d := 100 * time.Millisecond
	for range 100 {
		got := ledgerly.Jittered(d)
		if got < d/2 || got >= d {
			t.Fatalf("jittered(%s) = %s, want in [%s, %s)", d, got, d/2, d)
		}
	}
	if got := ledgerly.Jittered(1); got != 1 {
		t.Fatalf("jittered(1) = %d, want 1", got)
	}
}

func TestSequencer_DoubleCloseAndNextAfterClose(t *testing.T) {
	dir := t.TempDir()
	s, err := ledgerly.OpenSequencer(dir, testBlockSize)
	if err != nil {
		t.Fatalf("openSequencer: %v", err)
	}
	if _, err := s.Next(); err != nil {
		t.Fatalf("next: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second close should be a no-op, got %v", err)
	}
	if _, err := s.Next(); err == nil {
		t.Fatal("expected next() after close to error")
	}
}
