package helptopic

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

// TestCommands_EveryPageAndSectionPrints: the embedded pages parse, every
// alias names a section, and every topic prints text off a terminal, with
// no link left that needs the repository beside it.
func TestCommands_EveryPageAndSectionPrints(t *testing.T) {
	ios, _, _, _ := iostreams.Test()
	cmds, err := Commands(ios)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if !Is(c) || c.Runnable() {
			t.Errorf("%s: not a help topic", c.CommandPath())
		}
		var out bytes.Buffer
		c.SetOut(&out)
		if err := c.Help(); err != nil {
			t.Errorf("%s: %v", c.CommandPath(), err)
		}
		if strings.TrimSpace(out.String()) == "" {
			t.Errorf("%s prints nothing", c.CommandPath())
		}
		for _, m := range link.FindAllStringSubmatch(out.String(), -1) {
			if !strings.Contains(m[2], "://") {
				t.Errorf("%s: link %s still needs the repository", c.CommandPath(), m[0])
			}
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	for _, c := range cmds {
		names[c.Name()] = true
		walk(c)
	}
	for _, want := range []string{"configuration", "methodology", "troubleshooting", "street-widths", "exit-codes", "environment", "json"} {
		if !names[want] {
			t.Errorf("no help topic %q", want)
		}
	}
}

// TestRelink covers the three kinds of link a page holds.
func TestRelink(t *testing.T) {
	got := relink("[a](#x) [b](database.md#runs) [widths](widths.md) [c](../CONTRIBUTING.md#schema-changes) [d](https://example.com)", "configuration")
	for _, want := range []string{
		"a b ('pvmt help database') 'pvmt help street-widths' ",
		"/CONTRIBUTING.md#schema-changes)",
		"[d](https://example.com)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("relink = %q, missing %q", got, want)
		}
	}
}

// TestDropComments: a generated region's markers do not reach the reader,
// and the text around them keeps its paragraphs.
func TestDropComments(t *testing.T) {
	got := dropComments("a\n\n<!-- BEGIN x -->\n\n| t |\n\n<!-- END x -->\n\nb\nc <!-- inline --> d\n")
	if want := "a\n\n| t |\n\nb\nc <!-- inline --> d\n"; got != want {
		t.Errorf("dropComments = %q, want %q", got, want)
	}
}

// TestParse_SectionsNest: a section runs to the next heading of its level
// or above, so it holds its subsections.
func TestParse_SectionsNest(t *testing.T) {
	title, secs := parse("# T\n\nintro\n\n## A\n\na\n\n### A1\n\na1\n\n```\n## not a heading\n```\n\n## B\n\nb\n")
	if title != "T" || len(secs) != 3 {
		t.Fatalf("title %q, %d sections", title, len(secs))
	}
	if secs[0].anchor != "a" || !strings.Contains(secs[0].body, "a1") || strings.Contains(secs[0].body, "## B") {
		t.Errorf("section a = %q", secs[0].body)
	}
	if secs[1].anchor != "a1" || !strings.Contains(secs[1].body, "not a heading") {
		t.Errorf("section a1 = %q", secs[1].body)
	}
}
