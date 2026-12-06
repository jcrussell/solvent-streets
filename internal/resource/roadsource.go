package resource

import "slices"

// SourceEvery is the label PreferredRoads returns when it keeps the rows of
// every source.
const SourceEvery = "all"

// PreferredRoads picks the one road network a city is measured and routed on:
// the Overpass rows when any exist, else everything (an ArcGIS-only city). A
// city that ingested both sources holds two complete networks of the same
// streets. Their centerlines rarely coincide, so buffering both widens every
// street they share, and their vertices never coincide, so a graph of both is
// two disjoint graphs. Returns the chosen rows and the source label used.
//
// The choice is made from the stored rows alone, not from the city's config:
// data sources are not part of the config hash, so a choice read from them
// would change what compute stores without marking the old result stale. A
// city that stops using a source drops its rows with `pvmt gc`.
func PreferredRoads(roads []Feature) ([]Feature, string) {
	var osm []Feature
	for _, r := range roads {
		if r.SourceAPI == SourceOverpass {
			osm = append(osm, r)
		}
	}
	if len(osm) > 0 {
		return osm, SourceOverpass
	}
	return roads, SourceEvery
}

// MeasuredFeatures returns the features of resource t that compute
// measures, with, for roads, the source they are taken from and how many
// features of another source are left out. It keeps every feature of a
// resource but roads, where it leaves out:
//
//   - ways that are not carriageways (Carriageways), which have no pavement
//     to measure and are not counted as features either;
//   - all but one network (PreferredRoads): a city holding both OSM and
//     agency centerlines would otherwise have each shared street buffered
//     twice, on two lines.
//
// The roads compute, the combined pass and service routing all read a
// city's roads through it.
func MeasuredFeatures(t Type, features []Feature) (measured []Feature, source string, secondNetwork int) {
	if t != TypeRoads {
		return features, "", 0
	}
	features = Carriageways(features)
	measured, source = PreferredRoads(features)
	return measured, source, len(features) - len(measured)
}

// PreferredRoadSources is PreferredRoads over the names of the sources that
// hold a city's roads: Overpass alone when it is among them, else all of
// them. It is how a reader of the results is told which network they were
// measured on.
func PreferredRoadSources(sources []string) []string {
	if slices.Contains(sources, SourceOverpass) {
		return []string{SourceOverpass}
	}
	return sources
}
