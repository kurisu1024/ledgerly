package memory_test

import (
	"testing"

	"github.com/kurisu1024/ledgerly/internal/storage"
	"github.com/kurisu1024/ledgerly/internal/storage/memory"
	"github.com/kurisu1024/ledgerly/internal/storage/storagetest"
)

// The rules of storage.RuleStore are in package storagetest.
func TestRuleStore(t *testing.T) {
	storagetest.RunRuleStore(t, func(*testing.T) storage.RuleStore { return memory.NewRules() })
}
