package export

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
)

// pavementEntry is a city whose computes stored everything the stats carry,
// in scope and, when withCity is set, for the city's own pavement too.
func pavementEntry(withCity bool) CityEntry {
	entry := newMockEntry(nil)
	store := entry.Store.(*dbtest.MockStore)
	add := func(scope resource.Scope, k float64) {
		roads, parking, sidewalks := resource.TypeRoads.With(scope), resource.TypeParking.With(scope), resource.TypeSidewalks.With(scope)
		store.CityMetrics = append(store.CityMetrics, results.TotalRows(roads, results.Totals{Area: 9000 * k, Features: 30})...)
		store.CityMetrics = append(store.CityMetrics, results.CohortRows(roads, []results.Cohort{
			{Class: "primary", Area: 3000 * k, Features: 10}, {Class: "residential", Area: 6000 * k, Features: 20},
		})...)
		store.CityMetrics = append(store.CityMetrics, results.RoadWidthRows(roads, []results.RoadWidth{
			{Class: "", Length: 1000 * k, MeanWidth: 9, MeanTagWidth: 9},
			{Class: "primary", Length: 250 * k, MeanWidth: 12, MeanTagWidth: 12},
			{Class: "residential", Length: 750 * k, MeanWidth: 8, MeanTagWidth: 8},
		})...)
		store.CityMetrics = append(store.CityMetrics, results.TotalRows(parking, results.Totals{Area: 4000 * k, Features: 9, Spaces: int(240 * k)})...)
		store.CityMetrics = append(store.CityMetrics, results.CohortRows(parking, []results.Cohort{{Class: "parking", Area: 4000 * k, Features: 9}})...)
		store.CityMetrics = append(store.CityMetrics, results.ParkingRows(parking, results.Parking{
			Lots: 7, TaggedSpaces: 40,
			Kinds: []results.ParkingKind{
				{Kind: "multi_story", Lots: 1, Area: 700.04 * k, Spaces: int(80 * k)},
				{Kind: "surface", Lots: 6, Area: 3300 * k, Spaces: int(160 * k)},
			},
			SurfaceSizes: results.Quantiles{100, 300, 500.004, 900, 1700}, HasSizes: true,
		})...)
		store.CityMetrics = append(store.CityMetrics, results.TotalRows(sidewalks, results.Totals{Area: 1500 * k, Features: 12, Length: 1000.04 * k})...)
	}
	add(resource.ScopeAll, 1)
	if withCity {
		add(resource.ScopeCity, 0.5)
	}
	return entry
}

// TestBuildMeta_StatsCarryWhatComputesStore: each resource's card says what
// its compute stored beyond its area: the roads' length and split by class,
// the sidewalks' length, and what the parking is made of.
func TestBuildMeta_StatsCarryWhatComputesStore(t *testing.T) {
	meta, err := BuildMeta(context.Background(), pavementEntry(false), 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	want := []StatJSON{
		{ResourceType: "roads", Color: ResourceColors["roads"], Area: 9000, LengthM: 1000, Classes: []StatClassJSON{
			{Class: "primary", Area: 3000, LengthM: 250}, {Class: "residential", Area: 6000, LengthM: 750},
		}},
		{ResourceType: "parking", Color: ResourceColors["parking"], Area: 4000, ParkingSpaces: 240, Parking: &ParkingJSON{
			ParkingLotCount: 7, ParkingSpacesTagged: 40, ParkingLotAreaQuantiles: []float64{100, 300, 500, 900, 1700},
			Kinds: []ParkingKindJSON{
				{Kind: "multi_story", ParkingLotCount: 1, ParkingLotArea: 700, ParkingSpaces: 80},
				{Kind: "surface", ParkingLotCount: 6, ParkingLotArea: 3300, ParkingSpaces: 160},
			},
		}},
		{ResourceType: "sidewalks", Color: ResourceColors["sidewalks"], Area: 1500, LengthM: 1000},
	}
	if diff := cmp.Diff(want, meta.Stats); diff != "" {
		t.Errorf("stats (-want +got):\n%s", diff)
	}
	if meta.CityStats != nil || meta.CityTotalPaved != 0 || meta.CityPavedShare != 0 {
		t.Errorf("a city with no city-maintained rows has city stats: %+v, paved %v, share %v",
			meta.CityStats, meta.CityTotalPaved, meta.CityPavedShare)
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"city_stats"`, `"city_total_paved"`, `"city_paved_share"`} {
		if strings.Contains(string(raw), key) {
			t.Errorf("meta.json has %s for a city with no city-maintained view", key)
		}
	}
}

// TestBuildMeta_CityStats: the city's own pavement gets the same cards and
// its own paved total and share, beside the every-owner ones.
func TestBuildMeta_CityStats(t *testing.T) {
	meta, err := BuildMeta(context.Background(), pavementEntry(true), 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	if len(meta.CityStats) != 3 {
		t.Fatalf("city stats = %+v, want a card per resource", meta.CityStats)
	}
	roads, parking, sidewalks := meta.CityStats[0], meta.CityStats[1], meta.CityStats[2]
	if roads.ResourceType != "roads" || roads.Area != 4500 || roads.LengthM != 500 || len(roads.Classes) != 2 || roads.Classes[1].LengthM != 375 {
		t.Errorf("city roads = %+v", roads)
	}
	if parking.ParkingSpaces != 120 || parking.Parking == nil || parking.Parking.Kinds[1].ParkingLotArea != 1650 {
		t.Errorf("city parking = %+v (%+v)", parking, parking.Parking)
	}
	if sidewalks.LengthM != 500 {
		t.Errorf("city sidewalks length = %v, want 500", sidewalks.LengthM)
	}
	// No combined pass here: each paved total is the sum of its resources.
	if meta.TotalPaved != 14500 || meta.CityTotalPaved != 7250 {
		t.Errorf("paved totals = %v and %v (city), want 14500 and 7250", meta.TotalPaved, meta.CityTotalPaved)
	}
	if meta.CityArea <= 0 || meta.CityPavedShare != meta.CityTotalPaved/meta.CityArea {
		t.Errorf("city paved share = %v over a city area of %v", meta.CityPavedShare, meta.CityArea)
	}
	if meta.Stats[0].Area != 9000 {
		t.Errorf("the every-owner roads card moved: %+v", meta.Stats[0])
	}
}

// TestBuildMeta_StatsBeforeTheFiguresWereStored: a city computed before the
// lengths and the parking kinds were stored has the cards it always had, and
// its meta.json none of the new keys.
func TestBuildMeta_StatsBeforeTheFiguresWereStored(t *testing.T) {
	entry := newMockEntry(nil)
	store := entry.Store.(*dbtest.MockStore)
	store.CityMetrics = append(store.CityMetrics, results.TotalRows(resource.TypeParking, results.Totals{Area: 4000, Features: 9, Spaces: 240})...)
	store.CityMetrics = append(store.CityMetrics, results.TotalRows(resource.TypeSidewalks, results.Totals{Area: 1500, Features: 12})[:2]...)
	meta, err := BuildMeta(context.Background(), entry, 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	want := []StatJSON{
		{ResourceType: "parking", Color: ResourceColors["parking"], Area: 4000, ParkingSpaces: 240},
		{ResourceType: "sidewalks", Color: ResourceColors["sidewalks"], Area: 1500},
	}
	if diff := cmp.Diff(want, meta.Stats); diff != "" {
		t.Errorf("stats (-want +got):\n%s", diff)
	}
	raw, err := json.Marshal(meta.Stats)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"length_m", "classes", `"parking":`} {
		if strings.Contains(string(raw), key) {
			t.Errorf("stats have %s for a city that stored none: %s", key, raw)
		}
	}
}

// TestIndexConfigJSON_Parking pins what the Data tab's parking view reads
// from PVMT_CONFIG: compute's ground per space, and every kind of parking
// compute stores in exactly one group.
func TestIndexConfigJSON_Parking(t *testing.T) {
	var cfg struct {
		Parking parkingConfig `json:"parking"`
	}
	if err := json.Unmarshal([]byte(TemplateData{}.IndexConfigJSON()), &cfg); err != nil {
		t.Fatalf("unmarshal IndexConfigJSON: %v", err)
	}
	if cfg.Parking.SpaceM2 != resource.ParkingSpaceAreaM2 {
		t.Errorf("parking.space_area = %v, want %v", cfg.Parking.SpaceM2, resource.ParkingSpaceAreaM2)
	}
	seen := map[string]int{}
	for _, g := range cfg.Parking.Kinds {
		for _, k := range g.Kinds {
			seen[k]++
		}
	}
	for _, tags := range []map[string]string{
		{}, {"parking": "surface"}, {"parking": "street_side"}, {"parking": "multi-storey"},
		{"parking": "rooftop"}, {"parking": "underground"}, {"parking": "carports"},
	} {
		if k := resource.ParkingKind(tags); seen[k] != 1 {
			t.Errorf("kind %q is in %d parking groups, want 1", k, seen[k])
		}
	}
	if len(seen) != 7 {
		t.Errorf("parking groups name %d kinds, want the 7 compute stores: %v", len(seen), seen)
	}
}
