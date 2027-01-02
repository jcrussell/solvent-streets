package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// IncludeSpec is one [[include]] block: a path to another pvmt.toml whose
// cities are merged into this config, plus tags applied to every city that
// file contributes. See Config.Include and loadResolved.
type IncludeSpec struct {
	// Path is the included pvmt.toml, resolved relative to the including
	// file's directory (absolute paths are used as-is).
	Path string `toml:"path"`
	// Tags label every city pulled in by this include. A city reached through
	// several includes accumulates the union of their tags.
	Tags []string `toml:"tags"`
}

// maxIncludeDepth caps [[include]] recursion. Cycle detection keys on the
// cleaned absolute path, which a directory symlink pointing at its own ancestor
// (sub -> ., yielding /x/sub/pvmt.toml, /x/sub/sub/pvmt.toml, …) defeats: every
// level is a distinct string, so without a depth cap loadResolved recurses to
// stack exhaustion (an unrecoverable Go fatal, not a clean ErrInvalidConfig).
// The same bypass exists on case-insensitive filesystems (/x/A.toml vs
// /x/a.toml), which EvalSymlinks would not catch — so a depth cap, not just
// symlink resolution, is the robust guard. 32 is far beyond any real include
// tree (examples/all nests one level).
const maxIncludeDepth = 32

// loadParseHook, when non-nil, is invoked with the absolute path of every file
// loadResolved actually parses (a cache miss). Test-only seam for the
// parse-memoization guarantee; nil in production.
var loadParseHook func(abs string)

// calibrationWarning is one recorded disagreement: a city whose calibration
// two includes both set, differently. winner/loser are the *absolute* paths of
// the included files, not the paths as spelled at the include site — a nested
// tree can reach the same file through several spellings, and "../pvmt.toml"
// alone does not say which parent declared it. They are rendered relative to
// the top-level config's directory once, in Load, where that directory is
// known; for a flat tree like examples/all that reproduces the spelling the
// user wrote.
type calibrationWarning struct {
	city, slug    string
	winner, loser string
	fields        []string
}

// calibrationWarnings accumulates the non-fatal "an earlier include already
// set this field" notices raised during one Load. It is threaded through
// loadResolved (rather than stored per-Config) for the same reason cache is:
// a file reached through several includes resolves once, so its warnings are
// recorded once, and the whole transitive set lands on the top-level Config
// that Load returns.
//
// internal/config cannot print — it has no IOStreams — so the messages are
// carried out on Config.LoadWarnings() and emitted at the CLI boundary,
// mirroring how warnInvalidEnv surfaces silently-ignored PVMT_* env values.
type calibrationWarnings struct{ items []calibrationWarning }

func (w *calibrationWarnings) add(item calibrationWarning) {
	w.items = append(w.items, item)
}

// render formats each recorded disagreement into one user-facing line, with
// include paths expressed relative to baseDir (the directory holding the
// top-level config) so every path in the output is anchored to the file the
// user invoked pvmt against.
func (w *calibrationWarnings) render(baseDir string) []string {
	if len(w.items) == 0 {
		return nil
	}
	// One line per (city, losing include), and no longer than it has to be:
	// a union of ten example files produces a dozen of these, so a repeated
	// paragraph explaining the rule on every line would be the same noise the
	// warning exists to cut through. Everything needed to act is here — city,
	// slug, both includes, each contested field with both values.
	out := make([]string, 0, len(w.items))
	for _, it := range w.items {
		out = append(out, fmt.Sprintf(
			"city %q (slug %q): keeping include %q, ignoring include %q on %s "+
				"(kept vs ignored; the first include to set a field wins)",
			it.city, it.slug, relTo(baseDir, it.winner), relTo(baseDir, it.loser),
			strings.Join(it.fields, ", ")))
	}
	return out
}

// relTo renders path relative to baseDir, falling back to the absolute path
// when no relative form exists (one of the two is relative, the other not).
func relTo(baseDir, path string) string {
	if r, err := filepath.Rel(baseDir, path); err == nil {
		return r
	}
	return path
}

// mergeState is the bookkeeping shared by every [[include]] of one config:
// byslug indexes parent.Cities so a slug lookup is O(1) instead of a rescan
// per child city, fromInclude maps a slug contributed by an include to
// the absolute path of the include that contributed it *first* — the one whose
// already-set fields win — and warn is the Load-wide warning sink. byslug and
// fromInclude are per-file; warn is shared across the whole Load.
//
// A slug absent from fromInclude but present in byslug was declared directly
// by the parent, which is exempt from the union: "the parent's own city wins"
// is a documented local override, and it wins silently and wholesale.
type mergeState struct {
	byslug      map[string]int
	fromInclude map[string]string
	warn        *calibrationWarnings
}

// loadResolved reads and parses the config at abs, recursively resolving its
// [[include]] blocks and merging the included cities in, and returns the
// merged config.
//
// ancestors holds the files currently being resolved on this branch; a repeat
// is an include cycle (a diamond — the same file reached via two different
// parents — is allowed: its resolution is memoized in cache and reused, and
// the union-by-slug merge dedupes its cities). depth is the current nesting
// level, capped at maxIncludeDepth to stop a symlink pseudo-cycle before it
// exhausts the stack.
//
// cache memoizes each file's resolution by absolute path within a single Load
// so a diamond/transitive include parses every file exactly once. Returning a
// cached entry cannot mask a cycle: a file only lands in cache after its
// resolution completes, and a file on the current ancestors stack has not
// completed — a true cycle is caught by the ancestors check before any cache
// entry for the cycling file exists. The merged config is unchanged: the
// cached child is treated read-only by mergeIncludedCities.
//
// warn is the Load-wide sink for first-include-wins notices; it is shared with
// every recursive call so the top-level caller sees the transitive set.
func loadResolved(abs string, ancestors map[string]bool, depth int, cache map[string]*Config,
	warn *calibrationWarnings) (*Config, error) {
	if cfg, ok := cache[abs]; ok {
		return cfg, nil
	}
	if depth > maxIncludeDepth {
		return nil, errors.Join(ErrInvalidConfig, fmt.Errorf(
			"include nesting too deep (>%d) at %s; likely a symlink cycle", maxIncludeDepth, abs))
	}
	if ancestors[abs] {
		return nil, errors.Join(ErrInvalidConfig, fmt.Errorf("include cycle detected at %s", abs))
	}
	ancestors[abs] = true
	defer delete(ancestors, abs)

	// Reject a non-regular file before reading it: os.ReadFile on a FIFO
	// (path = "/dev/stdin") blocks forever rather than returning. Stat follows
	// symlinks, so a symlink to a regular file is still accepted.
	if info, err := os.Stat(abs); err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	} else if !info.Mode().IsRegular() {
		return nil, errors.Join(ErrInvalidConfig,
			fmt.Errorf("include %s is not a regular file", abs))
	}

	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	cfg, err := parseConfig(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", abs, err)
	}
	if loadParseHook != nil {
		loadParseHook(abs)
	}
	if len(cfg.Include) == 0 {
		cache[abs] = cfg
		return cfg, nil
	}

	// Index the parent's own cities once so mergeIncludedCities can look up a
	// slug in O(1) instead of rescanning every parent city per child.
	// byslug is maintained across include sites (appends update it); fromInclude
	// records which include first contributed each slug (vs declared directly)
	// so first-include-wins applies only to include-vs-include collisions.
	ms := &mergeState{
		byslug:      make(map[string]int, len(cfg.Cities)),
		fromInclude: make(map[string]string),
		warn:        warn,
	}
	for i := range cfg.Cities {
		ms.byslug[cfg.Cities[i].Slug()] = i
	}

	dir := filepath.Dir(abs)
	for i, inc := range cfg.Include {
		if err := resolveOneInclude(cfg, inc, i, dir, ancestors, depth, cache, ms); err != nil {
			return nil, err
		}
	}
	cache[abs] = cfg
	return cfg, nil
}

// resolveOneInclude resolves a single [[include]] entry of parent: it validates
// and absolutizes the path, recursively loads the included config, and merges
// its cities into parent (updating ms). Split out of loadResolved to keep that
// function's cognitive complexity in bounds.
func resolveOneInclude(parent *Config, inc IncludeSpec, i int, dir string,
	ancestors map[string]bool, depth int, cache map[string]*Config,
	ms *mergeState) error {
	if inc.Path == "" {
		return errors.Join(ErrInvalidConfig,
			fmt.Errorf("include[%d].path is required", i))
	}
	incAbs := inc.Path
	if !filepath.IsAbs(incAbs) {
		incAbs = filepath.Join(dir, incAbs)
	}
	incAbs, err := filepath.Abs(incAbs)
	if err != nil {
		return fmt.Errorf("resolve include %q: %w", inc.Path, err)
	}
	child, err := loadResolved(incAbs, ancestors, depth+1, cache, ms.warn)
	if err != nil {
		return fmt.Errorf("include %q: %w", inc.Path, err)
	}
	if err := checkIncludedOutlook(parent, child); err != nil {
		return fmt.Errorf("include %q: %w", inc.Path, err)
	}
	if err := mergeIncludedCities(parent, child, inc.Tags, incAbs, ms); err != nil {
		return fmt.Errorf("include %q: %w", inc.Path, err)
	}
	return nil
}

// checkIncludedOutlook refuses an include whose forecast horizon or price gap
// differs from the including file's. A config has one of each
// (forecast.horizon_years and forecast.excess_inflation, top-level only) so
// that cities shown side by side -- Compare, Aggregate -- are forecast over the
// same years and prices; merging a 15-year metro into a 25-year list would
// otherwise put one city's backlog under another's horizon. Unset means the
// default on both sides, so leaving them out everywhere always agrees.
func checkIncludedOutlook(parent, child *Config) error {
	if p, c := parent.Forecast.ResolvedExcessInflation(), child.Forecast.ResolvedExcessInflation(); p != c {
		return errors.Join(ErrInvalidConfig, fmt.Errorf(
			"forecast.excess_inflation is %g there but %g in the including file; "+
				"set the same top-level forecast.excess_inflation in both (or leave both unset for the default %g)", c, p, DefaultExcessInflation))
	}
	py, cy := fileHorizon(parent), fileHorizon(child)
	if py == cy {
		return nil
	}
	return errors.Join(ErrInvalidConfig, fmt.Errorf(
		"forecast.horizon_years is %d there but %d in the including file; a config has one forecast horizon, "+
			"so set the same top-level forecast.horizon_years in both (or leave both unset for the default %d)",
		cy, py, DefaultHorizonYears))
}

// fileHorizon is the horizon a file states, with unset read as the default.
// The env override (PVMT_FORECAST_HORIZON_YEARS) applies to the merged config as a
// whole, so it plays no part in whether two files agree.
func fileHorizon(c *Config) int {
	return horizonOrDefault(c.Forecast.HorizonYears)
}

// sourceConfigID is the ConfigID a config's own cities are stored under,
// derived for an INCLUDED file. It has to reproduce what Load would compute for
// that file if you ran pvmt from its directory — otherwise the union reads a
// different cities row. It cannot be read off child.ConfigID: the
// absolute-path fallback lives in Load, which an included file never goes
// through, so child.ConfigID is "" for any file that omits config_id. Left
// unhandled, CityConfigID falls back to the parent's id and the whole feature
// silently no-ops for exactly those users.
//
// The snapshot hash needs no such reconstruction: CityHash depends only on
// the inputs a city resolves to, so the union's hash for the city is the
// source's own whenever the two resolve the same inputs.
func sourceConfigID(child *Config, incAbs string) string {
	if child.ConfigID != "" {
		return child.ConfigID
	}
	return hashBytes([]byte(incAbs))
}

// stampSource records on dst that its data lives under child's resolution of
// src: child's cities row, and child's compute inputs for the city (which
// SourceDivergence compares against to explain a hash that differs from the
// source's). A src that child itself pulled in through [[include]] arrives
// already stamped with the file that declared it; that stamp is kept, so a
// nested city never gets relabeled as the middle file's.
func stampSource(dst *CityConfig, child *Config, src *CityConfig, configID string) {
	if src.SourceConfigID != "" {
		dst.SourceConfigID, dst.sourceInputs, dst.sourceServices = src.SourceConfigID, src.sourceInputs, src.sourceServices
		return
	}
	in := child.cityComputeInputs(src)
	dst.SourceConfigID, dst.sourceInputs = configID, &in
	dst.sourceServices = slices.Clone(child.Services)
}

// mergeIncludedCities folds child's cities into parent, tagging each with
// includeTags (unioned with the city's own tags) and flattening the child's
// per-metro calibration into fully self-describing per-city overrides so it
// survives the collapse into one config with an empty top-level [forecast]/
// [grid].
//
// Union is by slug: a slug new to parent is appended (and recorded in ms); a
// slug already present has its tags unioned in and its calibration folded per
// field. A slug collision between two *different* city names (same slug,
// different Name) is an error — that would otherwise silently drop one real
// city.
//
// Calibration is a PER-FIELD union, not a block-atomic first-wins: for each of
// hex_edge_m, min_hex_area and every field of the forecast block, the first
// include to SET the field wins it, and a later include fills only the fields
// the winner left UNSET. So a city in a metro example and in a broad national
// list keeps the metro's local decay/grid tuning *and* gains the national
// list's cited initial_pci and current_budget instead of losing them. No city
// ends up calibrated worse than either input file.
//
// Two includes that both set a field to different values is the one case where
// something is genuinely dropped: the first still wins, and unionCalibration
// reports the field so mergeIncludedCities can record a warning naming the
// city, the field, both values, and both includes. A backfill (a later
// include filling a field the winner left unset) is not a disagreement and is
// silent.
//
// A city the parent declared directly (not via include) is exempt entirely:
// "the parent's own city wins" is a documented local override, and it wins
// wholesale and silently rather than being unioned with an include's values.
//
// incAbs is the absolute path of the included file; see calibrationWarning for
// why the merge records that rather than the path as spelled at the include
// site.
func mergeIncludedCities(parent, child *Config, includeTags []string, incAbs string,
	ms *mergeState) error {
	srcConfigID := sourceConfigID(child, incAbs)
	for i := range child.Cities {
		src := child.Cities[i]
		slug := src.Slug()

		if idx, ok := ms.byslug[slug]; ok {
			existing := &parent.Cities[idx]
			if existing.Name != src.Name {
				return errors.Join(ErrInvalidConfig, fmt.Errorf(
					"slug collision %q maps to two different city names %q and %q; "+
						"rename one so their slugs differ", slug, existing.Name, src.Name))
			}
			if winner, viaInclude := ms.fromInclude[slug]; viaInclude {
				mergeExistingCity(existing, child, &src, ms, mergeIdentity{
					configID: srcConfigID,
					winner:   winner, loser: incAbs, slug: slug,
				})
			}
			existing.Tags = unionTags(existing.Tags, includeTags, src.Tags)
			continue
		}

		merged := src
		merged.Tags = unionTags(includeTags, src.Tags)
		merged.HexEdgeM = child.effectiveHexEdge(&src)
		merged.MinHexArea = child.effectiveMinHexArea(&src)
		merged.Forecast = child.effectiveForecast(&src)
		// Stamp source identity from child's view of src, unless src already
		// carries the identity of the file that declared it (see stampSource).
		stampSource(&merged, child, &src, srcConfigID)
		parent.Cities = append(parent.Cities, merged)
		ms.byslug[slug] = len(parent.Cities) - 1
		ms.fromInclude[slug] = incAbs
	}
	return nil
}

// mergeIdentity carries the per-include values mergeExistingCity needs that are
// not derivable from the configs themselves: the source identity to stamp and
// the two include paths a warning names.
type mergeIdentity struct {
	configID string
	winner   string
	loser    string
	slug     string
}

// mergeExistingCity folds src's calibration into a city an earlier include
// already contributed, and records a warning for whatever was discarded.
func mergeExistingCity(existing *CityConfig, child *Config, src *CityConfig,
	ms *mergeState, id mergeIdentity) {
	fields, gridAdopted := unionCalibration(existing, child, src)
	if gridAdopted {
		// The include that supplies the grid owns the data — see unionGrid — so
		// the identity moves to src's config.
		//
		// stampSource prefers src's own stamp. src is a wholesale copy, so a city
		// that reached child through child's OWN includes arrives already stamped
		// with the file that declared it; overwriting with id (the file we are
		// folding in) would relabel a grandchild's city as belonging to the
		// middle file. Doing that made Config.CityConfigID key EnsureCity on the
		// wrong ID — a brand-new empty cities row — so the city came out blank
		// or had no snapshot to export.
		//
		// ms.fromInclude is deliberately NOT moved with any of it. That map names
		// the include a warning reports as the winner, and the winner is
		// declaration order and nothing else — see
		// TestInclude_WinnerIsDeclarationOrderNotFileContent. Which file happens
		// to state a grid is file content.
		stampSource(existing, child, src, id.configID)
	}
	if len(fields) > 0 {
		ms.warn.add(calibrationWarning{
			city: existing.Name, slug: id.slug,
			winner: id.winner, loser: id.loser, fields: fields,
		})
	}
}

// unionCalibration folds the calibration src carries (flattened through its own
// config, child) into the values already captured on existing, per field:
// a field existing has not set takes src's value, a field both set identically
// is a no-op, and a field both set differently keeps existing's value and is
// described in the returned slice as "field (kept vs ignored)". An empty return
// therefore means nothing was discarded — which is what makes a warning mean
// something when there is one.
//
// existing is parent-owned throughout: HexEdgeM/MinHexArea are plain fields and
// Forecast was freshly allocated by effectiveForecast when this city was first
// appended, so mutating it here cannot reach back into a memoized child config.
//
// hex_edge_m and min_hex_area are the exception to "per field": they union as a
// PAIR, via unionGrid, and a backfill of the pair also moves the city's source
// identity. See unionGrid for why neither half of that can be relaxed.
//
// gridAdopted reports whether the pair was taken from src, so the caller can
// re-stamp. It is false for a no-op and for a conflict, both of which leave
// existing's grid exactly as it was.
func unionCalibration(existing *CityConfig, child *Config, src *CityConfig) (conflicts []string, gridAdopted bool) {
	gridAdopted = unionGrid(existing, child, src, &conflicts)

	srcFc := child.effectiveForecast(src)
	if srcFc == nil {
		return conflicts, gridAdopted
	}
	if existing.Forecast == nil {
		// Nothing set, so nothing to disagree with: adopt src's block whole.
		// effectiveForecast allocates per call, so this pointer is not shared
		// with the child config.
		existing.Forecast = srcFc
		return conflicts, gridAdopted
	}
	return append(conflicts, unionForecast(existing.Forecast, srcFc)...), gridAdopted
}

// unionGrid folds src's grid calibration into existing as a single unit, and
// reports whether existing took it.
//
// The pair is atomic because hex_edge_m and min_hex_area are physically
// coupled: min_hex_area is a sliver threshold sized for a particular edge. A
// 60 m flat-top hex is ~9353 sq m, so a 60 m grid wearing a 20000 sq m
// threshold from a different include makes filterHexSlivers drop EVERY hex.
// That failure is silent in both directions — the snapshot hash covers the edge
// but not the export-time threshold, so it passes, and the result is a
// SUCCESSFUL export of an empty map. Unioning the two fields independently
// would reintroduce through the include path exactly what (*Config).validate
// prevents by requiring an including config to leave grid.min_hex_area empty.
//
// Adopting the pair also moves the source identity (SourceConfigID and the
// stamped compute inputs) onto src's config — that is the caller's job,
// signaled by the return, and it is not optional. Hex ids come from the grid
// and the per-hex result rows join BY id, so the include that supplies the edge has to be the
// include whose stored data is read. mergeIncludedCities stamps identity only
// from the FIRST include, so without the move a backfilled edge would leave the
// city reading the cities row of a config that computed at another edge; no
// snapshot there carries the hash of the edge the city resolves, so it would
// read nothing, with no fix available from the union file.
//
// The consequence is that a partial statement of the grid is not
// backfilled: once existing has named either field, only agreeing values are
// accepted and anything else is reported as a conflict rather than folded in.
// Splitting the pair across two includes is precisely the hazard above.
func unionGrid(existing *CityConfig, child *Config, src *CityConfig, conflicts *[]string) bool {
	srcEdge := child.effectiveHexEdge(src)
	srcMin := child.effectiveMinHexArea(src)
	if srcEdge == 0 && srcMin == 0 {
		return false // src states no grid at all; nothing to fold in
	}
	if existing.HexEdgeM == 0 && existing.MinHexArea == 0 {
		existing.HexEdgeM, existing.MinHexArea = srcEdge, srcMin
		return true
	}
	if srcEdge != 0 && srcEdge != existing.HexEdgeM {
		*conflicts = append(*conflicts, gridConflict("hex_edge_m", existing.HexEdgeM, srcEdge))
	}
	if srcMin != 0 && srcMin != existing.MinHexArea {
		*conflicts = append(*conflicts, gridConflict("min_hex_area", existing.MinHexArea, srcMin))
	}
	return false
}

// gridConflict formats a discarded grid field the way unionFloat does, except
// that a kept value of zero is spelled "unset" rather than "0". Zero is
// reachable here in a way it is not for unionFloat: the pair is atomic, so a
// city can keep an edge while having named no threshold, and "min_hex_area (0
// vs 20000)" would read as a deliberate zero instead of an absence.
func gridConflict(name string, kept, ignored float64) string {
	keptStr := "unset"
	if kept != 0 {
		keptStr = plainFloat(kept)
	}
	return fmt.Sprintf("%s (%s vs %s)", name, keptStr, plainFloat(ignored))
}

// unionForecast applies the per-field union to a forecast block, returning the
// fields on which the two genuinely disagree. Zero is the "unset" sentinel for
// every field, matching the resolution layers in provenance.go
// (applyCityForecastProv) — including GrowthRate, where 0 is indistinguishable
// from "no growth" and a negative rate is a legitimate shrinking network.
func unionForecast(dst, src *ForecastConfig) []string {
	var conflicts []string
	// A source follows its figure: it is taken with a backfilled figure, or
	// when both files state the same figure and only the later one cites it.
	cited := func(dst *float64, dstCite **Citation, src float64, srcCite *Citation, name string) {
		unionFloat(dst, src, name, &conflicts)
		if *dstCite == nil && *dst == src {
			*dstCite = srcCite
		}
	}
	cited(&dst.InitialPCI, &dst.InitialPCICite, src.InitialPCI, src.InitialPCICite, "forecast.initial_pci")
	cited(&dst.HoldPCIBudget, &dst.HoldPCIBudgetCite, src.HoldPCIBudget, src.HoldPCIBudgetCite, "forecast.hold_pci_budget")
	unionFloat(&dst.DecayRate, src.DecayRate, "forecast.decay_rate", &conflicts)
	unionGrowthRate(dst, src, &conflicts)
	unionFloat(&dst.TreatmentCycleYears, src.TreatmentCycleYears, "forecast.treatment_cycle_years", &conflicts)
	unionFloat(&dst.CurrentBudget, src.CurrentBudget, "forecast.current_budget", &conflicts)
	if dst.Funding == nil && dst.CurrentBudget == src.CurrentBudget {
		dst.Funding = src.Funding
	}
	unionFloat(&dst.CostMultiplier, src.CostMultiplier, "forecast.cost_multiplier", &conflicts)

	switch {
	case len(src.CostTiers) == 0: // unset upstream; nothing to fold in
	case len(dst.CostTiers) == 0:
		dst.CostTiers = src.CostTiers
	case !slices.Equal(dst.CostTiers, src.CostTiers):
		// Deliberately not "(4 vs 4 tiers)": two different 4-tier sets would
		// print an identical-looking pair and read as a formatting bug. Say
		// the sets differ and give both sizes as context, not as the finding.
		conflicts = append(conflicts, fmt.Sprintf(
			"forecast.cost_tiers (different tier sets: kept %d tiers, ignored %d)",
			len(dst.CostTiers), len(src.CostTiers)))
	}
	return conflicts
}

// unionFloat applies the per-field rule to one float calibration field. Zero is
// the unset sentinel everywhere in this package, so: an unset incoming value
// changes nothing, an unset destination takes the incoming value (a backfill —
// nothing is lost, so nothing is reported), equal values are a no-op, and a
// genuine disagreement keeps the destination and appends a description.
func unionFloat(dst *float64, incoming float64, name string, conflicts *[]string) {
	switch {
	case incoming == 0: // unset upstream; nothing to fold in
	case *dst == 0:
		*dst = incoming
	case *dst != incoming:
		*conflicts = append(*conflicts,
			fmt.Sprintf("%s (%s vs %s)", name, plainFloat(*dst), plainFloat(incoming)))
	}
}

// unionGrowthRate is unionFloat for growth_rate, which cannot use zero as its
// unset sentinel: an explicit `growth_rate = 0` is a real statement ("this city
// does not grow") that has to beat a positive value from a later include, and
// plain unionFloat would treat it as unset in both directions — never folding it
// in, and letting a later nonzero backfill silently overwrite it.
//
// Presence, not value, decides: an incoming field that was never stated changes
// nothing; a destination that never stated it takes the incoming value and its
// presence with it; two that both stated it and disagree keep the destination
// and report, exactly like every other field.
func unionGrowthRate(dst, src *ForecastConfig, conflicts *[]string) {
	switch {
	case !src.growthRateSet && src.GrowthRate == 0: // unset upstream
	case !dst.growthRateSet && dst.GrowthRate == 0:
		dst.GrowthRate = src.GrowthRate
		dst.growthRateSet = src.growthRateSet
	case dst.GrowthRate != src.GrowthRate:
		*conflicts = append(*conflicts, fmt.Sprintf("forecast.growth_rate (%s vs %s)",
			plainFloat(dst.GrowthRate), plainFloat(src.GrowthRate)))
	}
}

// plainFloat renders a config float in positional notation with no trailing
// zeros. %g/%v would print a city budget of $83,100,000 as "8.31e+07", which
// is unreadable in a warning the user is meant to act on; the same %g also
// renders 0.03 as "0.03", so only the large end actually needs fixing.
func plainFloat(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// unionTags concatenates tag lists preserving first-seen order and dropping
// duplicates and empties. Returns nil for an all-empty result so the field
// stays omitted from JSON/TOML.
func unionTags(lists ...[]string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, list := range lists {
		for _, t := range list {
			if t == "" || seen[t] {
				continue
			}
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

// effectiveHexEdge returns the hex edge that resolveHexEdgeForCity would pick
// for city from file layers alone (per-city override, else this config's
// top-level grid) — no env, no package default. Storing it as the merged
// city's HexEdgeM keeps the value under a merged config whose top-level grid is
// empty. A zero result means "unset" and lets the package default apply at
// runtime, exactly as it would have here.
func (c *Config) effectiveHexEdge(city *CityConfig) float64 {
	if city != nil && city.HexEdgeM > 0 {
		return city.HexEdgeM
	}
	return c.Grid.HexEdgeM
}

// effectiveMinHexArea is effectiveHexEdge for the heatmap sliver threshold:
// the value ResolvedMinHexArea would pick for city from this config's file
// layers alone (per-city override, else this config's top-level [display]) —
// no package default. Storing it as the merged city's MinHexArea is what keeps
// an included example's tuned threshold alive under a merged config whose
// top-level [display] belongs to the parent. It has to be flattened for the
// same reason hex_edge_m is, and *because* hex_edge_m is: the two are coupled
// (a finer grid wants a smaller sliver threshold), so flattening only the edge
// would silently pair an example's fine grid with the parent's coarse
// threshold. A zero result means "unset" and defers to the parent's top-level
// value, then the package default, at runtime.
func (c *Config) effectiveMinHexArea(city *CityConfig) float64 {
	if city != nil && city.MinHexArea > 0 {
		return city.MinHexArea
	}
	return c.Grid.MinHexArea
}

// effectiveForecast folds this config's top-level [forecast] with city's
// per-city override into one ForecastConfig using the same sentinel precedence
// as resolveForecast, but WITHOUT the env and default layers. The result is the
// city's file-level calibration; stored as its per-city override it reproduces
// the original resolution under a merged config with an empty top-level
// [forecast] (env and defaults are re-applied identically at runtime). Returns
// nil when neither layer set anything, so no override is stored.
//
// forecast.horizon_years and forecast.excess_inflation are left out: they are
// the config's, not a city's calibration, and checkIncludedOutlook has already
// made them agree with the including file's.
func (c *Config) effectiveForecast(city *CityConfig) *ForecastConfig {
	fc := c.Forecast
	var prov forecastProvenance
	applyCityForecastProv(&fc, &prov, city)
	fc.HorizonYears, fc.ExcessInflation = 0, nil
	if forecastIsZero(fc) {
		return nil
	}
	return &fc
}

// forecastIsZero reports whether every ForecastConfig field is at its zero
// value. A struct literal comparison can't be used because CostTiers is a slice.
func forecastIsZero(fc ForecastConfig) bool {
	// An explicitly-stated growth_rate = 0 is NOT "nothing set" — it is a city
	// opting out of a positive top-level rate. Treating it as zero here would
	// erase the override at flatten time and undo the whole presence-bit fix,
	// so the bit is checked before the values.
	if fc.growthRateSet {
		return false
	}
	return fc.InitialPCI == 0 && fc.DecayRate == 0 && fc.GrowthRate == 0 &&
		fc.HorizonYears == 0 && len(fc.CostTiers) == 0 &&
		fc.TreatmentCycleYears == 0 && fc.CurrentBudget == 0 &&
		fc.CostMultiplier == 0 && fc.HoldPCIBudget == 0 && fc.ExcessInflation == nil
}
