package export

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

// SourcesJSON says where a city's results come from: when each part of them
// was computed, and which upstream each layer they were computed from was
// fetched from.
type SourcesJSON struct {
	// Parts is the results' parts (roads, combined, census, ...), by name.
	Parts []SourcePartJSON `json:"parts"`
	// Layers is each layer some part read, per upstream it comes from: the
	// boundary first, then the pavement resources, then the rest by name.
	// Omitted when the ingest history names none.
	Layers []SourceLayerJSON `json:"layers,omitempty"`
}

// SourcePartJSON is one part of a city's results and the day it was
// computed.
type SourcePartJSON struct {
	Part         string `json:"part"`
	ComputedDate string `json:"computed_date"`
}

// SourceLayerJSON is one upstream's contribution to one layer.
type SourceLayerJSON struct {
	// Layer is the layer's public name (resource.Type.PublicName).
	Layer  string `json:"layer"`
	Source string `json:"source"`
	// FetchedDate is the day the upstream last answered with rows, and
	// FeatureCount how many. Both are omitted when the layer has been
	// stored anew since the results were computed: the ingest history is
	// not frozen with a snapshot, and its newest fetch is then not the one
	// the results came from.
	FetchedDate  string `json:"fetched_date,omitempty"`
	FeatureCount int    `json:"feature_count,omitempty"`
}

// sourcePart is one part of the results an entry reads, whether its latest
// compute's or a snapshot's.
type sourcePart struct {
	part       string
	computedAt time.Time
	inputs     map[string]string
}

// entryParts returns the parts of the results entry reads, by name: its
// latest compute's, else those of the snapshot its store reads; nil for a
// city with neither.
func entryParts(ctx context.Context, entry CityEntry) ([]sourcePart, error) {
	var parts []sourcePart
	if entry.ReadsLatest() {
		for _, p := range entry.Latest {
			parts = append(parts, sourcePart{p.Part, p.ComputedAt, p.Inputs})
		}
	} else {
		snap, err := entry.Store.ViewSnapshot(ctx)
		if err != nil {
			return nil, err
		}
		if snap != nil {
			for _, p := range snap.Parts {
				parts = append(parts, sourcePart{p.Part, p.ComputedAt, p.Inputs})
			}
		}
	}
	slices.SortFunc(parts, func(a, b sourcePart) int { return cmp.Compare(a.part, b.part) })
	return parts, nil
}

// addSources fills meta's Sources. A city with no results has none.
func addSources(ctx context.Context, entry CityEntry, meta *MetaJSON) error {
	parts, err := entryParts(ctx, entry)
	if err != nil {
		return fmt.Errorf("result parts: %w", err)
	}
	if len(parts) == 0 {
		return nil
	}
	out := &SourcesJSON{Parts: make([]SourcePartJSON, len(parts))}
	// read maps each input the parts read to its digest when read; "" for an
	// input two parts read in different states.
	read := map[string]string{}
	for i, p := range parts {
		out.Parts[i] = SourcePartJSON{Part: p.part, ComputedDate: p.computedAt.UTC().Format(time.DateOnly)}
		for input, digest := range p.inputs {
			if was, ok := read[input]; ok && was != digest {
				digest = ""
			}
			read[input] = digest
		}
	}
	history, err := entry.Store.IngestHistory(ctx)
	if err != nil {
		return fmt.Errorf("ingest history: %w", err)
	}
	states, err := entry.Store.InputStates(ctx)
	if err != nil {
		return fmt.Errorf("input states: %w", err)
	}
	stored := map[string]string{}
	for _, st := range states {
		stored[st.Input] = st.Digest
	}
	uses := layerSources(entry, history)
	for _, h := range history {
		digest, wasRead := read[h.Input]
		if !wasRead || h.LastSuccess == nil || h.LastSuccess.Outcome != db.IngestOK || !uses(h.Input, h.Source) {
			continue
		}
		layer := SourceLayerJSON{Layer: resource.Type(h.Input).PublicName(), Source: h.Source}
		if digest != "" && digest == stored[h.Input] {
			layer.FetchedDate = h.LastSuccess.FinishedAt.UTC().Format(time.DateOnly)
			layer.FeatureCount = h.LastSuccess.FeatureCount
		}
		out.Layers = append(out.Layers, layer)
	}
	slices.SortFunc(out.Layers, func(a, b SourceLayerJSON) int {
		return cmp.Or(cmp.Compare(layerRank(a.Layer), layerRank(b.Layer)), cmp.Compare(a.Layer, b.Layer), cmp.Compare(a.Source, b.Source))
	})
	meta.Sources = out
	return nil
}

// layerSources reports whether a layer's rows come from a source. The ingest
// history outlives the rows: a source dropped from the config keeps its last
// good fetch on record after `pvmt gc` has collected what it fetched, so a
// successful fetch does not mean the source is still used. A pavement layer
// comes from the sources the city is configured with, and its roads from the
// one network compute measures (resource.PreferredRoads) among those that
// answered with rows. Any other layer has the one source its ingest asks.
func layerSources(entry CityEntry, history []db.IngestHistory) func(input, source string) bool {
	configured := entry.City.PavementSources()
	var roads []string
	for _, h := range history {
		if h.Input == string(resource.TypeRoads) && slices.Contains(configured, h.Source) &&
			h.LastSuccess != nil && h.LastSuccess.Outcome == db.IngestOK {
			roads = append(roads, h.Source)
		}
	}
	roads = resource.PreferredRoadSources(roads)
	pavement := map[string]bool{}
	for _, rt := range resource.All {
		pavement[string(rt.Type())] = true
	}
	return func(input, source string) bool {
		switch {
		case input == string(resource.TypeRoads):
			return slices.Contains(roads, source)
		case pavement[input]:
			return slices.Contains(configured, source)
		}
		return true
	}
}

// layerRank orders SourcesJSON.Layers: the boundary, the pavement resources
// in resource.All order, then every other layer.
func layerRank(layer string) int {
	if layer == db.InputBoundary {
		return 0
	}
	for i, rt := range resource.All {
		if layer == rt.Type().PublicName() {
			return 1 + i
		}
	}
	return 1 + len(resource.All)
}
