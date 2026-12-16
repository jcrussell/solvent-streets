package services

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/services"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

// The keys `services list --group-by` takes.
const (
	keyCity   = "city"
	keySource = "source"
)

var facilityGroupKeys = []string{keyCity, keySource}

// The values of a facility's source.
var facilitySources = []string{"osm", "config"}

type ListOptions struct {
	IO       *iostreams.IOStreams
	Service  string
	Source   string
	GroupBy  []string
	Exporter cmdutil.Exporter
	// EachCity runs fn over the cities the command covers, each with the
	// facilities compute routes from.
	EachCity func(ctx context.Context, service string, fn func(city *config.CityConfig, fs []services.Facility)) error
}

// NewCmdList builds `services list`. service points at the group's
// --service flag.
func NewCmdList(f *cmdutil.Factory, service *string, runF func(context.Context, *ListOptions) error) *cobra.Command {
	opts := &ListOptions{IO: f.IOStreams, EachCity: eachCityFacilities(f)}
	var groupBy string
	cmd := &cobra.Command{
		Use:   "list",
		Args:  cobra.NoArgs,
		Short: "List the facilities compute routes from",
		Long: `List a service's facilities in every configured city, or the one --city
names: the stations compute routes from, both the ones ingested from
OpenStreetMap (source osm) and the hand-placed [[cities.facilities]]
entries (source config), with each one's id, name and position. It reads
the stored facilities and writes nothing.

--group-by city, source or both counts the facilities instead.`,
		Example: `  # Every fire station compute routes from
  pvmt services list

  # Each city's stations, by where they come from
  pvmt services list --group-by city,source

  # The hand-placed ones, as JSON
  pvmt services list --source config --json city,name,lon,lat`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.Source != "" && !slices.Contains(facilitySources, opts.Source) {
				return cmdutil.UnknownValueErrorf("--source", opts.Source, facilitySources)
			}
			keys, err := parseFacilityGroupBy(groupBy)
			if err != nil {
				return err
			}
			opts.GroupBy = keys
			opts.Service = cmp.Or(*service, services.DefaultService)
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return runList(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.Source, "source", "", "Only facilities from this source ("+strings.Join(facilitySources, ", ")+")")
	cmd.Flags().StringVar(&groupBy, "group-by", "", "Count the facilities by these comma-separated keys ("+strings.Join(facilityGroupKeys, ", ")+")")
	cmdutil.AddJSONFlags(cmd, &opts.Exporter, facilityFields.Names())
	return cmd
}

// parseFacilityGroupBy splits --group-by, dropping blanks and repeats.
func parseFacilityGroupBy(s string) ([]string, error) {
	var keys []string
	for k := range strings.SplitSeq(s, ",") {
		k = strings.TrimSpace(k)
		switch {
		case k == "" || slices.Contains(keys, k):
		case !slices.Contains(facilityGroupKeys, k):
			return nil, cmdutil.UnknownValueErrorf("--group-by key", k, facilityGroupKeys)
		default:
			keys = append(keys, k)
		}
	}
	return keys, nil
}

// eachCityFacilities is ListOptions.EachCity over f's cities, read through
// the store that writes nothing (Factory.ReadCityDB).
func eachCityFacilities(f *cmdutil.Factory) func(context.Context, string, func(*config.CityConfig, []services.Facility)) error {
	return func(ctx context.Context, service string, fn func(*config.CityConfig, []services.Facility)) error {
		spec, err := lookupService(service)
		if err != nil {
			return err
		}
		return cmdutil.ForEachCity(ctx, f, func(ctx context.Context, cf *cmdutil.Factory, city *config.CityConfig) error {
			store, err := cf.ReadCityDB()
			if err != nil {
				return err
			}
			fs, err := loadFacilities(ctx, store, city, spec)
			if err != nil {
				return err
			}
			if len(fs) == 0 {
				// As compute says it: a skip in a run over cities, exit 3
				// alone.
				return cmdutil.SkipNeedsFirst(f.IOStreams.ErrOut,
					fmt.Errorf("no %s facilities stored for %s (or add [[cities.facilities]])", spec.Name, city.Name),
					"pvmt --city "+city.Slug()+" services ingest")
			}
			fn(city, fs)
			return nil
		})
	}
}

// facilityRow is one facility in `services list`, or with Count set, a
// group of them.
type facilityRow struct {
	City, Service, ID, Name, Source string
	Lon, Lat                        float64
	// Keys are the --group-by keys of a group row; nil for a facility.
	Keys  []string
	Count int
}

func (r facilityRow) grouped(key string) bool { return slices.Contains(r.Keys, key) }

func (r facilityRow) ExportData(fields []string) map[string]any {
	return facilityFields.Export(r, fields)
}

// facilityField is a field a facility row has, and a group row only when
// grouped on key ("" for none).
func facilityField(name, key string, get func(facilityRow) any) cmdutil.Field[facilityRow] {
	return cmdutil.Field[facilityRow]{Name: name, Get: func(r facilityRow) (any, bool) {
		return get(r), r.Keys == nil || (key != "" && r.grouped(key))
	}}
}

var facilityFields = cmdutil.Fields[facilityRow]{
	facilityField("city", keyCity, func(r facilityRow) any { return r.City }),
	cmdutil.Always("service", func(r facilityRow) any { return r.Service }),
	facilityField("id", "", func(r facilityRow) any { return r.ID }),
	facilityField("name", "", func(r facilityRow) any { return r.Name }),
	facilityField("source", keySource, func(r facilityRow) any { return r.Source }),
	facilityField("lon", "", func(r facilityRow) any { return r.Lon }),
	facilityField("lat", "", func(r facilityRow) any { return r.Lat }),
	{Name: "facility_count", Get: func(r facilityRow) (any, bool) { return r.Count, r.Keys != nil }},
}

func runList(ctx context.Context, opts *ListOptions) error {
	var rows []facilityRow
	err := opts.EachCity(ctx, opts.Service, func(city *config.CityConfig, fs []services.Facility) {
		for _, fac := range fs {
			if opts.Source == "" || fac.Source == opts.Source {
				rows = append(rows, facilityRow{City: city.Slug(), Service: opts.Service, ID: fac.ID,
					Name: fac.Name, Source: fac.Source, Lon: fac.Lon, Lat: fac.Lat})
			}
		}
	})
	if err != nil && len(rows) == 0 {
		return err
	}
	if len(opts.GroupBy) > 0 {
		rows = groupFacilities(rows, opts.GroupBy)
	} else {
		slices.SortFunc(rows, func(a, b facilityRow) int {
			return cmp.Or(cmp.Compare(a.City, b.City), cmp.Compare(a.ID, b.ID))
		})
	}
	if werr := writeFacilities(opts, rows); werr != nil {
		return errors.Join(err, werr)
	}
	return err
}

// groupFacilities counts rows by keys, ordered by the keys' values.
func groupFacilities(rows []facilityRow, keys []string) []facilityRow {
	groups := map[[2]string]*facilityRow{}
	for _, r := range rows {
		var id [2]string
		g := facilityRow{Service: r.Service, Keys: keys}
		for _, k := range keys {
			switch k {
			case keyCity:
				id[0], g.City = r.City, r.City
			case keySource:
				id[1], g.Source = r.Source, r.Source
			}
		}
		if groups[id] == nil {
			groups[id] = &g
		}
		groups[id].Count++
	}
	out := make([]facilityRow, 0, len(groups))
	for _, id := range slices.SortedFunc(maps.Keys(groups), func(a, b [2]string) int {
		for _, k := range keys {
			i := slices.Index(facilityGroupKeys, k)
			if c := cmp.Compare(a[i], b[i]); c != 0 {
				return c
			}
		}
		return 0
	}) {
		out = append(out, *groups[id])
	}
	return out
}

func writeFacilities(opts *ListOptions, rows []facilityRow) error {
	if opts.Exporter != nil {
		return cmdutil.WriteRows(opts.IO, opts.Exporter, rows)
	}
	if len(rows) == 0 {
		// Every city had facilities, so the filter left none.
		fmt.Fprintf(opts.IO.ErrOut, "No %s facilities match.\n", opts.Service)
		return nil
	}
	tp := iostreams.NewTablePrinter(opts.IO)
	if len(opts.GroupBy) > 0 {
		var header []string
		for _, k := range opts.GroupBy {
			header = append(header, strings.ToUpper(k[:1])+k[1:])
		}
		tp.AddHeader(append(header, "Facilities")...)
		for _, r := range rows {
			var cols []string
			for _, k := range opts.GroupBy {
				cols = append(cols, map[string]string{keyCity: r.City, keySource: r.Source}[k])
			}
			tp.AddRow(append(cols, strconv.Itoa(r.Count))...)
		}
		return tp.Render()
	}
	tp.AddHeader("City", "Service", "ID", "Name", "Source", "Lon", "Lat")
	for _, r := range rows {
		tp.AddRow(r.City, r.Service, r.ID, r.Name, r.Source,
			strconv.FormatFloat(r.Lon, 'f', 6, 64), strconv.FormatFloat(r.Lat, 'f', 6, 64))
	}
	return tp.Render()
}
