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
        return window.PVMT_SITE || { cities: [], tag_dimensions: [], pages: [] };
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
     * tagValue is what dims say of a tag: its label, and what it means if it
     * is about the city's data. undefined for one no city has.
     * @param {string} tag
     * @param {PvmtTagDimension[] | undefined} dims
     */
    function tagValue(tag, dims) {
        return (dims || []).flatMap((d) => { return d.values; }).find((v) => { return v.tag === tag; });
    }

    /**
     * tagLabel is the text a tag is shown as: its value in dims' words, else
     * the part after the dimension.
     * @param {string} tag
     * @param {PvmtTagDimension[] | undefined} dims
     */
    function tagLabel(tag, dims) {
        const v = tagValue(tag, dims);
        return v ? v.label : tag.slice(tag.indexOf(':') + 1);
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
     * within each. The page is served with only its own city in it (the
     * city_select partial).
     *
     * inView is the page's city, which stays selected. When filters leave it
     * out it is listed first, under "In view", since filtering narrows the
     * choice of cities without changing the one on screen. A page about no
     * city passes '', and a prompt to pick one stands in its place.
     * @param {HTMLSelectElement} sel
     * @param {PvmtCity[]} cities
     * @param {PvmtTagDimension[] | undefined} dims
     * @param {PvmtFilters} filters
     * @param {string} inView
     */
    function rebuildCitySelect(sel, cities, dims, filters, inView) {
        const visible = filterCities(cities, filters);
        const doc = sel.ownerDocument;
        sel.textContent = '';
        /** @param {string} slug @param {string} name */
        function makeOption(slug, name) {
            const o = doc.createElement('option');
            o.value = slug;
            o.textContent = name;
            return o;
        }
        /** @param {string} label @param {PvmtCity[]} members */
        function addGroup(label, members) {
            const og = doc.createElement('optgroup');
            og.label = label;
            members.forEach((c) => { og.appendChild(makeOption(c.slug, c.name)); });
            sel.appendChild(og);
        }
        const kept = cities.find((c) => { return c.slug === inView; });
        if (!kept) sel.appendChild(makeOption('', 'Go to a city…'));
        else if (visible.indexOf(kept) === -1) addGroup('In view', [kept]);
        const groupDim = dims && dims.length > 0 && dims[0].name === DEFAULT_DIM ? dims[0] : null;
        const grouped = new Set();
        if (groupDim) {
            groupDim.values.forEach((v) => {
                const members = visible.filter((c) => {
                    return (c.tags || []).indexOf(v.tag) !== -1;
                }).sort(byName);
                if (members.length === 0) return;
                members.forEach((c) => { grouped.add(c.slug); });
                addGroup(v.label, members);
            });
        }
        visible.filter((c) => { return !grouped.has(c.slug); }).sort(byName).forEach((c) => {
            sel.appendChild(makeOption(c.slug, c.name));
        });
        sel.value = kept ? kept.slug : '';
        // Mark the option in view (the first, for a city listed under several
        // groups) as the default, as the served option is.
        sel.options[sel.selectedIndex].defaultSelected = true;
    }

    /**
     * onChoose runs fn with the value the reader chooses from a list that
     * otherwise shows rest: an "Add" list's prompt, or the city in view. In a
     * closed list some browsers change the value on every arrow key or
     * letter, so a change made that way waits for Enter, and is dropped when
     * the focus leaves without it.
     * @param {HTMLSelectElement} select
     * @param {string} rest
     * @param {(value: string) => void} fn
     */
    function onChoose(select, rest, fn) {
        let browsing = false;
        select.addEventListener('pointerdown', () => { browsing = false; });
        select.addEventListener('keydown', (e) => {
            if (e.key === 'Enter' && browsing && select.value !== rest) {
                // Or the key press would land on what fn focuses.
                e.preventDefault();
                browsing = false;
                fn(select.value);
                return;
            }
            // Alt+arrow, F4 and Space open the list; a space can also be
            // part of a name being typed.
            const opens = e.altKey || e.key === 'F4' || (e.key === ' ' && select.value === rest);
            browsing = !opens && e.key !== 'Enter';
        });
        select.addEventListener('change', () => { if (!browsing && select.value !== rest) fn(select.value); });
        select.addEventListener('blur', () => { browsing = false; select.value = rest; });
    }

    /**
     * pageMenu makes sel, a menu of cities or snapshots, go to the one the
     * reader picks, at the address href gives. The page shows inView alone
     * ('' for none), so the menu shows that again when Back returns to it.
     * @param {HTMLSelectElement} sel
     * @param {string} inView
     * @param {(value: string) => string} href
     */
    function pageMenu(sel, inView, href) {
        onChoose(sel, inView, (value) => { PvmtCommon.navigateTo(href(value)); });
        window.addEventListener('pageshow', () => { sel.value = inView; });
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
     * tagQuery is filters as the ?tag= pairs of a link's query.
     * @param {PvmtFilters} filters
     * @param {PvmtTagDimension[] | undefined} dims
     * @returns {string[][]}
     */
    function tagQuery(filters, dims) {
        return urlTags(filters, dims).map((t) => { return ['tag', t]; });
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
        tagValue: tagValue,
        tagLabel: tagLabel,
        describe: describe,
        matches: matches,
        filterCities: filterCities,
        tagCounts: tagCounts,
        sameFilters: sameFilters,
        rebuildCitySelect: rebuildCitySelect,
        onChoose: onChoose,
        pageMenu: pageMenu,
        syncFilterChip: syncFilterChip,
        byName: byName,
        tagQuery: tagQuery,
    };
})();
