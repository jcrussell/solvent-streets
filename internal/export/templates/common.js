// Shared page plumbing for the index (app.js) and play (game.js) pages: number,
// money and PCI formatting, the error banner, the JSON fetch wrapper, and booting and calling
// the forecast WASM. One implementation, loaded by both pages as a plain
// classic script BEFORE the page script, exposing a single window.PvmtCommon
// namespace (no module wrapper: like the page scripts it is go:embed'd
// verbatim and loaded by a bare <script src>). The banner it drives is the
// error_banner partial in common.html.tmpl.
window.PvmtCommon = (function () {
    'use strict';

    // Every figure is formatted in one locale, whatever the browser's.
    const LOCALE = 'en-US';

    /** @param {number} abs a non-negative whole-dollar amount */
    function wholeDollars(abs) {
        return Math.round(abs).toLocaleString(LOCALE, { maximumFractionDigits: 0 });
    }

    /**
     * fmtNum is a figure rounded to a whole number, thousands separated
     * ("12,346").
     * @param {number} n
     * @returns {string}
     */
    function fmtNum(n) {
        return Math.round(n).toLocaleString(LOCALE);
    }

    /**
     * fmtNum1 is fmtNum to one decimal place ("12,345.7").
     * @param {number} n
     * @returns {string}
     */
    function fmtNum1(n) {
        return n.toLocaleString(LOCALE, { minimumFractionDigits: 1, maximumFractionDigits: 1 });
    }

    /**
     * pct1 is a fraction as a percentage to one decimal place (0.1234 is
     * "12.3%"). Like share, it never rounds a part to nothing or to all.
     * @param {number} f
     * @returns {string}
     */
    function pct1(f) {
        const v = 100 * f;
        if (v > 0 && v < 0.05) return '<0.1%';
        if (v >= 99.95 && v < 100) return '>99.9%';
        return v.toFixed(1) + '%';
    }

    /**
     * share is a fraction as a whole percentage that never rounds a part to
     * nothing or to the whole: a share above 0 and below 1% reads "<1%", one
     * above 99% and below all of it ">99%".
     * @param {number} f
     * @returns {string}
     */
    function share(f) {
        const v = 100 * f;
        if (v > 0 && v < 1) return '<1%';
        if (v > 99 && v < 100) return '>99%';
        return Math.round(v) + '%';
    }

    // The compact scales, each unit largest first: the divisor, its suffix
    // and the decimals shown at that magnitude (of the value in that unit).
    // trim drops trailing zeros ("5" not "5.0").
    /** @typedef {{ div: number, suffix: string, decimals: (x: number) => number }} CompactUnit */
    /** @type {Record<string, { trim: boolean, units: CompactUnit[] }>} */
    const COMPACT_SCALES = {
        // Money: trillions and billions to two decimals, millions and
        // thousands to one, whole dollars below $1,000.
        money: {
            trim: false,
            units: [
                { div: 1e12, suffix: 'T', decimals: () => 2 },
                { div: 1e9, suffix: 'B', decimals: () => 2 },
                { div: 1e6, suffix: 'M', decimals: () => 1 },
                { div: 1e3, suffix: 'K', decimals: () => 1 },
                { div: 1, suffix: '', decimals: () => 0 },
            ],
        },
        // Counts (legend edges): at most ~3 digits, one decimal under 10:
        // 500, 5.4K, 22K, 1.2M.
        count: {
            trim: true,
            units: [
                { div: 1e6, suffix: 'M', decimals: x => (x < 10 ? 1 : 0) },
                { div: 1e3, suffix: 'K', decimals: x => (x < 10 ? 1 : 0) },
                { div: 1, suffix: '', decimals: x => (x < 10 ? 1 : 0) },
            ],
        },
    };

    /**
     * compact renders n at its magnitude on a scale ('count' by default, or
     * 'money', which gives the body of a compact dollar amount: "1.25B",
     * "12.3M", "789"). An amount that would round up to 1000 of a unit is
     * shown in the next unit (999,960 is "1.0M" on the money scale and "1M"
     * on the count scale, never "1000K").
     * @param {number} n
     * @param {'count' | 'money'} [scale]
     * @returns {string}
     */
    function compact(n, scale) {
        const { trim, units } = COMPACT_SCALES[scale || 'count'];
        const abs = Math.abs(n);
        /** @param {CompactUnit} u */
        const shown = (u) => {
            const x = abs / u.div;
            const d = u.decimals(x);
            if (!trim) return x.toFixed(d);
            const pow = Math.pow(10, d);
            return String(Math.round(x * pow) / pow);
        };
        let i = 0;
        for (; i < units.length - 1; i++) {
            if (abs >= units[i].div || Number(shown(units[i + 1])) >= 1000) break;
        }
        const body = shown(units[i]);
        // A small negative that rounds to zero is not "-0".
        return (n < 0 && Number(body) !== 0 ? '-' : '') + body + units[i].suffix;
    }

    /**
     * fmtMoney is the one dollar formatter. Compact by default ("$1.25B",
     * "$12.3M", "$45.6K", "$789"); { full: true } gives whole dollars with
     * thousands separators at any size ("$12,345,678"), for table cells that
     * list exact amounts. A negative amount carries a leading minus
     * ("-$1.2M"); a missing or non-finite one reads "$0".
     * @param {number | null | undefined} n
     * @param {{ full?: boolean }} [opts]
     * @returns {string}
     */
    function fmtMoney(n, opts) {
        if (n == null || !Number.isFinite(n)) return '$0';
        const abs = Math.abs(n);
        const body = opts && opts.full ? wholeDollars(abs) : compact(abs, 'money');
        // A small negative that rounds to zero is not "-$0".
        const negative = n < 0 && body !== '0';
        return (negative ? '-' : '') + '$' + body;
    }

    /**
     * shownPCI is the whole number a page shows for a PCI: the value at the
     * precision the export writes it (forecast_defaults.pci_decimals),
     * rounded, as Go's forecast.ShownPCI picks a year's tiers. A live (WASM)
     * PCI is unrounded; one from scenarios.json is already at that
     * precision, so both show the same number.
     * @param {number} pci
     * @returns {number}
     */
    function shownPCI(pci) {
        const pow = Math.pow(10, window.PVMT_CONFIG.forecast_defaults.pci_decimals || 0);
        return Math.round(Math.round(pci * pow) / pow);
    }

    /**
     * markPressed shows which button of a toggle group is on: the .active
     * class the stylesheet draws, and aria-pressed for assistive technology.
     * @param {Iterable<HTMLElement>} buttons
     * @param {(b: HTMLElement) => boolean} isOn
     */
    function markPressed(buttons, isOn) {
        for (const b of buttons) {
            const on = !!isOn(b);
            b.classList.toggle('active', on);
            b.setAttribute('aria-pressed', String(on));
        }
    }

    // Typed DOM accessors: one audited type-assertion each so the pages' call
    // sites read straight (el.value / el.dataset / …) under tsc --checkJs
    // instead of casting inline at every lookup. Non-null by design, matching
    // the pages' assume-present style; the few genuinely optional nodes keep
    // their own runtime `if (el)` guards, which stay correct even though the
    // type says non-null.
    /** @param {string} id @returns {HTMLElement} */
    function elementById(id) { return /** @type {HTMLElement} */ (document.getElementById(id)); }
    /** @param {string} id @returns {HTMLInputElement} */
    function inputById(id) { return /** @type {HTMLInputElement} */ (document.getElementById(id)); }
    /** @param {string} id @returns {HTMLSelectElement} */
    function selectById(id) { return /** @type {HTMLSelectElement} */ (document.getElementById(id)); }
    /** @param {string} id @returns {HTMLButtonElement} */
    function buttonById(id) { return /** @type {HTMLButtonElement} */ (document.getElementById(id)); }
    /** @param {string} id @returns {HTMLCanvasElement} */
    function canvasById(id) { return /** @type {HTMLCanvasElement} */ (document.getElementById(id)); }
    /** @param {string} sel @param {ParentNode} [root] @returns {HTMLElement} */
    function queryEl(sel, root) { return /** @type {HTMLElement} */ ((root || document).querySelector(sel)); }
    /** @param {string} sel @param {ParentNode} [root] @returns {HTMLInputElement} */
    function queryInput(sel, root) { return /** @type {HTMLInputElement} */ ((root || document).querySelector(sel)); }
    /** @param {string} sel @param {ParentNode} [root] @returns {HTMLElement[]} */
    function queryAll(sel, root) { return /** @type {HTMLElement[]} */ (Array.from((root || document).querySelectorAll(sel))); }

    /**
     * siteURL is the address of a path given from the site root, relative to
     * this page (PVMT_CONFIG.root is the way back up).
     * @param {string} path
     */
    function siteURL(path) {
        return (window.PVMT_CONFIG.root || '') + path;
    }

    // The site's addresses, as internal/export/layout.go lays them out. The
    // path says what a page is about and the query how it is viewed: a city's
    // page is at cities/<slug>/ (the site root on a single-city site), its
    // Play page and its data files are under that, and a multi-city site's
    // pages about no one city are folders at the root.
    const SITE_PAGES = ['explore', 'compare', 'totals', 'about'];

    /**
     * cityPath is a city's folder from the site root (CityPath on the Go
     * side), '' for a single-city site's one city.
     * @param {string} slug
     * @returns {string}
     */
    function cityPath(slug) {
        return slug ? 'cities/' + slug + '/' : '';
    }

    /**
     * pageLink is the address of a page: a tab of the city slug's page, its
     * Play page ('play'), or one of a multi-city site's own pages, which the
     * slug does not touch. query is what else it carries. A city's page opens
     * on Summary, so that tab goes without saying. Every link and every
     * address the scripts write comes from here (TemplateData.TabHref is the
     * same rule for the page as served).
     * @param {string} name
     * @param {string} slug
     * @param {string[][]} [query]
     * @returns {string}
     */
    function pageLink(name, slug, query) {
        const siteWide = !!window.PVMT_SITE && SITE_PAGES.includes(name);
        const path = siteWide ? name + '/' : cityPath(slug) + (name === 'play' ? 'play/' : '');
        const tab = siteWide || name === 'play' || name === 'summary' ? [] : [['tab', name]];
        const qs = new URLSearchParams(tab.concat(query || [])).toString();
        return (siteURL(path) || './') + (qs ? '?' + qs : '');
    }

    /**
     * dataURL is the URL of one of a city's data files, asking for the
     * named snapshot's copy when snapshot is non-empty.
     * @param {string} slug
     * @param {string} file
     * @param {string} [snapshot]
     * @returns {string}
     */
    function dataURL(slug, file, snapshot) {
        return siteURL(cityPath(slug) + 'data/' + file) + (snapshot ? '?snapshot=' + encodeURIComponent(snapshot) : '');
    }

    /**
     * navigateTo is the one place a script leaves the page for another.
     * @param {string} href
     */
    function navigateTo(href) {
        // Test seam: jsdom cannot navigate, so the harness installs
        // window.__pvmtNavigate to see where the page would have gone.
        if (typeof window.__pvmtNavigate === 'function') window.__pvmtNavigate(new URL(href, location.href));
        else location.assign(href);
    }

    // The city last viewed in this browser tab, which the pages about no one
    // city lead back to. Storage can be turned off, which costs only that.
    const LAST_CITY_KEY = 'pvmtCity';
    /** @param {string} slug */
    function rememberCity(slug) {
        try { sessionStorage.setItem(LAST_CITY_KEY, slug); } catch (e) { /* storage disabled */ }
    }
    /** @returns {string | null} */
    function lastCity() {
        try { return sessionStorage.getItem(LAST_CITY_KEY); } catch (e) { return null; }
    }

    /**
     * eachPolygon calls fn with the rings (outer first) of every polygon in a
     * GeoJSON feature list: a Polygon is one, a MultiPolygon each of its
     * parts. Features with no or another geometry are skipped.
     * @param {any[] | null | undefined} features
     * @param {(rings: number[][][]) => void} fn
     */
    function eachPolygon(features, fn) {
        for (const f of features || []) {
            const g = f && f.geometry;
            if (!g) continue;
            if (g.type === 'Polygon') fn(g.coordinates);
            else if (g.type === 'MultiPolygon') for (const poly of g.coordinates) fn(poly);
        }
    }

    /**
     * ringsBounds is the [[west, south], [east, north]] box of every vertex
     * of rings, or null when there is none. It is a loop, not
     * Math.min(...all), which overflows the call stack on a large city
     * (Houston's board holds over 100k vertices).
     * @param {Iterable<number[][]>} rings
     * @returns {[[number, number], [number, number]] | null}
     */
    function ringsBounds(rings) {
        let west = Infinity, south = Infinity, east = -Infinity, north = -Infinity;
        for (const ring of rings) {
            for (const c of ring) {
                if (c[0] < west) west = c[0];
                if (c[0] > east) east = c[0];
                if (c[1] < south) south = c[1];
                if (c[1] > north) north = c[1];
            }
        }
        return west <= east ? [[west, south], [east, north]] : null;
    }

    // The plain padding a map fit uses, and the least map (px, each way) a
    // padded fit must leave.
    const FIT_PAD = 40;
    const FIT_MIN_VIEW = 120;

    /**
     * fitPadding is the padding a map fit uses when panels float over the
     * map: each overlay pads the side it covers by how far it reaches in
     * from it, so the fitted shape is not drawn under a panel. An overlay
     * near a corner hugs whichever side costs the smaller strip of map. A
     * missing or hidden overlay (no box) pads nothing, and a padding that
     * would leave too little map falls back to the plain one, since MapLibre
     * refuses a fit that cannot be made.
     * @param {Element | null} mapEl
     * @param {(Element | null)[]} overlayEls
     * @returns {{ top: number, right: number, bottom: number, left: number }}
     */
    function fitPadding(mapEl, overlayEls) {
        const pad = { top: FIT_PAD, right: FIT_PAD, bottom: FIT_PAD, left: FIT_PAD };
        if (!mapEl) return pad;
        const m = mapEl.getBoundingClientRect();
        if (!m.width || !m.height) return pad;
        const out = { ...pad };
        for (const el of overlayEls) {
            if (!el) continue;
            const p = el.getBoundingClientRect();
            if (!p.width || !p.height) continue;
            const top = (p.top + p.bottom) / 2 < m.top + m.height / 2;
            const left = (p.left + p.right) / 2 < m.left + m.width / 2;
            const vertical = Math.max(0, top ? p.bottom - m.top : m.bottom - p.top);
            const horizontal = Math.max(0, left ? p.right - m.left : m.right - p.left);
            if (vertical * m.width <= horizontal * m.height) {
                const side = top ? 'top' : 'bottom';
                out[side] = Math.max(out[side], Math.round(vertical) + FIT_PAD);
            } else {
                const side = left ? 'left' : 'right';
                out[side] = Math.max(out[side], Math.round(horizontal) + FIT_PAD);
            }
        }
        if (m.width - out.left - out.right < FIT_MIN_VIEW || m.height - out.top - out.bottom < FIT_MIN_VIEW) return pad;
        return out;
    }

    /**
     * showError reports a failure where the reader can see it: one line in
     * the page's error banner (the error_banner partial), which it reveals,
     * and console.error for the developer. label names what failed (a URL, a
     * WASM export); detail says how.
     * @param {string} label
     * @param {string} [detail]
     */
    function showError(label, detail) {
        console.error('[pvmt]', label, detail);
        const banner = document.getElementById('error-banner');
        const list = document.getElementById('error-banner-list');
        if (!banner || !list) return;
        const li = document.createElement('li');
        li.textContent = label + (detail ? ' (' + detail + ')' : '');
        list.appendChild(li);
        banner.hidden = false;
    }

    // The banner's Dismiss button hides it; the next error reveals it again
    // with the earlier lines still listed.
    {
        const banner = document.getElementById('error-banner');
        const dismiss = document.getElementById('error-banner-dismiss');
        if (banner && dismiss) dismiss.addEventListener('click', () => { banner.hidden = true; });
    }

    // The work-in-progress notice (the wip_banner partial) hides for the
    // rest of the visit once dismissed, and gives its height back to the
    // page: each page offsets its bar and panels by --banner-h.
    {
        const KEY = 'pvmtWipDismissed';
        const banner = document.getElementById('wip-banner');
        const dismiss = document.getElementById('wip-dismiss');
        const hide = () => {
            if (!banner) return;
            banner.hidden = true;
            document.documentElement.style.setProperty('--banner-h', '0px');
            window.dispatchEvent(new Event('resize'));
        };
        let dismissed = false;
        try { dismissed = sessionStorage.getItem(KEY) === '1'; } catch (e) { /* storage disabled */ }
        if (dismissed) hide();
        if (dismiss) dismiss.addEventListener('click', () => {
            try { sessionStorage.setItem(KEY, '1'); } catch (e) { /* storage disabled */ }
            hide();
            // The button is gone with the notice: focus goes on to the
            // page's first control, not back to the top of the document.
            const next = Array.from(document.querySelectorAll('a[href], button')).find(el => !banner || !banner.contains(el));
            if (next instanceof HTMLElement) next.focus();
        });
    }

    /** @param {unknown} err */
    function errorText(err) {
        return (err && /** @type {any} */ (err).message) || String(err);
    }

    /**
     * loadJSON fetches and parses a JSON file. A file the site does not have
     * (404) resolves to null, and one that failed to load to undefined, so a
     * caller that must can tell "none" from "could not be loaded". Both are
     * reported through showError; opts.silent404 leaves out the 404, for
     * files a site legitimately may not have.
     * @param {string} url
     * @param {{ silent404?: boolean }} [opts]
     * @returns {Promise<any>}
     */
    async function loadJSON(url, opts) {
        try {
            const resp = await fetch(url);
            if (!resp.ok) {
                const absent = resp.status === 404;
                if (!(absent && opts && opts.silent404)) showError(url, 'HTTP ' + resp.status);
                return absent ? null : undefined;
            }
            return await resp.json();
        } catch (err) {
            showError(url, errorText(err));
            return undefined;
        }
    }

    /**
     * callWasm calls one of the forecast WASM's exports (window[fnName]:
     * JSON-string out, may throw) and returns its parsed result. A missing
     * export, a throw, an unparsable response or an {"error": ...} envelope
     * is reported through showError under label (fnName when omitted) and
     * returns null; callers check for null and bail.
     * @param {string} fnName
     * @param {any[]} args
     * @param {string} [label]
     * @returns {any}
     */
    function callWasm(fnName, args, label) {
        const what = label || fnName;
        // window is indexed by a runtime string, so one `any` hop here; WasmFn
        // (globals.d.ts) carries the call signature through the rest.
        /** @type {WasmFn | undefined} */
        const fn = /** @type {any} */ (window)[fnName];
        if (typeof fn !== 'function') {
            showError(what, 'WASM function not registered');
            return null;
        }
        let raw;
        try {
            raw = fn(...args);
        } catch (err) {
            showError(what, errorText(err));
            return null;
        }
        let parsed;
        try {
            parsed = JSON.parse(raw);
        } catch (err) {
            showError(what, 'invalid response: ' + errorText(err));
            return null;
        }
        if (parsed && parsed.error) {
            showError(what, parsed.error);
            return null;
        }
        return parsed;
    }

    /**
     * assetURL is the URL to load the site-root asset name by: the
     * content-hashed one the export put in PVMT_CONFIG.assets, so a deploy
     * cannot pair a new page with a cached old copy, else the bare name.
     * @param {string} name
     * @returns {string}
     */
    function assetURL(name) {
        const urls = window.PVMT_CONFIG && window.PVMT_CONFIG.assets;
        return (urls && urls[name]) || siteURL(name);
    }

    /**
     * goRuntime resolves once the Go WASM runtime constructor (wasm_exec.js)
     * is defined, loading that script when the page has not already.
     * @returns {Promise<void>}
     */
    function goRuntime() {
        if (typeof Go !== 'undefined') return Promise.resolve();
        return new Promise((resolve, reject) => {
            const script = document.createElement('script');
            script.src = assetURL('wasm_exec.js');
            script.onload = function () { resolve(); };
            script.onerror = function () { reject(new Error('could not load wasm_exec.js')); };
            document.head.appendChild(script);
        });
    }

    /** @type {Promise<void> | null} */
    let wasmBoot = null;

    /**
     * loadWasm boots the forecast WASM (pvmt.wasm) once per page and resolves
     * when its exports are registered on window; it rejects when the browser
     * has no WebAssembly or either file fails to load. The caller decides how
     * to report a rejection: the dashboard works without the simulator, the
     * game does not.
     * @returns {Promise<void>}
     */
    function loadWasm() {
        if (!wasmBoot) {
            wasmBoot = (async function () {
                if (typeof WebAssembly === 'undefined') throw new Error('WebAssembly unavailable');
                await goRuntime();
                const go = new Go();
                const result = await WebAssembly.instantiateStreaming(fetch(assetURL('pvmt.wasm')), go.importObject);
                go.run(result.instance);
            })();
        }
        return wasmBoot;
    }


    /**
     * roadsForecast is forecast.json's roads entry, null when there is no
     * forecast or no roads in it.
     * @param {any} forecast
     * @returns {any}
     */
    function roadsForecast(forecast) {
        return (Array.isArray(forecast) && forecast.find(f => f.resource_type === 'roads')) || null;
    }

    /**
     * citedBudget is the city's cited annual street budget, which forecast.json
     * carries on the roads entry only; 0 when it has none.
     * @param {any} forecast
     * @returns {number}
     */
    function citedBudget(forecast) {
        const roads = roadsForecast(forecast);
        return roads && roads.current_budget > 0 ? roads.current_budget : 0;
    }

    /**
     * fundedShareText is the share of the hold-steady budget a budget covers,
     * as a whole percent. A budget short of it rounds down, so a city short
     * of need never reads as fully funded; one within a dollar of it holds
     * the streets steady, since a link carries whole dollars.
     * @param {number} budget
     * @param {number} holdSteady
     */
    function fundedShareText(budget, holdSteady) {
        const pct = 100 * budget / holdSteady;
        return (budget > holdSteady - 1 ? Math.round(pct) : Math.min(99, Math.floor(pct))) + '%';
    }

    /**
     * inYearsText is a forecast year as a count of years from the city's
     * snapshot ("In 13 yrs" for forecast year 14). Year 1 is the snapshot's
     * own year, so forecast year N falls N - 1 years on, and every page names
     * the same year.
     * @param {number} year
     */
    function inYearsText(year) {
        const n = year - 1;
        return n <= 0 ? 'This year' : 'In ' + n + (n === 1 ? ' yr' : ' yrs');
    }

    /**
     * scopeCohorts is a forecast seed's cohorts for a scope. 'all' is every
     * jurisdiction's. 'city' is what the city maintains, which for a
     * resource the city has no city-scope cohorts of is none of it. A city
     * with no city-scope cohorts at all has only the all-jurisdiction view.
     * This is the rule forecast.json and scenarios.json are built with (Go:
     * buildResourceForecast, collectCohortSeeds).
     * @param {any} seed
     * @param {string} scope
     * @returns {any[]}
     */
    function scopeCohorts(seed, scope) {
        const city = (seed && seed.city_cohorts) || [];
        return scope === 'all' || city.length === 0 ? (seed && seed.cohorts) || [] : city;
    }


    /**
     * hexgridReadable reports whether hexgrid.geojson is in the format this
     * page reads (export.HexGridFileVersion, injected as
     * PVMT_CONFIG.hexgrid_version), and shows the error banner, naming
     * label, when it is not. Misreading a changed property shape fails
     * silently (a plausible wrong map or board), so both pages refuse it.
     * @param {any} hexgrid
     * @param {string} label
     * @returns {boolean}
     */
    function hexgridReadable(hexgrid, label) {
        const want = window.PVMT_CONFIG.hexgrid_version;
        if (hexgrid.v === want) return true;
        showError(label, 'unsupported hexgrid format (expected v' + want + ') — re-export this site with a current pvmt');
        return false;
    }

    /**
     * hexScope is one hexgrid feature's per-resource coverage in scope ("all"
     * or "city"). A hex whose city coverage equals its every-owner coverage
     * is written once, as "all" with city_same set.
     * @param {any} props
     * @param {string} scope
     * @returns {any}
     */
    function hexScope(props, scope) {
        return scope === 'city' && props.city_same ? props.all : props[scope];
    }

    // osmStyle is the MapLibre style both pages draw on: OpenStreetMap's
    // raster tiles, with their attribution.
    /** @returns {any} */
    function osmStyle() {
        return {
            version: 8,
            sources: { osm: { type: 'raster', tiles: ['https://tile.openstreetmap.org/{z}/{x}/{y}.png'], tileSize: 256, attribution: '&copy; <a href="https://www.openstreetmap.org/copyright" target="_blank" rel="noopener">OpenStreetMap</a> contributors' } },
            layers: [{ id: 'osm', type: 'raster', source: 'osm', minzoom: 0, maxzoom: 19 }]
        };
    }

    // webglAvailable reports whether the browser can give a canvas a WebGL
    // context, which MapLibre needs to draw anything.
    function webglAvailable() {
        try {
            const canvas = document.createElement('canvas');
            return !!(canvas.getContext('webgl2') || canvas.getContext('webgl'));
        } catch (e) {
            return false;
        }
    }

    /**
     * mapUnavailable puts message over the map container, in place of a map
     * the browser cannot draw.
     * @param {HTMLElement | null} container
     * @param {string} message
     */
    function mapUnavailable(container, message) {
        if (!container || container.querySelector('.map-unavailable')) return;
        const note = document.createElement('div');
        note.className = 'map-unavailable';
        note.setAttribute('role', 'status');
        note.textContent = message;
        // The note fills the container, which a failed map left unpositioned.
        if (getComputedStyle(container).position === 'static') container.style.position = 'relative';
        container.appendChild(note);
    }

    /**
     * createMap builds a page's MapLibre map. When the browser cannot draw
     * one (the library is missing, WebGL is off or unsupported, or the
     * constructor throws) it shows message in the container instead and
     * returns null, so the caller can carry on without a map. An error
     * MapLibre reports before the style is in, from no source or tile, means
     * the map will never draw, and shows the same message. The map stays
     * north up and flat: the pages have no control to turn it back, and a
     * dragged region is a box on the screen.
     * @param {maplibregl.MapOptions & { container: string }} options
     * @param {string} message
     * @returns {maplibregl.Map | null}
     */
    function createMap(options, message) {
        const container = document.getElementById(options.container);
        if (typeof maplibregl === 'undefined' || !webglAvailable()) {
            mapUnavailable(container, message);
            return null;
        }
        /** @type {maplibregl.Map} */
        let map;
        try {
            map = new maplibregl.Map(Object.assign({ dragRotate: false, touchPitch: false, maxPitch: 0 }, options));
            map.touchZoomRotate.disableRotation();
            map.keyboard.disableRotation();
        } catch (err) {
            console.warn('map unavailable:', err);
            mapUnavailable(container, message);
            return null;
        }
        // Latched, not asked of the map each time: isStyleLoaded() is false
        // again whenever a source is loading, on a map that draws.
        let styleIn = false;
        map.once('style.load', () => { styleIn = true; });
        map.on('error', (/** @type {any} */ e) => {
            if (styleIn || (e && (e.sourceId || e.tile))) return;
            console.warn('map failed:', e && e.error);
            mapUnavailable(container, message);
        });
        return map;
    }

    /**
     * setTapDragZoom turns on or off the zoom of a tap followed at once by a
     * one-finger drag, which two quick strokes would set off where a finger
     * draws. MapLibre has no call for it apart from the pinch's, so this
     * reaches for its private handler, and does nothing without one.
     * @param {maplibregl.Map} map
     * @param {boolean} on
     */
    function setTapDragZoom(map, on) {
        const pinch = map.touchZoomRotate;
        const tapDrag = pinch && pinch._tapDragZoom;
        if (!tapDrag) return;
        if (on) tapDrag.enable();
        else tapDrag.disable();
    }

    /**
     * inertMap stands in for a map createMap could not build: it draws
     * nothing, holds no sources or layers, and runs a 'load' or 'style.load'
     * listener at once, so a page that waits on the map to load its data goes
     * on without one. It carries only the calls the pages make.
     * @returns {maplibregl.Map}
     */
    function inertMap() {
        const nothing = () => undefined;
        const self = {
            on: () => self,
            off: () => self,
            once: (/** @type {string} */ ev, /** @type {() => void} */ fn) => {
                if (ev === 'load' || ev === 'style.load') setTimeout(fn, 0);
                return self;
            },
            addControl: () => self,
            addSource: nothing, getSource: nothing, removeSource: nothing,
            addLayer: nothing, getLayer: nothing, removeLayer: nothing,
            setPaintProperty: nothing, setLayoutProperty: nothing, setFeatureState: nothing,
            fitBounds: nothing, panBy: nothing, resize: nothing,
            queryRenderedFeatures: () => [],
            unproject: () => ({ lng: 0, lat: 0 }),
            getCanvas: () => document.createElement('canvas'),
            dragPan: { enable: nothing, disable: nothing },
        };
        return /** @type {maplibregl.Map} */ (/** @type {unknown} */ (self));
    }

    // storageGet and storageSet read and write localStorage, which throws
    // when storage is disabled (private browsing): a read then finds nothing
    // and a write is dropped.
    /** @param {string} key @returns {string | null} */
    function storageGet(key) {
        try { return localStorage.getItem(key); } catch (e) { return null; }
    }
    /** @param {string} key @param {string} value */
    function storageSet(key, value) {
        try { localStorage.setItem(key, value); } catch (e) { /* storage disabled */ }
    }

    // cssVar is the value of a theme token (common.css) as the page's
    // current theme sets it: the pages paint the map and charts with these,
    // holding no color of their own.
    /** @param {string} name @returns {string} */
    function cssVar(name) {
        return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
    }

    // UTM constants, as simplefeatures' carto.UTM (the exporter's projection)
    // defines them: WGS84's semi-major axis and its rounded e², the UTM
    // scale factor and false easting.
    const UTM_A = 6378137;
    const UTM_K0 = 0.9996;
    const UTM_E2 = 0.00669438;
    const UTM_FALSE_EASTING = 500e3;

    /**
     * utmToLonLat is carto.UTM.Reverse (Snyder's inverse Transverse
     * Mercator), term for term, so a vertex rebuilt here rounds to the
     * coordinate the exporter would have written.
     * @param {number} zone UTM zone, 1..60
     * @param {boolean} north northern hemisphere
     * @param {number} easting meters
     * @param {number} northing meters
     * @returns {[number, number]} [lon, lat] degrees
     */
    function utmToLonLat(zone, north, easting, northing) {
        const a = UTM_A, k0 = UTM_K0, e2 = UTM_E2;
        const e4 = e2 * e2, e6 = e4 * e2;
        const y = northing - (north ? 0 : 10e6);
        const x = easting - UTM_FALSE_EASTING;
        const eps = (1 - Math.sqrt(1 - e2)) / (1 + Math.sqrt(1 - e2));
        const M = y / k0;
        const mu = M / (a * (1 - e2 / 4 - 3 * e4 / 64 - 5 * e6 / 256));
        const eps2 = eps * eps, eps3 = eps2 * eps, eps4 = eps3 * eps;
        const J1 = 3 * eps / 2 - 27 * eps3 / 32;
        const J2 = 21 * eps2 / 16 - 55 * eps4 / 32;
        const J3 = 151 * eps3 / 96;
        const J4 = 1097 * eps4 / 512;
        const phi0 = mu + J1 * Math.sin(2 * mu) + J2 * Math.sin(4 * mu) + J3 * Math.sin(6 * mu) + J4 * Math.sin(8 * mu);
        const ee2 = e2 / (1 - e2);
        const sin0 = Math.sin(phi0), cos0 = Math.cos(phi0), tan0 = Math.tan(phi0);
        const C1 = ee2 * cos0 * cos0;
        const T1 = tan0 * tan0;
        const N1 = a / Math.sqrt(1 - e2 * sin0 * sin0);
        const R1 = a * (1 - e2) / Math.pow(1 - e2 * sin0 * sin0, 1.5);
        const D = x / (N1 * k0);
        const D2 = D * D, D3 = D2 * D, D4 = D3 * D, D5 = D4 * D, D6 = D5 * D;
        const Q1 = N1 * tan0 / R1;
        const Q2 = (5 + 3 * T1 + 10 * C1 - 4 * C1 * C1 - 9 * ee2) * D4 / 24;
        const Q3 = (61 + 90 * T1 + 298 * C1 + 45 * T1 * T1 - 3 * C1 * C1 - 252 * ee2) * D6 / 720;
        const phi = phi0 - Q1 * (D2 / 2 - Q2 + Q3);
        const Q4 = (1 + 2 * T1 + C1) * D3 / 6;
        const Q5 = (5 - 2 * C1 + 28 * T1 - 3 * C1 * C1 + 8 * ee2 + 24 * T1 * T1) * D5 / 120;
        const lambda0 = ((zone - 1) * 6 - 180 + 3) * Math.PI / 180;
        const lambda = lambda0 + (D - Q4 + Q5) / cos0;
        return [lambda * 180 / Math.PI, phi * 180 / Math.PI];
    }

    /**
     * roundTo is geo.RoundTo: half away from zero, zero passed through.
     * @param {number} v @param {number} pow 10^decimals
     */
    function roundTo(v, pow) {
        if (v === 0) return v;
        return Math.sign(v) * Math.round(Math.abs(v) * pow) / pow;
    }

    /**
     * latticeHexGeometry rebuilds a whole hex's GeoJSON polygon from its id
     * ("hex:{col}:{row}") and the hexgrid's lattice, as geo.HexGrid places
     * it (flat-top, odd columns half a row up) and the exporter encodes it.
     * null for an id that is not a lattice id.
     * @param {string} id
     * @param {{hex_edge_m: number, utm_zone: string, coordinate_decimals: number}} lattice
     * @returns {{type: 'Polygon', coordinates: number[][][]} | null}
     */
    function latticeHexGeometry(id, lattice) {
        const m = /^hex:(-?\d+):(-?\d+)$/.exec(id);
        const z = /^(\d{2})([NS])$/.exec(lattice.utm_zone || '');
        const edge = lattice.hex_edge_m;
        if (!m || !z || !(edge > 0)) return null;
        const col = Number(m[1]), row = Number(m[2]);
        const zone = Number(z[1]), north = z[2] === 'N';
        const pow = Math.pow(10, lattice.coordinate_decimals);
        const w = 2 * edge;
        const h = Math.sqrt(3) * edge;
        const cx = col * (w * 3 / 4);
        let cy = row * h;
        if (col % 2 !== 0) cy += h / 2;
        const ring = [];
        for (let i = 0; i < 6; i++) {
            const angle = i * Math.PI / 3;
            const ll = utmToLonLat(zone, north, cx + edge * Math.cos(angle), cy + edge * Math.sin(angle));
            ring.push([roundTo(ll[0], pow), roundTo(ll[1], pow)]);
        }
        ring.push(ring[0].slice());
        return { type: 'Polygon', coordinates: [ring] };
    }

    /**
     * fillHexGeometry gives every hexgrid.geojson feature that carries no
     * geometry (a hex the boundary clip left whole) its lattice hexagon, in
     * place, so the file reads as plain GeoJSON afterwards. A feature that
     * cannot be rebuilt (no lattice, or an id off the lattice) is dropped.
     * @param {{lattice?: any, features?: any[]}} fc
     */
    function fillHexGeometry(fc) {
        if (!fc || !Array.isArray(fc.features)) return fc;
        const lattice = fc.lattice;
        fc.features = fc.features.filter((f) => {
            if (f.geometry) return true;
            const g = lattice && f.properties ? latticeHexGeometry(f.properties.id, lattice) : null;
            if (!g) return false;
            f.geometry = g;
            return true;
        });
        return fc;
    }

    return {
        fillHexGeometry: fillHexGeometry,
        cssVar: cssVar,
        osmStyle: osmStyle,
        createMap: createMap,
        setTapDragZoom: setTapDragZoom,
        inertMap: inertMap,
        storageGet: storageGet,
        storageSet: storageSet,
        fmtNum: fmtNum,
        fmtNum1: fmtNum1,
        pct1: pct1,
        share: share,
        compact: compact,
        fmtMoney: fmtMoney,
        shownPCI: shownPCI,
        markPressed: markPressed,
        siteURL: siteURL,
        pageLink: pageLink,
        dataURL: dataURL,
        navigateTo: navigateTo,
        rememberCity: rememberCity,
        lastCity: lastCity,
        eachPolygon: eachPolygon,
        ringsBounds: ringsBounds,
        fitPadding: fitPadding,
        elementById: elementById,
        inputById: inputById,
        selectById: selectById,
        buttonById: buttonById,
        canvasById: canvasById,
        queryEl: queryEl,
        queryInput: queryInput,
        queryAll: queryAll,
        showError: showError,
        errorText: errorText,
        loadJSON: loadJSON,
        callWasm: callWasm,
        loadWasm: loadWasm,
        roadsForecast: roadsForecast,
        citedBudget: citedBudget,
        fundedShareText: fundedShareText,
        inYearsText: inYearsText,
        scopeCohorts: scopeCohorts,
        hexgridReadable: hexgridReadable,
        hexScope: hexScope,
    };
})();
