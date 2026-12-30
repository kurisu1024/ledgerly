package ledgerly_test

import (
	"log/slog"
	"testing"
	"time"

	ledgerly "github.com/kurisu1024/ledgerly/sdk/go"
)

// flattenVia flattens r as h's capture path would, exposing how a derived
// handler's bound groups/attrs route into the captured record.
func flattenVia(t *testing.T, h slog.Handler, r slog.Record) ledgerly.CapturedRecord {
	t.Helper()
	hh, ok := h.(*ledgerly.Handler)
	if !ok {
		t.Fatalf("expected a *Handler, got %T", h)
	}
	return ledgerly.FlattenForHandler(r, hh.Groups(), hh.Attrs())
}

func TestWithGroup_BoundAttrsRouteToReservedGroups(t *testing.T) {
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

		if got := c.get(cr)["id"]; got != "x" {
			t.Errorf("WithGroup(%q).WithAttrs(id=x): expected the bound attr routed into %s, got %q (Fields = %v)", c.group, c.group, got, cr.Fields)
		}
		if _, leaked := cr.Fields["id"]; leaked {
			t.Errorf("WithGroup(%q).WithAttrs(id=x): bound attr leaked into top-level Fields: %v", c.group, cr.Fields)
		}
	}
}

func TestWithGroup_BoundAttrsNestedGroupsDotJoin(t *testing.T) {
	base := newTestHandler(t, newSpyHandler(true))
	derived := base.WithGroup("billing").WithGroup("invoice").WithAttrs([]slog.Attr{slog.String("id", "inv-1")})

	r := slog.NewRecord(time.Now(), slog.LevelWarn, "delete", 0)
	r.Add("event-type", "project.delete")
	cr := flattenVia(t, derived, r)

	if got := cr.Fields["billing.invoice.id"]; got != "inv-1" {
		t.Fatalf("expected nested bound groups to dot-join like inline nested groups, got Fields = %v", cr.Fields)
	}
}

func TestWithGroup_RecordAttrsFlattenLikeBoundAttrs(t *testing.T) {
	// Record attrs on a WithGroup("resource") handler must route the same
	// way bound attrs do — into Resource — keeping the two paths identical.
	base := newTestHandler(t, newSpyHandler(true))
	derived := base.WithGroup(ledgerly.ResourceGroup)

	r := slog.NewRecord(time.Now(), slog.LevelWarn, "delete", 0)
	r.Add("id", "proj-9")
	cr := flattenVia(t, derived, r)

	if got := cr.Resource["id"]; got != "proj-9" {
		t.Fatalf("expected the record attr under the handler's resource group in Resource, got %q (Fields = %v)", got, cr.Fields)
	}
}

func TestApplyReservedStamps_PresentAndNotOverridableByUserAttrs(t *testing.T) {
	spoofed := map[string]string{
		ledgerly.MetaInstanceID: "attacker-supplied-instance",
		ledgerly.MetaSeq:        "999999",
		"other":                 "kept-as-is",
	}

	got := ledgerly.ApplyReservedStamps(spoofed, "real-instance-id", 42)

	if got[ledgerly.MetaInstanceID] != "real-instance-id" {
		t.Fatalf("expected %s to be overwritten to %q, got %q", ledgerly.MetaInstanceID, "real-instance-id", got[ledgerly.MetaInstanceID])
	}
	if got[ledgerly.MetaSeq] != "42" {
		t.Fatalf("expected %s to be overwritten to %q, got %q", ledgerly.MetaSeq, "42", got[ledgerly.MetaSeq])
	}
	if got["other"] != "kept-as-is" {
		t.Fatalf("expected non-reserved metadata to survive stamping, got %q", got["other"])
	}
}

func TestApplyReservedStamps_PresentOnNilMetadata(t *testing.T) {
	got := ledgerly.ApplyReservedStamps(nil, "instance-a", 1)

	if got[ledgerly.MetaInstanceID] != "instance-a" {
		t.Fatalf("expected %s to be set even when starting from nil metadata, got %q", ledgerly.MetaInstanceID, got[ledgerly.MetaInstanceID])
	}
	if got[ledgerly.MetaSeq] != "1" {
		t.Fatalf("expected %s to be set even when starting from nil metadata, got %q", ledgerly.MetaSeq, got[ledgerly.MetaSeq])
	}
}
