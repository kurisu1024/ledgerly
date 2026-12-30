package audit_test

import (
	"fmt"
	"maps"
	"testing"

	"github.com/google/uuid"
	"github.com/kurisu1024/ledgerly/internal/audit"
	"github.com/stretchr/testify/require"
)

// verifyChainSize is the number of events in each chain newVerifyTestChain builds.
const verifyChainSize = 5

// newVerifyTestChain builds a chain of verifyChainSize events for tenantID,
// always through NewEventChain + AppendEvent — never hand-rolled hashes.
func newVerifyTestChain(tenantID uuid.UUID) audit.EventChain {
	c := audit.NewEventChain(verifyChainSize)
	for i := 0; i < verifyChainSize; i++ {
		a := maps.Clone(actor)
		a["id"] = fmt.Sprintf("user-%v", i)
		c = audit.AppendEvent(c, audit.NewEvent(tenantID, a, "project.create", resource, metadata))
	}
	return c
}

func TestVerifyChainReport(t *testing.T) {
	tests := []struct {
		name  string
		chain func() audit.EventChain
		want  audit.VerifyResult
	}{
		{
			name: "verified chain",
			chain: func() audit.EventChain {
				return newVerifyTestChain(uuid.New())
			},
			want: audit.VerifyResult{
				Status:      audit.StatusVerified,
				Reason:      audit.ReasonNone,
				FailedIndex: -1,
				Length:      verifyChainSize,
			},
		},
		{
			name: "mutated action at index 2",
			chain: func() audit.EventChain {
				c := newVerifyTestChain(uuid.New())
				c.Events[2].Action = "project.delete"
				return c
			},
			want: audit.VerifyResult{
				Status:      audit.StatusTampered,
				Reason:      audit.ReasonHashMismatch,
				FailedIndex: 2,
				Length:      verifyChainSize,
			},
		},
		{
			name: "broken prev hash",
			chain: func() audit.EventChain {
				c := newVerifyTestChain(uuid.New())
				c.Events[3].PrevHash = []byte("not-a-real-hash")
				return c
			},
			want: audit.VerifyResult{
				Status:      audit.StatusTampered,
				Reason:      audit.ReasonLinkBroken,
				FailedIndex: 3,
				Length:      verifyChainSize,
			},
		},
		{
			name: "foreign chain id",
			chain: func() audit.EventChain {
				c := newVerifyTestChain(uuid.New())
				c.Events[1].ChainID = uuid.New()
				return c
			},
			want: audit.VerifyResult{
				Status:      audit.StatusTampered,
				Reason:      audit.ReasonForeignChain,
				FailedIndex: 1,
				Length:      verifyChainSize,
			},
		},
		{
			name: "second tenant mixed in",
			chain: func() audit.EventChain {
				c := newVerifyTestChain(uuid.New())
				c.Events[4].TenantID = uuid.New()
				return c
			},
			want: audit.VerifyResult{
				Status:      audit.StatusTampered,
				Reason:      audit.ReasonTenantMixed,
				FailedIndex: 4,
				Length:      verifyChainSize,
			},
		},
		{
			name: "empty chain",
			chain: func() audit.EventChain {
				return audit.NewEventChain(verifyChainSize)
			},
			want: audit.VerifyResult{
				Status:      audit.StatusUnverifiable,
				Reason:      audit.ReasonEmpty,
				FailedIndex: -1,
				Length:      0,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := audit.VerifyChainReport(tt.chain())
			require.Equal(t, tt.want, got, "VerifyChainReport() = %+v, want %+v", got, tt.want)
			t.Logf("\t%s\tVerifyChainReport() matched expectation", pass)
		})
	}
}
