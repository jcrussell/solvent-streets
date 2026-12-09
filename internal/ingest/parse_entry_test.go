package ingest

import (
	"context"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

// Byte-level entry points for the parse-layer tests. Production code reads
// pages and responses through the fetch loops, which parse once and hand the
// parsed values on.

// arcgisErrorMessage is the byte-level entry point used by the parse tests; it parses
// then delegates to arcgisErrorMessageFromPage. A parse failure returns ok=false.
func arcgisErrorMessage(body []byte) (string, bool) {
	page, err := parseArcGISPage(body)
	if err != nil {
		return "", false
	}
	return arcgisErrorMessageFromPage(page)
}

// parseArcGISGeoJSON is the byte-level entry point used by the parse tests: one
// page parsed with the default id field and mapped through the roads adapter.
func parseArcGISGeoJSON(data []byte, resourceType resource.Type, baseIndex int) ([]db.Feature, int, error) {
	page, err := parseArcGISPage(data)
	if err != nil {
		return nil, 0, err
	}
	rows, rawIDs := rowsFromArcGISPage(context.Background(), page, defaultOIDField, resource.SourceArcGIS, baseIndex)
	return roadFeaturesFromRows(rows, resourceType), len(rawIDs), nil
}

// parseWaterResponse parses one Overpass water response body and
// assembles its GeoJSON. It is the single-response entry point exercised by
// the parse-layer tests; fetchOSMWater splits the fetch and assembles via
// assembleWaterGeoJSON.
func parseWaterResponse(ctx context.Context, data []byte, bbox [4]float64, landProbes LandProbes) (string, error) {
	elements, err := parseWaterElements(data)
	if err != nil {
		return "", err
	}
	return assembleWaterGeoJSON(ctx, elements, bbox, landProbes)
}
