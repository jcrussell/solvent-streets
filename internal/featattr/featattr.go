// Package featattr is the catalog of feature attributes: every value pvmt
// stores about one feature that an ingest does not fetch (feature_attributes,
// internal/db) is declared here exactly once, with the resource it belongs
// to, its unit and the range a value may take. A new measurement adds a key
// here, not a table.
//
// An attribute is something observed of the feature itself: a curb-to-curb
// width read off imagery, a surveyed condition. What compute derives from
// features is a metric (internal/metric), not an attribute.
package featattr

import (
	"fmt"
	"math"
	"slices"

	"github.com/jcrussell/solvent-streets/internal/resource"
)

// Width is a road's measured carriageway width, curb to curb, parking and
// bike lanes included; on a street mapped as two lines, the width of the
// carriageway this line runs along.
//
// Keys follow the metric catalog's naming rule (metric.CheckKey): the unit is
// in the declaration, not the key.
const Width = "width"

// MethodRead is the method of a value measured on the feature itself. It is
// the only method compute takes a width from.
const MethodRead = "read"

// Def declares one attribute.
type Def struct {
	Key         string
	Resource    resource.Type
	Unit        string
	Min, Max    float64 // the inclusive range of a stored value
	Description string
}

var defs = []Def{
	{Width, resource.TypeRoads, "m", 1, 60,
		"Carriageway width, curb to curb, parking and bike lanes included"},
}

// Lookup returns the attribute key declares for resource type rt.
func Lookup(rt resource.Type, key string) (Def, bool) {
	for _, d := range defs {
		if d.Key == key && d.Resource == rt {
			return d, true
		}
	}
	return Def{}, false
}

// Keys returns the attribute keys declared for rt, sorted.
func Keys(rt resource.Type) []string {
	var out []string
	for _, d := range defs {
		if d.Resource == rt {
			out = append(out, d.Key)
		}
	}
	slices.Sort(out)
	return out
}

// Resources returns the resource types that have an attribute, sorted.
func Resources() []resource.Type {
	var out []resource.Type
	for _, d := range defs {
		if !slices.Contains(out, d.Resource) {
			out = append(out, d.Resource)
		}
	}
	slices.Sort(out)
	return out
}

// Check returns an error when key is not an attribute of rt or value is
// outside its range.
func Check(rt resource.Type, key string, value float64) error {
	d, ok := Lookup(rt, key)
	if !ok {
		return fmt.Errorf("%s has no attribute %q", rt, key)
	}
	if math.IsNaN(value) || value < d.Min || value > d.Max {
		return fmt.Errorf("%s %v is outside %v to %v %s", key, value, d.Min, d.Max, d.Unit)
	}
	return nil
}
