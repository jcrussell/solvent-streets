package streetwidth

import (
	"context"
	_ "embed" // the review page
	"errors"
	"fmt"
	"html/template"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"

	"github.com/jcrussell/solvent-streets/internal/fsutil"
)

//go:embed review.html
var reviewHTML string

var reviewPage = template.Must(template.New("review").Parse(reviewHTML))

// reviewPoints is the most points of a street a review shows.
const reviewPoints = 8

// A ReviewStreet is one street of a review page: what its width file says
// of it, and some of its points.
type ReviewStreet struct {
	Slug, ID, Class, Name, Lanes, Oneway string
	// Basis is BasisSample or BasisIncidental; Width the street's width in
	// meters as written, empty for a street with none.
	Basis, Width string
	Points       []ReviewPoint
	// TrueColor reports that the points have a true-color crop too.
	TrueColor bool
}

// A ReviewPoint is one measuring point: its crops, relative to the page,
// and what the reader made of it.
type ReviewPoint struct {
	Crop                string
	Infrared, TrueColor string
	Label               string
	// Dropped reports a reading under the confidence floor.
	Dropped bool
}

// WriteReviewPage writes the page of streets, read in run with a reader of
// confidence floor floor.
func WriteReviewPage(w io.Writer, run string, floor float64, streets []ReviewStreet) error {
	return reviewPage.Execute(w, struct {
		Run     string
		Floor   float64
		Streets []ReviewStreet
	}{run, floor, streets})
}

// spread picks up to n of points, spread evenly along them.
func spread[T any](points []T, n int) []T {
	step := max(1, float64(len(points))/float64(n))
	out := make([]T, 0, min(n, len(points)))
	for k := range min(n, len(points)) {
		out = append(out, points[int(float64(k)*step)])
	}
	return out
}

// drawnAgain draws the points of every street of row's city as its run drew
// them, or reports ErrRoadsChanged or ErrDrawChanged.
func drawnAgain(ctx context.Context, db Roads, l Layout, row CityRow) ([]Sample, error) {
	work := l.Work(row.Slug)
	drawn, recorded, err := ReadDrawn(work)
	if err != nil {
		return nil, err
	}
	if recorded {
		now, err := RoadsDigest(ctx, db, row.Name)
		if err != nil {
			return nil, err
		}
		if now != drawn.Roads {
			return nil, ErrRoadsChanged
		}
	}
	samples, _, err := DrawEvery(ctx, db, row.Name)
	if err != nil {
		return nil, err
	}
	if err := sameDraw(work, row, drawn, samples); err != nil {
		return nil, err
	}
	return samples, nil
}

// ErrDrawChanged says drawing a city's streets again does not give the
// points its run drew (the rules that choose the city's streets, or where
// on them the points fall, are not the ones the run drew by), or that the
// run kept nothing to tell by. The crop names the readings are kept under
// would name other points.
var ErrDrawChanged = errors.New("the city's streets cannot be drawn as its run drew them")

// sameDraw checks samples, a city's streets drawn again, against its run's
// draw. A run records the digest of its draw of every street (Drawn.Draw),
// and the two must match.
//
// The stored run 2026-12-05 (and corpus-v3) recorded no digest: it kept
// only its points to read, all.csv for a city read in full and along.csv
// for a sample, and each of those must be drawn again under its crop name,
// of its street, at its place and bearing. Its incidental's points were not
// kept and cannot be checked; a rule change that renames any kept point is
// caught, and the incidental's names move with them.
func sameDraw(work string, row CityRow, drawn Drawn, samples []Sample) error {
	if drawn.Draw != "" {
		if DrawDigest(samples) != drawn.Draw {
			return ErrDrawChanged
		}
		return nil
	}
	name := "along.csv"
	if row.Mode == ModeFull {
		name = "all.csv"
	}
	path := filepath.Join(work, name)
	if !exists(path) {
		return fmt.Errorf("%w: the run kept no %s to check the draw against", ErrDrawChanged, name)
	}
	kept, err := LoadSamples(path)
	if err != nil {
		return err
	}
	byCrop := make(map[string]Sample, len(samples))
	for _, s := range samples {
		byCrop[s.Crop] = s
	}
	for _, k := range kept {
		s, ok := byCrop[k.Crop]
		if !ok || s.ID != k.ID || formatCoord(s.Lon) != formatCoord(k.Lon) || formatCoord(s.Lat) != formatCoord(k.Lat) ||
			formatBearing(s.Bearing) != formatBearing(k.Bearing) {
			return ErrDrawChanged
		}
	}
	return nil
}

// ReviewCity renders the points of the streets ids of one city of a run
// into out and returns the streets for the page, in ids' order. widths is
// the city's width file by street id (WidthFile.ByID); a street that is not
// in it is left out. A point's crop is drawn from infrared, the cache the
// run read; trueColor, when not nil, draws the same crop in true color. A
// point with no imagery is shown without a crop.
//
// The points are drawn again from the stored roads, which is right only
// while they are the roads the run drew from (ErrRoadsChanged when they are
// not; a city of a run that recorded no roads, corpus-v3, cannot be checked)
// and the draw gives the points the run kept (ErrDrawChanged).
func ReviewCity(ctx context.Context, db Roads, l Layout, row CityRow, ids []string, widths map[string]WidthStreet,
	floor float64, infrared, trueColor TileFetcher, zoom int, out string) ([]ReviewStreet, error) {
	samples, err := drawnAgain(ctx, db, l, row)
	if err != nil {
		return nil, err
	}
	byStreet := map[string][]Sample{}
	for _, s := range samples {
		byStreet[s.ID] = append(byStreet[s.ID], s)
	}
	readings := map[string]Reading{}
	for _, name := range []string{"readings.csv", "hreadings.csv"} {
		path := filepath.Join(l.Work(row.Slug), name)
		if !exists(path) {
			continue
		}
		part, err := readFile(path, ReadReadings)
		if err != nil {
			return nil, err
		}
		maps.Copy(readings, part)
	}
	rv := reviewer{slug: row.Slug, floor: floor, zoom: zoom, out: out, readings: readings,
		kinds: []reviewKind{{"cir", infrared}, {"rgb", trueColor}}}
	var streets []ReviewStreet
	for _, id := range ids {
		w, ok := widths[id]
		if !ok || len(byStreet[id]) == 0 {
			continue
		}
		st := ReviewStreet{Slug: row.Slug, ID: id, Class: w.Class, Name: w.Name, Oneway: w.Oneway,
			Basis: w.Basis, Width: w.Width, Lanes: byStreet[id][0].Lanes, TrueColor: trueColor != nil}
		for _, s := range spread(byStreet[id], reviewPoints) {
			p, err := rv.point(ctx, s)
			if err != nil {
				return nil, err
			}
			st.Points = append(st.Points, p)
		}
		streets = append(streets, st)
	}
	return streets, nil
}

// reviewKind is one rendering of a review's crops: the directory its crops
// go in under the page's, and the tiles they are drawn from (nil for none).
type reviewKind struct {
	dir   string
	tiles TileFetcher
}

// reviewer draws the points of one city's review.
type reviewer struct {
	slug     string
	floor    float64
	zoom     int
	out      string
	readings map[string]Reading
	kinds    []reviewKind // color infrared, then true color
}

// point draws s's crops, each with the ruler and the curbs read, and says
// what the reader made of the point.
func (rv reviewer) point(ctx context.Context, s Sample) (ReviewPoint, error) {
	p := ReviewPoint{Crop: s.Crop, Label: "not read"}
	r, read := rv.readings[s.Crop]
	if read {
		p.Dropped = r.Conf() < rv.floor
		p.Label = fmt.Sprintf("%.1f m, confidence %.1f", r.Width(), r.Conf())
		if p.Dropped {
			p.Label += ", dropped"
		}
	}
	name := rv.slug + "__" + s.Crop + ".jpg"
	for i, kind := range rv.kinds {
		if kind.tiles == nil {
			continue
		}
		crop, err := Render(ctx, kind.tiles, rv.zoom, s)
		if ctx.Err() != nil {
			return p, ctx.Err()
		}
		if err != nil {
			if i == 0 {
				p.Label = "no imagery in the cache"
			}
			continue
		}
		marked := WithRuler(crop, s, rv.zoom)
		if read {
			drawCurb(marked, r.Left, rulerColor)
			drawCurb(marked, r.Right, centerColor)
		}
		if err := writeJPEG(filepath.Join(rv.out, kind.dir, name), marked); err != nil {
			return p, err
		}
		if i == 0 {
			p.Infrared = kind.dir + "/" + name
		} else {
			p.TrueColor = kind.dir + "/" + name
		}
	}
	return p, nil
}

// drawCurb draws a curb read at meters on the ruler: a line down the crop.
func drawCurb(crop *image.RGBA, meters float64, c color.RGBA) {
	x := int(math.Round(meters / MetersPerPixel))
	fillRect(crop, x-1, 0, 2, CropPixels, c)
}

func writeJPEG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	return fsutil.WriteFileFunc(path, resultPerm, func(w io.Writer) error { return jpeg.Encode(w, img, &jpeg.Options{Quality: 88}) })
}
