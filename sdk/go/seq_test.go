package ledgerly_test

import (
	"sync"
	"testing"

	ledgerly "github.com/kurisu1024/ledgerly/sdk/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testBlockSize = 8

func TestSequencer(t *testing.T) {
	t.Run("FreshDirStartsAtOne", testSequencerFreshDirStartsAtOne)
	t.Run("SequentialAllocIncrements", testSequencerSequentialAllocIncrements)
	t.Run("CleanCloseExactResume", testSequencerCleanCloseExactResume)
	t.Run("CrashResumeGapBoundedByBlockSize", testSequencerCrashResumeGapBoundedByBlockSize)
	t.Run("ConcurrentAllocNoDuplicates", testSequencerConcurrentAllocNoDuplicates)
}

func testSequencerFreshDirStartsAtOne(t *testing.T) {
	dir := t.TempDir()

	s, err := ledgerly.OpenSequencer(dir, testBlockSize)
	require.NoError(t, err, "openSequencer on fresh dir: %v", err)

	got, err := s.Next()
	require.NoError(t, err, "next(): %v", err)
	require.Equal(t, uint64(1), got, "expected the first sequence number on a fresh dir to be 1, got %d", got)
}

func testSequencerSequentialAllocIncrements(t *testing.T) {
	dir := t.TempDir()
	s, err := ledgerly.OpenSequencer(dir, testBlockSize)
	require.NoError(t, err, "openSequencer: %v", err)

	var prev uint64
	for i := 0; i < 5; i++ {
		got, err := s.Next()
		require.NoError(t, err, "next() call %d: %v", i, err)
		if i > 0 {
			require.Equal(t, prev+1, got, "call %d: expected %d, got %d", i, prev+1, got)
		}
		prev = got
	}
}

func testSequencerCleanCloseExactResume(t *testing.T) {
	dir := t.TempDir()
	s, err := ledgerly.OpenSequencer(dir, testBlockSize)
	require.NoError(t, err, "openSequencer: %v", err)

	var last uint64
	for i := 0; i < 3; i++ {
		last, err = s.Next()
		require.NoError(t, err, "next(): %v", err)
	}
	err = s.Close()
	require.NoError(t, err, "close(): %v", err)

	reopened, err := ledgerly.OpenSequencer(dir, testBlockSize)
	require.NoError(t, err, "re-openSequencer: %v", err)
	got, err := reopened.Next()
	require.NoError(t, err, "next() after clean close/reopen: %v", err)
	require.Equal(t, last+1, got, "expected exact resume at %d after a clean close, got %d", last+1, got)
}

func testSequencerCrashResumeGapBoundedByBlockSize(t *testing.T) {
	dir := t.TempDir()
	s, err := ledgerly.OpenSequencer(dir, testBlockSize)
	require.NoError(t, err, "openSequencer: %v", err)

	var last uint64
	for i := 0; i < 3; i++ {
		last, err = s.Next()
		require.NoError(t, err, "next(): %v", err)
	}
	// Simulate a crash: no close() call, counter dropped without a
	// checkpoint of the exact last-issued value.

	reopened, err := ledgerly.OpenSequencer(dir, testBlockSize)
	require.NoError(t, err, "re-openSequencer after simulated crash: %v", err)
	got, err := reopened.Next()
	require.NoError(t, err, "next() after crash resume: %v", err)

	require.Greater(t, got, last,
		"expected crash resume to never reuse a sequence number: last issued %d, resumed at %d", last, got)
	gap := got - last - 1
	require.LessOrEqual(t, gap, uint64(testBlockSize),
		"expected the crash-resume gap to be bounded by the reservation block size %d, got gap %d (resumed at %d, last %d)", testBlockSize, gap, got, last)
}

func testSequencerConcurrentAllocNoDuplicates(t *testing.T) {
	dir := t.TempDir()
	s, err := ledgerly.OpenSequencer(dir, testBlockSize)
	require.NoError(t, err, "openSequencer: %v", err)

	const goroutines = 20
	const perGoroutine = 25
	total := goroutines * perGoroutine

	results := make(chan uint64, total)
	var wg sync.WaitGroup
	wg.Add(goroutines)
	for range goroutines {
		go func() {
			defer wg.Done()
			for range perGoroutine {
				got, err := s.Next()
				if !assert.NoError(t, err, "next(): %v", err) {
					return
				}
				results <- got
			}
		}()
	}
	wg.Wait()
	close(results)

	seen := make(map[uint64]bool, total)
	for got := range results {
		require.False(t, seen[got], "sequence number %d allocated more than once under concurrent access", got)
		seen[got] = true
	}
	require.Len(t, seen, total, "expected %d unique sequence numbers, got %d", total, len(seen))
}
