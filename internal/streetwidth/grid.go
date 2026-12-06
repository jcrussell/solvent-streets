package streetwidth

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// A grid directory holds the profiles of a set of crops, as ProfileCached
// writes them and a reader reads them: grid.u8 is the cells, one profile
// after another in the order of index.csv (ProfileTransects transects of
// ProfileCells cells of three bands, a byte each), and index.csv names each
// profile's crop, where the mapped lines cross each transect and the
// street's tag values (Profile.Street).
const (
	gridCellsFile = "grid.u8"
	gridIndexFile = "index.csv"
	// profileBytes is one profile's cells in grid.u8.
	profileBytes = ProfileTransects * ProfileCells * 3
)

// GridWriter writes a grid directory, a profile at a time.
type GridWriter struct {
	cellsFile, indexFile *os.File
	cells                *bufio.Writer
	index                *csv.Writer
}

// CreateGrid starts the grid directory dir, replacing the grid in it.
func CreateGrid(dir string) (*GridWriter, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	cellsFile, err := os.Create(filepath.Join(dir, gridCellsFile))
	if err != nil {
		return nil, err
	}
	indexFile, err := os.Create(filepath.Join(dir, gridIndexFile))
	if err != nil {
		_ = cellsFile.Close()
		return nil, err
	}
	w := &GridWriter{cellsFile: cellsFile, indexFile: indexFile, cells: bufio.NewWriter(cellsFile), index: csv.NewWriter(indexFile)}
	if err := w.index.Write([]string{"crop", "line_m", "others_m", "street"}); err != nil {
		_ = w.Close()
		return nil, err
	}
	return w, nil
}

// RemoveGrid removes the grid in dir, if there is one.
func RemoveGrid(dir string) error {
	return errors.Join(removeIfThere(filepath.Join(dir, gridCellsFile)), removeIfThere(filepath.Join(dir, gridIndexFile)))
}

func removeIfThere(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Add appends the profile of the crop named crop.
func (w *GridWriter) Add(crop string, p Profile) error {
	return w.addRecord(appendCells(nil, &p), indexRecord(crop, p))
}

// addRecord appends a profile as the grid keeps it: its cells
// (appendCells) and its index row (indexRecord).
func (w *GridWriter) addRecord(cells []byte, index []string) error {
	if len(cells) != profileBytes {
		return fmt.Errorf("%d bytes of cells, want %d", len(cells), profileBytes)
	}
	if _, err := w.cells.Write(cells); err != nil {
		return err
	}
	return w.index.Write(index)
}

// appendCells appends p's cells to b as grid.u8 holds them.
func appendCells(b []byte, p *Profile) []byte {
	for t := range p.Cells {
		for c := range p.Cells[t] {
			b = append(b, p.Cells[t][c][:]...)
		}
	}
	return b
}

// indexRecord is the index.csv row of p, the profile of the crop named
// crop.
func indexRecord(crop string, p Profile) []string {
	// Per transect, where the street's line crosses (semicolons between
	// transects) and where the other roadways do (spaces between the
	// roadways of one transect).
	line := make([]string, len(p.LineM))
	others := make([]string, len(p.OthersM))
	for t := range p.LineM {
		line[t] = gridMeters(p.LineM[t])
		each := make([]string, len(p.OthersM[t]))
		for i, m := range p.OthersM[t] {
			each[i] = gridMeters(m)
		}
		others[t] = strings.Join(each, " ")
	}
	street := make([]string, len(p.Street))
	for i, v := range p.Street {
		if !math.IsNaN(v) {
			street[i] = strconv.FormatFloat(v, 'g', -1, 64)
		}
	}
	return []string{crop, strings.Join(line, ";"), strings.Join(others, ";"), strings.Join(street, ";")}
}

// Close finishes the grid. It reports the first error of the writes.
func (w *GridWriter) Close() error {
	w.index.Flush()
	return errors.Join(w.index.Error(), w.cells.Flush(), w.cellsFile.Close(), w.indexFile.Close())
}

// gridMeters formats a ruler position, empty for none.
func gridMeters(m float64) string {
	if math.IsNaN(m) {
		return ""
	}
	return strconv.FormatFloat(m, 'f', 2, 64)
}

// ReadGrid calls each with every profile of the grid directory dir and its
// crop's name, in the grid's order, and stops at the first error. A grid
// whose two files do not hold the same number of profiles is an error.
func ReadGrid(dir string, each func(crop string, p *Profile) error) error {
	cellsFile, err := os.Open(filepath.Join(dir, gridCellsFile))
	if err != nil {
		return err
	}
	defer cellsFile.Close()
	indexFile, err := os.Open(filepath.Join(dir, gridIndexFile))
	if err != nil {
		return err
	}
	defer indexFile.Close()
	index := csv.NewReader(indexFile)
	if _, err := index.Read(); err != nil {
		return fmt.Errorf("%s: %w", gridIndexFile, err)
	}
	cells := bufio.NewReaderSize(cellsFile, 1<<20)
	buf := make([]byte, profileBytes)
	for n := 1; ; n++ {
		rec, err := index.Read()
		if errors.Is(err, io.EOF) {
			// The two files are written side by side: cells past the last
			// index row are a grid cut short while it was being written.
			if _, err := cells.Peek(1); err == nil {
				return fmt.Errorf("%s holds more profiles than the %d %s names", gridCellsFile, n-1, gridIndexFile)
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", gridIndexFile, err)
		}
		if _, err := io.ReadFull(cells, buf); err != nil {
			return fmt.Errorf("%s: profile %d (%s): %w", gridCellsFile, n, rec[0], err)
		}
		p, err := gridProfile(buf, rec)
		if err != nil {
			return fmt.Errorf("%s: profile %d (%s): %w", gridIndexFile, n, rec[0], err)
		}
		if err := each(rec[0], p); err != nil {
			return err
		}
	}
}

// gridProfile makes a profile of its cells in grid.u8 and its index row:
// crop, line, others and street.
func gridProfile(cells []byte, rec []string) (*Profile, error) {
	if len(rec) != 4 {
		return nil, fmt.Errorf("%d columns, want 4", len(rec))
	}
	line, others := rec[1], rec[2]
	var p Profile
	for t := range p.Cells {
		for c := range p.Cells[t] {
			copy(p.Cells[t][c][:], cells[(t*ProfileCells+c)*3:])
		}
	}
	if err := parseGridLines(line, others, &p); err != nil {
		return nil, err
	}
	if err := parseGridStreet(rec, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// parseGridLines reads an index row's line and others columns into p.
func parseGridLines(line, others string, p *Profile) error {
	lines, roadways := strings.Split(line, ";"), strings.Split(others, ";")
	if len(lines) != ProfileTransects || len(roadways) != ProfileTransects {
		return fmt.Errorf("%d and %d transects, want %d", len(lines), len(roadways), ProfileTransects)
	}
	for t := range ProfileTransects {
		p.LineM[t] = math.NaN()
		if lines[t] != "" {
			m, err := strconv.ParseFloat(lines[t], 64)
			if err != nil {
				return err
			}
			p.LineM[t] = m
		}
		for f := range strings.FieldsSeq(roadways[t]) {
			m, err := strconv.ParseFloat(f, 64)
			if err != nil {
				return err
			}
			p.OthersM[t] = append(p.OthersM[t], m)
		}
	}
	return nil
}

// parseGridStreet reads an index row's street column into p: a value a
// street's tags do not give is empty, and NaN in p.
func parseGridStreet(rec []string, p *Profile) error {
	vals := strings.Split(rec[3], ";")
	if len(vals) != StreetFeatureCount {
		return fmt.Errorf("street: %d values, want %d", len(vals), StreetFeatureCount)
	}
	for i, v := range vals {
		if v == "" {
			p.Street[i] = math.NaN()
			continue
		}
		x, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return fmt.Errorf("street: %w", err)
		}
		p.Street[i] = x
	}
	return nil
}
