package cities

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

type Options struct {
	IO         *iostreams.IOStreams
	RootDB     func(context.Context) (db.RootStorer, error)
	UnitSystem func() units.System
	Exporter   cmdutil.Exporter
}

type cityRow struct {
	Slug          string         `json:"slug"`
	Name          string         `json:"name"`
	FeatureCounts map[string]int `json:"feature_counts"`
	// TotalPaved is the paved footprint. ExportData, the only encoder of a
	// row, omits it for a city with nothing computed (no LastComputeAt)
	// rather than reporting 0; a computed 0 is still emitted.
	TotalPaved    float64 `json:"total_paved"`
	LastIngestAt  string  `json:"last_ingest_at,omitempty"`
	LastComputeAt string  `json:"last_compute_at,omitempty"`
}

var _ cmdutil.RowExporter = cityRow{}

func (r cityRow) ExportData(fields []string) map[string]any {
	return citiesFields.Export(r, fields)
}

var citiesFields = cmdutil.Fields[cityRow]{
	cmdutil.Always("slug", func(r cityRow) any { return r.Slug }),
	cmdutil.Always("name", func(r cityRow) any { return r.Name }),
	cmdutil.Always("feature_counts", func(r cityRow) any { return r.FeatureCounts }),
	{Name: "total_paved", Get: func(r cityRow) (any, bool) { return r.TotalPaved, r.LastComputeAt != "" }},
	cmdutil.OmitZero("last_ingest_at", func(r cityRow) string { return r.LastIngestAt }),
	cmdutil.OmitZero("last_compute_at", func(r cityRow) string { return r.LastComputeAt }),
}

func NewCmdCities(f *cmdutil.Factory, runF func(context.Context, *Options) error) *cobra.Command {
	opts := &Options{
		IO: f.IOStreams,
		RootDB: func(ctx context.Context) (db.RootStorer, error) {
			return f.RootDB(ctx)
		},
		UnitSystem: f.UnitSystem,
	}

	cmd := &cobra.Command{
		Use:   "cities",
		Args:  cobra.NoArgs,
		Short: "List cities in the database",
		Long: `List every city stored in the shared pvmt database, with
its ingested feature count per resource (everything the bounding-box fetch
returned, before the boundary clip). The paved area and the compute time are
those of the city's newest snapshot; 'pvmt status' reports the latest compute.
With no cities stored it exits 3 and
names 'pvmt all ingest'; with --json it writes [] and exits 0.`,
		Example: `  # Table of cities with per-resource feature counts
  pvmt cities

  # Same data as JSON
  pvmt cities --json slug,name,feature_counts,total_paved`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return runCities(cmd.Context(), opts)
		},
	}

	cmdutil.AddJSONFlags(cmd, &opts.Exporter, citiesFields.Names())

	return cmd
}

func runCities(ctx context.Context, opts *Options) error {
	ios := opts.IO

	root, err := opts.RootDB(ctx)
	if err != nil {
		return err
	}

	list, err := root.ListCities(ctx)
	if err != nil {
		return fmt.Errorf("list cities: %w", err)
	}

	rows := make([]cityRow, 0, len(list))
	for _, c := range list {
		rows = append(rows, buildCityRow(ctx, root.ForCity(c.ID), c, ios))
	}

	if opts.Exporter != nil {
		return cmdutil.WriteRows(ios, opts.Exporter, rows)
	}

	if len(rows) == 0 {
		// Nothing to list until something is ingested: exit 3 with the step
		// to run, on stderr, so `pvmt cities | wc -l` is 0.
		return cmdutil.NeedsFirst(errors.New("no cities in the database"), "pvmt all ingest")
	}

	sys := opts.UnitSystem()
	tp := iostreams.NewTablePrinter(ios)
	tp.AddHeader("Slug", "Name", "Roads", "Parking", "Sidewalks", units.AreaLargeLabel(sys), "Last Ingest", "Snapshot Computed")
	for _, r := range rows {
		tp.AddRow(
			r.Slug,
			r.Name,
			strconv.Itoa(r.FeatureCounts[string(resource.TypeRoads)]),
			strconv.Itoa(r.FeatureCounts[string(resource.TypeParking)]),
			strconv.Itoa(r.FeatureCounts[string(resource.TypeSidewalks)]),
			fmt.Sprintf("%.1f", units.AreaLargeValue(r.TotalPaved, sys)),
			iostreams.FormatTimestamp(r.LastIngestAt, ios.IsTTY()),
			iostreams.FormatTimestamp(r.LastComputeAt, ios.IsTTY()),
		)
	}
	return tp.Render()
}

func buildCityRow(ctx context.Context, store db.Store, c db.City, ios *iostreams.IOStreams) cityRow {
	row := cityRow{
		Slug:          c.Slug,
		Name:          c.Name,
		FeatureCounts: make(map[string]int, len(resource.All)),
	}
	var latestIngest, latestCompute time.Time
	for _, rt := range resource.All {
		t := rt.Type()
		info, err := store.Stats(ctx, t)
		if err != nil {
			cmdutil.Warnf(ios, "%s/%s: %v", c.Slug, t, err)
			continue
		}
		row.FeatureCounts[string(t)] = info.FeatureCount
		if info.LastIngestAt != nil && info.LastIngestAt.After(latestIngest) {
			latestIngest = *info.LastIngestAt
		}
	}
	if totals, err := results.LoadTotals(ctx, store, resource.AllTypes(resource.ScopeAll)); err != nil {
		cmdutil.Warnf(ios, "%s: compute results: %v", c.Slug, err)
	} else {
		for _, tot := range totals {
			if tot.ComputedAt.After(latestCompute) {
				latestCompute = tot.ComputedAt
			}
		}
	}
	// The figure meta.json publishes as total_paved (results.PavedArea).
	if area, _, err := results.PavedArea(ctx, store, resource.ScopeAll); err != nil {
		cmdutil.Warnf(ios, "%s: paved area: %v", c.Slug, err)
	} else {
		row.TotalPaved = area
	}
	if !latestIngest.IsZero() {
		row.LastIngestAt = iostreams.Timestamp(latestIngest)
	}
	if !latestCompute.IsZero() {
		row.LastComputeAt = iostreams.Timestamp(latestCompute)
	}
	return row
}
