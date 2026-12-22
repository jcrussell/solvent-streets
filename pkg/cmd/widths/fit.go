package widths

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/stats"
	"github.com/jcrussell/solvent-streets/internal/streetwidth"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

type FitOptions struct {
	IO *iostreams.IOStreams

	Labels    string
	Out       string
	Seed      uint64
	Sets      []string
	Polygons  []string
	Caps      []string
	Weights   []string
	Holdouts  []string
	Folds     string
	Streets   string
	ConfFloor float64
	MaxTrees  int
}

func NewCmdFit(f *cmdutil.Factory, runF func(context.Context, *FitOptions) error) *cobra.Command {
	opts := &FitOptions{IO: f.IOStreams}
	cmd := &cobra.Command{
		Use:    "fit",
		Args:   cobra.NoArgs,
		Hidden: true,
		Short:  "Fit a reader's forest on marked curbs",
		Long: `Fit the forest the reader scores a crop's columns with. This is a
maintainer's command: 'pvmt widths measure' reads with the forest built
into pvmt, and needs no fitting.

Each --set names a set of marked crops and the grid directory of its crops
('pvmt widths measure --keep-grids'). A set's curbs are where a measurer
put them, its rows of --labels, a CSV with columns run_id, crop, left_m and
right_m; or, for a set --polygons names, where a city's pavement polygons
put them: the file 'pvmt widths polygons' wrote, of the points file it
measured. Of a polygon set only the crops the polygons measured cleanly are
taken, less those whose width is under 2 m, or over 2.5 lanes of 3.5 m
(14 m at least) where the street's lanes are tagged and over 25 m where
they are not: a junction, a lot or a plaza. For every marked crop the fit
has a row per column near a curb: the features the reader scores the column
by, and whether the column is inside the marked curb.

Without --folds, one forest is fitted and written to --out, with the
confidence floor --conf-floor names.

With --folds, --out is a directory, and --folds names a CSV with columns
set, fold and floor. For each fold a forest is fitted without that fold's sets
and reads their marked crops, so every set is read by a forest that never
saw it; the report holds those readings against the marks. The confidence
floor is the confidence the least sure fifth of the readings fall below,
over the sets whose floor column is 1, and it is written into the final
forest, fitted on every set, and into each fold's, which can then read a
city of its fold as one that never saw it ('measure --model'). The report
has figures by street for the polygon sets, whose points name their
streets, and for the sets --streets names, a CSV with columns set, crop,
street and length_m. A forest already in --out is read and not fitted
again, so a stopped fit goes on where it stopped.

The same labels, grids and flags give the same forest, byte for byte.`,
		Example: `  pvmt widths fit --labels labels.csv --out fit --folds folds.csv \
      --set berkeley=grids/berkeley --set truth-austin-tx=grids/austin-tx \
      --polygons \
      truth-austin-tx=truth/austin-tx.csv,runs/r1/work/austin-tx/along.csv \
      --cap truth-austin-tx=600 --weight truth-austin-tx=2
  pvmt widths measure --model fit/forest.json --run trial`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := opts.Validate(); err != nil {
				return err
			}
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return runFit(opts)
		},
	}
	cmd.Flags().StringVar(&opts.Labels, "labels", "", "CSV of marked curbs")
	cmd.Flags().StringVar(&opts.Out, "out", "", "Forest file to write, or with --folds a directory (required)")
	cmd.Flags().Uint64Var(&opts.Seed, "seed", 1, "Seed of a capped set's draw and of the rows held out to stop the fit")
	cmd.Flags().StringArrayVar(&opts.Sets, "set", nil, "run_id=DIR: a set of marked crops and the grid directory of its crops (repeat)")
	cmd.Flags().StringArrayVar(&opts.Polygons, "polygons", nil, "run_id=CURBS,POINTS: a set's curbs are the polygon curbs CURBS of the points file POINTS (repeat)")
	cmd.Flags().StringArrayVar(&opts.Caps, "cap", nil, "run_id=N: take at most N crops of that set (repeat)")
	cmd.Flags().StringArrayVar(&opts.Weights, "weight", nil, "run_id=W: what a row of that set counts for (default 1; repeat)")
	cmd.Flags().StringArrayVar(&opts.Holdouts, "holdout", nil, "run_id: a set to leave out of every fit (repeat)")
	cmd.Flags().StringVar(&opts.Folds, "folds", "", "CSV of each set's fold: fit a forest without each fold and report its held-out readings")
	cmd.Flags().StringVar(&opts.Streets, "streets", "", "CSV of the street of each set's crops, for the report's figures by street")
	cmd.Flags().Float64Var(&opts.ConfFloor, "conf-floor", 0, "Confidence floor to write into the forest (default with --folds: from the held-out readings)")
	cmd.Flags().IntVar(&opts.MaxTrees, "max-trees", streetwidth.DefaultFit().MaxTrees, "The most trees to fit")
	return cmd
}

// Validate checks the flags.
func (o *FitOptions) Validate() error {
	if (o.Labels == "" && len(o.Polygons) == 0) || o.Out == "" || len(o.Sets) == 0 {
		return cmdutil.FlagErrorf("--out, at least one --set, and --labels or --polygons are required")
	}
	if err := o.validateSets(); err != nil {
		return err
	}
	if err := o.validateNumbers(); err != nil {
		return err
	}
	if o.Folds == "" && !(o.ConfFloor > 0) {
		return cmdutil.FlagErrorf("a forest needs a confidence floor: give --conf-floor, or --folds to find it")
	}
	if o.Folds == "" && o.Streets != "" {
		return cmdutil.FlagErrorf("--streets is for the report of --folds")
	}
	return nil
}

// validateSets checks that every flag naming a set is run_id=value, and
// names a set --set names.
func (o *FitOptions) validateSets() error {
	for _, v := range slices.Concat(o.Sets, o.Polygons, o.Caps, o.Weights) {
		if name, value, ok := strings.Cut(v, "="); !ok || name == "" || value == "" {
			return cmdutil.FlagErrorf("want run_id=value, got %q", v)
		}
	}
	for _, p := range o.Polygons {
		if _, files, _ := strings.Cut(p, "="); strings.Count(files, ",") != 1 || strings.HasPrefix(files, ",") || strings.HasSuffix(files, ",") {
			return cmdutil.FlagErrorf("--polygons %s: want run_id=CURBS,POINTS", p)
		}
	}
	sets := map[string]bool{}
	for _, s := range o.Sets {
		name, _, _ := strings.Cut(s, "=")
		sets[name] = true
	}
	for _, v := range slices.Concat(o.Polygons, o.Caps, o.Weights, o.Holdouts) {
		if name, _, _ := strings.Cut(v, "="); !sets[name] {
			return cmdutil.FlagErrorf("no --set names the run %q", name)
		}
	}
	return nil
}

// validateNumbers checks the flags that take a number.
func (o *FitOptions) validateNumbers() error {
	for _, c := range o.Caps {
		_, value, _ := strings.Cut(c, "=")
		if n, err := strconv.Atoi(value); err != nil || n < 1 {
			return cmdutil.FlagErrorf("--cap %s: want a number above 0", c)
		}
	}
	for _, w := range o.Weights {
		_, value, _ := strings.Cut(w, "=")
		if x, err := strconv.ParseFloat(value, 64); err != nil || !stats.IsFinite(x) || !(x > 0) {
			return cmdutil.FlagErrorf("--weight %s: want a number above 0", w)
		}
	}
	if !stats.IsFinite(o.ConfFloor) || o.ConfFloor < 0 {
		return cmdutil.FlagErrorf("--conf-floor must be a number not below 0, got %g", o.ConfFloor)
	}
	if o.MaxTrees < 1 {
		return cmdutil.FlagErrorf("--max-trees must be at least 1, got %d", o.MaxTrees)
	}
	return nil
}

// spec is what the flags name the fit of, as Validate has checked them.
func (o *FitOptions) spec() streetwidth.RefitSpec {
	spec := streetwidth.RefitSpec{Labels: o.Labels, Streets: o.Streets, Holdouts: o.Holdouts,
		Caps: map[string]int{}, Weights: map[string]float64{}}
	polygons := map[string][2]string{}
	for _, p := range o.Polygons {
		name, files, _ := strings.Cut(p, "=")
		curbs, points, _ := strings.Cut(files, ",")
		polygons[name] = [2]string{curbs, points}
	}
	for _, s := range o.Sets {
		name, grid, _ := strings.Cut(s, "=")
		// The same set named twice is one set.
		if slices.ContainsFunc(spec.Sets, func(set streetwidth.RefitSet) bool { return set.Name == name }) {
			continue
		}
		spec.Sets = append(spec.Sets, streetwidth.RefitSet{Name: name, Grid: grid, Curbs: polygons[name][0], Points: polygons[name][1]})
	}
	for _, c := range o.Caps {
		name, value, _ := strings.Cut(c, "=")
		spec.Caps[name], _ = strconv.Atoi(value) // checked by Validate
	}
	for _, w := range o.Weights {
		name, value, _ := strings.Cut(w, "=")
		spec.Weights[name], _ = strconv.ParseFloat(value, 64) // checked by Validate
	}
	return spec
}

func runFit(opts *FitOptions) error {
	refit, err := streetwidth.LoadRefit(opts.spec(), opts.Seed, opts.MaxTrees)
	if err != nil {
		return err
	}
	refit.Log = func(format string, args ...any) { fmt.Fprintf(opts.IO.ErrOut, format+"\n", args...) }
	sets, err := refit.Load()
	if err != nil {
		return err
	}
	rows, crops := 0, 0
	for i, s := range sets {
		fmt.Fprintf(opts.IO.ErrOut, "%s: %d rows of %d crops (%d marked)\n", s.Name, s.Rows(), s.Crops, len(refit.Sets[i].Curbs))
		rows, crops = rows+s.Rows(), crops+s.Crops
	}
	fmt.Fprintf(opts.IO.ErrOut, "%d rows of %d crops, %d features.\n", rows, crops, len(streetwidth.ReaderFeatures()))

	if opts.Folds == "" {
		forest, err := refit.Fit(nil)
		if err != nil {
			return err
		}
		forest.ConfFloor = opts.ConfFloor
		if err := streetwidth.WriteForestFile(opts.Out, forest); err != nil {
			return err
		}
		fmt.Fprintf(opts.IO.Out, "Wrote a forest of %d trees to %s.\n", len(forest.Trees), opts.Out)
		return nil
	}
	folds, err := streetwidth.ReadFolds(opts.Folds)
	if err != nil {
		return err
	}
	res, err := refit.Folds(opts.Out, folds, opts.ConfFloor)
	if err != nil {
		return err
	}
	final := filepath.Join(opts.Out, streetwidth.RefitForestFile)
	if res.FinalFloorDiffers {
		cmdutil.Warnf(opts.IO, "%s was there already, with the floor %g; the held-out readings give %g", final, res.Final.ConfFloor, res.Floor)
	}
	res.Score.Write(opts.IO.Out)
	fmt.Fprintf(opts.IO.Out, "\nThe forest of every set, %d trees, is %s; the report is %s.\n",
		len(res.Final.Trees), final, filepath.Join(opts.Out, streetwidth.RefitReportFile))
	return nil
}
