package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// gendocs is a GoReleaser before-hook, so a break would otherwise first show
// at tag time.
func TestRun_WritesEveryOutput(t *testing.T) {
	base := t.TempDir()
	if err := run(base); err != nil {
		t.Fatalf("run: %v", err)
	}
	for _, want := range []string{
		filepath.Join(manRel, "pvmt.1.gz"),
		filepath.Join(mdRel, "pvmt.md"),
		filepath.Join(compRel, "pvmt.bash"),
		filepath.Join(compRel, "_pvmt"),
		filepath.Join(compRel, "pvmt.fish"),
	} {
		info, err := os.Stat(filepath.Join(base, want))
		if err != nil || info.Size() == 0 {
			t.Errorf("%s: missing or empty (err %v)", want, err)
		}
	}
}

// Every directory gendocs writes is gitignored: its output is regenerated
// by the release build and must never be committed.
func TestOutputDirsAreIgnored(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	for _, dir := range outputDirs {
		if !slices.Contains(lines, "/"+dir+"/") {
			t.Errorf(".gitignore has no /%s/ line", dir)
		}
	}
}
