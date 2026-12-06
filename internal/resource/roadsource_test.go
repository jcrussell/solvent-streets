package resource

import "testing"

func TestPreferredRoads(t *testing.T) {
	osm := Feature{ID: "o", SourceAPI: SourceOverpass}
	gis := Feature{ID: "g", SourceAPI: SourceArcGIS}
	tests := []struct {
		name      string
		roads     []Feature
		wantIDs   []string
		wantLabel string
	}{
		{"both sources keep only overpass", []Feature{gis, osm, gis}, []string{"o"}, SourceOverpass},
		{"arcgis alone is kept whole", []Feature{gis, gis}, []string{"g", "g"}, SourceEvery},
		{"overpass alone is kept whole", []Feature{osm, osm}, []string{"o", "o"}, SourceOverpass},
		{"no rows", nil, nil, SourceEvery},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, label := PreferredRoads(tt.roads)
			if label != tt.wantLabel || len(got) != len(tt.wantIDs) {
				t.Fatalf("PreferredRoads = %d rows (%s), want %d (%s)", len(got), label, len(tt.wantIDs), tt.wantLabel)
			}
			for i, f := range got {
				if f.ID != tt.wantIDs[i] {
					t.Errorf("row %d = %q, want %q", i, f.ID, tt.wantIDs[i])
				}
			}
		})
	}
}

// TestMeasuredFeatures: roads keep only carriageways of one network, and
// say how many carriageways of the other they left out; any other resource
// is measured whole.
func TestMeasuredFeatures(t *testing.T) {
	street := map[string]string{"highway": "residential"}
	platform := map[string]string{"highway": "platform"}
	roads := []Feature{
		{ID: "o1", SourceAPI: SourceOverpass, Tags: street},
		{ID: "o2", SourceAPI: SourceOverpass, Tags: platform},
		{ID: "g1", SourceAPI: SourceArcGIS, Tags: street},
		{ID: "g2", SourceAPI: SourceArcGIS, Tags: street},
	}
	got, source, second := MeasuredFeatures(TypeRoads, roads)
	if len(got) != 1 || got[0].ID != "o1" || source != SourceOverpass || second != 2 {
		t.Errorf("roads: %v, %q, %d; want [o1], %q, 2", got, source, second, SourceOverpass)
	}
	lots := []Feature{{ID: "p1", Tags: map[string]string{"amenity": "parking"}}, {ID: "p2"}}
	if got, source, second := MeasuredFeatures(TypeParking, lots); len(got) != 2 || source != "" || second != 0 {
		t.Errorf("parking: %v, %q, %d; want both lots, \"\", 0", got, source, second)
	}
}
