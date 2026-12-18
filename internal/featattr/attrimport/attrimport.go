// Package attrimport reads a CSV of one feature attribute's values and
// stores them for a city: the one import behind `pvmt attributes import`
// and `pvmt widths import`. It is apart from internal/featattr because it
// writes through internal/db, which itself reads the catalog.
package attrimport

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/featattr"
	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/stats"
)

// DateLayout is how the observed column gives a date.
const DateLayout = "2006-01-02"

// ErrNoObservedDate says a file has no observed column and the caller gave
// no date for its rows.
var ErrNoObservedDate = errors.New("the file has no observed column and no date was given for its rows")

// Values is a CSV's measurements and what it held besides.
type Values struct {
	Rows   []db.FeatureAttribute
	Empty  int // rows with no value
	Filled int // rows whose method is not featattr.MethodRead
}

// Parse reads a CSV of def's values: every row with a value and the method
// "read" (or no method column) becomes a FeatureAttribute from source,
// observed on its own date or else on observed. Columns are found by header
// name, in any order: id and the value, headed with the attribute's key, are
// required; method (or, without one, source), confidence, observed and
// represents are optional. The first row that cannot be stored is an error
// naming its line. A file with no observed column and a zero observed is
// ErrNoObservedDate.
func Parse(r io.Reader, def featattr.Def, source string, observed time.Time) (Values, error) {
	source = strings.TrimSpace(source)
	var out Values
	reader := csv.NewReader(r)
	reader.FieldsPerRecord = -1
	header, err := reader.Read()
	if err != nil {
		return out, fmt.Errorf("read the header row: %w", err)
	}
	cols, err := findColumns(header, def.Key)
	if err != nil {
		return out, err
	}
	if cols.observed < 0 && observed.IsZero() {
		return out, ErrNoObservedDate
	}
	seen := map[string]int{}
	for line := 2; ; line++ {
		rec, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, fmt.Errorf("line %d: %w", line, err)
		}
		row, kind, err := parseRow(def, source, observed, field(rec, cols.id), field(rec, cols.value),
			field(rec, cols.method), field(rec, cols.confidence), field(rec, cols.observed), field(rec, cols.represents))
		if err != nil {
			return out, fmt.Errorf("line %d: %w", line, err)
		}
		switch kind {
		case rowEmpty:
			out.Empty++
			continue
		case rowFilled:
			out.Filled++
			continue
		case rowValue:
		}
		if first, dup := seen[row.FeatureID]; dup {
			return out, fmt.Errorf("line %d: id %s is already on line %d", line, row.FeatureID, first)
		}
		seen[row.FeatureID] = line
		out.Rows = append(out.Rows, row)
	}
	if len(out.Rows) == 0 {
		return out, hint.With(errors.New("no row holds a measurement"),
			"a measurement has a value and, when the file has a method column, the method \"read\"")
	}
	return out, nil
}

// Matched is how many of rows belong to a feature of rt the city has stored.
// Ids change when a city is ingested again, so a value may match none.
func Matched(ctx context.Context, store db.Store, rt resource.Type, rows []db.FeatureAttribute) (int, error) {
	features, err := store.ListFeatures(ctx, rt)
	if err != nil {
		return 0, fmt.Errorf("list %s features: %w", rt, err)
	}
	stored := make(map[string]struct{}, len(features))
	for _, f := range features {
		stored[f.ID] = struct{}{}
	}
	n := 0
	for _, r := range rows {
		if _, ok := stored[r.FeatureID]; ok {
			n++
		}
	}
	return n, nil
}

// Replace stores rows as def's values of the city, replacing every value it
// had, and reports whether that changed what was stored: whether the
// attribute's input digest moved.
func Replace(ctx context.Context, store db.Store, def featattr.Def, rows []db.FeatureAttribute) (changed bool, err error) {
	input := db.AttributeInput(def.Resource, def.Key)
	before, err := store.InputDigests(ctx, input)
	if err != nil {
		return false, err
	}
	if err := store.ReplaceFeatureAttributes(ctx, def.Resource, def.Key, rows); err != nil {
		return false, err
	}
	after, err := store.InputDigests(ctx, input)
	if err != nil {
		return false, err
	}
	return before[input] != after[input], nil
}

// SampleValueCount is how many of rows are a sample's: they say how much of
// the resource they stand for (represented_length_m).
func SampleValueCount(rows []db.FeatureAttribute) int {
	n := 0
	for _, r := range rows {
		if r.Represents != nil {
			n++
		}
	}
	return n
}

// columns is where a CSV holds each field, -1 for a column it lacks.
type columns struct{ id, value, method, confidence, observed, represents int }

// findColumns locates the columns by header name. id and the value column,
// headed with the attribute's key, are required; the method may be headed
// "source".
func findColumns(header []string, key string) (columns, error) {
	col := func(names ...string) int {
		for _, name := range names {
			// A spreadsheet's export starts the file with a byte order mark.
			if i := slices.IndexFunc(header, func(h string) bool { return strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")) == name }); i >= 0 {
				return i
			}
		}
		return -1
	}
	cols := columns{id: col("id"), value: col(key), method: col("method", "source"), confidence: col("confidence"), observed: col("observed"), represents: col(ColRepresented, colRepresentedOld)}
	if cols.id < 0 || cols.value < 0 {
		return cols, fmt.Errorf("the header needs the columns id and %s", key)
	}
	return cols, nil
}

// ColRepresented is the column of how much of the resource a value stands
// for, in the resource's measure (roads: meters of street);
// colRepresentedOld is its name in files written before v0.6.0 was tagged.
const (
	ColRepresented    = "represented_length_m"
	colRepresentedOld = "represents"
)

// field is record rec's trimmed value in column i, "" for a column the file
// lacks or the record is too short for.
func field(rec []string, i int) string {
	if i < 0 || i >= len(rec) {
		return ""
	}
	return strings.TrimSpace(rec[i])
}

type rowKind int

const (
	rowValue  rowKind = iota // a measurement to store
	rowEmpty                 // no value: the feature was not measured
	rowFilled                // a value that is not a measurement
)

// parseRow turns one record's fields into a FeatureAttribute, or says why
// the row is not stored.
func parseRow(def featattr.Def, source string, observed time.Time, id, value, method, confidence, date, represents string) (db.FeatureAttribute, rowKind, error) {
	row := db.FeatureAttribute{FeatureID: id, Method: featattr.MethodRead, Source: source, ObservedAt: observed}
	if id == "" {
		return row, rowValue, errors.New("no id")
	}
	if value == "" {
		return row, rowEmpty, nil
	}
	if method != "" && method != featattr.MethodRead {
		return row, rowFilled, nil
	}
	v, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return row, rowValue, fmt.Errorf("%s %q is not a number", def.Key, value)
	}
	if err := featattr.Check(def.Resource, def.Key, v); err != nil {
		return row, rowValue, err
	}
	row.Value = v
	if confidence != "" {
		c, err := strconv.ParseFloat(confidence, 64)
		if err != nil || math.IsNaN(c) || c < 0 || c > 1 {
			return row, rowValue, fmt.Errorf("confidence %q is not a number from 0 to 1", confidence)
		}
		row.Confidence = &c
	}
	if represents != "" {
		// ParseFloat reads "inf" and "nan" as numbers.
		a, err := strconv.ParseFloat(represents, 64)
		if err != nil || !stats.IsFinite(a) || a <= 0 {
			return row, rowValue, fmt.Errorf("%s %q is not a number above 0", ColRepresented, represents)
		}
		row.Represents = &a
	}
	if date != "" {
		if row.ObservedAt, err = time.Parse(DateLayout, date); err != nil {
			return row, rowValue, fmt.Errorf("observed %q is not a date like 2024-05-15", date)
		}
	}
	if row.ObservedAt.IsZero() {
		return row, rowValue, errors.New("no observed date, and --observed gives none")
	}
	return row, rowValue, nil
}
