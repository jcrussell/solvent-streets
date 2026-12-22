package widths

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/jcrussell/solvent-streets/internal/fsutil"
	"github.com/jcrussell/solvent-streets/internal/httpio"
	"github.com/jcrussell/solvent-streets/internal/stats"
	"github.com/jcrussell/solvent-streets/internal/streetwidth"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

type PolygonsOptions struct {
	IO *iostreams.IOStreams
	// HttpClient is the client the layer is asked with.
	HttpClient func() (*http.Client, error)

	Samples string
	Layer   string
	Where   string
	Cell    float64
	Out     string
}

func NewCmdPolygons(f *cmdutil.Factory, runF func(context.Context, *PolygonsOptions) error) *cobra.Command {
	opts := &PolygonsOptions{IO: f.IOStreams, HttpClient: f.HttpClient}
	cmd := &cobra.Command{
		Use:    "polygons",
		Args:   cobra.NoArgs,
		Hidden: true,
		Short:  "Measure points against a city's published pavement polygons",
		Long: `Measure each point of a samples file against a city's published pavement
polygons: an ArcGIS layer of roadbed or edge-of-pavement polygons. For every
point it writes the two curbs the polygons give along the point's ruler, in
ruler meters as the reader's readings have them, the width, and a flag
where the measure is doubtful (the pavement runs past the ruler's reach, or
there is none under the point).

The result owes nothing to imagery. Joined to the reader's reading of the
same points it says how far the reader is from the city's own survey, and
given with the points file to 'pvmt widths fit --polygons' it teaches a
forest.

--samples is the points file of a city in a run's work directory
(along.csv, or all.csv for a city read in full).`,
		Example: `  pvmt widths polygons --samples work/austin-tx/along.csv \
      --layer https://example.gov/arcgis/Pavement/FeatureServer/0/query \
      --where "TYPE = 'ROAD'" --out polygons-austin-tx.csv`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := opts.Validate(); err != nil {
				return err
			}
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return runPolygons(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.Samples, "samples", "", "Points CSV of a city (required)")
	cmd.Flags().StringVar(&opts.Layer, "layer", "", "The polygon layer's ArcGIS query address, ending in /query (required)")
	cmd.Flags().StringVar(&opts.Where, "where", "", "The layer's where clause for pavement (default: every row)")
	cmd.Flags().Float64Var(&opts.Cell, "cell", 0.01, "Size of the cells the layer is fetched in, degrees")
	cmd.Flags().StringVar(&opts.Out, "out", "", "CSV to write (required)")
	return cmd
}

// minCell and maxCell bound --cell. The layer is fetched one cell at a time
// and the count goes as 1/cell², so a tiny cell is millions of requests; the
// floor is a hundredth of the default. A cell over a degree asks one request
// for more than any layer returns in one answer.
const (
	minCell = 0.0001
	maxCell = 1.0
)

// Validate checks the flags.
func (o *PolygonsOptions) Validate() error {
	if o.Samples == "" || o.Layer == "" || o.Out == "" {
		return cmdutil.FlagErrorf("--samples, --layer and --out are required")
	}
	if !stats.IsFinite(o.Cell) || o.Cell < minCell || o.Cell > maxCell {
		return cmdutil.FlagErrorf("--cell must be from %g to %g degrees, got %v", minCell, maxCell, o.Cell)
	}
	return nil
}

func runPolygons(ctx context.Context, opts *PolygonsOptions) error {
	ctx = cmdutil.ContextOr(ctx)
	samples, err := streetwidth.LoadSamples(opts.Samples)
	if err != nil {
		return fmt.Errorf("%s: %w", opts.Samples, err)
	}
	// The layer is an address someone typed: it is held to the rule every
	// configured source is, a public https or http address.
	if !httpio.AllowPrivateFromContext(ctx) {
		if err := httpio.ValidatePublicHTTPURL(ctx, opts.Layer); err != nil {
			return fmt.Errorf("--layer: %w", err)
		}
	}
	client, err := opts.HttpClient()
	if err != nil {
		return err
	}
	truths, err := streetwidth.MeasurePolygons(ctx, client, opts.Layer, opts.Where, opts.Cell, samples, func(done, cells int) {
		if done%25 == 0 || done == cells {
			fmt.Fprintf(opts.IO.ErrOut, "%d of %d cells\n", done, cells)
		}
	})
	if err != nil {
		return err
	}
	var counts map[string]int
	err = fsutil.WriteFileFunc(opts.Out, outputPerm, func(w io.Writer) error {
		counts, err = streetwidth.WritePolygonCurbs(w, samples, truths)
		return err
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(opts.IO.Out, "Measured %d of %d points (%d past the reach, %d off the pavement).\n",
		len(samples)-counts[streetwidth.TruthNoPavement], len(samples),
		counts[streetwidth.TruthReachesEnd], counts[streetwidth.TruthNoPavement])
	return nil
}
