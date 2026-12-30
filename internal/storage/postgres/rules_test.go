package postgres_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/google/uuid"
	domainrules "github.com/kurisu1024/ledgerly/internal/rules"
	"github.com/kurisu1024/ledgerly/internal/storage"
	"github.com/kurisu1024/ledgerly/internal/storage/postgres"
	"github.com/kurisu1024/ledgerly/internal/storage/storagetest"
	"github.com/stretchr/testify/require"
)

func newTestRule(tenantID uuid.UUID) domainrules.Rule {
	return domainrules.Rule{
		ID:            uuid.New(),
		TenantID:      tenantID,
		SchemaVersion: domainrules.SchemaVersion,
		EventType:     "project.delete",
		LevelAtLeast:  "error",
	}
}

// The rules of storage.RuleStore are in package storagetest. Each case gets
// its own schema from newTestPool, and is skipped without LEDGERLY_TEST_DSN.
//
// MutateRules/ConcurrentCallsAllLand is the case that needs the per-tenant
// pg_advisory_xact_lock: SELECT ... FOR UPDATE locks nothing for a tenant
// with no rows.
func TestRuleStore(t *testing.T) {
	storagetest.RunRuleStore(t, func(t *testing.T) storage.RuleStore { return postgres.NewRules(newTestPool(t)) })
}

func TestRules(t *testing.T) {
	t.Run("MutateCommitRoundTrip", testRulesMutateCommitRoundTrip)
	t.Run("MutateAbortsOnFnError", testRulesMutateAbortsOnFnError)
	t.Run("CrossTenantNotFound", testRulesCrossTenantNotFound)
	t.Run("ConcurrentFreshTenantCreatesSerialize", testRulesConcurrentFreshTenantCreatesSerialize)
}

func testRulesMutateCommitRoundTrip(t *testing.T) {
	pool := newTestPool(t)
	store := postgres.NewRules(pool)
	ctx := context.Background()
	tenantID := uuid.New()

	rule := newTestRule(tenantID)
	committed, err := store.MutateRules(ctx, tenantID, func(current []domainrules.Rule) ([]domainrules.Rule, error) {
		return append(current, rule), nil
	})
	require.NoError(t, err, "MutateRules: %v", err)
	require.Len(t, committed, 1, "expected MutateRules to return the committed rule set, got %+v", committed)
	require.Equal(t, rule.ID, committed[0].ID,
		"expected MutateRules to return the committed rule set, got %+v", committed)

	got, err := store.ListRules(ctx, tenantID)
	require.NoError(t, err, "ListRules: %v", err)
	require.Len(t, got, 1, "expected ListRules to reflect the committed mutation, got %+v", got)
	require.Equal(t, rule.ID, got[0].ID, "expected ListRules to reflect the committed mutation, got %+v", got)

	fetched, err := store.GetRule(ctx, tenantID, rule.ID)
	require.NoError(t, err, "GetRule: %v", err)
	require.Equal(t, rule.ID, fetched.ID, "GetRule returned unexpected rule: %+v", fetched)
	require.Equal(t, rule.EventType, fetched.EventType, "GetRule returned unexpected rule: %+v", fetched)
}

func testRulesMutateAbortsOnFnError(t *testing.T) {
	pool := newTestPool(t)
	store := postgres.NewRules(pool)
	ctx := context.Background()
	tenantID := uuid.New()

	original := newTestRule(tenantID)
	_, err := store.MutateRules(ctx, tenantID, func(current []domainrules.Rule) ([]domainrules.Rule, error) {
		return append(current, original), nil
	})
	require.NoError(t, err, "seeding MutateRules: %v", err)

	wantErr := fmt.Errorf("simulated audit enqueue failure")
	_, err = store.MutateRules(ctx, tenantID, func(current []domainrules.Rule) ([]domainrules.Rule, error) {
		return []domainrules.Rule{newTestRule(tenantID)}, wantErr
	})
	require.Error(t, err, "expected MutateRules to propagate fn's error")

	got, err := store.ListRules(ctx, tenantID)
	require.NoError(t, err, "ListRules: %v", err)
	require.Len(t, got, 1, "expected store unchanged after aborted mutation, got %+v", got)
	require.Equal(t, original.ID, got[0].ID, "expected store unchanged after aborted mutation, got %+v", got)
}

func testRulesCrossTenantNotFound(t *testing.T) {
	pool := newTestPool(t)
	store := postgres.NewRules(pool)
	ctx := context.Background()

	tenantA := uuid.New()
	tenantB := uuid.New()
	ruleA := newTestRule(tenantA)

	_, err := store.MutateRules(ctx, tenantA, func(current []domainrules.Rule) ([]domainrules.Rule, error) {
		return append(current, ruleA), nil
	})
	require.NoError(t, err, "MutateRules tenant A: %v", err)

	_, err = store.GetRule(ctx, tenantB, ruleA.ID)
	require.Error(t, err, "expected GetRule to report not-found for tenant B fetching tenant A's rule")

	gotB, err := store.ListRules(ctx, tenantB)
	require.NoError(t, err, "ListRules tenant B: %v", err)
	require.Empty(t, gotB, "expected tenant B to see no rules, got %+v", gotB)
}

// TestRules/ConcurrentFreshTenantCreatesSerialize pins the per-tenant
// pg_advisory_xact_lock: for a brand-new tenant with zero existing rows,
// `SELECT ... FOR UPDATE` locks nothing, so without an explicit advisory
// lock, concurrent MutateRules calls would race read-modify-write and lose
// updates. Every one of n concurrent creates must land.
func testRulesConcurrentFreshTenantCreatesSerialize(t *testing.T) {
	pool := newTestPool(t)
	store := postgres.NewRules(pool)
	ctx := context.Background()
	tenantID := uuid.New()

	const n = 20
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.MutateRules(ctx, tenantID, func(current []domainrules.Rule) ([]domainrules.Rule, error) {
				return append(current, newTestRule(tenantID)), nil
			})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		require.NoError(t, err, "MutateRules: %v", err)
	}

	got, err := store.ListRules(ctx, tenantID)
	require.NoError(t, err, "ListRules: %v", err)
	require.Len(t, got, n,
		"expected %d rules after %d concurrent fresh-tenant creates, got %d (lost update — advisory lock missing?)", n, n, len(got))
}
