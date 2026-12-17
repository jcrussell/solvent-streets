package main

import (
	"bytes"
	"io"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/pkg/cmd/helptopic"
	"github.com/jcrussell/solvent-streets/pkg/cmd/root"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// TestCobraTree_SubcommandRouting is the wiring smoke for the pvmt
// binary. cmd/pvmt has no other tests, so a typo in NewCmdRoot's
// addSubcommands (a dropped AddCommand, a misspelled Use string) would
// otherwise slip past `make test`. This pins the full set of expected
// command paths so the test fails in both directions: a missing
// AddCommand removes a path, and an unauthorized addition introduces an
// unexpected one. Update wantPaths intentionally when adding/removing a
// real subcommand.
func TestCobraTree_SubcommandRouting(t *testing.T) {
	rootCmd := newTestRoot(t)

	wantPaths := []string{
		"pvmt all",
		"pvmt all compute",
		"pvmt all ingest",
		"pvmt attributes",
		"pvmt attributes delete",
		"pvmt attributes import",
		"pvmt attributes list",
		"pvmt cache",
		"pvmt cache prune",
		"pvmt check-site",
		"pvmt cities",
		"pvmt config",
		"pvmt config show",
		"pvmt export",
		"pvmt forecast",
		"pvmt validate",
		"pvmt gc",
		"pvmt parking",
		"pvmt parking compute",
		"pvmt parking ingest",
		"pvmt parking list",
		"pvmt parking metrics",
		"pvmt parking show",
		"pvmt parking status",
		"pvmt roads",
		"pvmt roads compute",
		"pvmt roads ingest",
		"pvmt roads list",
		"pvmt roads metrics",
		"pvmt roads show",
		"pvmt roads status",
		"pvmt serve",
		"pvmt census",
		"pvmt census compute",
		"pvmt census ingest",
		"pvmt census status",
		"pvmt services",
		"pvmt services compute",
		"pvmt services ingest",
		"pvmt services list",
		"pvmt services status",
		"pvmt sidewalks",
		"pvmt sidewalks compute",
		"pvmt sidewalks ingest",
		"pvmt sidewalks list",
		"pvmt sidewalks metrics",
		"pvmt sidewalks show",
		"pvmt sidewalks status",
		"pvmt snapshots",
		"pvmt snapshots create",
		"pvmt snapshots list",
		"pvmt snapshots show",
		"pvmt snapshots prune",
		"pvmt snapshots delete",
		"pvmt snapshots diff",
		"pvmt status",
		"pvmt version",
		"pvmt widths",
		"pvmt widths import",
		"pvmt widths measure",
		"pvmt widths review",
		"pvmt widths status",
	}

	gotPaths := collectCommandPaths(rootCmd)

	if diff := diffSorted(wantPaths, gotPaths); diff != "" {
		t.Errorf("subcommand path set drifted (update wantPaths intentionally):\n%s", diff)
	}
}

// TestCobraTree_ResourceGroupsWireTheirOwnResource: each pavement group's
// ingest, compute and status describe that group's resource, so a group
// wired with another resource (roads commands running on sidewalks) fails
// here; the path set above cannot tell them apart.
func TestCobraTree_ResourceGroupsWireTheirOwnResource(t *testing.T) {
	rootCmd := newTestRoot(t)
	for _, group := range []string{"roads", "parking", "sidewalks"} {
		for _, sub := range []string{"ingest", "compute", "status"} {
			cmd, _, err := rootCmd.Find([]string{group, sub})
			if err != nil || cmd.Name() != sub {
				t.Errorf("pvmt %s %s does not resolve: %v", group, sub, err)
				continue
			}
			if !strings.Contains(cmd.Short, group) {
				t.Errorf("pvmt %s %s: Short %q does not name %s (wrong resource wired?)", group, sub, cmd.Short, group)
			}
		}
	}
}

// TestCobraTree_HelpForEverySubcommand asserts that `--help` succeeds
// and produces non-empty output for every command in the tree. Catches
// regressions that the path-set check misses: a command whose Short or
// flag wiring panics during help rendering, or a misnamed Use that
// cobra silently accepts but can't route through.
//
// Each iteration builds a fresh root because cobra's Command holds
// parsing state (flag values, captured args) across Execute calls.
func TestCobraTree_HelpForEverySubcommand(t *testing.T) {
	paths := collectCommandPaths(newTestRoot(t))
	for _, path := range paths {
		fields := strings.Fields(path)[1:] // drop "pvmt"
		args := append(append([]string(nil), fields...), "--help")
		t.Run(path, func(t *testing.T) {
			rootCmd := newTestRoot(t)
			var buf bytes.Buffer
			rootCmd.SetOut(&buf)
			rootCmd.SetErr(&buf)
			rootCmd.SetArgs(args)
			if err := rootCmd.Execute(); err != nil {
				t.Fatalf("execute %v: %v\n--- output ---\n%s", args, err, buf.String())
			}
			if !strings.Contains(buf.String(), "Usage:") {
				t.Errorf("%s --help: missing Usage: line\n--- output ---\n%s", path, buf.String())
			}
		})
	}
}

// newTestRoot returns a root command wired to a minimal Factory with
// captured iostreams. We deliberately avoid factory.New() here: it
// touches os.Stderr/os.Stdout and lazy-loads pvmt.toml from cwd, both
// of which would make this test flaky depending on where it runs.
func newTestRoot(t *testing.T) *cobra.Command {
	t.Helper()
	ios, _, _, _ := iostreams.Test()
	f := &cmdutil.Factory{
		IOStreams:      ios,
		LogLevel:       new(slog.LevelVar),
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		ExecutableName: "pvmt",
		Config: func() (*config.Config, error) {
			return &config.Config{Display: config.DisplayConfig{Units: "metric"}}, nil
		},
	}
	return root.NewCmdRoot(f)
}

// collectCommandPaths walks the tree and returns sorted "pvmt foo bar"
// paths for every visible subcommand. Cobra's auto-generated `help`
// and `completion` parents are skipped because their leaves vary by
// cobra version and aren't part of pvmt's wiring contract; the
// language-specific completion leaves (bash/zsh/fish/powershell) are
// also cobra-owned and hidden in our build via the completion
// subcommand's defaults.
func collectCommandPaths(rootCmd *cobra.Command) []string {
	var paths []string
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		if cmd.Parent() != nil && !cmd.Hidden && cmd.Name() != "help" {
			paths = append(paths, cmd.CommandPath())
		}
		for _, sub := range cmd.Commands() {
			// Skip cobra's auto-generated `completion` subtree entirely —
			// its leaves (bash/zsh/fish/powershell) are cobra-owned and
			// not part of pvmt's wiring contract.
			if sub.Name() == "completion" && sub.Parent() == rootCmd {
				continue
			}
			// The docs pages, as help topics: generated from docs/, not
			// wired by hand, and tested in pkg/cmd/helptopic.
			if helptopic.Is(sub) {
				continue
			}
			walk(sub)
		}
	}
	walk(rootCmd)
	sort.Strings(paths)
	return paths
}

func diffSorted(want, got []string) string {
	wantSet := make(map[string]bool, len(want))
	for _, p := range want {
		wantSet[p] = true
	}
	gotSet := make(map[string]bool, len(got))
	for _, p := range got {
		gotSet[p] = true
	}
	var missing, extra []string
	for _, p := range want {
		if !gotSet[p] {
			missing = append(missing, p)
		}
	}
	for _, p := range got {
		if !wantSet[p] {
			extra = append(extra, p)
		}
	}
	if len(missing) == 0 && len(extra) == 0 {
		return ""
	}
	var b strings.Builder
	for _, p := range missing {
		b.WriteString("  -- missing: ")
		b.WriteString(p)
		b.WriteString("\n")
	}
	for _, p := range extra {
		b.WriteString("  ++ extra:   ")
		b.WriteString(p)
		b.WriteString("\n")
	}
	return b.String()
}

// TestCobraTree_ExamplesNameRealCommands parses every `pvmt ...` line of
// every command's Example against a fresh tree: the command path must
// resolve to a real leaf and the flags must parse, values included. Help
// text and the generated manpages ship these lines verbatim, so an example
// built from a storage name (`pvmt layer-census-blocks ingest`) or naming a
// --source the command rejects is a bug users copy-paste.
func TestCobraTree_ExamplesNameRealCommands(t *testing.T) {
	var examples []string
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		for line := range strings.SplitSeq(cmd.Example, "\n") {
			line = strings.TrimSpace(line)
			// Keep only the pvmt invocation of a shell pipeline or chain.
			if i := strings.IndexAny(line, "|&;>"); i >= 0 {
				line = strings.TrimSpace(line[:i])
			}
			if strings.HasPrefix(line, "pvmt ") {
				examples = append(examples, line)
			}
		}
		for _, sub := range cmd.Commands() {
			walk(sub)
		}
	}
	walk(newTestRoot(t))
	if len(examples) == 0 {
		t.Fatal("found no examples; the walk is broken")
	}

	for _, ex := range examples {
		t.Run(ex, func(t *testing.T) {
			args := strings.Fields(ex)[1:]
			rootCmd := newTestRoot(t)
			cmd, rest, err := rootCmd.Find(args)
			if err != nil {
				t.Fatalf("%q does not resolve to a command: %v", ex, err)
			}
			if cmd.HasSubCommands() {
				t.Fatalf("%q resolves to the group %q, not a runnable command", ex, cmd.CommandPath())
			}
			if err := cmd.ParseFlags(rest); err != nil {
				t.Fatalf("%q: flags do not parse: %v", ex, err)
			}
		})
	}
}

// TestCobraTree_HelpFitsTheTerminal checks what no command can check of
// its own help: that every line of prose is within cmdutil.HelpWidth (root
// wraps each Long once the tree is built), that an example line fits an
// 80-column terminal, and that a Short is short enough for its line in the
// parent's command list to fit too, and is written as the other Shorts are.
func TestCobraTree_HelpFitsTheTerminal(t *testing.T) {
	const exampleWidth = 78
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		path := cmd.CommandPath()
		for line := range strings.SplitSeq(cmd.Long, "\n") {
			if len(line) > cmdutil.HelpWidth {
				t.Errorf("%s: help line is %d columns, over %d: %q", path, len(line), cmdutil.HelpWidth, line)
			}
		}
		for line := range strings.SplitSeq(cmd.Example, "\n") {
			if len(line) > exampleWidth {
				t.Errorf("%s: example line is %d columns, over %d: %q", path, len(line), exampleWidth, line)
			}
		}
		if !helptopic.Is(cmd) {
			short := cmd.Short
			switch {
			case short == "":
				t.Errorf("%s: no Short", path)
			case cmd.HasParent() && listed(cmd) > cmdutil.HelpWidth:
				t.Errorf("%s: its line in the command list of %s is %d columns, over %d: shorten Short %q",
					path, cmd.Parent().CommandPath(), listed(cmd), cmdutil.HelpWidth, short)
			case strings.HasSuffix(short, "."):
				t.Errorf("%s: Short ends in a period: %q", path, short)
			case short[0] < 'A' || short[0] > 'Z':
				t.Errorf("%s: Short does not start with a capital: %q", path, short)
			}
		}
		for _, sub := range cmd.Commands() {
			walk(sub)
		}
	}
	walk(newTestRoot(t))
}

// listed is the width of cmd's line in its parent's command list, as cobra's
// usage template lays it out: two spaces, the name padded to the longest
// sibling's, a space, the Short.
func listed(cmd *cobra.Command) int {
	return 2 + max(cmd.NamePadding(), len(cmd.Name())) + 1 + len(cmd.Short)
}

// TestCobraTree_HelpTopicRefsResolve checks how help text points at the
// docs: by a 'pvmt help <page> [section]' topic (cmdutil.HelpTopic), never
// by a path into the repository, which names nothing in a man page; and
// every such reference names a topic.
func TestCobraTree_HelpTopicRefsResolve(t *testing.T) {
	ref := regexp.MustCompile(`'pvmt help ([a-z-]+)(?: ([a-z0-9_-]+))?'`)
	barePath := regexp.MustCompile(`(^|[^/\w])docs/[a-z]+\.md`)
	root := newTestRoot(t)

	found := 0
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		text := cmd.Short + "\n" + cmd.Long + "\n" + cmd.Example
		cmd.LocalFlags().VisitAll(func(f *pflag.Flag) { text += "\n" + f.Usage })
		if barePath.MatchString(text) {
			t.Errorf("%s: help names a docs/ path; use cmdutil.HelpTopic", cmd.CommandPath())
		}
		for _, m := range ref.FindAllStringSubmatch(text, -1) {
			args := []string{m[1]}
			if m[2] != "" {
				args = append(args, m[2])
			}
			topic, rest, err := root.Find(args)
			if err != nil || len(rest) > 0 || topic == root || topic.Runnable() {
				if c, _, _ := root.Find(args[:1]); c != nil && c != root && c.Runnable() {
					continue // 'pvmt help <command>', not a topic
				}
				t.Errorf("%s: help points at %s, which is no help topic", cmd.CommandPath(), m[0])
				continue
			}
			found++
		}
		for _, sub := range cmd.Commands() {
			walk(sub)
		}
	}
	walk(root)
	if found == 0 {
		t.Fatal("found no help topic references in help; the walk is broken")
	}
}
