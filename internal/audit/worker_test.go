package audit_test

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kurisu1024/ledgerly/internal/audit"
	"github.com/stretchr/testify/require"
)

// recordingWriter counts events written, safe for use across goroutines.
type recordingWriter struct {
	mu     sync.Mutex
	events int
}

func (r *recordingWriter) Write(chain audit.EventChain) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events += len(chain.Events)
	return nil
}

func (r *recordingWriter) eventCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.events
}

func TestFlush(t *testing.T) {
	t.Run("AfterStop", testFlushAfterStop)
	t.Run("PersistsQueuedEvents", testFlushPersistsQueuedEvents)
}

func testFlushAfterStop(t *testing.T) {
	t.Log("\tGiven a started worker that has been stopped")
	q := make(chan audit.Event, 1)
	w := audit.NewBatchInsertWorker(3, time.Hour, audit.NoOpEventChainWriter{}, q, slog.New(slog.DiscardHandler)).
		Start(context.Background())
	w.Stop()

	{
		t.Log("\tWhen calling Flush after Stop")
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()

		err := w.Flush(ctx)
		require.ErrorIs(t, err, audit.ErrWorkerStopped, "Expected ErrWorkerStopped, got: %v", err)
		require.NoError(t, ctx.Err(), "Flush did not return promptly; ctx expired")
		t.Logf("\t%s\tFlush returned ErrWorkerStopped without hanging", pass)
	}
}

func testFlushPersistsQueuedEvents(t *testing.T) {
	t.Log("\tGiven a worker with a long flush interval and queued events")
	q := make(chan audit.Event, 10)
	rec := &recordingWriter{}
	w := audit.NewBatchInsertWorker(100, time.Hour, rec, q, slog.New(slog.DiscardHandler)).
		Start(context.Background())
	defer w.Stop()

	tenantID := uuid.New()
	for i := 0; i < 3; i++ {
		q <- audit.NewEvent(tenantID, actor, "project.create", resource, metadata)
	}

	{
		t.Log("\tWhen calling Flush")
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		err := w.Flush(ctx)
		require.NoError(t, err, "Flush failed: %v", err)
		got := rec.eventCount()
		require.Equal(t, 3, got, "Expected 3 events written, got %d", got)
		t.Logf("\t%s\tFlush persisted all queued events deterministically", pass)
	}
}
