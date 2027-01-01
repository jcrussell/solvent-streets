package integration

import (
	"os"
	"path/filepath"
	"reflect"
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
	// source is what the config says of the figure: an initial_pci_cite or a
	// funding. nil means the figure is stated without one.
	type cite struct {
		value   float64
		source  any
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
			checkDefaultCosts(t, example, cfg, &city)
			if city.Forecast == nil {
				continue
			}
			fc := city.Forecast
			figures := map[string]cite{
				"initial_pci":     {value: fc.InitialPCI},
				"hold_pci_budget": {value: fc.HoldPCIBudget},
				"current_budget":  {value: fc.CurrentBudget},
			}
			for field, c := range map[string]*config.Citation{"initial_pci": fc.InitialPCICite, "hold_pci_budget": fc.HoldPCIBudgetCite} {
				if c != nil {
					figures[field] = cite{value: figures[field].value, source: c.URL}
				}
			}
			if f := fc.Funding; f != nil {
				figures["current_budget"] = cite{value: fc.CurrentBudget, source: *f}
			}
			for field, figure := range figures {
				if figure.value == 0 {
					continue
				}
				figure.example = example
				key := city.Name + " " + field
				// The site makes claims about named cities on these figures.
				if figure.source == nil {
					t.Errorf("%s: examples/%s does not say where it comes from", key, example)
				}
				first, ok := seen[key]
				if !ok {
					seen[key] = figure
					continue
				}
				repeated++
				if first.value != figure.value {
					t.Errorf("%s: %v in examples/%s, %v in examples/%s", key, first.value, first.example, figure.value, example)
				} else if !reflect.DeepEqual(first.source, figure.source) {
					t.Errorf("%s: examples/%s and examples/%s source it differently:\n%+v\n%+v", key, first.example, example, first.source, figure.source)
				}
			}
		}
	}
	if repeated == 0 {
		t.Error("no cited figure is stated by two examples: the check compared nothing")
	}
}

// checkDefaultCosts: Compare ranks the shipped cities against each other, so
// all of them are priced at the default tiers. A regional price needs a cited
// cost_multiplier, and this check changed to allow it.
func checkDefaultCosts(t *testing.T, example string, cfg *config.Config, city *config.CityConfig) {
	t.Helper()
	fc := cfg.ResolvedForecast(city)
	if len(fc.CostTiers) > 0 || fc.CostMultiplier != config.DefaultCostMultiplier {
		t.Errorf("examples/%s prices %s at its own cost tiers or multiplier (%v, ×%g), so it cannot be compared with the rest",
			example, city.Name, fc.CostTiers, fc.CostMultiplier)
	}
}
