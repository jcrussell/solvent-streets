package export

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/featattr"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
)

// widthsEntry is a city whose roads compute stored city-scope and all-scope
// width summaries, and readings when read is set.
func widthsEntry(city, all []results.RoadWidth, read []db.FeatureAttribute) CityEntry {
	entry := newMockEntry(map[resource.Type]results.Totals{mtRoads: {Area: 1000, Features: 3}})
	store := entry.Store.(*dbtest.MockStore)
	store.CityMetrics = append(store.CityMetrics, results.RoadWidthRows(resource.TypeRoads.With(resource.ScopeCity), city)...)
	store.CityMetrics = append(store.CityMetrics, results.RoadWidthRows(resource.TypeRoads, all)...)
	if read != nil {
		store.Attributes = map[string][]db.FeatureAttribute{db.AttributeInput(resource.TypeRoads, featattr.Width): read}
	}
	return entry
}

// TestBuildMeta_Widths_Unmeasured: a city with no measured width says so,
// with its length split between other cities' means and tags, and the area
// those means change.
func TestBuildMeta_Widths_Unmeasured(t *testing.T) {
	summary := []results.RoadWidth{
		{Class: "", Length: 3000, MeanWidth: 7.5, MeanTagWidth: 5, Prior: 2000},
		{Class: "residential", Length: 2000, MeanWidth: 9.19, MeanTagWidth: 5.5, Prior: 2000},
		{Class: "service", Length: 1000, MeanWidth: 4, MeanTagWidth: 4},
	}
	meta, err := BuildMeta(context.Background(), widthsEntry(summary, summary, nil), 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	want := &WidthsJSON{
		Scope: "city",
		Total: WidthClassJSON{LengthM: 3000, MeanWidthM: 7.5, TagWidthM: 5, PriorM: 2000, TagsM: 1000},
		Classes: []WidthClassJSON{
			{Class: "residential", LengthM: 2000, MeanWidthM: 9.19, TagWidthM: 5.5, PriorM: 2000},
			{Class: "service", LengthM: 1000, MeanWidthM: 4, TagWidthM: 4, TagsM: 1000},
		},
		AreaChange:  7500,
		Uncertainty: &WidthUncertaintyJSON{Basis: "none", AreaError: 0.11, AreaBias: 0.073},
	}
	if diff := cmp.Diff(want, meta.Widths); diff != "" {
		t.Errorf("widths (-want +got):\n%s", diff)
	}
}

// TestBuildMeta_Widths_ReadingStats: the summary carries what the readings
// look like, the sample apart from the streets read in passing, and how far
// a sampled city's road area may be off.
func TestBuildMeta_Widths_ReadingStats(t *testing.T) {
	city := []results.RoadWidth{
		{Class: "", Length: 300_000, MeanWidth: 9, MeanTagWidth: 6.5, Read: 30_000, ClassMean: 270_000,
			ReadCount: 130, SampleCount: 100, HarvestCount: 30,
			ReadQuantiles: results.Quantiles{6.111, 7.5, 9, 10.5, 12}, HarvestQuantiles: results.Quantiles{7, 8, 9.5, 11, 13}},
		{Class: "residential", Length: 250_000, MeanWidth: 9, MeanTagWidth: 6, Read: 20_000, ClassMean: 230_000,
			ReadCount: 90, SampleCount: 90, ReadQuantiles: results.Quantiles{6, 7, 9, 10, 11}},
		{Class: "service", Length: 50_000, MeanWidth: 3.5, MeanTagWidth: 3.5},
	}
	meta, err := BuildMeta(context.Background(), widthsEntry(city, city, nil), 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	w := meta.Widths
	if w == nil {
		t.Fatal("no widths")
	}
	if diff := cmp.Diff(&WidthUncertaintyJSON{Basis: "sample", AreaError: 0.061, SamplingError: 0.02}, w.Uncertainty); diff != "" {
		t.Errorf("uncertainty of a sampled city of 300 km (-want +got):\n%s", diff)
	}
	tot := w.Total
	if tot.ReadCount != 130 || tot.SampleCount != 100 || tot.HarvestCount != 30 ||
		!slices.Equal(tot.ReadQuantilesM, []float64{6.11, 7.5, 9, 10.5, 12}) || !slices.Equal(tot.HarvestQuantilesM, []float64{7, 8, 9.5, 11, 13}) {
		t.Errorf("total = %+v, want 130 read, 100 sampled, 30 beside the sample, and both sets of quantiles rounded", tot)
	}
	res, svc := w.Classes[0], w.Classes[1]
	if res.ReadCount != 90 || res.HarvestQuantilesM != nil || len(res.ReadQuantilesM) != 5 {
		t.Errorf("residential = %+v, want its sample's quantiles and no others", res)
	}
	if svc.ReadCount != 0 || svc.ReadQuantilesM != nil || svc.HarvestQuantilesM != nil {
		t.Errorf("service = %+v, want no reading statistics for a class with no readings", svc)
	}
}

// TestWidthUncertainty: the figure follows how the city's widths were
// arrived at, and a city docs/widths.md has no figure for gets none.
func TestWidthUncertainty(t *testing.T) {
	for _, tc := range []struct {
		name string
		w    results.RoadWidth
		want *WidthUncertaintyJSON
	}{
		{"no roads", results.RoadWidth{}, nil},
		{"every street measured", results.RoadWidth{Length: 376_000, Read: 342_000, Name: 20_000, ReadCount: 1736},
			&WidthUncertaintyJSON{Basis: "full", AreaError: 0.061}},
		{"a sample, small city", results.RoadWidth{Length: 150_000, Read: 20_000, ClassMean: 100_000, ReadCount: 110, SampleCount: 110},
			&WidthUncertaintyJSON{Basis: "sample", AreaError: 0.061, SamplingError: 0.013}},
		{"a sample, mid-sized city", results.RoadWidth{Length: 338_000, Read: 30_000, ClassMean: 250_000, ReadCount: 150, SampleCount: 112},
			&WidthUncertaintyJSON{Basis: "sample", AreaError: 0.061, SamplingError: 0.02}},
		{"a sample, large city", results.RoadWidth{Length: 2_500_000, Read: 40_000, ClassMean: 2_000_000, ReadCount: 120, SampleCount: 120},
			&WidthUncertaintyJSON{Basis: "sample", AreaError: 0.061, SamplingError: 0.023}},
		{"no readings, other cities' means", results.RoadWidth{Length: 39_000, Prior: 30_000},
			&WidthUncertaintyJSON{Basis: "none", AreaError: 0.11, AreaBias: 0.073}},
		// Every road on its tags: a city with none of the classes the
		// cross-city means cover, which the document has no figure for.
		{"no readings, tags alone", results.RoadWidth{Length: 5_000}, nil},
		// A sample far smaller than the 120 the sampling figures are for, or
		// one class sampled beside others read in full.
		{"a small sample", results.RoadWidth{Length: 300_000, Read: 150_000, ClassMean: 100_000, ReadCount: 900, SampleCount: 30}, nil},
		// A handful of readings that are no sample and cover little of the
		// city: neither a sample nor a city read in full.
		{"a few stray readings", results.RoadWidth{Length: 300_000, Read: 2_000, ClassMean: 200_000, ReadCount: 6}, nil},
	} {
		if diff := cmp.Diff(tc.want, widthUncertainty(tc.w)); diff != "" {
			t.Errorf("%s (-want +got):\n%s", tc.name, diff)
		}
	}
}

// TestWidthUncertainty_QuotesTheDoc: the figures the site states come from
// docs/widths.md, so each must still be in its text as the constant has it.
func TestWidthUncertainty_QuotesTheDoc(t *testing.T) {
	raw, err := os.ReadFile("../../docs/widths.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := strings.Join(strings.Fields(string(raw)), " ")
	pct := func(v float64) string { return strconv.FormatFloat(v*100, 'f', 1, 64) + "%" }
	for _, want := range []string{
		pct(widthReaderSpread) + " on all sampled streets",
		fmt.Sprintf("at 120 streets, %s under %d km of street, %s from %d to %d km, %s above",
			pct(widthSampleErrorSmall), widthSampleSmallKm, pct(widthSampleErrorMid), widthSampleSmallKm, widthSampleLargeKm, pct(widthSampleErrorLarge)),
		"off by " + pct(widthPriorError) + " rms of city road area",
		"+" + pct(widthPriorBias) + " on average, and high in",
		// The sampling figures are for a draw of 120 streets, of which the
		// stored cities read 95 or more: the floor is under that and over
		// the 60 whose figure is half as large again.
		"95 to 110 of each city's 120 were read",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("docs/widths.md no longer says %q; the site's width uncertainty quotes it (internal/export/widths.go)", want)
		}
	}
}

// TestBuildMeta_Widths_Measured: the city's own roads are the summary, each
// length under its source, the area change is length times the difference
// of the mean widths, and a latest compute names the readings behind it.
func TestBuildMeta_Widths_Measured(t *testing.T) {
	city := []results.RoadWidth{
		{Class: "", Length: 3000, MeanWidth: 9, MeanTagWidth: 6.5, Read: 500, Name: 300, Near: 100, ClassMean: 1100, Prior: 400},
		{Class: "residential", Length: 2000, MeanWidth: 9.5, MeanTagWidth: 5.5, Read: 500, Name: 300, Near: 100, ClassMean: 1100},
		{Class: "service", Length: 600, MeanWidth: 3.5, MeanTagWidth: 3.5},
		{Class: "tertiary", Length: 400, MeanWidth: 11.34, MeanTagWidth: 8.5, Prior: 400},
	}
	all := []results.RoadWidth{{Class: "", Length: 9000, MeanWidth: 10, MeanTagWidth: 9}}
	conf := 0.9
	read := []db.FeatureAttribute{
		{FeatureID: "w1", Value: 11, Method: featattr.MethodRead, Source: "reader v3 on NAIP 2024", Confidence: &conf, ObservedAt: time.Date(2024, 5, 20, 0, 0, 0, 0, time.UTC)},
		{FeatureID: "w2", Value: 9, Method: featattr.MethodRead, Source: "reader v3 on NAIP 2024", ObservedAt: time.Date(2024, 5, 15, 0, 0, 0, 0, time.UTC)},
		{FeatureID: "w3", Value: 9, Method: "name", Source: "someone else's fill", ObservedAt: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)},
	}
	// A snapshot's readings may since have been replaced: it names none.
	meta, err := BuildMeta(context.Background(), widthsEntry(city, all, read), 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	if meta.Widths == nil || meta.Widths.Readings != nil {
		t.Errorf("widths of an entry that is not a latest compute = %+v, want a summary naming no readings", meta.Widths)
	}
	// A latest compute names the readings behind it only while they are the
	// ones stored: its roads run recorded their digest.
	input := db.AttributeInput(resource.TypeRoads, featattr.Width)
	latest := widthsEntry(city, all, read)
	latest.readsLatest = true
	latest.Latest = []db.LatestPart{{Part: "roads", Inputs: map[string]string{input: "d1"}}}
	stored := "d2"
	latest.Store.(*dbtest.MockStore).InputStatesFunc = func(context.Context) ([]db.InputState, error) {
		return []db.InputState{{Input: input, Digest: stored}}, nil
	}
	if meta, err = BuildMeta(context.Background(), latest, 0); err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	if meta.Widths == nil || meta.Widths.Readings != nil {
		t.Errorf("widths of a compute made from readings since replaced = %+v, want no readings named", meta.Widths)
	}
	stored = "d1"
	if meta, err = BuildMeta(context.Background(), latest, 0); err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	want := &WidthsJSON{
		Scope:    "city",
		Measured: true,
		Total:    WidthClassJSON{LengthM: 3000, MeanWidthM: 9, TagWidthM: 6.5, ReadM: 500, NameM: 300, NearM: 100, ClassMeanM: 1100, PriorM: 400, TagsM: 600},
		Classes: []WidthClassJSON{
			{Class: "residential", LengthM: 2000, MeanWidthM: 9.5, TagWidthM: 5.5, ReadM: 500, NameM: 300, NearM: 100, ClassMeanM: 1100},
			{Class: "service", LengthM: 600, MeanWidthM: 3.5, TagWidthM: 3.5, TagsM: 600},
			{Class: "tertiary", LengthM: 400, MeanWidthM: 11.34, TagWidthM: 8.5, PriorM: 400},
		},
		AreaChange: 7500,
		Readings:   &WidthReadingsJSON{ReadingCount: 2, Sources: []string{"reader v3 on NAIP 2024"}, ObservedFromDate: "2024-05-15", ObservedToDate: "2024-05-20"},
	}
	if diff := cmp.Diff(want, meta.Widths); diff != "" {
		t.Errorf("widths (-want +got):\n%s", diff)
	}
}

// TestBuildMeta_Widths_Absent: a city computed before the summary was
// stored has no widths object, and one that maintains no road shows every
// owner's.
func TestBuildMeta_Widths_Absent(t *testing.T) {
	meta, err := BuildMeta(context.Background(), newMockEntry(map[resource.Type]results.Totals{mtRoads: {Area: 1000}}), 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	if meta.Widths != nil {
		t.Errorf("widths = %+v, want none for a city with no stored summary", meta.Widths)
	}
	all := []results.RoadWidth{{Class: "", Length: 9000, MeanWidth: 10, MeanTagWidth: 10}}
	meta, err = BuildMeta(context.Background(), widthsEntry(nil, all, nil), 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	if meta.Widths == nil || meta.Widths.Scope != "all" || meta.Widths.Total.LengthM != 9000 {
		t.Errorf("widths = %+v, want every owner's 9000 m", meta.Widths)
	}
}

// TestCompareMeta_ReadsMetaWidths: compare.json's slice of a city's widths
// is read out of its meta.json under the same keys, so the Compare tab gets
// the same object from the rollup as from the per-city file.
func TestCompareMeta_ReadsMetaWidths(t *testing.T) {
	meta := MetaJSON{Widths: &WidthsJSON{
		Scope: "city", Measured: true,
		Total:       WidthClassJSON{LengthM: 338000, MeanWidthM: 10.49, TagWidthM: 7.74, ReadM: 30000, ClassMeanM: 250000, ReadCount: 112, SampleCount: 112},
		Classes:     []WidthClassJSON{{Class: "residential", LengthM: 250000}},
		Uncertainty: &WidthUncertaintyJSON{Basis: "sample", AreaError: 0.061, SamplingError: 0.02},
	}}
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	var got compareMeta
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := &compareWidths{
		Scope: "city", Measured: true,
		Total:       compareWidthTotal{LengthM: 338000, MeanWidthM: 10.49, TagWidthM: 7.74, ReadM: 30000},
		Uncertainty: meta.Widths.Uncertainty,
	}
	if diff := cmp.Diff(want, got.Widths); diff != "" {
		t.Errorf("compare widths (-want +got):\n%s", diff)
	}
	// A city with no stored summary has none in the rollup either.
	var none compareMeta
	if err := json.Unmarshal([]byte(`{"stats":[]}`), &none); err != nil || none.Widths != nil {
		t.Errorf("no widths in meta.json: got %+v, %v", none.Widths, err)
	}
}
