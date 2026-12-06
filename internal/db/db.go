package db

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/internal/resource"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// dsnPragmas is the query string appended to the db path to form the
// sqlite DSN. busy_timeout avoids spurious
// "database is locked" errors, and foreign_keys(on) enforces the FK
// constraints the schema declares (SQLite defaults them off).
//
// _txlock=immediate makes every BeginTx take the write lock up front. Write
// transactions here read before they write (CommitLatest reads its base
// manifest, DeleteSnapshot its parts, gc its orphans). A DEFERRED one that
// loses a race with another process fails with SQLITE_BUSY_SNAPSHOT (517),
// which busy_timeout cannot retry; IMMEDIATE waits out busy_timeout at BEGIN
// instead, and reads the newest committed state once it holds the lock.
//
// WAL is deliberately not in the DSN: journal_mode(WAL) there rewrites the
// file header on connect, before checkGeneration can refuse a file that is
// not ours. Open switches to WAL (enableWAL) only once
// the file is accepted; WAL is persistent in the file, so every later
// connection inherits it.
const dsnPragmas = "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(on)&_txlock=immediate"

type Feature struct {
	ID           string
	ResourceType resource.Type
	Name         string
	Tags         map[string]string
	GeometryJSON string // GeoJSON geometry
	SourceAPI    string
	FetchedAt    time.Time
}

// ResourceFeatures converts stored rows to the resource.Feature form the
// geometry passes consume (id, name, tags, geometry, source).
func ResourceFeatures(rows []Feature) []resource.Feature {
	out := make([]resource.Feature, len(rows))
	for i, r := range rows {
		out[i] = resource.Feature{ID: r.ID, Name: r.Name, Tags: r.Tags, GeometryJSON: r.GeometryJSON, SourceAPI: r.SourceAPI}
	}
	return out
}

// StatusInfo is a resource's stored ingest state: its feature count and
// newest fetch time. Its compute totals are results.LoadTotals'.
type StatusInfo struct {
	ResourceType resource.Type
	FeatureCount int
	LastIngestAt *time.Time
}

// CityMetric is one city-wide measure written by a run (city_metrics in
// 001_init.sql): Metric measured over Subject, for one highway Class of the
// cohort split or the whole city (Class ""). See internal/resource/metric.go
// for the pavement keys and the subject convention.
type CityMetric struct {
	Metric     string
	Subject    string
	Class      string
	Value      float64
	RunID      int64
	ComputedAt time.Time // the run's
}

// HexMetric is one per-hex measure written by a run (hex_metrics in
// 001_init.sql): Metric measured over Subject in hex HexID. Pavement coverage
// uses the resource metric keys with a resource subject; the registered
// metrics of internal/hexmetric (fire_response_s, population, ...) use
// subject "". Ref is an optional reference id the metric attaches to the hex
// (the nearest facility for a coverage metric); "" when unused.
type HexMetric struct {
	HexID      string
	Metric     string
	Subject    string
	Value      float64
	Ref        string
	RunID      int64
	ComputedAt time.Time // the run's
}

// RunFacility is one point of service a service run routed from
// (run_facilities in 001_init.sql): an ingested OSM facility (Source "osm",
// ID its feature id) or a hand-placed [[cities.facilities]] entry (Source
// "config"). Freezing them with the run lets export draw the stations that
// produced a snapshot's coverage, whatever was ingested or configured since.
type RunFacility struct {
	ID     string
	Name   string
	Source string
	Lon    float64
	Lat    float64
}

// Run is one producer's output for one city (see 001_init.sql). Producer is
// the snapshot part it fills, e.g. "roads", "service:fire", "census".
type Run struct {
	ID         int64     `json:"id"`
	Producer   string    `json:"producer"`
	ConfigHash string    `json:"config_hash"`
	ComputedAt time.Time `json:"computed_at"`
}

// Snapshot is a named, immutable tag over every configured city, like a git
// tag: `pvmt snapshots create <name>` freezes each city's latest compute into
// it in one transaction (RootStorer.CreateSnapshot), and it never changes
// after that. Readers pin one city of it (Store.WithSnapshot with its ID).
type Snapshot struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	// ComputeEpoch is the config.ComputeEpoch of the binary that created it.
	ComputeEpoch int `json:"compute_epoch"`
	CityCount    int `json:"city_count"`
	// Cities is every city the snapshot covers, by slug, each with its
	// manifest. Filled by RootStorer.Snapshot; nil from ListSnapshots.
	Cities []SnapshotCity `json:"cities,omitempty"`
}

// SnapshotCity is one city's frozen state in a snapshot: one run per part,
// the hex edge its grid was tiled at and the boundary it was clipped to.
// Every reader resolves exactly one manifest (a city of a snapshot via
// Store.WithSnapshot or the newest containing the city, or the latest compute
// via WithLatestCompute / WithRuns) and reads only its runs. ID, Name,
// CreatedAt and ComputeEpoch are the snapshot's.
type SnapshotCity struct {
	// ID is the snapshot's row id. Not published: readers name a snapshot
	// by Name (`?snapshot=<name>`).
	ID           int64     `json:"-"`
	Name         string    `json:"name"`
	CreatedAt    time.Time `json:"created_at"`
	ComputeEpoch int       `json:"compute_epoch"`
	CityID       int64     `json:"-"`
	// CitySlug is the city's slug (cities.slug).
	CitySlug   string `json:"city,omitempty"`
	ConfigHash string `json:"config_hash"`
	// HexEdgeM is the hex edge, in meters, the city's grid was tiled at.
	HexEdgeM float64        `json:"hex_edge_m"`
	Parts    []SnapshotPart `json:"parts"`
	// BoundaryDigest identifies the boundary the snapshot froze for the city
	// (the snapshot_boundaries digest); "" when it froze none. Not
	// published: it keys caches of what is drawn from that boundary.
	BoundaryDigest string `json:"-"`
}

// SnapshotRequest is one city RootStorer.CreateSnapshot freezes: its latest
// compute under ConfigHash, tiled at HexEdgeM (> 0), judged by Check (nil
// skips it).
type SnapshotRequest struct {
	CityID     int64
	ConfigHash string
	HexEdgeM   float64
	Check      CheckFunc
}

// SnapshotPart is one (part -> run) entry of a snapshot's manifest.
type SnapshotPart struct {
	Part       string    `json:"part"`
	RunID      int64     `json:"run_id"`
	ComputedAt time.Time `json:"computed_at"`
	// Inputs maps each input the part's run read to the digest it had then,
	// as LatestPart.Inputs does. Filled by Store.ViewSnapshot alone; the
	// lists leave it nil.
	Inputs map[string]string `json:"-"`
}

type City struct {
	ID   int64
	Slug string
	Name string
}

// GCResultCounts holds per-result-table row counts for a gc sweep
// (city_metrics, hex_metrics).
type GCResultCounts struct {
	CityMetrics int
	HexMetrics  int
}

// Total returns the sum of all per-table counts.
func (c GCResultCounts) Total() int {
	return c.CityMetrics + c.HexMetrics
}

// GCReport summarizes the rows a gc scan/sweep found (or deleted), broken
// out by orphan class so the per-city summary can name each cause.
type GCReport struct {
	// StaleFeatures counts features whose source_api is a non-empty value
	// that is no longer resolvable from the city's configured sources.
	StaleFeatures int
	// OrphanRuns counts runs neither a snapshot nor the latest compute
	// references that are older than
	// OrphanRunGrace: left behind by a command that failed or was killed
	// before it committed. Younger unreferenced runs may belong to a command
	// still running, so they are never swept.
	OrphanRuns int
	// OrphanRunResults counts the result rows those runs wrote.
	OrphanRunResults GCResultCounts
	// SupersededParts counts latest-compute parts committed under an older
	// ComputeEpoch. No config can produce their hash again, so they are
	// dropped and their runs counted as orphans.
	SupersededParts int
}

// Total returns the grand total of every count in the report.
func (r GCReport) Total() int {
	return r.StaleFeatures + r.SupersededParts + r.OrphanRuns + r.OrphanRunResults.Total()
}

type Store interface {
	UpsertFeatures(ctx context.Context, resourceType resource.Type, features []Feature, sourceAPIs []string) error
	ListFeatures(ctx context.Context, resourceType resource.Type) ([]Feature, error)
	// ReplaceFeatureAttributes replaces every stored value of attribute for
	// resourceType with rows (none deletes them all) and refreshes the
	// attribute's input digest (AttributeInput), in one transaction. A row
	// CheckFeatureAttributes refuses fails the whole call.
	ReplaceFeatureAttributes(ctx context.Context, resourceType resource.Type, attribute string, rows []FeatureAttribute) error
	// ListFeatureAttributes returns the live values of attribute for
	// resourceType, ordered by feature id, whatever the view is pinned to.
	ListFeatureAttributes(ctx context.Context, resourceType resource.Type, attribute string) ([]FeatureAttribute, error)
	// SaveCityMetrics writes city-wide measures for runID, in one
	// transaction. Every row is stored under runID regardless of its own
	// RunID. Rows are write-once: a (metric, subject, class) the run already
	// holds fails the whole save.
	SaveCityMetrics(ctx context.Context, runID int64, rows []CityMetric) error
	// ListCityMetrics returns every city-wide measure over any of subjects in
	// the resolved snapshot, ordered by subject, class, metric. No rows
	// returns (nil, nil), never sql.ErrNoRows.
	ListCityMetrics(ctx context.Context, subjects []string) ([]CityMetric, error)
	// SaveHexMetrics writes per-hex measures for runID, in one transaction.
	// Every row is stored under runID regardless of its own RunID. Rows are
	// write-once: a (metric, subject, hex) the run already holds fails the
	// whole save. Because readers see only the resolved snapshot's runs, a
	// run that stored nothing for a metric hides that metric (no older run's
	// rows resurface).
	SaveHexMetrics(ctx context.Context, runID int64, rows []HexMetric) error
	// ListHexMetrics returns one metric's rows over subject from the resolved
	// snapshot, ordered by hex id. No rows returns (nil, nil), never
	// sql.ErrNoRows.
	ListHexMetrics(ctx context.Context, metric, subject string) ([]HexMetric, error)
	// HasHexMetric reports whether ListHexMetrics would return any row for
	// metric over any of subjects, with one LIMIT 1 query.
	HasHexMetric(ctx context.Context, metric string, subjects []string) (bool, error)
	// SaveRunFacilities records the facilities runID routed from, in one
	// transaction. Write-once like the metric rows: an id the run already
	// holds fails the whole save.
	SaveRunFacilities(ctx context.Context, runID int64, facilities []RunFacility) error
	// ListRunFacilities returns the facilities recorded by the run that fills
	// producer's part of the resolved snapshot, ordered by id. No such part,
	// or a run that recorded none, returns (nil, nil).
	ListRunFacilities(ctx context.Context, producer string) ([]RunFacility, error)
	// CreateRun starts a run for producer under configHash. Its rows are
	// invisible to every reader until the run is committed into the latest
	// compute (CommitLatest).
	// inputs is the digest of every input the producer read
	// (ReadProducerInputs), recorded with the run in the same transaction.
	CreateRun(ctx context.Context, producer, configHash string, inputs map[string]string) (*Run, error)
	// DiscardRun deletes a run and every row it wrote, provided no snapshot
	// references it (a committed run is only ever removed with its last
	// snapshot). Used to clean up after a failed or canceled command.
	DiscardRun(ctx context.Context, runID int64) error
	// CommitLatest applies parts (part -> run; a run id of 0 removes the
	// part) to this city's latest compute for configHash (working_parts):
	// the parts the command produced swap in, every other part carries over.
	// Every run in parts must belong to this city, carry configHash, and have
	// Producer == part. One transaction. A commit that would not change the
	// manifest writes nothing. A replaced run is not deleted here: once no
	// snapshot or latest compute references it, gc sweeps it. Nothing is
	// published: a snapshot never changes after it is created. An empty
	// configHash is rejected. computeEpoch (config.ComputeEpoch) is recorded
	// with the parts, for gc. Retries while another process holds the lock.
	CommitLatest(ctx context.Context, configHash string, computeEpoch int, parts map[string]int64) error
	// LatestCompute returns this city's latest compute under configHash
	// (working_parts): one entry per part, ordered by part, each with its run,
	// the run's computed_at and the input digests the run recorded. No parts
	// returns (nil, nil).
	LatestCompute(ctx context.Context, configHash string) ([]LatestPart, error)
	// ListSnapshots returns the snapshots that cover this city, newest
	// first, each with the city's manifest.
	ListSnapshots(ctx context.Context) ([]SnapshotCity, error)
	// ResolveSnapshot returns the id of the snapshot named name when it
	// covers this city, and ErrSnapshotNotFound otherwise (an unknown name, or a
	// snapshot without this city).
	ResolveSnapshot(ctx context.Context, name string) (int64, error)
	// ViewSnapshot returns the city's state in the snapshot this view reads,
	// with its manifest: the pinned one (ErrSnapshotGone when it no longer
	// exists or does not cover the city), else, for a view of neither a
	// latest compute nor pinned runs, the newest covering the city. (nil,
	// nil) when the view reads no snapshot.
	ViewSnapshot(ctx context.Context) (*SnapshotCity, error)
	// WithSnapshot returns a view pinned to this city in one snapshot, the
	// one with id snapshotID and name name: its runs and its frozen boundary.
	// Every snapshot-scoped read of the view returns ErrSnapshotGone, naming
	// the snapshot, once that snapshot no longer exists.
	WithSnapshot(snapshotID int64, name string) Store
	// WithLatestCompute returns a view of the latest compute under
	// configHash, resolved on every read.
	WithLatestCompute(configHash string) Store
	// WithRuns returns a view that reads exactly runIDs (a latest compute
	// pinned at one moment); every read returns ErrSnapshotGone once any of
	// them is gone.
	WithRuns(runIDs []int64) Store
	// GCScan counts orphan rows for this city WITHOUT writing: features
	// with a stale source_api (non-empty, not in keepSources), latest-compute
	// parts committed under a ComputeEpoch older than computeEpoch, and runs
	// older than OrphanRunGrace that no snapshot and no current-epoch latest
	// compute references, with their rows. An empty keepSources skips the
	// feature scan entirely (never reports every row as stale).
	GCScan(ctx context.Context, keepSources []string, computeEpoch int) (*GCReport, error)
	// GCSweep deletes the same orphan rows GCScan counts, in one
	// transaction, and returns the counts of rows actually deleted. An
	// empty keepSources skips the feature delete (never wipes all rows).
	// It refreshes the input digest of every type it deleted features from,
	// and drops frozen boundaries no snapshot references.
	GCSweep(ctx context.Context, keepSources []string, computeEpoch int) (*GCReport, error)
	// InputStates returns every input this city has stored (city_inputs),
	// ordered by input.
	InputStates(ctx context.Context) ([]InputState, error)
	// InputDigests returns the current digest of each named input; one never
	// stored maps to "".
	InputDigests(ctx context.Context, inputs ...string) (map[string]string, error)
	SaveBoundary(ctx context.Context, geometryJSON, source string) error
	// GetBoundary returns the live boundary ("" when none), or for a view
	// pinned with WithSnapshot the boundary that snapshot froze.
	GetBoundary(ctx context.Context) (string, error)
	// RecordIngestAttempts stores how each source answered an ingest
	// (ingest_attempts), keeping the newest few per (input, source).
	RecordIngestAttempts(ctx context.Context, attempts []IngestAttempt) error
	// IngestHistory returns the city's newest attempt, success and failure
	// per (input, source).
	IngestHistory(ctx context.Context) ([]IngestHistory, error)
	Stats(ctx context.Context, resourceType resource.Type) (*StatusInfo, error)
	Close() error
}

type sqliteStore struct {
	db         *sql.DB
	cityID     int64
	snapshotID int64 // 0 = unpinned; >0 = read exactly this snapshot (wins over the rest)
	// snapshotName is the pinned snapshot's name, for the error once it is
	// gone ("" when the pin did not say).
	snapshotName string
	runs         []int64 // with runsPinned: read exactly these runs (WithRuns)
	runsPinned   bool
	configHash   string // "" = newest snapshot; non-empty = the latest compute under this hash
}

var _ Store = (*sqliteStore)(nil)

// CityStore ensures the city row (slug, configID) exists on root and returns
// its id and city-scoped store, unpinned.
func CityStore(ctx context.Context, root RootStorer, slug, name, configID string) (int64, Store, error) {
	id, err := root.EnsureCity(ctx, slug, name, configID)
	if err != nil {
		return 0, nil, fmt.Errorf("ensure city %s: %w", slug, err)
	}
	return id, root.ForCity(id), nil
}

// RootStorer is the interface for managing cities and providing city-scoped stores.
type RootStorer interface {
	EnsureCity(ctx context.Context, slug, name, configID string) (int64, error)
	ListCities(ctx context.Context) ([]City, error)
	ForCity(id int64) Store
	// CreateSnapshot freezes every city in cities into one new snapshot
	// named name, in one IMMEDIATE transaction, or nothing. For each city
	// it reads the latest compute and the current input states and runs the
	// city's Check on them, so no ingest or compute can land between the
	// check and the freeze; a city with nothing computed is refused with
	// ErrNothingComputed. Every city is judged; when any is refused nothing
	// is written and the error is a *SnapshotRefusedError listing each
	// refusal. A name already taken is ErrSnapshotExists, an invalid one
	// fails CheckSnapshotName. computeEpoch (config.ComputeEpoch) is
	// recorded on the snapshot. Retries while another process holds the
	// lock.
	CreateSnapshot(ctx context.Context, name string, computeEpoch int, cities []SnapshotRequest) (*Snapshot, error)
	// ListSnapshots returns every snapshot newest first, with its city
	// count and no Cities.
	ListSnapshots(ctx context.Context) ([]Snapshot, error)
	// Snapshot returns the snapshot named name with every city it covers
	// (ordered by slug) and their manifests; ErrSnapshotNotFound when there
	// is none.
	Snapshot(ctx context.Context, name string) (*Snapshot, error)
	// DeleteSnapshot removes the snapshot named name and its cities'
	// manifests, then every run no remaining snapshot or latest compute
	// references, with the rows those runs wrote, and any frozen boundary
	// no snapshot uses any more. Runs still referenced elsewhere are kept,
	// so deleting a snapshot never changes what another snapshot or the
	// latest compute reads. false, nil when there is no such snapshot.
	DeleteSnapshot(ctx context.Context, name string) (bool, error)
	Close() error
}

// RootStore manages the shared database and provides city-scoped stores.
type RootStore struct {
	db *sql.DB
}

var _ RootStorer = (*RootStore)(nil)

// FileName is the shared database's file name inside the data directory.
const FileName = "pvmt.db"

func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".local", "share", "pvmt")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(dir, FileName), nil
}

// createOwnerOnly creates the database file empty and owner-only (0o600)
// when it does not exist, so SQLite, which gives its -wal and -shm files the
// database file's mode, never creates any of them world-readable. An existing
// file keeps its mode; ":memory:" is left alone.
func createOwnerOnly(path string) error {
	if path == ":memory:" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}

// openBusyBudget bounds how long Open's migrate retries while another
// process holds the write lock: the write budget every write gets
// (commitBusyBudget). A variable so a test can run it out quickly.
var openBusyBudget = commitBusyBudget

// Open opens (creating and migrating as needed) the database at path, or
// at DefaultPath when path is "". ctx bounds the wait for another process
// holding the write lock during migrate, so an interrupt stops it.
func Open(ctx context.Context, path string) (retStore *RootStore, retErr error) {
	if path == "" {
		var err error
		path, err = DefaultPath()
		if err != nil {
			return nil, fmt.Errorf("default db path: %w", err)
		}
	}
	// The DSN is built by appending our pragma query string to the path.
	// A path that already contains a '?' would corrupt that query string
	// (the driver splits the DSN on the first '?'), silently dropping the
	// busy_timeout/foreign_keys pragmas we rely on. Reject it rather
	// than open a database with the wrong durability/integrity settings.
	// ":memory:" and DefaultPath() never contain '?', so this is a no-op
	// for the supported paths.
	if strings.Contains(path, "?") {
		return nil, fmt.Errorf("open sqlite: db path must not contain '?': %q", path)
	}

	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	if err := createOwnerOnly(path); err != nil {
		return nil, fmt.Errorf("create db file: %w", err)
	}

	incompatible := func(err error) error {
		return hint.Withf(fmt.Errorf("open %s: %w", path, err),
			"move %s (and any -wal/-shm files beside it) aside, and pvmt creates a fresh database on "+
				"the next run (it never deletes the old one for you); then re-ingest with 'pvmt all ingest', "+
				"'pvmt all compute' and 'pvmt snapshots create <name>'; see docs/troubleshooting.md#incompatible-database", path)
	}
	// Refuse an incompatible file before a read-write connection touches it
	// (probeGeneration): closing one would checkpoint its WAL.
	if err := probeGeneration(ctx, path); err != nil {
		return nil, incompatible(err)
	}

	db, err := sql.Open("sqlite", path+dsnPragmas)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	defer func() {
		if retErr != nil {
			retErr = errors.Join(retErr, db.Close())
		}
	}()

	// Another pvmt opening the same new file at once holds the write lock
	// while it stamps, converts and creates it. Every step of migrate is
	// idempotent, so a busy run is retried like any write, for up to
	// openBusyBudget, or until ctx is done.
	if err := retryBusyWithin(ctx, openBusyBudget, func() error { return migrate(ctx, db) }); err != nil {
		if errors.Is(err, ErrIncompatibleDatabase) {
			return nil, incompatible(err)
		}
		err = fmt.Errorf("migrate: %w", err)
		if isBusy(err) {
			return nil, hint.Withf(err,
				"another pvmt process is initializing or writing %s; run the command again once it finishes "+
					"(see docs/troubleshooting.md#database-is-locked)", path)
		}
		return nil, err
	}

	return &RootStore{db: db}, nil
}

// OpenReadOnly opens the existing database at path for reading only: it
// creates nothing, runs no migration and writes no data (SQLite may still
// open a WAL database's -wal and -shm files), so it can read a
// database another pvmt is using. A database of a schema generation Open
// would refuse is refused. A test that measures rules over a real corpus
// (internal/corpustest) reads through it.
func OpenReadOnly(ctx context.Context, path string) (*RootStore, error) {
	if strings.Contains(path, "?") {
		return nil, fmt.Errorf("open sqlite: db path must not contain '?': %q", path)
	}
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	if err := probeGeneration(ctx, path); err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	d, err := sql.Open("sqlite", readOnlyURI(path, 5000))
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return &RootStore{db: d}, nil
}

// EnsureCity inserts or retrieves a city by (slug, configID), returning
// its ID. Two configs that share a slug (e.g. both define a city named
// "Austin") get distinct city_ids when they have distinct config IDs,
// so per-city feature/snapshot data does not collide.
//
// configID is the opaque config identifier from config.Config.ConfigID.
// Callers must not pass an empty value; the field is auto-populated at
// load time from a hash of the config's absolute path when the user
// did not set config_id explicitly.
func (r *RootStore) EnsureCity(ctx context.Context, slug, name, configID string) (int64, error) {
	if configID == "" {
		return 0, errors.New("ensure city: config_id is required")
	}
	// An idempotent upsert, so it retries while another process holds the
	// write lock, like every write transaction (withTx).
	err := retryBusy(ctx, func() error {
		_, err := r.db.ExecContext(ctx,
			`INSERT INTO cities (slug, name, config_id) VALUES (?, ?, ?)
			 ON CONFLICT(slug, config_id) DO UPDATE SET name = excluded.name`,
			slug, name, configID)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("ensure city: %w", err)
	}
	var id int64
	err = r.db.QueryRowContext(ctx,
		`SELECT id FROM cities WHERE slug = ? AND config_id = ?`,
		slug, configID).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("get city id: %w", err)
	}
	return id, nil
}

// ListCities returns all cities in the database.
func (r *RootStore) ListCities(ctx context.Context) ([]City, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, slug, name FROM cities ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list cities: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var cities []City
	for rows.Next() {
		var c City
		if err := rows.Scan(&c.ID, &c.Slug, &c.Name); err != nil {
			return nil, fmt.Errorf("scan city: %w", err)
		}
		cities = append(cities, c)
	}
	return cities, rows.Err()
}

// ForCity returns a city-scoped Store. The returned store shares the
// underlying *sql.DB connection pool, which is safe for concurrent use.
// WAL mode (set at open time) allows concurrent readers.
func (r *RootStore) ForCity(id int64) Store {
	return &sqliteStore{db: r.db, cityID: id}
}

// CityRoads is one city's stored roads, as a reader across the cities of
// every config takes them (RootStore.CityRoads).
type CityRoads struct {
	// Roads are the stored roads in id order, decoded as Store.ListFeatures
	// decodes them.
	Roads []Feature
	// Boundary is the city's boundary as GeoJSON.
	Boundary string
	// Digest names the stored roads: it changes when a road is added,
	// dropped, moved or tagged anew. It is a sha256 in hex over each road's
	// source, id, tags and geometry as stored, in (source, id) order, each
	// part after its length. A street draw records it to tell later whether
	// the roads it drew from are still the stored ones.
	Digest string
}

// ErrNoStoredRoads says a city has no roads stored under its slug.
var ErrNoStoredRoads = errors.New("no roads stored")

// cityRoadsType is the resource CityRoads reads.
const cityRoadsType = resource.TypeRoads

// CityRoads returns every stored road of the city whose slug is slug, with
// its boundary and the roads' digest. It is the street draw's reader
// (internal/streetwidth), which reads cities by slug rather than through one
// config's city-scoped Store. A slug of no city with roads is an error
// wrapping ErrNoStoredRoads, and so is one that more than one config's city
// holds roads under.
func (r *RootStore) CityRoads(ctx context.Context, slug string) (CityRoads, error) {
	// The city first, then its roads by the table's key: joined in one
	// query, SQLite reads every city's features to find one city's.
	ids, err := r.cityIDsWithSlug(ctx, slug)
	if err != nil {
		return CityRoads{}, err
	}
	var out CityRoads
	var cityID int64
	held := 0
	for _, id := range ids {
		roads, digest, err := r.cityRoads(ctx, id)
		if err != nil {
			return CityRoads{}, err
		}
		if len(roads) > 0 {
			out.Roads, out.Digest, cityID = roads, digest, id
			held++
		}
	}
	switch held {
	case 0:
		return CityRoads{}, fmt.Errorf("city %q: %w", slug, ErrNoStoredRoads)
	case 1:
	default:
		return CityRoads{}, fmt.Errorf("city %q: %d cities are stored under that slug", slug, held)
	}
	if err := r.db.QueryRowContext(ctx,
		`SELECT geometry_json FROM city_boundaries WHERE city_id = ?`, cityID).Scan(&out.Boundary); err != nil {
		return CityRoads{}, fmt.Errorf("city %q boundary: %w", slug, err)
	}
	return out, nil
}

// cityIDsWithSlug are the ids of the cities stored under slug: one for each
// config that has such a city.
func (r *RootStore) cityIDsWithSlug(ctx context.Context, slug string) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id FROM cities WHERE slug = ? ORDER BY id`, slug)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer func() { _ = rows.Close() }() // best-effort close; rows.Err is checked below
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// cityRoads reads the stored roads of one city in id order, and their
// digest (CityRoads.Digest).
func (r *RootStore) cityRoads(ctx context.Context, cityID int64) ([]Feature, string, error) {
	var raw []storedRoad
	roads, err := listFeatures(ctx, r.db, cityID, cityRoadsType, func(f Feature, tags string, geometry []byte) {
		raw = append(raw, storedRoad{f.SourceAPI, f.ID, tags, geometry})
	})
	if err != nil {
		return nil, "", err
	}
	return roads, roadsDigest(raw), nil
}

// CityRoadsDigest is CityRoads(ctx, slug).Digest, read without decoding the
// roads, with the same errors.
func (r *RootStore) CityRoadsDigest(ctx context.Context, slug string) (string, error) {
	ids, err := r.cityIDsWithSlug(ctx, slug)
	if err != nil {
		return "", err
	}
	var digest string
	held := 0
	for _, id := range ids {
		raw, err := r.storedRoads(ctx, id)
		if err != nil {
			return "", err
		}
		if len(raw) > 0 {
			digest = roadsDigest(raw)
			held++
		}
	}
	switch held {
	case 0:
		return "", fmt.Errorf("city %q: %w", slug, ErrNoStoredRoads)
	case 1:
		return digest, nil
	default:
		return "", fmt.Errorf("city %q: %d cities are stored under that slug", slug, held)
	}
}

// storedRoad is one road's row as stored, the parts its digest is over.
type storedRoad struct {
	source, id, tags string
	geometry         []byte
}

// storedRoads reads one city's roads as stored, undecoded.
func (r *RootStore) storedRoads(ctx context.Context, cityID int64) ([]storedRoad, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT source_api, id, tags, geometry FROM features WHERE city_id = ? AND resource_type = ?`, cityID, cityRoadsType)
	if err != nil {
		return nil, fmt.Errorf("query roads: %w", err)
	}
	defer func() { _ = rows.Close() }() // best-effort close; rows.Err is checked below
	var raw []storedRoad
	for rows.Next() {
		var row storedRoad
		if err := rows.Scan(&row.source, &row.id, &row.tags, &row.geometry); err != nil {
			return nil, fmt.Errorf("scan road: %w", err)
		}
		raw = append(raw, row)
	}
	return raw, rows.Err()
}

// roadsDigest is CityRoads.Digest over raw, in any order.
func roadsDigest(raw []storedRoad) string {
	slices.SortFunc(raw, func(a, b storedRoad) int {
		return cmp.Or(strings.Compare(a.source, b.source), strings.Compare(a.id, b.id))
	})
	h := sha256.New()
	for _, row := range raw {
		// Each part with its length before it, so no two rows read as one.
		for _, part := range [][]byte{[]byte(row.source), []byte(row.id), []byte(row.tags), row.geometry} {
			_, _ = fmt.Fprintf(h, "%d:", len(part)) // a hash's Write does not fail
			_, _ = h.Write(part)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Close closes the underlying database connection.
func (r *RootStore) Close() error {
	return r.db.Close()
}
