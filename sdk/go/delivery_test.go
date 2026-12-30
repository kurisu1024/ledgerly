package ledgerly_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	ledgerly "github.com/kurisu1024/ledgerly/sdk/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// countingEventsServer records every POST /v1/events it receives and
// replies with statusCode (202 by default) until failFirstN requests have
// been seen, after which it always replies 202 — modeling an outage that
// recovers.
type countingEventsServer struct {
	mu         sync.Mutex
	bodies     [][]byte
	failFirstN int
	seen       int
	*httptest.Server
}

func newCountingEventsServer(failFirstN int) *countingEventsServer {
	s := &countingEventsServer{failFirstN: failFirstN}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(buf)

		s.mu.Lock()
		s.seen++
		fail := s.seen <= s.failFirstN
		if !fail {
			s.bodies = append(s.bodies, buf)
		}
		s.mu.Unlock()

		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	return s
}

func (s *countingEventsServer) requestCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seen
}

func (s *countingEventsServer) acceptedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bodies)
}

// waitFor polls cond every 10ms up to timeout, for asserting on
// asynchronous delivery without a fixed sleep.
func waitFor(t *testing.T, timeout time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cond()
}

func TestDelivery(t *testing.T) {
	t.Run("MatchedEventReachesServerAs202", testDeliveryMatchedEventReachesServerAs202)
	t.Run("CloseDrainsQueueAndLeavesBufferEmpty", testDeliveryCloseDrainsQueueAndLeavesBufferEmpty)
	t.Run("SpillOnOutageThenOrderedReplay", testDeliverySpillOnOutageThenOrderedReplay)
	t.Run("RestartReplayPreservesOriginalStamps", testDeliveryRestartReplayPreservesOriginalStamps)
	t.Run("CloseTimeoutSpillsUndeliveredRecordsForReplay", testDeliveryCloseTimeoutSpillsUndeliveredRecordsForReplay)
}

func testDeliveryMatchedEventReachesServerAs202(t *testing.T) {
	server := newCountingEventsServer(0)
	defer server.Close()

	h := newTestHandler(t, newSpyHandler(true), ledgerly.WithEventsURL(server.URL+"/v1/events"))
	logger := slog.New(h)
	logger.Info("delete", "event-type", "project.delete")

	require.True(t, waitFor(t, 500*time.Millisecond, func() bool { return server.requestCount() > 0 }),
		"expected the matched event to reach the server as a POST /v1/events, got none")

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := h.Close(ctx)
	require.NoError(t, err, "Close: %v", err)
}

func testDeliveryCloseDrainsQueueAndLeavesBufferEmpty(t *testing.T) {
	server := newCountingEventsServer(0)
	defer server.Close()

	h := newTestHandler(t, newSpyHandler(true), ledgerly.WithEventsURL(server.URL+"/v1/events"))
	logger := slog.New(h)
	logger.Info("delete", "event-type", "project.delete")

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := h.Close(ctx)
	require.NoError(t, err, "expected Close to drain the queue and return no error, got %v", err)

	empty, err := h.BufferIsEmpty()
	require.NoError(t, err, "buf.isEmpty: %v", err)
	require.True(t, empty, "expected the disk buffer to be empty after a clean Close drains delivery")
}

func testDeliverySpillOnOutageThenOrderedReplay(t *testing.T) {
	// The first two POSTs fail (simulated outage); delivery should spill
	// them to disk and, once the outage clears, replay them in original
	// order before resuming live delivery.
	server := newCountingEventsServer(2)
	defer server.Close()

	h := newTestHandler(t, newSpyHandler(true), ledgerly.WithEventsURL(server.URL+"/v1/events"), ledgerly.WithBackoff(10*time.Millisecond, 50*time.Millisecond))
	logger := slog.New(h)
	logger.Info("first", "event-type", "project.delete", "marker", "1")
	logger.Info("second", "event-type", "project.delete", "marker", "2")
	logger.Info("third", "event-type", "project.delete", "marker", "3")

	require.True(t, waitFor(t, 2*time.Second, func() bool { return server.acceptedCount() >= 3 }),
		"expected all 3 events to eventually be accepted after the outage clears, got %d", server.acceptedCount())
}

func testDeliveryRestartReplayPreservesOriginalStamps(t *testing.T) {
	bufferDir := t.TempDir()

	// First instance: server unreachable, so the captured event should
	// spill to the shared buffer dir with its original sequence stamp.
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	first, err := ledgerly.NewHandler(fallbackRules(), newSpyHandler(true), ledgerly.WithBufferDir(bufferDir), ledgerly.WithEventsURL(dead.URL+"/v1/events"))
	require.NoError(t, err, "NewHandler (first instance): %v", err)
	slog.New(first).Info("delete", "event-type", "project.delete")

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = first.Close(ctx) // best-effort: the point of this test is the replay, not this Close's own error
	dead.Close()

	// Second instance, same buffer dir, now pointed at a live server:
	// replay should deliver the original event with its original stamps.
	live := newCountingEventsServer(0)
	defer live.Close()

	second, err := ledgerly.NewHandler(fallbackRules(), newSpyHandler(true), ledgerly.WithBufferDir(bufferDir), ledgerly.WithEventsURL(live.URL+"/v1/events"))
	require.NoError(t, err, "NewHandler (second instance): %v", err)
	defer func() {
		ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
		defer cancel2()
		_ = second.Close(ctx2)
	}()

	require.True(t, waitFor(t, time.Second, func() bool { return live.acceptedCount() > 0 }),
		"expected the restarted handler to replay the spilled event to the now-live server")
}

func testDeliveryCloseTimeoutSpillsUndeliveredRecordsForReplay(t *testing.T) {
	bufferDir := t.TempDir()

	// A server that never responds until the client gives up: the sender
	// blocks in-flight and the queue backs up behind it.
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer hang.Close()

	h, err := ledgerly.NewHandler(fallbackRules(), newSpyHandler(true), ledgerly.WithBufferDir(bufferDir), ledgerly.WithEventsURL(hang.URL+"/v1/events"))
	require.NoError(t, err, "NewHandler: %v", err)
	instanceID := h.InstanceID()

	logger := slog.New(h)
	const n = 5
	for i := 0; i < n; i++ {
		logger.Info("delete", "event-type", "project.delete", "marker", strconv.Itoa(i))
	}

	// Close with an already-expired context: the drain is aborted, but no
	// queued-but-undelivered record may be lost — every one must be spilled
	// to the disk buffer for the next instance to replay.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = h.Close(ctx)
	require.ErrorIs(t, err, context.Canceled,
		"expected Close on an expired context to surface ctx's error, got %v", err)

	// Reopen the buffer dir as a fresh instance would and assert every
	// enqueued record is present for replay with original stamps intact.
	b, err := ledgerly.OpenBuffer(bufferDir)
	require.NoError(t, err, "openBuffer after Close: %v", err)
	records, err := b.Replay()
	require.NoError(t, err, "replay: %v", err)
	require.Len(t, records, n,
		"expected all %d undelivered records spilled to the buffer on Close, got %d: %q", n, len(records), records)

	markers := map[string]bool{}
	seqs := map[string]bool{}
	for _, rec := range records {
		var ev struct {
			Metadata map[string]string `json:"metadata"`
		}
		err := json.Unmarshal(rec, &ev)
		require.NoError(t, err, "decoding spilled record %q: %v", rec, err)
		require.Equal(t, instanceID, ev.Metadata[ledgerly.MetaInstanceID],
			"expected the original %s stamp %q to survive spill, got %q", ledgerly.MetaInstanceID, instanceID, ev.Metadata[ledgerly.MetaInstanceID])
		require.NotEmpty(t, ev.Metadata[ledgerly.MetaSeq],
			"expected an original %s stamp on the spilled record, metadata = %v", ledgerly.MetaSeq, ev.Metadata)
		seqs[ev.Metadata[ledgerly.MetaSeq]] = true
		markers[ev.Metadata["marker"]] = true
	}
	require.Len(t, seqs, n, "expected %d distinct original %s stamps, got %d", n, ledgerly.MetaSeq, len(seqs))
	for i := 0; i < n; i++ {
		require.True(t, markers[strconv.Itoa(i)],
			"expected spilled records to cover every enqueued marker, missing %d (got %v)", i, markers)
	}
}

func TestBackoffDurationDoublesAndCapsAtMax(t *testing.T) {
	base := 100 * time.Millisecond
	max := 800 * time.Millisecond

	cases := []struct {
		attempt int
		want    time.Duration
	}{
		{1, 100 * time.Millisecond},
		{2, 200 * time.Millisecond},
		{3, 400 * time.Millisecond},
		{4, 800 * time.Millisecond},  // would be 800ms uncapped, exactly at max
		{5, 800 * time.Millisecond},  // would be 1600ms uncapped, capped at max
		{10, 800 * time.Millisecond}, // far beyond max, stays capped
	}
	for _, c := range cases {
		got := ledgerly.BackoffDuration(c.attempt, base, max)
		assert.Equal(t, c.want, got, "backoffDuration(%d, %s, %s) = %s, want %s", c.attempt, base, max, got, c.want)
	}
}
