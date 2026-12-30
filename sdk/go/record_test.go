package ledgerly_test

import (
	"log/slog"
	"testing"
	"time"

	ledgerly "github.com/kurisu1024/ledgerly/sdk/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// flattenVia flattens r as h's capture path would, exposing how a derived
// handler's bound groups/attrs route into the captured record.
func flattenVia(t *testing.T, h slog.Handler, r slog.Record) ledgerly.CapturedRecord {
	t.Helper()
	hh, ok := h.(*ledgerly.Handler)
	require.True(t, ok, "expected a *Handler, got %T", h)
	return ledgerly.FlattenForHandler(r, hh.Groups(), hh.Attrs())
}

func TestWithGroup(t *testing.T) {
	t.Run("BoundAttrsRouteToReservedGroups", testWithGroupBoundAttrsRouteToReservedGroups)
	t.Run("BoundAttrsNestedGroupsDotJoin", testWithGroupBoundAttrsNestedGroupsDotJoin)
	t.Run("RecordAttrsFlattenLikeBoundAttrs", testWithGroupRecordAttrsFlattenLikeBoundAttrs)
}

func testWithGroupBoundAttrsRouteToReservedGroups(t *testing.T) {
	// slog contract: attrs added after WithGroup belong under that group,
	// so logger.WithGroup("resource").With("id", "x") must flatten exactly
	// like an inline slog.Group("resource", "id", "x") — into Resource,
	// not the flat Fields map.
	base := newTestHandler(t, newSpyHandler(true))
	r := slog.NewRecord(time.Now(), slog.LevelWarn, "delete", 0)
	r.Add("event-type", "project.delete")

	cases := []struct {
		group string
		get   func(ledgerly.CapturedRecord) map[string]string
	}{
		{ledgerly.ActorGroup, func(cr ledgerly.CapturedRecord) map[string]string { return cr.Actor }},
		{ledgerly.ResourceGroup, func(cr ledgerly.CapturedRecord) map[string]string { return cr.Resource }},
		{ledgerly.MetadataGroup, func(cr ledgerly.CapturedRecord) map[string]string { return cr.Metadata }},
	}
	for _, c := range cases {
		derived := base.WithGroup(c.group).WithAttrs([]slog.Attr{slog.String("id", "x")})
		cr := flattenVia(t, derived, r)

		got := c.get(cr)["id"]
		assert.Equal(t, "x", got,
			"WithGroup(%q).WithAttrs(id=x): expected the bound attr routed into %s, got %q (Fields = %v)", c.group, c.group, got, cr.Fields)
		assert.NotContains(t, cr.Fields, "id",
			"WithGroup(%q).WithAttrs(id=x): bound attr leaked into top-level Fields: %v", c.group, cr.Fields)
	}
}

func testWithGroupBoundAttrsNestedGroupsDotJoin(t *testing.T) {
	base := newTestHandler(t, newSpyHandler(true))
	derived := base.WithGroup("billing").WithGroup("invoice").WithAttrs([]slog.Attr{slog.String("id", "inv-1")})

	r := slog.NewRecord(time.Now(), slog.LevelWarn, "delete", 0)
	r.Add("event-type", "project.delete")
	cr := flattenVia(t, derived, r)

	require.Equal(t, "inv-1", cr.Fields["billing.invoice.id"],
		"expected nested bound groups to dot-join like inline nested groups, got Fields = %v", cr.Fields)
}

func testWithGroupRecordAttrsFlattenLikeBoundAttrs(t *testing.T) {
	// Record attrs on a WithGroup("resource") handler must route the same
	// way bound attrs do — into Resource — keeping the two paths identical.
	base := newTestHandler(t, newSpyHandler(true))
	derived := base.WithGroup(ledgerly.ResourceGroup)

	r := slog.NewRecord(time.Now(), slog.LevelWarn, "delete", 0)
	r.Add("id", "proj-9")
	cr := flattenVia(t, derived, r)

	got := cr.Resource["id"]
	require.Equal(t, "proj-9", got,
		"expected the record attr under the handler's resource group in Resource, got %q (Fields = %v)", got, cr.Fields)
}

func TestApplyReservedStamps(t *testing.T) {
	t.Run("PresentAndNotOverridableByUserAttrs", testApplyReservedStampsPresentAndNotOverridableByUserAttrs)
	t.Run("PresentOnNilMetadata", testApplyReservedStampsPresentOnNilMetadata)
}

func testApplyReservedStampsPresentAndNotOverridableByUserAttrs(t *testing.T) {
	spoofed := map[string]string{
		ledgerly.MetaInstanceID: "attacker-supplied-instance",
		ledgerly.MetaSeq:        "999999",
		"other":                 "kept-as-is",
	}

	got := ledgerly.ApplyReservedStamps(spoofed, "real-instance-id", 42)

	require.Equal(t, "real-instance-id", got[ledgerly.MetaInstanceID],
		"expected %s to be overwritten to %q, got %q", ledgerly.MetaInstanceID, "real-instance-id", got[ledgerly.MetaInstanceID])
	require.Equal(t, "42", got[ledgerly.MetaSeq],
		"expected %s to be overwritten to %q, got %q", ledgerly.MetaSeq, "42", got[ledgerly.MetaSeq])
	require.Equal(t, "kept-as-is", got["other"],
		"expected non-reserved metadata to survive stamping, got %q", got["other"])
}

func testApplyReservedStampsPresentOnNilMetadata(t *testing.T) {
	got := ledgerly.ApplyReservedStamps(nil, "instance-a", 1)

	require.Equal(t, "instance-a", got[ledgerly.MetaInstanceID],
		"expected %s to be set even when starting from nil metadata, got %q", ledgerly.MetaInstanceID, got[ledgerly.MetaInstanceID])
	require.Equal(t, "1", got[ledgerly.MetaSeq],
		"expected %s to be set even when starting from nil metadata, got %q", ledgerly.MetaSeq, got[ledgerly.MetaSeq])
}
