package db

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/jcrussell/solvent-streets/internal/featattr"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

var observed = time.Date(2024, 5, 15, 0, 0, 0, 0, time.UTC)

func width(id string, v float64) FeatureAttribute {
	return FeatureAttribute{FeatureID: id, Value: v, Method: featattr.MethodRead, Source: "reader v3; NAIP 2024", ObservedAt: observed}
}

func widthInput() string { return AttributeInput(resource.TypeRoads, featattr.Width) }

func replaceWidths(t *testing.T, store Store, rows ...FeatureAttribute) {
	t.Helper()
	if err := store.ReplaceFeatureAttributes(context.Background(), resource.TypeRoads, featattr.Width, rows); err != nil {
		t.Fatalf("ReplaceFeatureAttributes: %v", err)
	}
}

func listWidths(t *testing.T, store Store) []FeatureAttribute {
	t.Helper()
	rows, err := store.ListFeatureAttributes(context.Background(), resource.TypeRoads, featattr.Width)
	if err != nil {
		t.Fatalf("ListFeatureAttributes: %v", err)
	}
	return rows
}

func TestAttributeInput_RoundTrip(t *testing.T) {
	in := AttributeInput(resource.TypeRoads, featattr.Width)
	if in != "attr:roads:width" {
		t.Errorf("AttributeInput = %q, want attr:roads:width", in)
	}
	rt, attribute, ok := ParseAttributeInput(in)
	if !ok || rt != resource.TypeRoads || attribute != featattr.Width {
		t.Errorf("ParseAttributeInput(%q) = %q, %q, %v", in, rt, attribute, ok)
	}
	for _, other := range []string{"roads", "boundary", "facility-fire", "attr:", "attr:roads", "attr:roads:"} {
		if _, _, ok := ParseAttributeInput(other); ok {
			t.Errorf("ParseAttributeInput(%q) reports an attribute input", other)
		}
	}
}

// TestReplaceFeatureAttributes_RoundTrip: rows come back in feature-id order
// with every field, the confidence nil where none was given, and a replace
// leaves only its own rows.
func TestReplaceFeatureAttributes_RoundTrip(t *testing.T) {
	_, store, _ := openInputsStore(t)
	conf := 0.75
	b := width("osm:way:2", 11.25)
	b.Confidence = &conf
	stands := 412.5
	b.Represents = &stands
	replaceWidths(t, store, b, width("osm:way:1", 9.5))

	got := listWidths(t, store)
	if len(got) != 2 || got[0].FeatureID != "osm:way:1" || got[1].FeatureID != "osm:way:2" {
		t.Fatalf("listed %+v, want osm:way:1 then osm:way:2", got)
	}
	if got[0].Value != 9.5 || got[0].Confidence != nil || got[0].Represents != nil || got[0].Method != featattr.MethodRead ||
		got[0].Source != "reader v3; NAIP 2024" || !got[0].ObservedAt.Equal(observed) || got[0].ImportedAt.IsZero() {
		t.Errorf("row 1 = %+v", got[0])
	}
	if got[1].Value != 11.25 || got[1].Confidence == nil || *got[1].Confidence != conf {
		t.Errorf("row 2 = %+v, want 11.25 at confidence %v", got[1], conf)
	}
	if got[1].Represents == nil || *got[1].Represents != stands {
		t.Errorf("row 2 represents %v, want %v", got[1].Represents, stands)
	}

	replaceWidths(t, store, width("osm:way:3", 7))
	if got := listWidths(t, store); len(got) != 1 || got[0].FeatureID != "osm:way:3" {
		t.Errorf("after a replace: %+v, want only osm:way:3", got)
	}
}

// TestReplaceFeatureAttributes_Digest: the input digest follows the stored
// observations and nothing else. An identical replace keeps the digest and
// its ingested_at; a different value, method, source, confidence,
// observation time or represents moves it; no rows is "".
func TestReplaceFeatureAttributes_Digest(t *testing.T) {
	_, store, _ := openInputsStore(t)
	if st, err := store.InputDigests(context.Background(), widthInput()); err != nil || st[widthInput()] != "" {
		t.Fatalf("before any import: digest %q, %v; want \"\"", st[widthInput()], err)
	}
	replaceWidths(t, store, width("a", 9), width("b", 10))
	first := inputState(t, store, widthInput())
	if first.Digest == "" {
		t.Fatal("no digest after an import")
	}

	replaceWidths(t, store, width("b", 10), width("a", 9)) // the same rows, another order
	if again := inputState(t, store, widthInput()); again.Digest != first.Digest || !again.IngestedAt.Equal(first.IngestedAt) {
		t.Errorf("identical replace: %+v, want the first state %+v", again, first)
	}

	conf := 0.5
	stands := 250.0
	changes := map[string]func(*FeatureAttribute){
		"represents":  func(a *FeatureAttribute) { a.Represents = &stands },
		"value":       func(a *FeatureAttribute) { a.Value = 9.01 },
		"method":      func(a *FeatureAttribute) { a.Method = "survey" },
		"source":      func(a *FeatureAttribute) { a.Source = "reader v4" },
		"confidence":  func(a *FeatureAttribute) { a.Confidence = &conf },
		"observed_at": func(a *FeatureAttribute) { a.ObservedAt = observed.AddDate(1, 0, 0) },
		"feature":     func(a *FeatureAttribute) { a.FeatureID = "c" },
	}
	for name, change := range changes {
		a := width("a", 9)
		change(&a)
		replaceWidths(t, store, a, width("b", 10))
		if got := inputState(t, store, widthInput()).Digest; got == first.Digest || got == "" {
			t.Errorf("a different %s kept the digest (%q)", name, got)
		}
	}

	replaceWidths(t, store)
	if got := inputState(t, store, widthInput()).Digest; got != "" {
		t.Errorf("no rows: digest %q, want \"\"", got)
	}
	if got := listWidths(t, store); len(got) != 0 {
		t.Errorf("no rows: listed %+v", got)
	}
}

// TestFeatureAttributes_OutliveAnIngest: an ingest replaces a resource's
// features, and its measurements stay, along with their digest, including
// one whose feature the ingest no longer brought.
func TestFeatureAttributes_OutliveAnIngest(t *testing.T) {
	ctx := context.Background()
	_, store, _ := openInputsStore(t)
	if err := store.UpsertFeatures(ctx, resource.TypeRoads, []Feature{feature("a", "overpass", geomA), feature("b", "overpass", geomA)}, nil); err != nil {
		t.Fatal(err)
	}
	replaceWidths(t, store, width("a", 9), width("b", 10))
	before := inputState(t, store, widthInput())
	var roads InputState

	if err := store.UpsertFeatures(ctx, resource.TypeRoads, []Feature{feature("a", "overpass", geomA)}, nil); err != nil {
		t.Fatal(err)
	}
	if got := listWidths(t, store); len(got) != 2 {
		t.Errorf("after a re-ingest: %d widths, want both kept", len(got))
	}
	if after := inputState(t, store, widthInput()); after.Digest != before.Digest {
		t.Errorf("a re-ingest moved the width digest: %q -> %q", before.Digest, after.Digest)
	}
	// And an import does not touch the features' own input.
	roads = inputState(t, store, "roads")
	replaceWidths(t, store, width("a", 12))
	if got := inputState(t, store, "roads").Digest; got != roads.Digest {
		t.Errorf("a width import moved the roads digest: %q -> %q", roads.Digest, got)
	}
}

// TestReplaceFeatureAttributes_Refuses: a row the catalog would not hold
// fails the whole replace, and what was stored stays.
func TestReplaceFeatureAttributes_Refuses(t *testing.T) {
	ctx := context.Background()
	_, store, _ := openInputsStore(t)
	replaceWidths(t, store, width("a", 9))
	bad := 1.5
	represents := func(v float64) []FeatureAttribute {
		a := width("a", 9)
		a.Represents = &v
		return []FeatureAttribute{a}
	}
	cases := map[string]struct {
		rt        resource.Type
		attribute string
		rows      []FeatureAttribute
		want      string
	}{
		"unknown attribute":   {resource.TypeRoads, "pci", []FeatureAttribute{width("a", 70)}, "no attribute"},
		"wrong resource":      {resource.TypeParking, featattr.Width, []FeatureAttribute{width("a", 9)}, "no attribute"},
		"value out of range":  {resource.TypeRoads, featattr.Width, []FeatureAttribute{width("b", 9), width("a", 0.2)}, "outside"},
		"duplicate feature":   {resource.TypeRoads, featattr.Width, []FeatureAttribute{width("a", 9), width("a", 10)}, "twice"},
		"no feature id":       {resource.TypeRoads, featattr.Width, []FeatureAttribute{width("", 9)}, "no feature id"},
		"no source":           {resource.TypeRoads, featattr.Width, []FeatureAttribute{{FeatureID: "a", Value: 9, Method: "read", ObservedAt: observed}}, "required"},
		"no observation time": {resource.TypeRoads, featattr.Width, []FeatureAttribute{{FeatureID: "a", Value: 9, Method: "read", Source: "s"}}, "observation"},
		"represents zero":     {resource.TypeRoads, featattr.Width, represents(0), "represents"},
		"represents negative": {resource.TypeRoads, featattr.Width, represents(-40), "represents"},
		"represents NaN":      {resource.TypeRoads, featattr.Width, represents(math.NaN()), "represents"},
		"represents infinite": {resource.TypeRoads, featattr.Width, represents(math.Inf(1)), "represents"},
		"confidence over one": {resource.TypeRoads, featattr.Width, []FeatureAttribute{{FeatureID: "a", Value: 9, Method: "read", Source: "s", ObservedAt: observed, Confidence: &bad}}, "confidence"},
	}
	for name, tc := range cases {
		err := store.ReplaceFeatureAttributes(ctx, tc.rt, tc.attribute, tc.rows)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want one containing %q", name, err, tc.want)
		}
	}
	if got := listWidths(t, store); len(got) != 1 || got[0].Value != 9 {
		t.Errorf("after refused replaces: %+v, want the first import untouched", got)
	}
}

// TestFeatureAttributes_PerCity: one city's widths are not another's.
func TestFeatureAttributes_PerCity(t *testing.T) {
	ctx := context.Background()
	root, a, _ := openInputsStore(t)
	id, err := root.EnsureCity(ctx, "b", "B", "test")
	if err != nil {
		t.Fatal(err)
	}
	b := root.ForCity(id)
	replaceWidths(t, a, width("w", 9))
	replaceWidths(t, b, width("w", 14), width("x", 8))
	if got := listWidths(t, a); len(got) != 1 || got[0].Value != 9 {
		t.Errorf("city a: %+v", got)
	}
	replaceWidths(t, a)
	if got := listWidths(t, b); len(got) != 2 {
		t.Errorf("city b after city a was cleared: %+v", got)
	}
	// A pinned view reads the live rows too.
	if got := listWidths(t, b.WithLatestCompute("h")); len(got) != 2 {
		t.Errorf("city b through a latest-compute view: %+v", got)
	}
}
