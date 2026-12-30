package storagetest

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kurisu1024/ledgerly/internal/rules"
	"github.com/kurisu1024/ledgerly/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// RunRuleStore checks the rules of storage.RuleStore against one backend.
//
// newStore returns an empty store. RunRuleStore calls it once for each case
// with that case's t, so newStore may skip the case or register a cleanup.
func RunRuleStore(t *testing.T, newStore func(t *testing.T) storage.RuleStore) {
	s := ruleStoreSuite{newStore: newStore}

	t.Run("ListRules", func(t *testing.T) {
		t.Run("OnlyOwnTenant", s.testListRulesOnlyOwnTenant)
	})
	t.Run("GetRule", func(t *testing.T) {
		t.Run("OtherTenantNotFound", s.testGetRuleOtherTenantNotFound)
	})
	t.Run("MutateRules", func(t *testing.T) {
		t.Run("CommitsResult", s.testMutateRulesCommitsResult)
		t.Run("ResultReplacesCurrentSet", s.testMutateRulesResultReplacesCurrentSet)
		t.Run("FnErrorAborts", s.testMutateRulesFnErrorAborts)
		t.Run("ConcurrentCallsAllLand", s.testMutateRulesConcurrentCallsAllLand)
	})
}

// ruleStoreSuite carries newStore to the cases, as storageSuite does.
type ruleStoreSuite struct {
	newStore func(t *testing.T) storage.RuleStore
}

func newRule(tenantID uuid.UUID) rules.Rule {
	return rules.Rule{
		ID:            uuid.New(),
		TenantID:      tenantID,
		SchemaVersion: rules.SchemaVersion,
		EventType:     "project.delete",
		LevelAtLeast:  "error",
	}
}

// addRule appends a new rule to the tenant's set and returns it.
func addRule(t *testing.T, store storage.RuleStore, tenantID uuid.UUID) rules.Rule {
	t.Helper()
	rule := newRule(tenantID)
	_, err := store.MutateRules(context.Background(), tenantID, func(current []rules.Rule) ([]rules.Rule, error) {
		return append(current, rule), nil
	})
	require.NoError(t, err)
	return rule
}

func ruleIDs(rs []rules.Rule) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(rs))
	for _, r := range rs {
		ids = append(ids, r.ID)
	}
	return ids
}

// A tenant lists its own rules and no rule of another tenant. A tenant with
// no rules gets an empty list and no error.
func (s ruleStoreSuite) testListRulesOnlyOwnTenant(t *testing.T) {
	store := s.newStore(t)
	ctx := context.Background()
	tenantA, tenantB := uuid.New(), uuid.New()
	ruleA := addRule(t, store, tenantA)
	ruleB := addRule(t, store, tenantB)

	gotA, err := store.ListRules(ctx, tenantA)
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{ruleA.ID}, ruleIDs(gotA))

	gotB, err := store.ListRules(ctx, tenantB)
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{ruleB.ID}, ruleIDs(gotB))

	gotC, err := store.ListRules(ctx, uuid.New())
	require.NoError(t, err, "a tenant with no rules must get an empty list, not an error")
	assert.Empty(t, gotC)
}

// A rule of another tenant is not found (docs/go-guide.md, section 9).
func (s ruleStoreSuite) testGetRuleOtherTenantNotFound(t *testing.T) {
	store := s.newStore(t)
	ctx := context.Background()
	tenantA, tenantB := uuid.New(), uuid.New()
	ruleA := addRule(t, store, tenantA)
	ruleB := addRule(t, store, tenantB)

	got, err := store.GetRule(ctx, tenantA, ruleA.ID)
	require.NoError(t, err, "tenant A cannot get its own rule, so the cases below prove nothing")
	require.Equal(t, ruleA.ID, got.ID)

	_, err = store.GetRule(ctx, tenantB, ruleA.ID)
	assert.Error(t, err, "tenant B, which holds a rule of its own, got tenant A's rule")

	// Rule B was written last, so this fails for a store that keeps the
	// last written rules without their tenant.
	_, err = store.GetRule(ctx, tenantA, ruleB.ID)
	assert.Error(t, err, "tenant A got tenant B's rule, which was written last")

	_, err = store.GetRule(ctx, uuid.New(), ruleA.ID)
	assert.Error(t, err, "a tenant that holds no rule got tenant A's rule")
}

// MutateRules stores what fn returns and returns the same set. ListRules
// and GetRule then give the stored rule back with every field unchanged.
func (s ruleStoreSuite) testMutateRulesCommitsResult(t *testing.T) {
	store := s.newStore(t)
	ctx := context.Background()
	tenantID := uuid.New()
	rule := newRule(tenantID)
	rule.Fields = []rules.FieldCond{{Key: "env", Op: rules.OpEquals, Value: "prod"}}
	rule.CreatedAt = time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)
	rule.UpdatedAt = rule.CreatedAt.Add(time.Hour)

	committed, err := store.MutateRules(ctx, tenantID, func(current []rules.Rule) ([]rules.Rule, error) {
		return append(current, rule), nil
	})
	require.NoError(t, err)
	assert.Equal(t, []rules.Rule{rule}, committed)

	listed, err := store.ListRules(ctx, tenantID)
	require.NoError(t, err)
	assert.Equal(t, []rules.Rule{rule}, listed)

	fetched, err := store.GetRule(ctx, tenantID, rule.ID)
	require.NoError(t, err)
	assert.Equal(t, rule, fetched)
}

// fn gets the tenant's current rules, and what fn returns becomes the whole
// set: a rule that fn leaves out is gone, and an empty result leaves none.
func (s ruleStoreSuite) testMutateRulesResultReplacesCurrentSet(t *testing.T) {
	store := s.newStore(t)
	ctx := context.Background()
	tenantID := uuid.New()
	first := addRule(t, store, tenantID)
	second := newRule(tenantID)

	var seen []rules.Rule
	_, err := store.MutateRules(ctx, tenantID, func(current []rules.Rule) ([]rules.Rule, error) {
		seen = current
		return []rules.Rule{second}, nil
	})
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{first.ID}, ruleIDs(seen), "fn did not get the tenant's current rules")

	listed, err := store.ListRules(ctx, tenantID)
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{second.ID}, ruleIDs(listed))

	_, err = store.GetRule(ctx, tenantID, first.ID)
	assert.Error(t, err, "a rule that fn left out is still stored")

	_, err = store.MutateRules(ctx, tenantID, func([]rules.Rule) ([]rules.Rule, error) {
		return nil, nil
	})
	require.NoError(t, err)
	listed, err = store.ListRules(ctx, tenantID)
	require.NoError(t, err)
	assert.Empty(t, listed, "the tenant's last rule is still stored")
}

// When fn fails, MutateRules returns fn's error and stores nothing. The
// HTTP handlers pick the status from that error, and ADR-0002 forbids a
// rule change without its audit event.
func (s ruleStoreSuite) testMutateRulesFnErrorAborts(t *testing.T) {
	store := s.newStore(t)
	ctx := context.Background()
	tenantID := uuid.New()
	original := addRule(t, store, tenantID)

	errFn := errors.New("simulated audit enqueue failure")
	_, err := store.MutateRules(ctx, tenantID, func([]rules.Rule) ([]rules.Rule, error) {
		return []rules.Rule{newRule(tenantID)}, errFn
	})
	assert.ErrorIs(t, err, errFn)

	listed, err := store.ListRules(ctx, tenantID)
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{original.ID}, ruleIDs(listed), "the store changed although fn failed")
}

// Concurrent mutations for one tenant run one after another, so none is
// lost. The tenant starts with no rules: a store that only locks the rows
// it finds has nothing to lock then. Run with -race.
func (s ruleStoreSuite) testMutateRulesConcurrentCallsAllLand(t *testing.T) {
	store := s.newStore(t)
	ctx := context.Background()
	tenantID := uuid.New()

	const callers = 50
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			_, errs[i] = store.MutateRules(ctx, tenantID, func(current []rules.Rule) ([]rules.Rule, error) {
				return append(current, newRule(tenantID)), nil
			})
		})
	}
	wg.Wait()

	for _, err := range errs {
		require.NoError(t, err)
	}
	listed, err := store.ListRules(ctx, tenantID)
	require.NoError(t, err)
	assert.Len(t, listed, callers, "a concurrent mutation was lost")
}
