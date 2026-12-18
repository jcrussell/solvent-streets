package streetwidth

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// A width file is read as the run wrote it, a sampled city's and one read
// in full alike, and written back unchanged but for the widths blanked.
func TestWidthFile(t *testing.T) {
	var sampled bytes.Buffer
	samples := []Sample{{ID: "w1", Class: "residential", Name: "A Street"}, {ID: "w2", Class: "primary", Name: "B Street", Oneway: "yes"}}
	widths := map[string]StreetWidth{"w1": {Width: 30.5, Kept: 2}}
	incidental := Incidental{Samples: []Sample{{ID: "w3", Class: "tertiary"}}, Widths: map[string]StreetWidth{"w3": {Width: 3.2, Kept: 2}}, MinKept: 2}
	if _, _, _, err := WriteSampleWidths(&sampled, samples, nil, widths, incidental); err != nil {
		t.Fatal(err)
	}
	var full bytes.Buffer
	if _, _, err := WriteFullWidths(&full, []Candidate{{ID: "w1", Class: "residential"}, {ID: "w2", Class: "residential"}},
		map[string]StreetWidth{"w2": {Width: 9, Kept: 1, Windows: 3}}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	read := func(name string, body []byte) *WidthFile {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := ReadWidthFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}

	s := read("sampled.csv", sampled.Bytes())
	want := []WidthStreet{
		{ID: "w1", Class: "residential", Name: "A Street", Width: "30.50", Basis: BasisSample},
		{ID: "w2", Class: "primary", Name: "B Street", Oneway: "yes", Basis: BasisSample},
		{ID: "w3", Class: "tertiary", Width: "3.20", Basis: BasisIncidental},
	}
	if !reflect.DeepEqual(s.Streets, want) {
		t.Errorf("streets = %+v, want %+v", s.Streets, want)
	}
	if n, r, h, twice := s.Counts(); n != 2 || r != 1 || h != 1 || twice != 0 {
		t.Errorf("counts %d, %d, %d, %d; want 2 streets, 1 read, 1 incidental", n, r, h, twice)
	}
	if faults := s.Faults(CityRow{Slug: "x", Streets: 2, StreetsRead: 1, Incidental: 1}); len(faults) != 0 {
		t.Errorf("faults %v against the row the file is of", faults)
	}
	if faults := s.Faults(CityRow{Slug: "x", Streets: 2, StreetsRead: 2, Incidental: 1}); len(faults) != 1 {
		t.Errorf("faults %v, want the read count named", faults)
	}
	if got := s.Extremes(); len(got) != 2 || got[0].ID != "w1" || got[1].ID != "w3" {
		t.Errorf("extremes %+v, want w1 (over 25 m) and w3 (under 3.5 m)", got)
	}
	blanked, n := s.Blank(func(id string) bool { return id == "w1" || id == "w2" })
	var out bytes.Buffer
	if err := blanked.Write(&out); err != nil {
		t.Fatal(err)
	}
	if n != 1 || out.String() != strings.Replace(sampled.String(), "30.50", "", 1) || s.Streets[0].Width != "30.50" {
		t.Errorf("blanked %d, wrote\n%s\nwant w1's width alone left out, and the file read unchanged", n, out.String())
	}

	f := read("full.csv", full.Bytes())
	if n, r, h, _ := f.Counts(); n != 2 || r != 1 || h != 0 || f.Streets[1].Basis != BasisSample || f.ByID()["w2"].Width != "9.00" {
		t.Errorf("a city read in full: %+v; want both streets of the streets to read, w2 read", f.Streets)
	}

	// A file written before v0.6.0 was tagged calls the incidental streets
	// "harvest".
	old := read("old.csv", bytes.Replace(sampled.Bytes(), []byte(","+BasisIncidental+"\n"), []byte(",harvest\n"), 1))
	if !reflect.DeepEqual(old.Streets, want) {
		t.Errorf("a file with basis harvest: streets = %+v, want %+v", old.Streets, want)
	}

	path := filepath.Join(dir, "other.csv")
	if err := os.WriteFile(path, []byte("crop,left_m\nc1,2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadWidthFile(path); !errors.Is(err, ErrNotWidthFile) {
		t.Errorf("a readings file: err = %v, want ErrNotWidthFile", err)
	}
}

// Decisions merge from a list whose undecided rows are passed over, refuse
// a decision that is neither keep nor blank, and are written in order.
func TestDecisions(t *testing.T) {
	d := Decisions{}
	list := "slug,id,class,decision,note\nb-city,w2,residential,blank,a lot\na-city,w9,primary,,\na-city,w1,primary, keep ,\n"
	if err := d.Merge(strings.NewReader(list), "list.csv"); err != nil {
		t.Fatal(err)
	}
	want := Decisions{"a-city": {"w1": {DecideKeep, ""}}, "b-city": {"w2": {DecideBlank, "a lot"}}}
	if !reflect.DeepEqual(d, want) {
		t.Errorf("decisions %v, want %v", d, want)
	}
	if err := d.Merge(strings.NewReader("slug,id,decision\na-city,w1,maybe\n"), "list.csv"); err == nil {
		t.Error("a decision of maybe was taken")
	}
	l := Layout{Dir: t.TempDir(), Run: "r"}
	if err := os.MkdirAll(l.RunDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := d.Write(l); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(l.Decisions()); err != nil || string(got) != "slug,id,decision,note\na-city,w1,keep,\nb-city,w2,blank,a lot\n" {
		t.Errorf("wrote %q, %v", got, err)
	}
	back, err := ReadDecisions(l)
	if err != nil || !reflect.DeepEqual(back, d) {
		t.Errorf("read back %v, %v; want %v", back, err, d)
	}
	if open := d.Undecided("a-city", []WidthStreet{{ID: "w1"}, {ID: "w7"}}); len(open) != 1 || open[0].ID != "w7" {
		t.Errorf("undecided %+v, want w7", open)
	}
}
