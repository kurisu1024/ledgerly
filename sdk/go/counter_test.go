package ledgerly_test

import (
	"os"
	"path/filepath"
	"testing"

	ledgerly "github.com/kurisu1024/ledgerly/sdk/go"
	"github.com/stretchr/testify/require"
)

func openCounterFile(t *testing.T) *os.File {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(t.TempDir(), "counter"), os.O_CREATE|os.O_RDWR, 0o600)
	require.NoError(t, err, "opening counter file: %v", err)
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestCounter(t *testing.T) {
	t.Run("FreshFileReadsZero", testCounterFreshFileReadsZero)
	t.Run("LastWriteWinsIncludingLowerValues", testCounterLastWriteWinsIncludingLowerValues)
	t.Run("TornWriteResumesFromPreviousDurableValue", testCounterTornWriteResumesFromPreviousDurableValue)
	t.Run("GarbledFileFailsLoudly", testCounterGarbledFileFailsLoudly)
	t.Run("ShortPartialFileFailsLoudly", testCounterShortPartialFileFailsLoudly)
}

func testCounterFreshFileReadsZero(t *testing.T) {
	f := openCounterFile(t)

	got, err := ledgerly.ReadCounter(f)
	require.NoError(t, err, "readCounter on a fresh file: %v", err)
	require.Equal(t, uint64(0), got, "expected a genuinely-empty counter file to read as 0, got %d", got)
}

func testCounterLastWriteWinsIncludingLowerValues(t *testing.T) {
	// The buffer cursor legitimately rewinds (reset to 0 on compaction), so
	// the counter must return the LAST durably written value, not the max.
	f := openCounterFile(t)

	for _, v := range []uint64{100, 250, 0, 7} {
		err := ledgerly.WriteCounter(f, v)
		require.NoError(t, err, "writeCounter(%d): %v", v, err)
		got, err := ledgerly.ReadCounter(f)
		require.NoError(t, err, "readCounter after writing %d: %v", v, err)
		require.Equal(t, v, got, "expected the last written value %d, got %d", v, got)
	}
}

func testCounterTornWriteResumesFromPreviousDurableValue(t *testing.T) {
	// A torn write may leave the slot being written garbled — including as
	// a plausible-looking smaller decimal. The checksum must reject it and
	// the read must fall back to the other slot's (previous, safe) value,
	// never silently parse the garbled number.
	f := openCounterFile(t)

	err := ledgerly.WriteCounter(f, 1000) // gen 1 → slot 1
	require.NoError(t, err, "writeCounter(1000): %v", err)
	err = ledgerly.WriteCounter(f, 2000) // gen 2 → slot 0
	require.NoError(t, err, "writeCounter(2000): %v", err)

	// Tear the newest slot (slot 0): splice a smaller decimal over the
	// value field without updating the checksum.
	torn := []byte("00000000000000000005")
	_, err = f.WriteAt(torn, ledgerly.CounterFieldWidth+1)
	require.NoError(t, err, "simulating torn write: %v", err)

	got, err := ledgerly.ReadCounter(f)
	require.NoError(t, err, "readCounter after torn write: %v", err)
	require.NotEqual(t, uint64(5), got,
		"readCounter silently parsed the garbled (rewound) value 5 from a torn write")
	require.Equal(t, uint64(1000), got, "expected the previous durable value 1000 after a torn write, got %d", got)
}

func testCounterGarbledFileFailsLoudly(t *testing.T) {
	f := openCounterFile(t)
	_, err := f.WriteAt([]byte("total garbage, definitely not a counter record\n"), 0)
	require.NoError(t, err, "seeding garbage: %v", err)

	_, err = ledgerly.ReadCounter(f)
	require.Error(t, err, "expected a non-empty counter file with no valid slot to fail loudly, got nil error")
}

func testCounterShortPartialFileFailsLoudly(t *testing.T) {
	f := openCounterFile(t)
	_, err := f.WriteAt([]byte("0000000000"), 0)
	require.NoError(t, err, "seeding partial slot: %v", err)

	_, err = ledgerly.ReadCounter(f)
	require.Error(t, err, "expected a short, partial counter file to fail loudly, got nil error")
}

func TestSequencerCorruptReservationFileFailsLoudlyOnOpen(t *testing.T) {
	dir := t.TempDir()
	err := os.WriteFile(filepath.Join(dir, ledgerly.SeqReserveFile), []byte("87 bogus bytes pretending to be a reservation"), 0o600)
	require.NoError(t, err, "seeding corrupt reservation file: %v", err)

	_, err = ledgerly.OpenSequencer(dir, testBlockSize)
	require.Error(t, err,
		"expected openSequencer to fail loudly on a corrupt reservation file (a silent rewind would duplicate sequence numbers), got nil error")
}

func TestBufferCorruptCursorFileFailsLoudlyOnOpen(t *testing.T) {
	dir := t.TempDir()
	err := os.WriteFile(filepath.Join(dir, ledgerly.CursorFile), []byte("not a cursor"), 0o600)
	require.NoError(t, err, "seeding corrupt cursor file: %v", err)

	_, err = ledgerly.OpenBuffer(dir)
	require.Error(t, err, "expected openBuffer to fail loudly on a corrupt replay cursor, got nil error")
}
