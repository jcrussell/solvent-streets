// Package docs embeds the documentation pages, so that 'pvmt help <page>'
// prints the page itself and a fact keeps its one home.
package docs

import "embed"

// Pages holds every page of this directory, by file name ("widths.md").
//
//go:embed *.md
var Pages embed.FS
