package attributes

import (
	"context"
	"fmt"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/pkg/cmd/prompt"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

type DeleteOptions struct {
	IO       *iostreams.IOStreams
	Prompter prompt.Prompter
	City     func() (*config.CityConfig, error)
	CityDB   func() (db.Store, error)

	Attribute string
	Resource  string
	DryRun    bool
	Yes       bool
	// JSON is set by --json: the report is one document instead of text.
	JSON *cmdutil.DocumentExporter
}

// deleteDoc is the --json report: the values found, and whether they were
// deleted (false for a dry run or when there were none).
type deleteDoc struct {
	City         string `json:"city"`
	ResourceType string `json:"resource_type"`
	Attribute    string `json:"attribute"`
	ValueCount   int    `json:"value_count"`
	Deleted      bool   `json:"deleted"`
}

func NewCmdDelete(f *cmdutil.Factory, runF func(context.Context, *DeleteOptions) error) *cobra.Command {
	opts := &DeleteOptions{
		IO:       f.IOStreams,
		Prompter: f.Prompter,
		City:     func() (*config.CityConfig, error) { return oneCity(f) },
		CityDB:   func() (db.Store, error) { return f.CityDB() },
	}
	cmd := &cobra.Command{
		Use:   "delete <attribute>",
		Args:  cobra.ExactArgs(1),
		Short: "Delete one city's stored values of an attribute",
		Long: `Delete every value of one attribute that one city has stored. The computes
that read the attribute become stale, and the next compute works as it does
for a city that never had the values: without width, roads take the mean
measured width of their class in other cities, or the width their tags
imply.

` + cmdutil.ConfirmHelp("delete"),
		Example: `  # See what would go
  pvmt --city berkeley-ca attributes delete width --dry-run

  # Delete without a prompt
  pvmt --city berkeley-ca attributes delete width --yes`,
		ValidArgsFunction: attributeCompletion,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Attribute = args[0]
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return runDelete(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.Resource, "resource", string(resource.TypeRoads), "Resource the features belong to")
	cmd.Flags().BoolVar(&opts.DryRun, "dry-run", false, "Report what would be deleted without deleting or prompting")
	cmd.Flags().BoolVarP(&opts.Yes, "yes", "y", false, "Skip the interactive confirmation")
	cmdutil.AddDocumentJSONFlags(cmd, &opts.JSON, "Emit the report as JSON instead of text")
	_ = cmd.RegisterFlagCompletionFunc("resource", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return resourceNames(), cobra.ShellCompDirectiveNoFileComp
	})
	return cmd
}

func runDelete(ctx context.Context, opts *DeleteOptions) error {
	ctx = cmdutil.ContextOr(ctx)
	def, err := attributeOf(opts.Resource, opts.Attribute)
	if err != nil {
		return err
	}
	city, err := opts.City()
	if err != nil {
		return err
	}
	store, err := opts.CityDB()
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	values, err := store.ListFeatureAttributes(ctx, def.Resource, def.Key)
	if err != nil {
		return err
	}
	doc := deleteDoc{City: city.Slug(), ResourceType: def.Resource.PublicName(), Attribute: def.Key, ValueCount: len(values)}
	what := fmt.Sprintf("%d %s %s values of %s", len(values), doc.ResourceType, def.Key, city.Name)
	report := func(text string) error {
		if opts.JSON != nil {
			return opts.JSON.Write(opts.IO, doc)
		}
		fmt.Fprintln(opts.IO.Out, text)
		return nil
	}
	if len(values) == 0 {
		return report(fmt.Sprintf("%s has no %s %s values stored.", city.Name, doc.ResourceType, def.Key))
	}
	if opts.DryRun {
		return report("Dry run: would delete " + what + "; nothing deleted.")
	}
	if err := cmdutil.ConfirmDestructive(ctx, opts.IO, opts.Prompter, opts.Yes,
		"Delete "+what+"?", "refusing to delete "+what+" without confirmation"); err != nil {
		return err
	}
	if err := store.ReplaceFeatureAttributes(ctx, def.Resource, def.Key, nil); err != nil {
		return err
	}
	doc.Deleted = true
	fmt.Fprintf(opts.IO.ErrOut, "Run 'pvmt --city %s all compute' to compute without them.\n", city.Slug())
	return report("Deleted " + what + ".")
}
