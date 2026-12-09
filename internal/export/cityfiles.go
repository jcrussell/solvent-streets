package export

import (
	"context"
	"encoding/json"
	"sync"
)

// CitySource is what a city's data files are built from: the entry, the
// snapshot it reads (0 for the entry's own view, as BuildMetaOn takes it),
// its drawn hex grid, and its forecasts, built once and shared by
// forecast.json, hex-cost-summary.json and the scenarios gate.
type CitySource struct {
	Entry      CityEntry
	SnapshotID int64
	Grid       *DrawnGrid
	Forecasts  func() ([]ForecastExport, error)
}

// NewCitySource is a CitySource whose forecasts are built at most once.
func NewCitySource(ctx context.Context, entry CityEntry, snapshotID int64, grid *DrawnGrid) CitySource {
	return CitySource{
		Entry:      entry,
		SnapshotID: snapshotID,
		Grid:       grid,
		Forecasts:  sync.OnceValues(func() ([]ForecastExport, error) { return CityForecasts(ctx, entry) }),
	}
}

// CityForecasts is entry's forecasts at its own resolved forecast settings.
func CityForecasts(ctx context.Context, entry CityEntry) ([]ForecastExport, error) {
	fc := entry.Forecast()
	return BuildForecastsForCity(ctx, entry, &fc)
}

// CityFile is one of a city's data files: `pvmt export` writes it and
// `pvmt serve` serves it, both from Build.
type CityFile struct {
	Name string
	// UsesGrid marks a file built on CitySource.Grid; the others leave it nil.
	UsesGrid bool
	// Build returns the file's document. written is false when a city has
	// no such file: the export writes none, and the server serves doc, the
	// empty document the page reads the same as a missing file.
	Build func(ctx context.Context, src CitySource) (doc any, written bool, err error)
}

// CityFiles are every per-city data file but boundary.geojson, whose
// projector the export and the server derive under different failure rules
// (Exporter.writeBoundary, the server's serveBoundaryGeoJSON).
var CityFiles = []CityFile{
	{Name: HexGridFileName, UsesGrid: true, Build: buildHexGridFile},
	{Name: MetaFileName, UsesGrid: true, Build: buildMetaFile},
	{Name: HexMetricsFileName, UsesGrid: true, Build: buildHexMetricsFile},
	{Name: ForecastFileName, Build: buildForecastFile},
	{Name: HexCostSummaryFileName, Build: buildHexCostSummaryFile},
	{Name: ScenariosFileName, Build: buildScenariosFile},
	{Name: ForecastSeedFileName, Build: buildForecastSeedFile},
}

// buildHexGridFile is the single multi-scope hex grid: one feature per hex
// with nested {all, city|city_same} coverage; a feature with neither city
// key tells the client to hide the scope toggle. The /play board reads its
// road area and decay rate from it too. A city with no hex rows has none.
func buildHexGridFile(ctx context.Context, src CitySource) (any, bool, error) {
	fc, err := BuildHexGeoJSONOn(ctx, src.Entry, src.Grid)
	if err != nil {
		return nil, false, err
	}
	if fc == nil {
		return EmptyHexGrid(), false, nil
	}
	return fc, true, nil
}

func buildMetaFile(ctx context.Context, src CitySource) (any, bool, error) {
	meta, err := BuildMetaOn(ctx, src.Entry, src.SnapshotID, src.Grid)
	return meta, err == nil, err
}

// buildHexMetricsFile is the optional per-hex metrics file (fire response,
// …): a city that never ran `pvmt services compute` has none
// (OptionalDataFileNames).
func buildHexMetricsFile(ctx context.Context, src CitySource) (any, bool, error) {
	hm, err := BuildHexMetricsOn(ctx, src.Entry, src.Grid)
	if err != nil {
		return nil, false, err
	}
	if hm == nil {
		return EmptyHexMetrics(), false, nil
	}
	return hm, true, nil
}

// buildForecastFile rounds for emission on a copy: the hex cost summary
// derives from the same shared forecasts and must see full precision.
func buildForecastFile(_ context.Context, src CitySource) (any, bool, error) {
	forecasts, err := src.Forecasts()
	if err != nil {
		return nil, false, err
	}
	return RoundForecastsForEmission(forecasts), len(forecasts) > 0, nil
}

func buildHexCostSummaryFile(_ context.Context, src CitySource) (any, bool, error) {
	forecasts, err := src.Forecasts()
	if err != nil {
		return nil, false, err
	}
	return BuildHexCostSummary(forecasts), len(forecasts) > 0, nil
}

// buildScenariosFile is written with the forecasts it sits beside.
func buildScenariosFile(ctx context.Context, src CitySource) (any, bool, error) {
	forecasts, err := src.Forecasts()
	if err != nil {
		return nil, false, err
	}
	fc := src.Entry.Forecast()
	data, err := BuildScenariosData(ctx, src.Entry, &fc)
	if err != nil {
		return nil, false, err
	}
	return RoundScenariosForEmission(data), len(forecasts) > 0, nil
}

// buildForecastSeedFile is the interactive WASM controls' seed, already JSON.
func buildForecastSeedFile(ctx context.Context, src CitySource) (any, bool, error) {
	fc := src.Entry.Forecast()
	seed, err := BuildForecastSeed(ctx, &fc, src.Entry.Store)
	if err != nil {
		return nil, false, err
	}
	return json.RawMessage(seed), true, nil
}
