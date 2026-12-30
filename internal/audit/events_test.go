package audit_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"testing"

	"github.com/google/uuid"
	"github.com/kurisu1024/ledgerly/internal/audit"
	"github.com/stretchr/testify/require"
)

var pass = "\u2705"
var (
	actor = map[string]string{
		"id":   "user_123",
		"type": "user",
		"ip":   "203.0.113.42",
	}
	resource = map[string]string{
		"type": "project",
		"id":   "proj_123",
	}
	metadata = map[string]string{
		"reason": "user request",
	}
)

func TestVerifyNewEvent(t *testing.T) {
	t.Log("\tGiven a new signed event.")
	event := audit.NewEvent(uuid.New(), actor, "project.create", resource, metadata)
	{
		t.Logf("\tWhen event is signed.\n")
	}

	chain := audit.NewEventChain(10)
	chain = audit.AppendEvent(chain, event)
	event = chain.Events[0]
	{
		t.Logf("\tEvent should pass verification.\n")
		require.True(t, audit.VerifyEvent(event), "Failed to verify event")
		t.Logf("\t%s\tVerified event.\n", pass)

	}
	{
		t.Log("\tWhen marshalled to JSON and unmarshalled back")
		b, err := json.Marshal(event)
		require.NoError(t, err, "Failed to marshal event: %v", err)

		err = json.Unmarshal(b, &event)
		require.NoError(t, err, "Failed to unmarshal event: %v\n", err)
		t.Logf("\t%s\tEvent marshalled and unmarshalled..\n", pass)
	}

	{
		t.Logf("\tEvent should pass verification")
		require.True(t, audit.VerifyEvent(event), "Failed to verify event.\n")
		t.Logf("\t%s\tVerified event after marshalling and unmarshalling event.\n", pass)
	}
}

func TestVerifyChain(t *testing.T) {
	t.Run("ValidChain", testVerifyChainValidChain)
	t.Run("Tamper", testVerifyChainTamper)
}

func testVerifyChainValidChain(t *testing.T) {
	var chainSize = 10
	t.Logf("\tGiven new chain of size %v with unique events", chainSize)
	c := audit.NewEventChain(chainSize)
	tenantID := uuid.New()

	{
		t.Logf("\t%s\tWhen chain is loaded with events.\n", pass)
		for i := 0; i < chainSize; i++ {
			a := maps.Clone(actor)
			a["id"] = fmt.Sprintf("user-%v", i)
			event := audit.NewEvent(tenantID, a, "project.create", resource, metadata)
			c = audit.AppendEvent(c, event)
		}
	}
	{
		t.Logf("\t%s\tChain should pass verification.\n", pass)
		require.True(t, audit.VerifyChain(c), "Failed to verify chain.\n")
	}

	{
		t.Logf("\tWhen Chain is marshalled and unmarshalled.\n")
		b, err := json.Marshal(c)
		require.NoError(t, err, "Failed to marshal chain: %v", err)
		err = json.Unmarshal(b, &c)
		require.NoError(t, err, "Failed to unmarshal chain: %v\n", err)
	}
	{
		t.Logf("\tChain should pass verification.\n")
		require.True(t, audit.VerifyChain(c), "Failed to verify chain after marshalling and unmarshalling chain.\n")
		t.Logf("\t%s\tVerified chain after marshalling and unmarshalling chain.\n", pass)
	}

}

func testVerifyChainTamper(t *testing.T) {
	newChain := func(n int) audit.EventChain {
		c := audit.NewEventChain(n)
		tenantID := uuid.New()
		for i := 0; i < n; i++ {
			a := maps.Clone(actor)
			a["id"] = fmt.Sprintf("user-%v", i)
			c = audit.AppendEvent(c, audit.NewEvent(tenantID, a, "project.create", resource, metadata))
		}
		return c
	}

	tests := []struct {
		name   string
		tamper func(c audit.EventChain) audit.EventChain
	}{
		{"TamperedLastEvent", func(c audit.EventChain) audit.EventChain {
			c.Events[len(c.Events)-1].Action = "project.delete"
			return c
		}},
		{"TamperedMiddleEvent", func(c audit.EventChain) audit.EventChain {
			c.Events[1].Action = "project.delete"
			return c
		}},
		{"ReorderedEvents", func(c audit.EventChain) audit.EventChain {
			c.Events[0], c.Events[1] = c.Events[1], c.Events[0]
			return c
		}},
		{"FirstEventDropped", func(c audit.EventChain) audit.EventChain {
			c.Events = c.Events[1:]
			return c
		}},
		{"MiddleEventDropped", func(c audit.EventChain) audit.EventChain {
			c.Events = append(c.Events[:1], c.Events[2:]...)
			return c
		}},
		{"AllEventsStripped", func(c audit.EventChain) audit.EventChain {
			c.Events = nil
			return c
		}},
		{"ForeignChainSplicedInWholesale", func(c audit.EventChain) audit.EventChain {
			other := newChain(3)
			c.Events = other.Events
			return c
		}},
		{"ForeignTenantsEventAppended", func(c audit.EventChain) audit.EventChain {
			e := c.Events[len(c.Events)-1]
			e.TenantID = uuid.New()
			c.Events = append(c.Events, e)
			return c
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.tamper(newChain(3))
			require.False(t, audit.VerifyChain(c), "Chain passed verification after tampering: %s", tt.name)
			t.Logf("\t%s\tTampering detected: %s", pass, tt.name)
		})
	}
}

func TestAppendAfterUnmarshal(t *testing.T) {
	c := audit.NewEventChain(10)
	tenantID := uuid.New()
	c = audit.AppendEvent(c, audit.NewEvent(tenantID, actor, "project.create", resource, metadata))

	b, err := json.Marshal(c)
	require.NoError(t, err, "Failed to marshal chain: %v", err)
	var restored audit.EventChain
	err = json.Unmarshal(b, &restored)
	require.NoError(t, err, "Failed to unmarshal chain: %v", err)

	restored = audit.AppendEvent(restored, audit.NewEvent(tenantID, actor, "project.update", resource, metadata))
	require.True(t, audit.VerifyChain(restored), "Chain appended after unmarshal failed verification")
	t.Logf("\t%s\tChain state survived serialization.", pass)
}
