package streetwidth

import (
	"strings"
	"testing"
)

// The page names each street with its written width and labels each point
// with what the reader made of it; a point with no true-color crop has no
// second row.
func TestWriteReviewPage(t *testing.T) {
	streets := []ReviewStreet{
		{Slug: "a-ca", ID: "osm:way:1", Class: "residential", Name: "Oak <Street>", Basis: "sample", Width: "31.20", TrueColor: true,
			Points: []ReviewPoint{{Crop: "c1", Infrared: "cir/a-ca__c1.jpg", TrueColor: "rgb/a-ca__c1.jpg", Label: "31.2 m, confidence 5.0"}}},
		{Slug: "a-ca", ID: "osm:way:2", Class: "tertiary", Basis: "incidental",
			Points: []ReviewPoint{{Crop: "c2", Infrared: "cir/a-ca__c2.jpg", Label: "9.0 m, confidence 1.0, dropped", Dropped: true}}},
	}
	var b strings.Builder
	if err := WriteReviewPage(&b, "trial", 3.094, streets); err != nil {
		t.Fatal(err)
	}
	page := b.String()
	for _, want := range []string{"Run trial: 2 streets", "under confidence 3.09", "Oak &lt;Street&gt;", "street width 31.20 m: osm:way:1",
		"(no name)", "street width none: osm:way:2", `src="rgb/a-ca__c1.jpg"`, `class="dropped">9.0 m, confidence 1.0, dropped`} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Count(page, `class="row"`) != 3 {
		t.Errorf("page has %d rows of crops, want 3: two of the first street, one of the second", strings.Count(page, `class="row"`))
	}
}

func TestSpread(t *testing.T) {
	ten := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	if got := spread(ten, 4); len(got) != 4 || got[0] != 0 || got[1] != 2 || got[2] != 5 || got[3] != 7 {
		t.Errorf("spread(10, 4) = %v, want 0 2 5 7", got)
	}
	if got := spread(ten[:3], 8); len(got) != 3 {
		t.Errorf("spread(3, 8) = %v, want all three", got)
	}
}
