package attrimport

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/featattr"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

func widthDef(t *testing.T) featattr.Def {
	t.Helper()
	def, ok := featattr.Lookup(resource.TypeRoads, featattr.Width)
	if !ok {
		t.Fatal("no width attribute of roads")
	}
	return def
}

// TestParse: measurements are read from any column order, unmeasured and
// filled rows are counted and skipped, and a row's own date beats the
// default.
func TestParse(t *testing.T) {
	csv := "\ufeffwidth,id,method,observed,represents\n" +
		"9.5,w1,read,2023-07-02,120\n" +
		",w2,,,\n" +
		"8,w3,name,,\n" +
		"11,w4,,,\n"
	observed := time.Date(2024, 5, 15, 0, 0, 0, 0, time.UTC)
	got, err := Parse(strings.NewReader(csv), widthDef(t), "  reader v3 ", observed)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got.Rows) != 2 || got.Empty != 1 || got.Filled != 1 {
		t.Fatalf("parsed %+v, want 2 rows, 1 empty and 1 filled", got)
	}
	first, second := got.Rows[0], got.Rows[1]
	if first.FeatureID != "w1" || first.Value != 9.5 || first.Source != "reader v3" || first.ObservedAt.Format(DateLayout) != "2023-07-02" ||
		first.Represents == nil || *first.Represents != 120 {
		t.Errorf("first row %+v, want w1 at 9.5 m from reader v3, observed 2023-07-02, standing for 120 m", first)
	}
	if second.FeatureID != "w4" || !second.ObservedAt.Equal(observed) || second.Represents != nil {
		t.Errorf("second row %+v, want w4 observed on the default date", second)
	}
	if RepresentsCount(got.Rows) != 1 {
		t.Errorf("RepresentsCount = %d, want 1", RepresentsCount(got.Rows))
	}
}

// TestParse_Refusals: a file that cannot be stored whole is refused, naming
// the line.
func TestParse_Refusals(t *testing.T) {
	observed := time.Date(2024, 5, 15, 0, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct{ csv, want string }{
		"no id column":    {"width\n9\n", "the header needs the columns id and width"},
		"out of range":    {"id,width\nw1,900\n", "line 2"},
		"an id twice":     {"id,width\nw1,9\nw1,10\n", "line 3: id w1 is already on line 2"},
		"no measurement":  {"id,width\nw1,\n", "no row holds a measurement"},
		"a bad represent": {"id,width,represents\nw1,9,inf\n", `represents "inf"`},
	} {
		if _, err := Parse(strings.NewReader(tc.csv), widthDef(t), "test", observed); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error saying %q", name, err, tc.want)
		}
	}
	if _, err := Parse(strings.NewReader("id,width\nw1,9\n"), widthDef(t), "test", time.Time{}); !errors.Is(err, ErrNoObservedDate) {
		t.Errorf("no observed column or date: %v, want ErrNoObservedDate", err)
	}
}

// TestMatchedAndReplace: the values that are stored features are counted,
// and replacing them reports a change only when what is stored changes.
func TestMatchedAndReplace(t *testing.T) {
	ctx := context.Background()
	root, err := db.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	_, store, err := db.CityStore(ctx, root, "testville", "Testville", "test")
	if err != nil {
		t.Fatal(err)
	}
	line := `{"type":"LineString","coordinates":[[-121.77,37.68],[-121.76,37.68]]}`
	if err := store.UpsertFeatures(ctx, resource.TypeRoads, []db.Feature{
		{ID: "w1", Tags: map[string]string{"highway": "residential"}, GeometryJSON: line, SourceAPI: "overpass"},
	}, nil); err != nil {
		t.Fatal(err)
	}
	values, err := Parse(strings.NewReader("id,width\nw1,9\ngone,10\n"), widthDef(t), "test", time.Date(2024, 5, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := Matched(ctx, store, resource.TypeRoads, values.Rows); err != nil || n != 1 {
		t.Errorf("Matched = %d, %v; want 1", n, err)
	}
	for i, want := range []bool{true, false} {
		changed, err := Replace(ctx, store, widthDef(t), values.Rows)
		if err != nil || changed != want {
			t.Errorf("replace %d: changed %v, %v; want %v", i+1, changed, err, want)
		}
	}
}
