package streetwidth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/digest"
	"github.com/jcrussell/solvent-streets/internal/fsutil"
)

// drawnFile, in a city's work directory, says what its streets were drawn
// from.
const drawnFile = "drawn.json"

// Drawn is what a city's streets were drawn from: enough to draw the same
// points again, and to know when that can no longer be done.
type Drawn struct {
	// Roads names the stored roads the draw read (RoadsDigest).
	Roads string `json:"roads"`
	// Draw names the points of the draw of every street (DrawDigest), the
	// incidental's included, under the crop names the readings are kept by.
	// Empty in the stored run 2026-12-05, which did not record it (see
	// sameDraw).
	Draw string `json:"draw,omitempty"`
}

// DrawDigest names the points samples, in order: each one's crop name,
// street and place, to the precision a samples file keeps them. Two draws
// with the same digest put every crop name on the same point.
func DrawDigest(samples []Sample) string {
	w := digest.New()
	for _, s := range samples {
		for _, f := range []string{s.Crop, s.ID, formatCoord(s.Lon), formatCoord(s.Lat), formatBearing(s.Bearing)} {
			w.Field(f)
		}
	}
	return w.Sum()[:16]
}

// ErrRoadsChanged says a city's stored roads are not the ones its run drew
// its streets from: it was ingested again since.
var ErrRoadsChanged = errors.New("the city's stored roads have changed since the run drew its streets")

// RoadsDigest names the stored roads of the city named name: it changes
// when a road is added, dropped, moved or tagged anew (db.RootStore.CityRoadsDigest).
func RoadsDigest(ctx context.Context, roads Roads, name string) (string, error) {
	digest, err := roads.CityRoadsDigest(ctx, config.Slugify(name))
	if err != nil {
		return "", err
	}
	return digest[:16], nil
}

func writeDrawn(work string, d Drawn) error {
	return fsutil.WriteFileFunc(filepath.Join(work, drawnFile), resultPerm, func(w io.Writer) error { return json.NewEncoder(w).Encode(d) })
}

// ReadDrawn reads what the city whose work directory is work was drawn
// from. A city of the run corpus-v3, kept to go back to, has no such file:
// it reports false, and the caller cannot tell whether the roads have
// changed.
func ReadDrawn(work string) (Drawn, bool, error) {
	b, err := os.ReadFile(filepath.Join(work, drawnFile))
	if errors.Is(err, os.ErrNotExist) {
		return Drawn{}, false, nil
	}
	if err != nil {
		return Drawn{}, false, err
	}
	var d Drawn
	if err := json.Unmarshal(b, &d); err != nil {
		return Drawn{}, false, fmt.Errorf("%s: %w", filepath.Join(work, drawnFile), err)
	}
	return d, true, nil
}
