package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"testing/fstest"
)

func openMemory(t *testing.T) *sql.DB {
	t.Helper()
	d, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	d.SetMaxOpenConns(1) // one connection, so :memory: is one database
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func migrationSet(files map[string]string) fstest.MapFS {
	m := fstest.MapFS{}
	for name, body := range files {
		m["mig/"+name] = &fstest.MapFile{Data: []byte(body)}
	}
	return m
}

// A database that applied an earlier draft of a migration is refused, not
// carried forward on a schema this build does not expect (byob-storage.3).
func TestMigrateFS_EditedMigrationRefused(t *testing.T) {
	ctx := context.Background()
	d := openMemory(t)
	if err := migrateFS(ctx, d, migrationSet(map[string]string{
		"001_init.sql": `CREATE TABLE t (id INTEGER PRIMARY KEY);`,
	}), "mig"); err != nil {
		t.Fatalf("first migrate: %v", err)
	}

	err := migrateFS(ctx, d, migrationSet(map[string]string{
		"001_init.sql": `CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT);`,
		"002_more.sql": `CREATE TABLE must_not_exist (id INTEGER);`,
	}), "mig")
	if !errors.Is(err, ErrIncompatibleDatabase) || !strings.Contains(err.Error(), "earlier draft of 001_init.sql") {
		t.Fatalf("migrate over an edited 001: err = %v, want ErrIncompatibleDatabase naming the draft", err)
	}
	var n int
	if err := d.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE name = 'must_not_exist'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("a later migration ran after the draft refusal")
	}
}

// Each applied migration records its file's sha256, and an unchanged file
// migrates again cleanly.
func TestMigrateFS_RecordsHashes(t *testing.T) {
	ctx := context.Background()
	d := openMemory(t)
	body := `CREATE TABLE t (id INTEGER PRIMARY KEY);`
	set := migrationSet(map[string]string{"001_init.sql": body})
	for range 2 {
		if err := migrateFS(ctx, d, set, "mig"); err != nil {
			t.Fatalf("migrate: %v", err)
		}
	}
	var got string
	if err := d.QueryRowContext(ctx, `SELECT sha256 FROM schema_version WHERE version = 1`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := migrationHash([]byte(body)); got != want {
		t.Errorf("recorded sha256 = %q, want %q", got, want)
	}
}

// A schema_version table from before the hash column gains it; its rows
// carry no hash and are trusted, and later migrations record theirs.
func TestMigrateFS_LegacyVersionTableTrusted(t *testing.T) {
	ctx := context.Background()
	d := openMemory(t)
	if _, err := d.ExecContext(ctx, `
		CREATE TABLE schema_version (version INTEGER NOT NULL);
		INSERT INTO schema_version (version) VALUES (1);
		CREATE TABLE t (id INTEGER PRIMARY KEY);`); err != nil {
		t.Fatal(err)
	}
	if err := migrateFS(ctx, d, migrationSet(map[string]string{
		"001_init.sql": `CREATE TABLE t (id INTEGER PRIMARY KEY, edited_since TEXT);`,
		"002_more.sql": `CREATE TABLE u (id INTEGER);`,
	}), "mig"); err != nil {
		t.Fatalf("migrate a legacy database: %v", err)
	}
	got, err := ensureSchemaVersion(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	if got[1] != "" || got[2] != migrationHash([]byte(`CREATE TABLE u (id INTEGER);`)) {
		t.Errorf("schema_version = %v, want 1 trusted with no hash and 2 hashed", got)
	}
}

// Two processes racing to apply a migration: the loser finds the row the
// winner recorded and checks it against its own file.
func TestApplyMigration_RacedDraftRefused(t *testing.T) {
	ctx := context.Background()
	d := openMemory(t)
	if _, err := ensureSchemaVersion(ctx, d); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ExecContext(ctx, `INSERT INTO schema_version (version, sha256) VALUES (3, 'other')`); err != nil {
		t.Fatal(err)
	}
	err := applyMigration(ctx, d, "003_x.sql", 3, `CREATE TABLE x (id INTEGER);`, "mine")
	if !errors.Is(err, ErrIncompatibleDatabase) {
		t.Errorf("err = %v, want ErrIncompatibleDatabase", err)
	}
}
