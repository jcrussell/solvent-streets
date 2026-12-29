package export

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/featattr"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
)

// WidthsJSON is meta.json's account of where the city's road widths come
// from and what its measured widths look like: the one compute input that is
// not a setting, shown on the Data tab and, in part, on Compare. It is the roads compute's stored summary
// (results.RoadWidth) of the city's own roads, or of every owner's where the
// city maintains none.
type WidthsJSON struct {
	// Scope is "city" for the city's own roads, "all" for every owner's.
	Scope string `json:"scope"`
	// Measured is whether any road's width rests on a measurement made in
	// this city; false means its widths are the means of other cities'
	// measurements (Prior) and the widths tags imply (Tags).
	Measured bool             `json:"measured"`
	Total    WidthClassJSON   `json:"total"`
	Classes  []WidthClassJSON `json:"classes"`
	// AreaChange is roughly how much road area the measured widths add or
	// remove against tag widths, in m²: carriageway length times the
	// difference of the two mean widths. It counts junction overlaps the
	// stored areas count once, so it overstates a little.
	AreaChange float64 `json:"area_change"`
	// Readings describes the stored width readings behind a latest compute.
	// Omitted for a snapshot and for a latest compute made from other
	// readings than are stored now, whose readings have been replaced, and
	// for a city with none.
	Readings *WidthReadingsJSON `json:"readings,omitempty"`
	// Uncertainty is how far the city's road area may be off for its widths
	// (widthUncertainty). Omitted where docs/widths.md has no figure for the
	// way the city was measured.
	Uncertainty *WidthUncertaintyJSON `json:"uncertainty,omitempty"`
}

// WidthClassJSON is one highway class's part of WidthsJSON (the total has
// no class).
type WidthClassJSON struct {
	Class      string  `json:"class,omitempty"`
	LengthM    float64 `json:"length_m"`
	MeanWidthM float64 `json:"mean_width_m"`
	// MeanTagWidthM is the mean width the roads' tags alone would give them
	// (the metric mean_tag_width).
	MeanTagWidthM float64 `json:"mean_tag_width_m"`
	// LengthBySource splits LengthM by where each road's width comes from.
	LengthBySource WidthSourceLengthsJSON `json:"length_m_by_width_source"`
	// ReadCount is the carriageways with their own measured width;
	// SampleCount those of them drawn as a sample of the city; IncidentalCount
	// those beside a sample, streets its imagery happened to show, which
	// take no part in a class mean. Each is omitted at 0.
	ReadCount       int `json:"read_count,omitempty"`
	SampleCount     int `json:"sample_count,omitempty"`
	IncidentalCount int `json:"incidental_count,omitempty"`
	// ReadQuantilesM is the 10th, 25th, 50th, 75th and 90th percentile of
	// the measured widths class means are taken from: the ReadCount -
	// IncidentalCount readings that are not incidental. Omitted when there are
	// none.
	ReadQuantilesM []float64 `json:"read_quantiles_m,omitempty"`
	// IncidentalQuantilesM is the same of the IncidentalCount incidental widths.
	// Omitted when there are none.
	IncidentalQuantilesM []float64 `json:"incidental_quantiles_m,omitempty"`
}

// WidthReadingsJSON describes a city's stored width readings.
type WidthReadingsJSON struct {
	ReadingCount int      `json:"reading_count"`
	Sources      []string `json:"sources"`
	// ObservedFromDate and ObservedToDate span when the roads were in the
	// state read (the imagery's dates).
	ObservedFromDate string `json:"observed_from_date"`
	ObservedToDate   string `json:"observed_to_date"`
}

// WidthSourceLengthsJSON is a length of road, in meters, for each source of
// width (resource.WidthSource, by the names 'pvmt roads list' gives them).
// The six sum to the class's length, to rounding.
type WidthSourceLengthsJSON struct {
	// Read is the roads with a reading of their own.
	Read float64 `json:"read"`
	// Name is the roads given the width of read roads of the same name.
	Name float64 `json:"name"`
	// Near is the roads given the width of the nearest read roads.
	Near float64 `json:"near"`
	// Class is the roads given the city's mean for their class, shrunk
	// toward the cross-city mean.
	Class float64 `json:"class"`
	// Prior is the roads given the cross-city mean alone.
	Prior float64 `json:"prior"`
	// Tags is the roads no measurement reaches, at the width their tags imply.
	Tags float64 `json:"tags"`
}

func widthClassJSON(w results.RoadWidth) WidthClassJSON {
	out := WidthClassJSON{
		Class: w.Class, LengthM: geo.RoundTo(w.Length, 1), MeanWidthM: geo.RoundTo(w.MeanWidth, 2), MeanTagWidthM: geo.RoundTo(w.MeanTagWidth, 2),
		LengthBySource: WidthSourceLengthsJSON{
			Read: geo.RoundTo(w.Read, 1), Name: geo.RoundTo(w.Name, 1), Near: geo.RoundTo(w.Near, 1),
			Class: geo.RoundTo(w.ClassMean, 1), Prior: geo.RoundTo(w.Prior, 1), Tags: geo.RoundTo(w.Tags(), 1),
		},
		ReadCount: w.ReadCount, SampleCount: w.SampleCount, IncidentalCount: w.IncidentalCount,
	}
	if w.MainCount() > 0 {
		out.ReadQuantilesM = roundedQuantiles(w.ReadQuantiles)
	}
	if w.IncidentalCount > 0 {
		out.IncidentalQuantilesM = roundedQuantiles(w.IncidentalQuantiles)
	}
	return out
}

func roundedQuantiles(q results.Quantiles) []float64 {
	out := make([]float64, len(q))
	for i, v := range q {
		out[i] = geo.RoundTo(v, 2)
	}
	return out
}

// typicalError is the error of the city's road area from every source of it,
// as a fraction.
func (u WidthUncertaintyJSON) typicalError() float64 { return math.Hypot(u.AreaError, u.SamplingError) }

// WidthUncertaintyJSON is how far a city's road area may be off for the
// widths its roads are drawn to, as docs/widths.md measured it for cities
// measured the same way. Every figure is a fraction of the city's road area.
type WidthUncertaintyJSON struct {
	// Basis is how the city's widths were arrived at: "full" (every street
	// measured), "sample" (a sample of streets measured and the rest
	// filled) or "none" (no street measured: other cities' averages).
	Basis string `json:"basis"`
	// AreaError is the typical error: for a measured city the spread of the
	// width reader between cities (one standard deviation), which measuring
	// more streets does not reduce; for an unmeasured one the
	// root-mean-square error of its basis over the pilot cities.
	AreaError float64 `json:"area_error"`
	// SamplingError is what a sample adds on top of AreaError: the typical
	// error of a city's road area from measuring a sample of its streets and
	// filling the rest, for a city of its length. Basis "sample" only.
	SamplingError float64 `json:"sampling_error,omitempty"`
	// AreaBias is how far the basis runs high on average. Basis "none" only.
	AreaBias float64 `json:"area_bias,omitempty"`
}

// The figures of docs/widths.md that say how sure a city's road widths are,
// as fractions of its road area. A change here is a change to that page's
// figures too.
const (
	// widthReaderSpread is the standard deviation across cities of the
	// reader's road area against agents', on all sampled streets.
	widthReaderSpread = 0.061
	// The root-mean-square error of city road area from 120 sampled streets
	// and the fill, by the city's kilometers of street.
	widthSampleErrorSmall = 0.013 // under widthSampleSmallKm
	widthSampleErrorMid   = 0.020
	widthSampleErrorLarge = 0.023 // above widthSampleLargeKm
	widthSampleSmallKm    = 200
	widthSampleLargeKm    = 700
	// A city with no readings, on the cross-city class means: its
	// root-mean-square error and how far it runs high on average.
	widthPriorError = 0.110
	widthPriorBias  = 0.073
	// widthSampleMinCount is the fewest sampled streets the sampling figures
	// are quoted for. They are for a draw of 120, of which 95 to 119 are
	// read; at 60 the document's figure is half as large again, and it has
	// none for fewer.
	widthSampleMinCount = 90
	// widthFullReadShare is the least part of a city's road length that must
	// have its own reading for the city to count as measured street by
	// street when none of its readings is a sample's. Cities read in full
	// have 0.9 or more; a city with a handful of readings and no sample is
	// neither kind, and gets no figure.
	widthFullReadShare = 0.5
)

// widthUncertainty picks the figure for a city whose roads total is t, nil
// when there is none to give. A sampled city's size is the centerline length
// of every carriageway of the scope, which is longer than its length of
// street where streets are mapped as two lines; the document's size classes
// are wide enough (under 200 km, over 700 km) for that to matter only near
// their edges, and the three figures are within a point of each other.
func widthUncertainty(t results.RoadWidth) *WidthUncertaintyJSON {
	switch {
	case t.Length <= 0:
		return nil
	case t.Measured() <= 0 && t.Prior > 0:
		return &WidthUncertaintyJSON{Basis: "none", AreaError: widthPriorError, AreaBias: widthPriorBias}
	case t.Measured() <= 0:
		// Every road on its tags: a city with none of the classes the
		// cross-city means cover. The document's figure for tag widths is
		// of those classes, so it says nothing of this one.
		return nil
	case t.SampleCount > 0 && t.SampleCount < widthSampleMinCount:
		// A sample too small for the figures, or a sample of one class
		// beside others read in full.
		return nil
	case t.SampleCount > 0:
		u := &WidthUncertaintyJSON{Basis: "sample", AreaError: widthReaderSpread, SamplingError: widthSampleErrorMid}
		switch km := t.Length / 1000; {
		case km < widthSampleSmallKm:
			u.SamplingError = widthSampleErrorSmall
		case km > widthSampleLargeKm:
			u.SamplingError = widthSampleErrorLarge
		}
		return u
	case t.Read >= widthFullReadShare*t.Length:
		return &WidthUncertaintyJSON{Basis: "full", AreaError: widthReaderSpread}
	}
	return nil
}

// UncertaintyBasis is how the widths of a city whose roads total is t were arrived
// at, as meta.json's uncertainty basis names it ("full", "sample" or "none"),
// or "" when the city fits none of them.
func UncertaintyBasis(t results.RoadWidth) string {
	if u := widthUncertainty(t); u != nil {
		return u.Basis
	}
	return ""
}

// cityWidths is the road width summary the site shows for a city.
type cityWidths struct {
	scope  string // "city", or "all" for a city with no paved roads of its own
	widths []results.RoadWidth
	total  results.RoadWidth // the row over every class
}

// loadCityWidths reads entry's stored width summary; ok is false when its
// roads compute stored none (never computed, or computed before it existed).
// A city whose own roads have no paved length (all gravel) has no widths to
// show, so it takes every owner's, as one with no roads of its own does.
func loadCityWidths(ctx context.Context, entry CityEntry) (out cityWidths, ok bool, err error) {
	out.scope = "city"
	out.widths, err = results.LoadRoadWidths(ctx, entry.Store, resource.TypeRoads.With(resource.ScopeCity))
	if err == nil && !slices.ContainsFunc(out.widths, func(w results.RoadWidth) bool { return w.Length > 0 }) {
		out.scope = "all"
		out.widths, err = results.LoadRoadWidths(ctx, entry.Store, resource.TypeRoads)
	}
	if err != nil {
		return out, false, fmt.Errorf("road widths: %w", err)
	}
	i := slices.IndexFunc(out.widths, func(w results.RoadWidth) bool { return w.Class == "" })
	if i < 0 {
		return out, false, nil
	}
	out.total = out.widths[i]
	return out, true, nil
}

// addWidths sets meta.Widths to the city's WidthsJSON, leaving it nil for a
// city whose roads compute stored no summary (never computed, or computed
// before it existed). latest says the entry reads a latest compute, whose
// stored readings it then describes.
func addWidths(ctx context.Context, entry CityEntry, latest bool, meta *MetaJSON) error {
	stored, ok, err := loadCityWidths(ctx, entry)
	if err != nil || !ok {
		return err
	}
	t := stored.total
	out := &WidthsJSON{
		Scope:       stored.scope,
		Measured:    t.Measured() > 0,
		Total:       widthClassJSON(t),
		Classes:     []WidthClassJSON{},
		AreaChange:  geo.RoundTo(t.Length*(t.MeanWidth-t.MeanTagWidth), 0),
		Uncertainty: widthUncertainty(t),
	}
	for _, w := range stored.widths {
		if w.Class != "" {
			out.Classes = append(out.Classes, widthClassJSON(w))
		}
	}
	if latest && out.Measured {
		same, err := readStoredWidths(ctx, entry)
		if err != nil {
			return err
		}
		if same {
			rows, err := entry.Store.ListFeatureAttributes(ctx, resource.TypeRoads, featattr.Width)
			if err != nil {
				return fmt.Errorf("width readings: %w", err)
			}
			out.Readings = widthReadings(rows)
		}
	}
	meta.Widths = out
	return nil
}

// readStoredWidths reports whether the roads run of entry's latest compute
// read the width readings that are stored now: it recorded their digest
// among its inputs, as the staleness check compares it.
func readStoredWidths(ctx context.Context, entry CityEntry) (bool, error) {
	input := db.AttributeInput(resource.TypeRoads, featattr.Width)
	read := ""
	for _, p := range entry.Latest {
		if p.Part == string(resource.TypeRoads) {
			read = p.Inputs[input]
		}
	}
	if read == "" {
		return false, nil
	}
	states, err := entry.Store.InputStates(ctx)
	if err != nil {
		return false, fmt.Errorf("width readings: %w", err)
	}
	for _, st := range states {
		if st.Input == input {
			return st.Digest == read, nil
		}
	}
	return false, nil
}

// widthReadings describes the readings among rows, nil when there is none.
func widthReadings(rows []db.FeatureAttribute) *WidthReadingsJSON {
	var r WidthReadingsJSON
	var from, to time.Time
	for _, row := range rows {
		if row.Method != featattr.MethodRead {
			continue
		}
		r.ReadingCount++
		if row.Source != "" && !slices.Contains(r.Sources, row.Source) {
			r.Sources = append(r.Sources, row.Source)
		}
		if row.ObservedAt.IsZero() {
			continue
		}
		if from.IsZero() || row.ObservedAt.Before(from) {
			from = row.ObservedAt
		}
		if row.ObservedAt.After(to) {
			to = row.ObservedAt
		}
	}
	if r.ReadingCount == 0 {
		return nil
	}
	slices.Sort(r.Sources)
	if !from.IsZero() {
		r.ObservedFromDate, r.ObservedToDate = from.UTC().Format(time.DateOnly), to.UTC().Format(time.DateOnly)
	}
	return &r
}
