// Package helptopic turns the documentation pages into cobra help topics:
// 'pvmt help methodology' prints docs/methodology.md, and
// 'pvmt help methodology road-widths' one section of it. The pages are
// embedded (package docs), so a topic is the page and never a copy of it.
package helptopic

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"charm.land/glamour/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/jcrussell/solvent-streets/docs"
	"github.com/jcrussell/solvent-streets/internal/build"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

// sectionAliases gives the sections help text points at a name short enough
// to type: page, then alias to the section's anchor.
var sectionAliases = map[string]map[string]string{
	"architecture": {
		"water-strip": "city-boundary-and-water-strip",
	},
	"configuration": {
		"cache":       "http-cache-cache",
		"environment": "finding-the-config-and-resolving-values",
		"export":      "export-and-hosting",
		"files":       "files-and-directories",
		"include":     "including-other-configs-include",
		"overpass":    "overpass-endpoint-overpass",
		"services":    "services-services-citiesfacilities",
		"snapshots":   "snapshots-and-the-config-hash",
	},
	"methodology": {
		"fire-response": "service-coverage-fire-response",
		"population":    "population-per-resident-and-per-home-figures",
		"solvency":      "solvency-metrics-streetsroads-only",
	},
	"validation": {
		"anchor": "6-how-the-cost-and-cycle-are-anchored",
	},
	"widths": {
		"sampling": "from-readings-to-a-city",
	},
}

// rootSections are sections that are also topics of their own, as
// 'pvmt help exit-codes': topic to page and anchor.
var rootSections = map[string][2]string{
	"environment": {"configuration", "finding-the-config-and-resolving-values"},
	"exit-codes":  {"troubleshooting", "exit-codes"},
}

// annotation marks a command as a help topic, with the page it prints from.
const annotation = "pvmt:helptopic"

// Is reports whether cmd is a help topic.
func Is(cmd *cobra.Command) bool { return cmd.Annotations[annotation] != "" }

// topicNames renames the page whose name a command already has.
var topicNames = map[string]string{"widths": "street-widths"}

// topicName is the topic of the page named page.
func topicName(page string) string {
	if n, ok := topicNames[page]; ok {
		return n
	}
	return page
}

// maxWidth is the widest a topic is wrapped to on a terminal.
const maxWidth = 100

// section is one heading of a page with the text under it, down to the next
// heading of its level or above.
type section struct {
	anchor, title, body string
}

// Commands returns the help topics: one per page of docs/, each with a
// subtopic per section, and the rootSections. None is runnable, so cobra
// lists them under "Additional help topics" and 'pvmt help <topic>' prints
// them.
func Commands(ios *iostreams.IOStreams) ([]*cobra.Command, error) {
	names, err := fs.Glob(docs.Pages, "*.md")
	if err != nil {
		return nil, err
	}
	var cmds []*cobra.Command
	sections := map[string]map[string]section{}
	for _, file := range names {
		page := strings.TrimSuffix(file, ".md")
		raw, err := fs.ReadFile(docs.Pages, file)
		if err != nil {
			return nil, err
		}
		cmd, secs, err := pageTopic(ios, page, string(raw))
		if err != nil {
			return nil, err
		}
		sections[page] = secs
		cmds = append(cmds, cmd)
	}
	for name, at := range rootSections {
		s, ok := sections[at[0]][at[1]]
		if !ok {
			return nil, fmt.Errorf("help topic %s: docs/%s.md has no section %q", name, at[0], at[1])
		}
		cmds = append(cmds, topic(ios, name, s.title, at[0], s.body))
	}
	sort.Slice(cmds, func(i, j int) bool { return cmds[i].Name() < cmds[j].Name() })
	return cmds, nil
}

// pageTopic is the topic of one page, with a subtopic per section under its
// anchor and its sectionAliases, and the page's sections by anchor.
func pageTopic(ios *iostreams.IOStreams, page, markdown string) (*cobra.Command, map[string]section, error) {
	title, secs := parse(markdown)
	cmd := topic(ios, topicName(page), title, page, withSections(markdown, page, secs))
	byAnchor := map[string]section{}
	aliases := map[string][]string{}
	for alias, anchor := range sectionAliases[page] {
		aliases[anchor] = append(aliases[anchor], alias)
	}
	for _, s := range secs {
		byAnchor[s.anchor] = s
		sub := topic(ios, s.anchor, s.title, page, s.body)
		sub.Aliases = aliases[s.anchor]
		cmd.AddCommand(sub)
	}
	for anchor, names := range aliases {
		if _, ok := byAnchor[anchor]; !ok {
			return nil, nil, fmt.Errorf("help topic %s %s: docs/%s.md has no section %q", page, names[0], page, anchor)
		}
	}
	return cmd, byAnchor, nil
}

// topic is a help topic named name that prints markdown, which is page's or
// a part of it.
func topic(ios *iostreams.IOStreams, name, short, page, markdown string) *cobra.Command {
	cmd := &cobra.Command{Use: name, Short: short, Annotations: map[string]string{annotation: page}}
	cmd.SetHelpFunc(func(c *cobra.Command, _ []string) {
		fmt.Fprint(c.OutOrStdout(), Render(ios, relink(dropComments(markdown), page)))
	})
	return cmd
}

// CheckArgs refuses an argument after a topic that names none of its
// sections. A topic is not runnable, so cobra answers `pvmt methodology biuld`
// with the page and exit 0; the caller runs this before executing root.
func CheckArgs(root *cobra.Command, args []string) error {
	// A path Find cannot resolve is cobra's to report when it executes.
	target, rest, _ := root.Find(args)
	if target == nil || !Is(target) {
		return nil
	}
	for _, arg := range rest {
		if !strings.HasPrefix(arg, "-") {
			return cmdutil.FlagErrorf("unknown help topic %q", target.Name()+" "+arg)
		}
	}
	return nil
}

// withSections is a page followed by the list of its sections' topics.
func withSections(markdown, page string, secs []section) string {
	if len(secs) == 0 {
		return markdown
	}
	var b strings.Builder
	b.WriteString(strings.TrimRight(markdown, "\n"))
	b.WriteString("\n\n---\n\nOne section of this page: `pvmt help " + topicName(page) + " <section>`.\n\n")
	for _, s := range secs {
		name := s.anchor
		for alias, anchor := range sectionAliases[page] {
			if anchor == s.anchor {
				name = alias
			}
		}
		fmt.Fprintf(&b, "- `%s`: %s\n", name, s.title)
	}
	return b.String()
}

// Render formats markdown for ios: on a terminal, styled and wrapped to its
// width; anywhere else as it is written, which is what a pipe or a file
// wants.
func Render(ios *iostreams.IOStreams, markdown string) string {
	if !ios.IsTTY() {
		return markdown
	}
	style := "notty"
	if ios.IsColorEnabled() {
		style = "light"
		if lipgloss.HasDarkBackground(os.Stdin, os.Stdout) {
			style = "dark"
		}
	}
	width := 80
	if w, _, err := term.GetSize(os.Stdout.Fd()); err == nil && w > 0 {
		width = min(w, maxWidth)
	}
	r, err := glamour.NewTermRenderer(glamour.WithStandardStyle(style), glamour.WithWordWrap(width))
	if err != nil {
		return markdown
	}
	out, err := r.Render(markdown)
	if err != nil {
		return markdown
	}
	return out
}

var (
	heading = regexp.MustCompile(`^(#{1,3}) +(.+?)\s*$`)
	link    = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
)

// parse returns a page's title, its first heading, and its sections: the
// level-two and level-three headings, each with the text under it.
func parse(markdown string) (title string, secs []section) {
	type open struct {
		level, at int
		lines     []string
	}
	var stack []open
	closeTo := func(level int) {
		for len(stack) > 0 && stack[len(stack)-1].level >= level {
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			secs[top.at].body = strings.Join(top.lines, "\n") + "\n"
		}
	}
	fenced := false
	for line := range strings.SplitSeq(markdown, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
		}
		if m := heading.FindStringSubmatch(line); m != nil && !fenced {
			if level := len(m[1]); level > 1 {
				closeTo(level)
				stack = append(stack, open{level: level, at: len(secs)})
				secs = append(secs, section{anchor: Anchor(m[2]), title: plain(m[2])})
			} else if title == "" {
				title = plain(m[2])
			}
		}
		for i := range stack {
			stack[i].lines = append(stack[i].lines, line)
		}
	}
	closeTo(0)
	return title, secs
}

// plain is a heading without its Markdown code marks.
func plain(title string) string { return strings.ReplaceAll(title, "`", "") }

// Anchor is the anchor GitHub gives a heading: lowercased, spaces to
// hyphens, everything but letters, digits, hyphens and underscores dropped.
func Anchor(title string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// dropComments removes the lines of markdown that are an HTML comment and
// nothing else, with the blank line after one that a blank line precedes:
// such a comment is for whoever edits the page, not for its reader.
func dropComments(markdown string) string {
	lines := strings.Split(markdown, "\n")
	out := make([]string, 0, len(lines))
	skipBlank := false
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "<!--") && strings.HasSuffix(t, "-->") {
			skipBlank = len(out) > 0 && out[len(out)-1] == ""
			continue
		}
		if skipBlank && t == "" {
			skipBlank = false
			continue
		}
		skipBlank = false
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// relink rewrites the links of a page for a reader with no repository
// beside them. A link within the page keeps only its text. A link to
// another page becomes that page's topic. Any other relative link (the
// examples, CONTRIBUTING.md) becomes its address on GitHub at this build's
// ref.
func relink(markdown, page string) string {
	return link.ReplaceAllStringFunc(markdown, func(l string) string {
		m := link.FindStringSubmatch(l)
		text, target := m[1], m[2]
		if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") {
			return l
		}
		file, anchor, _ := strings.Cut(target, "#")
		if file == "" {
			return text
		}
		if other, ok := strings.CutSuffix(file, ".md"); ok && !strings.Contains(other, "/") {
			if other == page {
				return text
			}
			ref := cmdutil.HelpTopic(topicName(other), "")
			if strings.EqualFold(text, other) {
				return ref
			}
			return text + " (" + ref + ")"
		}
		url := build.RepoURL + "/blob/" + build.RepoRef(build.Current().Version) + "/" + path.Join("docs", file)
		if anchor != "" {
			url += "#" + anchor
		}
		return "[" + text + "](" + url + ")"
	})
}
