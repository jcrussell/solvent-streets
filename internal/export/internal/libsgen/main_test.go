package main

import (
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
