package streetwidth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// square is the footprint ring of the box 0.9 degrees on a side whose
// south-west corner is lon, 42.
func square(lon float64) string {
	e := lon + 0.9
	return fmt.Sprintf(`[[[%g,42],[%g,42.9],[%g,42.9],[%g,42],[%g,42]]]`, lon, lon, e, e, lon)
}

func TestCatalogAndCoverage(t *testing.T) {
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Path + "?" + r.URL.RawQuery
		// Two flights side by side, with the 2025 one lapping over the 2024,
		// a raster named in the other style, an overview a careless query would
		// also get, and a raster of 1 m.
		_, _ = w.Write([]byte(`{"features":[
			{"attributes":{"Name":"m_4208343_sw_17_060_20241002"},"geometry":{"rings":` + square(-84) + `}},
			{"attributes":{"Name":"m_4208344_se_17_030_20250905"},"geometry":{"rings":` + square(-83.5) + `}},
			{"attributes":{"Name":"m_3709102_NE_15_30_20240806"},"geometry":{"rings":` + square(-84) + `}},
			{"attributes":{"Name":"Ov_i02_L01_R0000018F_C00000122.tif"},"geometry":{"rings":` + square(-83.5) + `}},
			{"attributes":{"Name":"m_4712230_nw_10_1_20170815"},"geometry":{"rings":` + square(-84) + `}}]}`))
	}))
	defer srv.Close()
	src := Source{ExportURL: srv.URL + "/ImageServer/exportImage", CatalogWhere: "year_ts IS NOT NULL"}

	rasters, err := Catalog(context.Background(), http.DefaultClient, src, -84, 42, -82, 43)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/ImageServer/query?", "geometry=-84.0000000%2C42.0000000%2C-82.0000000%2C43.0000000",
		"geometryType=esriGeometryEnvelope", "where=year_ts+IS+NOT+NULL", "inSR=4326", "outSR=4326"} {
		if !strings.Contains(query, want) {
			t.Errorf("query %s lacks %s", query, want)
		}
	}
	if len(rasters) != 5 || rasters[0].ResolutionM != 0.6 || rasters[0].Flown != "2024-10-02" ||
		rasters[1].ResolutionM != 0.3 || rasters[1].Flown != "2025-09-05" ||
		rasters[2].ResolutionM != 0.3 || rasters[2].Flown != "2024-08-06" || rasters[3].Flown != "" ||
		rasters[4].ResolutionM != 1 || rasters[4].Flown != "2017-08-15" {
		t.Fatalf("rasters = %+v", rasters)
	}

	at := func(lon float64) Sample { return Sample{Lon: lon, Lat: 42.5} }
	// Two samples under 2024 alone, one where the flights overlap, one under
	// 2025 alone and one east of both.
	flights, uncovered := Coverage(rasters[:2], []Sample{at(-83.9), at(-83.8), at(-83.3), at(-82.9), at(-82)})
	want := []Flight{
		{ResolutionM: 0.3, Flown: "2025-09-05", Rasters: 1, Samples: 2},
		{ResolutionM: 0.6, Flown: "2024-10-02", Rasters: 1, Samples: 2},
	}
	if len(flights) != 2 || flights[0] != want[0] || flights[1] != want[1] || uncovered != 1 {
		t.Errorf("flights = %+v, uncovered %d; want %+v, 1", flights, uncovered, want)
	}
}

func TestCatalog_Errors(t *testing.T) {
	ctx := context.Background()
	// A source that names no catalog query is not asked.
	noCatalog := Source{Name: "an image service without a catalog", ExportURL: "https://imagery.invalid/exportImage"}
	if _, err := Catalog(ctx, http.DefaultClient, noCatalog, 0, 0, 1, 1); !errors.Is(err, ErrNoCatalog) {
		t.Errorf("a source with no catalog: err = %v, want ErrNoCatalog", err)
	}
	for name, body := range map[string]string{
		"an error in an HTTP 200": `{"error":{"code":400,"message":"Invalid query"}}`,
		"a clipped answer":        `{"exceededTransferLimit":true,"features":[]}`,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(body))
		}))
		src := Source{ExportURL: srv.URL + "/exportImage", CatalogWhere: "1=1"}
		if _, err := Catalog(ctx, http.DefaultClient, src, 0, 0, 1, 1); err == nil {
			t.Errorf("%s: got no error", name)
		}
		srv.Close()
	}
}
