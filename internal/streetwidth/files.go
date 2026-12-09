package streetwidth

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// resultPerm is the mode of the files a run writes (fsutil.WriteFileFunc),
// as os.Create would make them: results, read by whoever reads the data
// directory.
const resultPerm = 0o644

// LoadSamples reads the samples CSV at path.
func LoadSamples(path string) ([]Sample, error) { return readFile(path, ReadSamples) }

// populationBeside is the population CSV a draw writes beside the samples
// CSV at samplesPath.
func populationBeside(samplesPath string) string {
	return strings.TrimSuffix(samplesPath, ".csv") + ".population.csv"
}

// readFile opens path and returns what read makes of it.
func readFile[T any](path string, read func(io.Reader) (T, error)) (T, error) {
	f, err := os.Open(path)
	if err != nil {
		var zero T
		return zero, err
	}
	defer func() { _ = f.Close() }() // a file that was only read
	v, err := read(f)
	if err != nil {
		// os.Open's error names the path already; a reader's does not.
		return v, fmt.Errorf("%s: %w", path, err)
	}
	return v, nil
}

// readCSV reads a CSV whose first row must be header and returns the rows
// after it. what names the file in the error for any other header.
func readCSV(r io.Reader, what string, header []string) ([][]string, error) {
	recs, err := csv.NewReader(r).ReadAll()
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 || !slices.Equal(recs[0], header) {
		return nil, fmt.Errorf("%s: want the columns %s", what, strings.Join(header, ", "))
	}
	return recs[1:], nil
}
