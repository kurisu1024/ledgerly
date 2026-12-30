package postgres_test

import (
	"testing"

	"github.com/kurisu1024/ledgerly/internal/storage"
	"github.com/kurisu1024/ledgerly/internal/storage/postgres"
	"github.com/kurisu1024/ledgerly/internal/storage/storagetest"
)

// The rules of storage.RuleStore are in package storagetest. Each case gets
// its own schema from newTestPool, and is skipped without LEDGERLY_TEST_DSN.
//
// MutateRules/ConcurrentCallsAllLand is the case that needs the per-tenant
// pg_advisory_xact_lock: SELECT ... FOR UPDATE locks nothing for a tenant
// with no rows.
func TestRuleStore(t *testing.T) {
	storagetest.RunRuleStore(t, func(t *testing.T) storage.RuleStore { return postgres.NewRules(newTestPool(t)) })
}
