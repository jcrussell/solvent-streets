package db

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// schemaGeneration identifies the schema 001_init.sql creates, stamped into
// the database as PRAGMA user_version. Numbered migrations evolve a database
// WITHIN a generation; a new generation is a deliberate squash of the
// migration files (a breaking change). Released migrations are immutable:
// 001_init.sql is the v0.5.0 baseline, and every schema change is a new
// numbered migration (002_*.sql onward) that migrateFS applies. Rewriting a
// shipped migration is a squash and must bump this, because databases from
// the previous generation already record its version and would otherwise
// skip the rewritten file and run on the old schema. Generation 0
// is every database created before generations existed (v0.4.1 and earlier).
// Generation 1 is the v0.5.0 baseline; databases built from pre-release
// revisions of 001_init.sql are unsupported and must be rebuilt.
const schemaGeneration = 1

// ErrIncompatibleDatabase means the database was created by a pvmt whose
// schema generation differs from this one. It is never migrated or deleted
// automatically: the operator moves it aside and re-ingests.
var ErrIncompatibleDatabase = errors.New("incompatible database")

// migrate refuses a database from another schema generation, then applies SQL
// migrations from migrationsFS in ascending numeric version order, skipping
// those already recorded in schema_version. Production callers use migrate();
// tests can use migrateFS to inject an fstest.MapFS for hermetic migration
// scenarios without touching disk or the embed.
func migrate(ctx context.Context, d *sql.DB) error {
	if err := checkGeneration(ctx, d); err != nil {
		return err
	}
	if err := enableWAL(ctx, d); err != nil {
		return err
	}
	return migrateFS(ctx, d, migrationsFS, "migrations")
}

// enableWAL switches an accepted database to WAL. It runs only after
// checkGeneration, so a refused file keeps its journal mode and its bytes.
// The mode is persistent in the file, so later
// connections inherit it; an in-memory database reports "memory" and stays
// that way, which is fine.
func enableWAL(ctx context.Context, d *sql.DB) error {
	var mode string
	if err := d.QueryRowContext(ctx, `PRAGMA journal_mode = WAL`).Scan(&mode); err != nil {
		return fmt.Errorf("enable WAL: %w", err)
	}
	if !strings.EqualFold(mode, "wal") && !strings.EqualFold(mode, "memory") {
		return fmt.Errorf("enable WAL: journal_mode is %q", mode)
	}
	return nil
}

// checkGeneration stamps an empty database with schemaGeneration and accepts
// one already stamped with it. Anything else is ErrIncompatibleDatabase: a
// database holding tables under another generation must not reach migrateFS,
// which would see schema_version 1 recorded and skip 001_init.sql entirely.
func checkGeneration(ctx context.Context, d *sql.DB) error {
	gen, tables, err := readGeneration(ctx, d)
	if err != nil {
		return err
	}
	if !acceptable(gen, tables) {
		// About to refuse. Another process may be creating this database
		// right now: it stamps the generation, then creates the tables, and
		// the two reads above can straddle that, seeing generation 0 beside
		// its first tables. Read again under a write transaction (the DSN's
		// _txlock=immediate), which waits for that writer, and refuse only
		// if the answer holds. Only this path takes the lock, so opening a
		// healthy database never waits behind a long ingest.
		tx, err := d.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("read schema generation: %w", err)
		}
		gen, tables, err = readGeneration(ctx, tx)
		_ = tx.Rollback()
		if err != nil {
			return err
		}
	}
	if gen == schemaGeneration {
		return nil
	}
	if acceptable(gen, tables) {
		// PRAGMA takes no bound parameters; schemaGeneration is a constant.
		if _, err := d.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, schemaGeneration)); err != nil {
			return fmt.Errorf("stamp schema generation: %w", err)
		}
		return nil
	}
	return refusal(ctx, d, gen)
}

// acceptable reports whether checkGeneration takes a file of generation gen
// holding tables tables: one stamped with schemaGeneration, or an empty one,
// which it stamps.
func acceptable(gen, tables int) bool {
	return gen == schemaGeneration || (gen == 0 && tables == 0)
}

// probeGeneration reads the generation of the database at path on a
// read-only connection and returns checkGeneration's refusal for a file it
// would refuse, so Open can refuse it without ever opening it read-write.
// Closing a read-write connection checkpoints a hot WAL into the main file
// and deletes -wal and -shm; a read-only connection cannot, so the refused
// file stays byte-identical. It returns nil when the file is missing, cannot
// be read read-only, or would be accepted: the read-write path then decides
// as it always has. Both reads run in one transaction, so a database another
// process is creating (stamp, then tables) is never seen half-made.
func probeGeneration(ctx context.Context, path string) error {
	if path == ":memory:" {
		return nil
	}
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	d, err := sql.Open("sqlite", readOnlyURI(path, 5000))
	if err != nil {
		return nil
	}
	defer func() { _ = d.Close() }()
	tx, err := d.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil
	}
	defer func() { _ = tx.Rollback() }()
	gen, tables, err := readGeneration(ctx, tx)
	if err != nil || acceptable(gen, tables) {
		return nil
	}
	if err := refusal(ctx, tx, gen); errors.Is(err, ErrIncompatibleDatabase) {
		return err
	}
	return nil
}

// refusal is the ErrIncompatibleDatabase for a file of generation gen that
// checkGeneration does not accept, read through q.
func refusal(ctx context.Context, q rowQueryer, gen int) error {
	// Every pvmt database, of any generation, has the schema_version table.
	// A file with tables but without it is some other program's SQLite
	// file, and calling it "generation 0" sends the operator to re-ingest
	// over a file that was never pvmt's.
	var hasVersions int
	if err := q.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_version'`).Scan(&hasVersions); err != nil {
		return fmt.Errorf("inspect database: %w", err)
	}
	if hasVersions == 0 {
		return fmt.Errorf("%w: not a pvmt database (it has tables but no schema_version table)",
			ErrIncompatibleDatabase)
	}
	if gen > schemaGeneration {
		return fmt.Errorf("%w: schema generation %d is newer than this pvmt's %d (upgrade pvmt)",
			ErrIncompatibleDatabase, gen, schemaGeneration)
	}
	return fmt.Errorf("%w: schema generation %d predates this pvmt's %d",
		ErrIncompatibleDatabase, gen, schemaGeneration)
}

// rowQueryer is what readGeneration needs: a *sql.DB or a *sql.Tx.
type rowQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// readGeneration returns the file's schema generation (PRAGMA user_version)
// and how many non-internal tables it holds.
func readGeneration(ctx context.Context, q rowQueryer) (gen, tables int, err error) {
	if err := q.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&gen); err != nil {
		return 0, 0, fmt.Errorf("read schema generation: %w", err)
	}
	if err := q.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`).Scan(&tables); err != nil {
		return 0, 0, fmt.Errorf("inspect database: %w", err)
	}
	return gen, tables, nil
}

// migrateFS is the fs.FS-parametrized form of migrate. Exposes the
// filesystem seam for tests; production code calls migrate.
//
// Each migration's data exec + schema_version insert runs inside a single
// BeginTx so a partial failure (e.g. statement N of a multi-statement
// migration errors after statement N-1 has executed) rolls back cleanly
// instead of leaving the schema half-applied. modernc.org/sqlite runs each
// statement in its own implicit txn otherwise, which is unsafe for the
// kind of CREATE/INSERT/DROP/RENAME sequences migrations contain.
func migrateFS(ctx context.Context, d *sql.DB, source fs.FS, root string) error {
	recorded, err := ensureSchemaVersion(ctx, d)
	if err != nil {
		return err
	}
	currentVersion := 0
	for v := range recorded {
		currentVersion = max(currentVersion, v)
	}

	migrations, err := listMigrations(source, root)
	if err != nil {
		return err
	}

	for _, m := range migrations {
		data, err := fs.ReadFile(source, root+"/"+m.name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", m.name, err)
		}
		sum := migrationHash(data)

		// An applied migration is checked against the file without a
		// transaction, so opening a healthy database never takes the write
		// lock.
		if got, ok := recorded[m.version]; ok {
			if err := checkApplied(m.name, got, sum); err != nil {
				return err
			}
			continue
		}
		if m.version <= currentVersion {
			continue
		}

		if err := applyMigration(ctx, d, m.name, m.version, string(data), sum); err != nil {
			return err
		}
	}

	return nil
}

// pending is one migration file: its numeric version prefix and its name.
type pending struct {
	version int
	name    string
}

// listMigrations returns the .sql files under root with a numeric version
// prefix, in ascending version order, and refuses two that share a version.
func listMigrations(source fs.FS, root string) ([]pending, error) {
	entries, err := fs.ReadDir(source, root)
	if err != nil {
		return nil, fmt.Errorf("read migrations dir: %w", err)
	}

	// Parse the numeric version prefix up front, then sort by the parsed
	// integer (ascending) rather than lexically. Lexical order would run
	// "10_*.sql" before "2_*.sql", applying dependency-ordered DDL
	// backward. Entries without a ".sql" suffix or a valid numeric
	// prefix are dropped here, before the sort.
	var migrations []pending
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		if !ok {
			continue
		}
		version, err := strconv.Atoi(prefix)
		if err != nil {
			continue
		}
		migrations = append(migrations, pending{version: version, name: entry.Name()})
	}

	slices.SortFunc(migrations, func(a, b pending) int { return cmp.Compare(a.version, b.version) })

	// Two files sharing a version prefix is an authoring mistake, and it has to
	// fail here. applyMigration skips any version already recorded (see the
	// probe there), so the second file would otherwise never execute and
	// nothing would say so — the schema would silently diverge from the
	// migration set. The schema_version unique index would trip on the
	// duplicate INSERT, but only by accident and with a misleading error.
	for i := 1; i < len(migrations); i++ {
		if migrations[i].version == migrations[i-1].version {
			return nil, fmt.Errorf("duplicate migration version %d: %s and %s",
				migrations[i].version, migrations[i-1].name, migrations[i].name)
		}
	}
	return migrations, nil
}

// migrationHash is the hex sha256 schema_version records for a migration
// file's bytes.
func migrationHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// checkApplied compares the hash recorded when migration name was applied
// with the hash of the file this build ships. A row recorded before
// schema_version had a hash column carries "" and is trusted. Any other
// difference means the database ran an earlier draft of the file: its schema
// is not the one this build expects, and no later migration can repair that.
func checkApplied(name, recorded, file string) error {
	if recorded == "" || recorded == file {
		return nil
	}
	return fmt.Errorf("%w: built from an earlier draft of %s", ErrIncompatibleDatabase, name)
}

// ensureSchemaVersion creates the schema_version bookkeeping table and its
// one-row-per-migration index, and returns each recorded version's hash. The
// index is enforced from the start: a concurrent first run that loses the
// race fails its INSERT loudly instead of recording a duplicate (see the
// in-transaction probe in applyMigration).
func ensureSchemaVersion(ctx context.Context, d *sql.DB) (map[int]string, error) {
	if _, err := d.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (
		version INTEGER NOT NULL,
		sha256  TEXT    NOT NULL DEFAULT ''
	)`); err != nil {
		return nil, fmt.Errorf("create schema_version: %w", err)
	}
	if _, err := d.ExecContext(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS idx_schema_version_version ON schema_version(version)`); err != nil {
		return nil, fmt.Errorf("index schema_version: %w", err)
	}
	if err := addHashColumn(ctx, d); err != nil {
		return nil, err
	}
	rows, err := d.QueryContext(ctx, `SELECT version, sha256 FROM schema_version`)
	if err != nil {
		return nil, fmt.Errorf("get schema versions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	recorded := map[int]string{}
	for rows.Next() {
		var v int
		var sum string
		if err := rows.Scan(&v, &sum); err != nil {
			return nil, fmt.Errorf("get schema versions: %w", err)
		}
		recorded[v] = sum
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("get schema versions: %w", err)
	}
	return recorded, nil
}

// addHashColumn gives a schema_version table created before the sha256
// column the column, once; its existing rows read "" and are trusted. The
// check runs first without a transaction, so only a database that still
// lacks the column takes the write lock, and it checks again under the lock
// because another process may have added it meanwhile.
func addHashColumn(ctx context.Context, d *sql.DB) (retErr error) {
	const probe = `SELECT COUNT(*) FROM pragma_table_info('schema_version') WHERE name = 'sha256'`
	var has int
	if err := d.QueryRowContext(ctx, probe).Scan(&has); err != nil {
		return fmt.Errorf("inspect schema_version: %w", err)
	}
	if has > 0 {
		return nil
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("add schema_version.sha256: %w", err)
	}
	defer func() {
		if retErr != nil {
			_ = tx.Rollback()
		}
	}()
	if err := tx.QueryRowContext(ctx, probe).Scan(&has); err != nil {
		return fmt.Errorf("inspect schema_version: %w", err)
	}
	if has == 0 {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE schema_version ADD COLUMN sha256 TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("add schema_version.sha256: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("add schema_version.sha256: %w", err)
	}
	return nil
}

func applyMigration(ctx context.Context, d *sql.DB, name string, version int, data, sum string) (retErr error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration %s: %w", name, err)
	}
	defer func() {
		if retErr != nil {
			if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
				retErr = errors.Join(retErr, fmt.Errorf("rollback migration %s: %w", name, rbErr))
			}
		}
	}()

	// Re-read inside the transaction. migrateFS's MAX(version) probe runs
	// outside any transaction, so two processes opening the same fresh
	// database can both observe version 0 and both try to apply the same
	// migration. 001_init.sql is entirely IF NOT EXISTS, which makes the
	// duplicate apply a silent no-op; without this probe the duplicate INSERT
	// below would fail on the schema_version unique index instead.
	//
	// This probe takes the transaction's read snapshot before any write, so in
	// WAL mode the loser of a race fails its write with a snapshot/busy error
	// instead of silently duplicating. SetMaxOpenConns(1) only serializes
	// within one process, so it does not cover this on its own.
	var recorded string
	switch err := tx.QueryRowContext(ctx,
		`SELECT sha256 FROM schema_version WHERE version = ?`, version).Scan(&recorded); {
	case err == nil:
		// Another process applied it first: check it ran this file.
		if err := checkApplied(name, recorded, sum); err != nil {
			return err
		}
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			return fmt.Errorf("rollback migration %s: %w", name, err)
		}
		return nil
	case !errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("check migration %s: %w", name, err)
	}

	if _, err := tx.ExecContext(ctx, data); err != nil {
		return fmt.Errorf("exec migration %s: %w", name, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_version (version, sha256) VALUES (?, ?)`, version, sum); err != nil {
		return fmt.Errorf("record migration %s: %w", name, err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %s: %w", name, err)
	}
	return nil
}

// readOnlyURI is a file: URI opening path read-only (SQLite applies mode=ro
// only to a URI) with a busy timeout of busyMS. '%' and '#' are its escape
// and fragment characters; Open has already refused a path holding '?'.
func readOnlyURI(path string, busyMS int) string {
	return "file:" + strings.NewReplacer("%", "%25", "#", "%23").Replace(filepath.ToSlash(path)) +
		fmt.Sprintf("?mode=ro&_pragma=busy_timeout(%d)", busyMS)
}

// SnapshotNames lists the snapshot names in the database at path, newest
// first, through a read-only connection that runs no migration and waits at
// most a moment on a busy database: it serves shell completion, which must
// neither write nor hang. A database that cannot be read lists nothing.
func SnapshotNames(ctx context.Context, path string) ([]string, error) {
	d, err := sql.Open("sqlite", readOnlyURI(path, 200))
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = d.Close() }()
	return queryAll(ctx, d, "snapshots", sqlListSnapshots, nil, func(rows *sql.Rows) (string, error) {
		s, err := scanSnapshotRow(rows)
		return s.Name, err
	})
}
