package geo

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// Extent is the running envelope of the points added to it: x is the
// longitude for lon/lat points. Start one with NewExtent.
type Extent struct {
	MinX, MinY, MaxX, MaxY float64
}

// NewExtent returns an extent holding no points.
func NewExtent() Extent {
	return Extent{MinX: math.Inf(1), MinY: math.Inf(1), MaxX: math.Inf(-1), MaxY: math.Inf(-1)}
}

// Add grows e to hold (x, y).
func (e *Extent) Add(x, y float64) {
	if x < e.MinX {
		e.MinX = x
	}
	if x > e.MaxX {
		e.MaxX = x
	}
	if y < e.MinY {
		e.MinY = y
	}
	if y > e.MaxY {
		e.MaxY = y
	}
}

// Empty reports whether no point was added to e.
func (e *Extent) Empty() bool { return math.IsInf(e.MinX, 1) }

// MaxSpan is the larger of e's width and height, or 0 when e is empty.
func (e *Extent) MaxSpan() float64 {
	if e.Empty() {
		return 0
	}
	return math.Max(e.MaxX-e.MinX, e.MaxY-e.MinY)
}

// RingBBox returns the envelope of ring's [x, y] points.
func RingBBox(ring [][2]float64) (minX, minY, maxX, maxY float64) {
	e := NewExtent()
	for _, p := range ring {
		e.Add(p[0], p[1])
	}
	return e.MinX, e.MinY, e.MaxX, e.MaxY
}

// lonLatBBox validates a lon/lat extent as a [south, west, north, east]
// bbox.
func lonLatBBox(e Extent) ([4]float64, error) {
	if e.Empty() {
		return [4]float64{}, errors.New("no coordinates found")
	}
	if e.MinY < -90 || e.MaxY > 90 {
		return [4]float64{}, fmt.Errorf("latitude out of range [-90, 90]: got [%f, %f]", e.MinY, e.MaxY)
	}
	if e.MinX < -180 || e.MaxX > 180 {
		return [4]float64{}, fmt.Errorf("longitude out of range [-180, 180]: got [%f, %f]", e.MinX, e.MaxX)
	}
	if e.MinY >= e.MaxY {
		return [4]float64{}, fmt.Errorf("south (%f) must be less than north (%f)", e.MinY, e.MaxY)
	}
	if e.MinX >= e.MaxX {
		return [4]float64{}, fmt.Errorf("west (%f) must be less than east (%f)", e.MinX, e.MaxX)
	}
	// A longitude span exceeding 180° means the boundary straddles the
	// antimeridian (±180°): the accumulated min/max lons enclose the wrong,
	// globe-spanning arc, which averages to a bogus center and picks a
	// wrong-hemisphere UTM zone. Reject rather than silently produce garbage.
	if e.MaxX-e.MinX > 180 {
		return [4]float64{}, fmt.Errorf("longitude span %f exceeds 180: antimeridian-crossing boundaries unsupported", e.MaxX-e.MinX)
	}
	return [4]float64{e.MinY, e.MinX, e.MaxY, e.MaxX}, nil
}

// visitCoords recursively traverses nested JSON arrays, adding leaf coordinates
// to the accumulator. depth indicates the nesting level: 0 means v is a
// coordinate [lon, lat, ...].
func visitCoords(v json.RawMessage, depth int, acc *Extent) error {
	if depth == 0 {
		var coord []float64
		if err := json.Unmarshal(v, &coord); err != nil {
			return err
		}
		if len(coord) < 2 {
			return errors.New("coordinate has fewer than 2 values")
		}
		acc.Add(coord[0], coord[1])
		return nil
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(v, &arr); err != nil {
		return err
	}
	for _, el := range arr {
		if err := visitCoords(el, depth-1, acc); err != nil {
			return err
		}
	}
	return nil
}

// BBoxFromGeoJSON extracts a bounding box [south, west, north, east] from a
// GeoJSON Polygon or MultiPolygon geometry.
func BBoxFromGeoJSON(geometryJSON string) ([4]float64, error) {
	var raw struct {
		Type        string          `json:"type"`
		Coordinates json.RawMessage `json:"coordinates"`
	}
	if err := json.Unmarshal([]byte(geometryJSON), &raw); err != nil {
		return [4]float64{}, fmt.Errorf("parse geometry: %w", err)
	}

	acc := NewExtent()

	// Polygon coordinates: [ring][point] → depth 2
	// MultiPolygon coordinates: [polygon][ring][point] → depth 3
	switch raw.Type {
	case GeomPolygon:
		if err := visitCoords(raw.Coordinates, 2, &acc); err != nil {
			return [4]float64{}, fmt.Errorf("parse polygon coordinates: %w", err)
		}
	case GeomMultiPolygon:
		if err := visitCoords(raw.Coordinates, 3, &acc); err != nil {
			return [4]float64{}, fmt.Errorf("parse multipolygon coordinates: %w", err)
		}
	default:
		return [4]float64{}, fmt.Errorf("unsupported geometry type %q, want Polygon or MultiPolygon", raw.Type)
	}

	return lonLatBBox(acc)
}

// CenterFromBBox returns the center (lon, lat) of a [south, west, north, east] bbox.
func CenterFromBBox(bbox [4]float64) (lon, lat float64) {
	lat = (bbox[0] + bbox[2]) / 2
	lon = (bbox[1] + bbox[3]) / 2
	return lon, lat
}

// Degree lengths on the WGS84 ellipsoid. PadBBox takes them at their
// shortest so a pad is never less than asked: a degree of latitude is
// shortest at the equator (110.574 km), and a degree of longitude at
// latitude φ is at least the equatorial 111.32 km times cos φ.
// MetersPerDegreeEquator is also the usual rough length of any degree, for
// approximations that need no better.
const (
	metersPerDegreeLat     = 110574.0
	MetersPerDegreeEquator = 111320.0
)

// PadBBox grows a [south, west, north, east] bbox by at least m meters on
// every side. The longitude pad is taken at the edge farther from the
// equator, where a degree is shortest, so no side gets less than m; the
// latitudes are clamped to ±90.
func PadBBox(bbox [4]float64, m float64) [4]float64 {
	dLat := m / metersPerDegreeLat
	lat := math.Max(math.Abs(bbox[0]), math.Abs(bbox[2]))
	cos := math.Cos(lat * math.Pi / 180)
	dLon := 180.0 // at a pole every longitude is within m
	if cos > 1e-9 {
		dLon = math.Min(180, m/(MetersPerDegreeEquator*cos))
	}
	return [4]float64{
		math.Max(-90, bbox[0]-dLat),
		math.Max(-180, bbox[1]-dLon),
		math.Min(90, bbox[2]+dLat),
		math.Min(180, bbox[3]+dLon),
	}
}
