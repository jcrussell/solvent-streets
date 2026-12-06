// Package attributes implements the `pvmt attributes` command group: loading,
// listing and deleting the values pvmt stores about single features that no
// ingest fetches (feature_attributes), a road's measured width first.
package attributes

import (
	"context"
	"slices"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/featattr"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"

	"github.com/spf13/cobra"
)

// NewCmdAttributes returns the parent `attributes` command. It only
// aggregates subcommands.
func NewCmdAttributes(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "attributes",
		Short: "Load, list and delete measured values of single features",
		Long: `Manage the values pvmt stores about single features that no ingest
fetches. The first is width, a road's measured curb-to-curb width: where a
city has widths, 'pvmt roads compute' buffers each road to its measured width
and fills the roads without one from their measured namesakes and neighbors
(docs/architecture.md, "Measured widths").

Values are loaded from a CSV keyed by feature id (the id 'pvmt roads ingest'
stored, such as osm:way:6386376), one attribute and one city at a time, and
stay stored when the city is ingested again. Importing, changing or deleting
an attribute a compute reads makes that compute stale; 'pvmt status' says so.`,
		Example: `  # Load a city's measured road widths
  pvmt --city berkeley-ca attributes import width widths.csv \
      --source "hand survey of 2024" --observed 2024-05-15

  # What is stored
  pvmt attributes list

  # Go back to the widths of a city with no measurements
  pvmt --city berkeley-ca attributes delete width`,
	}
	cmdutil.MarkGroup(cmd)
	cmd.AddCommand(NewCmdImport(f, nil))
	cmd.AddCommand(NewCmdList(f, nil))
	cmd.AddCommand(NewCmdDelete(f, nil))
	return cmd
}

// oneCity returns the city a command that writes one city's attributes acts
// on: the one --city names, or the config's only city. A config of several
// cities with no --city is a usage error, because the file belongs to one.
func oneCity(f *cmdutil.Factory) (*config.CityConfig, error) {
	cities, err := cmdutil.ResolveCities(f)
	if err != nil {
		return nil, err
	}
	if len(cities) != 1 {
		return nil, cmdutil.FlagErrorf("attributes belong to one city, and %d are configured; name it with --city", len(cities))
	}
	return &cities[0], nil
}

// attributeOf checks that key is an attribute of resource type rt.
func attributeOf(rt, key string) (featattr.Def, error) {
	if !slices.Contains(resourceNames(), rt) {
		return featattr.Def{}, cmdutil.UnknownValueErrorf("resource", rt, resourceNames())
	}
	def, ok := featattr.Lookup(resource.Type(rt), key)
	if !ok {
		return featattr.Def{}, cmdutil.UnknownValueErrorf(rt+" attribute", key, featattr.Keys(resource.Type(rt)))
	}
	return def, nil
}

// resourceNames lists the resource types that have an attribute.
func resourceNames() []string {
	var out []string
	for _, rt := range featattr.Resources() {
		out = append(out, string(rt))
	}
	return out
}

// attributeCompletion completes the attribute argument with every key.
func attributeCompletion(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveDefault
	}
	var keys []string
	for _, rt := range featattr.Resources() {
		keys = append(keys, featattr.Keys(rt)...)
	}
	return keys, cobra.ShellCompDirectiveNoFileComp
}

// contextOr returns ctx, or a background context for a command run without
// one (a test calling the run function directly).
func contextOr(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
