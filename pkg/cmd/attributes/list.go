package attributes

import (
	"context"
	"fmt"
	"time"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/featattr"
	"github.com/jcrussell/solvent-streets/internal/featattr/attrimport"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

type ListOptions struct {
	IO          *iostreams.IOStreams
	CurrentCity func() (*config.CityConfig, error)
	CityDB      func() (db.Store, error)
	Exporter    cmdutil.Exporter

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
	// RepresentsCount of the values say how much of the resource they stand
	// for: a sample's do, a census's do not.
	RepresentsCount int `json:"represents_count"`
	// FirstObservedDate and LastObservedDate span the values' observation
	// dates; ImportedAt is the newest import.
	FirstObservedDate string `json:"first_observed_date"`
	LastObservedDate  string `json:"last_observed_date"`
	ImportedAt        string `json:"imported_at"`
}

var _ cmdutil.RowExporter = listRow{}

var listFields = []string{"city", "resource_type", "attribute", "value_count", "matched_count", "represents_count", "first_observed_date", "last_observed_date", "imported_at"}

func (r listRow) ExportData(fields []string) map[string]any {
	all := map[string]any{
		"city": r.City, "resource_type": r.ResourceType, "attribute": r.Attribute,
		"value_count": r.ValueCount, "matched_count": r.MatchedCount, "represents_count": r.RepresentsCount,
		"first_observed_date": r.FirstObservedDate, "last_observed_date": r.LastObservedDate, "imported_at": r.ImportedAt,
	}
	out := make(map[string]any, len(fields))
	for _, f := range fields {
		if v, ok := all[f]; ok {
			out[f] = v
		}
	}
	return out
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
  pvmt --city berkeley-ca attributes list --json attribute,value_count,matched_count`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmdutil.ForEachCityRows(cmd.Context(), f, opts.IO, opts.Exporter, func(ctx context.Context, cf *cmdutil.Factory, rows *[]listRow) error {
				cityOpts := *opts
				cityOpts.CurrentCity, cityOpts.CityDB, cityOpts.rows = cf.CurrentCity, cf.CityDB, rows
				if runF != nil {
					return runF(ctx, &cityOpts)
				}
				return runList(ctx, &cityOpts)
			})
		},
	}
	cmdutil.AddJSONFlags(cmd, &opts.Exporter, listFields)
	return cmd
}

func runList(ctx context.Context, opts *ListOptions) error {
	ctx = cmdutil.ContextOr(ctx)
	city, err := opts.CurrentCity()
	if err != nil {
		return err
	}
	store, err := opts.CityDB()
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	rows, err := cityRows(ctx, store, city.Slug())
	if err != nil {
		return err
	}
	if opts.rows != nil {
		*opts.rows = append(*opts.rows, rows...)
		return nil
	}
	if len(rows) == 0 {
		fmt.Fprintf(opts.IO.ErrOut, "%s has no attributes stored.\n", city.Name)
		return nil
	}
	for _, r := range rows {
		observed := r.FirstObservedDate
		if r.LastObservedDate != r.FirstObservedDate {
			observed += " to " + r.LastObservedDate
		}
		fmt.Fprintf(opts.IO.Out, "%s  %s %s  %d values, %d on stored features, %d with represents  observed %s  imported %s\n",
			r.City, r.ResourceType, r.Attribute, r.ValueCount, r.MatchedCount, r.RepresentsCount, observed, r.ImportedAt)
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
	row := listRow{City: city, ResourceType: resourceType, Attribute: key, ValueCount: len(values), RepresentsCount: attrimport.RepresentsCount(values)}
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
	row.FirstObservedDate, row.LastObservedDate = first.UTC().Format(attrimport.DateLayout), last.UTC().Format(attrimport.DateLayout)
	row.ImportedAt = imported.UTC().Format(time.RFC3339)
	return row
}
