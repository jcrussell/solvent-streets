package digest

import "testing"

// TestWriter: the encoding is pinned, since databases hold digests written by
// it; and field boundaries count, so moving bytes between fields moves the
// digest.
func TestWriter(t *testing.T) {
	sum := func(fields ...string) string {
		w := New()
		for _, f := range fields {
			w.Field(f)
		}
		return w.Sum()
	}
	if got, want := sum("ab", "c"), "601d5476e2ccfe2c87a2bba7a322659734a05749d5b5aa781f513e4912db0d5f"; got != want {
		t.Errorf("digest = %s, want %s", got, want)
	}
	if sum("ab", "c") == sum("a", "bc") {
		t.Error("moving a byte between fields left the digest as it was")
	}
}
