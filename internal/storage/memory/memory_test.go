package memory_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/kurisu1024/ledgerly/internal/audit"
	"github.com/kurisu1024/ledgerly/internal/storage"
	"github.com/kurisu1024/ledgerly/internal/storage/memory"
	"github.com/kurisu1024/ledgerly/internal/storage/storagetest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var pass = "\u2705"

// The rules of storage.Storage are in package storagetest. A test that is
// true for the memory backend only goes below this one.
func TestStorage(t *testing.T) {
	storagetest.RunStorage(t, func(*testing.T) storage.Storage { return memory.New() })
}

func TestWriteAndFetchBlock(t *testing.T) {
	t.Log("\tGiven an in-memory storage")
	store := memory.New()
	ctx := context.Background()

	tenantID := uuid.New()
	blockID := uuid.New()

	chain := audit.NewEventChain(10)
	event := audit.NewEvent(
		tenantID,
		map[string]string{"id": "user1", "type": "user"},
		"project.create",
		map[string]string{"type": "project", "id": "proj1"},
		map[string]string{"reason": "test"},
	)
	chain = audit.AppendEvent(chain, event)

	block := storage.Block{
		ID:       blockID,
		TenantID: tenantID,
		Chain:    chain,
	}

	t.Log("\tWhen writing a block")
	err := store.WriteBlock(ctx, tenantID, block)
	require.NoError(t, err, "Failed to write block: %v", err)
	t.Logf("\t%s\tSuccessfully wrote block", pass)

	t.Log("\tWhen fetching the block")
	fetchedBlock, err := store.FetchBlock(ctx, tenantID, blockID)
	require.NoError(t, err, "Failed to fetch block: %v", err)
	t.Logf("\t%s\tSuccessfully fetched block", pass)

	t.Log("\tThen the fetched block should match the original")
	assert.Equal(t, block.ID, fetchedBlock.ID, "Block ID mismatch: got %s, want %s", fetchedBlock.ID, block.ID)
	assert.Equal(t, block.TenantID, fetchedBlock.TenantID,
		"Tenant ID mismatch: got %s, want %s", fetchedBlock.TenantID, block.TenantID)
	assert.Len(t, fetchedBlock.Chain.Events, len(block.Chain.Events),
		"Event count mismatch: got %d, want %d", len(fetchedBlock.Chain.Events), len(block.Chain.Events))
	t.Logf("\t%s\tFetched block matches original", pass)
}

func TestFetchBlocks(t *testing.T) {
	t.Log("\tGiven an in-memory storage with multiple blocks")
	store := memory.New()
	ctx := context.Background()

	tenantID := uuid.New()

	// Create and store multiple blocks
	blockIDs := make([]uuid.UUID, 3)
	for i := 0; i < 3; i++ {
		blockID := uuid.New()
		blockIDs[i] = blockID

		chain := audit.NewEventChain(10)
		event := audit.NewEvent(
			tenantID,
			map[string]string{"id": "user1", "type": "user"},
			"project.create",
			map[string]string{"type": "project", "id": "proj1"},
			map[string]string{"reason": "test"},
		)
		chain = audit.AppendEvent(chain, event)

		block := storage.Block{
			ID:       blockID,
			TenantID: tenantID,
			Chain:    chain,
		}

		err := store.WriteBlock(ctx, tenantID, block)
		require.NoError(t, err, "Failed to write block %d: %v", i, err)
	}

	t.Log("\tWhen fetching all blocks for a tenant")
	blocks, err := store.FetchBlocks(ctx, tenantID, storage.FetchOptions{})
	require.NoError(t, err, "Failed to fetch blocks: %v", err)
	require.Len(t, blocks, 3, "Expected 3 blocks, got %d", len(blocks))
	t.Logf("\t%s\tSuccessfully fetched all blocks", pass)

	t.Log("\tWhen fetching blocks with a filter")
	blocks, err = store.FetchBlocks(ctx, tenantID, storage.FetchOptions{
		BlockIDs: []uuid.UUID{blockIDs[0]},
	})
	require.NoError(t, err, "Failed to fetch filtered blocks: %v", err)
	require.Len(t, blocks, 1, "Expected 1 block, got %d", len(blocks))
	assert.Equal(t, blockIDs[0], blocks[0].ID, "Expected block ID %s, got %s", blockIDs[0], blocks[0].ID)
	t.Logf("\t%s\tSuccessfully fetched filtered blocks", pass)
}

func TestFetchNonExistentBlock(t *testing.T) {
	t.Log("\tGiven an empty in-memory storage")
	store := memory.New()
	ctx := context.Background()

	tenantID := uuid.New()
	blockID := uuid.New()

	t.Log("\tWhen fetching a non-existent block")
	_, err := store.FetchBlock(ctx, tenantID, blockID)
	require.Error(t, err, "Expected error for non-existent block, got nil")
	t.Logf("\t%s\tCorrectly returned error for non-existent block", pass)
}

// writeEmptyBlock stores a block with no events for tenantID and returns its ID.
func writeEmptyBlock(t *testing.T, store storage.Storage, tenantID uuid.UUID) uuid.UUID {
	t.Helper()
	blockID := uuid.New()
	err := store.WriteBlock(context.Background(), tenantID, storage.Block{ID: blockID, TenantID: tenantID})
	require.NoError(t, err)
	return blockID
}

func TestFetchBlock(t *testing.T) {
	t.Run("MissingForKnownTenant", testFetchBlockMissingForKnownTenant)
	t.Run("OtherTenantNotFound", testFetchBlockOtherTenantNotFound)
}

// A block ID that a tenant does not hold is an error, also when the tenant
// holds other blocks.
func testFetchBlockMissingForKnownTenant(t *testing.T) {
	store := memory.New()
	tenantID := uuid.New()
	writeEmptyBlock(t, store, tenantID)

	_, err := store.FetchBlock(context.Background(), tenantID, uuid.New())
	require.Error(t, err)
}

// A block of another tenant is not found (docs/go-guide.md, section 9).
func testFetchBlockOtherTenantNotFound(t *testing.T) {
	store := memory.New()
	ctx := context.Background()
	tenantA, tenantB, tenantC := uuid.New(), uuid.New(), uuid.New()
	blockA := writeEmptyBlock(t, store, tenantA)
	writeEmptyBlock(t, store, tenantB)

	got, err := store.FetchBlock(ctx, tenantA, blockA)
	require.NoError(t, err, "tenant A cannot fetch its own block, so the cases below prove nothing")
	require.Equal(t, blockA, got.ID)

	_, err = store.FetchBlock(ctx, tenantB, blockA)
	assert.Error(t, err, "tenant B, which holds a block of its own, fetched tenant A's block")

	_, err = store.FetchBlock(ctx, tenantC, blockA)
	assert.Error(t, err, "tenant C, which holds no block, fetched tenant A's block")
}
