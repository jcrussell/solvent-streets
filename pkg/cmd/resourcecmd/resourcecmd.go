// Package resourcecmd builds the per-resource command groups — `pvmt roads`,
// `pvmt parking`, `pvmt sidewalks`, `pvmt services`, `pvmt census` — from one
// description: ingest + compute + status (and list, show and metrics, for
// pavement) over a
// resource.Source, differing in help text and, where a group needs it, its
// own compute command. It lives under pkg/cmd rather than pkg/cmdutil
// because it imports the subcommands, which themselves import cmdutil.
package resourcecmd

import (
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/pkg/cmd/compute"
	"github.com/jcrussell/solvent-streets/pkg/cmd/ingest"
	"github.com/jcrussell/solvent-streets/pkg/cmd/list"
	"github.com/jcrussell/solvent-streets/pkg/cmd/metrics"
	"github.com/jcrussell/solvent-streets/pkg/cmd/status"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"

	"github.com/spf13/cobra"
)

// Spec is the help text of a resource command group plus an optional
// replacement for the compute subcommand.
type Spec struct {
	Use string
	// Noun names the group's features in help prose, plural ("roads",
	// "Census blocks").
	Noun    string
	Short   string
	Long    string
	Example string
	// Compute, when set, builds the group's compute subcommand in place of
	// the pavement coverage pass (compute.NewCmdCompute). Services use it for
	// their routing-based coverage.
	Compute func(f *cmdutil.Factory, rt resource.Source) *cobra.Command
	// Pavement adds the subcommands that read a pavement resource's
	// features and results: list (list.NewCmdList), show (list.NewCmdShow)
	// and metrics (metrics.NewCmdMetrics).
	Pavement bool
}

// New builds the group: ingest, compute and status subcommands over rt.
func New(f *cmdutil.Factory, rt resource.Source, spec Spec) *cobra.Command {
	cmd := &cobra.Command{
		Use:     spec.Use,
		Short:   spec.Short,
		Long:    spec.Long,
		Example: spec.Example,
	}
	cmdutil.MarkGroup(cmd)
	// The subcommands' help names the group (`pvmt census ingest`), not
	// rt.Type(), which for census and services is a storage name
	// ("layer-census-blocks", "facility-fire") rather than a command.
	cmd.AddCommand(withHelp(ingest.NewCmdIngest(f, rt, nil),
		ingest.Short(spec.Noun), ingest.Long(spec.Use, spec.Noun, rt), ingest.Example(spec.Use, spec.Noun, rt)))
	if spec.Compute != nil {
		cmd.AddCommand(spec.Compute(f, rt))
	} else {
		cmd.AddCommand(withHelp(compute.NewCmdCompute(f, rt, nil),
			compute.Short(spec.Noun), compute.Long(spec.Use, spec.Noun, rt), compute.Example(spec.Use, spec.Noun)))
	}
	cmd.AddCommand(withHelp(status.NewCmdStatus(f, rt, nil),
		status.Short(spec.Noun), status.Long(spec.Noun, rt), status.Example(spec.Use, rt)))
	if spec.Pavement {
		cmd.AddCommand(withHelp(list.NewCmdList(f, rt, nil),
			list.Short(spec.Noun), list.Long(spec.Noun, rt), list.Example(spec.Use, rt)))
		cmd.AddCommand(withHelp(list.NewCmdShow(f, rt, nil),
			list.ShowShort(spec.Noun), list.ShowLong(spec.Noun, rt), list.ShowExample(spec.Use)))
		cmd.AddCommand(withHelp(metrics.NewCmdMetrics(f, rt, nil),
			metrics.Short(spec.Noun), metrics.Long(spec.Noun, rt), metrics.Example(spec.Use, rt)))
	}
	return cmd
}

// withHelp sets cmd's help text to the group's and returns it.
func withHelp(cmd *cobra.Command, short, long, example string) *cobra.Command {
	cmd.Short, cmd.Long, cmd.Example = short, long, example
	return cmd
}
