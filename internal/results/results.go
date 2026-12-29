// Package results reads and writes the pavement compute's results as the
// generic metric rows the database stores (db.CityMetric, db.HexMetric), using
// the keys and subject convention of internal/resource/metric.go. It is the one
// place that knows how a resource's city total, cohort split and per-hex
// coverage map onto metric rows.
package results

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/metric"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

// Totals is one resource's city-wide result: the city_metrics rows of class
// "" over the resource's subject.
type Totals struct {
	Area     float64 // m^2
	Features int
	// Spaces is the estimated parking capacity (resource.EstimateParkingSpaces
	// summed over the hex-clipped lots); written for parking subjects only,
	// so 0 for every other resource.
	Spaces int
	// Length is the centerline length of the sidewalks inside the boundary,
	// in meters; written for sidewalks subjects only. HasLength is false for
	// a total stored without one, whose Length then says nothing.
	Length    float64
	HasLength bool
	// UnpavedLength is the centerline length inside the boundary of the
	// roads left out of a roads total as unpaved (UnpavedLengthRow), in
	// meters; 0 for a total stored without it.
	UnpavedLength float64
	RunID         int64
	ComputedAt    time.Time
}

// Cohort is one highway class's share of a resource's paved area: the
// city_metrics rows of that class. Resources without a cohort split carry
// one cohort named after the resource ("parking", "sidewalks").
type Cohort struct {
	Class    string
	Area     float64 // m^2
	Features int
}

// HexCoverage is one hex's paved area and paved share for a resource.
type HexCoverage struct {
	HexID string
	Area  float64 // m^2
	Share float64 // paved proportion of the hex, 0..1
}

// CityMetricLister is the read surface the city-wide loaders need.
type CityMetricLister interface {
	ListCityMetrics(ctx context.Context, subjects []string) ([]db.CityMetric, error)
}

// HexMetricLister is the read surface the per-hex loaders need.
type HexMetricLister interface {
	ListHexMetrics(ctx context.Context, metric, subject string) ([]db.HexMetric, error)
	HasHexMetric(ctx context.Context, metric string, subjects []string) (bool, error)
}

func subject(t resource.Type) string { return resource.Subject(t) }

func subjects(types []resource.Type) []string {
	out := make([]string, len(types))
	for i, t := range types {
		out[i] = subject(t)
	}
	return out
}

// TotalRows returns t's city totals as metric rows. Every total is written,
// even when 0 (a missing row means "never computed"); Spaces only for parking
// and Length only for sidewalks.
func TotalRows(t resource.Type, tot Totals) []db.CityMetric {
	s := subject(t)
	rows := []db.CityMetric{
		{Metric: metric.PavedArea, Subject: s, Value: tot.Area},
		{Metric: metric.FeatureCount, Subject: s, Value: float64(tot.Features)},
	}
	if t.Bare() == resource.TypeParking {
		rows = append(rows, db.CityMetric{Metric: metric.ParkingSpaces, Subject: s, Value: float64(tot.Spaces)})
	}
	if t.Bare() == resource.TypeSidewalks {
		rows = append(rows, db.CityMetric{Metric: metric.SidewalkLength, Subject: s, Value: tot.Length})
	}
	return rows
}

// UnpavedLengthRow returns the length of road t's total leaves out as unpaved
// as a metric row. It is written even when 0. It says why a city with roads
// has no paved area: a class is stored with no area for a road outside the
// boundary too, or one wholly under a larger road.
func UnpavedLengthRow(t resource.Type, length float64) db.CityMetric {
	return db.CityMetric{Metric: metric.UnpavedLength, Subject: subject(t), Value: length}
}

// CohortRows returns t's cohort split as metric rows. A cohort's Class must
// not be "" (that class is the city total).
func CohortRows(t resource.Type, cohorts []Cohort) []db.CityMetric {
	s := subject(t)
	rows := make([]db.CityMetric, 0, 2*len(cohorts))
	for _, c := range cohorts {
		rows = append(rows,
			db.CityMetric{Metric: metric.PavedArea, Subject: s, Class: c.Class, Value: c.Area},
			db.CityMetric{Metric: metric.FeatureCount, Subject: s, Class: c.Class, Value: float64(c.Features)},
		)
	}
	return rows
}

// HexCoverageRows returns t's per-hex coverage as metric rows.
func HexCoverageRows(t resource.Type, cov []HexCoverage) []db.HexMetric {
	s := subject(t)
	rows := make([]db.HexMetric, 0, 2*len(cov))
	for _, h := range cov {
		rows = append(rows,
			db.HexMetric{HexID: h.HexID, Metric: metric.PavedArea, Subject: s, Value: h.Area},
			db.HexMetric{HexID: h.HexID, Metric: metric.PavedShare, Subject: s, Value: h.Share},
		)
	}
	return rows
}

// pivot splits city metric rows into per-type totals and cohort splits.
// Types missing from rows are absent from both maps. A snapshot holds one run
// per part, so one run writes each subject; should two runs both write it,
// the newer run wins. Cohorts keep the rows' order (by class).
func pivot(rows []db.CityMetric) (map[resource.Type]Totals, map[resource.Type][]Cohort) {
	totals := map[resource.Type]Totals{}
	cohorts := map[resource.Type][]Cohort{}
	cohortRun := map[resource.Type]int64{}
	for _, m := range rows {
		t := resource.Type(m.Subject)
		if m.Class == "" {
			addTotal(totals, t, m)
		} else {
			addCohort(cohorts, cohortRun, t, m)
		}
	}
	return totals, cohorts
}

// addTotal folds one class-"" row into totals[t], restarting it when the row
// comes from a newer run and skipping rows of an older one.
func addTotal(totals map[resource.Type]Totals, t resource.Type, m db.CityMetric) {
	tot, ok := totals[t]
	switch {
	case !ok || m.RunID > tot.RunID:
		tot = Totals{RunID: m.RunID, ComputedAt: m.ComputedAt}
	case m.RunID < tot.RunID:
		return
	}
	switch m.Metric {
	case metric.PavedArea:
		tot.Area = m.Value
	case metric.FeatureCount:
		tot.Features = int(m.Value)
	case metric.ParkingSpaces:
		tot.Spaces = int(m.Value)
	case metric.SidewalkLength:
		tot.Length, tot.HasLength = m.Value, true
	case metric.UnpavedLength:
		tot.UnpavedLength = m.Value
	}
	totals[t] = tot
}

// addCohort folds one cohort row into cohorts[t] (rows arrive ordered by
// class), restarting the split when the row comes from a newer run than
// cohortRun[t] and skipping rows of an older one.
func addCohort(cohorts map[resource.Type][]Cohort, cohortRun map[resource.Type]int64, t resource.Type, m db.CityMetric) {
	if m.Metric != metric.PavedArea && m.Metric != metric.FeatureCount {
		return
	}
	switch run, ok := cohortRun[t]; {
	case !ok || m.RunID > run:
		cohortRun[t], cohorts[t] = m.RunID, nil
	case m.RunID < run:
		return
	}
	list := cohorts[t]
	if n := len(list); n == 0 || list[n-1].Class != m.Class {
		list = append(list, Cohort{Class: m.Class})
	}
	c := &list[len(list)-1]
	if m.Metric == metric.PavedArea {
		c.Area = m.Value
	} else {
		c.Features = int(m.Value)
	}
	cohorts[t] = list
}

// Load reads the totals and cohort splits of types from the resolved
// snapshot in one query.
func Load(ctx context.Context, s CityMetricLister, types []resource.Type) (map[resource.Type]Totals, map[resource.Type][]Cohort, error) {
	rows, err := s.ListCityMetrics(ctx, subjects(types))
	if err != nil {
		return nil, nil, err
	}
	totals, cohorts := pivot(rows)
	return totals, cohorts, nil
}

// LoadTotals reads the city totals of types. Types never computed are absent.
func LoadTotals(ctx context.Context, s CityMetricLister, types []resource.Type) (map[resource.Type]Totals, error) {
	totals, _, err := Load(ctx, s, types)
	return totals, err
}

// LoadTotal reads t's city totals; ok is false when t was never computed.
func LoadTotal(ctx context.Context, s CityMetricLister, t resource.Type) (tot Totals, ok bool, err error) {
	totals, err := LoadTotals(ctx, s, []resource.Type{t})
	if err != nil {
		return Totals{}, false, err
	}
	tot, ok = totals[t]
	return tot, ok, nil
}

// PavedArea is a city's cross-resource paved area in scope: the combined
// total `pvmt all compute` stores (the union of every resource's footprint),
// else the sum of the per-resource totals. deduped is false for the sum, which
// counts the overlap between road, parking and sidewalk footprints more than
// once; it stands in until the combined total is computed.
func PavedArea(ctx context.Context, s CityMetricLister, scope resource.Scope) (area float64, deduped bool, err error) {
	types := append([]resource.Type{resource.TypeCombined.With(scope)}, resource.AllTypes(scope)...)
	totals, err := LoadTotals(ctx, s, types)
	if err != nil {
		return 0, false, err
	}
	if tot, ok := totals[types[0]]; ok {
		return tot.Area, true, nil
	}
	for _, t := range types[1:] {
		area += totals[t].Area
	}
	return area, false, nil
}

// LoadCohorts reads t's cohort split, ordered by class; nil when t has none.
func LoadCohorts(ctx context.Context, s CityMetricLister, t resource.Type) ([]Cohort, error) {
	_, cohorts, err := Load(ctx, s, []resource.Type{t})
	return cohorts[t], err
}

// LoadHexCoverage reads t's per-hex coverage, ordered by hex id; nil when t
// has none.
func LoadHexCoverage(ctx context.Context, s HexMetricLister, t resource.Type) ([]HexCoverage, error) {
	area, err := s.ListHexMetrics(ctx, metric.PavedArea, subject(t))
	if err != nil {
		return nil, err
	}
	share, err := s.ListHexMetrics(ctx, metric.PavedShare, subject(t))
	if err != nil {
		return nil, err
	}
	shareByHex := make(map[string]float64, len(share))
	for _, m := range share {
		shareByHex[m.HexID] = m.Value
	}
	var out []HexCoverage
	for _, m := range area {
		out = append(out, HexCoverage{HexID: m.HexID, Area: m.Value, Share: shareByHex[m.HexID]})
	}
	return out, nil
}

// HasHexCoverage reports whether any of types has per-hex coverage.
func HasHexCoverage(ctx context.Context, s HexMetricLister, types []resource.Type) (bool, error) {
	return s.HasHexMetric(ctx, metric.PavedArea, subjects(types))
}

// LoadCohortsByType reads the cohort splits of types in one query. Types
// without a split are absent.
func LoadCohortsByType(ctx context.Context, s CityMetricLister, types []resource.Type) (map[resource.Type][]Cohort, error) {
	_, cohorts, err := Load(ctx, s, types)
	return cohorts, err
}

// RoadWidth is where the widths of a roads total (Class "") or one highway
// class come from: its carriageways' centerline length, the mean width they
// are buffered to and the mean their tags alone imply (both by length), and
// the length under each measured source. What the sources leave of Length
// is left to tags.
type RoadWidth struct {
	Class        string
	Length       float64 // m
	MeanWidth    float64 // m
	MeanTagWidth float64 // m
	Read         float64 // m of carriageway with its own reading
	Name         float64 // m filled from read roads of the same name
	Near         float64 // m filled from the nearest read roads
	ClassMean    float64 // m filled from the city's shrunk class mean
	Prior        float64 // m filled from the cross-city mean alone

	// ReadCount is the carriageways with their own reading; SampleCount
	// those of them drawn as a sample of the city; IncidentalCount those beside
	// a sample (resource.WidthSampleGroups): streets a sample's imagery
	// happened to show, which take no part in a class mean.
	ReadCount, SampleCount, IncidentalCount int
	// ReadQuantiles describes the MainCount readings class means are taken
	// from: every reading but the incidental ones. Zero when there are none.
	ReadQuantiles Quantiles
	// IncidentalQuantiles describes the incidental readings. Zero when there are
	// none.
	IncidentalQuantiles Quantiles
}

// Quantiles is the 10th, 25th, 50th, 75th and 90th percentile of a set of
// values, in the values' unit.
type Quantiles [5]float64

// QuantilePoints are the proportions Quantiles holds, in order.
var QuantilePoints = [5]float64{0.10, 0.25, 0.50, 0.75, 0.90}

// MainCount is the readings ReadQuantiles describes: sampled streets, and
// streets of a class and direction with no sample, whose every reading
// counts toward its mean.
func (w RoadWidth) MainCount() int { return max(w.ReadCount-w.IncidentalCount, 0) }

// Measured is the length whose width rests on the city's own readings.
func (w RoadWidth) Measured() float64 { return w.Read + w.Name + w.Near + w.ClassMean }

// Tags is the length no measurement reaches.
func (w RoadWidth) Tags() float64 { return max(w.Length-w.Measured()-w.Prior, 0) }

// roadWidthFields pairs each RoadWidth metric with its field.
func roadWidthFields(w *RoadWidth) []struct {
	metric string
	value  *float64
} {
	return []struct {
		metric string
		value  *float64
	}{
		{metric.RoadLength, &w.Length},
		{metric.MeanWidth, &w.MeanWidth},
		{metric.MeanTagWidth, &w.MeanTagWidth},
		{metric.WidthReadLength, &w.Read},
		{metric.WidthNameLength, &w.Name},
		{metric.WidthNearLength, &w.Near},
		{metric.WidthClassLength, &w.ClassMean},
		{metric.WidthPriorLength, &w.Prior},
	}
}

// readQuantileMetrics and incidentalQuantileMetrics are the keys of
// ReadQuantiles and IncidentalQuantiles, in QuantilePoints order.
var (
	readQuantileMetrics = [5]string{metric.WidthReadP10, metric.WidthReadP25, metric.WidthReadMedian,
		metric.WidthReadP75, metric.WidthReadP90}
	incidentalQuantileMetrics = [5]string{metric.WidthIncidentalP10, metric.WidthIncidentalP25, metric.WidthIncidentalMedian,
		metric.WidthIncidentalP75, metric.WidthIncidentalP90}
)

// RoadWidthRows returns t's width summary as metric rows: every length, mean
// and count of every entry, zeros included, so a missing row means "never
// computed". Quantiles are written only for readings there are: a set of
// none has no percentile.
func RoadWidthRows(t resource.Type, widths []RoadWidth) []db.CityMetric {
	s := subject(t)
	var rows []db.CityMetric
	for i := range widths {
		w := &widths[i]
		add := func(key string, v float64) {
			rows = append(rows, db.CityMetric{Metric: key, Subject: s, Class: w.Class, Value: v})
		}
		for _, f := range roadWidthFields(w) {
			add(f.metric, *f.value)
		}
		add(metric.WidthReadCount, float64(w.ReadCount))
		add(metric.WidthSampleCount, float64(w.SampleCount))
		add(metric.WidthIncidentalCount, float64(w.IncidentalCount))
		for q := range QuantilePoints {
			if w.MainCount() > 0 {
				add(readQuantileMetrics[q], w.ReadQuantiles[q])
			}
			if w.IncidentalCount > 0 {
				add(incidentalQuantileMetrics[q], w.IncidentalQuantiles[q])
			}
		}
	}
	return rows
}

// setReadingStat stores a reading-statistics row in w and reports whether m
// was one.
func setReadingStat(w *RoadWidth, key string, v float64) bool {
	switch key {
	case metric.WidthReadCount:
		w.ReadCount = int(v)
		return true
	case metric.WidthSampleCount:
		w.SampleCount = int(v)
		return true
	case metric.WidthIncidentalCount:
		w.IncidentalCount = int(v)
		return true
	}
	for q := range QuantilePoints {
		switch key {
		case readQuantileMetrics[q]:
			w.ReadQuantiles[q] = v
			return true
		case incidentalQuantileMetrics[q]:
			w.IncidentalQuantiles[q] = v
			return true
		}
	}
	return false
}

// NewestRun is rows less those of a subject written by an older run than
// its newest, in their order. A snapshot or latest compute holds one run
// per part, so one run writes each subject; should two runs both write it,
// the newer run's rows are the subject's.
func NewestRun(rows []db.CityMetric) []db.CityMetric {
	newest := map[string]int64{}
	for _, m := range rows {
		newest[m.Subject] = max(newest[m.Subject], m.RunID)
	}
	out := make([]db.CityMetric, 0, len(rows))
	for _, m := range rows {
		if m.RunID == newest[m.Subject] {
			out = append(out, m)
		}
	}
	return out
}

// LoadRoadWidths reads t's width summary from the resolved snapshot: the
// total (Class "") first, then the classes in order. It is empty for a city
// computed before the summary was stored.
func LoadRoadWidths(ctx context.Context, s CityMetricLister, t resource.Type) ([]RoadWidth, error) {
	rows, err := s.ListCityMetrics(ctx, []string{subject(t)})
	if err != nil {
		return nil, err
	}
	var probe RoadWidth
	known := map[string]bool{}
	for _, f := range roadWidthFields(&probe) {
		known[f.metric] = true
	}
	byClass := map[string]*RoadWidth{}
	for _, m := range NewestRun(rows) {
		var scratch RoadWidth
		if !known[m.Metric] && !setReadingStat(&scratch, m.Metric, 0) {
			continue
		}
		w := byClass[m.Class]
		if w == nil {
			w = &RoadWidth{Class: m.Class}
			byClass[m.Class] = w
		}
		if setReadingStat(w, m.Metric, m.Value) {
			continue
		}
		for _, f := range roadWidthFields(w) {
			if f.metric == m.Metric {
				*f.value = m.Value
			}
		}
	}
	out := make([]RoadWidth, 0, len(byClass))
	for _, class := range slices.Sorted(maps.Keys(byClass)) {
		out = append(out, *byClass[class])
	}
	return out, nil
}

// ParkingKind is one kind of parking's part of a parking total
// (resource.ParkingKind).
type ParkingKind struct {
	Kind string
	// Lots is the features of the kind whose center lies inside the
	// boundary.
	Lots int
	// Area is their pavement at ground level inside the boundary, in m², and
	// Spaces their estimated capacity. Both are apportioned hex by hex as
	// the total's spaces are, so the kinds' spaces sum to it; their areas
	// are each feature's own, and count ground two features share twice.
	Area   float64
	Spaces int
}

// Parking is what a parking total is made of.
type Parking struct {
	// Lots is the parking features whose center lies inside the boundary.
	Lots int
	// TaggedSpaces is the part of the total's spaces mappers counted; the
	// rest is estimated from lot area.
	TaggedSpaces int
	// Kinds is the total by kind, ordered by kind; a kind the city has none
	// of is absent.
	Kinds []ParkingKind
	// SurfaceSizes describes the ground area of the surface lots, lot by
	// lot. HasSizes is false when there is none to describe.
	SurfaceSizes Quantiles
	HasSizes     bool
}

// lotSizeMetrics are the keys of Parking.SurfaceSizes, in QuantilePoints
// order.
var lotSizeMetrics = [5]string{metric.ParkingLotAreaP10, metric.ParkingLotAreaP25, metric.ParkingLotAreaMedian,
	metric.ParkingLotAreaP75, metric.ParkingLotAreaP90}

// ByKind reports whether metric m is stored per kind of parking
// (ParkingRows): its class is a kind of parking (resource.ParkingKind), and
// its class "" the total.
func ByKind(m string) bool {
	return m == metric.ParkingLotCount || m == metric.ParkingLotArea || m == metric.ParkingSpaces
}

// ParkingRows returns what t's total is made of as metric rows: every count,
// zeros included, so a missing row means "never computed". The sizes are
// written only when there are lots to describe. A kind's Kind must not be
// "" (that class is the total).
func ParkingRows(t resource.Type, p Parking) []db.CityMetric {
	s := subject(t)
	rows := []db.CityMetric{
		{Metric: metric.ParkingLotCount, Subject: s, Value: float64(p.Lots)},
		{Metric: metric.ParkingSpacesTagged, Subject: s, Value: float64(p.TaggedSpaces)},
	}
	if p.HasSizes {
		for q, key := range lotSizeMetrics {
			rows = append(rows, db.CityMetric{Metric: key, Subject: s, Value: p.SurfaceSizes[q]})
		}
	}
	for _, k := range p.Kinds {
		rows = append(rows,
			db.CityMetric{Metric: metric.ParkingLotCount, Subject: s, Class: k.Kind, Value: float64(k.Lots)},
			db.CityMetric{Metric: metric.ParkingLotArea, Subject: s, Class: k.Kind, Value: k.Area},
			db.CityMetric{Metric: metric.ParkingSpaces, Subject: s, Class: k.Kind, Value: float64(k.Spaces)},
		)
	}
	return rows
}

// LoadParking reads what t's parking total is made of from the resolved
// snapshot. ok is false for a city whose parking was computed before this
// was stored. Should two runs both hold it, the newer run's is read.
func LoadParking(ctx context.Context, s CityMetricLister, t resource.Type) (p Parking, ok bool, err error) {
	rows, err := s.ListCityMetrics(ctx, []string{subject(t)})
	if err != nil {
		return Parking{}, false, err
	}
	var run int64
	for _, m := range rows {
		if m.Metric == metric.ParkingLotCount && m.Class == "" {
			run, ok = max(run, m.RunID), true
		}
	}
	if !ok {
		return Parking{}, false, nil
	}
	kinds := map[string]*ParkingKind{}
	for _, m := range rows {
		switch {
		case m.RunID != run:
		case m.Class == "":
			setParkingTotal(&p, m)
		default:
			setParkingKind(kinds, m)
		}
	}
	for _, class := range slices.Sorted(maps.Keys(kinds)) {
		p.Kinds = append(p.Kinds, *kinds[class])
	}
	return p, true, nil
}

// setParkingTotal stores a class-"" row of a parking subject in p, when it
// is one of the rows ParkingRows writes.
func setParkingTotal(p *Parking, m db.CityMetric) {
	switch m.Metric {
	case metric.ParkingLotCount:
		p.Lots = int(m.Value)
	case metric.ParkingSpacesTagged:
		p.TaggedSpaces = int(m.Value)
	}
	if q := slices.Index(lotSizeMetrics[:], m.Metric); q >= 0 {
		p.SurfaceSizes[q], p.HasSizes = m.Value, true
	}
}

// setParkingKind stores a classed row of a parking subject under its kind,
// when it is one of the rows ParkingRows writes: the subject's cohort rows
// (paved_area, feature_count) are not.
func setParkingKind(kinds map[string]*ParkingKind, m db.CityMetric) {
	var set func(k *ParkingKind)
	switch m.Metric {
	case metric.ParkingLotCount:
		set = func(k *ParkingKind) { k.Lots = int(m.Value) }
	case metric.ParkingLotArea:
		set = func(k *ParkingKind) { k.Area = m.Value }
	case metric.ParkingSpaces:
		set = func(k *ParkingKind) { k.Spaces = int(m.Value) }
	default:
		return
	}
	if kinds[m.Class] == nil {
		kinds[m.Class] = &ParkingKind{Kind: m.Class}
	}
	set(kinds[m.Class])
}
