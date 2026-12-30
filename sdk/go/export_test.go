package ledgerly

import (
	"context"
	"log/slog"
	"time"
)

// This file lists every private name the tests in package ledgerly_test reach.
// It is compiled only for tests, so none of it is part of the SDK's API.

const (
	ActorGroup        = actorGroup
	CounterFieldWidth = counterFieldWidth
	CursorFile        = cursorFile
	FetchTimeout      = fetchTimeout
	FirstFetchTimeout = firstFetchTimeout
	InternalAttr      = internalAttr
	MetadataGroup     = metadataGroup
	ResourceGroup     = resourceGroup
	SegmentFile       = segmentFile
	SeqReserveFile    = seqReserveFile
)

type (
	CapturedRecord = capturedRecord
	RegimeEvent    = regimeEvent
)

var (
	ApplyReservedStamps = applyReservedStamps
	BackoffDuration     = backoffDuration
	FlattenForHandler   = flattenForHandler
	Jittered            = jittered
	LevelName           = levelName
	MergeMeta           = mergeMeta
	NewAPIClient        = newAPIClient
	NewPoller           = newPoller
	OpenBuffer          = openBuffer
	OpenSequencer       = openSequencer
	ReadCounter         = readCounter
	WriteCounter        = writeCounter
)

func (b *buffer) Ack(n int) error                { return b.ack(n) }
func (b *buffer) Append(rec []byte) error        { return b.append(rec) }
func (b *buffer) Close() error                   { return b.close() }
func (b *buffer) IsEmpty() (bool, error)         { return b.isEmpty() }
func (b *buffer) Replay() ([][]byte, error)      { return b.replay() }
func (s *sequencer) Close() error                { return s.close() }
func (s *sequencer) Next() (uint64, error)       { return s.next() }
func (cr capturedRecord) MatchInput() MatchInput { return cr.matchInput() }

func (c *apiClient) FetchRules(ctx context.Context, etag string) (RuleList, string, bool, error) {
	return c.fetchRules(ctx, etag)
}

func (p *poller) Start(ctx context.Context)            { p.start(ctx) }
func (p *poller) Stop()                                { p.stop() }
func (p *poller) SetFirstFetchTimeout(d time.Duration) { p.firstFetchTimeout = d }

func (h *Handler) ActiveRules() *[]Rule         { return h.shared.activeRules.Load() }
func (h *Handler) Attrs() []slog.Attr           { return h.attrs }
func (h *Handler) BufferIsEmpty() (bool, error) { return h.shared.buf.isEmpty() }
func (h *Handler) CaptureAttempts() int64       { return h.captureAttempts() }
func (h *Handler) Groups() []string             { return h.groups }
func (h *Handler) InstanceID() string           { return h.shared.instanceID }
func (h *Handler) Next() slog.Handler           { return h.next }

func (h *Handler) LogInternal(ctx context.Context, level slog.Level, msg string, args ...any) {
	h.logInternal(ctx, level, msg, args...)
}
