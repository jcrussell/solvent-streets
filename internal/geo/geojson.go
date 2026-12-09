package geo

import (
	"encoding/json"
	"fmt"
)

// GeoJSON geometry type names, as they appear in a geometry's "type".
const (
	GeomPoint              = "Point"
	GeomMultiPoint         = "MultiPoint"
	GeomLineString         = "LineString"
	GeomMultiLineString    = "MultiLineString"
	GeomPolygon            = "Polygon"
	GeomMultiPolygon       = "MultiPolygon"
	GeomGeometryCollection = "GeometryCollection"
)

// rawGeometry is a GeoJSON geometry with its coordinates left undecoded.
type rawGeometry struct {
	Type        string          `json:"type"`
	Coordinates json.RawMessage `json:"coordinates"`
}

// ParseLonLatPolygons reads a GeoJSON Polygon or MultiPolygon as lon/lat
// polygons (a Polygon is one), and returns its type. Coordinates decode as
// [2]float64, so a third value (elevation) is dropped. Any other type is an
// error.
func ParseLonLatPolygons(gjson string) (string, []LonLatPolygon, error) {
	var raw rawGeometry
	if err := json.Unmarshal([]byte(gjson), &raw); err != nil {
		return "", nil, fmt.Errorf("parse geometry: %w", err)
	}
	switch raw.Type {
	case GeomPolygon:
		var rings LonLatPolygon
		if err := json.Unmarshal(raw.Coordinates, &rings); err != nil {
			return raw.Type, nil, fmt.Errorf("parse polygon coordinates: %w", err)
		}
		return raw.Type, []LonLatPolygon{rings}, nil
	case GeomMultiPolygon:
		var polys []LonLatPolygon
		if err := json.Unmarshal(raw.Coordinates, &polys); err != nil {
			return raw.Type, nil, fmt.Errorf("parse multipolygon coordinates: %w", err)
		}
		return raw.Type, polys, nil
	}
	return raw.Type, nil, fmt.Errorf("unsupported geometry type %q, want Polygon or MultiPolygon", raw.Type)
}

// LonLatParts returns a GeoJSON geometry's type and its vertex runs: the
// line of a LineString, each line of a MultiLineString, each ring of a
// Polygon, and one one-vertex run for a Point. Other types, and
// coordinates that do not parse, have no runs.
func LonLatParts(gjson string) (string, [][][2]float64) {
	var raw rawGeometry
	if json.Unmarshal([]byte(gjson), &raw) != nil {
		return "", nil
	}
	switch raw.Type {
	case GeomPoint:
		var c [2]float64
		if json.Unmarshal(raw.Coordinates, &c) != nil {
			return raw.Type, nil
		}
		return raw.Type, [][][2]float64{{c}}
	case GeomLineString:
		var c [][2]float64
		if json.Unmarshal(raw.Coordinates, &c) != nil {
			return raw.Type, nil
		}
		return raw.Type, [][][2]float64{c}
	case GeomMultiLineString, GeomPolygon:
		var c [][][2]float64
		if json.Unmarshal(raw.Coordinates, &c) != nil {
			return raw.Type, nil
		}
		return raw.Type, c
	}
	return raw.Type, nil
}

// ParseLonLatPoint reads a GeoJSON Point's [lon, lat]. A Point with no
// coordinates reads as [0, 0].
func ParseLonLatPoint(gjson string) ([2]float64, bool) {
	var pt struct {
		Type        string     `json:"type"`
		Coordinates [2]float64 `json:"coordinates"`
	}
	if err := json.Unmarshal([]byte(gjson), &pt); err != nil || pt.Type != GeomPoint {
		return [2]float64{}, false
	}
	return pt.Coordinates, true
}
