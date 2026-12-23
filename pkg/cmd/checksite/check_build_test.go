package checksite

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

func TestCheckSite_BuiltBy(t *testing.T) {
	const want = "v0.6.0-57-gabc1234"
	page := func(version string) string {
		return `<html><head><meta name="generator" content="pvmt ` + version + `"></head></html>`
	}
	tests := []struct {
		name, index, builtBy string
		ok                   bool
	}{
		{"the version asked for", page(want), want, true},
		{"uncommitted changes", page(want + "-dirty"), want, false},
		{"an older commit", page("v0.6.0-50-g1234567"), want, false},
		{"no stamp", `<html></html>`, want, false},
		{"not asked", page("v0.6.0-50-g1234567"), "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := buildValidRootSite(t)
			writeFile(t, filepath.Join(dir, "index.html"), tt.index)
			ios, _, out, _ := iostreams.Test()
			err := runCheckSite(context.Background(), &Options{
				IO: ios, Dir: dir, BuiltBy: tt.builtBy, Now: testNow, Assets: testAssetsLoader(t),
			})
			if (err == nil) != tt.ok {
				t.Errorf("err = %v, want ok %v\n%s", err, tt.ok, out)
			}
			if fails := find(out.String(), "FAIL", chkBuild); (len(fails) == 0) != tt.ok {
				t.Errorf("build failures = %+v, want ok %v", fails, tt.ok)
			}
		})
	}
}
