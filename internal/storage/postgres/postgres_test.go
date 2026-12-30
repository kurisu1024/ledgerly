package postgres_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/kurisu1024/ledgerly/internal/audit"
	"github.com/kurisu1024/ledgerly/internal/storage"
	"github.com/kurisu1024/ledgerly/internal/storage/postgres"
	"github.com/kurisu1024/ledgerly/internal/storage/storagetest"
	"github.com/stretchr/testify/require"
)

// singleEventChain builds a real, hash-linked one-event chain for
// tenantID via audit.AppendEvent — never hand-rolled, so every test in this
// file exercises the same hashing/linking rules the storage layer must
// preserve on round trip.
func singleEventChain(tenantID uuid.UUID) audit.EventChain {
	chain := audit.NewEventChain(10)
	e := audit.NewEvent(
		tenantID,
		map[string]string{"id": "user1", "type": "user"},
		"project.create",
		map[string]string{"type": "project", "id": "proj1"},
		map[string]string{"reason": "test"},
	)
	return audit.AppendEvent(chain, e)
}

func multiEventChain(tenantID uuid.UUID, n int) audit.EventChain {
	chain := audit.NewEventChain(n + 1)
	for i := 0; i < n; i++ {
		e := audit.NewEvent(
			tenantID,
			map[string]string{"id": fmt.Sprintf("user%d", i), "type": "user"},
			fmt.Sprintf("project.action.%d", i),
			map[string]string{"type": "project", "id": "proj1"},
			map[string]string{"reason": "test"},
		)
		chain = audit.AppendEvent(chain, e)
	}
	return chain
}

// The rules of storage.Storage are in package storagetest. Each case gets its
// own schema from newTestPool, and is skipped without LEDGERLY_TEST_DSN. The
// tests below this one are true for Postgres only.
func TestStorage(t *testing.T) {
	storagetest.RunStorage(t, func(t *testing.T) storage.Storage { return postgres.New(newTestPool(t)) })
}

func TestWriteBlockDuplicateChainRejected(t *testing.T) {
	pool := newTestPool(t)
	store := postgres.New(pool)
	ctx := context.Background()
	tenantID := uuid.New()

	chain := singleEventChain(tenantID)
	block := storage.Block{ID: chain.ID, TenantID: tenantID, Chain: chain}

	err := store.WriteBlock(ctx, tenantID, block)
	require.NoError(t, err, "first WriteBlock: %v", err)
	require.Error(t, store.WriteBlock(ctx, tenantID, block),
		"expected a second WriteBlock for the same chain ID to be rejected, got nil error")
}

// TestImmutabilityUpdateDeleteRaise exercises db/schema.sql's forbid_mutation
// triggers directly against a seeded row — it does not go through Storage,
// so it validates the schema itself independent of the Go implementation's
// state.
func TestImmutabilityUpdateDeleteRaise(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()

	tenantID := uuid.New()
	chainID := uuid.New()

	_, err := pool.Exec(ctx,
		`INSERT INTO audit_events (tenant_id, chain_id, position, event) VALUES ($1, $2, 0, '{}'::jsonb)`,
		tenantID, chainID,
	)
	require.NoError(t, err, "seeding audit_events row: %v", err)

	_, err = pool.Exec(ctx,
		`UPDATE audit_events SET event = '{"tampered":true}'::jsonb WHERE tenant_id = $1 AND chain_id = $2 AND position = 0`,
		tenantID, chainID,
	)
	require.Error(t, err, "expected UPDATE on audit_events to be rejected by forbid_mutation, got nil error")

	_, err = pool.Exec(ctx,
		`DELETE FROM audit_events WHERE tenant_id = $1 AND chain_id = $2 AND position = 0`,
		tenantID, chainID,
	)
	require.Error(t, err, "expected DELETE on audit_events to be rejected by forbid_mutation, got nil error")
}

// TestRestartSurvival is the point of issue #25: write chains, close the
// pool (simulating a process restart), reopen a fresh pool against the same
// schema, and verify every chain still verifies. This is what pins the
// nanosecond-timestamp precision landmine described in the plan — a
// TIMESTAMPTZ column would truncate OccurredAt and silently fail
// VerifyChain here.
func TestRestartSurvival(t *testing.T) {
	dsn, schemaName := setupTestSchema(t)
	pool := openTestPool(t, dsn, schemaName)

	ctx := context.Background()
	tenantID := uuid.New()

	const numChains = 3
	wantChainIDs := make(map[uuid.UUID]bool, numChains)

	store := postgres.New(pool)
	for i := 0; i < numChains; i++ {
		chain := multiEventChain(tenantID, 4)
		wantChainIDs[chain.ID] = true
		err := store.WriteBlock(ctx, tenantID, storage.Block{ID: chain.ID, TenantID: tenantID, Chain: chain})
		require.NoError(t, err, "WriteBlock chain #%d: %v", i, err)
	}

	pool.Close()

	freshPool := openTestPool(t, dsn, schemaName)
	t.Cleanup(freshPool.Close)

	freshStore := postgres.New(freshPool)
	blocks, err := freshStore.FetchBlocks(ctx, tenantID, storage.FetchOptions{})
	require.NoError(t, err, "FetchBlocks after restart: %v", err)
	require.Len(t, blocks, numChains, "expected %d chains to survive restart, got %d", numChains, len(blocks))
	for _, b := range blocks {
		require.True(t, wantChainIDs[b.Chain.ID], "unexpected chain %s after restart", b.Chain.ID)
		require.True(t, audit.VerifyChain(b.Chain), "chain %s failed VerifyChain after restart", b.Chain.ID)
	}
}
