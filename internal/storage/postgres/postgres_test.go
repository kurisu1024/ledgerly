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
	"github.com/stretchr/testify/assert"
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

func TestWriteFetchBlockRoundTrip(t *testing.T) {
	pool := newTestPool(t)
	store := postgres.New(pool)
	ctx := context.Background()

	tenantID := uuid.New()
	chain := multiEventChain(tenantID, 3)
	block := storage.Block{ID: chain.ID, TenantID: tenantID, Chain: chain}

	err := store.WriteBlock(ctx, tenantID, block)
	require.NoError(t, err, "WriteBlock: %v", err)

	got, err := store.FetchBlock(ctx, tenantID, chain.ID)
	require.NoError(t, err, "FetchBlock: %v", err)

	require.True(t, audit.VerifyChain(got.Chain), "round-tripped chain failed VerifyChain")
	require.Equal(t, block.Chain, got.Chain,
		"round-tripped chain does not deep-equal original:\n got:  %+v\n want: %+v", got.Chain, block.Chain)
	for i := range got.Chain.Events {
		require.Equal(t, block.Chain.Events[i].EventHash, got.Chain.Events[i].EventHash,
			"event %d: EventHash not byte-equal after round trip", i)
		require.Equal(t, block.Chain.Events[i].PrevHash, got.Chain.Events[i].PrevHash,
			"event %d: PrevHash not byte-equal after round trip", i)
		require.True(t, got.Chain.Events[i].OccurredAt.Equal(block.Chain.Events[i].OccurredAt),
			"event %d: OccurredAt not preserved at ns precision: got %v, want %v", i, got.Chain.Events[i].OccurredAt, block.Chain.Events[i].OccurredAt)
	}
}

func TestFetchBlockOtherTenantNotFound(t *testing.T) {
	pool := newTestPool(t)
	store := postgres.New(pool)
	ctx := context.Background()

	tenantA := uuid.New()
	tenantB := uuid.New()
	chain := singleEventChain(tenantA)

	err := store.WriteBlock(ctx, tenantA, storage.Block{ID: chain.ID, TenantID: tenantA, Chain: chain})
	require.NoError(t, err, "WriteBlock: %v", err)

	_, err = store.FetchBlock(ctx, tenantB, chain.ID)
	require.Error(t, err, "expected FetchBlock to fail for tenant B fetching tenant A's block, got nil error")
}

func TestFetchBlocks(t *testing.T) {
	t.Run("TenantScoped", testFetchBlocksTenantScoped)
	t.Run("ByIDsAndLimit", testFetchBlocksByIDsAndLimit)
	t.Run("ByIDOtherTenantEmpty", testFetchBlocksByIDOtherTenantEmpty)
}

func testFetchBlocksTenantScoped(t *testing.T) {
	pool := newTestPool(t)
	store := postgres.New(pool)
	ctx := context.Background()

	tenantA := uuid.New()
	tenantB := uuid.New()

	for i := 0; i < 2; i++ {
		chain := singleEventChain(tenantA)
		err := store.WriteBlock(ctx, tenantA, storage.Block{ID: chain.ID, TenantID: tenantA, Chain: chain})
		require.NoError(t, err, "WriteBlock tenant A #%d: %v", i, err)
	}
	chainB := singleEventChain(tenantB)
	err := store.WriteBlock(ctx, tenantB, storage.Block{ID: chainB.ID, TenantID: tenantB, Chain: chainB})
	require.NoError(t, err, "WriteBlock tenant B: %v", err)

	blocksA, err := store.FetchBlocks(ctx, tenantA, storage.FetchOptions{})
	require.NoError(t, err, "FetchBlocks tenant A: %v", err)
	require.Len(t, blocksA, 2, "expected 2 blocks for tenant A, got %d", len(blocksA))
	for _, b := range blocksA {
		require.Equal(t, tenantA, b.TenantID, "tenant A's FetchBlocks returned a block for tenant %s", b.TenantID)
	}

	blocksB, err := store.FetchBlocks(ctx, tenantB, storage.FetchOptions{})
	require.NoError(t, err, "FetchBlocks tenant B: %v", err)
	require.Len(t, blocksB, 1, "expected 1 block for tenant B, got %d", len(blocksB))
}

func testFetchBlocksByIDsAndLimit(t *testing.T) {
	pool := newTestPool(t)
	store := postgres.New(pool)
	ctx := context.Background()
	tenantID := uuid.New()

	var chainIDs []uuid.UUID
	for i := 0; i < 3; i++ {
		chain := singleEventChain(tenantID)
		chainIDs = append(chainIDs, chain.ID)
		err := store.WriteBlock(ctx, tenantID, storage.Block{ID: chain.ID, TenantID: tenantID, Chain: chain})
		require.NoError(t, err, "WriteBlock #%d: %v", i, err)
	}

	filtered, err := store.FetchBlocks(ctx, tenantID, storage.FetchOptions{BlockIDs: chainIDs[:2]})
	require.NoError(t, err, "FetchBlocks with BlockIDs: %v", err)
	require.Len(t, filtered, 2, "expected 2 blocks for the requested IDs, got %d", len(filtered))
	gotIDs := make(map[uuid.UUID]bool, len(filtered))
	for _, b := range filtered {
		gotIDs[b.ID] = true
	}
	for _, id := range chainIDs[:2] {
		require.True(t, gotIDs[id], "expected block %s in BlockIDs-filtered result, got %v", id, filtered)
	}

	limited, err := store.FetchBlocks(ctx, tenantID, storage.FetchOptions{Limit: 1})
	require.NoError(t, err, "FetchBlocks with Limit: %v", err)
	require.Len(t, limited, 1, "expected 1 block with Limit=1, got %d", len(limited))
}

// A fetch by block ID never returns another tenant's block
// (docs/go-guide.md, section 9).
func testFetchBlocksByIDOtherTenantEmpty(t *testing.T) {
	pool := newTestPool(t)
	store := postgres.New(pool)
	ctx := context.Background()

	tenantA, tenantB := uuid.New(), uuid.New()
	chainA := singleEventChain(tenantA)
	require.NoError(t, store.WriteBlock(ctx, tenantA, storage.Block{ID: chainA.ID, TenantID: tenantA, Chain: chainA}))
	chainB := singleEventChain(tenantB)
	require.NoError(t, store.WriteBlock(ctx, tenantB, storage.Block{ID: chainB.ID, TenantID: tenantB, Chain: chainB}))

	fetchBlockA := func(tenantID uuid.UUID) []storage.Block {
		blocks, err := store.FetchBlocks(ctx, tenantID, storage.FetchOptions{BlockIDs: []uuid.UUID{chainA.ID}})
		require.NoError(t, err)
		return blocks
	}

	owned := fetchBlockA(tenantA)
	require.Len(t, owned, 1, "tenant A cannot fetch its own block, so the cases below prove nothing")
	require.Equal(t, chainA.ID, owned[0].ID)
	assert.Empty(t, fetchBlockA(tenantB), "tenant B, which holds a block of its own, fetched tenant A's block")
	assert.Empty(t, fetchBlockA(uuid.New()), "a tenant that holds no block fetched tenant A's block")

	// Tenant B's own block comes first, so the fetch goes on to tenant A's ID after a match.
	mixed, err := store.FetchBlocks(ctx, tenantB, storage.FetchOptions{BlockIDs: []uuid.UUID{chainB.ID, chainA.ID}, Limit: 2})
	require.NoError(t, err)
	require.Len(t, mixed, 1, "tenant B asked for its own block and tenant A's, and must get only its own")
	assert.Equal(t, chainB.ID, mixed[0].ID)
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
