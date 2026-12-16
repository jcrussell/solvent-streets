package widths

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/featattr"
	"github.com/jcrussell/solvent-streets/internal/featattr/attrimport"
	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/streetwidth"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

type ImportOptions struct {
	IO *iostreams.IOStreams
	cmdutil.CityScope
	runFlags

	DryRun   bool
	Exporter cmdutil.Exporter

	rows *[]importRow // the --json accumulator; nil for text
}

// The results of a city's import.
const (
	importStored        = "stored"
	importAlreadyStored = "already_stored"
	importWouldStore    = "would_store"
	importPassedOver    = "passed_over"
)

// importRow is one city's import.
type importRow struct {
	City string `json:"city"`
	Run  string `json:"run"`
	// Result is stored, already_stored, would_store (--dry-run) or
	// passed_over, for a city the run has no widths of; RunStatus is the
	// city's status in the run, empty (and left out) for one the run has
	// not measured.
	Result    string `json:"result"`
	RunStatus string `json:"run_status"`
	// ValueCount is the widths stored, and LeftOutCount those review
	// decided against; they, Source and ObservedDate are left out of a
	// passed-over city's row.
	ValueCount   int    `json:"value_count"`
	LeftOutCount int    `json:"left_out_count"`
	Source       string `json:"source"`
	ObservedDate string `json:"observed_date"`
}

var _ cmdutil.RowExporter = importRow{}

func (r importRow) ExportData(fields []string) map[string]any {
	return importFields.Export(r, fields)
}

// importFields: a value that does not apply is left out (docs/json.md).
var importFields = cmdutil.Fields[importRow]{
	cmdutil.Always("city", func(r importRow) any { return r.City }),
	cmdutil.Always("run", func(r importRow) any { return r.Run }),
	cmdutil.Always("result", func(r importRow) any { return r.Result }),
	cmdutil.OmitZero("run_status", func(r importRow) string { return r.RunStatus }),
	{Name: "value_count", Get: func(r importRow) (any, bool) { return r.ValueCount, r.measured() }},
	{Name: "left_out_count", Get: func(r importRow) (any, bool) { return r.LeftOutCount, r.measured() }},
	{Name: "source", Get: func(r importRow) (any, bool) { return r.Source, r.measured() && r.Source != "" }},
	{Name: "observed_date", Get: func(r importRow) (any, bool) { return r.ObservedDate, r.measured() && r.ObservedDate != "" }},
}

// measured is whether the run has widths of the city: not passed over.
func (r importRow) measured() bool { return r.Result != importPassedOver }

func NewCmdImport(f *cmdutil.Factory, runF func(context.Context, *ImportOptions) error) *cobra.Command {
	opts := &ImportOptions{IO: f.IOStreams}
	cmd := &cobra.Command{
		Use:   "import",
		Args:  cobra.NoArgs,
		Short: "Store a run's widths in the database",
		Long: `Store the widths 'pvmt widths measure' wrote, for every configured city
the run has done, or for the one --city names. Each city's widths replace
the ones it had, under the source and observation date the run recorded for
it. A city the run has no widths of is passed over.

A city is stored only when its width file is the one its row of the status
table describes, when every width outside 3.5 to 25 m has a review decision
('pvmt widths status' lists them, 'pvmt widths review' records the
decisions), and when every street of the file is a road the database holds
now. A street that matches none means the roads were ingested again since
the streets were drawn; the city is to be measured again in a new run. A
city that fails a check is held, and nothing of it is stored.

A width decided against (blank) is not stored: compute fills that street as
it fills any street that was not read.

Storing the same widths twice changes nothing. Widths that differ from what
was stored make the city's computes stale: run 'pvmt all compute' after.`,
		Example: `  # Check every done city without storing anything
  pvmt widths import --dry-run

  pvmt widths import
  pvmt all compute`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := opts.Validate(); err != nil {
				return err
			}
			return cmdutil.ForEachCityRows(cmd.Context(), f, opts.IO, opts.Exporter, func(ctx context.Context, cf *cmdutil.Factory, rows *[]importRow) error {
				cityOpts := *opts
				cityOpts.CityScope, cityOpts.rows = cf.CityScope(), rows
				if opts.DryRun {
					// A dry run only reads: it must not store the city either.
					cityOpts.CityScope = cf.ReadCityScope()
				}
				if runF != nil {
					return runF(ctx, &cityOpts)
				}
				return runImport(ctx, &cityOpts)
			})
		},
	}
	opts.add(cmd, f)
	cmd.Flags().BoolVar(&opts.DryRun, "dry-run", false, cmdutil.DryRunStoreUsage)
	cmdutil.AddJSONFlags(cmd, &opts.Exporter, importFields.Names())
	return cmd
}

// Validate checks the flags.
func (o *ImportOptions) Validate() error { return o.validate() }

// runImport stores one city's widths.
func runImport(ctx context.Context, opts *ImportOptions) error {
	ctx = cmdutil.ContextOr(ctx)
	layout, err := opts.layout()
	if err != nil {
		return err
	}
	city, err := opts.CurrentCity()
	if err != nil {
		return err
	}
	rows, err := streetwidth.ReadTable(layout.Table())
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return cmdutil.NeedsFirst(fmt.Errorf("run %s has no status table at %s", layout.Run, layout.Table()), "pvmt widths measure")
	}
	var row *streetwidth.CityRow
	if i := slices.IndexFunc(rows, func(r streetwidth.CityRow) bool { return r.Slug == city.Slug() }); i >= 0 {
		row = &rows[i]
	}
	if row == nil || row.Status != streetwidth.StatusDone {
		status := ""
		if row != nil {
			status = row.Status
		}
		fmt.Fprintf(opts.IO.ErrOut, "%s: no widths in run %s (%s); passed over.\n", city.Name, layout.Run, cmp.Or(status, "not measured"))
		opts.report(city, importRow{City: city.Slug(), Run: layout.Run, Result: importPassedOver, RunStatus: jsonEnum(status)})
		return cmdutil.ErrNoResults
	}
	return storeWidths(ctx, opts, city, layout, *row)
}

// storeWidths stores the widths of city, done in the run of layout with
// the status table row row, or with --dry-run checks them.
func storeWidths(ctx context.Context, opts *ImportOptions, city *config.CityConfig, layout streetwidth.Layout, row streetwidth.CityRow) error {
	observed, err := time.Parse("2006-01-02", row.Observed)
	if err != nil {
		return fmt.Errorf("%s: its row of %s has observation date %q, not a date", city.Slug(), layout.Table(), row.Observed)
	}
	def, ok := featattr.Lookup(resource.TypeRoads, featattr.Width)
	if !ok {
		return fmt.Errorf("no %s attribute of %s", featattr.Width, resource.TypeRoads)
	}
	store, err := opts.CityDB()
	if err != nil {
		return err
	}
	widths, blanked, err := reviewedWidths(layout, row)
	if err != nil {
		return err
	}
	values, err := attrimport.Parse(bytes.NewReader(widths), def, row.Source, observed)
	if err != nil {
		return fmt.Errorf("%s: %w", layout.Widths(row.Slug), err)
	}
	// Checked first, storing nothing: a street that is no stored road means
	// the roads were ingested again since the streets were drawn.
	matched, err := attrimport.Matched(ctx, store, def.Resource, values.Rows)
	if err != nil {
		return err
	}
	if unmatched := len(values.Rows) - matched; unmatched > 0 {
		return hint.Withf(fmt.Errorf("%s: held: %d of its %d streets are not roads stored now", city.Slug(), unmatched, len(values.Rows)),
			"its roads were ingested again since its streets were drawn: measure it again in a new run ('pvmt --city %s widths measure --run <name>')", city.Slug())
	}
	done := importRow{City: city.Slug(), Run: layout.Run, Result: importWouldStore, RunStatus: jsonEnum(row.Status),
		ValueCount: len(values.Rows), LeftOutCount: blanked, Source: row.Source, ObservedDate: row.Observed}
	if !opts.DryRun {
		changed, err := attrimport.Replace(ctx, store, def, values.Rows)
		if err != nil {
			return err
		}
		done.Result = importStored
		if !changed {
			done.Result = importAlreadyStored
		}
	}
	opts.report(city, done)
	return nil
}

// report adds city's row r to the --json rows, or prints it.
func (o *ImportOptions) report(city *config.CityConfig, r importRow) {
	switch {
	case o.rows != nil:
		*o.rows = append(*o.rows, r)
	case r.Result != importPassedOver: // a city passed over is said on stderr
		fmt.Fprintf(o.IO.Out, "%s: %s %d widths%s (%s).\n", city.Name, strings.ReplaceAll(r.Result, "_", " "), r.ValueCount, leftOut(r.LeftOutCount), r.Source)
	}
}

// reviewedWidths checks that the width file of row's city is the one the row
// describes and that every width worth a look has been looked at, and
// returns it as CSV without the widths review decided against, and how many
// those were.
func reviewedWidths(layout streetwidth.Layout, row streetwidth.CityRow) (widths []byte, blanked int, err error) {
	file, err := streetwidth.ReadWidthFile(layout.Widths(row.Slug))
	if err != nil {
		return nil, 0, err
	}
	if faults := file.Faults(row); len(faults) > 0 {
		return nil, 0, hint.Withf(fmt.Errorf("held: %s", faults[0]),
			"its width file does not hold the streets its row of the status table counts: measure it again in a new run ('pvmt --city %s widths measure --run <name>'); 'pvmt widths status' checks the run", row.Slug)
	}
	decided, err := streetwidth.ReadDecisions(layout)
	if err != nil {
		return nil, 0, err
	}
	if open := decided.Undecided(row.Slug, file.Extremes()); len(open) > 0 {
		return nil, 0, hint.Withf(fmt.Errorf("%s: held: %d of its widths are outside %g to %g m and not reviewed (the first: %s, %s m)",
			row.Slug, len(open), streetwidth.ExtremeLowM, streetwidth.ExtremeHighM, open[0].ID, open[0].Width),
			"'pvmt widths status --extremes extremes.csv' lists them, and 'pvmt widths review' draws them and records what you decide")
	}
	kept, blanked := decided.Blanked(row.Slug, file)
	var buf bytes.Buffer
	if err := kept.Write(&buf); err != nil {
		return nil, 0, err
	}
	return buf.Bytes(), blanked, nil
}

// leftOut says how many widths review decided against, when any.
func leftOut(blanked int) string {
	if blanked == 0 {
		return ""
	}
	return fmt.Sprintf(", leaving out %d that review decided against", blanked)
}
