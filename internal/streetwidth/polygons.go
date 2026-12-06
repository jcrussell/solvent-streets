package streetwidth

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/peterstace/simplefeatures/geom"

	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/ingest"
)

// MeasurePolygons measures every sample's ruler against a city's published
// pavement polygons, the ArcGIS layer whose query address is layer, of the
// rows where selects (all of them when it is empty). The layer is fetched
// one cell of cell degrees of the samples' points at a time, four cells at
// once, over the envelope of the cell's rulers. progress, when not nil, is
// told how many cells are done of how many.
func MeasurePolygons(ctx context.Context, client *http.Client, layer, where string, cell float64, samples []Sample,
	progress func(done, cells int)) ([]Truth, error) {
	type cellKey struct{ x, y int }
	cells := map[cellKey][]int{}
	for i, s := range samples {
		k := cellKey{int(math.Floor(s.Lon / cell)), int(math.Floor(s.Lat / cell))}
		cells[k] = append(cells[k], i)
	}
	truths := make([]Truth, len(samples))
	var (
		mu       sync.Mutex
		firstErr error
		done     int
		wg       sync.WaitGroup
	)
	sem := make(chan struct{}, 4)
	for _, idx := range cells {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			err := polygonCell(ctx, client, layer, where, samples, idx, truths)
			mu.Lock()
			defer mu.Unlock()
			if err != nil && firstErr == nil {
				firstErr = err
			}
			done++
			if progress != nil {
				progress(done, len(cells))
			}
		})
	}
	wg.Wait()
	return truths, firstErr
}

// polygonCell fetches the layer over the rulers of samples[idx] and measures
// each of them into truths.
func polygonCell(ctx context.Context, client *http.Client, layer, where string, samples []Sample, idx []int, truths []Truth) error {
	env := geom.Envelope{}
	rulers := make([]geom.Envelope, len(idx))
	for j, i := range idx {
		a, b := TruthRuler(samples[i])
		rulers[j] = geom.Envelope{}.ExpandToIncludeXY(a).ExpandToIncludeXY(b)
		env = env.ExpandToIncludeEnvelope(rulers[j])
	}
	lo, hi, ok := env.MinMaxXYs()
	if !ok {
		return nil
	}
	q := ingest.ArcGISQuery{Endpoint: layer, BBox: [4]float64{lo.Y, lo.X, hi.Y, hi.X}, Where: where, Label: "pavement polygons"}
	rows, err := q.FetchAll(ctx, client)
	if err != nil {
		return err
	}
	polys := make([]geom.Geometry, 0, len(rows))
	for _, r := range rows {
		g, err := geom.UnmarshalGeoJSON(r.Geometry, geom.NoValidate{})
		if err != nil || (g.Type() != geom.TypePolygon && g.Type() != geom.TypeMultiPolygon) {
			continue
		}
		polys = append(polys, g)
	}
	index := geo.NewGeomIndexFromGeoms(polys)
	for j, i := range idx {
		// The layer's order, as a scan of every polygon would give them.
		ids := index.SearchIDs(rulers[j])
		slices.Sort(ids)
		near := make([]geom.Geometry, len(ids))
		for k, id := range ids {
			near[k] = polys[id]
		}
		truths[i] = TruthAt(samples[i], near)
	}
	return nil
}

// polygonCurbsHeader names the columns WritePolygonCurbs writes.
var polygonCurbsHeader = []string{"crop", "left_m", "right_m", "width_m", "flag"}

// WritePolygonCurbs writes one row per sample, the curbs its polygons give
// in ruler meters as a readings CSV has them, the width and the flag, and
// returns how many samples carry each flag.
func WritePolygonCurbs(w io.Writer, samples []Sample, truths []Truth) (map[string]int, error) {
	counts := map[string]int{}
	cw := csv.NewWriter(w)
	if err := cw.Write(polygonCurbsHeader); err != nil {
		return nil, err
	}
	num := func(v float64) string { return strconv.FormatFloat(v, 'f', 4, 64) }
	for i, s := range samples {
		t := truths[i]
		counts[t.Flag]++
		rec := []string{s.Crop, "", "", "", t.Flag}
		if t.Flag != TruthNoPavement {
			rec = []string{s.Crop, num(t.LeftM), num(t.RightM), num(t.WidthM()), t.Flag}
		}
		if err := cw.Write(rec); err != nil {
			return nil, err
		}
	}
	cw.Flush()
	return counts, cw.Error()
}

// ReadPolygonCurbs reads what WritePolygonCurbs wrote, by crop.
func ReadPolygonCurbs(r io.Reader) (map[string]Truth, error) {
	recs, err := csv.NewReader(r).ReadAll()
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 || !slices.Equal(recs[0], polygonCurbsHeader) {
		return nil, errors.New("polygon curbs: unexpected header")
	}
	out := make(map[string]Truth, len(recs)-1)
	for n, rec := range recs[1:] {
		t := Truth{Flag: rec[4]}
		if t.Flag != TruthNoPavement {
			if t.LeftM, err = strconv.ParseFloat(rec[1], 64); err == nil {
				t.RightM, err = strconv.ParseFloat(rec[2], 64)
			}
			if err != nil {
				return nil, fmt.Errorf("polygon curbs row %d: %w", n+2, err)
			}
		}
		out[rec[0]] = t
	}
	return out, nil
}

// The junction rule of polygon curbs taught to a forest (PolygonCurbs).
// Where a crop's ruler crosses a junction, or a lot or a plaza the layer
// draws as roadbed, the polygons give a width no reader should learn: such
// a crop is left out when its width is over junctionLanes lanes of
// junctionLaneM (and at least junctionFloorM) where the street's lanes are
// tagged, or over junctionUntaggedM where they are not. A width under
// minCurbsM is not a street's either.
const (
	junctionLanes     = 2.5
	junctionLaneM     = 3.5
	junctionFloorM    = 14.0
	junctionUntaggedM = 25.0
	minCurbsM         = 2.0
)

// PolygonCurbs are the curbs a city's pavement polygons give its crops, in
// ruler meters, as marked curbs to fit a forest on: those of truths, by
// crop, as WritePolygonCurbs wrote them for samples, the city's points.
// Kept are the crops of samples whose curbs are flagged nothing or
// TruthSplit (the split curb is the mark) and that the junction rule keeps;
// a crop whose pavement runs past the ruler's reach or that is off the
// pavement is left out.
func PolygonCurbs(truths map[string]Truth, samples []Sample) map[string][2]float64 {
	out := map[string][2]float64{}
	for _, s := range samples {
		t, ok := truths[s.Crop]
		if !ok || (t.Flag != "" && t.Flag != TruthSplit) {
			continue
		}
		limit := junctionUntaggedM
		if n, err := strconv.Atoi(strings.TrimSpace(strings.Split(s.Lanes, ";")[0])); err == nil && n != 0 {
			limit = max(junctionLanes*float64(n)*junctionLaneM, junctionFloorM)
		}
		if w := t.WidthM(); w >= minCurbsM && w <= limit {
			out[s.Crop] = [2]float64{t.LeftM, t.RightM}
		}
	}
	return out
}

// PolygonStreets are the streets of samples' crops, by crop, for the
// figures by street of a fit's report.
func PolygonStreets(samples []Sample) map[string]CropStreet {
	out := make(map[string]CropStreet, len(samples))
	for _, s := range samples {
		out[s.Crop] = CropStreet{Street: s.ID, LengthM: s.LengthM}
	}
	return out
}

// CropsByPlace maps the crops of from to those of to at the same point of
// the same street: the polygon curbs of one run's crops are another run's
// where the city was drawn again and kept the point. Scoring a run's
// readings against the polygon curbs, by street, joins the runs by it.
func CropsByPlace(from, to []Sample) map[string]string {
	place := func(s Sample) string { return fmt.Sprintf("%s|%.7f|%.7f", s.ID, s.Lon, s.Lat) }
	crop := make(map[string]string, len(to))
	for _, s := range to {
		crop[place(s)] = s.Crop
	}
	out := make(map[string]string, len(from))
	for _, s := range from {
		if c, ok := crop[place(s)]; ok {
			out[s.Crop] = c
		}
	}
	return out
}
