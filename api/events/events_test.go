package events_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/kurisu1024/ledgerly/api/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var pass = "\u2705"

func TestToAuditEvent(t *testing.T) {
	t.Log("\tGiven an api event when calling toAuditEvent")
	e := events.Event{
		ID:       uuid.New().String(),
		ChainID:  uuid.New().String(),
		TenantID: uuid.New().String(),
		Action:   "some-action-taken",
		Actor: map[string]string{
			"id":   "some-id",
			"type": "some-actor-type",
			"ip":   "127.0.0.1",
		},
		Resource: map[string]string{
			"type": "some-resource-type",
			"id":   "some-resource-id",
		},
		Metadata: map[string]string{
			"key": "value",
		},
	}

	t.Log("\tThen the event should be converted to an audit event.")

	ae, err := events.ToAuditEvent(e)
	require.NoError(t, err, "Failed to convert event to audit event: %v", err)
	t.Logf("\t%s\tSuccessfully converted event to audit event.\n", pass)
	t.Log("\taudit event fields should match the api event fields.")

	assert.Equal(t, e.ID, ae.ID.String(), "Audit event ID does not match api event ID.")
	assert.Equal(t, e.ChainID, ae.ChainID.String(), "Audit event Chain ID does not match api event Chain ID.")
	assert.Equal(t, e.TenantID, ae.TenantID.String(), "Audit event Tenant ID does not match api event Tenant ID.")
	assert.Equal(t, e.Action, ae.Action, "Audit event Action does not match api event Action.")
	assert.Equal(t, e.OccurredAt.String(), ae.OccurredAt.String(),
		"Audit event OccurredAt does not match api event OccurredAt.")

	assert.Len(t, ae.Resource, len(e.Resource), "Audit event Resource does not match api event Resource.")
	assert.Len(t, ae.Actor, len(e.Actor), "Audit event Actor does not match api event Actor.")
	assert.Len(t, ae.Metadata, len(e.Metadata), "Audit event Metadata does not match api event Metadata.")
	t.Logf("\t%s\tAudit event fields match api event fields.\n", pass)
}
