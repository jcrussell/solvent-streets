// Package cache implements the `pvmt cache` command group for managing
// the on-disk HTTP response cache.
//
// The cache is deliberately NOT part of `pvmt gc`: gc resolves cities and
// opens the database, so it fails when the config is broken or the DB is
// unopenable — exactly the states in which a user most wants to reclaim
// disk. The HTTP cache is global, config-independent, and
// database-independent, so it gets its own group that touches neither.
package cache

import (
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"

	"github.com/spf13/cobra"
)

// NewCmdCache returns the parent `cache` command. It only aggregates
// subcommands; it has no runF of its own.
func NewCmdCache(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cache",
		Short: "Prune the on-disk HTTP response cache",
		Long: `Reclaim disk from the cache of upstream responses every ingest reads
and writes. Nothing removes an entry automatically, so the cache grows for
as long as the install lives.

Where the cache is, and how long an entry is served: ` +
			cmdutil.HelpTopic("configuration", "cache") + ` and ` +
			cmdutil.HelpTopic("configuration", "files"),
		Example: `  # Report what would be reclaimed, without deleting or prompting
  pvmt cache prune --dry-run`,
	}
	cmdutil.MarkGroup(cmd)
	cmd.AddCommand(NewCmdPrune(f, nil))
	return cmd
}
