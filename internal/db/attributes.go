package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jcrussell/solvent-streets/internal/featattr"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

// FeatureAttribute is one stored value of one feature (feature_attributes):
// what was observed, how, from what and when. The attribute and the resource
// it belongs to are the key the row is stored and listed under.
type FeatureAttribute struct {
	FeatureID string
	Value     float64
	// Represents is the amount of the resource the observation stands for,
	// in the resource's own measure (roads: meters of street): what a
	// sampled feature's value is weighted by when it speaks for features
	// that were not observed. nil when the feature stands only for itself.
	Represents *float64
	// Method is how the value was obtained (featattr.MethodRead).
	Method string
	// Source is what the value came from: the reader and its imagery, a
	// survey.
	Source string
	// Confidence is 0..1, nil when the source states none.
	Confidence *float64
	// ObservedAt is when the feature was in the observed state.
	ObservedAt time.Time
	// ImportedAt is when the row was stored; set by the store.
	ImportedAt time.Time
}

// attributeInputPrefix starts the input key of a feature attribute, which no
// resource type does.
const attributeInputPrefix = "attr:"

// AttributeInput is the city_inputs key of rt's stored attribute values:
// "attr:roads:width".
func AttributeInput(rt resource.Type, attribute string) string {
	return attributeInputPrefix + string(rt) + ":" + attribute
}

// ParseAttributeInput splits an input key AttributeInput made; ok is false
// for any other input.
func ParseAttributeInput(input string) (rt resource.Type, attribute string, ok bool) {
	rest, ok := strings.CutPrefix(input, attributeInputPrefix)
	if !ok {
		return "", "", false
	}
	r, a, ok := strings.Cut(rest, ":")
	if !ok || r == "" || a == "" {
		return "", "", false
	}
	return resource.Type(r), a, true
}

const (
	sqlDeleteAttributes = `DELETE FROM feature_attributes WHERE city_id = ? AND resource_type = ? AND attribute = ?`
	sqlInsertAttribute  = `INSERT INTO feature_attributes
		(city_id, resource_type, attribute, feature_id, value, represents, method, source, confidence, observed_at, imported_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	// sqlListAttributes reads an attribute's rows in feature-id order, the
	// primary key's order after its prefix, so no sort is needed. The digest
	// reads the same rows in the same order.
	sqlListAttributes = `SELECT feature_id, value, represents, method, source, confidence, observed_at, imported_at
		FROM feature_attributes WHERE city_id = ? AND resource_type = ? AND attribute = ? ORDER BY feature_id`
)

// CheckFeatureAttributes returns an error naming the first row the store
// would refuse: a value outside the attribute's declared range
// (featattr.Check), a missing id, method, source or observation time, a
// confidence outside 0..1, a represents that is not a finite amount above 0,
// or a feature listed twice. The represents check is not left to the table:
// SQLite stores a NaN as NULL without complaint.
func CheckFeatureAttributes(rt resource.Type, attribute string, rows []FeatureAttribute) error {
	if _, ok := featattr.Lookup(rt, attribute); !ok {
		return fmt.Errorf("%s has no attribute %q", rt, attribute)
	}
	seen := make(map[string]struct{}, len(rows))
	for _, r := range rows {
		switch {
		case r.FeatureID == "":
			return errors.New("a row has no feature id")
		case r.Method == "" || r.Source == "":
			return fmt.Errorf("feature %s: method and source are both required", r.FeatureID)
		case r.ObservedAt.IsZero():
			return fmt.Errorf("feature %s: no observation time", r.FeatureID)
		case r.Confidence != nil && (math.IsNaN(*r.Confidence) || *r.Confidence < 0 || *r.Confidence > 1):
			return fmt.Errorf("feature %s: confidence %v is outside 0 to 1", r.FeatureID, *r.Confidence)
		case r.Represents != nil && (math.IsNaN(*r.Represents) || math.IsInf(*r.Represents, 0) || *r.Represents <= 0):
			return fmt.Errorf("feature %s: represents %v is not a finite amount above 0", r.FeatureID, *r.Represents)
		}
		if err := featattr.Check(rt, attribute, r.Value); err != nil {
			return fmt.Errorf("feature %s: %w", r.FeatureID, err)
		}
		if _, dup := seen[r.FeatureID]; dup {
			return fmt.Errorf("feature %s is listed twice", r.FeatureID)
		}
		seen[r.FeatureID] = struct{}{}
	}
	return nil
}

// ReplaceFeatureAttributes replaces every stored value of attribute for rt
// with rows, and records the digest of the new rows as the attribute's input
// (AttributeInput), in one transaction. No rows deletes them all. Rows the
// catalog would not hold (CheckFeatureAttributes) fail the whole call.
// ImportedAt is set to now on every row; an identical replace therefore
// rewrites the rows but keeps the digest, so nothing computed from them goes
// stale.
func (s *sqliteStore) ReplaceFeatureAttributes(ctx context.Context, rt resource.Type, attribute string, rows []FeatureAttribute) error {
	if err := CheckFeatureAttributes(rt, attribute, rows); err != nil {
		return fmt.Errorf("replace %s %s: %w", rt, attribute, err)
	}
	now := nowUnix()
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, sqlDeleteAttributes, s.cityID, string(rt), attribute); err != nil {
			return fmt.Errorf("delete old %s %s: %w", rt, attribute, err)
		}
		stmt, err := tx.PrepareContext(ctx, sqlInsertAttribute)
		if err != nil {
			return fmt.Errorf("prepare %s insert: %w", attribute, err)
		}
		defer func() { _ = stmt.Close() }()
		for _, r := range rows {
			if _, err := stmt.ExecContext(ctx, s.cityID, string(rt), attribute, r.FeatureID, r.Value, nullFloat(r.Represents), r.Method, r.Source,
				nullFloat(r.Confidence), unixSeconds(r.ObservedAt), now); err != nil {
				return fmt.Errorf("insert %s of feature %s: %w", attribute, r.FeatureID, err)
			}
		}
		sum, err := attributesDigest(ctx, tx, s.cityID, rt, attribute)
		if err != nil {
			return err
		}
		return setInput(ctx, tx, s.cityID, AttributeInput(rt, attribute), sum)
	})
}

// ListFeatureAttributes returns the stored values of attribute for rt,
// ordered by feature id. It reads the live rows whatever snapshot or latest
// compute the view is pinned to, as ListFeatures does: a run's results
// already embody the values it read, so only producers compute from them.
func (s *sqliteStore) ListFeatureAttributes(ctx context.Context, rt resource.Type, attribute string) ([]FeatureAttribute, error) {
	return listAttributes(ctx, s.db, s.cityID, rt, attribute)
}

func listAttributes(ctx context.Context, q queryer, cityID int64, rt resource.Type, attribute string) ([]FeatureAttribute, error) {
	rows, err := q.QueryContext(ctx, sqlListAttributes, cityID, string(rt), attribute)
	if err != nil {
		return nil, fmt.Errorf("query %s %s: %w", rt, attribute, err)
	}
	defer func() { _ = rows.Close() }()
	var out []FeatureAttribute
	for rows.Next() {
		var a FeatureAttribute
		var represents, confidence sql.NullFloat64
		if err := rows.Scan(&a.FeatureID, &a.Value, &represents, &a.Method, &a.Source, &confidence, unixTime{&a.ObservedAt}, unixTime{&a.ImportedAt}); err != nil {
			return nil, fmt.Errorf("scan %s %s: %w", rt, attribute, err)
		}
		if represents.Valid {
			a.Represents = &represents.Float64
		}
		if confidence.Valid {
			a.Confidence = &confidence.Float64
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// attributesDigest summarizes the stored values of one attribute. The digest
// is a sha256 over every row in feature-id order, covering what a producer
// reads or a person would call a different observation (feature, value,
// method, source, confidence, observation time, represents) and not
// imported_at, so importing the same file again keeps it; "" when there are
// no rows. Every row writes every field, an absent one as "", so that a
// row's fields cannot be read as its neighbor's.
func attributesDigest(ctx context.Context, q queryer, cityID int64, rt resource.Type, attribute string) (inputSummary, error) {
	var sum inputSummary
	rows, err := listAttributes(ctx, q, cityID, rt, attribute)
	if err != nil {
		return sum, err
	}
	w := newDigestWriter()
	for _, r := range rows {
		for _, f := range []string{r.FeatureID, strconv.FormatFloat(r.Value, 'g', -1, 64), r.Method, r.Source,
			digestFloat(r.Confidence), strconv.FormatInt(unixSeconds(r.ObservedAt), 10), digestFloat(r.Represents)} {
			w.field(f)
		}
		if at := unixSeconds(r.ImportedAt); !sum.fetchedAt.Valid || at > sum.fetchedAt.Int64 {
			sum.fetchedAt = sql.NullInt64{Int64: at, Valid: true}
		}
		sum.count++
	}
	if sum.count > 0 {
		sum.digest = w.sum()
	}
	return sum, nil
}

// nullFloat is v as a nullable column value: NULL for nil.
func nullFloat(v *float64) sql.NullFloat64 {
	if v == nil {
		return sql.NullFloat64{}
	}
	return sql.NullFloat64{Float64: *v, Valid: true}
}

// digestFloat is v as a digest field: "" for nil.
func digestFloat(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'g', -1, 64)
}
