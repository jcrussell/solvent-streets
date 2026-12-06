package resource

import (
	"github.com/jcrussell/solvent-streets/internal/hexmetric"
	"github.com/jcrussell/solvent-streets/internal/metric"
)

// The road width colorings: what the roads compute stores per hex about the
// widths it buffers carriageways to (pkg/cmd/compute's widthHexRows). They
// are stored under the roads subjects, and the dashboard shows the city's
// own roads, or every owner's for a city that maintains none, as the Data
// tab's account of the widths does.
//
// The width edges sit around the widths cities read: a hex of narrow
// residential streets is under 8 m, of ordinary ones 8 to 10 m, and one an
// arterial runs through is over 12 m.
func init() {
	subjects := []string{Subject(TypeRoads.With(ScopeCity)), Subject(TypeRoads)}
	hexmetric.Register(hexmetric.Spec{
		Key:      metric.MeanWidth,
		Label:    "Road width",
		Group:    hexmetric.GroupPavement,
		Order:    5,
		Source:   "Average width of the roads in the hex, curb to curb, parking lanes included. Each road counts by its length. The width is measured on aerial imagery where the city has been measured, and otherwise taken from similar streets or from map tags.",
		Format:   hexmetric.FormatMeters,
		Scale:    hexmetric.Scale{Kind: hexmetric.KindSequential, Transform: hexmetric.TransformLinear, Bands: []float64{6, 8, 9, 10, 12}},
		Subjects: subjects,
	})
	hexmetric.Register(hexmetric.Spec{
		Key:      metric.WidthLocalShare,
		Label:    "Width measured nearby",
		Group:    hexmetric.GroupPavement,
		Order:    6,
		Source:   "Share of the hex's road length whose width comes from a measurement of that street, of a street with the same name, or of the nearest measured streets. The rest uses an average for its type of road, or map tags.",
		Format:   hexmetric.FormatPercent,
		Scale:    hexmetric.Scale{Kind: hexmetric.KindSequential, Transform: hexmetric.TransformLinear, Bands: []float64{0.1, 0.25, 0.5, 0.75, 0.9}},
		Subjects: subjects,
	})
}
