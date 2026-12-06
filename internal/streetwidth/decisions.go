package streetwidth

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/fsutil"
)

// A run's review decisions (Layout.Decisions): what someone who looked at a
// street's crops decided of its width. A width file is never edited: it
// stays what the reader read, and 'pvmt widths import' leaves out the
// widths decided against.
const (
	// DecideKeep stores the width as read.
	DecideKeep = "keep"
	// DecideBlank stores none for the street, which compute then fills as
	// it fills any street not read.
	DecideBlank = "blank"
)

var decisionsHeader = []string{"slug", "id", "decision", "note"}

// A Decision is what was decided of one street's width: DecideKeep or
// DecideBlank, and the reviewer's note.
type Decision struct{ Decision, Note string }

// Decisions are a run's, by city slug and street id.
type Decisions map[string]map[string]Decision

// ReadDecisions reads the run's decisions; none for a run with no file.
func ReadDecisions(l Layout) (Decisions, error) {
	out := Decisions{}
	f, err := os.Open(l.Decisions())
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // a file that was only read
	if err := out.Merge(f, l.Decisions()); err != nil {
		return nil, err
	}
	return out, nil
}

// Merge adds the decisions of a CSV with slug, id and decision columns, and
// a note column if it has one; name says which file it is. A row with no
// decision is passed over: a list of streets not all of which are decided
// yet.
func (d Decisions) Merge(r io.Reader, name string) error {
	recs, err := csv.NewReader(r).ReadAll()
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if len(recs) == 0 {
		return fmt.Errorf("%s: empty file", name)
	}
	col := func(name string) int { return slices.Index(recs[0], name) }
	slug, id, dec, note := col("slug"), col("id"), col("decision"), col("note")
	if slug < 0 || id < 0 || dec < 0 {
		return fmt.Errorf("%s: want slug, id and decision columns", name)
	}
	for _, rec := range recs[1:] {
		what := strings.TrimSpace(rec[dec])
		if what == "" {
			continue
		}
		n := ""
		if note >= 0 {
			n = rec[note]
		}
		if err := d.Set(rec[slug], rec[id], what, n); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

// Set records the decision what, with its note, of the street id of the
// city slug.
func (d Decisions) Set(slug, id, what, note string) error {
	if what != DecideKeep && what != DecideBlank {
		return fmt.Errorf("%s of %s: decision %q is neither %s nor %s", id, slug, what, DecideKeep, DecideBlank)
	}
	if d[slug] == nil {
		d[slug] = map[string]Decision{}
	}
	d[slug][id] = Decision{what, note}
	return nil
}

// Write writes the decisions as the run's, in slug and id order.
func (d Decisions) Write(l Layout) error {
	return fsutil.WriteFileFunc(l.Decisions(), resultPerm, func(w io.Writer) error {
		cw := csv.NewWriter(w)
		_ = cw.Write(decisionsHeader) // cw.Error says if a write failed
		for _, slug := range slices.Sorted(maps.Keys(d)) {
			for _, id := range slices.Sorted(maps.Keys(d[slug])) {
				_ = cw.Write([]string{slug, id, d[slug][id].Decision, d[slug][id].Note})
			}
		}
		cw.Flush()
		return cw.Error()
	})
}

// Undecided are the streets of the city slug among streets that no decision
// has been made of.
func (d Decisions) Undecided(slug string, streets []WidthStreet) []WidthStreet {
	var out []WidthStreet
	for _, s := range streets {
		if _, ok := d[slug][s.ID]; !ok {
			out = append(out, s)
		}
	}
	return out
}

// Blanked is the width file f of the city slug with the width of every
// street decided against left empty, and how many widths that left out.
func (d Decisions) Blanked(slug string, f *WidthFile) (*WidthFile, int) {
	return f.Blank(func(id string) bool { return d[slug][id].Decision == DecideBlank })
}
