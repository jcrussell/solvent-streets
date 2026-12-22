// Package metrics is `pvmt roads|parking|sidewalks metrics`: the values a
// city's latest compute stored for a resource (internal/results), city-wide
// or per hex, as long-form rows.
package metrics

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/metric"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

type Options struct {
	IO           *iostreams.IOStreams
	ResourceType resource.Source
	UnitSystem   func() units.System
	EachCity     cmdutil.EachCityFunc
	Exporter     cmdutil.Exporter

	// Metrics, Class, Kind and Scope narrow the city-wide rows; Scope
	// narrows the hex rows too. Hex names the one metric to read per hex
	// instead.
	Metrics []string
	Class   string
	Kind    string
	Scope   string
	Hex     string
}

// totalClass is the class, or kind, of a city's total: the stored class "".
const totalClass = "total"

// classesOf are the --class values of rt's rows: its classes, and the total.
func classesOf(rt resource.Source) []string {
	switch t := rt.Type(); t { //nolint:exhaustive // the three pavement resources
	case resource.TypeRoads:
		return append(forecast.HighwayClasses(), totalClass)
	default:
		return []string{string(t), totalClass}
	}
}

// kinds are the --kind values of parking's rows: the kinds, and the total.
var kinds = append(slices.Clone(resource.ParkingKinds), totalClass)

// scopes are the --scope values, in the order rows come.
var scopes = []resource.Scope{resource.ScopeAll, resource.ScopeCity}

// NewCmdMetrics builds the metrics subcommand over rt. Its help text is set
// by the command group (Short, Long, Example).
func NewCmdMetrics(f *cmdutil.Factory, rt resource.Source, runF func(context.Context, *Options) error) *cobra.Command {
	opts := &Options{
		IO:           f.IOStreams,
		ResourceType: rt,
		UnitSystem:   f.UnitSystem,
		EachCity:     cmdutil.ForEachReadCity(f),
	}
	var metricList string
	cmd := &cobra.Command{
		Use:  "metrics",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := opts.parse(metricList); err != nil {
				return err
			}
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return runMetrics(cmd.Context(), opts)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&metricList, "metric", "", "Only these comma-separated city-wide metrics (paved_area, road_length, ...)")
	fl.StringVar(&opts.Class, "class", "", "Only rows of this class ("+strings.Join(classesOf(rt), ", ")+")")
	fl.StringVar(&opts.Scope, "scope", "", "Only this scope: all (every owner) or city (what the city maintains)")
	fl.StringVar(&opts.Hex, "hex", "", "Read this metric per hex instead (paved_area, paved_share, ...)")
	cmd.MarkFlagsMutuallyExclusive("hex", "metric")
	cmd.MarkFlagsMutuallyExclusive("hex", "class")
	if rt.Type() == resource.TypeParking {
		fl.StringVar(&opts.Kind, "kind", "", "Only rows of this kind of parking ("+strings.Join(kinds, ", ")+")")
		cmd.MarkFlagsMutuallyExclusive("hex", "kind")
		cmd.MarkFlagsMutuallyExclusive("class", "kind")
	}
	cmdutil.MustRegisterFlagCompletion(cmd, "scope", cobra.FixedCompletions(scopeNames(), cobra.ShellCompDirectiveNoFileComp))
	cmdutil.AddJSONFlags(cmd, &opts.Exporter, jsonFields)
	return cmd
}

func scopeNames() []string {
	names := make([]string, len(scopes))
	for i, s := range scopes {
		names[i] = s.Name()
	}
	return names
}

// parse checks the flags against the metric catalog and the scopes before
// any city is read.
func (o *Options) parse(metricList string) error {
	if o.Scope != "" && !slices.Contains(scopeNames(), o.Scope) {
		return cmdutil.UnknownValueErrorf("--scope", o.Scope, scopeNames())
	}
	if classes := classesOf(o.ResourceType); o.Class != "" && !slices.Contains(classes, o.Class) {
		return cmdutil.UnknownValueErrorf("--class", o.Class, classes)
	}
	if o.Kind != "" && !slices.Contains(kinds, o.Kind) {
		return cmdutil.UnknownValueErrorf("--kind", o.Kind, kinds)
	}
	if o.Hex != "" {
		if err := metric.CheckHex(o.Hex); err != nil {
			return cmdutil.FlagErrorf("--hex: %v", err)
		}
		return nil
	}
	for m := range strings.SplitSeq(metricList, ",") {
		if m = strings.TrimSpace(m); m == "" {
			continue
		}
		if err := metric.CheckCity(m); err != nil {
			return cmdutil.FlagErrorf("--metric: %v", err)
		}
		o.Metrics = append(o.Metrics, m)
	}
	return nil
}

// Short is the one-line help of the metrics subcommand of a group whose
// features are noun.
func Short(noun string) string {
	return "Show the values the latest compute stored for " + noun
}

// Long is the --help description of the metrics subcommand of a group whose
// features, of rt, are noun.
func Long(noun string, rt resource.Source) string {
	classes := `a highway class, as the forecast groups them`
	switch rt.Type() { //nolint:exhaustive // the three pavement resources
	case resource.TypeParking:
		classes = `"parking", which paved area and feature count are split
under. The lot count, lot area and spaces are split by kind of lot instead
(surface, multi_story, underground, ...), and their rows carry the kind in
place of the class, "total" for the city's total`
	case resource.TypeSidewalks:
		classes = `"sidewalks", which paved area and feature count are split under`
	}
	return fmt.Sprintf(`Show what each configured city's latest compute stored for its %[1]s, or
the one --city names: one row per metric, scope and class, with its value
and unit (--json adds the run that wrote it). It reads the stored values and writes
nothing; they are what 'pvmt export' publishes. Run 'pvmt %[2]s status' to see
whether that compute is current.

The scope is all (every owner's %[1]s) or city (what the city maintains).
The class is "total" for the city's total, or %[3]s. Areas and lengths are
shown in the active unit system; --json gives each value in the metric's
own unit (m2, m, count, share).

--hex reads one metric per hex instead: one row per hex the compute stored
it for, by hex id.

These are compute's figures: the shapes unioned and clipped to the city.
'pvmt %[2]s list' sizes each feature on its own, so its sums are larger.`, noun, rt.Type(), classes)
}

// Example is the --help example text of the metrics subcommand of the
// group named group.
func Example(group string, rt resource.Source) string {
	return fmt.Sprintf(`  # Everything one city's latest compute stored for its %[1]s
  pvmt --city berkeley-ca %[1]s metrics

  # The paved area the city maintains, by class
  pvmt --city berkeley-ca %[1]s metrics --metric paved_area --scope city

  # Paved area over every configured city
  pvmt %[1]s metrics --metric paved_area --class total --scope all \
      --json value --jq 'map(.value) | add'

  # Each hex's paved share, as JSON
  pvmt --city berkeley-ca %[1]s metrics --hex paved_share \
      --json hex_id,value`, group)
}

// row is one stored value: a city-wide metric, or with HexID set, one hex's.
type row struct {
	// Class is the row's class, or for a metric split by kind of parking
	// (results.ByKind), Kind its kind; "total" for the city's total.
	City, Scope, Class, Kind, Metric, HexID string
	Value                                   float64
	RunID                                   int64
	ComputedAt                              time.Time
}

func (r row) unit() string {
	d, _ := metric.Lookup(r.Metric)
	return d.Unit
}

func (r row) ExportData(fields []string) map[string]any { return rowFields.Export(r, fields) }

var rowFields = cmdutil.Fields[row]{
	cmdutil.Always("city", func(r row) any { return r.City }),
	cmdutil.Always("scope", func(r row) any { return r.Scope }),
	cmdutil.OmitZero("hex_id", func(r row) string { return r.HexID }),
	cmdutil.OmitZero("class", func(r row) string { return r.Class }),
	cmdutil.OmitZero("kind", func(r row) string { return r.Kind }),
	cmdutil.Always("metric", func(r row) any { return r.Metric }),
	cmdutil.Always("value", func(r row) any { return r.Value }),
	cmdutil.Always("unit", func(r row) any { return r.unit() }),
	cmdutil.Always("run_id", func(r row) any { return r.RunID }),
	cmdutil.Always("computed_at", func(r row) any { return r.ComputedAt }),
}

var jsonFields = rowFields.Names()

func runMetrics(ctx context.Context, opts *Options) error {
	t := opts.ResourceType.Type()
	var (
		stream  *cmdutil.RowStream
		matched int
	)
	if opts.Exporter != nil {
		stream = cmdutil.NewRowStream(opts.IO, opts.Exporter)
	}
	err := opts.EachCity(ctx, func(ctx context.Context, city *config.CityConfig, store db.Store) error {
		rows, err := cityRows(ctx, opts, t, city, store)
		matched += len(rows)
		switch {
		case stream != nil:
			err = errors.Join(err, cmdutil.StreamRows(stream, rows))
		case len(rows) > 0:
			err = errors.Join(err, table(opts, rows))
		}
		return err
	})
	if err != nil && matched == 0 {
		return err
	}
	if matched == 0 && opts.Exporter == nil {
		fmt.Fprintf(opts.IO.ErrOut, "No %s metrics match.\n", t)
		return err
	}
	if stream != nil {
		return errors.Join(err, stream.Close())
	}
	return err
}

// cityRows is the rows of city's latest compute of t that pass the flags,
// in the store's order: scope, then class and metric, or hex id.
func cityRows(ctx context.Context, opts *Options, t resource.Type, city *config.CityConfig, store db.Store) ([]row, error) {
	var subjects []string
	for _, s := range scopes {
		subjects = append(subjects, resource.Subject(t.With(s)))
	}
	stored, err := store.ListCityMetrics(ctx, subjects)
	if err != nil {
		return nil, err
	}
	if len(stored) == 0 {
		return nil, cmdutil.SkipNeedsFirst(opts.IO.ErrOut, fmt.Errorf("no %s computed for %s", t, city.Name),
			fmt.Sprintf("pvmt --city %s %s compute", city.Slug(), t))
	}
	if opts.Hex != "" {
		return hexRows(ctx, opts, t, city, store)
	}
	var rows []row
	for _, m := range results.NewestRun(stored) {
		r := row{City: city.Slug(), Scope: resource.Type(m.Subject).Scope().Name(), Class: m.Class,
			Metric: m.Metric, Value: m.Value, RunID: m.RunID, ComputedAt: m.ComputedAt}
		if r.Class == "" {
			r.Class = totalClass
		}
		if t == resource.TypeParking && results.ByKind(m.Metric) {
			r.Class, r.Kind = "", r.Class
		}
		if opts.keep(r) {
			rows = append(rows, r)
		}
	}
	return rows, nil
}

// hexRows is the rows of city's per-hex opts.Hex for each scope of t.
func hexRows(ctx context.Context, opts *Options, t resource.Type, city *config.CityConfig, store db.Store) ([]row, error) {
	var rows []row
	for _, s := range scopes {
		if opts.Scope != "" && opts.Scope != s.Name() {
			continue
		}
		stored, err := store.ListHexMetrics(ctx, opts.Hex, resource.Subject(t.With(s)))
		if err != nil {
			return nil, err
		}
		for _, m := range stored {
			rows = append(rows, row{City: city.Slug(), Scope: s.Name(), Metric: m.Metric, HexID: m.HexID,
				Value: m.Value, RunID: m.RunID, ComputedAt: m.ComputedAt})
		}
	}
	return rows, nil
}

func (o *Options) keep(r row) bool {
	return (o.Scope == "" || o.Scope == r.Scope) &&
		(o.Class == "" || o.Class == r.Class) &&
		(o.Kind == "" || o.Kind == r.Kind) &&
		(len(o.Metrics) == 0 || slices.Contains(o.Metrics, r.Metric))
}

func table(opts *Options, rows []row) error {
	sys := opts.UnitSystem()
	tp := iostreams.NewTablePrinter(opts.IO)
	hex := opts.Hex != ""
	if hex {
		tp.AddHeader("City", "Scope", "Hex", "Metric", "Value", "Unit")
	} else {
		second := "Class"
		if opts.ResourceType.Type() == resource.TypeParking {
			second = "Class or kind"
		}
		tp.AddHeader("City", "Scope", second, "Metric", "Value", "Unit")
	}
	for _, r := range rows {
		value, unit := display(r.Value, r.unit(), sys)
		second := r.Class + r.Kind
		if hex {
			second = r.HexID
		}
		tp.AddRow(r.City, r.Scope, second, r.Metric, value, unit)
	}
	return tp.Render()
}

// display is a stored value in the unit system, with its unit's name: an
// area or length converted (units.AreaValue, LengthValue), any other unit
// as stored.
func display(v float64, unit string, sys units.System) (string, string) {
	switch unit {
	case metric.UnitSquareMeters:
		return units.AreaText(v, sys), units.AreaUnit(sys)
	case metric.UnitMeters:
		return units.LengthText(v, sys, 2), units.LengthUnit(sys)
	case metric.UnitCount:
		return strconv.FormatFloat(v, 'f', 0, 64), unit
	}
	return strconv.FormatFloat(v, 'g', 4, 64), unit
}
