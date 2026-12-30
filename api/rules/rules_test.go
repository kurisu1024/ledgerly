package rules_test

import (
	"testing"

	"github.com/google/uuid"
	apirules "github.com/kurisu1024/ledgerly/api/rules"
	domain "github.com/kurisu1024/ledgerly/internal/rules"
	"github.com/stretchr/testify/require"
)

func TestRoundTripDomainToWireToDomain(t *testing.T) {
	tenantID := uuid.New()
	d := domain.Rule{
		ID:            uuid.New(),
		TenantID:      tenantID,
		SchemaVersion: domain.SchemaVersion,
		EventType:     "project.delete",
		Fields: []domain.FieldCond{
			{Key: "actor.type", Op: domain.OpEquals, Value: "user"},
		},
	}

	wire := apirules.FromDomain(d)
	require.Equal(t, d.ID.String(), wire.ID, "expected wire ID %q, got %q", d.ID.String(), wire.ID)

	back, err := apirules.ToDomain(tenantID, wire)
	require.NoError(t, err, "expected round-trip ToDomain to succeed, got %v", err)
	require.Equal(t, d.EventType, back.EventType,
		"expected round-tripped EventType %q, got %q", d.EventType, back.EventType)
	require.Equal(t, tenantID, back.TenantID,
		"expected ToDomain to scope rule to tenantID %s, got %s", tenantID, back.TenantID)
}

func TestParseRuleID(t *testing.T) {
	t.Run("RejectsBadUUID", testParseRuleIDRejectsBadUUID)
	t.Run("AcceptsValidUUID", testParseRuleIDAcceptsValidUUID)
}

func testParseRuleIDRejectsBadUUID(t *testing.T) {
	_, err := apirules.ParseRuleID("not-a-uuid")
	require.Error(t, err, "expected error for malformed rule id, got nil")
}

func testParseRuleIDAcceptsValidUUID(t *testing.T) {
	id := uuid.New()
	got, err := apirules.ParseRuleID(id.String())
	require.NoError(t, err, "expected valid uuid to parse, got %v", err)
	require.Equal(t, id, got, "expected parsed id %s, got %s", id, got)
}

func TestToDomainRejectsUnknownSchemaVersion(t *testing.T) {
	tenantID := uuid.New()
	wire := apirules.Rule{
		SchemaVersion: 99,
		EventType:     "project.delete",
		Fields: []apirules.FieldCondition{
			{Key: "actor.type", Op: domain.OpEquals, Value: "user"},
		},
	}
	_, err := apirules.ToDomain(tenantID, wire)
	require.Error(t, err, "expected error for unknown schema version, got nil")
}
