package export

import (
	"os"
	"strings"
	"testing"
)

// TestResourceColors_AreTheThemesLightValues: the colors meta.json publishes
// are the ones the pages draw with, which the theme holds.
func TestResourceColors_AreTheThemesLightValues(t *testing.T) {
	css, err := os.ReadFile("templates/common.css")
	if err != nil {
		t.Fatal(err)
	}
	light, _, found := strings.Cut(string(css), `:root[data-theme="dark"]`)
	if !found {
		t.Fatal("common.css has no dark theme block")
	}
	for name, color := range ResourceColors {
		if want := "--res-" + name + ": " + color + ";"; !strings.Contains(light, want) {
			t.Errorf("the light theme lacks %q", want)
		}
	}
}
