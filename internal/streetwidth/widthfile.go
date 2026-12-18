package streetwidth

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
)

// A city's width file: one row a street, what 'pvmt widths import' stores
// (through 'pvmt attributes import', which reads the id, width and
// represented_length_m columns by name; a file written before v0.6.0 was
// tagged calls the last represents). A sampled city's file has the columns of
// sampleWidthHeader; a city read in full has those of fullWidthHeader, with
// no basis or represented_length_m column, since every street of it is one of the
// streets to read and stands for its own length.
const (
	widthColID         = "id"
	widthColClass      = "class"
	widthColName       = "name"
	widthColOneway     = "oneway"
	widthColWidth      = "width"
	widthColRepresents = "represented_length_m"
	widthColBasis      = "basis"
)

var (
	sampleWidthHeader = []string{widthColID, widthColClass, widthColName, widthColOneway, widthColWidth, widthColRepresents, widthColBasis}
	fullWidthHeader   = []string{widthColID, widthColClass, widthColName, "length_m", "lanes", widthColOneway, "width_tag",
		"infer_width_m", "lon", "lat", widthColWidth, "lanes_seen", "windows", "windows_kept"}
)

// The bases of a street in a width file.
const (
	// BasisSample is a street of the streets to read: the sample's, or
	// every street's of a city read in full, whose file has no basis column.
	BasisSample = "sample"
	// BasisIncidental is a street outside a sample read from the imagery
	// fetched for it (see Incidental).
	BasisIncidental = "incidental"
	// basisIncidentalOld is BasisIncidental as runs before v0.6.0 was
	// tagged wrote it; a width file read with it says BasisIncidental.
	basisIncidentalOld = "harvest"
)

// ErrNotWidthFile is a file without the columns every width file has: id,
// class and width.
var ErrNotWidthFile = errors.New("not a width file: it has no id, class or width column")

// A WidthStreet is one street of a width file, its fields as written.
type WidthStreet struct {
	ID, Class, Name, Oneway string
	// Width is in meters; empty where the reader abstained.
	Width string
	// Basis is BasisSample or BasisIncidental.
	Basis string
}

// A WidthFile is a city's width file as read: its rows as they are, to be
// written again, and its streets.
type WidthFile struct {
	header  []string
	records [][]string
	width   int // the width column's index
	Streets []WidthStreet
}

// ReadWidthFile reads the width file at path. A file without the id, class
// and width columns is ErrNotWidthFile.
func ReadWidthFile(path string) (*WidthFile, error) {
	f, err := readFile(path, readWidthFile)
	if err != nil {
		return nil, err
	}
	return f, nil
}

func readWidthFile(r io.Reader) (*WidthFile, error) {
	recs, err := csv.NewReader(r).ReadAll()
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 {
		return nil, errors.New("empty file")
	}
	header := recs[0]
	col := func(name string) int { return slices.Index(header, name) }
	id, class, width := col(widthColID), col(widthColClass), col(widthColWidth)
	if id < 0 || class < 0 || width < 0 {
		return nil, ErrNotWidthFile
	}
	field := func(rec []string, i int) string {
		if i < 0 {
			return ""
		}
		return rec[i]
	}
	name, oneway, basis := col(widthColName), col(widthColOneway), col(widthColBasis)
	f := &WidthFile{header: header, records: recs[1:], width: width, Streets: make([]WidthStreet, len(recs)-1)}
	for i, rec := range f.records {
		f.Streets[i] = WidthStreet{ID: rec[id], Class: rec[class], Name: field(rec, name), Oneway: field(rec, oneway),
			Width: rec[width], Basis: field(rec, basis)}
		switch {
		case basis < 0:
			f.Streets[i].Basis = BasisSample
		case f.Streets[i].Basis == basisIncidentalOld:
			f.Streets[i].Basis = BasisIncidental
		}
	}
	return f, nil
}

// ByID is the file's streets by street id.
func (f *WidthFile) ByID() map[string]WidthStreet {
	out := make(map[string]WidthStreet, len(f.Streets))
	for _, s := range f.Streets {
		out[s.ID] = s
	}
	return out
}

// Write writes the file as it was read, but for widths Blank emptied.
func (f *WidthFile) Write(w io.Writer) error {
	cw := csv.NewWriter(w)
	_ = cw.Write(f.header) // cw.Error says if a write failed
	_ = cw.WriteAll(f.records)
	return cw.Error()
}

// Blank returns a copy of f with the width of each street blank reports
// true for emptied, and how many widths it emptied.
func (f *WidthFile) Blank(blank func(id string) bool) (*WidthFile, int) {
	out := &WidthFile{header: f.header, width: f.width, records: make([][]string, len(f.records)), Streets: slices.Clone(f.Streets)}
	n := 0
	for i, rec := range f.records {
		out.records[i] = rec
		if s := f.Streets[i]; s.Width != "" && blank(s.ID) {
			out.records[i] = slices.Clone(rec)
			out.records[i][f.width], out.Streets[i].Width = "", ""
			n++
		}
	}
	return out, n
}

// Counts are the file's streets to read, those of them with a width, the
// incidental streets, and the streets written more than once.
func (f *WidthFile) Counts() (streets, read, incidental, twice int) {
	seen := map[string]bool{}
	for _, s := range f.Streets {
		if seen[s.ID] {
			twice++
		}
		seen[s.ID] = true
		switch {
		case s.Basis != BasisSample:
			incidental++
		case s.Width != "":
			streets++
			read++
		default:
			streets++
		}
	}
	return streets, read, incidental, twice
}

// Faults are the ways the file differs from its city's row of the status
// table; none for the file the row describes.
func (f *WidthFile) Faults(row CityRow) []string {
	var out []string
	streets, read, incidental, twice := f.Counts()
	if twice > 0 {
		out = append(out, fmt.Sprintf("%s: %d streets written twice", row.Slug, twice))
	}
	if streets != row.Streets || read != row.StreetsRead || incidental != row.Incidental {
		out = append(out, fmt.Sprintf("%s: its file has %d streets, %d read and %d incidental; its row says %d, %d and %d",
			row.Slug, streets, read, incidental, row.Streets, row.StreetsRead, row.Incidental))
	}
	return out
}

// Widths outside ExtremeLowM to ExtremeHighM are looked at before a run is
// stored ('pvmt widths review'), and 'pvmt widths import' holds a city that
// has one no decision has been made of (docs/widths.md).
const ExtremeLowM, ExtremeHighM = 3.5, 25.0

// Extremes are the file's streets whose width is outside ExtremeLowM to
// ExtremeHighM.
func (f *WidthFile) Extremes() []WidthStreet {
	var out []WidthStreet
	for _, s := range f.Streets {
		if w, err := strconv.ParseFloat(s.Width, 64); err == nil && (w < ExtremeLowM || w > ExtremeHighM) {
			out = append(out, s)
		}
	}
	return out
}

// sampleWidthRecord is a sampled city's row of a street: s's, with its width
// and represents as written and its basis.
func sampleWidthRecord(s Sample, width, represents, basis string) []string {
	return []string{s.ID, s.Class, s.Name, s.Oneway, width, represents, basis}
}

// fullWidthRecord is the row of a city read in full of the street c, with
// its width as written and its points read and kept.
func fullWidthRecord(c Candidate, width string, sw StreetWidth) []string {
	return []string{
		c.ID, c.Class, c.Name, strconv.FormatFloat(c.LengthM, 'f', 1, 64), c.Lanes, c.Oneway, c.WidthTag,
		strconv.FormatFloat(c.InferWidthM, 'f', 2, 64), strconv.FormatFloat(c.Lon, 'f', 7, 64),
		strconv.FormatFloat(c.Lat, 'f', 7, 64), width, "", strconv.Itoa(sw.Windows), strconv.Itoa(sw.Kept),
	}
}
