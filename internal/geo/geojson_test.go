package geo

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseLonLatPolygons(t *testing.T) {
	sq := LonLatPolygon{{{0, 0}, {1, 0}, {1, 1}, {0, 0}}}
	for _, c := range []struct {
		gjson, wantType string
		want            []LonLatPolygon
		wantErr         string
	}{
		{`{"type":"Polygon","coordinates":[[[0,0],[1,0],[1,1],[0,0]]]}`, GeomPolygon, []LonLatPolygon{sq}, ""},
		{`{"type":"MultiPolygon","coordinates":[[[[0,0,9],[1,0],[1,1],[0,0]]],[[[0,0],[1,0],[1,1],[0,0]]]]}`, GeomMultiPolygon, []LonLatPolygon{sq, sq}, ""},
		{`{"type":"LineString","coordinates":[[0,0],[1,1]]}`, GeomLineString, nil, "unsupported geometry type"},
		{`{"type":"Polygon","coordinates":[0]}`, GeomPolygon, nil, "parse polygon coordinates"},
		{`not json`, "", nil, "parse geometry"},
	} {
		gtype, got, err := ParseLonLatPolygons(c.gjson)
		if gtype != c.wantType || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q %v, want %q %v", c.gjson, gtype, got, c.wantType, c.want)
		}
		if (err == nil) != (c.wantErr == "") || (err != nil && !strings.Contains(err.Error(), c.wantErr)) {
			t.Errorf("%s: err %v, want %q", c.gjson, err, c.wantErr)
		}
	}
}

func TestLonLatParts(t *testing.T) {
	for _, c := range []struct {
		gjson, wantType string
		want            [][][2]float64
	}{
		{`{"type":"Point","coordinates":[1,2]}`, GeomPoint, [][][2]float64{{{1, 2}}}},
		{`{"type":"LineString","coordinates":[[1,2],[3,4]]}`, GeomLineString, [][][2]float64{{{1, 2}, {3, 4}}}},
		{`{"type":"MultiLineString","coordinates":[[[1,2],[3,4]],[[5,6],[7,8]]]}`, GeomMultiLineString, [][][2]float64{{{1, 2}, {3, 4}}, {{5, 6}, {7, 8}}}},
		{`{"type":"Polygon","coordinates":[[[0,0],[1,0],[1,1],[0,0]]]}`, GeomPolygon, [][][2]float64{{{0, 0}, {1, 0}, {1, 1}, {0, 0}}}},
		{`{"type":"MultiPolygon","coordinates":[]}`, GeomMultiPolygon, nil},
		{`{"type":"Point"}`, GeomPoint, nil},
		{`not json`, "", nil},
	} {
		gtype, got := LonLatParts(c.gjson)
		if gtype != c.wantType || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q %v, want %q %v", c.gjson, gtype, got, c.wantType, c.want)
		}
	}
}

func TestParseLonLatPoint(t *testing.T) {
	for _, c := range []struct {
		gjson  string
		want   [2]float64
		wantOK bool
	}{
		{`{"type":"Point","coordinates":[-122.4,37.8]}`, [2]float64{-122.4, 37.8}, true},
		{`{"type":"Point"}`, [2]float64{}, true},
		{`{"type":"LineString","coordinates":[[0,0],[1,1]]}`, [2]float64{}, false},
		{`not json`, [2]float64{}, false},
	} {
		got, ok := ParseLonLatPoint(c.gjson)
		if got != c.want || ok != c.wantOK {
			t.Errorf("%s: got %v %v, want %v %v", c.gjson, got, ok, c.want, c.wantOK)
		}
	}
}
