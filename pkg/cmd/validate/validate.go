// Package validate implements `pvmt validate`: an offline calibration gate that
// checks the forecast model's solvency dollars against committed, cited figures
// from real cities.
//
// This promotes internal/forecast/backtest_test.go into a product surface. The
// test asserts two properties in Go; this reports the residuals as a table a
// reader can audit, and fails the same way in CI. It needs no database, no
// ingest and no network, so it can run anywhere the binary does.
package validate

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

//go:embed reference.json
var referenceJSON []byte

// ReferenceCity is one committed row: a real city with published condition and
// budget figures. See reference.json's _comment for what is cited and what is
// derived — notably PavedAreaSqM is derived from the tool's own output and is
// therefore NOT independent evidence about geometry.
type ReferenceCity struct {
	Slug                     string   `json:"slug"`
	Name                     string   `json:"name"`
	PCI                      float64  `json:"pci"`
	DecayRate                float64  `json:"decay_rate"`
	PavedAreaSqM             float64  `json:"paved_area_sqm"`
	CurrentBudget            float64  `json:"current_budget"`
	PublishedBreakEvenBudget float64  `json:"published_break_even_budget,omitempty"`
	Sources                  []string `json:"sources"`
}

// Yardstick is the cited hold-steady cost per m² a year and its bracket.
type Yardstick struct {
	Value  float64 `json:"value"`
	Low    float64 `json:"low"`
	High   float64 `json:"high"`
	Source string  `json:"source"`
}

// Reference is reference.json, less its _comment: field order and tags are
// the file's layout, which TestIntegration_ReferencePavedAreas reproduces
// when it rewrites the paved areas.
type Reference struct {
	Yardstick Yardstick       `json:"yardstick_per_sqm_year"`
	Cities    []ReferenceCity `json:"cities"`
	Reports   []CityReport    `json:"reports"`
}

// The sets of city reports: where the area comes from, and whether the report
// counts toward the mark its comparison was given.
const (
	ReportSetOwn     = "own report"
	ReportSetTool    = "tool area"
	ReportSetCouncil = "council area"
	ReportSetLeftOut = "left out"
)

// CityReport is a city whose own pavement report publishes what holding its
// condition costs a year.
type CityReport struct {
	Name string `json:"name"`
	Set  string `json:"set"`
	// LeftOut is the rule a ReportSetLeftOut report fails.
	LeftOut                  string  `json:"left_out,omitempty"`
	PCI                      float64 `json:"pci"`
	Years                    int     `json:"years"`
	PublishedBreakEvenBudget float64 `json:"published_break_even_budget"`
	PavedAreaSqM             float64 `json:"paved_area_sqm"`
	// ClassAreasSqM splits the area by road class; without it the network is
	// priced as residential.
	ClassAreasSqM map[string]float64 `json:"class_areas_sqm,omitempty"`
	// CostPerSqM is the city's own price for each of forecast.DefaultCostTiers.
	CostPerSqM []float64 `json:"cost_per_sqm,omitempty"`
	Source     string    `json:"source"`
}

// Result.Status values. A city is gated only when it publishes an independent
// hold-steady figure; everything else is statusContext, which the report shows
// rather than hides — see TestEvaluate_UngatedCitiesAreReportedNotHidden.
const (
	statusPass    = "pass"
	statusFail    = "fail"
	statusContext = "context"
)

// Result is one city's modeled-vs-published comparison. Emitted verbatim by
// --json so a downstream consumer gets the same numbers the table shows.
type Result struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
	// BreakEvenBudget is the modeled smallest constant annual budget that
	// holds the network steady, with the treatment cycle applied.
	BreakEvenBudget float64 `json:"break_even_budget"`
	// BreakEvenPerSqM is BreakEvenBudget / area — the figure §6's anchor is expressed
	// in, and the only one comparable across cities of different sizes.
	BreakEvenPerSqM float64 `json:"break_even_per_sqm_year"`
	CurrentBudget   float64 `json:"current_budget"`
	// PublishedBreakEvenBudget is the city's own published hold-steady figure, when it
	// has one in citable form: the published counterpart of BreakEvenBudget,
	// named for it. Zero means "not published"; those rows are reported for
	// context and are not gated.
	PublishedBreakEvenBudget float64 `json:"published_break_even_budget,omitempty"`
	// Residual is (modeled - published) / published against PublishedBreakEvenBudget.
	// Nil when the city publishes no hold-steady figure.
	Residual *float64 `json:"residual,omitempty"`
	// Status is one of "pass", "fail", "context". "context" means there was
	// nothing independent to check against.
	Status string `json:"status"`
	// Note explains a failure, or why a row is context-only.
	Note string `json:"note,omitempty"`
}

// Report is the full --json payload.
type Report struct {
	Tolerance    float64  `json:"tolerance"`
	Results      []Result `json:"results"`
	PassCount    int      `json:"pass_count"`
	FailCount    int      `json:"fail_count"`
	ContextCount int      `json:"context_count"`
}

// DefaultTolerance is the residual band a gated city must land in.
//
// ±25% is deliberately loose. The model is calibrated on ONE city (§6's Limit),
// its decay rates are not independently identifiable from public data (§2), and
// the condition spread is assumed rather than measured (§4). A tight band would
// encode false confidence and would fail on noise; this catches the thing the
// gate is actually for — a cost-regime or cycle change that moves the dollars by
// a factor, which is what a regression here would look like.
const DefaultTolerance = 0.25

type Options struct {
	IO        *iostreams.IOStreams
	Tolerance float64
	// JSON is set by --json (nil otherwise) and applies --jq / --template to
	// the report.
	JSON *cmdutil.DocumentExporter
}

func NewCmdValidate(f *cmdutil.Factory, runF func(context.Context, *Options) error) *cobra.Command {
	opts := &Options{IO: f.IOStreams, Tolerance: DefaultTolerance}

	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Check the forecast against Bay Area reference figures",
		Long: `Compare the forecast model's break-even budget to committed, cited figures
for the Bay Area cities whose reference data ships with pvmt.

It checks the model, not your configuration: it reads no pvmt.toml, no
database and no network, and your cities, cost tiers and forecast settings
play no part. The reference data ships with the binary and every row
carries its source.

Exits non-zero when a city with a published hold-steady budget falls
outside the tolerance band, so it can run in CI. Only such cities are
gated; the others are reported for context. How each city is priced, and
why the anchor rests on Berkeley alone:
` + cmdutil.HelpTopic("validation", "anchor") + ``,
		Example: `  # Report residuals against published figures
  pvmt validate

  # Machine-readable, for a CI step or a dashboard
  pvmt validate --json

  # Only the failing cities
  pvmt validate --json --jq '.results[] | select(.status == "fail")'

  # Tighten the band
  pvmt validate --tolerance 0.1`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := opts.Validate(); err != nil {
				return err
			}
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return Run(cmd.Context(), opts)
		},
	}

	cmd.Flags().Float64Var(&opts.Tolerance, "tolerance", DefaultTolerance,
		"Maximum absolute residual before a city fails (0.25 = ±25%)")
	cmdutil.AddDocumentJSONFlags(cmd, &opts.JSON, "Emit the report as JSON instead of a table")

	return cmd
}

// Validate checks the flag values at the Options boundary, before any work.
func (o *Options) Validate() error {
	if !(o.Tolerance > 0 && o.Tolerance <= 10) {
		return cmdutil.FlagErrorf("--tolerance %g out of range (0-10, where 0.25 = ±25%%)", o.Tolerance)
	}
	return nil
}

func Run(_ context.Context, opts *Options) error {
	report, err := Evaluate(opts.Tolerance)
	if err != nil {
		return err
	}

	if opts.JSON != nil {
		if err := opts.JSON.Write(opts.IO, report); err != nil {
			return fmt.Errorf("write report: %w", err)
		}
	} else if err := writeTable(opts.IO, report); err != nil {
		return fmt.Errorf("write report: %w", err)
	}

	if report.FailCount > 0 {
		// The table above already named every failing city and its residual, so
		// a top-level "Error: 1 of 1 outside ±25%" would just repeat it. Exit
		// non-zero quietly, per cmdutil.ErrSilent's contract.
		fmt.Fprintf(opts.IO.ErrOut, "%d of %d gated cities outside ±%.0f%%\n",
			report.FailCount, report.FailCount+report.PassCount, opts.Tolerance*100)
		return cmdutil.ErrSilent
	}
	return nil
}

// Evaluate runs the model against every reference city and returns the report.
// Exported so a test — or a future dashboard — can assert on the numbers
// without going through the CLI.
func Evaluate(tolerance float64) (Report, error) {
	var data Reference
	if err := json.Unmarshal(referenceJSON, &data); err != nil {
		return Report{}, fmt.Errorf("parse embedded reference data: %w", err)
	}
	return EvaluateReference(data, tolerance), nil
}

// EvaluateReference is Evaluate over data in place of the embedded reference,
// so a test can report what the gate will print once data is committed.
func EvaluateReference(data Reference, tolerance float64) Report {
	report := Report{Tolerance: tolerance}
	for _, c := range data.Cities {
		report.Results = append(report.Results, evaluateCity(c, tolerance))
	}
	slices.SortFunc(report.Results, func(a, b Result) int { return strings.Compare(a.Slug, b.Slug) })
	for _, r := range report.Results {
		switch r.Status {
		case statusPass:
			report.PassCount++
		case statusFail:
			report.FailCount++
		default:
			report.ContextCount++
		}
	}
	return report
}

func evaluateCity(c ReferenceCity, tolerance float64) Result {
	// Spread the mean PCI exactly as the shipped export/CLI/WASM paths do, so
	// this measures the real pipeline rather than a flat-average shortcut. The
	// spread is load-bearing for the Berkeley match (§4 Resolution): without it
	// the figure lands ~19% low.
	cohorts := forecast.SpreadCohorts([]forecast.RawCohort{{
		Classification: "residential",
		Area:           c.PavedAreaSqM,
		DecayRate:      c.DecayRate,
	}}, c.PCI)

	// Growth 0.005 and a fixed 25-year horizon match backtest_test.go, so docs/validation.md §6 stays reproducible. Cost multiplier is left at bare (1) because the
	// shipped calibration is bare tiers x spread x N=12 — see
	// config.DefaultCostMultiplier.
	params := forecast.NewParams(0.005, nil, forecast.DefaultTreatmentCycleYears, 1)
	breakEven := forecast.BreakEvenBudget(cohorts, 25, params, forecast.StatusQuoStrategy)

	res := Result{
		Slug:                     c.Slug,
		Name:                     c.Name,
		BreakEvenBudget:          breakEven,
		CurrentBudget:            c.CurrentBudget,
		PublishedBreakEvenBudget: c.PublishedBreakEvenBudget,
	}
	if c.PavedAreaSqM > 0 {
		res.BreakEvenPerSqM = breakEven / c.PavedAreaSqM
	}

	if c.PublishedBreakEvenBudget <= 0 {
		res.Status = statusContext
		res.Note = "no published hold-steady budget; not gated"
		return res
	}

	residual := (breakEven - c.PublishedBreakEvenBudget) / c.PublishedBreakEvenBudget
	res.Residual = &residual
	if math.Abs(residual) <= tolerance {
		res.Status = statusPass
	} else {
		res.Status = statusFail
		res.Note = fmt.Sprintf("modeled %s vs published %s",
			fmtDollars(breakEven), fmtDollars(c.PublishedBreakEvenBudget))
	}
	return res
}

func writeTable(io *iostreams.IOStreams, r Report) error {
	cs := io.ColorScheme()
	tp := iostreams.NewTablePrinter(io)
	tp.AddHeader("CITY", "BREAK-EVEN", "$/SQ M·YR", "PUBLISHED", "RESIDUAL", "STATUS")
	for _, res := range r.Results {
		published, residual := "—", "—"
		if res.PublishedBreakEvenBudget > 0 {
			published = fmtDollars(res.PublishedBreakEvenBudget)
		}
		if res.Residual != nil {
			residual = fmt.Sprintf("%+.1f%%", *res.Residual*100)
		}
		status := res.Status
		switch res.Status {
		case statusPass:
			status = cs.Green(statusPass)
		case statusFail:
			status = cs.Red("FAIL")
		}
		tp.AddRow(res.Name, fmtDollars(res.BreakEvenBudget), fmt.Sprintf("$%.2f", res.BreakEvenPerSqM), published, residual, status)
	}
	if err := tp.Render(); err != nil {
		return err
	}

	// Chatter to ErrOut so `pvmt validate > table.txt` yields only the table.
	fmt.Fprintf(io.ErrOut, "\n%d gated (%d pass, %d fail), %d context-only, tolerance ±%.0f%%\n",
		r.PassCount+r.FailCount, r.PassCount, r.FailCount, r.ContextCount, r.Tolerance*100)
	fmt.Fprintln(io.ErrOut,
		"Only cities publishing an independent hold-steady budget are gated; see docs/validation.md §6.")
	return nil
}

func fmtDollars(v float64) string {
	if v >= 1e6 {
		return fmt.Sprintf("$%.1fM", v/1e6)
	}
	return units.FormatDollars(v)
}
