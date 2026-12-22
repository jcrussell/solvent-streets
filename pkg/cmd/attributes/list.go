package attributes

import (
	"context"
	"fmt"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/featattr"
	"github.com/jcrussell/solvent-streets/internal/featattr/attrimport"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

type ListOptions struct {
	IO *iostreams.IOStreams
	cmdutil.CityScope
	Exporter cmdutil.Exporter

	rows *[]listRow // the --json accumulator; nil for text
}

// listRow is one stored attribute of one city.
type listRow struct {
	City         string `json:"city"`
	ResourceType string `json:"resource_type"`
	Attribute    string `json:"attribute"`
	// ValueCount is the values stored; MatchedCount of them belong to a
	// feature the city has stored now.
	ValueCount   int `json:"value_count"`
	MatchedCount int `json:"matched_count"`
	// SampleValueCount of the values are a sample's: they say how much of
	// the resource they stand for (represented_length_m), which a census's
	// do not.
	SampleValueCount int `json:"sample_value_count"`
	// ObservedFromDate and ObservedToDate span the values' observation
	// dates, as meta.json's widths.readings do; ImportedAt is the newest
	// import.
	ObservedFromDate string `json:"observed_from_date"`
	ObservedToDate   string `json:"observed_to_date"`
	ImportedAt       string `json:"imported_at"`
}

var _ cmdutil.RowExporter = listRow{}

func (r listRow) ExportData(fields []string) map[string]any {
	return listFields.Export(r, fields)
}

var listFields = cmdutil.Fields[listRow]{
	cmdutil.Always("city", func(r listRow) any { return r.City }),
	cmdutil.Always("resource_type", func(r listRow) any { return r.ResourceType }),
	cmdutil.Always("attribute", func(r listRow) any { return r.Attribute }),
	cmdutil.Always("value_count", func(r listRow) any { return r.ValueCount }),
	cmdutil.Always("matched_count", func(r listRow) any { return r.MatchedCount }),
	cmdutil.Always("sample_value_count", func(r listRow) any { return r.SampleValueCount }),
	cmdutil.Always("observed_from_date", func(r listRow) any { return r.ObservedFromDate }),
	cmdutil.Always("observed_to_date", func(r listRow) any { return r.ObservedToDate }),
	cmdutil.Always("imported_at", func(r listRow) any { return r.ImportedAt }),
}

func NewCmdList(f *cmdutil.Factory, runF func(context.Context, *ListOptions) error) *cobra.Command {
	opts := &ListOptions{IO: f.IOStreams}
	cmd := &cobra.Command{
		Use:   "list",
		Args:  cobra.NoArgs,
		Short: "List the attributes each city has stored",
		Long: `List, for every configured city or the one --city names, each attribute it
has values of: how many values, how many of them belong to a feature the
city has stored now, how many say how much of the resource they stand for
(a sample's values do), when the features were observed and when the values
were last imported. A value whose feature is gone (the city was ingested
again and the id changed) stays stored and is not used.`,
		Example: `  pvmt attributes list

  # One city's, as JSON
  pvmt --city berkeley-ca attributes list \
      --json attribute,value_count,matched_count`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmdutil.ForEachCityRows(cmd.Context(), f, opts.IO, opts.Exporter, func(ctx context.Context, cf *cmdutil.Factory, rows *[]listRow) error {
				cityOpts := *opts
				cityOpts.CityScope, cityOpts.rows = cf.ReadCityScope(), rows
				if runF != nil {
					return runF(ctx, &cityOpts)
				}
				return runList(ctx, &cityOpts)
			})
		},
	}
	cmdutil.AddJSONFlags(cmd, &opts.Exporter, listFields.Names())
	return cmd
}

func runList(ctx context.Context, opts *ListOptions) error {
	ctx = cmdutil.ContextOr(ctx)
	city, err := opts.CurrentCity()
	if err != nil {
		return err
	}
	store, err := opts.CityDB(ctx)
	if err != nil {
		return err
	}
	rows, err := cityRows(ctx, store, city.Slug())
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return cmdutil.SkipNeedsFirst(opts.IO.ErrOut, fmt.Errorf("no attributes stored for %s", city.Name),
			fmt.Sprintf("pvmt --city %s attributes import", city.Slug()))
	}
	if opts.rows != nil {
		*opts.rows = append(*opts.rows, rows...)
		return nil
	}
	for _, r := range rows {
		observed := r.ObservedFromDate
		if r.ObservedToDate != r.ObservedFromDate {
			observed += " to " + r.ObservedToDate
		}
		fmt.Fprintf(opts.IO.Out, "%s  %s %s  %d values, %d on stored features, %d of a sample  observed %s  imported %s\n",
			r.City, r.ResourceType, r.Attribute, r.ValueCount, r.MatchedCount, r.SampleValueCount, observed, r.ImportedAt)
	}
	return nil
}

// cityRows is one row for each attribute the city has values of.
func cityRows(ctx context.Context, store db.Store, slug string) ([]listRow, error) {
	var rows []listRow
	for _, rt := range featattr.Resources() {
		var stored map[string]struct{} // the resource's feature ids, loaded when an attribute has values
		for _, key := range featattr.Keys(rt) {
			values, err := store.ListFeatureAttributes(ctx, rt, key)
			if err != nil {
				return nil, err
			}
			if len(values) == 0 {
				continue
			}
			if stored == nil {
				features, err := store.ListFeatures(ctx, rt)
				if err != nil {
					return nil, fmt.Errorf("list %s features: %w", rt, err)
				}
				stored = make(map[string]struct{}, len(features))
				for _, f := range features {
					stored[f.ID] = struct{}{}
				}
			}
			rows = append(rows, summarize(slug, rt.PublicName(), key, values, stored))
		}
	}
	return rows, nil
}

// summarize is the row for one attribute's stored values.
func summarize(city, resourceType, key string, values []db.FeatureAttribute, stored map[string]struct{}) listRow {
	row := listRow{City: city, ResourceType: resourceType, Attribute: key, ValueCount: len(values), SampleValueCount: attrimport.SampleValueCount(values)}
	first, last, imported := values[0].ObservedAt, values[0].ObservedAt, values[0].ImportedAt
	for _, v := range values {
		if _, ok := stored[v.FeatureID]; ok {
			row.MatchedCount++
		}
		if v.ObservedAt.Before(first) {
			first = v.ObservedAt
		}
		if v.ObservedAt.After(last) {
			last = v.ObservedAt
		}
		if v.ImportedAt.After(imported) {
			imported = v.ImportedAt
		}
	}
	row.ObservedFromDate, row.ObservedToDate = first.UTC().Format(attrimport.DateLayout), last.UTC().Format(attrimport.DateLayout)
	row.ImportedAt = iostreams.Timestamp(imported)
	return row
}
