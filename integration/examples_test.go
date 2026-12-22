package integration

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/goldentest"
)

// externalExampleConsumers names the example directories something outside
// examples/ depends on by path, and who depends on them. A rename is otherwise
// silent here: TestShippedExamplesLoad enumerates whatever directories exist,
// so it would happily pass on the renamed dir while the release smoke test
// broke at release time — which is the failure shape this file exists to
// kill.
var externalExampleConsumers = map[string]string{
	"livermore-ca": "TestReleaseSmoke (integration/release_smoke_test.go) and TestE2ENetwork_Livermore",
	"all":          "`make site` (SITE_PVMT in the Makefile)",
	"bay-area-ca":  "TestIntegration_ReferencePavedAreas and TestIntegration_BacktestCohorts (corpustest)",
}

// TestShippedExamplesLoad: every example under
// examples/ must survive config.Load, so a validation rule that outdates a
// shipped config fails on the PR that adds the rule.
//
// The release smoke test runs against examples/livermore-ca, and only in the
// release workflow, so a validation rule that broke it would go unnoticed
// until a release. This test loads it, along with every other example, on
// every PR.
//
// Load, not LoadFS: examples/all is built entirely from [[include]], which
// LoadFS rejects outright, so going through Load also catches a broken or
// renamed include target. Only the error is asserted — examples/all emits
// non-fatal load warnings by design (one per city whose calibration is
// superseded), so a "no warnings" assertion would fail on a healthy config.
func TestShippedExamplesLoad(t *testing.T) {
	dir := filepath.Join(goldentest.RepoRoot(t), "examples")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}

	loaded := make(map[string]bool)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(dir, e.Name(), "pvmt.toml")
		if _, err := os.Stat(path); err != nil {
			continue // a subdirectory that isn't an example (build output, docs)
		}
		loaded[e.Name()] = true
		t.Run(e.Name(), func(t *testing.T) {
			if _, err := config.Load(path); err != nil {
				t.Errorf("config.Load(%s): %v", path, err)
			}
		})
	}

	for name, consumer := range externalExampleConsumers {
		if !loaded[name] {
			t.Errorf("examples/%s/pvmt.toml is missing — %s depends on that exact path", name, consumer)
		}
	}
}

// TestShippedExamplesAgreeOnCitedFigures: a city defined in several examples
// may be drawn on a different grid in each, but its cited condition and budget
// are facts, so two configs that both state one must state the same. Two
// copies that differ mean one was updated and the other forgotten, and the
// combined site publishes whichever it includes first.
func TestShippedExamplesAgreeOnCitedFigures(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join(goldentest.RepoRoot(t), "examples", "*", "pvmt.toml"))
	if err != nil {
		t.Fatal(err)
	}
	type cite struct {
		value   float64
		example string
	}
	seen := make(map[string]cite)
	repeated := 0
	for _, path := range paths {
		example := filepath.Base(filepath.Dir(path))
		if example == "all" {
			continue // declares no city: it includes the others
		}
		cfg, err := config.Load(path)
		if err != nil {
			t.Fatalf("config.Load(%s): %v", path, err)
		}
		for _, city := range cfg.Cities {
			if city.Forecast == nil {
				continue
			}
			for field, value := range map[string]float64{
				"initial_pci":    city.Forecast.InitialPCI,
				"current_budget": city.Forecast.CurrentBudget,
			} {
				if value == 0 {
					continue
				}
				key := city.Name + " " + field
				first, ok := seen[key]
				if !ok {
					seen[key] = cite{value, example}
					continue
				}
				repeated++
				if first.value != value {
					t.Errorf("%s: %v in examples/%s, %v in examples/%s", key, first.value, first.example, value, example)
				}
			}
		}
	}
	if repeated == 0 {
		t.Error("no cited figure is stated by two examples: the check compared nothing")
	}
}
