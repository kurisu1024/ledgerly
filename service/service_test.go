package service_test

import (
	"context"
	"testing"

	"github.com/kurisu1024/ledgerly/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestNew(t *testing.T) {
	t.Run("DefaultListenAddr", testNewDefaultListenAddr)
	t.Run("ListenAddrKept", testNewListenAddrKept)
	t.Run("BrokenPostgresDSN", testNewBrokenPostgresDSN)
}

func testNewDefaultListenAddr(t *testing.T) {
	svc, err := service.New(context.Background(), service.Config{Log: zap.NewNop()})
	require.NoError(t, err)
	defer svc.Close()
	assert.Equal(t, ":8080", svc.ListenAddr())
}

func testNewListenAddrKept(t *testing.T) {
	svc, err := service.New(context.Background(), service.Config{Log: zap.NewNop(), ListenAddr: "127.0.0.1:0"})
	require.NoError(t, err)
	defer svc.Close()
	assert.Equal(t, "127.0.0.1:0", svc.ListenAddr())
}

func testNewBrokenPostgresDSN(t *testing.T) {
	svc, err := service.New(context.Background(), service.Config{
		Log:         zap.NewNop(),
		PostgresDSN: "postgres://ledgerly:S3cretPw@localhost:notaport/ledgerly",
	})
	require.ErrorContains(t, err, "connecting to postgres (LEDGERLY_POSTGRES_DSN): ")
	require.ErrorContains(t, err, "notaport")
	assert.Nil(t, svc)
}

func TestRun(t *testing.T) {
	t.Run("UnsignedTokensOffByDefault", testRunUnsignedTokensOffByDefault)
	t.Run("UnsignedTokensOnWhenAsked", testRunUnsignedTokensOnWhenAsked)
}

func testRunUnsignedTokensOffByDefault(t *testing.T) {
	logs := runLogs(t, service.Config{})
	assert.Equal(t, 1, logs.FilterMessageSnippet("every request will be rejected with 401").Len())
}

func testRunUnsignedTokensOnWhenAsked(t *testing.T) {
	logs := runLogs(t, service.Config{AllowUnverifiedJWT: true})
	assert.Equal(t, 1, logs.FilterMessageSnippet("JWT signature verification DISABLED").Len())
}

// runLogs runs a service whose context is already cancelled, so Run sets up and
// stops, and returns what the service logged.
func runLogs(t *testing.T, conf service.Config) *observer.ObservedLogs {
	t.Helper()
	core, logs := observer.New(zap.InfoLevel)
	conf.Log, conf.ListenAddr = zap.New(core), "127.0.0.1:0"
	svc, err := service.New(context.Background(), conf)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.NoError(t, svc.Run(ctx))
	return logs
}
