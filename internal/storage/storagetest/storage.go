package storagetest

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kurisu1024/ledgerly/internal/audit"
	"github.com/kurisu1024/ledgerly/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// RunStorage checks the rules of storage.Storage against one backend.
//
// newStore returns an empty store. RunStorage calls it once for each case
// with that case's t, so newStore may skip the case or register a cleanup.
func RunStorage(t *testing.T, newStore func(t *testing.T) storage.Storage) {
	s := storageSuite{newStore: newStore}

	t.Run("WriteBlock", func(t *testing.T) {
		t.Run("TenantArgumentWins", s.testWriteBlockTenantArgumentWins)
	})
	t.Run("FetchBlock", func(t *testing.T) {
		t.Run("ReturnsWrittenBlock", s.testFetchBlockReturnsWrittenBlock)
		t.Run("MissingIsError", s.testFetchBlockMissingIsError)
		t.Run("OtherTenantNotFound", s.testFetchBlockOtherTenantNotFound)
	})
	t.Run("FetchBlocks", func(t *testing.T) {
		t.Run("OnlyOwnTenant", s.testFetchBlocksOnlyOwnTenant)
		t.Run("ByIDs", s.testFetchBlocksByIDs)
		t.Run("Limit", s.testFetchBlocksLimit)
		t.Run("ByIDOtherTenantEmpty", s.testFetchBlocksByIDOtherTenantEmpty)
	})
}

// storageSuite carries newStore to the cases, so that RunStorage can list
// each case as a named function (docs/go-guide.md, section 8.5).
type storageSuite struct {
	newStore func(t *testing.T) storage.Storage
}

// eventTime is when the first event of every test block occurred. Its
// nanosecond part is not zero: OccurredAt is hashed, so a store that keeps
// only microseconds must fail (docs/go-guide.md, section 8.7).
var eventTime = time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)

// newBlock returns a block for tenantID with a chain of three events. The
// chain is built with audit.AppendEvent, so its hashes and links are real.
// The block's ID differs from its chain's ID, so a store that mixes them up
// fails.
func newBlock(tenantID uuid.UUID) storage.Block {
	chain := audit.NewEventChain(3)
	for i := range 3 {
		e := audit.NewEvent(
			tenantID,
			map[string]string{"id": fmt.Sprintf("user%d", i), "type": "user"},
			fmt.Sprintf("project.action.%d", i),
			map[string]string{"type": "project", "id": "proj1"},
			map[string]string{"reason": "test"},
		)
		e.OccurredAt = eventTime.Add(time.Duration(i) * time.Second)
		chain = audit.AppendEvent(chain, e)
	}
	return storage.Block{ID: uuid.New(), TenantID: tenantID, Chain: chain}
}

// writeBlock stores a new block for tenantID and returns it.
func writeBlock(t *testing.T, store storage.Storage, tenantID uuid.UUID) storage.Block {
	t.Helper()
	block := newBlock(tenantID)
	storeBlock(t, store, tenantID, block)
	return block
}

// storeBlock gives the store its own copy of the events. A store that
// changes them in place then differs from the block the case compares with.
func storeBlock(t *testing.T, store storage.Storage, tenantID uuid.UUID, block storage.Block) {
	t.Helper()
	block.Chain.Events = slices.Clone(block.Chain.Events)
	require.NoError(t, store.WriteBlock(context.Background(), tenantID, block))
}

func blockIDs(blocks []storage.Block) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(blocks))
	for _, b := range blocks {
		ids = append(ids, b.ID)
	}
	return ids
}

// A block belongs to the tenant it was written for, whatever its TenantID
// field said (docs/go-guide.md, section 9).
func (s storageSuite) testWriteBlockTenantArgumentWins(t *testing.T) {
	store := s.newStore(t)
	ctx := context.Background()
	tenantA, tenantB := uuid.New(), uuid.New()

	block := newBlock(tenantA)
	block.TenantID = tenantB
	require.NoError(t, store.WriteBlock(ctx, tenantA, block))

	got, err := store.FetchBlock(ctx, tenantA, block.ID)
	require.NoError(t, err, "the tenant the block was written for cannot fetch it")
	assert.Equal(t, tenantA, got.TenantID)

	_, err = store.FetchBlock(ctx, tenantB, block.ID)
	assert.Error(t, err, "the tenant named only in the block's field fetched it")

	blocks, err := store.FetchBlocks(ctx, tenantB, storage.FetchOptions{})
	require.NoError(t, err)
	assert.Empty(t, blocks, "the tenant named only in the block's field lists it")
}

// A fetched block is the block that was written: same IDs, and a chain that
// is equal event for event and still verifies. The equality covers each
// hash and the nanoseconds of OccurredAt, which the hash is computed over.
func (s storageSuite) testFetchBlockReturnsWrittenBlock(t *testing.T) {
	store := s.newStore(t)
	tenantID := uuid.New()

	// The server writes each chain in a block with the chain's own ID.
	serverBlock := newBlock(tenantID)
	serverBlock.ID = serverBlock.Chain.ID

	for _, block := range []storage.Block{newBlock(tenantID), serverBlock} {
		storeBlock(t, store, tenantID, block)

		got, err := store.FetchBlock(context.Background(), tenantID, block.ID)
		require.NoError(t, err)

		assert.Equal(t, block, got)
		assert.True(t, audit.VerifyChain(got.Chain), "the fetched chain does not verify")
	}
}

// A block ID that the tenant does not hold is an error, for a tenant with
// no block and for a tenant that holds another block.
func (s storageSuite) testFetchBlockMissingIsError(t *testing.T) {
	store := s.newStore(t)
	ctx := context.Background()

	_, err := store.FetchBlock(ctx, uuid.New(), uuid.New())
	assert.Error(t, err, "a tenant that holds no block fetched a block")

	tenantID := uuid.New()
	writeBlock(t, store, tenantID)

	_, err = store.FetchBlock(ctx, tenantID, uuid.New())
	assert.Error(t, err, "a tenant that holds another block fetched a block that does not exist")
}

// A block of another tenant is not found (docs/go-guide.md, section 9).
func (s storageSuite) testFetchBlockOtherTenantNotFound(t *testing.T) {
	store := s.newStore(t)
	ctx := context.Background()
	tenantA, tenantB, tenantC := uuid.New(), uuid.New(), uuid.New()
	blockA := writeBlock(t, store, tenantA)
	writeBlock(t, store, tenantB)

	got, err := store.FetchBlock(ctx, tenantA, blockA.ID)
	require.NoError(t, err, "tenant A cannot fetch its own block, so the cases below prove nothing")
	require.Equal(t, blockA.ID, got.ID)

	_, err = store.FetchBlock(ctx, tenantB, blockA.ID)
	assert.Error(t, err, "tenant B, which holds a block of its own, fetched tenant A's block")

	_, err = store.FetchBlock(ctx, tenantC, blockA.ID)
	assert.Error(t, err, "tenant C, which holds no block, fetched tenant A's block")
}

// A fetch with no filter returns every block of the tenant, whole, and no
// block of another tenant (docs/go-guide.md, section 9). The export reads
// its chains this way. The order is not checked: the interface does not
// state one.
func (s storageSuite) testFetchBlocksOnlyOwnTenant(t *testing.T) {
	store := s.newStore(t)
	ctx := context.Background()
	tenantA, tenantB := uuid.New(), uuid.New()

	var wantA []storage.Block
	for range 3 {
		wantA = append(wantA, writeBlock(t, store, tenantA))
	}
	blockB := writeBlock(t, store, tenantB)

	gotA, err := store.FetchBlocks(ctx, tenantA, storage.FetchOptions{})
	require.NoError(t, err)
	assert.ElementsMatch(t, wantA, gotA)

	gotB, err := store.FetchBlocks(ctx, tenantB, storage.FetchOptions{})
	require.NoError(t, err)
	assert.Equal(t, []storage.Block{blockB}, gotB)

	gotC, err := store.FetchBlocks(ctx, uuid.New(), storage.FetchOptions{})
	require.NoError(t, err)
	assert.Empty(t, gotC, "a tenant that holds no block got blocks")
}

// BlockIDs keeps only the blocks with those IDs. An ID that the tenant does
// not hold adds nothing.
func (s storageSuite) testFetchBlocksByIDs(t *testing.T) {
	store := s.newStore(t)
	ctx := context.Background()
	tenantID := uuid.New()

	var ids []uuid.UUID
	for range 3 {
		ids = append(ids, writeBlock(t, store, tenantID).ID)
	}

	one, err := store.FetchBlocks(ctx, tenantID, storage.FetchOptions{BlockIDs: ids[:1]})
	require.NoError(t, err)
	assert.Equal(t, ids[:1], blockIDs(one))

	two, err := store.FetchBlocks(ctx, tenantID, storage.FetchOptions{BlockIDs: ids[:2]})
	require.NoError(t, err)
	assert.ElementsMatch(t, ids[:2], blockIDs(two))

	withUnknown, err := store.FetchBlocks(ctx, tenantID, storage.FetchOptions{BlockIDs: []uuid.UUID{ids[0], uuid.New()}})
	require.NoError(t, err)
	assert.Equal(t, ids[:1], blockIDs(withUnknown))
}

// Limit caps the number of blocks, with and without BlockIDs, and each block
// comes back whole. Which blocks are returned is not checked: the interface does not state an order.
func (s storageSuite) testFetchBlocksLimit(t *testing.T) {
	store := s.newStore(t)
	ctx := context.Background()
	tenantID := uuid.New()

	var written []storage.Block
	for range 3 {
		written = append(written, writeBlock(t, store, tenantID))
	}

	limited, err := store.FetchBlocks(ctx, tenantID, storage.FetchOptions{Limit: 1})
	require.NoError(t, err)
	require.Len(t, limited, 1)
	assert.Contains(t, written, limited[0])

	limitedByID, err := store.FetchBlocks(ctx, tenantID, storage.FetchOptions{BlockIDs: blockIDs(written), Limit: 2})
	require.NoError(t, err)
	require.Len(t, limitedByID, 2)
	assert.Subset(t, written, limitedByID)
}

// A fetch by block ID never returns another tenant's block
// (docs/go-guide.md, section 9).
func (s storageSuite) testFetchBlocksByIDOtherTenantEmpty(t *testing.T) {
	store := s.newStore(t)
	ctx := context.Background()
	tenantA, tenantB := uuid.New(), uuid.New()
	blockA := writeBlock(t, store, tenantA)
	blockB := writeBlock(t, store, tenantB)

	fetchBlockA := func(tenantID uuid.UUID) []storage.Block {
		blocks, err := store.FetchBlocks(ctx, tenantID, storage.FetchOptions{BlockIDs: []uuid.UUID{blockA.ID}})
		require.NoError(t, err)
		return blocks
	}

	owned := fetchBlockA(tenantA)
	require.Len(t, owned, 1, "tenant A cannot fetch its own block, so the cases below prove nothing")
	require.Equal(t, blockA, owned[0])
	assert.Empty(t, fetchBlockA(tenantB), "tenant B, which holds a block of its own, fetched tenant A's block")
	assert.Empty(t, fetchBlockA(uuid.New()), "a tenant that holds no block fetched tenant A's block")

	// Tenant B's own block comes first, so the fetch goes on to tenant A's ID after a match.
	mixed, err := store.FetchBlocks(ctx, tenantB, storage.FetchOptions{BlockIDs: []uuid.UUID{blockB.ID, blockA.ID}, Limit: 2})
	require.NoError(t, err)
	require.Len(t, mixed, 1, "tenant B asked for its own block and tenant A's, and must get only its own")
	assert.Equal(t, blockB.ID, mixed[0].ID)
}
