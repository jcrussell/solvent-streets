package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/export"
)

// fakeModule lays out a module root with an export package dir and, when
// installed, a node_modules holding every lib, and returns the package dir.
func fakeModule(t *testing.T, installed bool) string {
	t.Helper()
	root := t.TempDir()
	write := func(rel, data string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example\n")
	write("internal/export/vendor/README.md", "readme\n")
	if installed {
		for _, l := range export.Libs() {
			write(filepath.Join("node_modules", l.Pkg, l.Dist), l.Dist)
			write(filepath.Join("node_modules", l.Pkg, "package.json"), `{"version": "1.2.3"}`)
			write(filepath.Join("node_modules", l.Pkg, "LICENSE"), "license of "+l.Pkg+"\n")
		}
	}
	return filepath.Join(root, "internal", "export")
}

func TestRun_VendorsEveryLib(t *testing.T) {
	dir := fakeModule(t, true)
	if err := run(dir); err != nil {
		t.Fatal(err)
	}
	for _, l := range export.Libs() {
		got, err := os.ReadFile(filepath.Join(dir, "vendor", l.File()))
		if err != nil || string(got) != l.Dist {
			t.Errorf("vendor/%s = %q, %v; want the dist file", l.File(), got, err)
		}
	}
	licenses, err := os.ReadFile(filepath.Join(dir, "vendor", export.LibLicensesFile))
	if err != nil {
		t.Fatal(err)
	}
	pins, err := os.ReadFile(filepath.Join(dir, "libs_gen.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range export.Libs() {
		if !strings.Contains(string(licenses), "\n"+l.Pkg+"\n") || !strings.Contains(string(licenses), "license of "+l.Pkg) {
			t.Errorf("%s has no section for %s:\n%s", export.LibLicensesFile, l.Pkg, licenses)
		}
		if !strings.Contains(string(pins), `"`+l.Pkg+`/`+l.Dist+`":`) || !strings.Contains(string(pins), `"sha384-`) {
			t.Errorf("libs_gen.go pins no hash for %s/%s:\n%s", l.Pkg, l.Dist, pins)
		}
	}
	if !strings.Contains(string(pins), `"1.2.3"`) {
		t.Errorf("libs_gen.go pins no version:\n%s", pins)
	}
}

func TestRun_NoNodeModulesChangesNothing(t *testing.T) {
	dir := fakeModule(t, false)
	if err := run(dir); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "vendor"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("vendor/ holds %d files, want only its README", len(entries))
	}
	if _, err := os.Stat(filepath.Join(dir, "libs_gen.go")); err == nil {
		t.Error("libs_gen.go was written without node_modules")
	}
}

func TestRun_MissingDistFileFails(t *testing.T) {
	dir := fakeModule(t, true)
	l := export.Libs()[0]
	if err := os.Remove(filepath.Join(dir, "..", "..", "node_modules", l.Pkg, l.Dist)); err != nil {
		t.Fatal(err)
	}
	if err := run(dir); err == nil {
		t.Errorf("run succeeded with node_modules/%s/%s missing", l.Pkg, l.Dist)
	}
}

// writeLock writes the module's package-lock.json, locking every lib's
// package at version.
func writeLock(t *testing.T, dir, version string) {
	t.Helper()
	pkgs := map[string]any{"": map[string]any{"name": "example"}}
	for _, l := range export.Libs() {
		pkgs["node_modules/"+l.Pkg] = map[string]string{"version": version}
	}
	raw, err := json.Marshal(map[string]any{"lockfileVersion": 3, "packages": pkgs})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "..", "..", "package-lock.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRun_LockedVersion(t *testing.T) {
	dir := fakeModule(t, true)
	writeLock(t, dir, "1.2.3")
	if err := run(dir); err != nil {
		t.Errorf("installed versions match the lockfile: %v", err)
	}
}

func TestRun_StaleNodeModulesFails(t *testing.T) {
	dir := fakeModule(t, true)
	writeLock(t, dir, "2.0.0")
	err := run(dir)
	if err == nil || !strings.Contains(err.Error(), "run 'npm ci'") {
		t.Errorf("run = %v, want an error telling to run 'npm ci'", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "libs_gen.go")); err == nil {
		t.Error("libs_gen.go was written from a stale node_modules")
	}
}

func TestRun_MissingPackageChangesNothing(t *testing.T) {
	dir := fakeModule(t, true)
	l := export.Libs()[len(export.Libs())-1]
	if err := os.RemoveAll(filepath.Join(dir, "..", "..", "node_modules", l.Pkg)); err != nil {
		t.Fatal(err)
	}
	if err := run(dir); err != nil {
		t.Fatalf("run with node_modules/%s missing = %v, want a warning only", l.Pkg, err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "vendor"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("vendor/ holds %d files, want only its README", len(entries))
	}
	if _, err := os.Stat(filepath.Join(dir, "libs_gen.go")); err == nil {
		t.Error("libs_gen.go was written with a package missing")
	}
}
