package geo

import (
	"fmt"
	"math"

	"github.com/peterstace/simplefeatures/carto"
	"github.com/peterstace/simplefeatures/geom"
)

// Projector converts between WGS84 lon/lat degrees and a projected planar
// coordinate system in meters. *UTMProjector is the production
// implementation; depending on the interface (rather than the concrete
// type) lets callers — chiefly tests — substitute a fake projection.
type Projector interface {
	// ToProjected converts WGS84 (lon, lat) degrees to projected (x, y) meters.
	ToProjected(lon, lat float64) (float64, float64)
	// FromProjected converts projected (x, y) meters to WGS84 (lon, lat) degrees.
	FromProjected(x, y float64) (float64, float64)
}

// UTMProjector converts between WGS84 (lon/lat degrees) and UTM Transverse
// Mercator (meters). Zone is auto-detected from longitude. Works anywhere
// with ~1m accuracy. The projection math is delegated to simplefeatures'
// carto package; this type adapts it to our (lon, lat) float64 ergonomics and
// exposes the resolved Zone/Northern for callers that need them.
//
// INVARIANT: always construct via NewUTMProjector. The unexported carto
// projection is required by ToProjected/FromProjected, so a zero-value or
// struct-literal UTMProjector (e.g. &UTMProjector{Zone: 10}) is invalid and
// will nil-panic on first use. Zone/Northern are exported for reading only;
// setting them by hand does not configure the projection.
type UTMProjector struct {
	Zone     int
	Northern bool // true for northern hemisphere

	utm *carto.UTM // the actual projection; nil unless built by NewUTMProjector
}

// UTMLonSpanExceeds reports whether the longitude span between minLon and
// maxLon exceeds `degrees`. NewUTMProjector resolves a SINGLE UTM zone from the
// bbox center longitude, and Transverse Mercator distortion grows with distance
// from that zone's central meridian — a UTM zone is only 6° wide by design, and
// area/length error becomes material for coverage stats well before the bbox
// spans a full zone. Call sites use this to WARN (never fail) when a city's
// bbox is too wide to be faithfully represented by one zone; the projector
// itself stays a total, error-free constructor.
func UTMLonSpanExceeds(minLon, maxLon, degrees float64) bool {
	return math.Abs(maxLon-minLon) > degrees
}

// UTMZoneWidthDeg is the longitude a UTM zone spans.
const UTMZoneWidthDeg = 6.0

// BBoxExceedsUTMZone reports whether bbox ([south, west, north, east]) is
// wider than one UTM zone, the span past which the single zone a projector
// picks distorts areas near the edges (see UTMLonSpanExceeds). Every caller
// that warns about an oversized city asks here.
func BBoxExceedsUTMZone(bbox [4]float64) bool {
	return UTMLonSpanExceeds(bbox[1], bbox[3], UTMZoneWidthDeg)
}

// ProjectorForBoundary derives a boundary's bbox ([south, west, north, east])
// and the UTM projector centered on it. It is the one derivation of a city's
// projection: compute, export and the boundary-area and water-subtraction
// math all project through it, so their meters and hex ids agree.
func ProjectorForBoundary(boundaryGJSON string) ([4]float64, *UTMProjector, error) {
	bbox, err := BBoxFromGeoJSON(boundaryGJSON)
	if err != nil {
		return [4]float64{}, nil, err
	}
	lon, lat := CenterFromBBox(bbox)
	return bbox, NewUTMProjector(lon, lat), nil
}

// NewUTMProjector creates a UTM projector for the given lon/lat center point.
//
// ACCURACY LIMIT: exactly one UTM zone is chosen from the center longitude and
// used for the whole projection. Coordinates far from that zone's central
// meridian accumulate Transverse Mercator distortion, so a bbox spanning much
// more than a single 6° zone will have distorted areas/lengths near its edges.
// Callers that care should check UTMLonSpanExceeds on the bbox and warn.
func NewUTMProjector(lon, lat float64) *UTMProjector {
	// Resolve the zone ourselves rather than via carto.NewUTMFromLocation: that
	// constructor returns an error for lon/lat outside [-180,180]/[-80,84] and
	// applies the Norway/Svalbard zone exceptions, neither of which we want. We
	// clamp out-of-range longitudes into [1,60] (TestUTMZone_Antimeridian pins
	// this) and use plain 6° bands everywhere.
	zone := int(math.Floor((lon+180)/6)) + 1
	zone = max(zone, 1)
	zone = min(zone, 60)
	northern := lat >= 0

	hemi := "N"
	if !northern {
		hemi = "S"
	}
	// Feed the clamped zone to carto via its code-string constructor (carto.UTM
	// has unexported fields, so NewUTMFromCode is the only way to build one from
	// a zone we computed). The code is always well-formed here — zone is in
	// [1,60] and hemi is "N"/"S" — so the error is unreachable; we panic rather
	// than thread an error through this total constructor. Anyone who later
	// loosens the zone clamp must revisit this (and the constructor signature).
	u, err := carto.NewUTMFromCode(fmt.Sprintf("%02d%s", zone, hemi))
	if err != nil {
		panic(fmt.Sprintf("geo: invalid UTM code for zone %d hemi %s: %v", zone, hemi, err))
	}

	return &UTMProjector{
		Zone:     zone,
		Northern: northern,
		utm:      u,
	}
}

// Code is the projection's UTM zone code: the zone number, two digits, and
// N or S for the hemisphere ("10N").
func (u *UTMProjector) Code() string {
	return u.utm.Code()
}

// ToProjected converts WGS84 (lon, lat) degrees to UTM (easting, northing) in meters.
func (u *UTMProjector) ToProjected(lon, lat float64) (float64, float64) {
	xy := u.utm.Forward(geom.XY{X: lon, Y: lat})
	return xy.X, xy.Y
}

// FromProjected converts UTM (easting, northing) in meters to WGS84 (lon, lat) degrees.
func (u *UTMProjector) FromProjected(x, y float64) (float64, float64) {
	ll := u.utm.Reverse(geom.XY{X: x, Y: y})
	return ll.X, ll.Y
}
