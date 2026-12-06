// Package widths implements the `pvmt widths` command group: measuring
// street widths from aerial imagery, city by city, and storing them for
// compute (docs/widths.md).
package widths

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/jcrussell/solvent-streets/internal/paths"
	"github.com/jcrussell/solvent-streets/internal/streetwidth"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"

	"github.com/spf13/cobra"
)

// NewCmdWidths returns the parent `widths` command. It only aggregates
// subcommands.
func NewCmdWidths(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "widths",
		Short: "Measure street widths from aerial imagery and store them",
		Long: `Measure the curb-to-curb width of a city's streets from aerial imagery and
store the widths, so that 'pvmt roads compute' buffers each road to its
measured width (docs/widths.md).

A run measures cities one at a time and can be stopped and started again: a
city that is done is skipped, and the imagery fetched is kept in one cache
for every run. 'measure' reads the cities, 'status' says what became of
each, 'review' draws streets to look at, and 'import' stores a run's widths
in the database. Compute then uses them.

'fit' and 'polygons' are for fitting the reader again; a run does not
need them.`,
		Example: `  # Measure every configured city that is not done, then store the widths
  pvmt widths measure
  pvmt widths status
  pvmt widths import
  pvmt all compute

  # One city
  pvmt --city vallejo-ca widths measure`,
	}
	cmdutil.MarkGroup(cmd)
	cmd.AddCommand(NewCmdMeasure(f, nil))
	cmd.AddCommand(NewCmdStatus(f, nil))
	cmd.AddCommand(NewCmdImport(f, nil))
	cmd.AddCommand(NewCmdReview(f, nil))
	cmd.AddCommand(NewCmdFit(f, nil))
	cmd.AddCommand(NewCmdPolygons(f, nil))
	return cmd
}

// outputPerm is the mode of a file a widths command writes for a person (a
// list, a page, polygon curbs), as os.Create would make it.
const outputPerm = 0o644

// runFlags are the flags that say which run a command acts on and where its
// files are.
type runFlags struct {
	Dir, Run string
	Paths    func() (*paths.Paths, error)
}

func (r *runFlags) add(cmd *cobra.Command, f *cmdutil.Factory) {
	r.Paths = f.Paths
	cmd.Flags().StringVar(&r.Dir, "dir", "", "Directory of the tile cache and the runs (default: widths, beside the database)")
	cmd.Flags().StringVar(&r.Run, "run", "", "Name of the run (default: the newest run)")
}

var runName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func (r *runFlags) validate() error {
	if r.Run != "" && !runName.MatchString(r.Run) {
		return cmdutil.FlagErrorf("--run %q is not a name: use letters, digits, dots, dashes and underscores", r.Run)
	}
	return nil
}

// layout is where the run's files are. With no --run it is the newest run:
// the one whose status table was written last.
func (r *runFlags) layout() (streetwidth.Layout, error) {
	l, err := r.dir()
	if err != nil || r.Run != "" {
		return l, err
	}
	if l.Run = newestRun(l); l.Run == "" {
		return l, cmdutil.NeedsFirst(fmt.Errorf("no run under %s", l.Dir), "pvmt widths measure")
	}
	return l, nil
}

// layoutToMeasure is layout for 'measure', which goes on with the newest
// run and starts one, named for the day, when there is none.
func (r *runFlags) layoutToMeasure(now time.Time) (streetwidth.Layout, error) {
	l, err := r.dir()
	if err != nil || r.Run != "" {
		return l, err
	}
	if l.Run = newestRun(l); l.Run == "" {
		l.Run = now.Format("2006-01-02")
	}
	return l, nil
}

func (r *runFlags) dir() (streetwidth.Layout, error) {
	dir := r.Dir
	if dir == "" {
		p, err := r.Paths()
		if err != nil {
			return streetwidth.Layout{}, err
		}
		dir = filepath.Join(p.Data, "widths")
	}
	dir, err := filepath.Abs(dir)
	return streetwidth.Layout{Dir: dir, Run: r.Run}, err
}

// newestRun names the run under l whose status table was written last, ""
// for none.
func newestRun(l streetwidth.Layout) string {
	probe := l
	probe.Run = "*"
	tables, _ := filepath.Glob(probe.Table()) // the pattern is well formed
	newest, at := "", time.Time{}
	for _, table := range tables {
		info, err := os.Stat(table)
		if err != nil {
			continue
		}
		name := filepath.Base(filepath.Dir(table))
		if newest == "" || info.ModTime().After(at) || (info.ModTime().Equal(at) && name > newest) {
			newest, at = name, info.ModTime()
		}
	}
	return newest
}

// imageryClient is the client the imagery service is asked with: the
// factory's uncached one, since a run's tiles, tens of gigabytes of them,
// are kept once already, in the tile cache, with timeout on each request.
func imageryClient(uncached func() (*http.Client, error), timeout time.Duration) (*http.Client, error) {
	if uncached == nil {
		return nil, errors.New("no HTTP client to ask the imagery service with")
	}
	c, err := uncached()
	if err != nil {
		return nil, err
	}
	timed := *c
	timed.Timeout = timeout
	return &timed, nil
}
