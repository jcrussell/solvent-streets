package featattr

import (
	"math"
	"slices"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/metric"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

func TestCatalog(t *testing.T) {
	if got := Keys(resource.TypeRoads); !slices.Equal(got, []string{Width}) {
		t.Errorf("Keys(roads) = %v, want [%s]", got, Width)
	}
	if got := Keys(resource.TypeParking); len(got) != 0 {
		t.Errorf("Keys(parking) = %v, want none", got)
	}
	if got := Resources(); !slices.Equal(got, []resource.Type{resource.TypeRoads}) {
		t.Errorf("Resources() = %v, want [roads]", got)
	}
	seen := map[string]bool{}
	for _, d := range defs {
		k := string(d.Resource) + "/" + d.Key
		if seen[k] {
			t.Errorf("%s declared twice", k)
		}
		seen[k] = true
		if d.Min >= d.Max || d.Unit == "" || d.Description == "" {
			t.Errorf("%s: incomplete declaration %+v", k, d)
		}
		if err := metric.CheckKey(d.Key, d.Unit); err != nil {
			t.Errorf("%s breaks the key naming rule the metric catalog keeps: %v", k, err)
		}
	}
}

func TestCheck(t *testing.T) {
	for _, v := range []float64{1, 9.2, 60} {
		if err := Check(resource.TypeRoads, Width, v); err != nil {
			t.Errorf("Check(width, %v) = %v, want nil", v, err)
		}
	}
	for _, v := range []float64{0, 0.99, 60.01, -3, math.NaN(), math.Inf(1)} {
		if err := Check(resource.TypeRoads, Width, v); err == nil {
			t.Errorf("Check(width, %v) = nil, want an error", v)
		}
	}
	if err := Check(resource.TypeParking, Width, 9); err == nil {
		t.Error("Check(parking, width) = nil, want an error")
	}
	if err := Check(resource.TypeRoads, "pci", 70); err == nil {
		t.Error("Check(roads, pci) = nil, want an error")
	}
}
