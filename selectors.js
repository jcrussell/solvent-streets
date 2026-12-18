// Shared selector logic for the index (app.js) and play (game.js) pages: the
// dimension:value tag vocabulary, ?tag= parsing, AND-matching across
// dimensions, and the client-side rebuild of #city-select when a filter
// changes. One implementation, loaded by both pages as a plain classic script
// BEFORE the page script, exposing a single window.PvmtSelectors namespace (no
// module wrapper — like app.js/game.js it is go:embed'd verbatim and loaded by
// a bare <script src>; see TemplateData.IndexConfigJSON/GameConfigJSON for the
// tag_dimensions payload it consumes).
//
// Tag forms. A city's tags are in CONFIG form — "Bay Area" for the default
// "group" dimension, "state:CA" for any other. The URL carries only the
// NORMALIZED form, always "dim:value" (?tag=group:Bay%20Area). The
// selected-filter map passed between these functions is {dim: configTag}.
window.PvmtSelectors = (function () {
    'use strict';

    // Mirrors config.DefaultTagDimension on the Go side.
    const DEFAULT_DIM = 'group';

    /**
     * normalizeTag returns the canonical "dim:value" form of a tag; a tag with
     * no colon belongs to the default dimension.
     * @param {string} tag
     */
    function normalizeTag(tag) {
        return tag.indexOf(':') === -1 ? DEFAULT_DIM + ':' + tag : tag;
    }

    // warned holds the warnings already logged: a page reads its URL more
    // than once as it boots, and says each thing once.
    /** @type {Set<string>} */
    const warned = new Set();
    /** @param {string} msg */
    function warnOnce(msg) {
        if (warned.has(msg)) return;
        warned.add(msg);
        console.warn(msg);
    }

    /**
     * parseTags reads every ?tag= param into a {dim: configTag} map, keeping
     * only "dim:value" values that exist in dims — an unknown or unprefixed
     * value is ignored rather than filtering every city away, and so is a
     * dimension with a single value (it renders no filter control). Each
     * ignored value is logged as a console warning, once per page, so a
     * mistyped link is not dropped silently. Later params win within a
     * dimension.
     * @param {URLSearchParams} params
     * @param {PvmtTagDimension[] | undefined} dims
     * @returns {Record<string, string>}
     */
    function parseTags(params, dims) {
        /** @type {Record<string, string>} */
        const out = {};
        params.getAll('tag').forEach((want) => {
            if (want.indexOf(':') === -1) {
                warnOnce('Ignoring ?tag=' + want + ': expected dimension:value, e.g. ?tag=' + normalizeTag(want));
                return;
            }
            let known = false;
            (dims || []).forEach((d) => {
                d.values.forEach((v) => {
                    if (normalizeTag(v.tag) !== want) return;
                    known = true;
                    // A dimension with one value renders no (visible) filter,
                    // so a tag in it could never be cleared: ignore it rather
                    // than apply a filter the user cannot see.
                    if (d.values.length < 2) {
                        warnOnce('Ignoring ?tag=' + want + ': every city shares it, so it filters nothing');
                        return;
                    }
                    out[d.name] = v.tag;
                });
            });
            if (!known) warnOnce('Ignoring ?tag=' + want + ': no city carries that tag');
        });
        return out;
    }

    /**
     * urlTags serializes a selected-filter map as normalized tags in dimension
     * order, ready for repeated ?tag= params.
     * @param {Record<string, string>} selected
     * @param {PvmtTagDimension[] | undefined} dims
     * @returns {string[]}
     */
    function urlTags(selected, dims) {
        /** @type {string[]} */
        const out = [];
        (dims || []).forEach((d) => {
            if (selected[d.name]) out.push(normalizeTag(selected[d.name]));
        });
        return out;
    }

    /**
     * filtersShowing is selected, or no filters when they would hide city (a
     * deep-linked ?city=, or null for none): a link to a city always lands on
     * it.
     * @param {{tags?: string[]} | null | undefined} city
     * @param {Record<string, string>} selected
     * @returns {Record<string, string>}
     */
    function filtersShowing(city, selected) {
        return city && !matches(city.tags, selected) ? {} : selected;
    }

    /**
     * matches reports whether a city carrying cityTags passes every selected
     * filter (AND across dimensions). An empty selection matches everything.
     * @param {string[] | undefined} cityTags
     * @param {Record<string, string>} selected
     */
    function matches(cityTags, selected) {
        const tags = (cityTags || []).map(normalizeTag);
        return Object.keys(selected).every((dim) => {
            return tags.indexOf(normalizeTag(selected[dim])) !== -1;
        });
    }

    /**
     * @template {{ tags?: string[] }} T
     * @param {T[]} cities
     * @param {Record<string, string>} selected
     * @returns {T[]}
     */
    function filterCities(cities, selected) {
        return cities.filter((c) => { return matches(c.tags, selected); });
    }

    /**
     * readFilters collects the non-empty values of every .tag-filter select
     * under root into a {dim: configTag} map.
     * @param {ParentNode} [root]
     * @returns {Record<string, string>}
     */
    function readFilters(root) {
        /** @type {Record<string, string>} */
        const out = {};
        Array.from((root || document).querySelectorAll('select.tag-filter')).forEach((el) => {
            const sel = /** @type {HTMLSelectElement} */ (el);
            if (sel.value) out[sel.dataset.dim || ''] = sel.value;
        });
        return out;
    }

    /**
     * writeFilters sets each .tag-filter select to selected[dim], or to "All"
     * when the dimension is unselected or the value is not one of its options.
     * @param {Record<string, string>} selected
     * @param {ParentNode} [root]
     */
    function writeFilters(selected, root) {
        Array.from((root || document).querySelectorAll('select.tag-filter')).forEach((el) => {
            const sel = /** @type {HTMLSelectElement} */ (el);
            const want = selected[sel.dataset.dim || ''] || '';
            const known = Array.from(sel.options).some((o) => { return o.value === want; });
            sel.value = known ? want : '';
        });
    }

    /**
     * narrowFilters limits each .tag-filter select under root to the values
     * still reachable given the OTHER filters' selections: an option no
     * remaining city carries is disabled and hidden, so picking a state after
     * a group offers only that group's states (and the reverse). The
     * selected value itself is never disabled, so a URL that combined two
     * filters no city satisfies still shows what it asked for.
     * @param {PvmtCity[]} cities
     * @param {Record<string, string>} selected
     * @param {ParentNode} [root]
     */
    function narrowFilters(cities, selected, root) {
        Array.from((root || document).querySelectorAll('select.tag-filter')).forEach((el) => {
            const sel = /** @type {HTMLSelectElement} */ (el);
            const dim = sel.dataset.dim || '';
            /** @type {Record<string, string>} */
            const others = {};
            Object.keys(selected).forEach((k) => { if (k !== dim && selected[k]) others[k] = selected[k]; });
            /** @type {Set<string>} */
            const reachable = new Set();
            filterCities(cities, others).forEach((c) => {
                (c.tags || []).forEach((t) => { reachable.add(normalizeTag(t)); });
            });
            Array.from(sel.options).forEach((o) => {
                if (!o.value) return; // "Any ..." always stays
                const off = !reachable.has(normalizeTag(o.value)) && o.value !== sel.value;
                o.disabled = off;
                o.hidden = off;
            });
        });
    }

    /**
     * sameFilters compares two selected-filter maps by normalized value.
     * @param {Record<string, string>} a
     * @param {Record<string, string>} b
     */
    function sameFilters(a, b) {
        const ka = Object.keys(a).filter((k) => { return a[k]; });
        const kb = Object.keys(b).filter((k) => { return b[k]; });
        if (ka.length !== kb.length) return false;
        return ka.every((k) => { return b[k] && normalizeTag(a[k]) === normalizeTag(b[k]); });
    }

    /**
     * splitCityName splits a lower-cased "place, st" at its last ", ".
     * @param {string} name
     * @returns {[string, string]}
     */
    function splitCityName(name) {
        const i = name.lastIndexOf(', ');
        return i === -1 ? [name, ''] : [name.slice(0, i), name.slice(i + 2)];
    }

    /**
     * byName orders cities as a reader alphabetizes them, the rule Go's
     * compareCityNames (internal/export) applies to cities.json:
     * case-insensitively by the place before the last ", ", then by the state
     * after it, so "Bell, CA" comes before "Bell Gardens, CA" (whole names
     * would not: ' ' sorts before ',').
     * @param {PvmtCity} a @param {PvmtCity} b
     */
    function byName(a, b) {
        const x = splitCityName(a.name.toLowerCase()), y = splitCityName(b.name.toLowerCase());
        for (let i = 0; i < 2; i++) {
            if (x[i] !== y[i]) return x[i] < y[i] ? -1 : 1;
        }
        return 0;
    }

    /**
     * rebuildCitySelect regenerates #city-select from the flat cities array
     * restricted to `selected`, in the markup the city_select partial
     * (selectors.html.tmpl) renders server-side: one <optgroup> per
     * default-dimension value in dims[0] order (a multi-tag city appears under
     * each), then untagged cities as bare <option>s, cities sorted
     * case-insensitively by name within each. An option is value, data-bbox
     * (which the index page's selectCity reads from the DOM) and the name, and
     * the one the selector lands on carries `selected`. The previous selection
     * (or `prefer`) is kept when it survives the filter, otherwise the first
     * visible city is selected; with no match the select holds one disabled
     * "No cities match" option. The tag filters in the same document are
     * narrowed to the values still reachable (narrowFilters), so both pages
     * get it from the one rebuild. Returns the selected slug, or '' when
     * nothing matches.
     * @param {HTMLSelectElement} sel
     * @param {PvmtCity[]} cities
     * @param {PvmtTagDimension[] | undefined} dims
     * @param {Record<string, string>} selected
     * @param {string} [prefer]
     * @returns {string}
     */
    function rebuildCitySelect(sel, cities, dims, selected, prefer) {
        const prev = prefer || sel.value;
        const visible = filterCities(cities, selected);
        const doc = sel.ownerDocument;
        narrowFilters(cities, selected, doc);
        sel.textContent = '';
        if (visible.length === 0) {
            const o = doc.createElement('option');
            o.value = '';
            o.disabled = true;
            o.selected = true;
            o.textContent = 'No cities match';
            sel.appendChild(o);
            return '';
        }
        /** @param {PvmtCity} c */
        function makeOption(c) {
            const o = doc.createElement('option');
            o.value = c.slug;
            o.textContent = c.name;
            if (c.bbox) o.dataset.bbox = c.bbox.join(',');
            return o;
        }
        const groupDim = dims && dims.length > 0 && dims[0].name === DEFAULT_DIM ? dims[0] : null;
        const grouped = new Set();
        if (groupDim) {
            groupDim.values.forEach((v) => {
                const members = visible.filter((c) => {
                    return (c.tags || []).indexOf(v.tag) !== -1;
                }).sort(byName);
                if (members.length === 0) return;
                const og = doc.createElement('optgroup');
                og.label = v.label;
                members.forEach((c) => { og.appendChild(makeOption(c)); grouped.add(c.slug); });
                sel.appendChild(og);
            });
        }
        visible.filter((c) => { return !grouped.has(c.slug); }).sort(byName).forEach((c) => {
            sel.appendChild(makeOption(c));
        });
        const keep = visible.some((c) => { return c.slug === prev; }) ? prev : sel.options[0].value;
        sel.value = keep;
        // Mark the landed-on option (the first, for a city listed under
        // several groups) as the partial marks the one the page opens on.
        sel.options[sel.selectedIndex].defaultSelected = true;
        return keep;
    }

    /**
     * linkQuery is the query string a link to the other page carries so it
     * opens on the same selection: "?city=<slug>&tag=dim:value…", or '' when
     * there is neither a city nor a filter.
     * @param {string | null} city
     * @param {Record<string, string>} selected
     * @param {PvmtTagDimension[] | undefined} dims
     * @returns {string}
     */
    function linkQuery(city, selected, dims) {
        const p = new URLSearchParams();
        if (city) p.set('city', city);
        urlTags(selected || {}, dims).forEach((t) => { p.append('tag', t); });
        const qs = p.toString();
        return qs ? '?' + qs : '';
    }

    return {
        normalizeTag: normalizeTag,
        parseTags: parseTags,
        urlTags: urlTags,
        matches: matches,
        filtersShowing: filtersShowing,
        filterCities: filterCities,
        readFilters: readFilters,
        writeFilters: writeFilters,
        sameFilters: sameFilters,
        rebuildCitySelect: rebuildCitySelect,
        byName: byName,
        linkQuery: linkQuery,
    };
})();
