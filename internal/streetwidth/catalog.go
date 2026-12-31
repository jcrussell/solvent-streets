package streetwidth

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/httpio"
	"github.com/jcrussell/solvent-streets/internal/ingest"
)

// Raster is one source image of an imagery service's catalog: for NAIP, a
// quarter quadrangle of one flight.
type Raster struct {
	Name string
	// ResolutionM is the ground size of a pixel as flown and Flown the
	// flight's date, yyyy-mm-dd, both read from the name. They are zero and
	// empty for a name that does not carry them.
	ResolutionM float64
	Flown       string
	// rings is the footprint, in longitude and latitude.
	rings [][][2]float64
}

// Covers reports whether lon/lat lies in the raster's footprint.
func (r Raster) Covers(lon, lat float64) bool {
	in := false
	for _, ring := range r.rings {
		for i, j := 0, len(ring)-1; i < len(ring); j, i = i, i+1 {
			a, b := ring[i], ring[j]
			if (a[1] > lat) != (b[1] > lat) && lon < (b[0]-a[0])*(lat-a[1])/(b[1]-a[1])+a[0] {
				in = !in
			}
		}
	}
	return in
}

// ErrNoCatalog is a source whose service has no catalog to ask.
var ErrNoCatalog = errors.New("the imagery source has no catalog")

// maxCatalogBytes bounds one catalog answer.
const maxCatalogBytes = 64 << 20

// Catalog returns the rasters of src whose footprints meet the box, which is
// in longitude and latitude. An export service draws black where it holds
// none (ErrNoImagery), so an empty answer says a fetch there is wasted.
// Rasters coarser than src.CoarsestM are left out.
func Catalog(ctx context.Context, client *http.Client, src Source, minLon, minLat, maxLon, maxLat float64) ([]Raster, error) {
	if src.ExportURL == "" || src.CatalogWhere == "" {
		return nil, ErrNoCatalog
	}
	q := url.Values{
		"geometry":       {fmt.Sprintf("%.7f,%.7f,%.7f,%.7f", minLon, minLat, maxLon, maxLat)},
		"geometryType":   {"esriGeometryEnvelope"},
		"inSR":           {"4326"},
		"outSR":          {"4326"},
		"spatialRel":     {"esriSpatialRelIntersects"},
		"where":          {src.CatalogWhere},
		"outFields":      {"Name"},
		"returnGeometry": {"true"},
		"f":              {"json"},
	}
	address := strings.TrimSuffix(src.ExportURL, "/exportImage") + "/query?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	body, err := httpio.Do(client, req, maxCatalogBytes)
	if err != nil {
		return nil, fmt.Errorf("catalog %s: %w", address, err)
	}
	// The fields are matched to ArcGIS's own names (error, features,
	// exceededTransferLimit, attributes.Name, geometry.rings) by
	// encoding/json's case-insensitive match.
	var answer struct {
		Error                 *ingest.ArcGISError
		ExceededTransferLimit bool
		Features              []struct {
			Attributes struct {
				Name string
			}
			Geometry struct {
				Rings [][][2]float64
			}
		}
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, fmt.Errorf("catalog %s: %w", address, err)
	}
	// ArcGIS reports a failed query in the body of an HTTP 200.
	if msg, ok := answer.Error.Summary(); ok {
		return nil, fmt.Errorf("catalog %s: %s", address, msg)
	}
	if answer.ExceededTransferLimit {
		return nil, fmt.Errorf("catalog %s: more rasters than one answer holds", address)
	}
	rasters := make([]Raster, 0, len(answer.Features))
	for _, f := range answer.Features {
		r := Raster{Name: f.Attributes.Name, rings: f.Geometry.Rings}
		r.ResolutionM, r.Flown = naipName(r.Name)
		if src.CoarsestM > 0 && (r.ResolutionM == 0 || r.ResolutionM > src.CoarsestM) {
			continue
		}
		rasters = append(rasters, r)
	}
	return rasters, nil
}

// naipRaster is a NAIP raster name, as m_4208343_sw_17_060_20241002: the
// quadrangle, its quarter, the UTM zone, the pixel in centimeters and the
// flight date. Some states' rasters write the quarter in capitals and the
// pixel in two digits, as m_3709102_NE_15_30_20240806 (Missouri, Pennsylvania
// and West Virginia, 2026-11-28). A single digit is meters, as
// m_4712230_nw_10_1_20170815 (Washington state, 2017).
var naipRaster = regexp.MustCompile(`^m_\d+_[a-zA-Z]{2}_\d+_(\d{1,3})_(\d{4})(\d{2})(\d{2})`)

// naipName reads the pixel size, in meters, and the flight date from a NAIP
// raster name, or returns zero and "" for another name.
func naipName(name string) (resolutionM float64, flown string) {
	m := naipRaster.FindStringSubmatch(name)
	if m == nil {
		return 0, ""
	}
	pixel, _ := strconv.Atoi(m[1])
	resolutionM = float64(pixel)
	if len(m[1]) > 1 {
		resolutionM /= 100
	}
	return resolutionM, m[2] + "-" + m[3] + "-" + m[4]
}

// Flight is the samples under the rasters of one flight date and pixel size.
type Flight struct {
	ResolutionM float64
	Flown       string
	Rasters     int
	Samples     int
}

// Coverage counts samples by the flight that covers each, latest flight
// first, and the samples no raster covers. Where footprints overlap, a
// sample is counted under the latest flight, which is what a service of the
// latest imagery draws.
func Coverage(rasters []Raster, samples []Sample) (flights []Flight, uncovered int) {
	type key struct {
		flown string
		res   float64
	}
	at := map[key]int{}
	used := map[string]bool{}
	for _, s := range samples {
		best := -1
		for i, r := range rasters {
			if r.Covers(s.Lon, s.Lat) && (best < 0 || r.Flown > rasters[best].Flown) {
				best = i
			}
		}
		if best < 0 {
			uncovered++
			continue
		}
		r := rasters[best]
		k := key{r.Flown, r.ResolutionM}
		i, ok := at[k]
		if !ok {
			i = len(flights)
			at[k] = i
			flights = append(flights, Flight{ResolutionM: r.ResolutionM, Flown: r.Flown})
		}
		flights[i].Samples++
		if !used[r.Name] {
			used[r.Name] = true
			flights[i].Rasters++
		}
	}
	slices.SortFunc(flights, func(a, b Flight) int {
		if c := strings.Compare(b.Flown, a.Flown); c != 0 {
			return c
		}
		return cmp.Compare(a.ResolutionM, b.ResolutionM)
	})
	return flights, uncovered
}
