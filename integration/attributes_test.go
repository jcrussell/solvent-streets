package integration

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
	"github.com/jcrussell/solvent-streets/pkg/cmd/attributes"
	"github.com/jcrussell/solvent-streets/pkg/cmd/snapshots"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

// TestAttributes_ImportedWidthsFlowThroughComputeAndSnapshots drives the
// real commands against a real store through the life of a measured width:
//
//  1. a city computed and frozen with no widths stored;
//  2. `attributes import` stores a road's width, after which a snapshot is
//     refused, naming the widths and the compute that reads them;
//  3. `all compute` buffers the road to its width, in the roads total and
//     the combined footprint alike, and a snapshot can be created again;
//  4. the first snapshot still holds the areas it was created with;
//  5. `attributes delete` makes the compute stale once more, and computing
//     again gives the first areas back.
func TestAttributes_ImportedWidthsFlowThroughComputeAndSnapshots(t *testing.T) {
	ctx := context.Background()
	root, store := newAllFixture(t, ctx)
	ios, _, stdout, stderr := iostreams.Test()
	f := allFixtureFactory(ios, root, store, allFixtureConfig())
	area := func(s db.Store, rt resource.Type) float64 {
		t.Helper()
		tot, ok, err := results.LoadTotal(ctx, s, rt)
		if err != nil || !ok {
			t.Fatalf("no %s total: %v", rt, err)
		}
		return tot.Area
	}
	attrs := func(args ...string) error {
		cmd := attributes.NewCmdAttributes(f)
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		cmd.SetArgs(args)
		return cmd.ExecuteContext(ctx)
	}
	refusedFor := func(when string) {
		t.Helper()
		stdout.Reset()
		stderr.Reset()
		all := *f
		all.CityFlagSet = nil
		cmd := snapshots.NewCmdSnapshots(&all)
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		cmd.SetArgs([]string{"create", "refused-" + when})
		err := cmd.ExecuteContext(ctx)
		out := stdout.String() + stderr.String()
		if !errors.Is(err, cmdutil.ErrSilent) || !strings.Contains(out, "roads width "+when) ||
			!strings.Contains(out, "hint: run 'pvmt --city grid-city all compute'") {
			t.Fatalf("snapshots create after the widths were %s = (%v)\n%s\nwant refused, naming the widths and all compute", when, err, out)
		}
	}

	// 1. No widths.
	runAllCompute(t, ctx, f, stderr)
	snapshotsCreate(t, ctx, f)
	roads0, combined0 := area(store, resource.TypeRoads), area(store, resource.CombinedAll)
	first := listSnapshots(t, store)[0]

	// 2. Import: the residential street measured at 16.5 m, three times its
	// 5.5 m class default.
	path := filepath.Join(t.TempDir(), "widths.csv")
	if err := os.WriteFile(path, []byte("id,width\nroad:res,16.5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := attrs("import", "width", path, "--source", "test reader", "--observed", "2024-05-15"); err != nil {
		t.Fatalf("attributes import: %v\n%s", err, stderr.String())
	}
	refusedFor("imported")

	// 3. Recompute.
	runAllCompute(t, ctx, f, stderr)
	roads1, combined1 := area(store, resource.TypeRoads), area(store, resource.CombinedAll)
	if roads1 <= roads0*1.2 {
		t.Errorf("roads area %.0f -> %.0f m² after a street was measured at three times its default; want it well up", roads0, roads1)
	}
	if grewRoads, grewCombined := roads1-roads0, combined1-combined0; grewCombined <= 0 || grewCombined > grewRoads*1.001 {
		t.Errorf("roads grew by %.0f m² and the combined footprint by %.0f; want the footprint up, by no more than the roads", grewRoads, grewCombined)
	}
	snapshotsCreate(t, ctx, f)

	// 4. The first snapshot is as it was.
	frozen := root.ForCity(first.CityID).WithSnapshot(first.ID, first.Name)
	if got := area(frozen, resource.TypeRoads); got != roads0 {
		t.Errorf("the first snapshot's roads area is %.3f after the import, want its own %.3f", got, roads0)
	}

	// 5. Delete, and compute again.
	if err := attrs("delete", "width", "--yes"); err != nil {
		t.Fatalf("attributes delete: %v", err)
	}
	refusedFor("removed")
	runAllCompute(t, ctx, f, stderr)
	if got := area(store, resource.TypeRoads); got != roads0 {
		t.Errorf("roads area with the widths deleted is %.3f, want the first compute's %.3f", got, roads0)
	}
	if got := area(store, resource.CombinedAll); got != combined0 {
		t.Errorf("combined area with the widths deleted is %.3f, want the first compute's %.3f", got, combined0)
	}
}
