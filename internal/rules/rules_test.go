package rules_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kurisu1024/ledgerly/internal/rules"
	"github.com/stretchr/testify/require"
)

func validRule() rules.Rule {
	return rules.Rule{
		ID:            uuid.New(),
		TenantID:      uuid.New(),
		SchemaVersion: rules.SchemaVersion,
		EventType:     "project.delete",
		Fields: []rules.FieldCond{
			{Key: "actor.type", Op: rules.OpEquals, Value: "user"},
		},
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
}

func TestValidate(t *testing.T) {
	t.Run("AcceptsFieldCondition", testValidateAcceptsFieldCondition)
	t.Run("AcceptsLevelAtLeastOnly", testValidateAcceptsLevelAtLeastOnly)
	t.Run("RejectsMissingEventType", testValidateRejectsMissingEventType)
	t.Run("RejectsNoConditions", testValidateRejectsNoConditions)
	t.Run("RejectsUnknownSchemaVersion", testValidateRejectsUnknownSchemaVersion)
	t.Run("RejectsUnknownFieldOp", testValidateRejectsUnknownFieldOp)
	t.Run("RejectsEqualsWithEmptyValue", testValidateRejectsEqualsWithEmptyValue)
	t.Run("Bounds", testValidateBounds)
}

func testValidateAcceptsFieldCondition(t *testing.T) {
	err := rules.Validate(validRule())
	require.NoError(t, err, "expected valid rule to pass, got %v", err)
}

func testValidateAcceptsLevelAtLeastOnly(t *testing.T) {
	r := validRule()
	r.Fields = nil
	r.LevelAtLeast = "error"
	err := rules.Validate(r)
	require.NoError(t, err, "expected valid rule to pass, got %v", err)
}

func testValidateRejectsMissingEventType(t *testing.T) {
	r := validRule()
	r.EventType = ""
	require.Error(t, rules.Validate(r), "expected error for missing event-type, got nil")
}

func testValidateRejectsNoConditions(t *testing.T) {
	r := validRule()
	r.Fields = nil
	r.LevelAtLeast = ""
	require.Error(t, rules.Validate(r), "expected error when no conditions are present, got nil")
}

func testValidateRejectsUnknownSchemaVersion(t *testing.T) {
	r := validRule()
	r.SchemaVersion = 99
	require.Error(t, rules.Validate(r), "expected error for unknown schema version, got nil")
}

func testValidateRejectsUnknownFieldOp(t *testing.T) {
	r := validRule()
	r.Fields = []rules.FieldCond{{Key: "k", Op: "contains", Value: "v"}}
	require.Error(t, rules.Validate(r), "expected error for unknown field op, got nil")
}

func testValidateRejectsEqualsWithEmptyValue(t *testing.T) {
	r := validRule()
	r.Fields = []rules.FieldCond{{Key: "k", Op: rules.OpEquals, Value: ""}}
	require.Error(t, rules.Validate(r), "expected error for equals condition with empty value, got nil")
}

// TestValidate/Bounds pins the size limits added for issue #24: every
// accepted rule is embedded twice into the permanent audit chain, so
// unbounded rule content is an unbounded chain-growth lever. At-limit
// values must pass; one-over must fail.
func testValidateBounds(t *testing.T) {
	manyFields := func(n int) []rules.FieldCond {
		fs := make([]rules.FieldCond, 0, n)
		for i := 0; i < n; i++ {
			fs = append(fs, rules.FieldCond{Key: "k" + strings.Repeat("x", i), Op: rules.OpExists})
		}
		return fs
	}

	tests := []struct {
		name    string
		mutate  func(*rules.Rule)
		wantErr bool
	}{
		{
			name:   "EventTypeAtLimitPasses",
			mutate: func(r *rules.Rule) { r.EventType = strings.Repeat("a", rules.MaxStringBytes) },
		},
		{
			name:    "EventTypeOverLimitFails",
			mutate:  func(r *rules.Rule) { r.EventType = strings.Repeat("a", rules.MaxStringBytes+1) },
			wantErr: true,
		},
		{
			name: "FieldKeyAtLimitPasses",
			mutate: func(r *rules.Rule) {
				r.Fields = []rules.FieldCond{{Key: strings.Repeat("k", rules.MaxStringBytes), Op: rules.OpExists}}
			},
		},
		{
			name: "FieldKeyOverLimitFails",
			mutate: func(r *rules.Rule) {
				r.Fields = []rules.FieldCond{{Key: strings.Repeat("k", rules.MaxStringBytes+1), Op: rules.OpExists}}
			},
			wantErr: true,
		},
		{
			name: "FieldValueAtLimitPasses",
			mutate: func(r *rules.Rule) {
				r.Fields = []rules.FieldCond{{Key: "k", Op: rules.OpEquals, Value: strings.Repeat("v", rules.MaxStringBytes)}}
			},
		},
		{
			name: "FieldValueOverLimitFails",
			mutate: func(r *rules.Rule) {
				r.Fields = []rules.FieldCond{{Key: "k", Op: rules.OpEquals, Value: strings.Repeat("v", rules.MaxStringBytes+1)}}
			},
			wantErr: true,
		},
		{
			name:   "FieldsAtLimitPasses",
			mutate: func(r *rules.Rule) { r.Fields = manyFields(rules.MaxFieldConds) },
		},
		{
			name:    "FieldsOverLimitFails",
			mutate:  func(r *rules.Rule) { r.Fields = manyFields(rules.MaxFieldConds + 1) },
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := validRule()
			tc.mutate(&r)
			err := rules.Validate(r)
			if tc.wantErr {
				require.Error(t, err, "expected a validation error, got nil")
			} else {
				require.NoError(t, err, "expected rule to pass validation, got %v", err)
			}
		})
	}
}

func TestCanonicalJSON(t *testing.T) {
	t.Run("OrderIndependent", testCanonicalJSONOrderIndependent)
	t.Run("FixedForm", testCanonicalJSONFixedForm)
}

func testCanonicalJSONOrderIndependent(t *testing.T) {
	a, b := validRule(), validRule()
	b.ID = uuid.New()

	json1, err := rules.CanonicalJSON([]rules.Rule{a, b})
	require.NoError(t, err, "CanonicalJSON: %v", err)
	json2, err := rules.CanonicalJSON([]rules.Rule{b, a})
	require.NoError(t, err, "CanonicalJSON: %v", err)
	require.Equal(t, string(json1), string(json2),
		"expected canonical JSON to be order-independent:\n%s\nvs\n%s", json1, json2)
}

func TestETag(t *testing.T) {
	t.Run("StableForSameContent", testETagStableForSameContent)
	t.Run("ChangesWithContent", testETagChangesWithContent)
	t.Run("EmptySetIsStable", testETagEmptySetIsStable)
}

func testETagStableForSameContent(t *testing.T) {
	r := validRule()
	tag1, err := rules.ETag([]rules.Rule{r})
	require.NoError(t, err, "ETag: %v", err)
	tag2, err := rules.ETag([]rules.Rule{r})
	require.NoError(t, err, "ETag: %v", err)
	require.Equal(t, tag1, tag2, "expected stable ETag for identical content, got %q vs %q", tag1, tag2)
}

func testETagChangesWithContent(t *testing.T) {
	r := validRule()
	tag1, err := rules.ETag([]rules.Rule{r})
	require.NoError(t, err, "ETag: %v", err)
	r.EventType = "project.create"
	tag2, err := rules.ETag([]rules.Rule{r})
	require.NoError(t, err, "ETag: %v", err)
	require.NotEqual(t, tag1, tag2, "expected ETag to change when rule content changes, got %q for both", tag1)
}

func testETagEmptySetIsStable(t *testing.T) {
	tag1, err := rules.ETag(nil)
	require.NoError(t, err, "ETag: %v", err)
	tag2, err := rules.ETag([]rules.Rule{})
	require.NoError(t, err, "ETag: %v", err)
	require.Equal(t, tag1, tag2, "expected empty rule set to always produce the same ETag, got %q vs %q", tag1, tag2)
}

// The canonical form of a rule set is fixed, byte for byte. ETags are made
// from it, and each rule change writes it into the audit chain.
func testCanonicalJSONFixedForm(t *testing.T) {
	tenantID := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	set := []rules.Rule{
		{
			ID:            uuid.MustParse("bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"),
			TenantID:      tenantID,
			SchemaVersion: 1,
			EventType:     "project.delete",
			LevelAtLeast:  "warn",
			Fields: []rules.FieldCond{
				{Key: "resource.id", Op: rules.OpExists},
				{Key: "actor.type", Op: rules.OpEquals, Value: "a&b"},
			},
			CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 600, time.UTC),
			UpdatedAt: time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC),
		},
		{
			ID:            uuid.MustParse("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"),
			TenantID:      tenantID,
			SchemaVersion: 1,
			EventType:     "project.update",
			CreatedAt:     time.Date(2026, 3, 4, 7, 6, 7, 0, time.FixedZone("", 2*60*60)),
			UpdatedAt:     time.Date(2026, 3, 4, 7, 6, 7, 0, time.FixedZone("", 2*60*60)),
		},
	}
	const want = `[` +
		`{"id":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa","tenant-id":"11111111-1111-4111-8111-111111111111",` +
		`"schema-version":1,"event-type":"project.update","level-at-least":"","fields":[],` +
		`"created-at":"2026-03-04T05:06:07Z","updated-at":"2026-03-04T05:06:07Z"},` +
		`{"id":"bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb","tenant-id":"11111111-1111-4111-8111-111111111111",` +
		`"schema-version":1,"event-type":"project.delete","level-at-least":"warn",` +
		`"fields":[{"key":"resource.id","op":"exists","value":""},{"key":"actor.type","op":"equals","value":"a\u0026b"}],` +
		`"created-at":"2026-01-02T03:04:05Z","updated-at":"2026-02-03T04:05:06Z"}` +
		`]`

	got, err := rules.CanonicalJSON(set)
	require.NoError(t, err)
	require.Equal(t, want, string(got), "The canonical form of a rule set changed. "+
		"Before you change the expected string, check three things. "+
		"1. The change is meant: every ETag that a client holds stops matching, and each client fetches its rules again. "+
		"2. The audit events of rule changes written from now on carry the new form in old-rule and new-rule, next to events that carry the old form. "+
		"3. The pull request says so, and the owner agreed.")

	empty, err := rules.CanonicalJSON(nil)
	require.NoError(t, err)
	require.Equal(t, "[]", string(empty), "the canonical form of an empty rule set changed")
}
