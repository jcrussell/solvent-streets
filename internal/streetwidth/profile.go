package streetwidth

import (
	"context"
	"image"
	"math"
)

// A Profile is a crop reduced to the grid a program measures on: one transect
// across the street per meter along it, each cut into quarter-meter cells.
// Transect 0 is the top of the crop and cell 0 its left edge, so a cell's
// position across the street is ruler meters, as a Measurement's are.
const (
	ProfileTransects  = 48
	ProfileCells      = 192
	ProfileCellMeters = CropMeters / ProfileCells
)

// Profile is the transect grid of one crop.
type Profile struct {
	// Cells holds each cell's mean color, in the crop's own bands: for a
	// color-infrared source that is near-infrared, red, green.
	Cells [ProfileTransects][ProfileCells][3]uint8
	// LineM is where the street's mapped line crosses each transect, in ruler
	// meters; NaN where it does not cross inside the crop.
	LineM [ProfileTransects]float64
	// OthersM is where the other mapped carriageways cross each transect
	// while running within 30 degrees of the street's direction: the opposite
	// roadway of a divided street, not a side street.
	OthersM [ProfileTransects][]float64
	// Street holds what the sample's tags say of the street, in
	// streetFeatures order (StreetValues); NaN where they say nothing.
	Street [StreetFeatureCount]float64
}

// The places a cell's color is taken at: profileAcross by profileAlong of
// them, evenly through the cell, each the imagery between its four nearest
// pixels. A cell is a quarter meter across the street and a meter along it,
// and a tile pixel of the zoom the reader works at is about 0.2 m of 0.6 m
// imagery, so ten places take in every pixel a cell covers. Taking a
// hundred, as the reader was fitted, leaves 93% of cells the same and the
// rest one level of 255 off, and moves a point's reading by 5 cm (root mean
// square, no lean, over 1,000 points of two cities).
const (
	profileAcross = 2
	profileAlong  = 5
)

// MakeProfile returns the transect grid of s's crop from tiles at zoom.
func MakeProfile(ctx context.Context, fetch TileFetcher, zoom int, s Sample) (Profile, error) {
	mosaic, err := tileMosaic(ctx, fetch, zoom, s)
	if err != nil {
		return Profile{}, err
	}
	return profileOf(mosaic, s, zoom), nil
}

// profileOf reduces the mosaic of s's tiles to the transect grid of its
// crop.
func profileOf(mosaic *image.RGBA, s Sample, zoom int) Profile {
	p := Profile{Street: StreetValues(s)}
	f := newFrame(s, zoom)
	for t := range ProfileTransects {
		for c := range ProfileCells {
			p.Cells[t][c] = cellMean(mosaic, f, t, c)
		}
	}
	p.LineM = lineM(f, s)
	for t := range ProfileTransects {
		for _, other := range s.Others {
			p.OthersM[t] = append(p.OthersM[t], crossings(f, other, transectRow(t), twinMaxDegrees)...)
		}
	}
	return p
}

// cellMean is the mean color of f's crop over cell c of transect t.
func cellMean(mosaic *image.RGBA, f frame, t, c int) [3]uint8 {
	const (
		down   = CropPixels / ProfileTransects
		across = CropPixels / ProfileCells
	)
	var sum [3]float64
	for j := range profileAlong {
		py := float64(t*down) + (float64(j)+0.5)*down/profileAlong
		for i := range profileAcross {
			px := float64(c*across) + (float64(i)+0.5)*across/profileAcross
			v := mosaicAt(mosaic, f, px, py)
			for b := range sum {
				sum[b] += v[b]
			}
		}
	}
	var mean [3]uint8
	for b := range sum {
		mean[b] = uint8(sum[b] / (profileAcross * profileAlong))
	}
	return mean
}

// crossings returns where line (lon/lat degrees) crosses crop row y, in ruler
// meters, counting only the segments within maxDegrees of straight up the
// crop.
func crossings(f frame, line [][2]float64, y, maxDegrees float64) []float64 {
	var out []float64
	for i := 1; i < len(line); i++ {
		ax, ay := f.crop(MercatorPixel(line[i-1][0], line[i-1][1], f.zoom))
		bx, by := f.crop(MercatorPixel(line[i][0], line[i][1], f.zoom))
		if (ay-y)*(by-y) > 0 || ay == by {
			continue
		}
		if math.Atan2(math.Abs(bx-ax), math.Abs(by-ay))*180/math.Pi > maxDegrees {
			continue
		}
		x := ax + (y-ay)/(by-ay)*(bx-ax)
		if x < 0 || x > CropPixels {
			continue
		}
		out = append(out, x*MetersPerPixel)
	}
	return out
}

// lineM is where s's line crosses each transect of frame f.
func lineM(f frame, s Sample) [ProfileTransects]float64 {
	var out [ProfileTransects]float64
	for t := range ProfileTransects {
		out[t] = math.NaN()
		// A line that doubles back crosses twice: the street is the crossing
		// nearest the crop's center column.
		for _, x := range crossings(f, s.Line, transectRow(t), 90) {
			if math.IsNaN(out[t]) || math.Abs(x-CropMeters/2) < math.Abs(out[t]-CropMeters/2) {
				out[t] = x
			}
		}
	}
	return out
}

// transectRow is the crop row, in pixels, through the middle of transect t.
func transectRow(t int) float64 {
	return (float64(t) + 0.5) * CropPixels / ProfileTransects
}
