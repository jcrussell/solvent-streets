package export

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/config"
	exportpkg "github.com/jcrussell/solvent-streets/internal/export"
	"github.com/jcrussell/solvent-streets/internal/fsutil"
	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/internal/logs"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

type Options struct {
	IO *iostreams.IOStreams
	cmdutil.Site
	OutputDir string
	Clean     bool
	// Snapshot is --snapshot: the snapshot to publish; "" publishes each
	// city's newest.
	Snapshot string
	// JSON is set by --json (nil otherwise) and applies --jq / --template to
	// the manifest.
	JSON *cmdutil.DocumentExporter
	// Assets loads the site-root browser files. NewCmd sets
	// exportpkg.EmbeddedAssets, which fails with ErrNoWasm on a `go install`
	// build; tests pass fakes.
	Assets func() (*exportpkg.Assets, error)
}

func NewCmdExport(f *cmdutil.Factory, runF func(context.Context, *Options) error) *cobra.Command {
	opts := &Options{
		IO:     f.IOStreams,
		Site:   f.Site(),
		Assets: exportpkg.EmbeddedAssets,
	}

	cmd := &cobra.Command{
		Use:   "export",
		Args:  cobra.NoArgs,
		Short: "Write the dashboard as a static site",
		Long: `Write the dashboard as static files, from each city's newest snapshot
('pvmt snapshots create <name>') as it was created, or from the snapshot
--snapshot names. A city with no snapshot,
or one the named snapshot does not cover, refuses the whole export before
anything is written (and before --clean); one created under other settings
is exported with a warning. With several cities configured, one with neither
a snapshot nor a boundary stored (never ingested) is left out instead. The
files serve from any static host. With site_url set under [export] in
pvmt.toml, the pages name their full addresses and the site has a
sitemap.xml; exporting one city from a config of many leaves both out.

--output must be missing or empty unless --clean is passed. Every export
lists the files it wrote in the site's .pvmt-export manifest, and --clean
removes exactly those, leaving any other file in the directory alone; it
refuses a non-empty directory with no manifest, and an export that would
overwrite a file the manifest does not list. --output is never the working
directory, the config file's directory, the home directory or a directory
containing one of them.`,
		Example: `  # Export the static site to ./site
  pvmt export

  # Another output directory, removing a previous export's files first
  pvmt export --output build --clean

  # Reproduce the site of one snapshot
  pvmt export --snapshot 2026-11 --output site-2026-11

  # Emit a machine-readable manifest of files written (stdout)
  pvmt export --json

  # Just the number of files written
  pvmt export --json --jq .file_count`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return runExport(cmd.Context(), opts)
		},
	}

	cmd.Flags().StringVarP(&opts.OutputDir, "output", "o", "site", "Output directory")
	_ = cmd.MarkFlagDirname("output")
	cmd.Flags().BoolVar(&opts.Clean, "clean", false, "Remove the files a previous pvmt export wrote to the output directory (its .pvmt-export manifest) first")
	cmdutil.AddSnapshotFlag(cmd, f, &opts.Snapshot, "Publish the snapshot with this name instead of each city's newest ('pvmt snapshots list')")
	cmdutil.AddDocumentJSONFlags(cmd, &opts.JSON, "Print a JSON manifest of the files written")

	return cmd
}

// Validate runs at the Options boundary:
// resolve the user-supplied path, reject sensitive locations, probe
// writability — all before the multi-minute export work begins. A refusal
// is a FlagError (exit 2: the user names another --output); a filesystem
// failure while checking is returned as is (exit 1).
func (opts *Options) Validate() error {
	resolved, err := fsutil.ResolveOutputDir(opts.OutputDir, opts.protectedDirs()...)
	if err != nil {
		return outputDirErr(err)
	}
	opts.OutputDir = resolved

	if err := cmdutil.CheckSnapshotFlag(opts.Snapshot); err != nil {
		return err
	}
	if info, err := os.Stat(opts.OutputDir); err == nil && info.IsDir() && !opts.Clean && !fsutil.IsEmptyDir(opts.OutputDir) {
		return hint.Withf(cmdutil.FlagErrorf("output directory %q already exists and is not empty", opts.OutputDir),
			"pass --clean to replace a site pvmt export wrote there, or name another --output")
	}
	if err := fsutil.WritableDir(opts.OutputDir); err != nil {
		return outputDirErr(err)
	}
	return nil
}

// outputDirErr is err as a usage error when it is a refusal of the output
// directory, and unchanged when the filesystem failed.
func outputDirErr(err error) error {
	if errors.Is(err, fsutil.ErrRefused) {
		return cmdutil.FlagErrorf("%w", err)
	}
	return fmt.Errorf("checking --output: %w", err)
}

// protectedDirs are the directories, beyond the root, home and working
// directory fsutil.ResolveOutputDir always refuses, that the output directory
// must not be or contain: the loaded config file's directory.
func (opts *Options) protectedDirs() []string {
	if opts.Config == nil {
		return nil
	}
	cfg, err := opts.Config()
	if err != nil || cfg == nil || cfg.SourcePath == "" {
		return nil
	}
	return []string{filepath.Dir(cfg.SourcePath)}
}

// unitSystem is the site's display unit system: opts.UnitSystem when wired,
// else the config's.
func (opts *Options) unitSystem(cfg *config.Config) units.System {
	if opts.UnitSystem != nil {
		return opts.UnitSystem()
	}
	return cfg.UnitSystem()
}

func runExport(ctx context.Context, opts *Options) error {
	ios := opts.IO

	if err := opts.Validate(); err != nil {
		return err
	}
	// Before any DB or network work: a `go install` build has no WASM and
	// cannot produce a working site (exportpkg.ErrNoWasm).
	assets, err := opts.Assets()
	if err != nil {
		return err
	}

	cfg, entries, err := opts.Load(ctx, opts.Snapshot)
	if err != nil {
		return err
	}

	exporter := exportpkg.New(entries, cfg, opts.OutputDir, opts.unitSystem(cfg).String(), assets)
	exporter.SetErrOut(ios.ErrOut)
	exporter.SetSnapshot(opts.Snapshot)
	// Pin each city to its newest snapshot (or --snapshot's), refusing the
	// export when any city has none, before --clean deletes the previous site.
	if err := exporter.Pin(ctx); err != nil {
		return err
	}

	// With --clean, remove only the files the previous export's manifest
	// lists, after checking that this export overwrites none it did not
	// write, so a mistyped --output can't wipe unrelated user data.
	if err := exporter.PrepareOutput(opts.Clean); err != nil {
		return err
	}

	logs.From(ctx).Info("exporting static site", "output_dir", opts.OutputDir)

	if err := exporter.Run(ctx); err != nil {
		return err
	}

	logs.From(ctx).Info("export complete", "output_dir", opts.OutputDir)

	if opts.JSON != nil {
		return opts.JSON.Write(ios, buildManifest(opts.OutputDir, exporter.Files(), entries))
	}

	// The "serve locally" hint is chatter, not data: route to ErrOut so
	// stdout stays empty and pipelines (`pvmt export > log`) capture only
	// the data path — none here — and never this hint.
	fmt.Fprintf(ios.ErrOut, "Serve locally: cd %s && python3 -m http.server\n", opts.OutputDir)
	return nil
}

// manifest is the --json shape: one summary object describing the
// export, with files grouped per city. Shared assets (index.html, WASM,
// cities.json) are reported under Shared so consumers can tell them
// apart from city-specific data.
type manifest struct {
	OutputDir string         `json:"output_dir"`
	FileCount int            `json:"file_count"`
	Cities    []manifestCity `json:"cities"`
	Shared    []string       `json:"shared,omitempty"`
}

type manifestCity struct {
	Slug      string   `json:"slug"`
	Name      string   `json:"name"`
	FileCount int      `json:"file_count"`
	Files     []string `json:"files"`
}

// buildManifest attributes each written file (the exporter's Files: paths
// relative to outputDir, forward slashes) to a city by path prefix. The
// exporter writes single-city sites with data files at outputDir/data/ and
// multi-city sites at outputDir/cities/<slug>/data/; buildManifest mirrors
// that layout to produce the per-city groupings. A file in the directory the
// export did not write is not listed.
func buildManifest(outputDir string, written []string, entries []exportpkg.CityEntry) manifest {
	m := manifest{OutputDir: outputDir}

	bySlug := make(map[string][]string, len(entries))
	for _, e := range entries {
		bySlug[e.Slug] = nil
	}
	singleSlug := ""
	if len(entries) == 1 {
		singleSlug = entries[0].Slug
	}

	for _, rel := range written {
		m.FileCount++
		if slug := attributeFile(rel, singleSlug, bySlug); slug != "" {
			bySlug[slug] = append(bySlug[slug], rel)
		} else {
			m.Shared = append(m.Shared, rel)
		}
	}

	for _, e := range entries {
		files := bySlug[e.Slug]
		slices.Sort(files)
		m.Cities = append(m.Cities, manifestCity{
			Slug:      e.Slug,
			Name:      e.City.Name,
			FileCount: len(files),
			Files:     files,
		})
	}
	slices.Sort(m.Shared)
	return m
}

// attributeFile returns the slug a relative file path belongs to, or ""
// if it's a shared asset. singleSlug is non-empty in single-city mode;
// it's where data/* files land. In multi-city mode files under
// cities/<slug>/ attach to that slug when it matches a known entry.
func attributeFile(rel, singleSlug string, bySlug map[string][]string) string {
	if singleSlug != "" {
		if strings.HasPrefix(rel, exportpkg.DataDirName+"/") {
			return singleSlug
		}
		return ""
	}
	rest, ok := strings.CutPrefix(rel, exportpkg.CitiesDirName+"/")
	if !ok {
		return ""
	}
	slug, _, _ := strings.Cut(rest, "/")
	if _, ok := bySlug[slug]; !ok {
		return ""
	}
	return slug
}
