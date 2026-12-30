package export

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/jcrussell/solvent-streets/internal/resource"
)

// CompareFileName is the site-level rollup a multi-city export writes beside
// cities.json for the Compare and Totals pages.
// Without it those tabs fetch meta.json, scenarios.json, forecast_seed.json and
// forecast.json for every city before rendering anything: ~1,100 requests and
// ~21 MB raw for a 277-city site, whatever the tag filter. They read a small
// slice of each, so the rollup carries exactly that slice, in the same shape.
const CompareFileName = "compare.json"

// CompareFileVersion is compare.json's format version. The client falls back
// to the per-city files when the version is not one it knows, or the file is
// absent (`pvmt serve` does not serve it).
//
// History: 2 adds the city scope's stats, paved area and paved share, and
// the widths block. 3 adds the data's date and the length of each stat.
const CompareFileVersion = 3

// CompareJSON is compare.json: one entry per exported city, each holding the
// parts of its data files the Compare and Totals pages read. Every field
// keeps its per-city file's name and shape, so the client consumes an entry
// exactly as it would the four files, and a value matches the file it came
// from byte for byte (both are written from the same rounded emission).
type CompareJSON struct {
	V      int           `json:"v"`
	Cities []CompareCity `json:"cities"`
}

// CompareCity is one city's slice. A part is absent when its file was not
// written (e.g. no forecast for a city that was never computed), as a 404 is
// for the per-city fetch.
type CompareCity struct {
	Slug      string                       `json:"slug"`
	Meta      *compareMeta                 `json:"meta,omitempty"`
	Seed      *compareSeed                 `json:"seed,omitempty"`
	Scenarios map[string][]compareScenario `json:"scenarios,omitempty"`
	Forecast  []compareForecast            `json:"forecast,omitempty"`
}

type compareMeta struct {
	SnapshotDate string        `json:"snapshot_date,omitempty"`
	Stats        []compareStat `json:"stats"`
	CityArea     float64       `json:"city_area,omitempty"`
	TotalPaved   float64       `json:"total_paved,omitempty"`
	PavedShare   float64       `json:"paved_share,omitempty"`
	// CityStats, CityTotalPaved and CityPavedShare are the city scope's
	// (MetaJSON's), which the tabs show under the city scope.
	CityStats      []compareStat `json:"city_stats,omitempty"`
	CityTotalPaved float64       `json:"city_total_paved,omitempty"`
	CityPavedShare float64       `json:"city_paved_share,omitempty"`
	// Widths is the part of meta.json's widths the Compare tab reads.
	Widths *compareWidths `json:"widths,omitempty"`
	// Metrics is the one summary of meta.json's metrics Compare reads, so
	// its residents are the Data tab's.
	Metrics *compareMetrics `json:"metrics,omitempty"`
	// MissingResources and FailingSources are MetaJSON's: the layers a city
	// has no data for, or only part of. The tabs leave such a city out of
	// the rankings that need the layer, so a rollup without them would rank
	// a layer that was never fetched as a measured zero.
	MissingResources []string            `json:"missing_resources,omitempty"`
	FailingSources   map[string][]string `json:"failing_sources,omitempty"`
}

type compareMetrics struct {
	Population *compareMetric `json:"population,omitempty"`
}

type compareMetric struct {
	Total *float64 `json:"total,omitempty"`
}

// compareWidths is WidthsJSON less its classes and readings, with the total
// cut down to the length, the two mean widths and the length read.
type compareWidths struct {
	Scope       string                `json:"scope"`
	Measured    bool                  `json:"measured"`
	Total       compareWidthTotal     `json:"total"`
	Uncertainty *WidthUncertaintyJSON `json:"uncertainty,omitempty"`
}

type compareWidthTotal struct {
	LengthM        float64 `json:"length_m"`
	MeanWidthM     float64 `json:"mean_width_m"`
	MeanTagWidthM  float64 `json:"mean_tag_width_m"`
	LengthBySource struct {
		Read float64 `json:"read"`
	} `json:"length_m_by_width_source"`
}

type compareStat struct {
	ResourceType  string  `json:"resource_type"`
	Area          float64 `json:"area"`
	LengthM       float64 `json:"length_m,omitempty"`
	ParkingSpaces int     `json:"parking_spaces,omitempty"`
}

// compareSeed keeps the cohorts and areas the tabs read, the horizon, and the
// settings the Aggregate divergence note compares: every per-city setting
// that moves a city's dollars (initial PCI, decay, growth, treatment cycle,
// cost multiplier, cost tiers). cost_tiers passes through verbatim so that
// comparison sees exactly the seed's value.
type compareSeed struct {
	InitialPCI          float64         `json:"initial_pci"`
	DecayRate           float64         `json:"decay_rate"`
	GrowthRate          float64         `json:"growth_rate"`
	TreatmentCycleYears float64         `json:"treatment_cycle_years"`
	CostMultiplier      float64         `json:"cost_multiplier"`
	HorizonYears        int             `json:"horizon_years"`
	CostTiers           json.RawMessage `json:"cost_tiers,omitempty"`
	MaintainedArea      float64         `json:"maintained_area,omitempty"`
	CityMaintainedArea  float64         `json:"city_maintained_area,omitempty"`
	Cohorts             []CohortSeed    `json:"cohorts,omitempty"`
	CityCohorts         []CohortSeed    `json:"city_cohorts,omitempty"`
}

// compareScenario is the baseline (first) scenario of a scope, with only the
// per-year values the tabs plot.
type compareScenario struct {
	Years []compareYear `json:"years"`
}

type compareYear struct {
	PCI             float64 `json:"pci"`
	Area            float64 `json:"area,omitempty"`
	AnnualNeed      float64 `json:"annual_need"`
	DeferredBacklog float64 `json:"deferred_backlog"`
}

// compareForecast is the roads entry of forecast.json, solvency fields only
// (ForecastExport's, under the same keys).
type compareForecast struct {
	ResourceType     string   `json:"resource_type"`
	BreakEvenBudget  float64  `json:"break_even_budget,omitempty"`
	CurrentBudget    float64  `json:"current_budget,omitempty"`
	TippingPointYear *int     `json:"tipping_point_year,omitempty"`
	FundingGap       *float64 `json:"funding_gap,omitempty"`
	RoadsArea        float64  `json:"roads_area,omitempty"`
	// InitialPCISource is ForecastExport's field.
	InitialPCISource string `json:"initial_pci_source,omitempty"`
	// Funding keeps only how to rank and label the budget: the city page shows
	// its sources.
	Funding *compareFunding `json:"funding,omitempty"`
}

type compareFunding struct {
	Grade    string `json:"grade"`
	Reported bool   `json:"reported,omitempty"`
}

// compareCityFromDir builds slug's entry from the data files exported into
// dataDir, a directory under root. A missing file leaves its part absent; a malformed one is an error,
// since the exporter just wrote it.
func compareCityFromDir(root *os.Root, slug, dataDir string) (CompareCity, error) {
	c := CompareCity{Slug: slug}
	var meta compareMeta
	if ok, err := readDataFile(root, dataDir, MetaFileName, &meta); err != nil {
		return c, err
	} else if ok {
		c.Meta = &meta
	}
	var seed compareSeed
	if ok, err := readDataFile(root, dataDir, ForecastSeedFileName, &seed); err != nil {
		return c, err
	} else if ok {
		c.Seed = &seed
	}
	var scenarios map[string][]compareScenario
	if ok, err := readDataFile(root, dataDir, ScenariosFileName, &scenarios); err != nil {
		return c, err
	} else if ok {
		c.Scenarios = map[string][]compareScenario{}
		for scope, list := range scenarios {
			if len(list) > 0 {
				c.Scenarios[scope] = list[:1]
			}
		}
	}
	roads, err := readRoadsForecast(root, dataDir)
	if err != nil {
		return c, err
	}
	c.Forecast = roads
	return c, nil
}

// readRoadsForecast returns forecast.json's roads entry as a one-element
// slice, or nil when the file or the entry is absent.
func readRoadsForecast(root *os.Root, dataDir string) ([]compareForecast, error) {
	var forecasts []compareForecast
	ok, err := readDataFile(root, dataDir, ForecastFileName, &forecasts)
	if err != nil || !ok {
		return nil, err
	}
	for _, f := range forecasts {
		if f.ResourceType == string(resource.TypeRoads) {
			return []compareForecast{f}, nil
		}
	}
	return nil, nil
}

// readDataFile decodes dataDir/name, under root, into v. It reports false,
// with no error, when the file does not exist.
func readDataFile(root *os.Root, dataDir, name string, v any) (bool, error) {
	raw, err := root.ReadFile(filepath.Join(dataDir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read %s: %w", name, err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return false, fmt.Errorf("decode %s: %w", name, err)
	}
	return true, nil
}
