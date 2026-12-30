package memory_test

import (
	"testing"

	"github.com/kurisu1024/ledgerly/internal/storage"
	"github.com/kurisu1024/ledgerly/internal/storage/memory"
	"github.com/kurisu1024/ledgerly/internal/storage/storagetest"
)

// The rules of storage.Storage are in package storagetest. A test that is
// true for the memory backend only goes below this one.
func TestStorage(t *testing.T) {
	storagetest.RunStorage(t, func(*testing.T) storage.Storage { return memory.New() })
}
