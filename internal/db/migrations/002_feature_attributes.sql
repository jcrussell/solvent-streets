-- FEATURE ATTRIBUTES. A value observed of one stored feature that no ingest
-- fetches: a road's measured curb-to-curb width first, a surveyed condition
-- later. Long format, so a new measurement adds an attribute key
-- (internal/featattr), not a table. One current value per feature and
-- attribute; an import replaces the attribute's rows for the resource.
--
-- There is deliberately no foreign key to features: an ingest deletes and
-- re-inserts a resource's rows, and a measurement must outlive that. A row
-- whose feature is gone joins to nothing and is ignored.
--
-- method is how the value was obtained ('read': measured on the feature
-- itself); source is what it came from (the reader and its imagery).
-- confidence is 0..1, NULL when the source states none. observed_at is when
-- the feature was in the observed state (the imagery or survey date), which
-- a value that ages, such as a condition, is dated by; imported_at is when
-- the row was stored. Both are unix seconds.
--
-- represents is the amount of the resource the observation stands for, in
-- the resource's own measure (roads: meters of street): what a sampled
-- feature's value is weighted by when it speaks for features that were not
-- observed. NULL when the feature stands only for itself.
--
-- The rows of one (resource_type, attribute) are an input of the producers
-- that read them: city_inputs holds their digest under
-- 'attr:<resource_type>:<attribute>' (internal/db/attributes.go).
CREATE TABLE IF NOT EXISTS feature_attributes (
    city_id INTEGER NOT NULL REFERENCES cities(id),
    resource_type TEXT NOT NULL,
    attribute TEXT NOT NULL,
    feature_id TEXT NOT NULL,
    value REAL NOT NULL,
    represents REAL CHECK (represents IS NULL OR represents > 0),
    method TEXT NOT NULL,
    source TEXT NOT NULL,
    confidence REAL CHECK (confidence IS NULL OR (confidence >= 0 AND confidence <= 1)),
    observed_at INTEGER NOT NULL,
    imported_at INTEGER NOT NULL,
    PRIMARY KEY (city_id, resource_type, attribute, feature_id)
) STRICT, WITHOUT ROWID;
