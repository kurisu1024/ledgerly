package postgres_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/kurisu1024/ledgerly/internal/storage/postgres"
	"github.com/stretchr/testify/require"
)

// TestAdvisoryLockKeys pins the derivation of the two-arg
// pg_advisory_xact_lock(int, int) keys from the tenant UUID: deterministic,
// and sensitive to both halves of the UUID, so all 128 bits of the tenant ID
// feed the advisory-lock keyspace.
func TestAdvisoryLockKeys(t *testing.T) {
	id := uuid.MustParse("01234567-89ab-cdef-0123-456789abcdef")

	k1a, k2a := postgres.AdvisoryLockKeys(id)
	k1b, k2b := postgres.AdvisoryLockKeys(id)
	require.Equal(t, k1a, k1b, "advisoryLockKeys not deterministic: (%d,%d) vs (%d,%d)", k1a, k2a, k1b, k2b)
	require.Equal(t, k2a, k2b, "advisoryLockKeys not deterministic: (%d,%d) vs (%d,%d)", k1a, k2a, k1b, k2b)

	// Flip a bit in the high 64 bits only: first key must change, second
	// must not (it is derived exclusively from the low half).
	hiFlip := id
	hiFlip[0] ^= 0x01
	h1, h2 := postgres.AdvisoryLockKeys(hiFlip)
	require.NotEqual(t, k1a, h1, "flipping the high half did not change key1: %d", h1)
	require.Equal(t, k2a, h2, "flipping the high half changed key2: got %d, want %d", h2, k2a)

	// Flip a bit in the low 64 bits only: second key must change, first
	// must not.
	loFlip := id
	loFlip[15] ^= 0x01
	l1, l2 := postgres.AdvisoryLockKeys(loFlip)
	require.NotEqual(t, k2a, l2, "flipping the low half did not change key2: %d", l2)
	require.Equal(t, k1a, l1, "flipping the low half changed key1: got %d, want %d", l1, k1a)
}
