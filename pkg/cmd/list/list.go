// Package list is the list subcommand of the pavement command groups,
// `pvmt roads|parking|sidewalks list`: the features compute measures, one
// row each or added up by --group-by, as internal/featurelist gives them.
package list

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/cityfeatures"
	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/featurelist"
	"github.com/jcrussell/solvent-streets/internal/filter"
	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/internal/warn"
	"github.com/jcrussell/solvent-streets/pkg/cmd/compute"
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

	Filter  featurelist.Filter
	GroupBy []string
}

// NewCmdList builds the list subcommand over rt. Its help text is set by
// the command group (Short, Long, Example).
func NewCmdList(f *cmdutil.Factory, rt resource.Source, runF func(context.Context, *Options) error) *cobra.Command {
	opts := &Options{
		IO:           f.IOStreams,
		ResourceType: rt,
		UnitSystem:   f.UnitSystem,
		EachCity:     cmdutil.ForEachReadCity(f),
	}
	var (
		groupBy string
		tags    []string
	)
	cmd := &cobra.Command{
		Use:  "list",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, s := range tags {
				t, err := featurelist.ParseTag(s)
				if err != nil {
					return cmdutil.FlagErrorf("--tag: %v", err)
				}
				opts.Filter.Tags = append(opts.Filter.Tags, t)
			}
			if err := validateFilter(opts.Filter); err != nil {
				return err
			}
			keys, err := featurelist.ParseGroupBy(groupBy)
			if unknown, ok := errors.AsType[*featurelist.UnknownKeyError](err); ok {
				return cmdutil.UnknownValueErrorf("--group-by key", unknown.Key, append(slices.Clone(featurelist.GroupKeys), "tag:<key>"))
			} else if err != nil {
				return err
			}
			if err := checkKeysApply(rt, keys); err != nil {
				return err
			}
			opts.GroupBy = keys
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return runList(cmd.Context(), opts)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&opts.Filter.Jurisdiction, "jurisdiction", "", "Only features of this jurisdiction ("+strings.Join(jurisdictionNames(), ", ")+")")
	fl.StringVar(&opts.Filter.Rule, "rule", "", "Only features this jurisdiction rule decided ("+strings.Join(ruleNames(), ", ")+`; "default" when no rule claimed it)`)
	fl.StringVar(&opts.Filter.Source, "source", "", "Only features ingested from this source (overpass, arcgis, ...)")
	switch rt.Type() { //nolint:exhaustive // the three pavement resources list
	case resource.TypeRoads:
		fl.StringVar(&opts.Filter.Class, "class", "", "Only roads of this class, as compute files them ("+strings.Join(forecast.HighwayClasses(), ", ")+")")
	case resource.TypeParking:
		fl.StringVar(&opts.Filter.Kind, "kind", "", "Only lots of this kind ("+strings.Join(resource.ParkingKinds, ", ")+")")
	}
	fl.StringArrayVar(&tags, "tag", nil, "Only features with this OSM tag, key=value (key= for none); repeat to require several")
	fl.StringVar(&groupBy, "group-by", "", "Add the features up by these comma-separated keys ("+strings.Join(groupKeysOf(rt), ", ")+", or tag:<key> for an OSM tag)")
	cmdutil.AddJSONFlags(cmd, &opts.Exporter, jsonFields)
	return cmd
}

func jurisdictionNames() []string {
	names := make([]string, len(filter.Jurisdictions))
	for i, j := range filter.Jurisdictions {
		names[i] = j.String()
	}
	return names
}

func ruleNames() []string {
	var names []string
	for _, r := range filter.Rules() {
		names = append(names, string(r))
	}
	return names
}

// notOf are the group-by keys rt's features do not have: a lot has no
// class, direction or width, and only a lot has a kind; a sidewalk has no
// class either.
func notOf(rt resource.Source) []string {
	switch rt.Type() { //nolint:exhaustive // the three pavement resources list
	case resource.TypeParking:
		return []string{featurelist.KeyClass, featurelist.KeyOneway, featurelist.KeyWidthSource}
	case resource.TypeSidewalks:
		return []string{featurelist.KeyClass, featurelist.KeyKind}
	}
	return []string{featurelist.KeyKind}
}

// groupKeysOf is the fixed group-by keys that apply to rt's features.
func groupKeysOf(rt resource.Source) []string {
	not := notOf(rt)
	return slices.DeleteFunc(slices.Clone(featurelist.GroupKeys), func(k string) bool { return slices.Contains(not, k) })
}

// checkKeysApply refuses a group-by key rt's features do not have.
func checkKeysApply(rt resource.Source, keys []string) error {
	for _, k := range keys {
		if slices.Contains(notOf(rt), k) {
			return cmdutil.FlagErrorf("--group-by key %q does not apply to %s (valid: %s, tag:<key>)", k, rt.Type(), strings.Join(groupKeysOf(rt), ", "))
		}
	}
	return nil
}

// validateFilter refuses a jurisdiction, rule, class or kind no feature can
// have, which would otherwise list nothing without saying why.
func validateFilter(fl featurelist.Filter) error {
	for _, c := range []struct {
		flag, value string
		valid       []string
	}{
		{"--jurisdiction", fl.Jurisdiction, jurisdictionNames()},
		{"--rule", fl.Rule, ruleNames()},
		{"--class", fl.Class, forecast.HighwayClasses()},
		{"--kind", fl.Kind, resource.ParkingKinds},
	} {
		if c.value != "" && !slices.Contains(c.valid, c.value) {
			return cmdutil.UnknownValueErrorf(c.flag, c.value, c.valid)
		}
	}
	return nil
}

// Short is the one-line help of the list subcommand of a group whose
// features are noun.
func Short(noun string) string {
	return "List " + noun + " as the next compute would measure them"
}

// Long is the --help description of the list subcommand of a group whose
// features, of rt, are noun.
func Long(noun string, rt resource.Source) string {
	size := `Each row is a feature compute measures: its city, id, source, kind of
parking (surface, multi_story, ... as 'pvmt parking metrics' reports it), the
jurisdiction this pvmt's rules give it and the rule that decided, its
projected polygon area, and its OSM tags.`
	sums := "feature count and area"
	if rt.Type() != resource.TypeParking {
		sums = "feature count, length, area and mean width (weighted by length)"
		size = `Each row is a feature compute measures: its city, id, source, class
(roads only: the class compute files it under, as 'pvmt roads metrics'
reports it), the jurisdiction this pvmt's rules give it and the rule that
decided, its direction, the width compute buffers it to and where that width
comes from, its length inside the city, its area (that length times its
width), and its OSM tags.

A width source is read (the road's own reading), name or near (readings of
roads of the same name, or nearby), class or prior (its class's), or
tags:width, tags:lanes or tags:highway when its tags give it.`
	}
	return fmt.Sprintf(`List the %[1]s that compute measures in every configured city, or the
one --city names, classified by this pvmt's rules: what the next compute
would do with them, before it runs. It reads the stored features and writes
nothing.

%[2]s

Only what lies inside the city's boundary is listed: a road or sidewalk
by the length of it inside, and a lot, which cannot be cut so, whole when
its center is inside. The area here counts each feature on its own, so
overlaps count twice; compute unions the shapes and clips them to the city,
so its area is smaller. A feature that is not pavement at ground level (an
underground garage, a road or lot whose surface is unpaved) is listed with
area 0, as compute adds no paved area for it. A road listed so keeps its
length here, though compute leaves it out of the city's road length.

--tag narrows the rows by OSM tag: --tag highway=residential, or
--tag ref= for the features with no ref. --group-by adds the rows up by the
keys it names, giving each group's %[3]s; tag:<key> groups by an OSM tag's
value (tag:highway, tag:ref). Key rule_tags groups by the tags the
jurisdiction rules and the width inference read, so two features in one
group are classified alike. To see what a rule change moves, save
--group-by city,source,rule_tags,jurisdiction,rule before and after it and
join the two on their first three columns. Groups are sorted by their
keys, and features come city by city, by id, so two runs diff cleanly. Without a terminal, output is tab-separated with no
header.

Features are printed a city at a time, as table rows or --json, so a large
config does not hold them all. --jq reads the whole array, so under --jq
every feature listed is held in memory: narrow it with --city or
--group-by.`, noun, size, sums)
}

// Example is the --help example text of the list subcommand of the group
// named group.
func Example(group string, rt resource.Source) string {
	if rt.Type() == resource.TypeParking {
		return fmt.Sprintf(`  # How each city's lots split by jurisdiction
  pvmt %[1]s list --group-by city,jurisdiction

  # The lots no rule claimed, by kind
  pvmt %[1]s list --rule default --group-by kind

  # Lots tagged as garages, by their parking tag
  pvmt %[1]s list --tag building=parking --group-by tag:parking`, group)
	}
	return fmt.Sprintf(`  # How each city's %[1]s split by jurisdiction
  pvmt %[1]s list --group-by city,jurisdiction

  # Refs no rule claimed, billed to the city
  pvmt %[1]s list --rule default --group-by tag:ref,tag:highway

  # Where widths come from, by class
  pvmt %[1]s list --group-by class,width_source

  # What a rule change moves: save on two commits, join on the first three
  pvmt %[1]s list --group-by city,source,rule_tags,jurisdiction,rule

  # One city's state-maintained %[1]s, as JSON
  pvmt --city berkeley-ca %[1]s list --jurisdiction state \
      --json id,tags,length_m`, group)
}

func runList(ctx context.Context, opts *Options) error {
	t := opts.ResourceType.Type()
	lines := t != resource.TypeParking
	// Rows are not held across cities, which would take every feature of
	// a large config into memory: groups are added up a city at a time, and
	// a table or --json's array is printed a city at a time (under --jq,
	// which reads the whole array, RowStream holds the rows).
	var (
		grouper *featurelist.Grouper
		stream  *cmdutil.RowStream
		matched int
	)
	if len(opts.GroupBy) > 0 {
		grouper = featurelist.NewGrouper(opts.GroupBy)
	} else if opts.Exporter != nil {
		stream = cmdutil.NewRowStream(opts.IO, opts.Exporter)
	}
	err := opts.EachCity(ctx, func(ctx context.Context, city *config.CityConfig, store db.Store) error {
		rows, err := cityRows(ctx, opts, t, city, store)
		matched += len(rows)
		if grouper != nil {
			grouper.Add(rows)
			return err
		}
		featurelist.Sort(rows)
		switch {
		case stream != nil:
			out := make([]featureRow, len(rows))
			for i, r := range rows {
				out[i] = featureRow{r, lines}
			}
			err = errors.Join(err, cmdutil.StreamRows(stream, out))
		case len(rows) > 0:
			err = errors.Join(err, featureTable(opts, rows, lines))
		}
		return err
	})
	if err != nil && matched == 0 {
		return err
	}
	switch {
	case matched == 0 && opts.Exporter == nil:
		fmt.Fprintf(opts.IO.ErrOut, "No %s match.\n", t)
		return err
	case grouper != nil:
		return errors.Join(err, writeGroups(opts, grouper.Groups(), lines))
	case stream != nil:
		return errors.Join(err, stream.Close())
	}
	return err
}

// writeGroups prints groups as JSON or a table.
func writeGroups(opts *Options, groups []featurelist.Group, lines bool) error {
	if opts.Exporter == nil {
		return groupTable(opts, groups, lines)
	}
	out := make([]groupRow, len(groups))
	for i, g := range groups {
		out[i] = groupRow{g, lines}
	}
	return cmdutil.WriteRows(opts.IO, opts.Exporter, out)
}

// cityRows is the rows of city's features of t that pass the filter.
func cityRows(ctx context.Context, opts *Options, t resource.Type, city *config.CityConfig, store db.Store) ([]featurelist.Row, error) {
	loaded, err := cityfeatures.Measured(ctx, store, t)
	if err != nil {
		return nil, err
	}
	if loaded.Stored == 0 {
		return nil, cmdutil.SkipNeedsFirst(opts.IO.ErrOut, fmt.Errorf("no %s stored for %s", t, city.Name),
			fmt.Sprintf("pvmt --city %s %s ingest", city.Slug(), t))
	}
	// What compute leaves out, list leaves out too, and says so as compute
	// does: a filter that matches only the left-out rows otherwise lists
	// nothing without saying why.
	if len(loaded.Features) == 0 {
		warn.Fprint(opts.IO.ErrOut, fmt.Errorf("none of the %d %s features stored for %s is measured, so none is listed", loaded.Stored, t, city.Name))
		return nil, cmdutil.ErrNoResults
	}
	if loaded.LeftOut > 0 {
		warn.Fprint(opts.IO.ErrOut, fmt.Errorf("%s holds roads from two sources; listing its %d %s roads, which compute measures, and leaving out the %d others",
			city.Name, len(loaded.Features), loaded.Source, loaded.LeftOut))
	}
	features, b, err := atWidths(ctx, store, t, city, loaded)
	if err != nil {
		return nil, err
	}
	inside := featurelist.Rows(ctx, city.Slug(), t, features, b)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(inside) == 0 {
		warn.Fprint(opts.IO.ErrOut, fmt.Errorf("none of the %d %s features measured for %s lies inside its boundary, so none is listed", len(features), t, city.Name))
		return nil, cmdutil.ErrNoResults
	}
	var rows []featurelist.Row
	for _, r := range inside {
		if opts.Filter.Match(r) {
			rows = append(rows, r)
		}
	}
	return rows, nil
}

// atWidths is loaded's features (cityfeatures.Measured) at the widths
// compute buffers them to, with the city boundary they are measured
// against, in whose projection the widths are resolved.
func atWidths(ctx context.Context, store db.Store, t resource.Type, city *config.CityConfig, loaded cityfeatures.Loaded) ([]resource.Feature, *geo.Boundary, error) {
	b, err := compute.LoadBoundary(ctx, store, city, nil)
	if err != nil {
		return nil, nil, err
	}
	features, _, err := cityfeatures.Widths(ctx, store, t, loaded.Features, b.Proj)
	return features, b, err
}

// featureRow is a Row for --json; lines says it is a road or sidewalk, with
// a length and width.
type featureRow struct {
	featurelist.Row
	lines bool
}

func (r featureRow) ExportData(fields []string) map[string]any {
	return featureFields.Export(r, fields)
}

func onLines(name string, get func(featureRow) any) cmdutil.Field[featureRow] {
	return cmdutil.Field[featureRow]{Name: name, Get: func(r featureRow) (any, bool) { return get(r), r.lines }}
}

var featureFields = cmdutil.Fields[featureRow]{
	cmdutil.Always("city", func(r featureRow) any { return r.City }),
	cmdutil.Always("id", func(r featureRow) any { return r.ID }),
	cmdutil.Always("source", func(r featureRow) any { return r.Source }),
	cmdutil.OmitZero("class", func(r featureRow) string { return r.Class }),
	cmdutil.OmitZero("kind", func(r featureRow) string { return r.Kind }),
	cmdutil.Always("jurisdiction", func(r featureRow) any { return r.Jurisdiction }),
	cmdutil.Always("rule", func(r featureRow) any { return r.Rule }),
	onLines("oneway", func(r featureRow) any { return r.Oneway }),
	onLines("width_m", func(r featureRow) any { return r.WidthM }),
	onLines("width_source", func(r featureRow) any { return r.WidthSource }),
	onLines("length_m", func(r featureRow) any { return r.LengthM }),
	cmdutil.Always("area", func(r featureRow) any { return r.Area }),
	cmdutil.Always("tags", func(r featureRow) any { return r.Tags }),
}

// groupRow is a Group for --json: its keys, and its sums.
type groupRow struct {
	featurelist.Group
	lines bool
}

func (r groupRow) ExportData(fields []string) map[string]any { return groupFields.Export(r, fields) }

// keyField is the --json field of a group-by key: the key's value, for a
// group grouped on it.
func keyField(key string) cmdutil.Field[groupRow] {
	return cmdutil.Field[groupRow]{Name: key, Get: func(r groupRow) (any, bool) {
		v, ok := r.Value(key)
		if s, isString := v.(string); ok && isString && key == featurelist.KeyRuleTags {
			return json.RawMessage(s), true
		}
		return v, ok
	}}
}

// tagsField is the --json field of the tag:<key> group-by keys: an object
// of each such key's OSM key and the group's value of it, as a feature's
// tags are, for a group grouped on any.
var tagsField = cmdutil.Field[groupRow]{Name: "tags", Get: func(r groupRow) (any, bool) {
	tags := map[string]string{}
	for i, key := range r.Keys {
		if k, ok := featurelist.TagKey(key); ok {
			tags[k], _ = r.Values[i].(string)
		}
	}
	return tags, len(tags) > 0
}}

var groupFields = func() cmdutil.Fields[groupRow] {
	var fs cmdutil.Fields[groupRow]
	for _, k := range featurelist.GroupKeys {
		fs = append(fs, keyField(k))
	}
	fs = append(fs, tagsField)
	return append(fs,
		cmdutil.Always("feature_count", func(r groupRow) any { return r.FeatureCount }),
		cmdutil.Field[groupRow]{Name: "length_m", Get: func(r groupRow) (any, bool) { return r.LengthM, r.lines }},
		cmdutil.Always("area", func(r groupRow) any { return r.Area }),
		cmdutil.Field[groupRow]{Name: "mean_width_m", Get: func(r groupRow) (any, bool) { return r.MeanWidthM(), r.lines && r.LengthM > 0 }},
	)
}()

// jsonFields is every --json field, of a feature or a group.
var jsonFields = func() []string {
	names := featureFields.Names()
	for _, n := range groupFields.Names() {
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	return names
}()

func featureTable(opts *Options, rows []featurelist.Row, lines bool) error {
	sys := opts.UnitSystem()
	tp := iostreams.NewTablePrinter(opts.IO)
	second := "Class"
	if !lines {
		second = "Kind"
	}
	header := []string{"City", "ID", "Source", second, "Jurisdiction", "Rule", "Ref"}
	if lines {
		header = append(header, "Oneway", units.LengthLabel("Width", sys), "Width source", units.LengthLabel("Length", sys))
	}
	tp.AddHeader(append(header, units.AreaLabel(sys))...)
	for _, r := range rows {
		cols := []string{r.City, r.ID, r.Source, r.Class + r.Kind, r.Jurisdiction, r.Rule, r.Tags["ref"]}
		if lines {
			cols = append(cols, yesNo(r.Oneway), units.LengthText(r.WidthM, sys, 2), r.WidthSource, units.LengthText(r.LengthM, sys, 1))
		}
		tp.AddRow(append(cols, units.AreaText(r.Area, sys))...)
	}
	return tp.Render()
}

func groupTable(opts *Options, groups []featurelist.Group, lines bool) error {
	sys := opts.UnitSystem()
	tp := iostreams.NewTablePrinter(opts.IO)
	var header []string
	for _, k := range opts.GroupBy {
		if tag, ok := featurelist.TagKey(k); ok {
			header = append(header, tag)
			continue
		}
		header = append(header, strings.ToUpper(k[:1])+strings.ReplaceAll(k[1:], "_", " "))
	}
	header = append(header, "Features")
	if lines {
		header = append(header, units.LengthLabel("Length", sys), units.LengthLabel("Mean width", sys))
	}
	tp.AddHeader(append(header, units.AreaLabel(sys))...)
	for _, g := range groups {
		var cols []string
		for _, v := range g.Values {
			if b, ok := v.(bool); ok {
				cols = append(cols, yesNo(b))
			} else {
				cols = append(cols, fmt.Sprint(v))
			}
		}
		cols = append(cols, strconv.Itoa(g.FeatureCount))
		if lines {
			cols = append(cols, units.LengthText(g.LengthM, sys, 1), units.LengthText(g.MeanWidthM(), sys, 2))
		}
		tp.AddRow(append(cols, units.AreaText(g.Area, sys))...)
	}
	return tp.Render()
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
