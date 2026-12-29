package list

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/cityfeatures"
	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/featurelist"
	"github.com/jcrussell/solvent-streets/internal/filter"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

type ShowOptions struct {
	IO           *iostreams.IOStreams
	ResourceType resource.Source
	UnitSystem   func() units.System
	EachCity     cmdutil.EachCityFunc
	Exporter     cmdutil.Exporter
	IDs          []string
}

// The statuses of a shown feature.
const (
	statusMeasured = "measured"
	statusLeftOut  = "left_out"
)

// NewCmdShow builds the show subcommand over rt: list's row of each feature
// named, and whether compute measures it. Its help text is set by the
// command group (ShowShort, ShowLong, ShowExample).
func NewCmdShow(f *cmdutil.Factory, rt resource.Source, runF func(context.Context, *ShowOptions) error) *cobra.Command {
	opts := &ShowOptions{
		IO:           f.IOStreams,
		ResourceType: rt,
		UnitSystem:   f.UnitSystem,
		EachCity:     cmdutil.ForEachReadCity(f),
	}
	cmd := &cobra.Command{
		Use:  "show <id>...",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IDs = args
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return runShow(cmd.Context(), opts)
		},
	}
	cmdutil.AddJSONFlags(cmd, &opts.Exporter, showFieldNames)
	return cmd
}

// ShowShort is the one-line help of the show subcommand of a group whose
// features are noun.
func ShowShort(noun string) string {
	return "Show how compute treats some of the " + noun + ", by id"
}

// ShowLong is the --help description of the show subcommand of a group
// whose features, of rt, are noun.
func ShowLong(noun string, rt resource.Source) string {
	return fmt.Sprintf(`Show each stored feature of the %[1]s whose id is given (as 'pvmt %[2]s
list' prints it), in every configured city that holds it, or the one --city
names: the row list gives it, with the rule that decided its jurisdiction
and why, and whether compute measures it. A feature compute leaves out is
shown with the reason: a road that is not a carriageway (a platform, a
planned road), a road of a source compute does not measure in a city whose
roads come from two, a geometry compute cannot make a shape of (a lot that
is not a polygon, or a degenerate shape), or a feature with no part
inside the city. It reads the stored features and writes nothing.`, noun, rt.Type())
}

// ShowExample is the --help example text of the show subcommand of the
// group named group.
func ShowExample(group string) string {
	return fmt.Sprintf(`  # Why one way is billed to the county
  pvmt --city berkeley-ca %[1]s show osm:way:123

  # Several features, wherever they are stored, as JSON
  pvmt %[1]s show osm:way:123 osm:way:456 \
      --json city,id,rule,status,reason`, group)
}

// showRow is a feature's list row with how compute treats it.
type showRow struct {
	featureRow
	Status, Reason string
	// StandsForM is how much street a road's own width reading stands for
	// (resource.Feature.WidthStandsForM); 0 for any other.
	StandsForM float64
}

var showOnlyFields = cmdutil.Fields[showRow]{
	cmdutil.Always("rule_reason", func(r showRow) any { return filter.Rule(r.Rule).Describe() }),
	cmdutil.OmitZero("represented_length_m", func(r showRow) float64 { return r.StandsForM }),
	cmdutil.Always("status", func(r showRow) any { return r.Status }),
	cmdutil.OmitZero("reason", func(r showRow) string { return r.Reason }),
}

var showFieldNames = append(featureFields.Names(), showOnlyFields.Names()...)

func (r showRow) ExportData(fields []string) map[string]any {
	out := featureFields.Export(r.featureRow, fields)
	maps.Copy(out, showOnlyFields.Export(r, fields))
	return out
}

func runShow(ctx context.Context, opts *ShowOptions) error {
	t := opts.ResourceType.Type()
	found := map[string]bool{}
	var stream *cmdutil.RowStream
	if opts.Exporter != nil {
		stream = cmdutil.NewRowStream(opts.IO, opts.Exporter)
	}
	err := opts.EachCity(ctx, func(ctx context.Context, city *config.CityConfig, store db.Store) error {
		rows, err := showCity(ctx, opts.ResourceType, city, store, opts.IDs)
		if err != nil {
			return err
		}
		for _, r := range rows {
			found[r.ID] = true
		}
		if stream != nil {
			return cmdutil.StreamRows(stream, rows)
		}
		return showBlocks(opts, rows)
	})
	var missing []string
	for _, id := range opts.IDs {
		if !found[id] {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		fmt.Fprintf(opts.IO.ErrOut, "No %s stored with id %s.\n", t, strings.Join(missing, ", "))
		fmt.Fprintf(opts.IO.ErrOut, "An id is as 'pvmt %s list --json id' prints it, such as osm:way:123.\n", t)
	}
	if len(missing) == len(opts.IDs) && err == nil {
		return cmdutil.ErrNoResults
	}
	if stream != nil {
		return errors.Join(err, stream.Close())
	}
	return err
}

// showCity is the rows of the features of t with ids that city stores. The
// city's features are loaded, as list loads them, only when it holds one.
func showCity(ctx context.Context, rt resource.Source, city *config.CityConfig, store db.Store, ids []string) ([]showRow, error) {
	t := rt.Type()
	var stored []resource.Feature
	for _, id := range ids {
		f, ok, err := store.GetFeature(ctx, t, id)
		if err != nil {
			return nil, err
		}
		if ok {
			stored = append(stored, db.ResourceFeatures([]db.Feature{f})...)
		}
	}
	if len(stored) == 0 {
		return nil, nil
	}
	loaded, err := cityfeatures.Measured(ctx, store, t)
	if err != nil {
		return nil, err
	}
	features, b, err := atWidths(ctx, store, t, city, loaded)
	if err != nil {
		return nil, err
	}
	measured := make(map[string]resource.Feature, len(features))
	for _, f := range features {
		measured[f.ID] = f
	}
	// Whether compute's own buffer step (the resource's BufferFeaturesPaired)
	// keeps f: a lot that is not a polygon, or a shape that will not clean,
	// it drops.
	shaped := func(f resource.Feature) bool {
		return len(rt.BufferFeaturesPaired(ctx, []resource.Feature{f}, b.Proj)) > 0
	}
	rows := make([]showRow, len(stored))
	for i, f := range stored {
		rows[i] = fate(city.Slug(), t, f, measured, loaded.Source, b, shaped)
	}
	return rows, nil
}

// fate is stored feature f's row and how compute treats it, given the
// features it measures (at their widths), for roads of two sources the one
// it measures, and whether compute's buffer step keeps a feature (shaped).
func fate(city string, t resource.Type, f resource.Feature, measured map[string]resource.Feature, source string, b *geo.Boundary, shaped func(resource.Feature) bool) showRow {
	m, isMeasured := measured[f.ID]
	if isMeasured {
		f = m
	}
	r, inside := featurelist.RowOf(city, t, f, b)
	row := showRow{featureRow: featureRow{r, t != resource.TypeParking}, Status: statusLeftOut, StandsForM: f.WidthStandsForM}
	switch {
	case t == resource.TypeRoads && !resource.IsCarriageway(f.Tags):
		row.Reason = fmt.Sprintf("highway=%s is not a carriageway", f.Tags["highway"])
	case !isMeasured && source != "" && f.SourceAPI != source:
		row.Reason = fmt.Sprintf("the city's roads are measured from %s; its %s roads are left out", source, f.SourceAPI)
	case !isMeasured:
		row.Reason = "compute does not measure it"
	case !shaped(f):
		row.Reason = "compute cannot make a shape of its geometry (a lot that is not a polygon, or a degenerate shape)"
	case !inside:
		row.Reason = "no part of it is inside the city boundary"
	case !resource.PavedAtGround(f.Tags):
		row.Status = statusMeasured
		row.Reason = "not pavement at ground level (underground, or an unpaved road or lot): compute adds no paved area for it"
	default:
		row.Status = statusMeasured
	}
	return row
}

// showBlocks prints each row as a block of field and value, in --json's
// field order, with lengths and areas in the unit system and the tags last.
func showBlocks(opts *ShowOptions, rows []showRow) error {
	sys := opts.UnitSystem()
	for _, r := range rows {
		values := r.ExportData(showFieldNames)
		tp := iostreams.NewTablePrinter(opts.IO)
		for _, name := range showFieldNames {
			v, ok := values[name]
			if !ok || name == "tags" {
				continue
			}
			label, value := name, fmt.Sprint(v)
			switch x := v.(type) {
			case bool:
				value = yesNo(x)
			case float64:
				switch name {
				case "area":
					label, value = "area ("+units.AreaUnit(sys)+")", units.AreaText(x, sys)
				default: // width_m, length_m, represented_length_m
					label, value = strings.TrimSuffix(name, "_m")+" ("+units.LengthUnit(sys)+")", units.LengthText(x, sys, 2)
				}
			}
			tp.AddRow(label, value)
		}
		for _, k := range slices.Sorted(maps.Keys(r.Tags)) {
			tp.AddRow("tag", k+"="+r.Tags[k])
		}
		if err := tp.Render(); err != nil {
			return err
		}
		fmt.Fprintln(opts.IO.Out)
	}
	return nil
}
