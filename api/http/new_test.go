package http_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	apihttp "github.com/kurisu1024/ledgerly/api/http"
	"github.com/kurisu1024/ledgerly/internal/audit"
	"github.com/kurisu1024/ledgerly/internal/storage"
	"github.com/kurisu1024/ledgerly/internal/storage/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNew(t *testing.T) {
	t.Run("Defaults", testNewDefaults)
	t.Run("SetValuesKept", testNewSetValuesKept)
	t.Run("ChainSizeUsed", testNewChainSizeUsed)
	t.Run("FlushIntervalUsed", testNewFlushIntervalUsed)
	t.Run("DefaultQueueHolds1000Events", testNewDefaultQueueHolds1000Events)
	t.Run("RequiredFieldMissing", testNewRequiredFieldMissing)
	t.Run("NegativeValueRejected", testNewNegativeValueRejected)
}

func workingConfig() apihttp.Config {
	return apihttp.Config{Storage: memory.New(), RuleStore: memory.NewRules()}
}

func testNewDefaults(t *testing.T) {
	conf, err := workingConfig().WithDefaults()
	require.NoError(t, err)
	assert.Equal(t, 1000, conf.QueueSize)
	assert.Equal(t, 100, conf.ChainSize)
	assert.Equal(t, 5*time.Second, conf.FlushInterval)
	assert.Equal(t, 30*time.Second, conf.WriteTimeout)
	assert.Same(t, slog.Default(), conf.Log)
	assert.Nil(t, conf.JWTPublicKey)
	assert.False(t, conf.AllowUnverifiedJWT)

	negative := workingConfig()
	negative.WriteTimeout = -time.Second
	conf, err = negative.WithDefaults()
	require.NoError(t, err)
	assert.Equal(t, 30*time.Second, conf.WriteTimeout)
}

func testNewSetValuesKept(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	set := workingConfig()
	set.Log, set.QueueSize, set.ChainSize = log, 7, 3
	set.FlushInterval, set.WriteTimeout = time.Minute, time.Second
	conf, err := set.WithDefaults()
	require.NoError(t, err)
	assert.Equal(t, 7, conf.QueueSize)
	assert.Equal(t, 3, conf.ChainSize)
	assert.Equal(t, time.Minute, conf.FlushInterval)
	assert.Equal(t, time.Second, conf.WriteTimeout)
	assert.Same(t, log, conf.Log)
}

func testNewDefaultQueueHolds1000Events(t *testing.T) {
	workerCtx, cancelWorker := context.WithCancel(context.Background())
	defer cancelWorker()
	conf := workingConfig()
	conf.JWTPublicKey = &testKey.PublicKey
	server, err := apihttp.New(workerCtx, conf)
	require.NoError(t, err)
	defer closeServer(t, server)

	cancelWorker()
	flushCtx, cancelFlush := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelFlush()
	for {
		err := server.Flush(flushCtx)
		if errors.Is(err, audit.ErrWorkerStopped) {
			break
		}
		require.NoError(t, err)
	}

	token := createJWT(uuid.New())
	post := func() int {
		req := httptest.NewRequest(http.MethodPost, "/v1/events", strings.NewReader(
			`{"action":"a","actor":{"id":"u","type":"user"},"resource":{"type":"x","id":"y"}}`))
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		server.ServeHTTP(w, req)
		return w.Code
	}
	for i := range 1000 {
		require.Equal(t, http.StatusAccepted, post(), "event %d", i+1)
	}
	assert.Equal(t, http.StatusServiceUnavailable, post())
}

func testNewRequiredFieldMissing(t *testing.T) {
	t.Run("Storage", func(t *testing.T) {
		server, err := apihttp.New(context.Background(), apihttp.Config{RuleStore: memory.NewRules()})
		require.EqualError(t, err, "api/http: Config.Storage is required")
		assert.Nil(t, server)
	})
	t.Run("RuleStore", func(t *testing.T) {
		server, err := apihttp.New(context.Background(), apihttp.Config{Storage: memory.New()})
		require.EqualError(t, err, "api/http: Config.RuleStore is required")
		assert.Nil(t, server)
	})
}

func testNewNegativeValueRejected(t *testing.T) {
	for _, tt := range []struct {
		name string
		set  func(*apihttp.Config)
		want string
	}{
		{"QueueSize", func(c *apihttp.Config) { c.QueueSize = -1 }, "api/http: Config.QueueSize is negative: -1"},
		{"ChainSize", func(c *apihttp.Config) { c.ChainSize = -1 }, "api/http: Config.ChainSize is negative: -1"},
		{"FlushInterval", func(c *apihttp.Config) { c.FlushInterval = -time.Second }, "api/http: Config.FlushInterval is negative: -1s"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			conf := workingConfig()
			tt.set(&conf)
			server, err := apihttp.New(context.Background(), conf)
			require.EqualError(t, err, tt.want)
			assert.Nil(t, server)
		})
	}
}

func testNewChainSizeUsed(t *testing.T) {
	conf := workingConfig()
	conf.ChainSize, conf.FlushInterval = 2, time.Hour
	assert.Equal(t, 2, firstBlockLength(t, conf, 2))
}

func testNewFlushIntervalUsed(t *testing.T) {
	conf := workingConfig()
	conf.FlushInterval = 10 * time.Millisecond
	assert.Equal(t, 1, firstBlockLength(t, conf, 1))
}

// firstBlockLength posts events to a server made from conf and returns how many
// events the first stored block holds. Its time limit is shorter than the
// default flush interval, so a block written by the default comes too late.
func firstBlockLength(t *testing.T, conf apihttp.Config, events int) int {
	t.Helper()
	blocks := make(chan storage.Block, events)
	conf.Storage = &notifyingStorage{Storage: conf.Storage, blocks: blocks}
	conf.JWTPublicKey = &testKey.PublicKey
	server := newServer(t, t.Context(), conf)
	defer closeServer(t, server)

	tenantID := uuid.New()
	for range events {
		w := doJSON(t, server, http.MethodPost, "/v1/events", tenantID, map[string]any{
			"action":   "a",
			"actor":    map[string]string{"id": "u", "type": "user"},
			"resource": map[string]string{"type": "x", "id": "y"},
		})
		require.Equal(t, http.StatusAccepted, w.Code)
	}

	select {
	case block := <-blocks:
		return len(block.Chain.Events)
	case <-time.After(3 * time.Second):
		require.Fail(t, "no block was stored within the time limit")
		return 0
	}
}

// notifyingStorage sends each stored block to blocks.
type notifyingStorage struct {
	storage.Storage
	blocks chan<- storage.Block
}

func (s *notifyingStorage) WriteBlock(ctx context.Context, tenantID uuid.UUID, block storage.Block) error {
	err := s.Storage.WriteBlock(ctx, tenantID, block)
	s.blocks <- block
	return err
}
