package db

import (
	"context"
	"database/sql"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jcrussell/solvent-streets/internal/featattr"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

// v050LastMigration is the highest migration version v0.5.0 shipped: every
// database a v0.5.0 user has records exactly 001_init.sql.
const v050LastMigration = 1

// v050 is what seedV050 stores: the values the upgrade test reads back.
var v050 = struct {
	slug, name, configID string
	boundary             string
	roads                []Feature
	configHash           string
	snapshot             string
	pavedArea            float64
	roadsDigest          string
}{
	slug:     "tinytown",
	name:     "Tinytown",
	configID: "cfg-v050",
	boundary: `{"type":"Polygon","coordinates":[[[-97.75,30.26],[-97.73,30.26],[-97.73,30.28],[-97.75,30.28],[-97.75,30.26]]]}`,
	roads: []Feature{
		{ID: "way/1", Name: "Main Street", Tags: map[string]string{"highway": "residential"},
			GeometryJSON: `{"type":"LineString","coordinates":[[-97.745,30.265],[-97.735,30.265]]}`, SourceAPI: "overpass"},
		{ID: "way/2", Name: "Oak Avenue", Tags: map[string]string{"highway": "primary"},
			GeometryJSON: `{"type":"LineString","coordinates":[[-97.74,30.262],[-97.74,30.278]]}`, SourceAPI: "overpass"},
	},
	configHash:  "hash-v050",
	snapshot:    "spring",
	pavedArea:   1234.5,
	roadsDigest: "digest-roads",
}

// sinceV050 is every migration after v0.5.0, each with a check that what it
// added works through the store's real API on the data a v0.5.0 user already
// has. TestUpgrade_PopulatedV050 fails until each new migration has an entry:
// adding 003_*.sql means appending one here.
var sinceV050 = []struct {
	version int
	check   func(t *testing.T, ctx context.Context, root *RootStore, cityID int64)
}{
	{2, func(t *testing.T, ctx context.Context, root *RootStore, cityID int64) {
		t.Helper()
		// 002_feature_attributes.sql: a measured width of a road ingested
		// under v0.5.0 is stored and read back, and becomes an input.
		store := root.ForCity(cityID)
		road := v050.roads[0].ID
		confidence := 0.9
		observed := time.Unix(1_700_000_000, 0).UTC()
		if err := store.ReplaceFeatureAttributes(ctx, resource.TypeRoads, featattr.Width, []FeatureAttribute{{
			FeatureID: road, Value: 7.5, Method: featattr.MethodRead, Source: "upgrade-test",
			Confidence: &confidence, ObservedAt: observed,
		}}); err != nil {
			t.Fatalf("ReplaceFeatureAttributes on a v0.5.0 road: %v", err)
		}
		got, err := store.ListFeatureAttributes(ctx, resource.TypeRoads, featattr.Width)
		if err != nil {
			t.Fatalf("ListFeatureAttributes: %v", err)
		}
		if len(got) != 1 || got[0].FeatureID != road || got[0].Value != 7.5 || !got[0].ObservedAt.Equal(observed) {
			t.Fatalf("ListFeatureAttributes = %+v, want one row: %s width 7.5 observed %v", got, road, observed)
		}
		input := AttributeInput(resource.TypeRoads, featattr.Width)
		digests, err := store.InputDigests(ctx, input)
		if err != nil {
			t.Fatalf("InputDigests: %v", err)
		}
		if digests[input] == "" {
			t.Errorf("InputDigests[%s] = %q, want the stored width's digest", input, digests[input])
		}
	}},
}

// TestUpgrade_PopulatedV050 migrates a populated v0.5.0 database the way the
// binary does on open. The fixture is built from the migrations v0.5.0
// shipped (checked against releasedMigrations, so it is the released 001,
// not a copy) and filled in every table they create, as a v0.5.0 pvmt left
// it: one city with a boundary, ingested features, runs with their inputs,
// results, a working state and a snapshot. Open must carry it to the current
// version with every row intact, each migration since v0.5.0 must work on
// it (sinceV050), and a second open must change nothing. A squash (a
// schemaGeneration bump) makes v0.5.0 databases unsupported, and this test
// is then rebuilt on the new generation's first release.
func TestUpgrade_PopulatedV050(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "pvmt.db")

	cityID, before := buildV050(t, ctx, path)

	root, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("Open(v0.5.0 database): %v", err)
	}
	t.Cleanup(func() { _ = root.Close() })

	latest := latestMigration(t)
	if got, want := recordedVersions(t, ctx, root.db), versionsThrough(latest); !slices.Equal(got, want) {
		t.Fatalf("schema_version after upgrade = %v, want %v", got, want)
	}
	var gen int
	if err := root.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&gen); err != nil {
		t.Fatalf("user_version: %v", err)
	}
	if gen != schemaGeneration {
		t.Errorf("user_version after upgrade = %d, want %d", gen, schemaGeneration)
	}

	after := tableCounts(t, ctx, root.db)
	for table, want := range before {
		if table == "schema_version" {
			continue // checked above: the upgrade adds a row per migration
		}
		if got := after[table]; got != want {
			t.Errorf("%s holds %d rows after upgrade, want %d (the v0.5.0 rows)", table, got, want)
		}
	}

	checkV050Rows(t, ctx, root, cityID)

	var covered []int
	for _, m := range sinceV050 {
		covered = append(covered, m.version)
		t.Run("migration "+strconv.Itoa(m.version), func(t *testing.T) {
			m.check(t, ctx, root, cityID)
		})
	}
	if want := versionsThrough(latest)[v050LastMigration:]; !slices.Equal(covered, want) {
		t.Errorf("sinceV050 checks migrations %v, want %v: give each migration after v0.5.0 an entry", covered, want)
	}

	// A second open of the upgraded database runs nothing and changes nothing.
	first := dbState(t, ctx, root.db)
	if err := root.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	again, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	t.Cleanup(func() { _ = again.Close() })
	if got := dbState(t, ctx, again.db); got != first {
		t.Errorf("second Open changed the database:\ngot:\n%s\nwant:\n%s", got, first)
	}
}

// buildV050 creates the database at path as v0.5.0 did (stamp the
// generation, apply the migrations it shipped), fills every table, closes it,
// and returns the city's id and each table's row count.
func buildV050(t *testing.T, ctx context.Context, path string) (cityID int64, counts map[string]int) {
	t.Helper()
	d := openRaw(t, path)
	if err := checkGeneration(ctx, d); err != nil {
		t.Fatalf("stamp generation: %v", err)
	}
	if err := migrateFS(ctx, d, shippedMigrations(t, v050LastMigration), "migrations"); err != nil {
		t.Fatalf("apply v0.5.0 migrations: %v", err)
	}
	if got, want := recordedVersions(t, ctx, d), versionsThrough(v050LastMigration); !slices.Equal(got, want) {
		t.Fatalf("v0.5.0 fixture schema_version = %v, want %v", got, want)
	}
	cityID = seedV050(t, ctx, d)
	counts = tableCounts(t, ctx, d)
	for table, n := range counts {
		if n == 0 {
			t.Errorf("v0.5.0 fixture leaves %s empty, want a row in every table so the upgrade carries one", table)
		}
	}
	if err := d.Close(); err != nil {
		t.Fatalf("close v0.5.0 fixture: %v", err)
	}
	return cityID, counts
}

// shippedMigrations is the embedded migrations through version last, each
// required to be byte-identical to the release that shipped it
// (releasedMigrations), so a fixture built from them is the released schema.
func shippedMigrations(t *testing.T, last int) fs.FS {
	t.Helper()
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		t.Fatalf("read migrations: %v", err)
	}
	out := fstest.MapFS{}
	for _, e := range entries {
		if migrationVersion(e.Name()) > last {
			continue
		}
		data, err := fs.ReadFile(migrationsFS, "migrations/"+e.Name())
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		want, ok := releasedMigrations.files[e.Name()]
		if !ok {
			t.Fatalf("%s is not pinned in releasedMigrations, so it is not known to be the released file", e.Name())
		}
		if got := migrationSum(data); got != want {
			t.Fatalf("%s sha256 = %s, want the released %s", e.Name(), got, want)
		}
		out["migrations/"+e.Name()] = &fstest.MapFile{Data: data}
	}
	return out
}

// migrationVersion is the numeric prefix of a migration file name, as
// migrateFS parses it; 0 for a name it would skip.
func migrationVersion(name string) int {
	prefix, _, ok := strings.Cut(name, "_")
	if !ok || !strings.HasSuffix(name, ".sql") {
		return 0
	}
	v, err := strconv.Atoi(prefix)
	if err != nil {
		return 0
	}
	return v
}

// latestMigration is the highest embedded migration version: where Open
// leaves every database.
func latestMigration(t *testing.T) int {
	t.Helper()
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		t.Fatalf("read migrations: %v", err)
	}
	latest := 0
	for _, e := range entries {
		latest = max(latest, migrationVersion(e.Name()))
	}
	return latest
}

// versionsThrough is 1..last, the schema_version rows of a database that has
// applied every migration through last.
func versionsThrough(last int) []int {
	out := make([]int, last)
	for i := range out {
		out[i] = i + 1
	}
	return out
}

func recordedVersions(t *testing.T, ctx context.Context, d *sql.DB) []int {
	t.Helper()
	versions, err := queryAll(ctx, d, "schema versions", `SELECT version FROM schema_version ORDER BY version`, nil,
		func(rows *sql.Rows) (int, error) {
			var v int
			err := rows.Scan(&v)
			return v, err
		})
	if err != nil {
		t.Fatal(err)
	}
	return versions
}

// tableCounts is the row count of every table in d.
func tableCounts(t *testing.T, ctx context.Context, d *sql.DB) map[string]int {
	t.Helper()
	counts := map[string]int{}
	for _, table := range listTables(t, ctx, d) {
		var n int
		// table comes from sqlite_master, not from input.
		if err := d.QueryRowContext(ctx, `SELECT COUNT(*) FROM "`+table+`"`).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		counts[table] = n
	}
	return counts
}

// dbState is d's schema, recorded versions and row counts as one string, to
// compare two opens.
func dbState(t *testing.T, ctx context.Context, d *sql.DB) string {
	t.Helper()
	schema, err := queryAll(ctx, d, "schema",
		`SELECT type || ' ' || name || ': ' || COALESCE(sql, '') FROM sqlite_master ORDER BY type, name`, nil,
		func(rows *sql.Rows) (string, error) {
			var s string
			err := rows.Scan(&s)
			return s, err
		})
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString(strings.Join(schema, "\n"))
	b.WriteString("\nversions " + fmtInts(recordedVersions(t, ctx, d)))
	counts := tableCounts(t, ctx, d)
	for _, table := range slices.Sorted(maps.Keys(counts)) {
		b.WriteString("\n" + table + " " + strconv.Itoa(counts[table]))
	}
	return b.String()
}

func fmtInts(vs []int) string {
	s := make([]string, len(vs))
	for i, v := range vs {
		s[i] = strconv.Itoa(v)
	}
	return strings.Join(s, ",")
}

// seedV050 fills every table 001_init.sql creates with the rows a v0.5.0 pvmt
// wrote after an ingest, a compute and `pvmt snapshots create`, in SQL against
// that schema alone (today's store writes tables v0.5.0 did not have). It
// returns the city's id.
func seedV050(t *testing.T, ctx context.Context, d *sql.DB) int64 {
	t.Helper()
	const at = 1_690_000_000 // unix seconds, before the upgrade
	exec := func(query string, args ...any) sql.Result {
		t.Helper()
		res, err := d.ExecContext(ctx, query, args...)
		if err != nil {
			t.Fatalf("seed v0.5.0: %s: %v", query, err)
		}
		return res
	}
	geometry := func(geoJSON string) []byte {
		t.Helper()
		b, err := encodeGeometry(geoJSON)
		if err != nil {
			t.Fatalf("encode %s: %v", geoJSON, err)
		}
		return b
	}

	res := exec(`INSERT INTO cities (slug, name, config_id) VALUES (?, ?, ?)`, v050.slug, v050.name, v050.configID)
	cityID, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("city id: %v", err)
	}

	exec(`INSERT INTO city_boundaries (city_id, geometry_json, source, fetched_at) VALUES (?, ?, 'nominatim', ?)`,
		cityID, v050.boundary, at)
	for _, f := range v050.roads {
		exec(`INSERT INTO features (city_id, resource_type, id, name, tags, geometry, source_api, fetched_at)
			VALUES (?, 'roads', ?, ?, ?, ?, ?, ?)`,
			cityID, f.ID, f.Name, `{"highway":"`+f.Tags["highway"]+`"}`, geometry(f.GeometryJSON), f.SourceAPI, at)
	}
	exec(`INSERT INTO features (city_id, resource_type, id, name, tags, geometry, source_api, fetched_at)
		VALUES (?, 'facility-fire', 'node/9', 'Station 1', '{"amenity":"fire_station"}', ?, 'overpass', ?)`,
		cityID, geometry(`{"type":"Point","coordinates":[-97.74,30.27]}`), at)
	exec(`INSERT INTO city_inputs (city_id, input, digest, ingested_at, fetched_at, feature_count) VALUES
		(?, 'boundary', 'digest-boundary', ?, ?, 0),
		(?, 'roads', ?, ?, ?, 2),
		(?, 'facility-fire', 'digest-fire', ?, ?, 1)`,
		cityID, at, at, cityID, v050.roadsDigest, at, at, cityID, at, at)
	exec(`INSERT INTO ingest_attempts (city_id, input, source, started_at, finished_at, outcome, feature_count)
		VALUES (?, 'roads', 'overpass', ?, ?, 'ok', 2)`, cityID, at, at+5)

	roadsRun := exec(`INSERT INTO runs (city_id, producer, config_hash, computed_at) VALUES (?, 'roads', ?, ?)`,
		cityID, v050.configHash, at+60)
	roadsRunID, err := roadsRun.LastInsertId()
	if err != nil {
		t.Fatalf("run id: %v", err)
	}
	fireRun := exec(`INSERT INTO runs (city_id, producer, config_hash, computed_at) VALUES (?, 'service:fire', ?, ?)`,
		cityID, v050.configHash, at+60)
	fireRunID, err := fireRun.LastInsertId()
	if err != nil {
		t.Fatalf("run id: %v", err)
	}
	exec(`INSERT INTO run_inputs (run_id, input, digest) VALUES (?, 'boundary', 'digest-boundary'), (?, 'roads', ?)`,
		roadsRunID, roadsRunID, v050.roadsDigest)
	exec(`INSERT INTO run_facilities (run_id, facility_id, name, source, lon, lat) VALUES (?, 'node/9', 'Station 1', 'osm', -97.74, 30.27)`,
		fireRunID)
	exec(`INSERT INTO city_metrics (run_id, metric, subject, class, value) VALUES (?, 'paved_area', 'roads', '', ?), (?, 'paved_area', 'roads', 'residential', 600)`,
		roadsRunID, v050.pavedArea, roadsRunID)
	exec(`INSERT INTO hex_metrics (run_id, hex_id, metric, subject, value, ref) VALUES
		(?, '8a489e3000fffff', 'paved_area', 'roads', 300, ''),
		(?, '8a489e3000fffff', 'fire_response_s', '', 240, 'node/9')`, roadsRunID, fireRunID)
	exec(`INSERT INTO working_parts (city_id, config_hash, compute_epoch, part, run_id) VALUES (?, ?, 2, 'roads', ?), (?, ?, 2, 'service:fire', ?)`,
		cityID, v050.configHash, roadsRunID, cityID, v050.configHash, fireRunID)

	b := exec(`INSERT INTO snapshot_boundaries (city_id, digest, geometry_json, source) VALUES (?, 'digest-boundary', ?, 'nominatim')`,
		cityID, v050.boundary)
	boundaryID, err := b.LastInsertId()
	if err != nil {
		t.Fatalf("boundary id: %v", err)
	}
	s := exec(`INSERT INTO snapshots (name, created_at, compute_epoch) VALUES (?, ?, 2)`, v050.snapshot, at+120)
	snapshotID, err := s.LastInsertId()
	if err != nil {
		t.Fatalf("snapshot id: %v", err)
	}
	exec(`INSERT INTO snapshot_cities (snapshot_id, city_id, config_hash, hex_edge_m, boundary_id) VALUES (?, ?, ?, 100, ?)`,
		snapshotID, cityID, v050.configHash, boundaryID)
	exec(`INSERT INTO snapshot_parts (snapshot_id, city_id, part, run_id) VALUES (?, ?, 'roads', ?), (?, ?, 'service:fire', ?)`,
		snapshotID, cityID, roadsRunID, snapshotID, cityID, fireRunID)
	return cityID
}

// checkV050Rows reads the seeded v0.5.0 city, features, boundary and inputs
// back through the store's API, then its results (checkV050Results).
func checkV050Rows(t *testing.T, ctx context.Context, root *RootStore, cityID int64) {
	t.Helper()
	cities, err := root.ListCities(ctx)
	if err != nil {
		t.Fatalf("ListCities: %v", err)
	}
	if len(cities) != 1 || cities[0].ID != cityID || cities[0].Slug != v050.slug || cities[0].Name != v050.name {
		t.Errorf("ListCities = %+v, want one city %d %s %q", cities, cityID, v050.slug, v050.name)
	}

	store := root.ForCity(cityID)
	roads, err := store.ListFeatures(ctx, resource.TypeRoads)
	if err != nil {
		t.Fatalf("ListFeatures(roads): %v", err)
	}
	if len(roads) != len(v050.roads) {
		t.Fatalf("ListFeatures(roads) returned %d roads, want %d", len(roads), len(v050.roads))
	}
	for i, want := range v050.roads {
		got := roads[i]
		if got.ID != want.ID || got.Name != want.Name || got.Tags["highway"] != want.Tags["highway"] || got.GeometryJSON != want.GeometryJSON {
			t.Errorf("road %d = %s %q %v %s, want %s %q %v %s", i,
				got.ID, got.Name, got.Tags, got.GeometryJSON, want.ID, want.Name, want.Tags, want.GeometryJSON)
		}
	}

	boundary, err := store.GetBoundary(ctx)
	if err != nil {
		t.Fatalf("GetBoundary: %v", err)
	}
	if boundary != v050.boundary {
		t.Errorf("GetBoundary = %s, want %s", boundary, v050.boundary)
	}

	digests, err := store.InputDigests(ctx, string(resource.TypeRoads))
	if err != nil {
		t.Fatalf("InputDigests: %v", err)
	}
	if got := digests[string(resource.TypeRoads)]; got != v050.roadsDigest {
		t.Errorf("roads input digest = %q, want %q", got, v050.roadsDigest)
	}
	checkV050Results(t, ctx, store)
}

// checkV050Results reads the seeded v0.5.0 runs, results and snapshot back
// through the store's API.
func checkV050Results(t *testing.T, ctx context.Context, store Store) {
	t.Helper()
	view, err := store.ViewSnapshot(ctx)
	if err != nil {
		t.Fatalf("ViewSnapshot: %v", err)
	}
	if view == nil || view.Name != v050.snapshot || view.ConfigHash != v050.configHash || len(view.Parts) != 2 {
		t.Fatalf("ViewSnapshot = %+v, want snapshot %q under %s with 2 parts", view, v050.snapshot, v050.configHash)
	}
	for _, p := range view.Parts {
		if p.Part == string(resource.TypeRoads) && p.Inputs[string(resource.TypeRoads)] != v050.roadsDigest {
			t.Errorf("snapshot roads part read roads %q, want %q", p.Inputs[string(resource.TypeRoads)], v050.roadsDigest)
		}
	}

	metrics, err := store.ListCityMetrics(ctx, []string{string(resource.TypeRoads)})
	if err != nil {
		t.Fatalf("ListCityMetrics: %v", err)
	}
	if len(metrics) != 2 || metrics[0].Class != "" || metrics[0].Value != v050.pavedArea {
		t.Errorf("ListCityMetrics(roads) = %+v, want 2 rows, the city-wide paved_area %v first", metrics, v050.pavedArea)
	}

	hexes, err := store.ListHexMetrics(ctx, "fire_response_s", "")
	if err != nil {
		t.Fatalf("ListHexMetrics: %v", err)
	}
	if len(hexes) != 1 || hexes[0].Value != 240 || hexes[0].Ref != "node/9" {
		t.Errorf("ListHexMetrics(fire_response_s) = %+v, want one hex of 240 s from node/9", hexes)
	}

	latest, err := store.LatestCompute(ctx, v050.configHash)
	if err != nil {
		t.Fatalf("LatestCompute: %v", err)
	}
	if len(latest) != 2 {
		t.Errorf("LatestCompute(%s) = %+v, want the 2 working parts", v050.configHash, latest)
	}
}
