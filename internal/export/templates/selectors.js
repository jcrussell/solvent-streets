// Shared selector logic for the index (app.js) and play (game.js) pages: the
// dimension:value tag vocabulary, ?tag= parsing, matching a city against the
// tag filters, and the client-side rebuild of #city-select when a filter
// changes. One implementation, loaded by both pages as a plain classic script
// BEFORE the page script, exposing a single window.PvmtSelectors namespace (no
// module wrapper — like app.js/game.js it is go:embed'd verbatim and loaded by
// a bare <script src>). The cities and tag dimensions come from site-data.js
// (export.SiteDataJS), which a multi-city page loads first.
//
// Tag forms. A city's tags are in CONFIG form — "Bay Area" for the default
// "group" dimension, "state:CA" for any other. The URL carries only the
// NORMALIZED form, always "dim:value" (?tag=group:Bay%20Area).
//
// The filters passed between these functions are {dim: configTag[]}. A city
// passes when it carries one of the tags listed in every dimension: "Bay Area
// or Los Angeles" and "Cited PCI".
window.PvmtSelectors = (function () {
    'use strict';

    // Mirrors config.DefaultTagDimension on the Go side.
    const DEFAULT_DIM = 'group';

    /**
     * site is the city list site-data.js sets, empty on a single-city page.
     * @returns {PvmtSite}
     */
    function site() {
        return window.PVMT_SITE || { cities: [], tag_dimensions: [] };
    }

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
     * offered reports whether a dimension can filter anything. One with a
     * single value cannot, so it gets no filter control or clickable pill.
     * @param {PvmtTagDimension} dim
     */
    function offered(dim) {
        return dim.values.length >= 2;
    }

    /**
     * dimOf is the name of the dimension tag belongs to.
     * @param {string} tag
     */
    function dimOf(tag) {
        return tag.indexOf(':') === -1 ? DEFAULT_DIM : tag.slice(0, tag.indexOf(':'));
    }

    /**
     * parseTags reads every ?tag= param into filters, keeping only
     * "dim:value" values that exist in dims — an unknown or unprefixed value
     * is ignored rather than filtering every city away, and so is a dimension
     * with a single value (offered). Each ignored value is logged as a
     * console warning, once per page, so a mistyped link is not dropped
     * silently.
     * @param {URLSearchParams} params
     * @param {PvmtTagDimension[] | undefined} dims
     * @returns {PvmtFilters}
     */
    function parseTags(params, dims) {
        /** @type {PvmtFilters} */
        let out = {};
        params.getAll('tag').forEach((want) => {
            if (want.indexOf(':') === -1) {
                warnOnce('Ignoring ?tag=' + want + ': expected dimension:value, e.g. ?tag=' + normalizeTag(want));
                return;
            }
            const dim = (dims || []).find((d) => { return d.name === dimOf(want); });
            const value = dim && dim.values.find((v) => { return normalizeTag(v.tag) === want; });
            if (!dim || !value) {
                warnOnce('Ignoring ?tag=' + want + ': no city carries that tag');
            } else if (!offered(dim)) {
                warnOnce('Ignoring ?tag=' + want + ': it is the only value, so it filters nothing');
            } else {
                out = withTag(out, value.tag);
            }
        });
        return out;
    }

    /**
     * hasTag reports whether filters list tag.
     * @param {PvmtFilters} filters @param {string} tag
     */
    function hasTag(filters, tag) {
        return (filters[dimOf(tag)] || []).indexOf(tag) !== -1;
    }

    /**
     * withTag is filters with tag added (a copy; filters unchanged).
     * @param {PvmtFilters} filters @param {string} tag
     * @returns {PvmtFilters}
     */
    function withTag(filters, tag) {
        if (hasTag(filters, tag)) return filters;
        const dim = dimOf(tag);
        return { ...filters, [dim]: (filters[dim] || []).concat(tag) };
    }

    /**
     * withoutTag is filters with tag removed (a copy; filters unchanged).
     * @param {PvmtFilters} filters @param {string} tag
     * @returns {PvmtFilters}
     */
    function withoutTag(filters, tag) {
        const dim = dimOf(tag);
        const rest = (filters[dim] || []).filter((t) => { return t !== tag; });
        const out = { ...filters };
        if (rest.length > 0) out[dim] = rest;
        else delete out[dim];
        return out;
    }

    /**
     * listTags is every tag in filters: dimensions in dims order, each one's
     * tags in the order they were picked.
     * @param {PvmtFilters} filters
     * @param {PvmtTagDimension[] | undefined} dims
     * @returns {string[]}
     */
    function listTags(filters, dims) {
        return (dims || []).flatMap((d) => { return filters[d.name] || []; });
    }

    /**
     * urlTags is listTags in normalized form, ready for repeated ?tag= params.
     * @param {PvmtFilters} filters
     * @param {PvmtTagDimension[] | undefined} dims
     * @returns {string[]}
     */
    function urlTags(filters, dims) {
        return listTags(filters, dims).map(normalizeTag);
    }

    /**
     * tagLabel is the text a tag is shown as: its value in dims' words, else
     * the part after the dimension.
     * @param {string} tag
     * @param {PvmtTagDimension[] | undefined} dims
     */
    function tagLabel(tag, dims) {
        for (const d of dims || []) {
            const v = d.values.find((x) => { return x.tag === tag; });
            if (v) return v.label;
        }
        return tag.slice(tag.indexOf(':') + 1);
    }

    /**
     * describe says what filters let through: "Bay Area or Los Angeles, Cited
     * PCI". '' with no filter.
     * @param {PvmtFilters} filters
     * @param {PvmtTagDimension[] | undefined} dims
     */
    function describe(filters, dims) {
        return (dims || []).filter((d) => { return (filters[d.name] || []).length > 0; })
            .map((d) => { return filters[d.name].map((t) => { return tagLabel(t, dims); }).join(' or '); })
            .join(', ');
    }

    /**
     * matches reports whether a city carrying cityTags passes filters. No
     * filters match everything.
     * @param {string[] | undefined} cityTags
     * @param {PvmtFilters} filters
     */
    function matches(cityTags, filters) {
        const tags = cityTags || [];
        return Object.keys(filters).every((dim) => {
            return filters[dim].length === 0 || filters[dim].some((t) => { return tags.indexOf(t) !== -1; });
        });
    }

    /**
     * @template {{ tags?: string[] }} T
     * @param {T[]} cities
     * @param {PvmtFilters} filters
     * @returns {T[]}
     */
    function filterCities(cities, filters) {
        return cities.filter((c) => { return matches(c.tags, filters); });
    }

    /**
     * tagCounts is how many cities each tag of dim would show given the other
     * dimensions' filters: what picking it leaves, or adds to the ones picked
     * in dim already.
     * @param {{ tags?: string[] }[]} cities
     * @param {PvmtFilters} filters
     * @param {PvmtTagDimension} dim
     * @returns {Map<string, number>}
     */
    function tagCounts(cities, filters, dim) {
        const left = filterCities(cities, { ...filters, [dim.name]: [] });
        return new Map(dim.values.map((v) => {
            return [v.tag, left.filter((c) => { return (c.tags || []).indexOf(v.tag) !== -1; }).length];
        }));
    }

    /**
     * sameFilters compares two filters, whatever order their tags are in.
     * @param {PvmtFilters} a
     * @param {PvmtFilters} b
     */
    function sameFilters(a, b) {
        /** @param {PvmtFilters} f */
        const key = (f) => { return Object.keys(f).flatMap((d) => { return f[d]; }).sort().join('\n'); };
        return key(a) === key(b);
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
     * @param {Record<string, any>} a @param {Record<string, any>} b
     */
    function byName(a, b) {
        const x = splitCityName(a.name.toLowerCase()), y = splitCityName(b.name.toLowerCase());
        for (let i = 0; i < 2; i++) {
            if (x[i] !== y[i]) return x[i] < y[i] ? -1 : 1;
        }
        return 0;
    }

    /**
     * rebuildCitySelect fills #city-select from the flat cities array
     * restricted to filters: one <optgroup> per default-dimension value in
     * dims[0] order (a multi-tag city appears under each), then untagged
     * cities as bare <option>s, cities sorted case-insensitively by name
     * within each. The option the selector lands on carries `selected`. The
     * page is served with only the city it opens on (the city_select partial).
     *
     * inView is the city to keep selected. When filters leave it out it is
     * listed first, under "In view", since filtering narrows the choice of
     * cities without changing the one on screen. Without one the first city
     * listed is selected, or the first of all when no city passes. Returns
     * the selected slug.
     * @param {HTMLSelectElement} sel
     * @param {PvmtCity[]} cities
     * @param {PvmtTagDimension[] | undefined} dims
     * @param {PvmtFilters} filters
     * @param {string} [inView]
     * @returns {string}
     */
    function rebuildCitySelect(sel, cities, dims, filters, inView) {
        const visible = filterCities(cities, filters);
        const doc = sel.ownerDocument;
        sel.textContent = '';
        /** @param {PvmtCity} c */
        function makeOption(c) {
            const o = doc.createElement('option');
            o.value = c.slug;
            o.textContent = c.name;
            return o;
        }
        const kept = cities.find((c) => { return c.slug === inView; }) || (visible.length === 0 ? cities.slice().sort(byName)[0] : undefined);
        if (kept && visible.indexOf(kept) === -1) {
            const og = doc.createElement('optgroup');
            og.label = 'In view';
            og.dataset.inView = '';
            og.appendChild(makeOption(kept));
            sel.appendChild(og);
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
        if (sel.options.length === 0) return '';
        const picked = kept ? kept.slug : sel.options[0].value;
        sel.value = picked;
        // Mark the landed-on option (the first, for a city listed under
        // several groups) as the default, as the served option is.
        sel.options[sel.selectedIndex].defaultSelected = true;
        return picked;
    }

    /**
     * openOn settles what a page opens on from its URL: the ?tag= filters, and
     * the city. That is ?city= when it names one, even outside the filters;
     * else fallback, the city the page was served for, unless they leave it out
     * and let others through; else the first city that passes. It rebuilds sel to match.
     * @param {HTMLSelectElement} sel
     * @param {PvmtCity[]} cities
     * @param {PvmtTagDimension[] | undefined} dims
     * @param {URLSearchParams} params
     * @param {string} [fallback]
     * @returns {{slug: string, filters: PvmtFilters}}
     */
    function openOn(sel, cities, dims, params, fallback) {
        const filters = parseTags(params, dims);
        /** @param {string | null | undefined} slug */
        const find = (slug) => { return cities.find((c) => { return c.slug === slug; }); };
        const visible = filterCities(cities, filters);
        const city = find(params.get('city')) || find(visible.length === 0 || visible.some((c) => { return c.slug === fallback; }) ? fallback : '');
        return { filters: filters, slug: rebuildCitySelect(sel, cities, dims, filters, city && city.slug) };
    }

    /**
     * syncFilterChip shows the filters in force beside the city selector on
     * #filter-chip, a button that clears them: "98 of 407 ×". Hidden when
     * there are none.
     * @param {Document} doc
     * @param {{ tags?: string[] }[]} cities
     * @param {PvmtFilters} filters
     * @param {PvmtTagDimension[] | undefined} dims
     */
    function syncFilterChip(doc, cities, filters, dims) {
        const chip = doc.getElementById('filter-chip');
        if (!chip) return;
        const what = describe(filters, dims);
        chip.hidden = what === '';
        if (chip.hidden) return;
        const shown = String(filterCities(cities, filters).length), of = ' of ' + cities.length;
        const count = shown + of;
        for (const [part, text] of [['.filter-chip-count', shown], ['.filter-chip-of', of]]) {
            const el = chip.querySelector(part);
            if (el) el.textContent = text;
        }
        const says = 'Showing ' + count + ' cities: ' + what + '. Clear the filters';
        chip.title = says;
        chip.setAttribute('aria-label', says);
    }

    /**
     * linkQuery is the query string a link to the other page carries so it
     * opens on the same selection: "?city=<slug>&tag=dim:value…", or '' when
     * there is neither a city nor a filter.
     * @param {string | null} city
     * @param {PvmtFilters} filters
     * @param {PvmtTagDimension[] | undefined} dims
     * @returns {string}
     */
    function linkQuery(city, filters, dims) {
        const p = new URLSearchParams();
        if (city) p.set('city', city);
        urlTags(filters || {}, dims).forEach((t) => { p.append('tag', t); });
        const qs = p.toString();
        return qs ? '?' + qs : '';
    }

    return {
        site: site,
        normalizeTag: normalizeTag,
        dimOf: dimOf,
        offered: offered,
        parseTags: parseTags,
        hasTag: hasTag,
        withTag: withTag,
        withoutTag: withoutTag,
        listTags: listTags,
        urlTags: urlTags,
        tagLabel: tagLabel,
        describe: describe,
        matches: matches,
        filterCities: filterCities,
        tagCounts: tagCounts,
        sameFilters: sameFilters,
        rebuildCitySelect: rebuildCitySelect,
        openOn: openOn,
        syncFilterChip: syncFilterChip,
        byName: byName,
        linkQuery: linkQuery,
    };
})();
