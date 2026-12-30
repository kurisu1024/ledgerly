package memory_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/kurisu1024/ledgerly/internal/rules"
	"github.com/kurisu1024/ledgerly/internal/storage"
	"github.com/kurisu1024/ledgerly/internal/storage/memory"
	"github.com/kurisu1024/ledgerly/internal/storage/storagetest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newRule(tenantID uuid.UUID) rules.Rule {
	return rules.Rule{
		ID:            uuid.New(),
		TenantID:      tenantID,
		SchemaVersion: rules.SchemaVersion,
		EventType:     "project.delete",
		LevelAtLeast:  "error",
	}
}

// The rules of storage.RuleStore are in package storagetest.
func TestRuleStore(t *testing.T) {
	storagetest.RunRuleStore(t, func(*testing.T) storage.RuleStore { return memory.NewRules() })
}

func TestRules(t *testing.T) {
	t.Run("TenantIsolation", testRulesTenantIsolation)
	t.Run("MutateAbortsOnFnError", testRulesMutateAbortsOnFnError)
	t.Run("MutateRace", testRulesMutateRace)
}

func testRulesTenantIsolation(t *testing.T) {
	t.Log("\tGiven an in-memory rule store")
	store := memory.NewRules()
	ctx := context.Background()

	tenantA := uuid.New()
	tenantB := uuid.New()
	ruleA := newRule(tenantA)
	ruleB := newRule(tenantB)

	t.Log("\tWhen writing rules for two tenants")
	_, err := store.MutateRules(ctx, tenantA, func(current []rules.Rule) ([]rules.Rule, error) {
		return append(current, ruleA), nil
	})
	require.NoError(t, err, "MutateRules for tenant A: %v", err)
	_, err = store.MutateRules(ctx, tenantB, func(current []rules.Rule) ([]rules.Rule, error) {
		return append(current, ruleB), nil
	})
	require.NoError(t, err, "MutateRules for tenant B: %v", err)

	t.Log("\tThen each tenant only sees its own rules")
	gotA, err := store.ListRules(ctx, tenantA)
	require.NoError(t, err, "ListRules tenant A: %v", err)
	require.Len(t, gotA, 1, "Expected tenant A to see exactly its own rule, got %+v", gotA)
	require.Equal(t, ruleA.ID, gotA[0].ID, "Expected tenant A to see exactly its own rule, got %+v", gotA)

	gotB, err := store.ListRules(ctx, tenantB)
	require.NoError(t, err, "ListRules tenant B: %v", err)
	require.Len(t, gotB, 1, "Expected tenant B to see exactly its own rule, got %+v", gotB)
	require.Equal(t, ruleB.ID, gotB[0].ID, "Expected tenant B to see exactly its own rule, got %+v", gotB)

	_, err = store.GetRule(ctx, tenantA, ruleB.ID)
	require.Error(t, err, "Expected tenant A GetRule on tenant B's rule to fail")
	t.Logf("\t%s\tTenants correctly isolated", pass)
}

func testRulesMutateAbortsOnFnError(t *testing.T) {
	t.Log("\tGiven a tenant with an existing rule")
	store := memory.NewRules()
	ctx := context.Background()
	tenantID := uuid.New()
	original := newRule(tenantID)

	_, err := store.MutateRules(ctx, tenantID, func(current []rules.Rule) ([]rules.Rule, error) {
		return append(current, original), nil
	})
	require.NoError(t, err, "seeding MutateRules: %v", err)

	t.Log("\tWhen a mutation's fn errors (simulating a full audit queue)")
	wantErr := fmt.Errorf("simulated audit enqueue failure")
	_, err = store.MutateRules(ctx, tenantID, func(current []rules.Rule) ([]rules.Rule, error) {
		return []rules.Rule{newRule(tenantID)}, wantErr
	})
	require.Error(t, err, "Expected MutateRules to propagate fn's error")

	t.Log("\tThen the store must be unchanged")
	got, err := store.ListRules(ctx, tenantID)
	require.NoError(t, err, "ListRules: %v", err)
	require.Len(t, got, 1, "Expected store unchanged after fn error, got %+v", got)
	require.Equal(t, original.ID, got[0].ID, "Expected store unchanged after fn error, got %+v", got)
	t.Logf("\t%s\tStore left unchanged after aborted mutation", pass)
}

func testRulesMutateRace(t *testing.T) {
	// Run with -race to prove MutateRules is safe for concurrent callers.
	store := memory.NewRules()
	ctx := context.Background()
	tenantID := uuid.New()

	const n = 50
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.MutateRules(ctx, tenantID, func(current []rules.Rule) ([]rules.Rule, error) {
				return append(current, newRule(tenantID)), nil
			})
			assert.NoError(t, err, "MutateRules: %v", err)
		}()
	}
	wg.Wait()

	got, err := store.ListRules(ctx, tenantID)
	require.NoError(t, err, "ListRules: %v", err)
	require.Len(t, got, n, "expected %d rules after %d concurrent mutations, got %d", n, n, len(got))
}
