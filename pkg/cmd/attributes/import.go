package attributes

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/featattr"
	"github.com/jcrussell/solvent-streets/internal/featattr/attrimport"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

type ImportOptions struct {
	IO     *iostreams.IOStreams
	City   func() (*config.CityConfig, error)
	CityDB func(context.Context) (db.Store, error)

	Attribute string
	Path      string
	Resource  string
	Source    string
	Observed  string
	DryRun    bool
	// JSON is set by --json: the report is one document instead of text.
	JSON *cmdutil.DocumentExporter
}

// ImportReport is the report of an import, or with dry run of what it
// would store.
type ImportReport struct {
	City         string `json:"city"`
	ResourceType string `json:"resource_type"`
	Attribute    string `json:"attribute"`
	// ValueCount is the values in the file that are stored; MatchedCount of
	// them belong to a feature the city has stored now.
	ValueCount     int `json:"value_count"`
	MatchedCount   int `json:"matched_count"`
	UnmatchedCount int `json:"unmatched_count"`
	// SampleValueCount of the stored values are a sample's: they say how
	// much of the resource they stand for (represented_length_m).
	SampleValueCount int `json:"sample_value_count"`
	// EmptyCount rows had no value, and FilledCount a method other than
	// "read"; neither is stored.
	EmptyCount  int `json:"empty_count"`
	FilledCount int `json:"filled_count"`
	// StoredBeforeCount is the values the city had stored before, all of
	// which an import replaces.
	StoredBeforeCount int `json:"stored_before_count"`
	// Imported is false for a dry run. Changed says whether what is stored
	// differs from what was stored before; omitted for a dry run.
	Imported bool  `json:"imported"`
	Changed  *bool `json:"changed,omitempty"`
}

func NewCmdImport(f *cmdutil.Factory, runF func(context.Context, *ImportOptions) error) *cobra.Command {
	opts := &ImportOptions{
		IO:     f.IOStreams,
		City:   func() (*config.CityConfig, error) { return oneCity(f) },
		CityDB: func(ctx context.Context) (db.Store, error) { return f.CityDB(ctx) },
	}
	cmd := &cobra.Command{
		Use:   "import <attribute> <file.csv>",
		Args:  cobra.ExactArgs(2),
		Short: "Replace one city's stored values of an attribute from a CSV",
		Long: `Load the values of one attribute for one city from a CSV, replacing every
value of that attribute the city has stored. The whole file is checked
before anything is written, and a file that fails stores nothing.

The CSV needs a header row. Columns are found by name, in any order, and
other columns are ignored:

  id          the feature id as ingest stored it (osm:way:6386376); required
  <attribute> the value, in the attribute's unit (width: meters); required
  method      how the row's value was obtained; optional
  confidence  0 to 1; optional
  observed    the date the feature was observed, YYYY-MM-DD; optional
  represented_length_m
              how much street the value stands for, in meters; optional
              (a file may call it represents)

Only measurements are stored. A row with an empty value is a feature that
was not measured, and a row whose method is anything but "read" is a value
someone filled in from other features: both are skipped and counted, because
compute fills unmeasured roads itself, from what is stored now. A file
without a method column is all measurements; a column named "source" is read
as the method when there is no method column.

Without represented_length_m a value stands for its own feature only, which
is right when every feature was measured. When a sample was measured, it is
the weight a value has where the city's mean is taken: a street drawn with
probability proportional to its length stands for the sampling step, the
same for every drawn street, and a street long enough to be taken outright
for its own length, or leave it blank.

--source says what every value came from (the reader and its imagery), and
--observed when the features were in the measured state, for rows without an
observed date of their own.

A value whose id matches no stored feature is stored and reported: ids
change when a city is ingested again, and the next file may match. A file
in which no id matches is refused as the wrong city's.

Importing the same file twice changes nothing. An import that does change
what is stored makes the computes that read the attribute stale.`,
		Example: `  # Load measured road widths
  pvmt --city berkeley-ca attributes import width widths.csv \
      --source "hand survey of 2024" --observed 2024-05-15

  # Check a file without storing it
  pvmt --city berkeley-ca attributes import width widths.csv \
      --source test --observed 2024-05-15 --dry-run`,
		ValidArgsFunction: attributeCompletion,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Attribute, opts.Path = args[0], args[1]
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return runImport(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.Resource, "resource", string(resource.TypeRoads), "Resource the features belong to")
	cmd.Flags().StringVar(&opts.Source, "source", "", "What the values came from, such as the reader and its imagery (required)")
	cmd.Flags().StringVar(&opts.Observed, "observed", "", "Date the features were observed, YYYY-MM-DD, for rows without their own")
	cmd.Flags().BoolVar(&opts.DryRun, "dry-run", false, cmdutil.DryRunStoreUsage)
	cmdutil.AddDocumentJSONFlags(cmd, &opts.JSON, "Emit the report as JSON instead of text")
	cmdutil.MustRegisterFlagCompletion(cmd, "resource", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return resourceNames(), cobra.ShellCompDirectiveNoFileComp
	})
	return cmd
}

func runImport(ctx context.Context, opts *ImportOptions) error {
	ctx = cmdutil.ContextOr(ctx)
	def, err := attributeOf(opts.Resource, opts.Attribute)
	if err != nil {
		return err
	}
	if strings.TrimSpace(opts.Source) == "" {
		return cmdutil.FlagErrorf("--source is required: say what the values came from")
	}
	var observed time.Time
	if opts.Observed != "" {
		if observed, err = time.Parse(attrimport.DateLayout, opts.Observed); err != nil {
			return cmdutil.FlagErrorf("--observed %q is not a date like 2024-05-15", opts.Observed)
		}
	}
	city, err := opts.City()
	if err != nil {
		return err
	}
	store, err := opts.CityDB(ctx)
	if err != nil {
		return err
	}
	doc, err := importFile(ctx, store, city, def, opts.Path, opts.Source, observed, opts.DryRun)
	if err != nil {
		return err
	}
	return reportImport(opts, city, doc)
}

// importFile stores the values of the CSV at path as def's values of city,
// replacing those it had, and returns the report; with dryRun it stores
// nothing and reports what it would. source says what the values came from
// and observed when the features were seen, for rows without a date of their
// own. A file none of whose ids is a feature the city has stored is refused
// as another city's.
func importFile(ctx context.Context, store db.Store, city *config.CityConfig, def featattr.Def, path, source string, observed time.Time, dryRun bool) (ImportReport, error) {
	file, err := os.Open(path)
	if err != nil {
		return ImportReport{}, fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = file.Close() }()
	values, err := attrimport.Parse(file, def, source, observed)
	if errors.Is(err, attrimport.ErrNoObservedDate) {
		return ImportReport{}, cmdutil.FlagErrorf("--observed is required: %s has no observed column", path)
	}
	if err != nil {
		return ImportReport{}, fmt.Errorf("%s: %w", path, err)
	}
	doc := ImportReport{City: city.Slug(), ResourceType: def.Resource.PublicName(), Attribute: def.Key,
		ValueCount: len(values.Rows), SampleValueCount: attrimport.SampleValueCount(values.Rows), EmptyCount: values.Empty, FilledCount: values.Filled}
	if doc.MatchedCount, err = attrimport.Matched(ctx, store, def.Resource, values.Rows); err != nil {
		return doc, err
	}
	doc.UnmatchedCount = doc.ValueCount - doc.MatchedCount
	before, err := store.ListFeatureAttributes(ctx, def.Resource, def.Key)
	if err != nil {
		return doc, fmt.Errorf("list stored %s values: %w", def.Key, err)
	}
	doc.StoredBeforeCount = len(before)
	if doc.MatchedCount == 0 {
		return doc, cmdutil.NeedsFirst(
			fmt.Errorf("none of the %d ids in %s is a %s feature stored for %s", doc.ValueCount, path, def.Resource, city.Name),
			fmt.Sprintf("pvmt --city %s %s ingest", city.Slug(), def.Resource))
	}
	if !dryRun {
		changed, err := attrimport.Replace(ctx, store, def, values.Rows)
		if err != nil {
			return doc, err
		}
		doc.Imported, doc.Changed = true, &changed
	}
	return doc, nil
}

// reportImport prints doc as JSON or text, warns about ids that match no
// stored feature and, when the import changed what is stored, says which
// command uses it.
func reportImport(opts *ImportOptions, city *config.CityConfig, doc ImportReport) error {
	if doc.UnmatchedCount > 0 {
		cmdutil.Warnf(opts.IO, "%d of the %d ids match no %s feature stored for %s; their values are stored and unused",
			doc.UnmatchedCount, doc.ValueCount, doc.ResourceType, city.Name)
	}
	if doc.Changed != nil && *doc.Changed {
		fmt.Fprintf(opts.IO.ErrOut, "Run 'pvmt --city %s all compute' to compute with them.\n", city.Slug())
	}
	if opts.JSON != nil {
		return opts.JSON.Write(opts.IO, doc)
	}
	verb := "Stored"
	switch {
	case !doc.Imported:
		verb = "Would store"
	case !*doc.Changed:
		verb = "Already stored"
	}
	represents := ""
	if doc.SampleValueCount > 0 {
		represents = fmt.Sprintf("; %d are a sample's", doc.SampleValueCount)
	}
	fmt.Fprintf(opts.IO.Out, "%s %d %s %s values for %s (%d match a stored feature%s).\n",
		verb, doc.ValueCount, doc.ResourceType, doc.Attribute, city.Name, doc.MatchedCount, represents)
	if doc.StoredBeforeCount > 0 && (doc.Changed == nil || *doc.Changed) {
		verb := "Replaced"
		if !doc.Imported {
			verb = "Would replace"
		}
		fmt.Fprintf(opts.IO.Out, "%s the %d values stored before.\n", verb, doc.StoredBeforeCount)
	}
	if doc.EmptyCount > 0 || doc.FilledCount > 0 {
		fmt.Fprintf(opts.IO.Out, "Skipped %d rows with no value and %d that are not measurements.\n", doc.EmptyCount, doc.FilledCount)
	}
	return nil
}
