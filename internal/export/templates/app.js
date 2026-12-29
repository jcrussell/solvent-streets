        // Config injected by the template as window.PVMT_CONFIG (see
        // TemplateData.IndexConfigJSON in internal/export/meta.go).
        const PVMT_CONFIG = window.PVMT_CONFIG;
        // Number and money formatting, the error banner and the JSON fetch
        // wrapper are the shared ones from common.js, which the page loads
        // before this script.
        const { fmtNum, fmtNum1, pct1, share, compact, fmtMoney, shownPCI, markPressed, showError, loadJSON } = PvmtCommon;

        // Multi-city data prefix
        const { cityPrefix, slugOfPrefix } = PvmtCommon;
        const { storageGet, storageSet, cssVar } = PvmtCommon;
        const { roadsForecast, citedBudget, fundedShareText, inYearsText, hexgridReadable, hexScope } = PvmtCommon;
        // CITIES is the site's city list (site-data.js): [] on a single-city page.
        var CITIES = PvmtSelectors.site().cities;
        var DATA_PREFIX = CITIES.length > 0 ? cityPrefix(CITIES[0].slug) : '';
        /** @param {string} slug */
        const cityBySlug = (slug) => CITIES.find(c => c.slug === slug) || null;
        // activeTab is the id of the tab in view (its button's data-tab), ''
        // before any is active.
        /** @returns {string} */
        function activeTab() {
            const btn = queryEl('.tab-btn.active');
            return (btn && btn.dataset.tab) || '';
        }

        // Typed DOM accessors (common.js): one audited type-assertion each so
        // the call sites below read straight under tsc --checkJs.
        const { elementById, inputById, selectById, buttonById, canvasById, queryEl, queryInput, queryAll } = PvmtCommon;

        // Tag dimensions for the filters (PvmtSelectors, selectors.js); [] on
        // a single-city page, which has no selector to filter.
        const TAG_DIMS = PvmtSelectors.site().tag_dimensions;

        // MAX_SCORED_COVERAGE is the largest multiple of its hold-steady cost a
        // city's budget is scored at (forecast.MaxScoredCoverage says why).
        const MAX_SCORED_COVERAGE = Number(PVMT_CONFIG.max_scored_coverage);
        // coverageText is the share of the hold-steady budget a budget covers
        // (fundedShareText), or that it is too many times it to be one.
        /** @param {number} budget @param {number} holdSteady */
        const coverageText = (budget, holdSteady) => (budget > MAX_SCORED_COVERAGE * holdSteady
            ? 'more than ' + MAX_SCORED_COVERAGE + '×' : fundedShareText(budget, holdSteady) + ' of');
        const MISMATCH_NOTE = 'the budget is over ' + MAX_SCORED_COVERAGE + '× the hold-steady cost, so the two likely cover different streets';

        // PILL_NOTES says what each data-quality tag means (config's
        // ConditionTagValue, BudgetTagValue and WidthsTagValue values), and
        // marks the ones that make the city's figures less certain. Pills are
        // the one way the site says so.
        /** @type {Record<string, {weak: boolean, note: string}>} */
        const PILL_NOTES = {
            'condition:Cited PCI': { weak: false, note: 'The starting condition is a figure given for this city, usually from its published pavement survey' },
            'condition:Assumed PCI': { weak: true, note: 'No pavement survey is cited, so the forecast starts at the default PCI' },
            'budget:City budget': { weak: false, note: 'The budget is a yearly figure given for this city, usually from its own published budget' },
            'budget:Partial budget': { weak: true, note: 'The cited budget is one project or one part of the pavement program, so the city may spend more' },
            'budget:Reported spending': { weak: true, note: 'No budget was found, so this is the average the city reported spending on its streets, and it can be well off' },
            'budget:No budget': { weak: true, note: 'No street budget is on file, so the city has no score' },
            'widths:Measured widths': { weak: false, note: 'Street widths were measured from aerial imagery' },
            'widths:Estimated widths': { weak: true, note: 'No street here has been measured, so the road area is an estimate from other cities\u2019 averages and map tags' },
        };

        // DATA_DIMS are those tags' dimensions: they describe the city's data,
        // not the city.
        const DATA_DIMS = ['condition', 'budget', 'widths'];
        // PILL_LEAD says what a city's pills do, before the first.
        const PILL_LEAD = 'Filter cities by:';

        // The Play link in the tab bar carries the current city and tag
        // filters so the game opens on the same selection. Captured before any
        // query string is appended so re-syncs don't stack parameters.
        const playLink = queryEl('a.nav-link');
        const playLinkBase = playLink ? playLink.getAttribute('href') : '';
        /** @param {{city: string | null, tags: PvmtFilters}} s */
        function syncPlayLink(s) {
            if (!playLink) return;
            playLink.setAttribute('href', playLinkBase + PvmtSelectors.linkQuery(s.city, s.tags, TAG_DIMS));
        }

        // cityLoading is true from a city's load starting until its data is
        // on the map. Until then no metric counts as available, and the map's
        // controls act on nothing.
        let cityLoading = true;
        // financialsLoading is cityLoading for the forecast's files.
        let financialsLoading = false;

        // URL state router: city, tab, tags, scope, snapshot. DOM is the source
        // of truth; the router serializes DOM → URL and applies URL → DOM via
        // the same selectX helpers the event handlers use. The snapshot slot
        // is reserved for the snapshot-picker. `tags` is the tag filters in
        // state and repeated ?tag=dim:value params in the URL
        // (PvmtSelectors.parseTags/urlTags); it serializes on every tab
        // because the filters narrow the city selector everywhere.
        // tabIdFromParam turns a ?tab= value into the tab's element id.
        /** @param {string | null} v @returns {string | null} */
        function tabIdFromParam(v) {
            return v ? v + '-tab' : null;
        }
        /**
         * @typedef {{city: string | null, tab: string | null, tags: PvmtFilters,
         *   scope: string | null | undefined, snapshot: string | null, metric: string | null,
         *   view: string | null, budget: string | null, strategy: string | null,
         *   pci: string | null, cost: string | null, tiers: string | null,
         *   vs: string[], q: string | null, sort: string | null, cols: string | null}} RouterState
         */
        const Router = {
            read() {
                const p = new URLSearchParams(location.search);
                return {
                    city:     p.get('city'),
                    // ?tab= names the tab without the element id's -tab
                    // suffix (?tab=forecast).
                    tab:      tabIdFromParam(p.get('tab')),
                    tags:     PvmtSelectors.parseTags(p, TAG_DIMS),
                    scope:    p.get('scope'),
                    snapshot: p.get('snapshot'),
                    metric:   p.get('metric'),
                    view:     p.get('view'),
                    budget:   p.get('budget'),
                    strategy: p.get('strategy'),
                    pci:      p.get('pci'),
                    cost:     p.get('cost'),
                    tiers:    p.get('tiers'),
                    vs:       p.getAll('vs'),
                    q:        p.get('q'),
                    sort:     p.get('sort'),
                    cols:     p.get('cols'),
                };
            },
            current() {
                const tab      = activeTab();
                const scopeBtn = queryEl('#scope-toggle button.active');
                // The scope is in the URL only while its toggle shows, or
                // while a load that may show it runs
                // (maybeRevealScopeToggle).
                const scopeRow = document.getElementById('scope-toggle');
                const scopeVis = scopeRow && (!scopeRow.hidden || cityLoading || financialsLoading);
                const snapEl   = selectById('snapshot-picker');
                const sel      = selectById('city-select');
                // The "Color by" metric lives on the Map tab; serializing it
                // elsewhere would pin ?metric= to a tab where it does nothing
                // (the same rule scope follows). Coverage is the default and is
                // left out of the URL.
                const onMap = tab === 'map-tab';
                // The Financials budget, likewise, only once the reader has
                // set one: the default (today's budget) needs no URL.
                const onFinancials = FORECAST_TABS.includes(tab);
                // Compare's columns, likewise, once the reader has picked some.
                const onCompare = tab === 'compare-tab';
                // A page's sub-tab, likewise: its first is the default.
                const view = tab && SUBTABS[tab] && subView[tab] !== SUBTABS[tab] ? subView[tab] : null;
                return {
                    city:     sel ? (sel.value || null) : null,
                    tab:      tab || null,
                    tags:     selectedTags,
                    // City-only is the default and is left out of the URL,
                    // like the metric and budget defaults: only ?scope=all
                    // is ever written.
                    scope:    (scopeVis && scopeBtn && scopeBtn.dataset.scope !== 'city') ? scopeBtn.dataset.scope : null,
                    snapshot: snapEl ? snapEl.value : null,
                    metric:   (onMap && hexMetric !== DEFAULT_METRIC) ? hexMetric : null,
                    view:     view,
                    budget:   (onFinancials && budgetUserSet) ? String(Math.round(budgetDollars)) : null,
                    // And the model settings (strategy, Initial PCI, cost
                    // multiplier, tier costs) that differ from the city's seed.
                    ...modelURLState(onFinancials),
                    // Compare's columns, when the reader picked them.
                    vs:       onCompare ? comparePicks : [],
                    // Explore's search, columns and sort, likewise.
                    ...exploreURLState(tab === 'explore-tab'),
                };
            },
            // url serializes a state object to this page's path + query string.
            /** @param {RouterState} s */
            url(s) {
                const p = new URLSearchParams();
                for (const k of /** @type {const} */ (['city', 'tab', 'view', 'scope', 'snapshot', 'metric', 'budget', 'strategy', 'pci', 'cost', 'tiers', 'q', 'cols', 'sort'])) {
                    if (s[k]) p.set(k, k === 'tab' ? String(s[k]).replace(/-tab$/, '') : s[k]);
                }
                PvmtSelectors.urlTags(s.tags, TAG_DIMS).forEach(t => p.append('tag', t));
                (s.vs || []).forEach(id => p.append('vs', id));
                const qs = p.toString();
                return location.pathname + (qs ? '?' + qs : '');
            },
            push() {
                this.flushSoon();
                const s = this.current();
                history.pushState(s, '', this.url(s));
                this.syncLinks(s);
            },
            // replace records the current DOM state without a history entry —
            // used at boot so the address bar reflects what was actually
            // applied (e.g. an unknown ?tag= dropped), not the raw link that
            // was followed.
            replace() {
                if (this.pushFollows) return;
                this.cancelSoon();
                const s = this.current();
                history.replaceState(s, '', this.url(s));
                this.syncLinks(s);
            },
            // beforePush runs step, whose changes the caller's own push then
            // records: a replace inside it would write them over the entry
            // being left, which Back returns to.
            pushFollows: false,
            /** @param {() => void} step */
            beforePush(step) {
                this.pushFollows = true;
                try { step(); } finally { this.pushFollows = false; }
            },
            // syncLinks points the links to Play and to the other pages at
            // the city, filters and scope of s, a state just made current.
            /** @param {RouterState} s */
            syncLinks(s) {
                syncPlayLink(s);
                syncTabLinks(s);
            },
            // replaceSoon is replace for controls that fire on every input
            // event (the Financials sliders and tier inputs): it records the
            // state now but writes it once the input pauses, since Safari
            // throws SecurityError after ~100 replaceState calls in a short
            // window. push writes a pending state to
            // the entry it leaves first; replace and popstate drop it. The
            // sliders also flush on release and the page on pagehide, so the
            // only edit a Back can drop is one still being dragged.
            /** @type {any} */
            pending: null,
            /** @type {ReturnType<typeof setTimeout> | undefined} */
            timer: undefined,
            replaceSoon() {
                const s = this.current();
                this.pending = s;
                this.syncLinks(s);
                clearTimeout(this.timer);
                this.timer = setTimeout(() => this.flushSoon(), REPLACE_DEBOUNCE_MS);
            },
            // flushSoon writes a pending replaceSoon state now.
            flushSoon() {
                const s = this.pending;
                this.cancelSoon();
                if (s) history.replaceState(s, '', this.url(s));
            },
            cancelSoon() {
                clearTimeout(this.timer);
                this.pending = null;
            },
        };
        const REPLACE_DEBOUNCE_MS = 250;
        // Leaving the page inside the debounce window must not lose the last
        // edit: write it before the document goes (reload, link, tab close).
        window.addEventListener('pagehide', () => Router.flushSoon());
        // flushOnRelease writes a slider's pending state as soon as the drag
        // or key press ends, so a Back right after an edit cannot drop it:
        // popstate fires after the entry has changed, too late to flush.
        /** @param {HTMLElement} el */
        function flushOnRelease(el) {
            el.addEventListener('pointerup', () => Router.flushSoon());
            el.addEventListener('keyup', () => Router.flushSoon());
        }

        // Scope state. Declared above applyInitialState so the URL-state IIFE
        // can read/write it before the map state block runs.
        let currentScope = 'city';
        // FORECAST_TABS are the pages with a budget control, Summary's and
        // Forecast's: both show the one what-if, and carry it in the URL.
        const FORECAST_TABS = ['summary-tab', 'forecast-tab'];
        // SUBTABS are the pages with sub-tabs, each with the view it opens
        // on; subView is each one's view on show (a .subtab-btn's
        // data-view). selectSubtab is the only function that changes it
        // after boot.
        /** @type {Record<string, string>} */
        const SUBTABS = { 'data-tab': 'overview', 'forecast-tab': 'money' };
        /** @type {Record<string, string>} */
        const subView = { ...SUBTABS };

        // Financials budget state, declared here for the
        // same reason: Router.current serializes it. budgetDollars is the
        // interactive forecast's annual budget in dollars. Until the reader
        // moves the slider (budgetUserSet) it tracks the default — today's cited
        // budget, else the hold-steady budget — so it lands right whichever data
        // arrives first; after that it stays put while Initial PCI, the cost
        // multiplier and the tiers move. budgetCity names the city the state
        // belongs to: resetBudget settles it on boot, a city switch and
        // back/forward.
        let budgetDollars = 0;
        let budgetUserSet = false;
        /** @type {string | null} */
        let budgetCity = null;

        // The Financials forecast covers streets only: the network the
        // solvency headline, the cited "Today" budget (a street budget) and
        // Play all describe. Parking lots and sidewalks have other owners and
        // no cited budget, so they stay out of it.
        const FORECAST_TYPES = ['roads'];

        // BUDGET_MAX_DOLLARS bounds a ?budget= before the city's anchors are
        // known; BUDGET_MAX_ANCHOR_MULT bounds it after, as a multiple of the
        // larger of today's budget and hold steady. The slider has a notch per
        // 25% of hold steady, so an unbounded ?budget=1e15 would build
        // millions of DOM nodes and crash the tab. Ten times hold steady is far past
        // where extra money still buys condition.
        const BUDGET_MAX_DOLLARS = 1e12;
        const BUDGET_MAX_ANCHOR_MULT = 10;

        // resetBudget settles the budget state for the city DATA_PREFIX names:
        // the dollars in `param` (a ?budget= value) when it parses as a
        // non-negative number, else the default, which applyBudget fills in.
        /** @param {string | null | undefined} param */
        function resetBudget(param) {
            const v = param != null && param !== '' ? parseFloat(param) : NaN;
            budgetCity = DATA_PREFIX;
            budgetUserSet = Number.isFinite(v) && v >= 0;
            if (budgetUserSet) budgetDollars = Math.min(v, BUDGET_MAX_DOLLARS);
        }

        // The Financials model settings the URL carries:
        // ?strategy=, ?pci= (Initial PCI), ?cost= (the cost multiplier) and
        // ?tiers= (the cost tiers as min-max:$/sq m, comma-separated, e.g.
        // 0-40:150,40-70:50,70-101:5; metric whatever the display units). Each
        // is written only on the Forecast page and only when it differs from
        // the city's seed, so a shared link reproduces the headline numbers.
        //
        // The controls are seeded from forecast_seed.json, which arrives after
        // the URL is read, so the linked settings wait in pendingModel until
        // loadFinancials has seeded the controls and applies them over the
        // seed (applyModel). A null field means "the seed's". While a model is
        // pending, the URL serializes it rather than the controls, which still
        // describe the seed or the previous city. A city switch pends the
        // empty model: the new city starts from its own seed.
        // The strategies' names are forecast.Strategy's (snake_case).
        const STRATEGIES = ['worst_first', 'preventive_first'];
        const DEFAULT_STRATEGY = 'worst_first';
        let currentStrategy = DEFAULT_STRATEGY;
        /** @typedef {{min_pci: number, max_pci: number, cost_per_sqm: number}} TierSetting */
        /** @typedef {{strategy: string | null, pci: number | null, cost: number | null, tiers: TierSetting[] | null}} ModelSettings */
        /** @type {ModelSettings | null} */
        let pendingModel = null;
        // The cost multiplier's range, as config validation bounds it.
        const COST_MAX = 5;

        /** @param {string | null | undefined} v @returns {number} */
        function paramNum(v) {
            return v == null || String(v).trim() === '' ? NaN : Number(v);
        }

        // parseTiers reads a ?tiers= value, or null when any tier is malformed,
        // out of range or overlaps another. The tier count is checked against
        // the seed when it is applied.
        /** @param {string | null | undefined} param @returns {TierSetting[] | null} */
        function parseTiers(param) {
            if (!param) return null;
            const tiers = [];
            for (const part of String(param).split(',')) {
                const m = /^([^-:]+)-([^-:]+):(.+)$/.exec(part.trim());
                if (!m) return null;
                const lo = paramNum(m[1]), hi = paramNum(m[2]), cost = paramNum(m[3]);
                if (!(lo >= 0 && hi <= 101 && lo < hi && cost > 0 && Number.isFinite(cost))) return null;
                tiers.push({ min_pci: lo, max_pci: hi, cost_per_sqm: cost });
            }
            const sorted = tiers.slice().sort((a, b) => a.min_pci - b.min_pci);
            for (let k = 1; k < sorted.length; k++) {
                if (sorted[k].min_pci < sorted[k - 1].max_pci) return null;
            }
            return tiers;
        }

        /** @param {TierSetting[]} tiers */
        function formatTiers(tiers) {
            return tiers.map(t => t.min_pci + '-' + t.max_pci + ':' + t.cost_per_sqm).join(',');
        }

        // parseModel reads the model settings from a URL state, dropping any
        // malformed value (it falls back to the seed). A strategy is named as
        // forecast.Strategy names it (?strategy=preventive_first).
        /** @param {{strategy?: string | null, pci?: string | null, cost?: string | null, tiers?: string | null}} s @returns {ModelSettings} */
        function parseModel(s) {
            const pci = paramNum(s.pci), cost = paramNum(s.cost);
            const strategy = s.strategy ? String(s.strategy) : null;
            return {
                strategy: strategy && STRATEGIES.includes(strategy) ? strategy : null,
                pci: pci >= 0 && pci <= 100 ? Math.round(pci) : null,
                cost: cost > 0 && cost <= COST_MAX ? cost : null,
                tiers: parseTiers(s.tiers),
            };
        }

        // modelURLState is the model settings' share of Router.current.
        /** @param {boolean} onFinancials */
        function modelURLState(onFinancials) {
            const m = onFinancials ? (pendingModel || currentModel()) : null;
            return {
                strategy: m && m.strategy && m.strategy !== DEFAULT_STRATEGY ? m.strategy : null,
                pci:      m && m.pci != null ? String(m.pci) : null,
                cost:     m && m.cost != null ? String(m.cost) : null,
                tiers:    m && m.tiers ? formatTiers(m.tiers) : null,
            };
        }
        // The roads solvency headline recomputed at the live settings
        // (computeLiveSolvency); null until the forecast simulator has run for
        // this city.
        /** @type {{break_even_budget: number, current_budget: number, tipping_point_year: number | null} | null} */
        let liveSolvency = null;
        // headlineSolvency is the solvency headline's figures at the city's
        // seeded settings (runCustomScenario); null before the simulator runs.
        /** @type {{break_even_budget: number, current_budget: number, tipping_point_year: number | null} | null} */
        let headlineSolvency = null;
        // financialsFailed marks a city whose forecast files did not load, as
        // against one that has none.
        let financialsFailed = false;
        // budgetAnchors are the two budgets the slider is read against:
        // today's cited one and hold steady (0 for one the city lacks).
        let budgetAnchors = { today: 0, hold: 0 };

        // Compare's columns as picked (see the Compare tab below), none for the
        // city in view against its tags, and the --cat-* slot each column in
        // view has.
        const COMPARE_MAX = 6;
        const COMPARE_ALL = 'all';
        const COMPARE_FULL_NOTE = 'Compare holds ' + COMPARE_MAX + ' columns: remove one to add another.';
        /** @type {string[]} */
        let comparePicks = [];
        /** @type {Map<string, number>} */
        const compareSlots = new Map();
        // Explore's search text, column set and sort (null: the set's own),
        // which the URL carries on that tab.
        /** @type {{q: string, cols: string, sort: PvmtTableSort | null}} */
        let explore = { q: '', cols: 'money', sort: null };
        // "Color by" state. Every hex coloring is a registry metric
        // (internal/hexmetric): DERIVED ones (coverage, area, spaces, est.
        // cost) arrive once in PVMT_CONFIG.hex_metrics and are computed here
        // from hexgrid.geojson over the toggled resources; STORED ones arrive
        // per city in hex-metrics.json (hexMetrics). hexMetric is the selected
        // key.
        const DEFAULT_METRIC = 'maintained_share';
        /** @type {Record<string, PvmtHexMetric>} */
        const derivedMetrics = {};
        for (const spec of (PVMT_CONFIG.hex_metrics || [])) derivedMetrics[spec.key] = spec;
        let hexMetric = DEFAULT_METRIC;
        /** @type {Record<string, PvmtHexMetric>} */
        let hexMetrics = {};
        // The hex edge of the city in view, in meters; 0 without a hex grid.
        let cityHexEdgeM = 0;
        // hexGeomById holds every grid hex's geometry (hexgrid emits hexes
        // without pavement rows too) so a stored metric can paint them.
        /** @type {Record<string, any>} */
        let hexGeomById = {};
        // The tag filters in force; {} means all cities. They narrow the city
        // selector on every tab and scope Compare / Aggregate.
        /** @type {PvmtFilters} */
        var selectedTags = {};

        // A deep-linked ?snapshot=, read before the boot's Router.replace drops
        // it: the picker holds no snapshot names until loadSnapshots fills it.
        const bootSnapshot = Router.read().snapshot;

        // Apply URL state synchronously, before first render, to avoid flicker.
        // It loads nothing: that starts at the end of this file, once every
        // declaration has run.
        // currentScope is set here (default 'city') and is the sole source of
        // truth thereafter — selectScope is the only function that changes it.
        (function applyInitialState() {
            const init = Router.read();
            const sel = selectById('city-select');
            // The data prefix follows the selector's city, not CITIES[0]: with
            // no ?city= the page is served with export.default_city selected,
            // or the first option, which follows the tag groups.
            if (sel && CITIES.length > 0) {
                const open = PvmtSelectors.openOn(sel, CITIES, TAG_DIMS, new URLSearchParams(location.search), sel.value);
                selectedTags = open.filters;
                DATA_PREFIX = cityPrefix(open.slug);
                syncFilters();
            }
            // Only a tab counts: a ?tab= naming any other element is ignored.
            setExploreState(init);
            comparePicks = parsePicks(init.vs);
            const unknown = (init.vs || []).filter((/** @type {string} */ id) => parsePicks([id]).length === 0);
            if (unknown.length > 0) console.warn('Ignoring ?vs=' + unknown.join(', ') + ': no such city or tag');
            const initTabBtn = tabButton(init.tab);
            const initTab = document.getElementById(/** @type {string} */ (init.tab));
            if (init.tab && !(initTabBtn && initTab && initTab.classList.contains('tab-content'))) {
                // Said once, as an unknown ?tag= is, rather than landing on
                // Map with no word why.
                console.warn('Ignoring ?tab=' + new URLSearchParams(location.search).get('tab') +
                    ': no such tab; the tabs are ' + queryAll('.tab-btn').map(b => (b.dataset.tab || '').replace(/-tab$/, '')).join(', '));
            } else if (initTabBtn && initTab) {
                showTab(initTabBtn, initTab);
            }
            if (init.scope === 'city' || init.scope === 'all') {
                currentScope = init.scope;
                syncScopeToggle();
            }
            // The metric list arrives with the city's data; keep the requested
            // key and let loadCityData fall back to coverage if it is absent.
            if (init.metric) hexMetric = init.metric;
            // The page's sub-tab, likewise: a Data sub-tab the city has no
            // data for stays hidden, and renderDataTab falls back from it.
            // Read only on a page with sub-tabs, the ones that write it.
            const bootTab = activeTab() || '';
            if (init.view && SUBTABS[bootTab] && subtabButtons(bootTab).some(b => b.dataset.view === init.view)) {
                subView[bootTab] = init.view;
                showSubtab(bootTab);
            }
            // Settle the budget and the model settings
            // before the replaceState below, or it would serialize the defaults
            // and drop a shared ?budget= / ?pci= ... from the
            // address bar. loadFinancials applies the model once the seed lands.
            // Router.current writes them only on Financials, so they are read
            // only there too: elsewhere they would apply settings the address
            // bar no longer shows.
            /** @type {Partial<RouterState>} */
            const fin = FORECAST_TABS.includes(activeTab()) ? init : {};
            resetBudget(fin.budget);
            pendingModel = parseModel(fin);
            // A link to a section of a page (aboutLink) opens at it. The
            // address the Router writes has no fragment, so it is read first.
            const section = document.getElementById(location.hash.slice(1));
            Router.replace();
            if (section && section.closest('.tab-content.active')) section.scrollIntoView();
        })();

        window.addEventListener('popstate', (e) => {
            // A state replaceSoon has not written yet belongs to the entry
            // just left; writing it now would land on this one.
            Router.cancelSoon();
            const s = e.state || Router.read();
            const sel = selectById('city-select');
            const cityChanged = !!(s.city && sel && sel.value !== s.city);
            // Set the snapshot picker value BEFORE selectCity so its data
            // fetches use the right snapshot. dataURL reads the picker live.
            const snapEl = selectById('snapshot-picker');
            const targetSnap = s.snapshot == null ? '' : String(s.snapshot);
            const snapshotChanged = !!(snapEl && snapEl.value !== targetSnap);
            if (snapEl) snapEl.value = targetSnap;
            // Update currentScope from URL state before kicking off reloads
            // (selectCity → loadCityData → buildBlendedHexFC reads currentScope).
            // No ?scope= is the default, city-only.
            currentScope = s.scope === 'all' ? 'all' : 'city';
            // A city with data in one scope only never writes ?scope= (its
            // scope row is hidden), so on a same-city entry repair the scope
            // the way the loaders do, or the map and Financials go blank. A
            // city change repairs it in loadCityData/loadFinancials.
            if (!cityChanged) {
                currentScope = scopeWithHexes(currentScope);
                if (scenarioData) currentScope = effectiveScope(scenarioData, currentScope);
            }
            syncScopeToggle();
            // Only fire selectCity when the city actually changed. selectCity
            // resets the snapshot picker (snapshots are per-city), so calling it
            // on a same-city snapshot-only navigation would clobber targetSnap
            // (set above) and reload against Latest. The snapshot-only branch
            // below handles that case explicitly.
            // Restore the tag filters before the tab switch below: selectTab
            // kicks off loadCompareData/loadAggregateData, which read
            // selectedTags via scopeCityData.
            const targetTags = s.tags || {};
            const tagChanged = !PvmtSelectors.sameFilters(selectedTags, targetTags);
            if (tagChanged) {
                setFilters(targetTags, sel ? sel.value : '');
            }
            // Only an Explore entry carries its search, columns and sort.
            if (s.tab === 'explore-tab') setExploreState(s);
            // Nor does any but a Compare entry carry its columns.
            if (s.tab === 'compare-tab') { comparePicks = parsePicks(s.vs); syncPicks(); }
            if (cityChanged) selectCity(s.city, { push: false });
            if (s.tab)  selectTab(s.tab,   { push: false });
            // Only an entry for a page with sub-tabs carries one; another
            // page's entry leaves the ones in view alone.
            const shown = activeTab() || '';
            if (SUBTABS[shown]) selectSubtab(shown, s.view || SUBTABS[shown], { push: false, loading: cityChanged || snapshotChanged || cityLoading });
            // A hand-edited URL can carry ?tag= with no ?tab=, so selectTab
            // never fired and nothing re-rendered. Router.push always writes
            // both, so this only guards that case.
            if (tagChanged && !s.tab) rerenderTagScopedTabs();
            // Snapshot-only change (no city change) needs an explicit reload —
            // selectCity didn't fire.
            if (!cityChanged && snapshotChanged) {
                reloadCity();
            }
            // No city or snapshot change → the underlying data didn't reload,
            // but currentScope did change. Repaint via selectScope.
            if (!cityChanged && !snapshotChanged) {
                selectScope(currentScope, { push: false });
            }
            // Restore the metric. When the city or snapshot changed,
            // loadCityData has just reset hexMetrics and will honor (or fall
            // back from) hexMetric once the reloaded files arrive — so set the
            // key directly, as the deep-link path does; selectHexMetric would
            // see an empty map and collapse to coverage.
            // Only an entry with the same data in view repaints in place.
            const targetMetric = s.metric || DEFAULT_METRIC;
            if (cityChanged || snapshotChanged) hexMetric = targetMetric;
            else if (targetMetric !== hexMetric) selectHexMetric(targetMetric, { push: false });
            Router.syncLinks(Router.current());
            // Only a Financials entry carries the budget
            // and model settings (Router.current), so another tab's entry for
            // the same city says nothing about them: keep the ones in force,
            // or Financials -> Map -> About -> Back -> Financials would reset
            // them to the seed. A city change has reset
            // them in selectCity already.
            if (!cityChanged && !FORECAST_TABS.includes(activeTab())) return;
            // Restore the Financials budget. selectCity
            // has already reset the budget for a new city; this puts the
            // entry's own back. A city or snapshot change reloads Financials,
            // which picks both up; otherwise repaint in place.
            const budgetBefore = budgetUserSet ? budgetDollars : null;
            resetBudget(s.budget);
            const budgetAfter = budgetUserSet ? budgetDollars : null;
            // The model settings likewise. A reload (city, snapshot, or a load
            // still in flight) applies them when its seed lands; otherwise they
            // go onto the seeded controls here.
            const inPlace = !cityChanged && !snapshotChanged && pendingModel === null && forecastSeedReady;
            // Tiers that do not validate are in no entry: always put back.
            const modelBefore = inPlace && validateTierInputs() ? JSON.stringify(currentModel()) : '';
            pendingModel = parseModel(s);
            let modelChanged = false;
            if (inPlace) {
                modelChanged = JSON.stringify(pendingModel) !== modelBefore;
                if (modelChanged) applyModel(pendingModel);
                pendingModel = null;
            }
            if (!cityChanged && !snapshotChanged &&
                (budgetAfter !== budgetBefore || modelChanged)) {
                renderFinancialsFromCache();
            }
        });

        // dataURL builds a data/{file} request URL for the city in view,
        // asking for the snapshot-picker's snapshot when it has one. The
        // picker only exists in live-server mode; in static export this
        // returns the bare URL.
        /** @param {string} prefix @param {string} file */
        function dataURL(prefix, file) {
            const sel = selectById('snapshot-picker');
            return PvmtCommon.dataURL(prefix, file, sel ? sel.value : '');
        }

        // safeSimulate runs the forecast simulator (the WASM's simulateForecast
        // export) on input. A WASM-side panic or reported error surfaces in the
        // error banner instead of silently freezing the chart, and returns
        // null; callers must check for null and bail.
        /** @param {PvmtSimInput} input @returns {PvmtSimOutput | null} */
        function safeSimulate(input) {
            return PvmtCommon.callWasm('simulateForecast', [JSON.stringify(input)], 'forecast simulator');
        }

        // Page switching. Each page's button is in the nav (#site-nav): a row
        // in the bar, or on a narrow screen a sidebar. syncNav marks the page
        // in view with aria-current, and names it on the button that opens
        // the sidebar.
        function syncNav() {
            queryAll('.tab-btn').forEach(b => {
                if (!b.classList.contains('active')) { b.removeAttribute('aria-current'); return; }
                b.setAttribute('aria-current', 'page');
                elementById('nav-here').textContent = b.textContent;
            });
        }
        // pageURL is the address of a page for the city, filters, scope and
        // snapshot in s, at a section's heading when one is named.
        /** @param {RouterState} s @param {string | null} tab @param {string} [section] */
        function pageURL(s, tab, section) {
            return Router.url({
                city: s.city, tab: tab, tags: s.tags, scope: s.scope, snapshot: s.snapshot,
                metric: null, view: null, budget: null, strategy: null, pci: null, cost: null, tiers: null,
                vs: [], q: null, sort: null, cols: null,
            }) + (section ? '#' + section : '');
        }
        // syncTabLinks points each page's link at that page for what is in
        // view (s, a Router state).
        /** @param {RouterState} s */
        function syncTabLinks(s) {
            queryAll('.tab-btn, a[data-page-link]').forEach(b => {
                b.setAttribute('href', pageURL(s, b.dataset.tab || b.dataset.pageLink || null, b.dataset.section));
            });
        }
        // aboutLink is a link to a section of the About page, by its
        // heading's id.
        /** @param {string} section @param {string} text */
        function aboutLink(section, text) {
            return '<a href="' + esc(pageURL(Router.current(), 'about-tab', section)) + '" data-page-link="about-tab" data-section="' + section + '">' + text + '</a>';
        }
        /** The tab button for tabId, matched by value so a hostile ?tab= cannot break a selector. @param {string|null} tabId */
        function tabButton(tabId) {
            return tabId ? queryAll('.tab-btn').find(b => b.dataset.tab === tabId) || null : null;
        }
        // WASM_TABS are the tabs that run the forecast simulator (or show
        // what it computes); opening one boots it (bootWasm).
        const WASM_TABS = ['summary-tab', 'forecast-tab', 'compare-tab', 'totals-tab'];
        let wasmBooting = false;
        // bootWasm starts the forecast simulator's one boot (PvmtCommon.loadWasm)
        // and runs onWasmReady once it is up; later calls do nothing.
        // Without WebAssembly there is no simulator: Financials says so where
        // its forecast controls would be, and shows the exported scenarios.
        function bootWasm() {
            if (wasmBooting) return;
            wasmBooting = true;
            if (typeof WebAssembly === 'undefined') {
                elementById('no-wasm-note').hidden = false;
                return;
            }
            PvmtCommon.loadWasm().then(onWasmReady).catch(err => {
                console.warn('WASM load failed:', err);
                showError('forecast WASM', PvmtCommon.errorText(err));
            });
        }

        // loadTab loads what the page tabId shows and the others do not: the
        // first time it opens, or again from what is already here.
        /** @param {string | undefined} tabId */
        function loadTab(tabId) {
            if (tabId && WASM_TABS.includes(tabId)) bootWasm();
            if (tabId === 'explore-tab') loadExplore();
            if (tabId === 'compare-tab') loadCompareData();
            if (tabId === 'totals-tab') loadAggregateData();
            reloadMaterialsIfActive();
        }

        // showTab marks btn and its panel content as the page in view. It
        // loads nothing (loadTab).
        /** @param {HTMLElement} btn @param {HTMLElement} content */
        function showTab(btn, content) {
            queryAll('.tab-btn').forEach(b => b.classList.toggle('active', b === btn));
            const focused = document.activeElement;
            const from = focused && focused.closest('.tab-content');
            queryAll('.tab-content').forEach(c => c.classList.toggle('active', c === content));
            // Focus in the page being left would be lost with it. The new
            // page takes it: its button may be in the closed sidebar.
            if (from && from !== content) content.focus({ preventScroll: true });
            // The headline is one element, on whichever page in view has a
            // slot for it (Summary and Forecast).
            const slot = content.querySelector('.headline-slot');
            if (slot) slot.appendChild(elementById('solvency-headline'));
            syncNav();
        }

        /** @param {string} tabId @param {{push?: boolean}} [opts] */
        function selectTab(tabId, opts) {
            const btn = tabButton(tabId);
            const content = document.getElementById(tabId);
            if (!btn || !content) return;
            showTab(btn, content);
            if (tabId === 'map-tab' && window._map) {
                window._map.resize();
                if (hiddenFrame) window._map.fitBounds(hiddenFrame, { padding: mapFitPadding(), animate: false });
                hiddenFrame = null;
            }
            if (SUBTABS[tabId]) showSubtab(tabId);
            loadTab(tabId);
            // The aggregate honors the region-wide scope, so re-evaluate the
            // scope-toggle reveal whenever the active tab changes.
            if (opts && opts.push === false) {
                maybeRevealScopeToggle();
            } else {
                Router.beforePush(maybeRevealScopeToggle);
                Router.push();
            }
        }
        // isPlainClick reports a click meant for this page, not for a new tab
        // or window, which is the browser's to open.
        /** @param {MouseEvent} e */
        function isPlainClick(e) {
            return e.button === 0 && !(e.metaKey || e.ctrlKey || e.shiftKey || e.altKey);
        }
        // Each page's entry is a link to it, so it can be opened in a new
        // tab or copied; a plain click switches pages in place. A
        // data-page-link link in a page's text does the same, and scrolls to
        // the section it names.
        document.addEventListener('click', (e) => {
            const a = e.target instanceof Element ? /** @type {HTMLElement | null} */ (e.target.closest('.tab-btn, a[data-page-link]')) : null;
            if (!a || !isPlainClick(e)) return;
            e.preventDefault();
            selectTab(/** @type {string} */ (a.dataset.tab || a.dataset.pageLink));
            if (!a.classList.contains('tab-btn')) elementById(/** @type {string} */ (a.dataset.pageLink)).focus({ preventScroll: true });
            if (a.dataset.section) elementById(a.dataset.section).scrollIntoView();
        });
        // Map
        const CENTER = PVMT_CONFIG.center;
        const layerColors = PVMT_CONFIG.layer_colors;
        // RESOURCE_NAMES are the pavement resources' names for a reader.
        /** @type {Object<string, string>} */
        const RESOURCE_NAMES = { roads: 'Roads', parking: 'Parking', sidewalks: 'Sidewalks' };
        // RESOURCE_TYPES are the resource types, in display order.
        const RESOURCE_TYPES = Object.keys(RESOURCE_NAMES);
        // Display units are a client-side preference. All emitted data is raw
        // metric and the area/mass helpers below convert on the fly, so the unit
        // system can change at runtime (see the gear-menu Units toggle) without a
        // reload. localStorage persists the choice across visits; the config's
        // [display].units (PVMT_CONFIG.unit_system) seeds the first visit — so a
        // standalone example keeps its configured default, and in the combined
        // site every included city follows the one live preference.
        let UNIT_SYSTEM = (function () {
            const u = storageGet('pvmtUnits');
            return u === 'metric' || u === 'imperial' ? u : PVMT_CONFIG.unit_system;
        })();

        // Unit conversion helpers
        const FT_PER_M = 3.28084;
        const M_PER_MILE = 1609.344;
        const SQM_TO_SQFT = 10.763910417;
        const SQM_TO_ACRE = SQM_TO_SQFT / 43560;
        const SQM_TO_SQMI = SQM_TO_ACRE / 640;
        const SQM_TO_HA = 1 / 10000;
        const SQM_TO_SQKM = 1 / 1000000;

        // toLengthShort converts meters to the short length unit
        // (lengthShortUnit: m, or ft in imperial); toLengthLong to the long
        // one (lengthLongUnit: km, or mi).
        /** @param {number} m */
        function toLengthShort(m) {
            return UNIT_SYSTEM === 'metric' ? m : m * FT_PER_M;
        }
        function lengthShortUnit() {
            return UNIT_SYSTEM === 'metric' ? 'm' : 'ft';
        }
        /** @param {number} m */
        function toLengthLong(m) {
            return UNIT_SYSTEM === 'metric' ? m / 1000 : m / M_PER_MILE;
        }
        function lengthLongUnit() {
            return UNIT_SYSTEM === 'metric' ? 'km' : 'mi';
        }
        /** @param {number} sqm */
        function toAreaLarge(sqm) {
            return UNIT_SYSTEM === 'metric' ? sqm * SQM_TO_HA : sqm * SQM_TO_ACRE;
        }
        /** @param {number} sqm */
        function toAreaVeryLarge(sqm) {
            return UNIT_SYSTEM === 'metric' ? sqm * SQM_TO_SQKM : sqm * SQM_TO_SQMI;
        }
        function areaLargeUnit() {
            return UNIT_SYSTEM === 'metric' ? 'ha' : 'acres';
        }
        // Singular large-area unit, for rates ("per acre", "per hectare").
        function areaLargeUnitSingular() {
            return UNIT_SYSTEM === 'metric' ? 'hectare' : 'acre';
        }
        function areaVeryLargeUnit() {
            return UNIT_SYSTEM === 'metric' ? 'sq km' : 'sq mi';
        }
        // Base-area unit label (the units fmtArea and the raw $/area figures use).
        function areaUnit() {
            return UNIT_SYSTEM === 'metric' ? 'sq m' : 'sq ft';
        }
        // toAreaBase converts sq m to the base display unit (areaUnit).
        /** @param {number} sqm */
        function toAreaBase(sqm) {
            return UNIT_SYSTEM === 'metric' ? sqm : sqm * SQM_TO_SQFT;
        }
        /** @param {number} sqm */
        function fmtArea(sqm) {
            return fmtNum(toAreaBase(sqm)) + ' ' + areaUnit();
        }
        // A cost rate is stored and simulated in $/sq m and shown in $/areaUnit():
        // costPerAreaToDisplay converts a $/sq m rate for display, and
        // costPerAreaFromDisplay converts a displayed rate back.
        /** @param {number} perSqm */
        function costPerAreaToDisplay(perSqm) {
            return UNIT_SYSTEM === 'metric' ? perSqm : perSqm / SQM_TO_SQFT;
        }
        /** @param {number} perUnit */
        function costPerAreaFromDisplay(perUnit) {
            return UNIT_SYSTEM === 'metric' ? perUnit : perUnit * SQM_TO_SQFT;
        }

        // A browser that cannot draw the map gets a note in its place and an
        // inert stand-in (PvmtCommon.inertMap), so the stats panel and every
        // other tab still load.
        const drawnMap = PvmtCommon.createMap({
            container: 'map',
            style: PvmtCommon.osmStyle(),
            center: CENTER,
            zoom: 13
        }, 'This browser can’t draw the map: it needs WebGL, which is turned off or unsupported here. The other tabs still work.');
        const map = drawnMap || PvmtCommon.inertMap();
        if (drawnMap) window._map = drawnMap;
        else elementById('map-tab').classList.add('no-map');

        // Hex interactivity state. Scope-keyed so the same map view can
        // repaint between city-only and all-jurisdiction without re-fetching;
        // currentScope (declared above applyInitialState) is the single
        // source of truth for which bucket buildBlendedHexFC / the click
        // handler read from.
        /**
         * One resource's coverage of one hex (expandHexGrid).
         * @typedef {{geometry: GeoJSON.Geometry, properties: {hex_id: string, resource_type: string,
         *   area: number, share: number, spaces: number}}} ResourceHex
         */
        /** @typedef {{year1_need: number, area: number}} HexCost */
        /**
         * One hex's toggled resources blended (buildBlendedHexFC).
         * @typedef {{geometry: GeoJSON.Geometry, area: number, share: number, year1_need: number, spaces: number}} BlendedHex
         */
        /**
         * A blended hex feature's properties: the totals, and the active
         * metric's value and referenced point when it has them.
         * @typedef {{hex_id: string, spaces: number, area: number, share: number, year1_need: number,
         *   metric_v?: number, metric_ref?: string}} BlendedHexProps
         */
        /** @type {Record<string, Record<string, ResourceHex[]>>} */
        let hexDataByScope = { city: {}, all: {} };       // { scope: { type: [features] } }
        /** @type {Record<string, Record<string, HexCost>>} */
        let costSummaryByScope = { city: {}, all: {} };   // { scope: { type: {year1_need,area} } }
        let activeTypes = new Set(Object.keys(layerColors));
        // #stats shows either the city summary or the region detail panel (a
        // dragged region) over it; a clicked hex opens a popup on the map
        // instead (openHexPopup), leaving the summary in place. savedPanelHTML is the summary the
        // detail panel's close button restores; renderOpenDetail re-renders
        // the open detail panel from live state, and is null while the
        // summary is showing. A resource toggle, scope switch or units switch
        // refreshes both (refreshCityStats), so the panel stays open and
        // current and closing it lands on an up-to-date summary.
        let savedPanelHTML = '';
        /** @type {(() => void) | null} */
        let renderOpenDetail = null;
        // Monotonic load-generation tokens. loadCityData and loadFinancials each
        // await several fetches before mutating map sources/layers and module
        // globals; overlapping invocations (e.g. rapid city/snapshot switches or a
        // back-to-back popstate) would otherwise both pass their synchronous
        // teardown and then race their async writes (duplicate addSource throws;
        // last-writer-wins globals). Each function bumps its own counter at entry
        // and bails after every await if a newer load has started. Separate
        // counters — the two are called as a pair, so a shared one would let one
        // abort the other.
        let cityLoadGen = 0;
        let financialsLoadGen = 0;

        // whileLoading shows the loading note with id until load and every
        // other load under the same note have settled, and resolves as load
        // does. Compare and Aggregate show theirs the same way. The count of
        // loads in flight is kept on the note, as boot loads some tabs
        // before this script has run to its end.
        /** @template T @param {string} id @param {Promise<T>} load @returns {Promise<T>} */
        function whileLoading(id, load) {
            const note = document.getElementById(id);
            if (!note) return load;
            const pending = (/** @type {number} */ delta) => {
                const n = Number(note.dataset.pending || 0) + delta;
                note.dataset.pending = String(n);
                note.hidden = n === 0;
            };
            pending(1);
            const settle = () => pending(-1);
            load.then(settle, settle);
            return load;
        }

        // mapFitPadding is the padding a fit to the city uses: the stats
        // panel floats over the map, down the right edge on a wide screen and
        // docked along the bottom on a phone, so the side it covers is padded
        // (PvmtCommon.fitPadding). On a phone the legend runs the width of
        // the map under the toolbar, and pads the top the same way; beside a
        // wide map it only takes a corner.
        function mapFitPadding() {
            const mapEl = document.getElementById('map');
            const legend = document.getElementById('legend');
            const wide = !!mapEl && !!legend && legend.getBoundingClientRect().width > mapEl.getBoundingClientRect().width / 2;
            return PvmtCommon.fitPadding(mapEl, [document.getElementById('panel'), wide ? legend : null]);
        }

        // outerRing is a hex geometry's outer ring: a Polygon's, or a
        // MultiPolygon's first polygon's; null for anything else.
        /** @param {any} geom @returns {number[][] | null} */
        function outerRing(geom) {
            if (geom && geom.type === 'Polygon') return geom.coordinates[0] || null;
            if (geom && geom.type === 'MultiPolygon') return (geom.coordinates[0] && geom.coordinates[0][0]) || null;
            return null;
        }

        // ringDegArea is a closed lon/lat ring's shoelace area in square
        // degrees, its longitude shrunk by cos(latitude) at its first vertex:
        // proportional to its true area at a city's scale.
        /** @param {number[][]} ring */
        function ringDegArea(ring) {
            let twice = 0;
            for (let i = 0; i < ring.length - 1; i++) {
                twice += ring[i][0] * ring[i + 1][1] - ring[i + 1][0] * ring[i][1];
            }
            return Math.abs(twice / 2) * Math.cos(ring[0][1] * Math.PI / 180);
        }

        // mapFramed is whether the map has shown a city yet.
        let mapFramed = false;
        // hiddenFrame is the city's frame when it was set with the map out
        // of view, for selectTab to set again; null once the map has it.
        /** @type {[[number, number], [number, number]] | null} */
        let hiddenFrame = null;

        // frameMap fits the map to bounds. A map out of view has no size to
        // frame in, so the frame is kept for selectTab to set when it shows.
        /** @param {[[number, number], [number, number]]} bounds @param {boolean} [animate] */
        function frameMap(bounds, animate) {
            map.fitBounds(bounds, { padding: mapFitPadding(), animate: animate !== false });
            hiddenFrame = activeTab() !== 'map-tab' ? bounds : null;
        }

        // framingBounds is the [[west, south], [east, north]] box the map
        // fits a city's boundary to: the boundary's parts, largest first, up
        // to FRAME_AREA_SHARE of its area. San Francisco's boundary carries
        // the Farallon Islands 40 km out to sea, and framing its whole bbox
        // would draw the city as a sliver at the map's edge. The parts left out stay in the boundary,
        // the hexes and every total; this is only the view. Areas are
        // compared, not measured, so the outer rings' shoelace area in
        // degrees, scaled by cos(latitude), is enough. Null when the
        // boundary has no polygon.
        const FRAME_AREA_SHARE = 0.99;
        /** @param {any} fc @returns {[[number, number], [number, number]] | null} */
        function framingBounds(fc) {
            /** @type {{ ring: number[][], area: number }[]} */
            const parts = [];
            PvmtCommon.eachPolygon(fc && fc.features, poly => {
                const ring = poly && poly[0];
                if (!ring || ring.length === 0) return;
                parts.push({ ring, area: ringDegArea(ring) });
            });
            if (parts.length === 0) return null;
            parts.sort((a, b) => b.area - a.area);
            const total = parts.reduce((s, p) => s + p.area, 0);
            const rings = [];
            let kept = 0;
            for (const part of parts) {
                rings.push(part.ring);
                kept += part.area;
                if (total > 0 && kept >= FRAME_AREA_SHARE * total) break;
            }
            return PvmtCommon.ringsBounds(rings);
        }
        // True while the user is in drag-to-select-region mode. Read by the
        // hex-click handler (suppressed mid-selection) and the region-select
        // pointer handlers below.
        let selecting = false;

        // showNoData replaces a tab's chart area with its empty-state message
        // (msg is trusted HTML written in this file).
        /** @param {string} containerId @param {string} msg */
        function showNoData(containerId, msg) {
            elementById(containerId).innerHTML = '<div class="no-data">' + msg + '</div>';
        }

        // Escape config-sourced strings (city names, cost-tier labels) before
        // concatenating them into innerHTML. html/template's JS-string escaping at
        // page-generation time protects only the script literal, not the runtime
        // DOM insertion, so a name/label containing markup would otherwise execute.
        // missingLayers is meta.json's missing_resources: the resources the
        // city's compute had no features for (an ingest that failed or never
        // ran). They are not zeros, so the page says the data is unavailable
        // and gives the city no figure that needs them.
        /** @param {PvmtMeta | null} meta @returns {string[]} */
        function missingLayers(meta) {
            return (meta && Array.isArray(meta.missing_resources)) ? meta.missing_resources : [];
        }

        // ingestFailures is meta.json's failing_sources: resource -> the
        // configured sources whose last ingest failed and that hold none of its
        // rows. partialLayers are those resources that still have data from
        // another source (Albany's roads: ArcGIS answered, OpenStreetMap did
        // not). They are shown with a note and ranked like a missing layer.
        /** @param {PvmtMeta | null} meta @returns {Object<string, string[]>} */
        function ingestFailures(meta) {
            return (meta && meta.failing_sources && typeof meta.failing_sources === 'object') ? meta.failing_sources : {};
        }
        // emptyLayers is meta.json's empty_sources: missing resource -> the
        // configured sources, every one of which last answered with no rows
        // (OpenStreetMap maps no sidewalks in a small town). Still missing,
        // and still unranked: no data is not a measured zero.
        /** @param {PvmtMeta | null} meta @returns {Object<string, string[]>} */
        function emptyLayers(meta) {
            return (meta && meta.empty_sources && typeof meta.empty_sources === 'object') ? meta.empty_sources : {};
        }
        /** @param {PvmtMeta | null} meta @returns {string[]} */
        function partialLayers(meta) {
            const missing = missingLayers(meta);
            return Object.keys(ingestFailures(meta)).filter(rt => !missing.includes(rt)).sort();
        }
        /** @param {string[]} sources @returns {string} */
        function sourceNames(sources) {
            return sources.map(s => s === 'overpass' ? 'OpenStreetMap' : s === 'arcgis' ? 'ArcGIS' : s).join(', ');
        }
        // fmtMultiplier is a cost multiplier to two places, a trailing zero
        // dropped ("1.25", "1.5", "1.0").
        /** @param {number} m */
        function fmtMultiplier(m) {
            return m.toFixed(2).replace(/0$/, '');
        }

        // capitalize upper-cases a label's first letter.
        /** @param {string} s */
        function capitalize(s) {
            return s.charAt(0).toUpperCase() + s.slice(1);
        }

        // unrankedLabel describes the layers that keep m from having a figure.
        /** @param {any} m @returns {string} */
        function unrankedLabel(m) {
            const parts = [];
            if (m.missing.length > 0) parts.push('no ' + m.missing.join(', ') + ' data');
            if (m.partial.length > 0) parts.push('partial ' + m.partial.join(', ') + ' data');
            return capitalize(parts.join('; '));
        }

        /** @param {unknown} s */
        function esc(s) {
            return String(s == null ? '' : s)
                .replace(/&/g, '&amp;')
                .replace(/</g, '&lt;')
                .replace(/>/g, '&gt;')
                .replace(/"/g, '&quot;')
                .replace(/'/g, '&#39;');
        }

        // Build a blended hex FeatureCollection from the active resource
        // types under the current scope. Reads module state (currentScope,
        // hexDataByScope, costSummaryByScope, activeTypes) — no params, so
        // the scope-swap path (selectScope → updateHexGrid) and the
        // type-toggle path (checkbox → updateHexGrid) share one call site.
        function buildBlendedHexFC() {
            const hexDataByType = hexDataByScope[currentScope] || {};
            /** @type {Record<string, BlendedHex>} */
            const byHex = {};
            // The totals are hexFigures', the ones the popup and a selected
            // region show, so the fill and the tooltip never disagree with
            // them.
            for (const type of activeTypes) {
                for (const f of hexDataByType[type] || []) {
                    const hid = f.properties.hex_id;
                    if (byHex[hid]) continue;
                    const t = hexFigures(hid).total;
                    byHex[hid] = { geometry: f.geometry, area: t.area, share: t.share, year1_need: t.cost, spaces: t.spaces };
                }
            }

            // The active metric's value (and, for a metric referencing points
            // of service, the referenced point's name) rides on each feature as
            // metric_v / metric_ref, so one paint expression and one tooltip
            // line serve every metric. A metric that also covers hexes without
            // pavement rows (stored, or a ratio over a stored denominator)
            // brings those grid hexes in too.
            const metric = activeMetric();
            if (metric) {
                for (const hid of metricExtraHexes(metric)) {
                    if (!byHex[hid] && hexGeomById[hid]) {
                        byHex[hid] = { geometry: hexGeomById[hid], area: 0, share: 0, year1_need: 0, spaces: 0 };
                    }
                }
            }
            const features = [];
            for (const [hid, data] of Object.entries(byHex)) {
                /** @type {Record<string, any>} */
                const extra = {};
                const v = metric ? metricValue(metric, hid, data) : null;
                if (v != null && Number.isFinite(v)) {
                    extra.metric_v = v;
                    const refIdx = metric && metric.refs ? metric.refs[hid] : undefined;
                    if (metric && refIdx != null && metric.points && metric.points[refIdx]) extra.metric_ref = metric.points[refIdx].name || metric.points[refIdx].id;
                }
                features.push({
                    type: 'Feature',
                    geometry: data.geometry,
                    properties: {
                        hex_id: hid,
                        spaces: data.spaces,
                        ...extra,
                        area: data.area,
                        share: data.share,
                        year1_need: data.year1_need
                    }
                });
            }
            return /** @type {GeoJSON.FeatureCollection<GeoJSON.Geometry, BlendedHexProps>} */ ({ type: 'FeatureCollection', features });
        }

        // updateHexGrid re-blends after a scope swap or a resource toggle.
        // Either can change which derived metrics have inputs (untoggling
        // parking leaves nothing for "Parking spaces"), so the selector is
        // rebuilt and an orphaned selection falls back to the default.
        function updateHexGrid() {
            const src = /** @type {maplibregl.GeoJSONSource | undefined} */ (map.getSource('hexgrid'));
            if (!src) return;
            if (!metricAvailable(hexMetric)) {
                selectHexMetric(DEFAULT_METRIC, { push: false });
                Router.replace();
            } else {
                populateMetricSelect();
                src.setData(buildBlendedHexFC());
            }
            // After the blend either way: the per-resident totals and an open
            // detail panel follow the toggles and scope, not the metric.
            refreshCityStats();
        }

        // renderCitySettings fills a multi-city page's Settings tab with the
        // settings the city in view is computed under (meta.json
        // settings_toml). A single-city page renders its whole config
        // server-side and has no #config-city-toml.
        /** @param {Partial<PvmtMeta>} meta */
        function renderCitySettings(meta) {
            const code = document.getElementById('config-city-toml');
            if (!code) return;
            const name = document.getElementById('config-city-name');
            if (name) name.textContent = meta.name || currentCityName();
            code.textContent = meta.settings_toml || 'No settings were published for this city.';
        }

        // widthText is a road width in the viewer's units, to one decimal.
        /** @param {number} m */
        function widthText(m) {
            return toLengthShort(m).toFixed(1) + ' ' + lengthShortUnit();
        }
        // pctText is a 0..1 fraction as a whole percentage. The width
        // uncertainties it states are rough figures, and a decimal would
        // claim more than is known.
        /** @param {number} f */
        function pctText(f) {
            return Math.round(f * 100) + '%';
        }

        // widthSureText says in a sentence or two how uncertain the city's
        // road area is for its widths (meta.json widths.uncertainty, the
        // figures of docs/widths.md), '' when there is no figure. The
        // figures are spreads against careful readings of the same imagery,
        // not against a survey of the streets, and the text says so.
        /** @param {{basis: string, area_error: number, sampling_error?: number, area_bias?: number} | undefined} u */
        function widthSureText(u) {
            if (!u) return '';
            const err = pctText(u.area_error);
            const reader = 'Give or take about ' + err + ' on the total road area. The widths are read off aerial imagery by a program. Checked against careful readings of the same imagery in 30 cities, ' +
                'its total for a city came out a little high in some and a little low in others, typically by about ' + err +
                '. It has been set against a city\'s own published pavement area in only one city, Berkeley, where it came out 2% over: one city is too few to narrow the ' + err + ' figure, which stands for Berkeley too.';
            switch (u.basis) {
            case 'full':
                return reader;
            case 'sample':
                return reader + ' A city measured street by street has the same figure: it comes from how widths are read, not from how many streets were read. ' +
                    'Measuring a sample instead of every street is a smaller, separate source of error: about ' +
                    pctText(u.sampling_error || 0) + ' on its own for a city of this size.';
            case 'none':
                return 'Less sure than a measured city. In 19 cities where streets were later measured, the road area drawn from other cities\' averages was typically off by about ' +
                    err + (u.area_bias ? ', and more often too high than too low (' + pctText(u.area_bias) + ' high on average). So the true figure here is more likely a little lower than shown' : '') + '.';
            }
            return '';
        }

        // widthSourcesHTML is the bar of the road length split by where each
        // road's width comes from, strongest evidence first, with its legend.
        // A source with no length is left out.
        /** @param {any} t the widths total */
        function widthSourcesHTML(t) {
            const parts = [
                ['read', 'Measured on the street itself', t.length_m_by_width_source.read],
                ['name', 'From a measured street of the same name', t.length_m_by_width_source.name],
                ['near', 'From the nearest measured streets', t.length_m_by_width_source.near],
                ['class', 'This city\'s measured average for the type of road', t.length_m_by_width_source.class],
                ['prior', 'Average of the same type of road in other cities', t.length_m_by_width_source.prior],
                ['tags', 'Guessed from map tags (road type, lanes, parking)', t.length_m_by_width_source.tags],
            ].filter((p) => { return p[2] > 0; });
            /** @param {number} m */
            const pct = function (m) { return share(m / t.length_m); };
            return '<div class="width-sources" id="widths-sources"><div class="bar" role="img" aria-label="Road length by where its width comes from">' +
                parts.map((p) => { return '<span class="width-src-' + p[0] + '" style="flex-grow:' + (p[2] / t.length_m).toFixed(4) + ';flex-basis:0" title="' + esc(p[1]) + ': ' + pct(p[2]) + '"></span>'; }).join('') +
                '</div><ul>' +
                parts.map((p) => { return '<li><span class="swatch width-src-' + p[0] + '"></span><span>' + esc(p[1]) + '</span><span class="pct">' + pct(p[2]) + '</span></li>'; }).join('') +
                '</ul></div>';
        }

        // quantileStrip draws five quantiles (the 10th, 25th, 50th, 75th and
        // 90th percentile) on a track: a line over the outer pair, a box over
        // the middle half, and a mark at the median. pos places a value along
        // the track, from 0 to 1.
        /** @param {number[]} q @param {(v: number) => number} pos */
        function quantileStrip(q, pos) {
            /** @param {number} a @param {number} b */
            const span = (a, b) => 'left:' + (100 * pos(a)).toFixed(2) + '%;width:' + (100 * (pos(b) - pos(a))).toFixed(2) + '%';
            return '<span class="dist-line" style="' + span(q[0], q[4]) + '"></span><span class="dist-box" style="' + span(q[1], q[3]) + '"></span>' +
                '<span class="dist-median" style="left:' + (100 * pos(q[2])).toFixed(2) + '%"></span>';
        }

        // WIDTH_DIST_MIN is the fewest measured streets a strip is drawn for:
        // quantiles of fewer say little.
        const WIDTH_DIST_MIN = 10;

        // widthDistHTML draws how wide the measured streets of each type of
        // road are (meta.json widths: read_quantiles_m, the 10th, 25th, 50th,
        // 75th and 90th percentile): a strip per type on one width axis, the
        // total first, then the types by length. Where a type was sampled, the
        // streets its sample's imagery also showed (incidental_quantiles_m) get a
        // fainter strip of their own below it. '' when no type has enough
        // measured streets.
        /** @param {any} w meta.json widths */
        function widthDistHTML(w) {
            /** @param {PvmtWidthClass} c */
            const incidentalCount = function (c) { return c.incidental_count || 0; };
            /** @param {PvmtWidthClass} c */
            const mainCount = function (c) { return Math.max((c.read_count || 0) - incidentalCount(c), 0); };
            // A strip's streets are called sampled when every one of them is.
            /** @param {PvmtWidthClass} c */
            const allSampled = function (c) { return (c.sample_count || 0) > 0 && c.sample_count === mainCount(c); };
            /** @param {PvmtWidthClass} c */
            const drawn = function (c) { return Array.isArray(c.read_quantiles_m) && c.read_quantiles_m.length === 5 && mainCount(c) >= WIDTH_DIST_MIN; };
            const classes = (w.classes || []).filter(drawn).sort((/** @type {PvmtWidthClass} */ a, /** @type {PvmtWidthClass} */ b) => { return b.length_m - a.length_m; });
            if (!classes.length) return '';
            const rows = (drawn(w.total) ? [w.total] : []).concat(classes);
            const metric = UNIT_SYSTEM === 'metric';
            const conv = toLengthShort;
            // The axis runs over everything drawn, out to round numbers.
            let lo = Infinity, hi = -Infinity;
            rows.forEach((c) => {
                const hq = incidentalCount(c) >= WIDTH_DIST_MIN && Array.isArray(c.incidental_quantiles_m) ? c.incidental_quantiles_m : [];
                [c.read_quantiles_m[0], c.read_quantiles_m[4], c.mean_width_m, c.mean_tag_width_m].concat(hq.length === 5 ? [hq[0], hq[4]] : []).forEach((v) => {
                    if (v > 0) { lo = Math.min(lo, conv(v)); hi = Math.max(hi, conv(v)); }
                });
            });
            // At most nine labels, so they stay apart on a phone.
            let step = metric ? 2 : 5;
            for (;;) {
                const a = Math.floor((lo - step * 0.25) / step) * step, b = Math.ceil((hi + step * 0.25) / step) * step;
                if ((b - a) / step <= 8) { lo = a; hi = b; break; }
                step *= 2;
            }
            /** @param {number} m */
            const at = function (m) { return (100 * (conv(m) - lo) / (hi - lo)).toFixed(2) + '%'; };
            /** @param {number[]} q */
            const strip = function (q) { return quantileStrip(q, (m) => (conv(m) - lo) / (hi - lo)); };
            /** @param {number} n @param {boolean} sampled */
            const streets = function (n, sampled) { return fmtNum(n) + (sampled ? ' sampled' : '') + (n === 1 ? ' street' : ' streets'); };
            let html = '<div class="width-dist" id="widths-dist">' +
                '<div class="dist-row dist-head" aria-hidden="true"><div class="dist-label"></div><div></div><div class="dist-value">Midpoint</div></div>';
            rows.forEach((c) => {
                const q = c.read_quantiles_m;
                const name = c.class ? streetTypeName(c.class) : 'All measured streets';
                const says = name + ': ' + streets(mainCount(c), allSampled(c)) + ' measured. Half of their length is between ' + widthText(q[1]) + ' and ' + widthText(q[3]) +
                    ' wide, and the midpoint is ' + widthText(q[2]) + '. Average width used for ' + (c.class ? 'this type of road' : 'all roads') + ': ' + widthText(c.mean_width_m) + '. Map tags alone would give ' + widthText(c.mean_tag_width_m) + '.';
                html += '<div class="dist-row" data-class="' + esc(c.class || '') + '" title="' + esc(says) + '"><div class="dist-label">' + esc(name) +
                    '<small>' + streets(mainCount(c), allSampled(c)) + '</small></div>' +
                    '<div class="dist-track" role="img" aria-label="' + esc(says) + '">' + strip(q) +
                    (c.mean_tag_width_m > 0 ? '<span class="dist-tags" style="left:' + at(c.mean_tag_width_m) + '"></span>' : '') +
                    (c.mean_width_m > 0 ? '<span class="dist-used" style="left:' + at(c.mean_width_m) + '"></span>' : '') + '</div>' +
                    '<div class="dist-value">' + widthText(q[2]) + '</div></div>';
                const hq = c.incidental_quantiles_m;
                if (incidentalCount(c) >= WIDTH_DIST_MIN && Array.isArray(hq) && hq.length === 5) {
                    const also = 'Also measured: ' + streets(incidentalCount(c), false) + ' that happened to be in the same imagery. Half of their length is between ' + widthText(hq[1]) + ' and ' + widthText(hq[3]) +
                        ' wide, and the midpoint is ' + widthText(hq[2]) + '.';
                    html += '<div class="dist-row incidental" data-class="' + esc(c.class || '') + '" title="' + esc(also) + '"><div class="dist-label">+ ' + streets(incidentalCount(c), false) + ' in the same imagery</div>' +
                        '<div class="dist-track" role="img" aria-label="' + esc(also) + '">' + strip(hq) + '</div><div class="dist-value">' + widthText(hq[2]) + '</div></div>';
                }
            });
            html += '<div class="dist-axis" aria-hidden="true"><div class="dist-label"></div><div class="dist-ticks">';
            for (let v = lo; v <= hi + 1e-9; v += step) {
                html += '<span style="left:' + (100 * (v - lo) / (hi - lo)).toFixed(2) + '%">' + v + (metric ? ' m' : ' ft') + '</span>';
            }
            html += '</div><div class="dist-value"></div></div></div>' +
                '<ul class="width-dist-key" id="widths-dist-key">' +
                '<li><span class="key-mark"><span class="k-box"></span><span class="k-median"></span></span>Middle half of the measured length, with the midpoint marked</li>' +
                '<li><span class="key-mark"><span class="k-line"></span></span>All but the narrowest and widest tenth</li>' +
                '<li><span class="key-mark"><span class="k-used"></span></span>Average width used for the type of road</li>' +
                '<li><span class="key-mark"><span class="k-tags"></span></span>Average width map tags alone would give</li></ul>';
            return html;
        }

        // lengthText is a length in the viewer's units, km or miles. Under
        // ten it keeps a decimal, so a short one is not "0 km".
        /** @param {number} m */
        function lengthText(m) {
            const v = toLengthLong(m);
            return (v < 10 ? ratioText(v) : fmtNum(v)) + ' ' + lengthLongUnit();
        }
        // ratioText is a small number to one decimal. One that is not nothing
        // never reads "0.0".
        /** @param {number} v */
        function ratioText(v) {
            return v > 0 && v < 0.05 ? 'under 0.1' : fmtNum1(v);
        }
        // areaText is an area in the viewer's units, hectares or acres: a whole
        // number, or with exact to one decimal. One that is not nothing never
        // reads "0".
        /** @param {number} sqm @param {boolean} [exact] */
        function areaText(sqm, exact) {
            const v = toAreaLarge(sqm);
            const text = v > 0 && v < 0.05 ? 'under 0.1' : exact || (v > 0 && v < 0.95) ? fmtNum1(v) : fmtNum(v);
            return text + ' ' + (text === '1' && UNIT_SYSTEM !== 'metric' ? areaLargeUnitSingular() : areaLargeUnit());
        }
        // counted is a count with its noun: "1 space", "4,321 spaces".
        /** @param {number} n @param {string} one @param {string} many */
        function counted(n, one, many) {
            return fmtNum(n) + ' ' + (n === 1 ? one : many);
        }
        // listed joins names as a sentence does: "roads, parking and sidewalks".
        /** @param {string[]} names */
        function listed(names) {
            return names.length < 2 ? names.join('') : names.slice(0, -1).join(', ') + ' and ' + names[names.length - 1];
        }
        // headlineTile is one headline figure: what it is, the figure, and a
        // line of context. value and sub are trusted HTML written in this
        // file.
        /** @param {string} label @param {string} value @param {string} sub */
        function headlineTile(label, value, sub) {
            return '<div class="headline-card"><div class="label">' + label + '</div><div class="value">' + value + '</div><div class="sub">' + sub + '</div></div>';
        }

        // renderCityWidths fills the Data tab's account of the city's road
        // widths (meta.json widths): how they were arrived at, how sure they
        // are, where each road's width comes from and what the measured
        // streets look like. Lengths and widths follow the units toggle. A
        // city whose compute stored no width summary says so.
        // meta is read loosely (PvmtMeta, or null): the widths' omitempty
        // counts are compared and formatted as if an absent one were 0.
        /** @param {any} meta */
        function renderCityWidths(meta) {
            const el = document.getElementById('data-city-widths');
            if (!el) return;
            const w = meta && meta.widths;
            if (!w || !w.total || !(w.total.length_m > 0)) {
                el.innerHTML = meta ? '<p class="no-data" id="widths-none">Road width details have not been published for this city yet.</p>' : '';
                return;
            }
            const metric = UNIT_SYSTEM === 'metric';
            /** @param {number} part @param {PvmtWidthClass} c */
            const lengthShare = function (part, c) { return c.length_m > 0 ? share(part / c.length_m) : '–'; };
            /** @param {PvmtWidthClass} c */
            const measured = function (c) { return c.length_m_by_width_source.read + c.length_m_by_width_source.name + c.length_m_by_width_source.near + c.length_m_by_width_source.class; };
            const t = w.total;
            const u = w.uncertainty;
            const basis = u ? u.basis : '';
            const sampled = (t.sample_count || 0) > 0;
            let html = '<h3>Road widths</h3>';
            if (w.scope === 'all') {
                html += '<p class="widths-note">This city maintains no roads of its own in the data, so these are every owner\'s roads.</p>';
            } else if (currentScope === 'all') {
                // Widths are measured on the roads the city maintains only;
                // under the every-owner scope the figures above cover more.
                const every = ((meta.stats || []).find((/** @type {PvmtStat} */ s) => s.resource_type === 'roads') || {}).length_m;
                html += '<p class="widths-note" id="widths-scope-note">These widths are for the ' + lengthText(t.length_m) +
                    ' of road the city maintains, the roads they were measured on' +
                    (every > 0 ? '; the figures above count every owner\'s ' + lengthText(every) : '') + '.</p>';
            }
            // The lead: how the widths were arrived at, in a sentence.
            let lead;
            if (!w.measured && t.length_m_by_width_source.prior > 0) {
                lead = 'No street widths have been measured for this city yet. Its roads are drawn at the average width of the same type of road in the cities measured so far' +
                    (t.length_m_by_width_source.tags > 0 ? ', and the types with no such average (' + lengthShare(t.length_m_by_width_source.tags, t) + ' of road length) are drawn as wide as their map tags suggest.' : '.');
            } else if (!w.measured) {
                lead = 'No street widths have been measured for this city. Every road is drawn as wide as its map tags suggest (road type, lanes, parking), ' +
                    'which has come out narrow against measurements in the cities measured so far.';
            } else if (sampled) {
                lead = 'A sample of ' + fmtNum(t.sample_count) + ' streets was measured curb to curb on aerial imagery' +
                    (t.read_count > t.sample_count ? ', along with ' + fmtNum(t.read_count - t.sample_count) + ' more that the same imagery showed' : '') +
                    '. The city\'s other streets take their width from those measurements: ' +
                    'from a measured street of the same name, from measured streets nearby, or from the measured average for their type of road.';
            } else if (basis === 'full') {
                lead = 'This city\'s streets were measured one by one, curb to curb, on aerial imagery: ' + lengthShare(t.length_m_by_width_source.read, t) + ' of its road length has a measurement of its own.';
            } else {
                lead = lengthShare(measured(t), t) + ' of this city\'s road length takes its width from curb-to-curb measurements on aerial imagery.';
            }
            html += '<p id="widths-lead">' + lead + '</p>';
            // Three figures a reader can take away.
            const tile = headlineTile;
            let measuredValue = 'None', measuredSub = 'Widths are averages from other cities';
            if (w.measured) {
                measuredValue = t.read_count > 0 ? fmtNum(t.read_count) : lengthShare(measured(t), t);
                measuredSub = t.read_count > 0 ? lengthShare(t.length_m_by_width_source.read, t) + ' of road length measured directly' : 'Of road length rests on measurements';
            } else if (!(t.length_m_by_width_source.prior > 0)) {
                measuredSub = 'Widths are guessed from map tags';
            }
            html += '<div class="headlines" id="widths-tiles">' +
                tile('Average road width', widthText(t.mean_width_m), 'Curb to curb, parking lanes included. Map tags alone would give ' + widthText(t.mean_tag_width_m) + '.') +
                tile('Streets measured', measuredValue, measuredSub) +
                tile('Total road area could be off by', u ? 'About ' + pctText(u.area_error) : 'Not estimated', u ? 'Higher or lower, for a city whose widths were found this way' : 'No estimate for this city yet') +
                '</div>';
            // Tags far wider than the measured streets are not pavement
            // widths: some imports record the right-of-way between property
            // lines (in Massachusetts, a 2007 state import put one on most
            // streets). Say so, or the tile reads as an error.
            if (w.measured && t.mean_tag_width_m > 1.3 * t.mean_width_m) {
                html += '<p class="widths-note" id="widths-tags-wide">Map tags here give roads ' + widthText(t.mean_tag_width_m) +
                    ' wide, far wider than the streets measured. Many of this city\'s width tags record the right-of-way between property lines, ' +
                    'not the pavement (in Massachusetts, a 2007 state import added one to most streets), so the measured widths are the ones used.</p>';
            }
            const sure = widthSureText(u);
            html += '<p id="widths-sure"><strong>How sure is this?</strong> ' +
                (sure || 'How far the road area can be off has not yet been estimated for this city.') + '</p>';
            html += '<h3>Where each road\'s width comes from</h3>' +
                '<p class="widths-note">All ' + lengthText(t.length_m) + ' of ' + (w.scope === 'city' ? 'city-maintained ' : '') + 'road, split by the best evidence there is for each road\'s width, strongest first.</p>' +
                widthSourcesHTML(t) +
                '<p class="widths-note" id="widths-tags-note">Map tags are what volunteer mappers recorded about a road on OpenStreetMap, such as its type and number of lanes. Nobody measured the road to make them.</p>';
            if (w.area_change) {
                html += '<p id="widths-change">Compared with guessing from map tags alone, ' + (w.measured ? 'the measured widths' : 'those averages') + ' ' +
                    (w.area_change >= 0 ? 'add' : 'remove') + ' ' + (toAreaLarge(Math.abs(w.area_change)) < 0.5
                        ? 'less than one ' + areaLargeUnitSingular()
                        : 'roughly ' + areaText(Math.abs(w.area_change))) +
                    ' of road area (a rough figure that counts junctions twice, so it runs a little high).</p>';
            }
            const dist = widthDistHTML(w);
            if (dist) {
                html += '<h3>How wide the measured streets are</h3>' +
                    '<p class="widths-note">One bar for each type of road. Streets of one type are not all the same width: the bar shows the spread, in ' +
                    (metric ? 'meters' : 'feet') + ' from curb to curb, counting each street by its length. The figure on the right is the midpoint: half the measured length is narrower, half wider. ' +
                    'The diamond is the average used for every road of the type, measured or not, so it need not sit at the midpoint.</p>' + dist;
            }
            const r = w.readings;
            /** @param {string} label @param {PvmtWidthClass} c */
            const row = function (label, c) {
                return '<tr><td>' + esc(label) + '</td><td class="number">' + lengthText(c.length_m) + '</td><td class="number">' + widthText(c.mean_width_m) +
                    '</td><td class="number">' + widthText(c.mean_tag_width_m) + '</td><td class="number">' + lengthShare(measured(c), c) +
                    '</td><td class="number">' + lengthShare(c.length_m_by_width_source.prior, c) + '</td><td class="number">' + lengthShare(c.length_m_by_width_source.tags, c) + '</td></tr>';
            };
            html += '<h3>Width by type of road</h3>' +
                '<div class="table-scroll"><table class="cohort-table" id="widths-table"><thead><tr><th>Road type</th><th class="number">Length</th>' +
                '<th class="number">Width used</th><th class="number">Width from tags</th><th class="number">Measured here, directly or filled in</th>' +
                '<th class="number">Other cities\' average</th><th class="number">Map tags</th></tr></thead><tbody>' +
                (w.classes || []).slice().sort((/** @type {PvmtWidthClass} */ a, /** @type {PvmtWidthClass} */ b) => { return b.length_m - a.length_m; })
                    .map((/** @type {PvmtWidthClass} */ c) => { return row(streetTypeName(/** @type {string} */ (c.class)), c); }).join('') +
                row('All roads', t).replace('<tr>', '<tr class="total-row">') + '</tbody></table></div>';
            if (w.measured && r && r.reading_count > 0) {
                const dated = r.observed_from_date
                    ? ' Imagery dated ' + esc(r.observed_from_date) + (r.observed_to_date !== r.observed_from_date ? ' to ' + esc(r.observed_to_date) : '') + '.'
                    : '';
                html += '<p class="widths-note" id="widths-readings">Measurement record: ' + fmtNum(r.reading_count) + ' width measurements on file' +
                    (r.sources && r.sources.length ? ' (' + r.sources.map(esc).join('; ') + ')' : '') + '.' + dated + '</p>';
            }
            html += '<p class="widths-note">How widths are measured and filled in is in the methodology, linked from About. The map can be colored by road width under Color by.</p>';
            el.innerHTML = html;
        }

        // subtabButtons are the sub-tabs of the page tabId.
        /** @param {string} tabId */
        function subtabButtons(tabId) {
            return queryAll('#' + tabId + ' .subtab-btn');
        }
        // materialsShown says whether Forecast's Materials sub-tab is on
        // show, which is when its figures are loaded and kept current.
        function materialsShown() {
            return activeTab() === 'forecast-tab' && subView['forecast-tab'] === 'materials';
        }
        // showSubtab puts a page's sub-tabs and panels in step with its
        // subView: the selected button, the roving tabindex, the one panel
        // shown.
        /** @param {string} tabId */
        function showSubtab(tabId) {
            subtabButtons(tabId).forEach(b => {
                const on = b.dataset.view === subView[tabId];
                b.setAttribute('aria-selected', on ? 'true' : 'false');
                b.setAttribute('tabindex', on ? '0' : '-1');
                const panel = document.getElementById(b.getAttribute('aria-controls') || '');
                if (panel) panel.hidden = !on;
                if (on) revealSubtab(b);
            });
        }
        // revealSubtab scrolls the sub-tab row, which scrolls sideways on a
        // phone, so the selected sub-tab is in view (a ?view=sources link).
        // While its page is not on show the row has no width and this
        // does nothing; selectTab calls showSubtab again when it opens.
        /** @param {HTMLElement} btn */
        function revealSubtab(btn) {
            const list = btn.parentElement;
            if (!list || list.scrollWidth <= list.clientWidth) return;
            const left = btn.offsetLeft - list.offsetLeft;
            if (left < list.scrollLeft || left + btn.offsetWidth > list.scrollLeft + list.clientWidth) {
                list.scrollLeft = Math.max(0, left - 16);
            }
        }
        // selectSubtab opens a sub-tab of the page tabId. One the city in
        // view has no data for is hidden and cannot be opened: the page's
        // first, which every city has, opens instead. While another city loads
        // (loading) the hidden ones are still the last city's: syncDataViews
        // settles it once the data is in.
        /** @param {string} tabId @param {string} view @param {{push?: boolean, focus?: boolean, loading?: boolean}} [opts] */
        function selectSubtab(tabId, view, opts) {
            const btn = subtabButtons(tabId).find(b => b.dataset.view === view && (!b.hidden || !!(opts && opts.loading)));
            subView[tabId] = btn ? view : SUBTABS[tabId];
            showSubtab(tabId);
            reloadMaterialsIfActive();
            if (btn && opts && opts.focus) btn.focus();
            if (!opts || opts.push !== false) Router.push();
        }
        Object.keys(SUBTABS).forEach(tabId => subtabButtons(tabId).forEach(btn => {
            btn.addEventListener('click', () => selectSubtab(tabId, btn.dataset.view || ''));
            // The tablist keyboard pattern, over the sub-tabs on show.
            btn.addEventListener('keydown', (e) => {
                const tabs = subtabButtons(tabId).filter(b => !b.hidden);
                const idx = tabs.indexOf(btn);
                let target = null;
                if (e.key === 'ArrowRight' || e.key === 'ArrowDown') target = tabs[(idx + 1) % tabs.length];
                else if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') target = tabs[(idx - 1 + tabs.length) % tabs.length];
                else if (e.key === 'Home') target = tabs[0];
                else if (e.key === 'End') target = tabs[tabs.length - 1];
                if (target) {
                    e.preventDefault();
                    selectSubtab(tabId, target.dataset.view || '', { focus: true });
                }
            });
        }));

        // DATA_VIEW_HAS says, per Data sub-tab that not every city has data
        // for, whether meta has any. Pavement and Roads always show.
        /** @type {Object<string, (meta: any) => boolean>} */
        const DATA_VIEW_HAS = {
            parking: meta => !!parkingStat(meta),
            people: meta => metaPopulation(meta) > 0,
            services: meta => serviceMetrics(meta).length > 0,
            sources: meta => !!(meta.sources && Array.isArray(meta.sources.parts) && meta.sources.parts.length > 0),
        };
        // syncDataViews shows the sub-tabs the city in view has data for. If
        // the one in view is not among them, Pavement replaces it, and the
        // address bar with it.
        /** @param {PvmtMeta | null} meta */
        function syncDataViews(meta) {
            const buttons = subtabButtons('data-tab');
            buttons.forEach(b => {
                const has = DATA_VIEW_HAS[b.dataset.view || ''];
                b.hidden = !!has && !(meta && has(meta));
            });
            const btn = buttons.find(b => b.dataset.view === subView['data-tab']);
            if (btn && !btn.hidden) {
                // The row has changed width under the selected sub-tab.
                revealSubtab(btn);
                return;
            }
            subView['data-tab'] = SUBTABS['data-tab'];
            showSubtab('data-tab');
            if (activeTab() === 'data-tab') Router.replace();
        }

        // dataScope is the pavement the Data tab describes: the city's own
        // when the scope toggle says so and meta.json has it (city_stats),
        // else every owner's. fellBack marks a city-only view of a city that
        // maintains none of its own in the data.
        /**
         * @param {any} meta
         * @returns {{city: boolean, fellBack: boolean, stats: PvmtStat[], paved: number, share: number}}
         */
        function dataScope(meta) {
            const own = Array.isArray(meta.city_stats) && meta.city_stats.length > 0;
            if (currentScope === 'city' && own) {
                return { city: true, fellBack: false, stats: meta.city_stats, paved: meta.city_total_paved || 0, share: meta.city_paved_share || 0 };
            }
            return { city: false, fellBack: currentScope === 'city', stats: meta.stats || [], paved: meta.total_paved || 0, share: meta.paved_share || 0 };
        }
        /** @param {{stats: any[]}} sc @param {string} rt */
        function dataStat(sc, rt) {
            return sc.stats.find(s => s.resource_type === rt) || null;
        }
        // pavementStats is the stats of every layer the city has data for, in
        // the scope the Data tab and Map panel describe. Under the city scope
        // a layer other owners have and the city has no row for is a zero:
        // one the city maintains none of (noneText), not one left out.
        /** @param {PvmtMeta} meta @returns {any[]} */
        function pavementStats(meta) {
            const sc = dataScope(meta), missing = missingLayers(meta);
            /** @type {PvmtStat[]} */
            const every = sc.city ? meta.stats || [] : [];
            return every.map(a => dataStat(sc, a.resource_type) || { resource_type: a.resource_type, area: 0 })
                .concat(sc.stats.filter(s => !every.some(a => a.resource_type === s.resource_type)))
                .filter(s => !missing.includes(s.resource_type));
        }
        // whoseText says whose noun ("roads", "pavement") the figures of the
        // scope in view count.
        /** @param {PvmtMeta} meta @param {string} noun */
        function whoseText(meta, noun) {
            const sc = dataScope(meta);
            return (sc.city ? 'City-maintained ' : 'Every owner\'s ') + noun + (sc.fellBack ? ' (the city maintains none of its own in the data)' : '');
        }
        // pavementGaps is what a total over every layer leaves out: the
        // layers the city has no data for, or only some.
        /** @param {PvmtMeta} meta @returns {string[]} */
        function pavementGaps(meta) {
            const missing = missingLayers(meta), partial = partialLayers(meta);
            return [missing.length > 0 ? 'Excludes ' + missing.join(', ') + ' (no data)' : '',
                partial.length > 0 ? 'Partial: ' + partial.join(', ') + ' (a source failed)' : ''].filter(Boolean);
        }
        // cityAreaText is the city's land in square miles or kilometers.
        /** @param {PvmtMeta} meta */
        function cityAreaText(meta) {
            return fmtNum1(toAreaVeryLarge(meta.city_area || 0));
        }
        // noneText says why a layer in the data has no area.
        /** @param {PvmtMeta} meta @param {string} rt */
        function noneText(meta, rt) {
            const every = dataStat({ stats: meta.stats || [] }, rt), own = dataStat(dataScope(meta), rt);
            // Spaces under the ground, or in a lot other pavement covers.
            if (own && own.parking_spaces > 0) return 'mapped, but adds no area';
            return dataScope(meta).city && every && every.area > 0 ? 'none maintained by the city' : 'none mapped with any area';
        }
        // shareText is part over whole as a whole percentage; a share that
        // is not nothing never reads "0%".
        /** @param {number} part @param {number} whole */
        function shareText(part, whole) {
            return whole > 0 ? share(part / whole) : '–';
        }
        // lotAreaText is one lot's area in the base display unit.
        /** @param {number} sqm */
        function lotAreaText(sqm) {
            const v = toAreaBase(sqm);
            return fmtNum(v >= 1000 ? Math.round(v / 100) * 100 : v) + ' ' + areaUnit();
        }
        // metaPopulation is the city's residents (meta.metrics, summed over
        // its hexes), 0 when it has no census data.
        /** @param {any} meta */
        function metaPopulation(meta) {
            const pop = meta && meta.metrics && meta.metrics.population;
            return pop && pop.total > 0 ? pop.total : 0;
        }

        // renderDataTab fills the Data tab from the city's meta.json: its
        // name, the headline tiles, and every sub-tab's section, then shows
        // the sub-tabs the city has data for. Every figure follows the
        // units toggle, and the pavement figures the scope toggle. null
        // (the city's data did not load) names the city over an empty tab.
        /** @param {PvmtMeta | null} meta */
        function renderDataTab(meta) {
            // The heading names the city in view even when its data did not load.
            const cityName = document.getElementById('data-city-name');
            if (cityName) cityName.textContent = (meta && meta.name) || currentCityName();
            renderDataHeader(meta);
            renderDataPavement(meta);
            renderDataRoads(meta);
            renderCityWidths(meta);
            renderDataParking(meta);
            renderDataPeople(meta);
            renderDataServices(meta);
            renderDataSources(meta);
            syncDataViews(meta);
        }

        // minSecText is a duration in words: "5 min 20 s".
        /** @param {number} seconds */
        function minSecText(seconds) {
            const t = Math.round(seconds), m = Math.floor(t / 60), s = t % 60;
            return m > 0 ? m + ' min' + (s ? ' ' + s + ' s' : '') : s + ' s';
        }
        // dataTable is a Data section's table: head and body are its cells'
        // HTML. Its wrapper scrolls sideways on a phone when the table is
        // wider than the screen, and the table keeps its full-width rules.
        /** @param {string} id @param {string} head @param {string} body */
        function dataTable(id, head, body) {
            return '<div class="table-scroll"><table class="cohort-table" id="' + id + '"><thead><tr>' + head + '</tr></thead><tbody>' + body + '</tbody></table></div>';
        }
        // notStoredText ends a sentence about a figure the city's results
        // lack: a snapshot is frozen, so it never gains one, while a latest
        // compute has it once the city is computed again.
        /** @param {PvmtMeta} meta */
        function notStoredText(meta) {
            return meta && meta.latest_compute ? 'has not been computed for this city yet' : 'is not part of this snapshot';
        }

        // renderDataHeader fills the tiles above the sub-tabs: the figures a
        // reader should have in mind whichever section they open. Each
        // pavement figure says whose pavement it is.
        /** @param {any} meta */
        function renderDataHeader(meta) {
            const el = document.getElementById('data-header-tiles');
            if (!el) return;
            if (!meta) { el.innerHTML = ''; return; }
            const sc = dataScope(meta);
            let html = '';
            if (meta.city_area > 0) {
                html += headlineTile('City area', cityAreaText(meta) + ' ' + areaVeryLargeUnit(),
                    areaText(meta.city_area) + ' of land, open water left out');
            }
            if (sc.paved > 0) {
                html += headlineTile('Paved area', areaText(sc.paved),
                    [sc.share > 0 ? pct1(sc.share) + ' of the city\'s land' : '', ...pavementGaps(meta), whoseText(meta, 'pavement')].filter(Boolean).join('. '));
            }
            const roads = dataStat(sc, 'roads');
            if (roads && roads.length_m > 0) {
                html += headlineTile('Road length', lengthText(roads.length_m), whoseText(meta, 'roads'));
            }
            const parking = dataStat(sc, 'parking');
            if (parking && parking.parking_spaces > 0) {
                html += headlineTile(metricLabel('parking_spaces'), fmtNum(parking.parking_spaces),
                    'Estimated, in ' + (sc.city ? 'parking mapped as public or the city\'s' : 'all mapped parking'));
            }
            const pop = metaPopulation(meta);
            if (pop > 0) {
                const homes = meta.metrics.housing_units;
                html += headlineTile('Residents', fmtNum(pop), (homes && homes.total > 0 ? fmtNum(homes.total) + ' homes. ' : '') + 'From 2020 Census blocks');
            }
            el.innerHTML = html;
        }

        // barRows draws one bar per row on a shared scale from zero, the
        // longest bar the full width: a label (and a note under it), the
        // bar, and its value in words. color is a CSS color, '' for the
        // series color. A row of no value has no bar.
        /** @param {{label: string, note?: string, value: number, text: string, sub?: string, color?: string}[]} rows @param {string} id @param {string} says */
        function barRows(rows, id, says) {
            const max = Math.max.apply(null, rows.map(r => r.value).concat(0));
            return '<div class="data-bars" id="' + id + '" role="group" aria-label="' + esc(says) + '">' + rows.map((r) => {
                const told = r.label + ': ' + r.text + (r.sub ? ', ' + r.sub : '');
                const fill = r.value > 0 && max > 0
                    ? '<span class="bar-fill" style="width:' + (100 * r.value / max).toFixed(2) + '%' + (r.color ? ';background:' + r.color : '') + '"></span>' : '';
                return '<div class="bar-row" title="' + esc(told) + '"><div class="bar-label">' + esc(r.label) + (r.note ? '<small>' + esc(r.note) + '</small>' : '') + '</div>' +
                    '<div class="bar-track" role="img" aria-label="' + esc(told) + '">' + fill + '</div>' +
                    '<div class="bar-value">' + esc(r.text) + (r.sub ? '<small>' + esc(r.sub) + '</small>' : '') + '</div></div>';
            }).join('') + '</div>';
        }

        // PARKING_KINDS groups meta.json's kinds of parking for a reader, in
        // the order shown (parkingPageConfig in internal/export/meta.go).
        const PARKING_KINDS = PVMT_CONFIG.parking ? PVMT_CONFIG.parking.kinds : [];

        // lotSizesHTML draws how large the city's surface lots are (the
        // 10th, 25th, 50th, 75th and 90th percentile of their ground area):
        // one strip on a logarithmic axis, since a few lots are many times
        // the size of most. The axis is in bare numbers, the unit named
        // once, so its labels stay apart on a phone. '' without the five
        // figures.
        /** @param {number[] | undefined} q */
        function lotSizesHTML(q) {
            if (!Array.isArray(q) || q.length !== 5 || !(q[0] > 0) || !(q[4] > q[0])) return '';
            const lo = Math.log(q[0] / 1.5), hi = Math.log(q[4] * 1.5);
            /** @param {number} v */
            const at = function (v) { return (100 * (Math.log(v) - lo) / (hi - lo)).toFixed(2); };
            /** @param {number} v */
            const bare = function (v) { return lotAreaText(v).replace(' ' + areaUnit(), ''); };
            const spaces = Math.max(1, Math.round(q[2] / PARKING_SPACE_SQM));
            const says = 'Half of the surface lots are between ' + lotAreaText(q[1]) + ' and ' + lotAreaText(q[3]) + '. The middle lot is ' + lotAreaText(q[2]) +
                ', room for about ' + counted(spaces, 'car', 'cars') + '. A tenth are under ' + lotAreaText(q[0]) + ' and a tenth over ' + lotAreaText(q[4]) + '.';
            return '<p id="lot-sizes-says">' + says + '</p>' +
                '<div class="width-dist no-value" id="lot-sizes"><div class="dist-row" title="' + esc(says) + '"><div class="dist-label">Surface lots<small>size in ' + areaUnit() + '</small></div>' +
                '<div class="dist-track" role="img" aria-label="' + esc(says) + '">' + quantileStrip(q, (v) => (Math.log(v) - lo) / (hi - lo)) + '</div></div>' +
                '<div class="dist-axis" aria-hidden="true"><div class="dist-label"></div><div class="dist-ticks">' +
                [q[0], q[2], q[4]].map((v) => { return '<span style="left:' + at(v) + '%">' + bare(v) + '</span>'; }).join('') +
                '</div></div></div>' +
                '<ul class="width-dist-key"><li><span class="key-mark"><span class="k-box"></span><span class="k-median"></span></span>Middle half of the lots, with the middle lot marked</li>' +
                '<li><span class="key-mark"><span class="k-line"></span></span>All but the smallest and largest tenth</li>' +
                '<li>The scale is logarithmic: each equal step to the right multiplies the size</li></ul>';
        }
        // PARKING_SPACE_SQM is the ground one parked car takes, aisles
        // included, as the space estimate assumes (methodology, Parking
        // space estimate; resource.ParkingSpaceAreaM2).
        const PARKING_SPACE_SQM = PVMT_CONFIG.parking ? PVMT_CONFIG.parking.space_area : NaN;

        // renderDataPavement fills the first sub-tab, the overview: how much
        // of each resource there is, and how long the sidewalks are. Roads
        // and parking have sub-tabs of their own. A city computed before a
        // figure was stored shows what it has.
        /** @param {any} meta */
        function renderDataPavement(meta) {
            const el = document.getElementById('data-view-overview');
            if (!el) return;
            if (!meta) { el.innerHTML = ''; return; }
            const sc = dataScope(meta);
            const missing = missingLayers(meta);
            const stats = pavementStats(meta);
            if (!stats.length) {
                el.innerHTML = '<p class="no-data" id="pavement-none">No pavement has been computed for this city yet.</p>';
                return;
            }
            let html = '<h3>What is paved</h3>' +
                '<p class="widths-note" id="pavement-scope-note">' + (sc.fellBack
                    ? 'This city maintains no pavement of its own in the data, so these are every owner\'s figures.'
                    : sc.city ? 'Pavement the city itself maintains: what the map does not mark as private, or as a state or county road.'
                    : 'All pavement inside the city boundary, whoever maintains it.') + '</p>';
            html += barRows(stats.map((s) => {
                return {
                    label: RESOURCE_NAMES[s.resource_type] || s.resource_type, value: s.area, color: layerColors[s.resource_type] || '',
                    text: areaText(s.area),
                    sub: !(s.area > 0) ? noneText(meta, s.resource_type) : meta.city_area > 0 ? shareText(s.area, meta.city_area) + ' of the city\'s land' : '',
                };
            }), 'pavement-areas', 'Paved area by kind of pavement');
            const paved = stats.filter(s => s.area > 0).map(s => s.resource_type);
            const meets = [paved.includes('sidewalks') ? 'a sidewalk runs beside a road' : '', paved.includes('parking') ? 'a lot\'s edge meets a street' : ''].filter(Boolean);
            if (paved.includes('roads') && meets.length > 0) {
                html += '<p class="widths-note" id="pavement-overlap">The ' + (paved.length === 2 ? 'two' : 'three') + ' overlap where ' + meets.join(' or ') + ', so they add up to more than the paved area above, which counts shared ground once.</p>';
            }
            const tabs = parkingStat(meta) ? 'Roads and parking are broken down under their own tabs above. ' : 'Roads are broken down under their own tab above. ';
            html += '<p class="widths-note" id="pavement-more">' + (paved.includes('roads') ? tabs : '') + 'What the pavement costs to maintain is under Forecast.</p>';
            if (missing.length > 0) {
                html += '<p class="widths-note" id="pavement-missing">No data for ' + esc(missing.join(' or ')) + ' in this city, so ' + (missing.length > 1 ? 'they are' : 'it is') + ' left out.</p>';
            }
            const roads = dataStat({ stats: stats }, 'roads');
            const sidewalks = dataStat({ stats: stats }, 'sidewalks');
            if (sidewalks && sidewalks.area > 0) {
                const area = areaText(sidewalks.area, true);
                const unit = UNIT_SYSTEM === 'metric' ? 'km' : 'mile';
                html += '<h3>Sidewalks</h3>';
                if (sidewalks.length_m > 0) {
                    html += '<p id="pavement-sidewalks">' + lengthText(sidewalks.length_m) + ' of sidewalk is mapped' +
                        (roads && roads.length_m > 0 ? ', ' + ratioText(sidewalks.length_m / roads.length_m) + ' ' + (UNIT_SYSTEM === 'metric' ? 'km' : 'mi') + ' for every ' + unit + ' of road' : '') +
                        ', covering ' + area + '. Few mapped sidewalks record a width, so most are drawn at a standard one: the area is an estimate, and the length is the reliable figure.</p>';
                } else {
                    html += '<p id="pavement-sidewalks">Mapped sidewalks cover ' + area + '. Their length ' + notStoredText(meta) + '.</p>';
                }
                html += '<p class="widths-note">Only sidewalks drawn as their own line on OpenStreetMap are counted, and a street with a sidewalk on each side counts twice. ' +
                    'A city with well under two ' + (UNIT_SYSTEM === 'metric' ? 'km' : 'miles') + ' of sidewalk for every ' + unit + ' of road most likely has sidewalks that are not on the map yet.</p>';
            }
            el.innerHTML = html;
        }

        // dataPavementStat is resource rt's stat in the scope the Data tab
        // describes, null when the city has no data for it.
        /** @param {PvmtMeta | null} meta @param {string} rt */
        function dataPavementStat(meta, rt) {
            return meta ? dataStat({ stats: pavementStats(meta) }, rt) : null;
        }

        // renderDataRoads fills the top of the Roads sub-tab: the roads by
        // type, largest first, with each type's length where the roads
        // compute stored it. The road widths follow it (renderCityWidths).
        // Empty for a city with no roads.
        /** @param {PvmtMeta | null} meta */
        function renderDataRoads(meta) {
            const el = document.getElementById('data-roads-types');
            if (!el) return;
            const roads = dataPavementStat(meta, 'roads');
            if (!roads || !Array.isArray(roads.classes) || !roads.classes.length) { el.innerHTML = ''; return; }
            const sc = dataScope(meta);
            const withLength = roads.length_m > 0;
            /** @type {PvmtStatClass[]} */
            const classes = roads.classes.filter((/** @type {PvmtStatClass} */ c) => c.area > 0).sort((/** @type {PvmtStatClass} */ a, /** @type {PvmtStatClass} */ b) => { return b.area - a.area; });
            /** @param {string} label @param {any} c a road class, or the roads total (length_m may be absent) @param {string} cls */
            const row = function (label, c, cls) {
                return '<tr' + (cls ? ' class="' + cls + '"' : '') + '><td>' + esc(label) + '</td>' + (withLength ? '<td class="number">' + (c.length_m > 0 ? lengthText(c.length_m) : '–') + '</td>' : '') +
                    '<td class="number">' + areaText(c.area, true) + '</td><td class="number">' + shareText(c.area, roads.area) + '</td></tr>';
            };
            el.innerHTML = '<h3>Roads by type</h3>' +
                '<p class="widths-note" id="roads-scope-note">' + (sc.fellBack ? 'This city maintains no roads of its own in the data, so these are every owner\'s roads. '
                    : sc.city ? 'Roads the city itself maintains. ' : 'Every road inside the city boundary, whoever maintains it. ') +
                'The types are OpenStreetMap\'s: residential streets are local ones, tertiary, secondary and primary are busier through streets in rising order, and service roads are alleys and access drives. ' +
                'Where two roads cross, the shared pavement is counted once, with the larger road, so a type\'s area is a little less than its length times its width.</p>' +
                dataTable('roads-types', '<th>Road type</th>' + (withLength ? '<th class="number">Length</th>' : '') + '<th class="number">Area</th><th class="number">Share of road area</th>',
                    classes.map((c) => { return row(streetTypeName(c.class), c, ''); }).join('') +
                    row('All roads', { area: roads.area, length_m: roads.length_m }, 'total-row'));
        }

        // parkingStat is the parking stat the Parking sub-tab describes, null
        // when there is none to describe; Pavement says why there is none.
        /** @param {PvmtMeta | null} meta */
        function parkingStat(meta) {
            const s = dataPavementStat(meta, 'parking');
            return s && (s.area > 0 || (s.parking_spaces || 0) > 0) ? s : null;
        }

        // renderDataParking fills the Parking sub-tab from the parking stat:
        // its spaces, how they were arrived at, the kinds of parking and the
        // surface lots' sizes (meta.json stats[].parking). Empty for a city
        // with no parking, whose sub-tab is hidden.
        /** @param {any} meta */
        function renderDataParking(meta) {
            const el = document.getElementById('data-view-parking');
            if (!el) return;
            const s = parkingStat(meta);
            el.innerHTML = s ? parkingHTML(s, meta) : '';
        }

        // parkingHTML is the Parking sub-tab's account of the parking stat
        // s. The city-only view is what the map marks as public or as the
        // city's, which is not the same as what the city owns, and it says so.
        /** @param {any} s @param {PvmtMeta} meta */
        function parkingHTML(s, meta) {
            const sc = dataScope(meta);
            let html = '<h3>Parking spaces</h3>' +
                '<p class="widths-note" id="parking-scope-note">' + (sc.fellBack ? 'This city maintains no pavement of its own in the data, so this is every owner\'s parking.'
                    : sc.city ? 'Parking the map marks as public or as the city\'s: curbside bays, lots open to the public and lots with a municipal owner. ' +
                        'The map rarely records who owns a lot, so a city lot with no such tag is left out, and some lots open to the public are privately owned. ' +
                        'For all mapped parking, choose All owners at the top of the page.'
                    : 'All mapped parking inside the city boundary, whoever owns it.') + '</p>';
            const p = s.parking, spaces = s.parking_spaces || 0;
            if (!p) {
                return html + '<p id="parking-lead">Mapped parking covers ' + areaText(s.area, true) +
                    (spaces > 0 ? ', room for an estimated ' + counted(spaces, 'car', 'cars') : '') +
                    '. A breakdown by kind of parking ' + notStoredText(meta) + '.</p>';
            }
            const lots = p.parking_lot_count;
            html += '<p id="parking-lead">' + fmtNum(lots) + ' mapped ' + (lots === 1 ? 'lot or garage holds' : 'lots and garages hold') + ' an estimated ' + counted(spaces, 'space', 'spaces') + '. ' +
                (p.parking_spaces_tagged > 0
                    ? shareText(p.parking_spaces_tagged, spaces) + ' of those spaces were counted by the volunteer mappers who drew the lots on OpenStreetMap. The rest are estimated from each lot\'s area'
                    : 'None were counted by the volunteer mappers who drew the lots on OpenStreetMap: all are estimated from each lot\'s area') +
                ', at one space for every ' + lotAreaText(PARKING_SPACE_SQM) + ' including aisles. Read the total as a rough figure.</p>';
            /** @type {{label: string, note: string, value: number, text: string, sub: string}[]} */
            const rows = [];
            PARKING_KINDS.forEach((g) => {
                /** @type {PvmtParkingKind[]} */
                const kinds = (p.kinds || []).filter((/** @type {PvmtParkingKind} */ k) => { return g.kinds.includes(k.kind); });
                if (!kinds.length) return;
                /** @param {'parking_lot_count' | 'parking_lot_area' | 'parking_spaces'} key */
                const sum = function (key) { return kinds.reduce((n, k) => { return n + (k[key] || 0); }, 0); };
                const n = sum('parking_lot_count'), area = sum('parking_lot_area');
                // A kind the city's features are all outside the boundary of.
                if (n === 0 && sum('parking_spaces') === 0) return;
                rows.push({
                    label: g.label, note: fmtNum(n) + ' mapped' + (area > 0 ? ', ' + areaText(area, true) + ' of ground' : ''),
                    value: sum('parking_spaces'), text: counted(sum('parking_spaces'), 'space', 'spaces'), sub: shareText(sum('parking_spaces'), spaces) + ' of spaces',
                });
            });
            if (rows.length) {
                html += barRows(rows, 'parking-kinds', 'Parking spaces by kind of parking') +
                    '<p class="widths-note">Surface lots include lots the map gives no kind for. A garage counts once toward paved ground, but its spaces are counted on every level the map records. ' +
                    'An underground garage paves nothing at ground level. Parking along the street is not counted unless it is mapped as an area of its own, and home garages and driveways are not counted at all.</p>';
            }
            const sizes = lotSizesHTML(p.parking_lot_area_quantiles);
            if (sizes) html += '<h3>How large the surface lots are</h3>' + sizes;
            return html;
        }

        // renderDataPeople fills the People sub-tab: who lives in the city
        // (the census figures of meta.json metrics) and how much pavement
        // there is for each of them. The header already gives the residents
        // and homes, so the tiles here are ratios. Empty for a city with no
        // census data, whose sub-tab is hidden.
        /** @param {any} meta */
        function renderDataPeople(meta) {
            const el = document.getElementById('data-view-people');
            if (!el) return;
            const pop = metaPopulation(meta);
            if (!(pop > 0)) { el.innerHTML = ''; return; }
            const metric = UNIT_SYSTEM === 'metric';
            const homes = (meta.metrics.housing_units && meta.metrics.housing_units.total) || 0;
            const sc = dataScope(meta);
            const roads = dataStat(sc, 'roads'), parking = dataStat(sc, 'parking'), sidewalks = dataStat(sc, 'sidewalks');
            const roadUnits = roads && roads.length_m > 0 ? toLengthLong(roads.length_m) : 0;
            let html = '<h3>Who lives here</h3>' +
                '<p class="widths-note">' + fmtNum(pop) + ' residents' + (homes > 0 ? ' in ' + fmtNum(homes) + ' homes' : '') +
                ', from the 2020 Census. It counts people block by block, and each block\'s count is shared among the map\'s hexagons by area, so the total can differ by a percent or so from the published figure.</p>' +
                '<div class="headlines" id="people-tiles">';
            const density = residentDensity(meta);
            if (density.value > 0) {
                html += headlineTile(densityLabel(), fmtNum(density.value), 'Over all the city\'s land' +
                    (density.step === 100 ? ', to the nearest hundred' : density.step === 10 ? ', to the nearest ten' : ''));
            }
            if (homes > 0) html += headlineTile('Residents for each home', (pop / homes).toFixed(1), 'Homes of every kind, occupied or not');
            if (roadUnits > 0) {
                html += headlineTile('Residents for each ' + (metric ? 'km' : 'mile') + ' of road', fmtNum(pop / roadUnits),
                    'The people sharing the cost of each ' + (metric ? 'km' : 'mile') + '. ' + whoseText(meta, 'roads'));
            }
            html += '</div>';
            /** @param {number} sqm */
            const perArea = function (sqm) { return fmtNum(toAreaBase(sqm / pop)) + ' ' + areaUnit(); };
            const mapped = 'Lots and garages on the map only: no home garages or driveways, and no unmarked parking along the street';
            const rows = [];
            if (sc.paved > 0) {
                const kinds = pavementStats(meta).filter(s => s.area > 0).map(s => s.resource_type);
                rows.push(['Paved area for each resident', perArea(sc.paved), capitalize(listed(kinds)) + (kinds.length > 1 ? ', shared ground counted once' : '')]);
            }
            if (roads && roads.area > 0) rows.push(['Road area for each resident', perArea(roads.area), '']);
            if (roads && roads.length_m > 0) {
                rows.push(['Road length for each resident', fmtNum1(toLengthShort(roads.length_m) / pop) + ' ' + lengthShortUnit(), '']);
            }
            if (parking && parking.area > 0) rows.push(['Parking area for each resident', perArea(parking.area), '']);
            if (parking && parking.parking_spaces > 0) {
                rows.push(['Mapped parking spaces for each resident', (parking.parking_spaces / pop).toFixed(2), mapped]);
                if (homes > 0) rows.push(['Mapped parking spaces for each home', (parking.parking_spaces / homes).toFixed(2), mapped]);
            }
            if (sidewalks && sidewalks.area > 0) rows.push(['Sidewalk area for each resident', perArea(sidewalks.area), '']);
            if (rows.length) {
                html += '<h3>Pavement for each resident</h3>' +
                    '<p class="widths-note" id="people-scope-note">' + (sc.city
                        ? 'Pavement the city itself maintains, divided among everyone who lives in the city.'
                        : 'All pavement inside the city boundary, whoever maintains it, divided among everyone who lives in the city.') + '</p>' +
                    dataTable('people-table', '<th>Figure</th><th class="number">Value</th>',
                        rows.map((r) => { return '<tr><td>' + esc(r[0]) + (r[2] ? '<small>' + esc(r[2]) + '</small>' : '') + '</td><td class="number">' + esc(r[1]) + '</td></tr>'; }).join(''));
            }
            el.innerHTML = html;
        }

        // serviceMetrics is the keys of the city's coverage metrics, in card
        // order: those of meta.json metrics that are held to a response
        // threshold (fire response time).
        /** @param {any} meta @returns {string[]} */
        function serviceMetrics(meta) {
            const m = (meta && meta.metrics) || {};
            return byMetricOrder(Object.keys(m).filter(k => m[k] && m[k].threshold_s > 0), lookupMetric);
        }

        // renderDataServices fills the Services sub-tab: for each coverage
        // metric, how much of the city is reached within the service's
        // threshold, the typical time, and the points it is served from.
        // The share is drawn as a bar only when it is a split: all or
        // nothing is said by its tile. Empty for a city with no coverage
        // computed, whose sub-tab is hidden.
        /** @param {any} meta */
        function renderDataServices(meta) {
            const el = document.getElementById('data-view-services');
            if (!el) return;
            let html = '';
            serviceMetrics(meta).forEach((key) => {
                const s = meta.metrics[key];
                const within = Math.max(0, Math.min(1, s.within_threshold_share || 0));
                const limit = minSecText(s.threshold_s);
                const points = s.point_label || 'Points of service';
                const parts = [
                    { cls: 'share-good', label: 'Reached within ' + limit, share: within },
                    { cls: 'share-rest', label: 'Not reached within ' + limit, share: 1 - within },
                ].filter((p) => { return p.share > 0; });
                const says = share(within) + ' of the places a road reaches are reached within ' + limit + '.';
                html += '<section class="service" data-metric="' + esc(key) + '"><h3>' + esc(metricLabel(key)) + '</h3>' +
                    '<p class="service-lead">' + says + ' The typical time is ' + minSecText(s.median) + ', and it ranges from ' +
                    minSecText(s.min) + ' to ' + minSecText(s.max) + ' across the city.</p>' +
                    '<div class="headlines">' +
                    headlineTile('Within ' + limit, share(within), 'Of the places a road reaches') +
                    headlineTile('Typical time', minSecText(s.median), 'Half the places are reached sooner, half later') +
                    (s.point_count > 0 ? headlineTile(esc(points), fmtNum(s.point_count),
                        s.outside_point_count > 0 ? fmtNum(s.outside_point_count) + ' of them outside the city' : 'All inside the city') : '') +
                    (s.unreachable_count > 0 ? headlineTile('Places not reached', fmtNum(s.unreachable_count), 'On a road, but no route to them was found') : '') +
                    '</div>' +
                    (parts.length > 1 ? '<div class="width-sources service-share"><div class="bar" role="img" aria-label="' + esc(says) + '">' +
                        parts.map((p) => { return '<span class="' + p.cls + '" style="flex-grow:' + p.share.toFixed(4) + ';flex-basis:0" title="' + esc(p.label) + ': ' + share(p.share) + '"></span>'; }).join('') +
                        '</div><ul>' +
                        parts.map((p) => { return '<li><span class="swatch ' + p.cls + '"></span><span>' + esc(p.label) + '</span><span class="pct">' + share(p.share) + '</span></li>'; }).join('') +
                        '</ul></div>' : '') +
                    (s.points_caveat ? '<p class="widths-note points-caveat">' + esc(s.points_caveat) + '</p>' : '') +
                    '<p class="widths-note">' + limit + ' is the target this site holds every city to. A place is one hexagon of the map that a road runs through. ' +
                    'Times are measured along the roads from the nearest station, and every one includes the time a crew takes to get under way, which is why the shortest is not zero. ' +
                    'Stations just outside the city count when they are the nearest. The map can be colored by these times under Color by.</p></section>';
            });
            el.innerHTML = html;
        }

        // SOURCE_LAYERS, SOURCE_UPSTREAMS and SOURCE_PARTS name meta.json
        // sources' layers, upstreams and result parts for a reader. One not
        // listed is shown by its own name, underscores as spaces.
        /** @type {Object<string, string>} */
        const SOURCE_LAYERS = {
            boundary: 'City boundary', ...RESOURCE_NAMES,
            census_blocks: 'Census blocks', fire_stations: 'Fire stations', routing_roads: 'Road network, for travel times',
        };
        /** @type {Object<string, string>} */
        const SOURCE_UPSTREAMS = {
            overpass: 'OpenStreetMap', 'overpass-relation': 'OpenStreetMap', nominatim: 'OpenStreetMap (boundary search)',
            arcgis: 'The local government\'s own map data (ArcGIS)', tigerweb: 'US Census Bureau',
        };
        /** @type {Object<string, string>} */
        const SOURCE_PARTS = {
            ...RESOURCE_NAMES, combined: 'Paved area, shared ground counted once',
            census: 'Residents and homes', 'service:fire': 'Fire response',
        };
        /** @param {Object<string, string>} names @param {string} key */
        function sourceLabel(names, key) {
            if (names[key]) return names[key];
            return capitalize(String(key).replace(/^service:/, '').replace(/_/g, ' '));
        }

        // renderDataSources fills the Sources sub-tab from meta.json sources:
        // which snapshot the figures are, where each layer behind them was
        // fetched from and when, what is missing, and when each part was
        // computed. Empty for a city with no results, whose sub-tab is
        // hidden.
        /** @param {PvmtMeta | null} meta */
        function renderDataSources(meta) {
            const el = document.getElementById('data-view-sources');
            if (!el) return;
            /** @type {PvmtSources | null | undefined} */
            const src = meta && meta.sources;
            if (!meta || !src || !Array.isArray(src.parts) || !src.parts.length) { el.innerHTML = ''; return; }
            const frozen = 'A snapshot is a frozen copy of the results: it does not change when the map data behind it is fetched again.';
            let html = '<h3>Where the data comes from</h3><p id="sources-lead">' + (meta.latest_compute
                ? 'These figures are this city\'s latest results, which have not been published as a snapshot yet. ' + frozen
                : 'These figures are ' + (meta.snapshot ? 'the snapshot <strong>' + esc(meta.snapshot) + '</strong>' : 'a snapshot') +
                    (meta.snapshot_date ? ', taken on ' + esc(meta.snapshot_date) : '') + '. ' + frozen) +
                '</p>';
            const layers = Array.isArray(src.layers) ? src.layers : [];
            if (layers.length) {
                const stale = layers.some((l) => { return !l.fetched_date; });
                html += dataTable('sources-layers', '<th>Data</th><th>Fetched from</th><th>Fetched on</th><th class="number">Records</th>',
                    layers.map((l) => {
                        return '<tr data-layer="' + esc(l.layer) + '"><td>' + esc(sourceLabel(SOURCE_LAYERS, l.layer)) + '</td><td>' + esc(sourceLabel(SOURCE_UPSTREAMS, l.source)) + '</td><td>' +
                            (l.fetched_date ? '<span class="nowrap">' + esc(l.fetched_date) + '</span>' : 'Fetched again since *') + '</td><td class="number">' + (/** @type {number} */ (l.feature_count) > 0 ? fmtNum(/** @type {number} */ (l.feature_count)) : '–') + '</td></tr>';
                    }).join('')) +
                    (stale ? '<p class="widths-note" id="sources-stale">* Fetched again after these figures were computed, so the newest fetch is not the one they came from, and its date and count are left out.</p>' : '') +
                    '<p class="widths-note" id="sources-records">A record is one item as the source holds it: a stretch of road, a lot, a census block. They are fetched for a rectangle around the city, ' +
                    'so there are more of them than the city has, and more than the counts on the other tabs.</p>';
            }
            // What is missing or partial.
            const missing = missingLayers(meta), failures = ingestFailures(meta), empty = emptyLayers(meta);
            const gaps = missing.map((rt) => {
                return sourceLabel(SOURCE_LAYERS, rt) + ': no data, ' + (failures[rt] ? 'the last fetch from ' + sourceNames(failures[rt]) + ' failed'
                    : empty[rt] ? 'none mapped in ' + sourceNames(empty[rt]) : 'not fetched for this city');
            }).concat(partialLayers(meta).map((rt) => {
                return sourceLabel(SOURCE_LAYERS, rt) + ': partial, the last fetch from ' + sourceNames(failures[rt]) + ' failed';
            }));
            // Services are not a pavement layer, so missingLayers never names
            // them: a city with no fire stations fetched says so here, as it
            // does for sidewalks.
            if (layers.length && !layers.some((l) => { return l.layer === 'fire_stations'; })) {
                gaps.push(sourceLabel(SOURCE_LAYERS, 'fire_stations') + ': no data, so fire response times are left out');
            }
            if (gaps.length) {
                html += '<h3>What is missing</h3><ul id="sources-gaps">' + gaps.map((g) => { return '<li>' + esc(g) + '</li>'; }).join('') + '</ul>';
            }
            html += '<h3>When the figures were worked out</h3>' +
                '<p class="widths-note">The roads, the parking and so on are each worked out separately from the data above, so their dates can differ.</p>' +
                dataTable('sources-parts', '<th>Figures</th><th>Worked out on</th>',
                    src.parts.map((p) => { return '<tr data-part="' + esc(p.part) + '"><td>' + esc(sourceLabel(SOURCE_PARTS, p.part)) + '</td><td>' + esc(p.computed_date) + '</td></tr>'; }).join('')) +
                '<p class="widths-note">Licenses and credits for every source are under About. The settings these figures were computed with are under Settings.</p>';
            el.innerHTML = html;
        }

        // lastCityMeta holds the most recently loaded city's meta.json so a units
        // toggle can re-render the (always-visible) stats panel from it without
        // rebuilding the map layers loadCityData otherwise touches.
        /** @type {PvmtMeta | null} */
        let lastCityMeta = null;

        // renderCityStats shows the side-panel stat cards for one city's meta,
        // closing any open detail panel (a new city's summary replaces it).
        /** @param {PvmtMeta} meta */
        function renderCityStats(meta) {
            const statsEl = document.getElementById('stats');
            if (!statsEl || !meta) return;
            savedPanelHTML = cityStatsHTML(meta);
            renderOpenDetail = null;
            clearRegionHighlight();
            statsEl.innerHTML = savedPanelHTML;
        }

        // statRow is one label/value row of a stats card (label and value are
        // trusted HTML); title, when given, is the label's tooltip, and key
        // the row's data-key.
        /** @param {string} label @param {string | number} value @param {string} [title] @param {string} [key] */
        function statRow(label, value, title, key) {
            return '<div class="stat-row"' + (key ? ' data-key="' + esc(key) + '"' : '') + '><span class="stat-label"' +
                (title ? ' title="' + title + '"' : '') + '>' + label +
                '</span><span class="stat-value">' + value + '</span></div>';
        }

        // statNote is a stats card's note row; text is escaped.
        /** @param {string} text */
        function statNote(text) {
            return '<div class="stat-row stat-note">' + esc(text) + '</div>';
        }

        // missingRows stand for a resource with nothing to show in the
        // Pavement card, saying why; both strings are escaped.
        /** @param {string} type @param {string} why */
        function missingRows(type, why) {
            return '<div class="type-rows missing" data-type="' + esc(type) + '">' + statNote(capitalize(type) + ': ' + why) + '</div>';
        }

        // typeRows are a resource's rows in the Pavement card, shared by the
        // city and region panels: its area and its parking spaces when
        // it has any (a unitless count, so no units conversion), then the
        // caller's extra rows (trusted HTML).
        /** @param {string} type @param {number} area @param {number} spaces @param {string} extra */
        function typeRows(type, area, spaces, extra) {
            return '<div class="type-rows" data-type="' + esc(type) + '">' +
                statRow(esc(capitalize(type)) + ' (' + areaLargeUnit() + ')', fmtNum1(toAreaLarge(area))) +
                (spaces > 0 ? statRow(metricLabel('parking_spaces'), fmtNum(spaces)) : '') +
                extra + '</div>';
        }

        // figureCards are the panel's cards below its summary, for the city
        // or a selected region: Pavement (each resource's rows, then the
        // stored pavement metrics', the roads' width), People and homes, and
        // a card for each service, whose rows need its name above them.
        // types are typeRows and missingRows; metrics maps a stored metric's
        // key to its rows, and one with nothing to say of the area as a
        // whole has none.
        /** @param {string[]} types @param {{key: string, rows: string}[]} metrics @returns {string} */
        function figureCards(types, metrics) {
            let pavement = types.join(''), people = '', services = '';
            for (const { key, rows } of metrics) {
                // Without its registry entry (hex-metrics.json did not load)
                // a metric has no name to show.
                const m = lookupMetric(key);
                if (!rows || !m) continue;
                const html = '<div class="metric-rows" data-metric="' + esc(key) + '">' + rows + '</div>';
                const group = metricGroup(m);
                if (group === 'Pavement') pavement += html;
                else if (group === 'People') people += html;
                else services += statCard(m.label, html);
            }
            return statCard('Pavement', pavement) + statCard('People and homes', people) + services;
        }

        // statCard is a titled card of rows (trusted HTML), or nothing when
        // it has none.
        /** @param {string} title @param {string} rows @returns {string} */
        function statCard(title, rows) {
            return rows ? '<div class="stat-card"><h3>' + esc(title) + '</h3>' + rows + '</div>' : '';
        }

        // cityStatsHTML renders the stat cards for one city's meta in the
        // current units, with the per-resident figures over the toggled resources
        // in the current scope.
        // meta is read loosely (PvmtMeta): its omitempty counts are compared
        // and passed on as if an absent one were 0.
        /** @param {any} meta */
        function cityStatsHTML(meta) {
            let statsHTML = '';
            const missing = missingLayers(meta);
            const failures = ingestFailures(meta);
            const empty = emptyLayers(meta);
            const partial = partialLayers(meta);
            // The pavement figures follow the scope toggle, as the Data tab's
            // do (dataScope), and say whose pavement they count.
            const sc = dataScope(meta);
            if (meta.city_area && meta.city_area > 0) {
                statsHTML +=
                    '<div class="stat-card summary-card"><h3>City summary</h3>' +
                    '<div class="stat-row stat-note" id="stats-scope-note">' + esc(whoseText(meta, 'pavement')) + '</div>' +
                    statRow('City area (' + areaVeryLargeUnit() + ')', cityAreaText(meta)) +
                    statRow('Paved area (' + areaLargeUnit() + ')', fmtNum1(toAreaLarge(sc.paved)), PAVED_AREA_TIP) +
                    statRow('Paved share', pct1(sc.share)) +
                    pavementGaps(meta).map(statNote).join('') +
                    '</div>';
            }
            /** @type {string[]} */
            const absent = [];
            missing.forEach(rt => {
                // An empty latest compute (a settings change before the
                // recompute) has every layer missing: it is not computed,
                // not un-ingested.
                // A layer every source answered empty for is mapped by none
                // of them, not un-ingested.
                const uncomputed = meta.latest_compute && (meta.stats || []).length === 0;
                const why = failures[rt] ? 'the last ingest from ' + sourceNames(failures[rt]) + ' failed'
                    : empty[rt] ? 'none mapped in ' + sourceNames(empty[rt])
                    : uncomputed ? 'not computed under the current settings' : 'not ingested for this city';
                absent.push(missingRows(rt, 'data unavailable, ' + why));
            });
            /** @type {string[]} */
            const types = [];
            pavementStats(meta).forEach(s => {
                // A layer with features but no area (every lot a point, say)
                // reads like a missing one, not as "0.0".
                if (!(s.area > 0) && !(s.parking_spaces > 0)) {
                    absent.push(missingRows(s.resource_type, noneText(meta, s.resource_type)));
                    return;
                }
                types.push(typeRows(s.resource_type, s.area, s.parking_spaces,
                    partial.includes(s.resource_type) ? statNote(capitalize(s.resource_type) + ' partial: no ' + sourceNames(failures[s.resource_type]) + ' data (its last ingest failed)') : ''));
            });
            // The rows of each per-hex metric with a figure for the whole city
            // (meta.metrics, over the painted hexes, so it describes what the
            // map shows). How the hexes spread is the map legend's to show.
            const metrics = byMetricOrder(Object.keys(meta.metrics || {}), lookupMetric).map(key => {
                const s = meta.metrics[key];
                return { key, rows:
                    metricTotalRows(metricLabel(key), metricFormat(key), { total: s.total, threshold: s.threshold_s, within: s.within_threshold_share || 0 }) +
                    cityAverageRow(key, meta) +
                    unreachableRow(s.unreachable_count) + pointsRows(s) };
            });
            statsHTML += figureCards(types.concat(absent), metrics) + ratioCardHTML(null, blendedTotal, '');
            return statsHTML;
        }

        // metricTotalRows are the rows a metric leads with: its label and
        // total for a count (a time, rate or density has no meaningful sum, so its
        // total is null), and the share within a threshold.
        /** @param {string} label @param {string} format @param {{total?: number | null, threshold?: number, within?: number | null}} st */
        function metricTotalRows(label, format, st) {
            return (st.total != null ? statRow(esc(label), fmtMetric(st.total, format)) : '') +
                (st.threshold && st.threshold > 0 && st.within != null ? statRow('Within ' + fmtMetric(st.threshold, format), share(st.within)) : '');
        }

        // unreachableRow counts the hexes on the road network no point of
        // service reaches: left blank on the map (they have no time), but
        // counted against the share within.
        /** @param {number | undefined} count */
        function unreachableRow(count) {
            return count && count > 0 ? statRow('Places not reached', fmtNum(count)) : '';
        }

        // cityAverageRow is a metric's figure for the whole city where its
        // hexes add up to none, the same one the Data tab gives: the average
        // road width, and residents over all the city's land.
        /** @param {string} key @param {any} meta @returns {string} */
        function cityAverageRow(key, meta) {
            if (key === 'mean_width') {
                const w = cityWidth(meta);
                if (!w) return '';
                return statRow(widthsOf(meta) ? 'Average width, ' + widthsOf(meta) : 'Average road width', widthText(w.used));
            }
            if (key === 'population_density') {
                const d = residentDensity(meta).value;
                return d > 0 ? statRow(densityLabel(), fmtNum(d)) : '';
            }
            return '';
        }

        // widthsOf names whose roads the widths cover where that is not whose
        // pavement the panel counts, '' where it is: a width row then says so.
        /** @param {any} meta */
        function widthsOf(meta) {
            if (!(meta && meta.widths)) return '';
            const every = meta.widths.scope === 'all';
            return every !== dataScope(meta).city ? '' : every ? 'every owner’s roads' : 'city-maintained roads';
        }

        // medianHexRow is a region's row for a metric whose hexes add up to
        // no total: the median of their values, labeled so. A metric that says
        // nothing of an area as a whole (width_local_share) has none, and nor
        // has a density of nobody, where most of the region's hexes are empty.
        /** @param {PvmtHexMetric} m @param {number} v @returns {string} */
        function medianHexRow(m, v) {
            switch (m.format) {
                case 'density': return densityInUnit(v) >= 0.5 ? statRow(densityLabel() + ' (median hex)', fmtNum(densityInUnit(v))) : '';
                case 'meters': return statRow(widthsOf(lastCityMeta) ? 'Median width, ' + widthsOf(lastCityMeta) : esc(m.label) + ' (median hex)', fmtMetric(v, m.format));
                case 'minutes': return statRow('Median response time', fmtMetric(v, m.format));
                default: return '';
            }
        }

        // residentDensity is the city's residents per square kilometer or
        // mile of all its land, 0 when unknown, and what it is rounded to: a
        // hundred, or less for a sparse city, whose figure a hundred would
        // swamp.
        /** @param {any} meta @returns {{value: number, step: number}} */
        function residentDensity(meta) {
            const pop = metaPopulation(meta);
            if (!(pop > 0 && meta.city_area > 0)) return { value: 0, step: 1 };
            const exact = pop / toAreaVeryLarge(meta.city_area);
            const step = exact >= 1000 ? 100 : exact >= 100 ? 10 : 1;
            return { value: Math.round(exact / step) * step, step: step };
        }
        function densityLabel() {
            return 'Residents per ' + areaVeryLargeUnit();
        }

        // pointsRows is a metric card's points-of-service rows: how many
        // points (fire: stations) are some hex's nearest, how many of those
        // are outside the city, and the exporter's caveat when the list looks
        // incomplete (meta.metrics[].points_caveat).
        /** @param {any} s @returns {string} */
        function pointsRows(s) {
            let html = '';
            if (s.point_count > 0) {
                const outside = s.outside_point_count > 0 ? ' (' + s.outside_point_count + ' outside the city)' : '';
                html += statRow(esc(s.point_label || 'Points of service'), s.point_count + outside,
                    'Nearest to at least one hex, inside the city boundary or across its line');
            }
            if (s.points_caveat) html += '<div class="stat-row stat-note points-caveat">' + esc(s.points_caveat) + '</div>';
            return html;
        }

        // refreshCityStats re-renders the stats panel once hex data arrives or
        // the resource toggles, scope or units change (the per-resident totals
        // depend on the first three, every number on the last). A detail
        // panel the user opened stays open and is re-rendered too; the
        // refreshed summary is what its close button restores.
        function refreshCityStats() {
            refreshHexPopup();
            const statsEl = document.getElementById('stats');
            if (lastCityMeta) renderDataTab(lastCityMeta);
            // Summary's facts are in the units and scope in view too.
            renderSummaryFacts();
            if (!statsEl || !lastCityMeta) return;
            if (!renderOpenDetail) {
                renderCityStats(lastCityMeta);
                return;
            }
            savedPanelHTML = cityStatsHTML(lastCityMeta);
            renderOpenDetail();
        }

        // openDetail shows a detail panel in #stats, keeping the summary its
        // close button restores. render redraws the panel from live state and
        // is kept so refreshCityStats can redraw it after a toggle.
        /** @param {() => void} render */
        function openDetail(render) {
            const statsEl = document.getElementById('stats');
            if (!statsEl) return;
            if (!renderOpenDetail) savedPanelHTML = statsEl.innerHTML;
            renderOpenDetail = render;
            render();
        }

        // One delegated listener for every detail panel's close button: the
        // panels are rebuilt as innerHTML on each refresh, so a listener bound
        // to the button itself would die with the first rebuild.
        {
            const statsEl = document.getElementById('stats');
            if (statsEl) statsEl.addEventListener('click', e => {
                if (!(e.target instanceof Element) || !e.target.closest('.close-btn, .region-clear')) return;
                clearRegionHighlight();
                renderOpenDetail = null;
                statsEl.innerHTML = savedPanelHTML;
            });
        }

        // blendedTotal sums a derivation property over the city's toggled
        // resources in the current scope: the city-wide numerator of a
        // per-resident or per-home ratio. year1_need totals each resource's year-1 cost
        // (the per-hex estimate splits exactly that by area share).
        /** @param {PvmtDeriveProp} prop */
        function blendedTotal(prop) {
            const byType = hexDataByScope[currentScope] || {};
            const cs = costSummaryByScope[currentScope] || {};
            let total = 0;
            for (const t of activeTypes) {
                if (prop === 'year1_need') {
                    if (hasCost(cs[t])) total += cs[t].year1_need || 0;
                    continue;
                }
                for (const f of byType[t] || []) total += f.properties[prop] || 0;
            }
            return total;
        }

        // RATIO_COUNTS are the people and the homes that the ratio card divides
        // a pavement total by, for the city and for a region, and
        // RATIO_FIGURES the totals each divides. Whole-area totals, never a
        // per-hex ratio, which a hex of a few residents turns into noise.
        /** @type {{over: string, each: string}[]} */
        const RATIO_COUNTS = [
            { over: 'population', each: 'resident' },
            { over: 'housing_units', each: 'home' },
        ];
        /** @type {{label: string, prop: PvmtDeriveProp, format: string}[]} */
        const RATIO_FIGURES = [
            { label: 'Maintained area', prop: 'area', format: 'area' },
            { label: 'Year-1 need', prop: 'year1_need', format: 'usd' },
        ];
        // ratioCardHTML is the per-resident and per-home card over the hexes
        // inArea accepts (every hex when it is null). total is a figure's sum
        // over the same hexes; suffix ends the title. A count of nobody is
        // left out of the rows and the title.
        /** @param {((hid: string) => boolean) | null} inArea @param {(prop: PvmtDeriveProp) => number} total @param {string} suffix */
        function ratioCardHTML(inArea, total, suffix) {
            const figures = RATIO_FIGURES.filter(r => derivedInputPresent(r.prop));
            if (figures.length === 0) return '';
            /** @type {string[]} */
            const each = [];
            let rows = '';
            for (const { over, each: one } of RATIO_COUNTS) {
                const metric = hexMetrics[over];
                let count = 0;
                for (const [hid, v] of Object.entries((metric && metric.values) || {})) {
                    if (!inArea || inArea(hid)) count += v;
                }
                if (count <= 0) continue;
                each.push('per ' + one);
                rows += '<div class="ratio-rows" data-over="' + over + '">' +
                    figures.map(r => statRow(esc(r.label + ' per ' + one), fmtMetric(total(r.prop) / count, r.format))).join('') + '</div>';
            }
            return statCard(capitalize(each.join(' and ')) + suffix, rows);
        }

        // resetCityMap drops the previous city's map layers, sources and
        // per-hex state before loadCityData draws the next.
        function resetCityMap() {
            ['region-highlight', 'served-highlight', 'hex-outline', 'hex-fill', 'boundary-line', 'metric-points'].forEach(id => {
                if (map.getLayer(id)) map.removeLayer(id);
            });
            ['region-highlight', 'served-highlight', 'hexgrid', 'boundary', 'metric-points'].forEach(id => {
                if (map.getSource(id)) map.removeSource(id);
            });
            hexDataByScope = { city: {}, all: {} };
            costSummaryByScope = { city: {}, all: {} };
            activeTypes = new Set(Object.keys(layerColors));
            hexMetrics = {};
            cityHexEdgeM = 0;
            hexGeomById = {};
        }

        // showCityMeta shows a city's meta.json (null when it did not load):
        // the subtitle date, the latest-compute badge, the stats, settings
        // and Data tab, and the solvency headline.
        /** @param {PvmtMeta | null} meta */
        function showCityMeta(meta) {
            // Without its meta.json, nothing of the previous city's date,
            // badge, stats or settings may stay on screen.
            const subtitleEl = document.querySelector('#panel .subtitle');
            if (subtitleEl) {
                subtitleEl.textContent = 'Pavement & Parking Analysis' +
                    (meta && meta.snapshot_date ? ' | Snapshot of ' + meta.snapshot_date : '');
            }
            // pvmt serve shows a city with no snapshot, or
            // ?snapshot=latest, from its latest compute: say so.
            const badgeEl = selectById('latest-compute-badge');
            if (badgeEl) badgeEl.hidden = !(meta && meta.latest_compute);
            if (meta) {
                setCityHeading(meta.name);
                lastCityMeta = meta;
                renderCityStats(meta);
                renderCitySettings(meta);
                renderDataTab(meta);
            } else {
                lastCityMeta = null;
                setCityHeading(currentCityName());
                const statsEl = document.getElementById('stats');
                if (statsEl) statsEl.innerHTML = '';
                savedPanelHTML = '';
                renderOpenDetail = null;
                renderCitySettings({ settings_toml: 'This city\'s settings could not be loaded.' });
                renderDataTab(null);
            }
            // The headline dates its insolvency year from snapshot_date,
            // and the Financials load can finish first.
            renderSolvencyHeadline();
        }

        // expandHexGrid expands hexgrid.geojson's one feature per hex, with
        // nested {all, city?} coverage keyed by resource, into the
        // per-scope, per-resource feature arrays (hexDataByScope) the render
        // path consumes, and records each hex's geometry.
        /** @param {PvmtHexGrid} hexData */
        function expandHexGrid(hexData) {
            for (const f of hexData.features) {
                const hid = f.properties.id;
                hexGeomById[hid] = f.geometry;
                for (const scope of ['all', 'city']) {
                    const byRes = hexScope(f.properties, scope);
                    if (!byRes) continue;
                    for (const rt of Object.keys(byRes)) {
                        const m = byRes[rt];
                        if (!hexDataByScope[scope][rt]) hexDataByScope[scope][rt] = [];
                        hexDataByScope[scope][rt].push({
                            geometry: f.geometry,
                            properties: {
                                hex_id: hid,
                                resource_type: rt,
                                area: m.area,
                                share: m.share,
                                // Estimated parking spaces apportioned to
                                // the hex; absent (0) for other resources.
                                spaces: m.spaces || 0,
                            },
                        });
                    }
                }
            }
        }

        // repairScope falls back to the other scope when currentScope has no
        // data and the other has. The button state and URL are kept in sync
        // via syncScopeToggle (no push: this is an internal repair, not a user
        // action).
        function repairScope() {
            const scope = scopeWithHexes(currentScope);
            if (scope === currentScope) return;
            currentScope = scope;
            syncScopeToggle();
        }

        // hasHexes reports whether the loaded city has any hex in scope.
        /** @param {string} scope @returns {boolean} */
        function hasHexes(scope) {
            return Object.keys(hexDataByScope[scope] || {}).length > 0;
        }

        // scopeWithHexes is scope, or the other scope when scope has no hexes
        // and the other has.
        /** @param {string} scope @returns {string} */
        function scopeWithHexes(scope) {
            const other = scope === 'city' ? 'all' : 'city';
            return !hasHexes(scope) && hasHexes(other) ? other : scope;
        }

        // expandHexMetrics turns hex-metrics.json's positional shape (one
        // "ids" list; each metric's "values" and "refs" aligned with it, null
        // where the metric has nothing, "unreachable" as positions in it) back into the per-metric maps keyed
        // by hex id that the rest of the page reads.
        /** @param {{ids?: string[], metrics: Record<string, any>}} hm @returns {Record<string, PvmtHexMetric>} */
        function expandHexMetrics(hm) {
            const ids = hm.ids || [];
            /** @type {Record<string, PvmtHexMetric>} */
            const out = {};
            for (const [key, m] of Object.entries(hm.metrics)) {
                /** @type {Record<string, number>} */
                const values = {};
                /** @type {Record<string, number>} */
                const refs = {};
                ids.forEach((id, i) => {
                    if (m.values && m.values[i] != null) values[id] = m.values[i];
                    if (m.refs && m.refs[i] != null) refs[id] = m.refs[i];
                });
                out[key] = Object.assign({}, m, { values: values }, m.refs ? { refs: refs } : {},
                    m.unreachable ? { unreachable: m.unreachable.map((/** @type {number} */ i) => ids[i]) } : {});
            }
            return out;
        }

        // loadCityData loads the city in view onto the map and its stats
        // panel, under the map's loading note.
        function loadCityData() {
            cityLoading = true;
            // The last city's Layers boxes act on layers that are gone.
            elementById('toggles').innerHTML = '';
            const region = buttonById('region-select-btn');
            if (region) region.disabled = true;
            const load = fetchCityData();
            const gen = cityLoadGen;
            return whileLoading('map-loading', load.finally(() => {
                if (gen !== cityLoadGen) return;
                cityLoading = false;
                settleScopeToggle();
                if (region) region.disabled = false;
            }));
        }

        async function fetchCityData() {
            const gen = ++cityLoadGen; // bail stale loads after each await
            const prefix = DATA_PREFIX; // snapshot to avoid mid-await mutation
            closeHexPopup(); // its hex belongs to the city being replaced
            resetCityMap();
            // Nor may the last city's facts stay under this one's name.
            lastCityMeta = null;
            renderSummaryFacts();

            // meta.json for the stats panel, and the stored per-hex metrics
            // (optional file: absent until a producer such as `pvmt services
            // compute` has run for the city), which title the panel's metric
            // cards, so they are in before it is shown. An unknown version is
            // refused with the banner, as hexgrid's is, but the map still
            // draws: only the stored Color-by options and the panel's metric
            // rows are lost. The fallback for a requested
            // metric the city lacks runs once the hex grid is in (see
            // metricAvailable).
            {
                const [meta, hm] = await Promise.all([
                    loadJSON(dataURL(prefix, 'meta.json')),
                    loadJSON(dataURL(prefix, 'hex-metrics.json'), { silent404: true }),
                ]);
                if (gen !== cityLoadGen) return; // a newer load superseded us
                if (hm && hm.v !== PVMT_CONFIG.hex_metrics_version) {
                    showError(dataURL(prefix, 'hex-metrics.json'),
                        'unsupported hex-metrics format (expected v' + PVMT_CONFIG.hex_metrics_version +
                        ') — re-export this site with a current pvmt');
                } else if (hm && hm.metrics) hexMetrics = expandHexMetrics(hm);
                showCityMeta(meta);
            }

            // Load and render boundary polygon
            {
                const data = await loadJSON(dataURL(prefix, 'boundary.geojson'));
                if (gen !== cityLoadGen) return; // a newer load superseded us
                renderSummaryOutline(data);
                if (data) {
                    if (!map.getSource('boundary')) {
                        map.addSource('boundary', { type: 'geojson', data });
                        map.addLayer({
                            id: 'boundary-line', type: 'line', source: 'boundary',
                            paint: { 'line-color': cssVar('--map-outline'), 'line-width': 2, 'line-opacity': 0.8, 'line-dasharray': [3, 2] }
                        });
                    }
                    const frame = framingBounds(data);
                    // The first city is framed at once: flying in from the
                    // middle of all of them takes seconds.
                    if (frame) frameMap(frame, mapFramed);
                    mapFramed = true;
                }
            }

            let toggles = '';

            // Resource toggles — filter the blended hex grid by type. There is
            // no per-resource fill layer; empty data-layers skips the
            // visibility-setter while data-type still drives activeTypes and
            // updateHexGrid().
            for (const type of Object.keys(layerColors)) {
                toggles += '<label><input type="checkbox" checked data-layers="" data-type="' + type + '"><span class="legend-dot" style="background:' + layerColors[type] + '"></span>' + type + '</label>';
            }

            // Load hex cost summary: map[scope]map[resource]{...}, scope in
            // {city, all}. "city" is omitted when the city has no :city rows.
            // A city exported without one draws its map without the cost
            // colorings, so its absence is not reported.
            {
                const cs = await loadJSON(dataURL(prefix, 'hex-cost-summary.json'), { silent404: true });
                if (gen !== cityLoadGen) return; // a newer load superseded us
                if (cs) {
                    costSummaryByScope.city = cs.city || {};
                    costSummaryByScope.all = cs.all || {};
                }
            }

            // Load the hex grid — a single multi-scope file, one feature per
            // hex with nested {all, city?} coverage keyed by resource. Expand
            // it back into the per-scope/per-resource feature arrays the render
            // path consumes.
            //
            // A feature carries city-scope data in one of two shapes:
            //   - a "city" object, when it differs from "all";
            //   - "city_same": 1, when the two were byte-identical and the
            //     writer emitted the flag instead of a duplicate copy.
            // Only a feature with NEITHER has no city-scope data. That is the
            // condition that leaves hexDataByScope.city empty and keeps the
            // scope toggle hidden.
            //
            // Reading city_same is not optional once the writer emits it: about
            // 70% of features site-wide have identical scopes, so treating the
            // flag as "no city data" would silently drop them from the city
            // heatmap and every cost rollup built off it. The map would still
            // render — just under-reporting.
            const hexData = await loadJSON(dataURL(prefix, 'hexgrid.geojson'), { silent404: true });
            if (gen !== cityLoadGen) return; // a newer load superseded us
            // Refuse a hexgrid whose property shape we don't know. `hexData` is
            // legitimately null for a city with no hex stats (the export skips
            // the file and loadJSON returns null on a silent 404), so the null
            // check comes first — this must not fire on that.
            //
            // The failure this prevents is silent, not loud: misreading a
            // changed property shape (e.g. not expanding city_same) drops ~70%
            // of city-scope features with no error anywhere. Better to show the
            // banner and render nothing than a plausible wrong map.
            // The version is the exporter's (export.HexGridFileVersion),
            // injected so the two cannot drift.
            if (hexData && !hexgridReadable(hexData, dataURL(prefix, 'hexgrid.geojson'))) {
                return;
            }
            // A hex the boundary clip left whole ships without geometry; rebuild
            // it from its id and the file's lattice before anything reads it.
            if (hexData) PvmtCommon.fillHexGeometry(hexData);
            cityHexEdgeM = (hexData && hexData.lattice && hexData.lattice.hex_edge_m) || 0;
            if (hexData && hexData.features) expandHexGrid(hexData);

            repairScope();
            maybeRevealScopeToggle();

            // Every metric's inputs are in now (stored metrics, hex data, cost
            // summary). If the requested metric is unavailable for this city,
            // fall back to the default and rewrite the address bar so it no
            // longer claims it.
            if (!metricAvailable(hexMetric)) {
                hexMetric = DEFAULT_METRIC;
                Router.replace();
            }
            populateMetricSelect();
            renderLegend();
            refreshCityStats();

            if (hasHexes('city') || hasHexes('all')) {
                const blended = buildBlendedHexFC();
                if (!map.getSource('hexgrid')) {
                    map.addSource('hexgrid', { type: 'geojson', data: blended });
                    map.addLayer({
                        id: 'hex-fill', type: 'fill', source: 'hexgrid',
                        paint: {
                            'fill-color': /** @type {maplibregl.DataDrivenPropertyValueSpecification<string>} */ (hexFillColor()),
                            'fill-opacity': 0.6
                        }
                    });
                    map.addLayer({
                        id: 'hex-outline', type: 'line', source: 'hexgrid',
                        paint: { 'line-color': cssVar('--map-outline'), 'line-width': 0.5, 'line-opacity': 0.3 }
                    });
                }
                updateMetricPoints();
                if (pointsMetricKey()) {
                    toggles += '<label><input type="checkbox" data-points data-layers=""' + (pointsShown() ? ' checked' : '') +
                        '><span class="legend-dot" style="background:var(--metric-seq-6)"></span>' + esc(pointsLabel(pointsMetricKey())) + '</label>';
                }
                toggles += '<label><input type="checkbox" checked data-layers="hex-fill,hex-outline"><span class="legend-gradient" style="background:linear-gradient(90deg,var(--metric-seq-2),var(--metric-seq-6))"></span>hex grid</label>';
                // Hover/click handlers for the hex-fill layer are registered
                // ONCE at startup (registerHexHandlers), not here. MapLibre
                // layer-scoped listeners are keyed by layer id and survive
                // removeLayer/addLayer, so registering them inside loadCityData
                // (which re-runs on every city/snapshot switch) stacked one set
                // per switch. The registered handlers read live module state.
            }

            elementById('toggles').innerHTML = toggles;
            queryAll('#toggles input').forEach(cb => {
                cb.addEventListener('change', e => {
                    const input = e.target;
                    if (!(input instanceof HTMLInputElement)) return;
                    const vis = input.checked ? 'visible' : 'none';
                    const layers = input.dataset.layers ? input.dataset.layers.split(',') : [];
                    layers.forEach(id => map.setLayoutProperty(id, 'visibility', vis));
                    if (input.dataset.points !== undefined) {
                        showPoints = input.checked;
                        updateMetricPoints();
                    }

                    // Update activeTypes and reblend hex grid
                    const type = input.dataset.type;
                    if (type) {
                        if (input.checked) {
                            activeTypes.add(type);
                        } else {
                            activeTypes.delete(type);
                        }
                        updateHexGrid();
                    }
                });
            });

        }

        // Register the hex-fill hover/click handlers exactly once. They read live
        // module state (hexDataByScope/costSummaryByScope/currentScope/activeTypes),
        // so re-running loadCityData with new data is reflected without re-binding.
        // Registered before the layer exists is fine: MapLibre layer-scoped listeners
        // simply don't fire until a layer with that id is present.
        function registerHexHandlers() {
            const tooltip = elementById('hex-tooltip');
            map.on('mousemove', 'hex-fill', e => {
                map.getCanvas().style.cursor = 'pointer';
                if (e.features && e.features.length > 0) {
                    const p = e.features[0].properties;
                    // The hex the popup already shows needs no tooltip on top.
                    if (popupHexId !== null && p.hex_id === popupHexId) {
                        tooltip.style.display = 'none';
                        return;
                    }
                    /** @param {string} key @param {string} value */
                    const line = (key, value) => '<strong>' + esc(metricLabel(key)) + ':</strong> ' + value;
                    tooltip.innerHTML =
                        line('maintained_share', (p.share != null ? Math.round(p.share * 100) : 0) + '%') + '<br>' +
                        line('maintained_area', fmtArea(p.area || 0)) + '<br>' +
                        line('year1_need', fmtMoney(p.year1_need || 0)) +
                        (p.spaces > 0 ? '<br>' + line('parking_spaces', fmtNum(p.spaces)) : '') +
                        metricTooltipLine(p);
                    tooltip.style.display = 'block';
                    tooltip.style.left = (e.point.x + 12) + 'px';
                    tooltip.style.top = (e.point.y - 12) + 'px';
                    // Nor may it cover the open popup.
                    const popEl = popupHexId !== null && hexPopup.getElement ? hexPopup.getElement() : null;
                    if (popEl) {
                        const a = tooltip.getBoundingClientRect(), b = popEl.getBoundingClientRect();
                        if (a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom) tooltip.style.display = 'none';
                    }
                }
            });
            map.on('mouseleave', 'hex-fill', () => {
                map.getCanvas().style.cursor = '';
                tooltip.style.display = 'none';
            });
            // Any map click closes the popup; a click on a hex then reopens
            // it there. The two listeners run in this order (MapLibre fires
            // a type's listeners in registration order), so a click on
            // another hex moves the popup and a click off the hexes closes it.
            map.on('click', () => closeHexPopup());
            map.on('click', 'hex-fill', e => {
                if (selecting) return; // region-select drag in progress; don't open the popup
                if (!e.features || e.features.length === 0 || e.features[0].properties.hex_id == null) return;
                openHexPopup(e.features[0].properties.hex_id, e.lngLat);
            });
            // A station sits on a hex: its listener runs after the hex's, so
            // a click on it ends on the station.
            map.on('click', 'metric-points', e => {
                if (selecting) return;
                const idx = e.features && e.features[0] ? e.features[0].properties.point : null;
                if (idx == null) return;
                openPointPopup(Number(idx), e.lngLat);
            });
            map.on('mouseenter', 'metric-points', () => { map.getCanvas().style.cursor = 'pointer'; });
            map.on('mouseleave', 'metric-points', () => { map.getCanvas().style.cursor = ''; });
            document.addEventListener('keydown', e => {
                if (e.key === 'Escape' && popupOpen()) closeHexPopup();
            });
        }

        // The hex popup: one hex's breakdown, anchored where it was clicked.
        // One MapLibre Popup is reused; popupHexId is the hex it shows (null
        // while closed) and popupBody its content, redrawn in place by
        // refreshHexPopup so a toggle elsewhere does not pull focus into it.
        // The city summary stays in the panel throughout.
        /** @type {any} */
        let hexPopup = null;
        /** @type {string | null} */
        let popupHexId = null;
        /** @type {HTMLElement | null} */
        let popupBody = null;
        // popupPoint is the point of service (a station, by its index in the
        // metric's points) the popup shows in place of a hex; null otherwise.
        /** @type {number | null} */
        let popupPoint = null;
        function popupOpen() { return popupHexId !== null || popupPoint !== null; }
        // popupAdded is whether the popup is on the map.
        let popupAdded = false;
        /** @param {string} hexId @param {any} lngLat */
        function openHexPopup(hexId, lngLat) {
            popupHexId = hexId;
            popupPoint = null;
            showPopup(lngLat);
        }
        /** @param {number} idx @param {any} lngLat */
        function openPointPopup(idx, lngLat) {
            popupHexId = null;
            popupPoint = idx;
            showPopup(lngLat);
        }
        /** @param {any} lngLat */
        function showPopup(lngLat) {
            if (!hexPopup) {
                popupBody = document.createElement('div');
                popupBody.className = 'hex-detail';
                hexPopup = new maplibregl.Popup({ className: 'hex-popup', maxWidth: '320px', closeOnClick: false, closeOnMove: false, focusAfterOpen: true });
                hexPopup.setDOMContent(popupBody);
                // The close button, Escape, a map click, a city or Color by
                // change all end here.
                hexPopup.on('close', () => {
                    const el = hexPopup.getElement && hexPopup.getElement();
                    const hadFocus = !!(el && el.contains(document.activeElement));
                    popupHexId = null;
                    popupPoint = null;
                    popupAdded = false;
                    clearHighlight('served-highlight');
                    const status = document.getElementById('hex-popup-status');
                    if (status) status.textContent = '';
                    // Focus inside the closed popup would fall to <body>;
                    // hand it back to the map.
                    const canvas = map.getCanvas();
                    if (hadFocus && canvas && typeof canvas.focus === 'function') canvas.focus();
                });
            }
            renderHexPopup();
            if (lngLat) hexPopup.setLngLat(lngLat);
            // Adding an open popup closes it first, which would end the
            // station's popup a hex click under it has just opened.
            if (!popupAdded) hexPopup.addTo(map);
            popupAdded = true;
            const el = hexPopup.getElement && hexPopup.getElement();
            if (el) {
                // A non-modal dialog named by its heading; focus moves to its
                // close button on open (focusAfterOpen), so a keyboard user
                // lands in it and a screen reader announces it.
                el.setAttribute('role', 'dialog');
                el.setAttribute('aria-labelledby', 'hex-popup-title');
                el.onmouseenter = () => { const t = document.getElementById('hex-tooltip'); if (t) t.style.display = 'none'; };
            }
            const tooltip = document.getElementById('hex-tooltip');
            if (tooltip) tooltip.style.display = 'none';
        }
        function closeHexPopup() {
            if (hexPopup && popupOpen()) hexPopup.remove();
        }
        // refreshHexPopup redraws an open popup from live state (resource
        // toggles, scope, units).
        function refreshHexPopup() {
            if (popupOpen()) renderHexPopup();
        }

        // renderHexPopup fills the popup with the open hex's per-resource
        // breakdown over the toggled resources in the active scope, so it
        // matches what the heatmap paints for that hex, and puts a one-line
        // summary in the polite live region for a screen reader.
        function renderHexPopup() {
            if (!popupBody || !popupOpen()) return;
            const point = popupPoint !== null ? pointDetail(popupPoint) : null;
            const d = point || hexDetail(/** @type {string} */ (popupHexId));
            popupBody.innerHTML = d.html;
            popupBody.dataset.hex = popupHexId || '';
            // A station's popup outlines the hexes it counts.
            if (point && point.hexes.length > 0) {
                // Every hex it counts, drawn on the map or not: a hex with
                // none of the pavement in view is still one it is nearest to.
                setHighlight('served-highlight', hexFeatures(point.hexes));
            } else clearHighlight('served-highlight');
            const status = document.getElementById('hex-popup-status');
            if (status) status.textContent = d.summary;
        }

        // hasCost reports whether a resource's cost summary prices any area;
        // typeCost is its year-1 need split to area of it, by area share.
        /** @param {any} cs */
        function hasCost(cs) {
            return !!cs && cs.area > 0;
        }
        /** @param {any} cs @param {number} area */
        function typeCost(cs, area) {
            return hasCost(cs) ? (area / cs.area) * cs.year1_need : 0;
        }

        // hexFeature is a resource's feature in one hex: its list indexed by
        // hex id once (a scope's lists are built whole on load and never
        // grow), so a region of many hexes does not scan every list per hex.
        const hexIndexes = new WeakMap();
        /** @param {any[]} list @param {string} hexId */
        function hexFeature(list, hexId) {
            let index = hexIndexes.get(list);
            if (!index) {
                index = new Map(list.map(f => [f.properties.hex_id, f]));
                hexIndexes.set(list, index);
            }
            return index.get(hexId);
        }

        // hexFigures is one hex's pavement over the toggled resources in the
        // active scope, per resource (area, coverage share, est. parking
        // spaces, est. year-1 cost: the resource's cost-summary need split by
        // the hex's share of its area) and in total. land is the hex's land
        // area: a resource's area over its share, as the producer measured
        // it, else the hex polygon's. The largest share gives it, since a
        // share is rounded and a sliver's rounds by a lot.
        /** @param {string} hexId */
        function hexFigures(hexId) {
            const hexDataByType = hexDataByScope[currentScope] || {};
            const costSummary = costSummaryByScope[currentScope] || {};
            /** @type {{type: string, area: number, share: number, spaces: number, cost: number}[]} */
            const types = [];
            const total = { area: 0, share: 0, spaces: 0, cost: 0, hasCost: false };
            let land = 0, landShare = 0;
            for (const type of Object.keys(layerColors)) {
                if (!activeTypes.has(type)) continue;
                const match = hexFeature(hexDataByType[type] || [], hexId);
                if (!match) continue;
                const area = match.properties.area || 0;
                const share = match.properties.share || 0;
                const spaces = match.properties.spaces || 0;
                const cs = costSummary[type];
                const cost = typeCost(cs, area);
                if (hasCost(cs)) total.hasCost = true;
                if (share > landShare && area > 0) { land = area / share; landShare = share; }
                types.push({ type, area, share, spaces, cost });
                total.area += area;
                total.share += share;
                total.spaces += spaces;
                total.cost += cost;
            }
            total.share = Math.min(total.share, 1);
            if (!land) land = geomAreaM2(hexGeomById[hexId]);
            return { types, total, land };
        }

        // geomAreaM2 is a polygon's area in square meters, from its outer
        // ring on a local equirectangular projection: close enough for a
        // hex-sized cell. 0 for anything else.
        /** @param {any} geom */
        function geomAreaM2(geom) {
            const ring = outerRing(geom);
            if (!ring || ring.length < 3) return 0;
            const mPerDeg = 111320;
            return ringDegArea(ring) * mPerDeg * mPerDeg;
        }

        // metricGroup files a stored per-hex metric under the popup's
        // Pavement, People or Services heading, by its registry group.
        /** @param {PvmtHexMetric} m */
        function metricGroup(m) {
            return m.group === 'services' ? 'Services' : (m.group === 'pavement' ? 'Pavement' : 'People');
        }

        // hexMetricRows lists the stored metrics this city has a value for in
        // one hex, each in its registry format, grouped as metricGroup files
        // them. The pavement sums are the Pavement table, which the stored
        // pavement metrics (the road widths) follow.
        /** @param {string} hexId */
        function hexMetricRows(hexId) {
            /** @type {Record<string, string>} */
            const groups = { Pavement: '', People: '', Services: '' };
            for (const key of availableMetricKeys()) {
                const m = lookupMetric(key);
                if (!m || m.derive) continue;
                const v = metricValue(m, hexId, {});
                if (v == null || !Number.isFinite(v)) continue;
                const refIdx = m.refs ? m.refs[hexId] : undefined;
                const pt = refIdx != null && m.points ? m.points[refIdx] : null;
                // The point of service (the nearest station) on its own line
                // under the value, so a long name never squeezes the row.
                const ref = pt ? '<span class="stat-ref">' + esc(String(pt.name || pt.id)) + '</span>' : '';
                groups[metricGroup(m)] += statRow(esc(m.label), fmtMetric(v, m.format) + ref);
            }
            return groups;
        }

        // noPavementText says why a hex lists no pavement: its layers are
        // unticked, other owners maintain what it has, or none is mapped.
        /** @param {string} hexId */
        function noPavementText(hexId) {
            const has = (/** @type {string} */ scope) => Object.values(hexDataByScope[scope] || {})
                .some(list => ((hexFeature(list, hexId) || {}).properties || {}).area > 0);
            if (has(currentScope)) return 'no pavement in the layers shown';
            return has('all') ? 'no city-maintained pavement' : 'no mapped pavement';
        }

        // hexDetail is one hex's breakdown, grouped Pavement / People /
        // Services: the popup's HTML and a plain-text summary of it. The
        // heading names the hex by its size and paving, not its grid id.
        /** @param {string} hexId */
        function hexDetail(hexId) {
            const { types, total, land } = hexFigures(hexId);
            const paved = share(total.share);
            const landText = land > 0 ? fmtNum1(toAreaLarge(land)) + ' ' + areaLargeUnit() : '';
            let pavement = '';
            if (types.length > 0) {
                pavement =
                    '<table><tr><th>Type</th><th>Area</th><th>Paved</th>' + (total.hasCost ? '<th>' + metricLabel('year1_need') + '</th>' : '') + '</tr>' +
                    types.map(t => '<tr><td>' + esc(t.type) + '</td><td>' + fmtArea(t.area) + '</td><td>' + share(t.share) + '</td>' +
                        (total.hasCost ? '<td>' + fmtMoney(t.cost) + '</td>' : '') + '</tr>').join('') +
                    (types.length > 1 ? '<tr class="total-row"><td>Total</td><td>' + fmtArea(total.area) + '</td><td>' + paved + '</td>' +
                        (total.hasCost ? '<td>' + fmtMoney(total.cost) + '</td>' : '') + '</tr>' : '') +
                    '</table>' +
                    (total.spaces > 0 ? statRow(metricLabel('parking_spaces'), fmtNum(total.spaces)) : '');
            }
            const groups = hexMetricRows(hexId);
            /** @param {string} title @param {string} body */
            const section = (title, body) => body ? '<div class="hex-group"><h4>' + title + '</h4>' + body + '</div>' : '';
            const sub = [landText, types.length === 0 ? noPavementText(hexId)
                : paved + (currentScope === 'city' ? ' city-maintained pavement' : ' paved')].filter(Boolean).join(' · ');
            return {
                html:
                    '<h3 id="hex-popup-title">Hex details</h3>' +
                    '<div class="hex-sub">' + sub + '</div>' +
                    section('Pavement', pavement + groups.Pavement) +
                    section('People', groups.People) +
                    section('Services', groups.Services),
                summary: 'Hex details: ' + sub +
                    (types.length > 0 ? ', ' + fmtArea(total.area) + ' maintained' : '') +
                    (total.hasCost ? ', ' + metricLabel('year1_need').toLowerCase() + ' ' + fmtMoney(total.cost) : '') +
                    (total.spaces > 0 ? ', ' + fmtNum(total.spaces) + ' parking spaces' : ''),
            };
        }
        registerHexHandlers();

        // Heatmap colors are read from CSS vars (which differ per theme), and
        // the legend bar is built from the same colors and edges, so the map
        // and its legend always agree. Rebuilt on theme toggle. Every metric
        // paints its value (metric_v) through its registry scale: Kind picks
        // the color family (sequential → --metric-seq-*, diverging →
        // --metric-div-*) and each band gets one discrete color. A hex with
        // no value gets --metric-none (a bare step on a missing property
        // would be an expression error). cssVar (common.js) reads a token.
        // themed is a chart color that follows the theme: a Chart.js
        // scriptable option reading the token on every update, which the
        // theme switch triggers. alpha is two hex digits appended for a tint.
        /** @param {string} name @param {string} [alpha] */
        function themed(name, alpha) {
            return function() { return cssVar(name) + (alpha || ''); };
        }
        /** @param {{kind?: string}} scale */
        function scaleFamily(scale) {
            const kind = scale && scale.kind;
            if (kind === 'diverging') return '--metric-div-';
            return '--metric-seq-';
        }
        // scaleColors spreads n colors over the family's 6 stops.
        /** @param {{kind?: string}} scale @param {number} n */
        function scaleColors(scale, n) {
            const family = scaleFamily(scale);
            const colors = [];
            for (let i = 0; i < n; i++) {
                const stop = n === 1 ? 6 : 1 + Math.round(i * 5 / (n - 1));
                colors.push(cssVar(family + stop));
            }
            return colors;
        }
        /** @param {{kind?: string, bands?: number[] | null}} scale */
        function metricBandColors(scale) {
            const bands = (scale && scale.bands) || [];
            // One color per band: the edges plus one.
            return scaleColors(scale, bands.length + 1);
        }
        // lookupMetric resolves a key against the derived specs and this
        // city's stored metrics. Own-property lookup, so a shared link like
        // ?metric=constructor cannot resolve to a prototype member.
        /** @param {string} key @returns {PvmtHexMetric | null} */
        function lookupMetric(key) {
            if (Object.hasOwn(derivedMetrics, key)) return derivedMetrics[key];
            if (Object.hasOwn(hexMetrics, key)) return hexMetrics[key];
            return null;
        }
        // metricLabel is a metric's title from the registry (lookupMetric),
        // so a stat row and the Color by menu name it alike; the key when
        // the registry does not have it.
        /** @param {string} key */
        function metricLabel(key) {
            const m = lookupMetric(key);
            return m && m.label ? m.label : key;
        }
        // metricFormat is how a metric's values are written, from the
        // registry (lookupMetric); '' when it does not have the metric.
        /** @param {string} key */
        function metricFormat(key) {
            const m = lookupMetric(key);
            return (m && m.format) || '';
        }
        // derivedInputPresent reports whether this city has data for a derived
        // metric's per-resource property: a coloring with nothing to show (no
        // parking spaces, no forecast cost) is not offered rather than
        // painting every hex at zero.
        /** @param {PvmtDeriveProp} prop */
        function derivedInputPresent(prop) {
            const byType = hexDataByScope[currentScope] || {};
            const types = [...activeTypes].filter(t => (byType[t] || []).length > 0);
            if (prop === 'year1_need') {
                const cs = costSummaryByScope[currentScope] || {};
                return types.some(t => hasCost(cs[t]));
            }
            if (prop === 'spaces') return types.some(t => byType[t].some(f => f.properties.spaces > 0));
            return types.length > 0;
        }
        // metricAvailable: a stored metric is available when this city has
        // it; a derived sum when its input is present.
        /** @param {string} key */
        function metricAvailable(key) {
            const m = lookupMetric(key);
            if (!m) return false;
            if (!m.derive) return true;
            return derivedInputPresent(m.derive.prop);
        }
        // activeMetric returns the selected metric's description, or null
        // when it is unavailable (the city lacks it or its inputs).
        /** @returns {PvmtHexMetric | null} */
        function activeMetric() {
            return metricAvailable(hexMetric) ? lookupMetric(hexMetric) : null;
        }
        // shownMetric is the metric the paint and legend describe: the active
        // one, or the default for a city with nothing to color yet (no hex
        // data), so the legend still explains the map's default meaning.
        /** @returns {PvmtHexMetric | null} */
        function shownMetric() {
            return activeMetric() || lookupMetric(DEFAULT_METRIC);
        }
        // metricExtraHexes lists the hexes a metric covers beyond those with
        // toggled pavement rows: a stored metric's own hexes. A derived sum
        // covers only pavement hexes.
        /** @param {PvmtHexMetric} m */
        function metricExtraHexes(m) {
            return m.derive ? [] : Object.keys(m.values || {});
        }
        // metricValue resolves the metric's value for one hex from the blended
        // record (derived) or the stored values; null means "no value".
        /** @param {PvmtHexMetric} m @param {string} hid @param {Partial<BlendedHex>} data */
        function metricValue(m, hid, data) {
            if (!m.derive) {
                const v = m.values ? m.values[hid] : undefined;
                return v == null ? null : v;
            }
            const num = data[m.derive.prop] || 0;
            return m.derive.max ? Math.min(num, m.derive.max) : num;
        }
        // roundEdge is v, a legend edge as displayed, at the nearest round
        // number; a count's is whole.
        /** @param {number} v @param {boolean} whole */
        function roundEdge(v, whole) {
            const pow = Math.pow(10, Math.floor(Math.log10(v)));
            const step = [1, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10]
                .reduce((a, b) => Math.abs(Math.log(v / (b * pow))) < Math.abs(Math.log(v / (a * pow))) ? b : a);
            return whole ? Math.max(1, Math.round(step * pow)) : step * pow;
        }
        // metricBands is where the metric's colors change: the registry's
        // edges, with a per-hex total's scaled to this city's hexes, and any
        // the scaling or the viewer's units left uneven rounded as displayed.
        // The map paints at the edges the legend names.
        /** @param {PvmtHexMetric} metric @returns {number[]} */
        function metricBands(metric) {
            const bands = (metric.scale && metric.scale.bands) || [];
            const scale = metric.per_hex_edge_m && cityHexEdgeM > 0 ? Math.pow(cityHexEdgeM / metric.per_hex_edge_m, 2) : 1;
            if (metric.format === 'meters') {
                return UNIT_SYSTEM === 'metric' ? bands : bands.map(v => Math.round(toLengthShort(v)) / toLengthShort(1));
            }
            const shown = metric.format === 'area' ? toAreaBase(1) : metric.format === 'density' ? densityInUnit(1) : 1;
            if (scale === 1 && (shown === 1 || UNIT_SYSTEM === 'metric')) return bands;
            const rounded = bands.map(v => roundEdge(v * scale * shown, metric.format === 'int') / shown);
            // Small counts can round together; two colors then need the edges
            // as they fall.
            return rounded.every((v, i) => i === 0 || v > rounded[i - 1]) ? rounded : bands.map(v => v * scale);
        }
        function hexFillColor() {
            const metric = shownMetric();
            if (!metric) return cssVar('--metric-none');
            const bands = metricBands(metric);
            const colors = metricBandColors(metric.scale);
            // A value on an edge takes the band the legend ends there ("≤ 5:20",
            // as hexmetric.Scale has it). A step would give it the next one.
            /** @type {any[]} */
            const expr = ['case', ['!', ['has', 'metric_v']], cssVar('--metric-none')];
            bands.forEach((edge, i) => { expr.push(['<=', ['get', 'metric_v'], edge], colors[i]); });
            expr.push(colors[bands.length]);
            return expr;
        }
        document.addEventListener('pvmt:themechange', () => {
            if (map.getLayer('hex-fill')) {
                map.setPaintProperty('hex-fill', 'fill-color', hexFillColor());
            }
            if (map.getLayer('metric-points')) {
                map.setPaintProperty('metric-points', 'circle-color', metricPointColor());
            }
            renderLegend();
        });

        // fmtMetric renders a per-hex metric value per its registry format
        // (hexmetric.Format*): minutes is a time in words from seconds, area
        // follows the viewer's unit system.
        /** @param {number | null | undefined} v @param {string} format */
        function fmtMetric(v, format) {
            if (v == null || !Number.isFinite(v)) return '—';
            switch (format) {
                case 'minutes': return minSecText(v);
                case 'float1': return v.toFixed(1);
                case 'usd': return fmtMoney(v);
                case 'percent': return share(v);
                case 'area': return fmtArea(v);
                case 'meters': return widthText(v);
                case 'density': return fmtNum(densityInUnit(v)) + ' / ' + areaVeryLargeUnit();
                default: return fmtNum(v);
            }
        }

        // densityInUnit converts a per-m² density to per the viewer's large
        // area unit (km², or sq mi in imperial).
        /** @param {number} perSqM */
        function densityInUnit(perSqM) {
            return perSqM / toAreaVeryLarge(1);
        }

        // fmtLegend renders a legend edge: compact counts and areas (area in
        // the viewer's unit, the unit itself only where withUnit asks so a row
        // of ranges names it once), everything else as fmtMetric does.
        /** @param {number} v @param {string} format @param {boolean} withUnit */
        function fmtLegend(v, format, withUnit) {
            if (format === 'area') {
                return compact(toAreaBase(v)) + (withUnit ? ' ' + areaUnit() : '');
            }
            if (format === 'density') {
                return compact(densityInUnit(v)) + (withUnit ? ' / ' + areaVeryLargeUnit() : '');
            }
            // A width edge is a round number of meters; in feet it is rounded
            // to the whole foot, so a row of ranges reads "20–26", not
            // "19.7–26.2".
            if (format === 'meters') {
                const shown = UNIT_SYSTEM === 'metric' ? Math.round(v * 10) / 10 : Math.round(toLengthShort(v));
                return String(shown) + (withUnit ? ' ' + lengthShortUnit() : '');
            }
            // A dollar edge is compacted like the count and area edges, so a
            // row of ranges stays narrow ("$2.5K–$5K").
            if (format === 'usd') return '$' + compact(v);
            // "11:20" alone reads as a time of day.
            if (format === 'minutes') {
                // As a clock, m:ss: a row of ranges has no room for words.
                const t = Math.round(v), s = t % 60;
                return Math.floor(t / 60) + ':' + (s < 10 ? '0' : '') + s + (withUnit ? ' min' : '');
            }
            // A count reads in whole units: an apportioned 6.3 housing
            // units is "6", not "6.3"; large counts still compact ("1.2K").
            if (format === 'int') return Math.abs(v) < 1000 ? fmtNum(v) : compact(v);
            return fmtMetric(v, format);
        }

        // rangeText joins two legend edges, naming a dollar or percent sign or
        // a thousands suffix they share once ("$250–500K", "10–25%"): six
        // ranges then fit a phone.
        /** @param {string} lo @param {string} hi */
        function rangeText(lo, hi) {
            if (/[KMB%]$/.test(lo) && lo.slice(-1) === hi.slice(-1)) lo = lo.slice(0, -1);
            return lo + '–' + (lo[0] === '$' ? hi.replace('$', '') : hi);
        }

        // metricTooltipLine is the tooltip's extra line for the active metric.
        // A derived sum is already one of the tooltip's pavement lines
        // (coverage, area, cost, spaces), so it adds nothing.
        /** @param {{metric_v?: number, metric_ref?: string}} p a hex feature's properties */
        function metricTooltipLine(p) {
            const metric = activeMetric();
            if (!metric || p.metric_v == null) return '';
            if (metric.derive && metric.derive.op === 'sum') return '';
            return '<br><strong>' + esc(metric.label) + ':</strong> ' + fmtMetric(p.metric_v, metric.format) +
                (p.metric_ref ? ' · ' + esc(String(p.metric_ref)) : '');
        }

        // METRIC_GROUPS are the registry's groups (hexmetric.Group*), in the
        // order the menu, the city cards and the region card list them, with
        // the menu's heading for each.
        /** @type {Record<string, string>} */
        const METRIC_GROUPS = { pavement: 'Pavement', people: 'People', services: 'Services' };
        const METRIC_GROUP_RANK = Object.keys(METRIC_GROUPS);
        /** @param {{group?: string, order?: number} | null | undefined} m */
        function metricRank(m) {
            const g = METRIC_GROUP_RANK.indexOf((m && m.group) || '');
            return [g < 0 ? METRIC_GROUP_RANK.length : g, (m && m.order) || 0];
        }
        // byMetricOrder sorts metric keys by group, then order, then key.
        /** @param {string[]} keys @param {(key: string) => any} get */
        function byMetricOrder(keys, get) {
            return keys.slice().sort((a, b) => {
                const [ga, oa] = metricRank(get(a)), [gb, ob] = metricRank(get(b));
                return ga - gb || oa - ob || (a < b ? -1 : a > b ? 1 : 0);
            });
        }

        // availableMetricKeys lists the selectable metrics, derived and
        // stored, in display order.
        function availableMetricKeys() {
            const keys = Object.keys(derivedMetrics);
            for (const k of Object.keys(hexMetrics)) if (!Object.hasOwn(derivedMetrics, k)) keys.push(k);
            return byMetricOrder(keys, lookupMetric).filter(metricAvailable);
        }

        // populateMetricSelect lists every available metric in the toolbar's
        // Color by. With a single choice (or none yet: a city without hex
        // data) the control hides; the legend title names the metric either
        // way (renderLegend).
        function populateMetricSelect() {
            const sel = selectById('hex-metric');
            if (!sel) return;
            const keys = availableMetricKeys();
            sel.innerHTML = '';
            // One heading per group the city has a metric in.
            /** @type {Record<string, HTMLOptGroupElement>} */
            const groups = {};
            keys.forEach(key => {
                const o = document.createElement('option');
                o.value = key;
                const m = lookupMetric(key);
                o.textContent = (m && m.label) || key;
                const g = (m && m.group) || '';
                if (!Object.hasOwn(METRIC_GROUPS, g)) { sel.appendChild(o); return; }
                if (!groups[g]) {
                    groups[g] = document.createElement('optgroup');
                    groups[g].label = METRIC_GROUPS[g];
                    sel.appendChild(groups[g]);
                }
                groups[g].appendChild(o);
            });
            sel.value = hexMetric;
            const ctrl = /** @type {HTMLElement | null} */ (sel.closest('.color-by'));
            if (ctrl) ctrl.hidden = keys.length <= 1;
        }

        // renderLegend redraws the legend for the active metric: its title,
        // its one-line definition (the registry's source), and one hard-stop
        // block per band, labeled with its range ("≤ 5:20", "5:20–6:40", …,
        // "> 11:20").
        function renderLegend() {
            const bar = queryEl('#legend .legend-bar');
            const labels = queryEl('#legend .legend-labels');
            if (!bar || !labels) return;
            const metric = shownMetric();
            const title = document.getElementById('legend-title');
            if (title) title.textContent = (metric && metric.label) || '';
            const def = document.getElementById('legend-def');
            if (def) {
                def.textContent = (metric && metric.source) || '';
                // A total means nothing without the size of what it is in.
                if (metric && metric.per_hex_edge_m && cityHexEdgeM > 0) {
                    const area = toAreaLarge(1.5 * Math.sqrt(3) * cityHexEdgeM * cityHexEdgeM);
                    def.textContent += ' Per hexagon of ' + (area < 10 ? fmtNum1(area) : fmtNum(area)) + ' ' + areaLargeUnit() + '.';
                }
                // A city with no street measured has every width from other
                // cities' averages and map tags: say which case applies.
                const w = lastCityMeta && lastCityMeta.widths;
                if (hexMetric === 'mean_width' && w && w.total && !w.measured) {
                    def.textContent += ' No street in this city has been measured yet, so these are other cities\' average widths for each type of road, or map tags.';
                }
                def.hidden = !def.textContent;
            }
            if (!metric) {
                bar.classList.remove('discrete');
                bar.style.background = cssVar('--metric-none');
                labels.classList.remove('discrete');
                labels.style.gridTemplateColumns = '';
                labels.innerHTML = '';
                return;
            }
            const bands = metricBands(metric);
            const colors = metricBandColors(metric.scale);
            /** @param {number} v @param {boolean} withUnit */
            const f = (v, withUnit) => fmtLegend(v, metric.format, withUnit);
            const n = colors.length;
            const stops = colors.map((c, i) => c + ' ' + (i * 100 / n) + '% ' + ((i + 1) * 100 / n) + '%');
            bar.classList.add('discrete');
            bar.style.background = 'linear-gradient(90deg, ' + stops.join(', ') + ')';
            // One label per band, each centered under its color block (a grid
            // with as many columns as bands), naming the band's range: the
            // first is "≤ edge", the last "> edge" (which also names the unit,
            // once for the row), the rest "lo–hi".
            const parts = colors.map((_, i) => {
                if (bands.length === 0) return 'all';
                if (i === 0) return '≤ ' + f(bands[0], false);
                if (i === bands.length) return '> ' + f(bands[bands.length - 1], true);
                return rangeText(f(bands[i - 1], false), f(bands[i], false));
            });
            labels.classList.add('discrete');
            labels.style.gridTemplateColumns = 'repeat(' + n + ', 1fr)';
            labels.innerHTML = parts.map(t => '<span>' + esc(t) + '</span>').join('');
        }

        // updateMetricPoints shows the active metric's points of service
        // (stations) as circles, or removes the layer for a metric without.
        function metricPointColor() {
            return cssVar('--metric-seq-6');
        }
        // pointsMetricKey is the metric whose points of service the map can
        // draw: the active one when it has points, else the first stored
        // metric that does. '' for a city with none.
        function pointsMetricKey() {
            /** @param {string} key */
            const has = (key) => { const m = lookupMetric(key); return !!(m && m.points && m.points.length > 0); };
            if (metricAvailable(hexMetric) && has(hexMetric)) return hexMetric;
            return availableMetricKeys().find(has) || '';
        }
        // showPoints is the reader's choice in Layers; null until they make
        // one, when the points show under the coloring they belong to.
        /** @type {boolean | null} */
        let showPoints = null;
        function pointsShown() {
            const key = pointsMetricKey();
            return !!key && (showPoints != null ? showPoints : key === hexMetric);
        }
        // pointsLabel names the points in Layers.
        /** @param {string} key */
        function pointsLabel(key) {
            const m = lookupMetric(key);
            return key === 'fire_response_s' ? 'Fire stations' : 'Points of service' + (m ? ': ' + m.label : '');
        }
        function updateMetricPoints() {
            const key = pointsShown() ? pointsMetricKey() : '';
            const metric = key ? lookupMetric(key) : null;
            const points = metric && metric.points ? metric.points : [];
            if (map.getLayer('metric-points')) map.removeLayer('metric-points');
            if (map.getSource('metric-points')) map.removeSource('metric-points');
            const box = queryInput('#toggles input[data-points]');
            if (box) box.checked = points.length > 0;
            if (points.length === 0) {
                if (popupPoint !== null) closeHexPopup();
                return;
            }
            map.addSource('metric-points', { type: 'geojson', data: {
                type: 'FeatureCollection',
                features: points.map((pt, i) => ({ type: 'Feature', geometry: { type: 'Point', coordinates: pt.position }, properties: { point: i, name: pt.name || pt.id, source: pt.source } })),
            } });
            map.addLayer({
                id: 'metric-points', type: 'circle', source: 'metric-points',
                paint: { 'circle-radius': ['interpolate', ['linear'], ['zoom'], 10, 7, 13, 10, 16, 14], 'circle-color': metricPointColor(), 'circle-stroke-color': cssVar('--map-point-ring'), 'circle-stroke-width': 2 },
            });
        }

        // pointDetail is one point of service (a fire station): the popup's
        // HTML, a plain-text summary of it, and the hexes it is nearest to,
        // with the residents in them and how long it takes to reach them.
        /** @param {number} idx */
        function pointDetail(idx) {
            const m = lookupMetric(pointsMetricKey());
            const pt = m && m.points ? m.points[idx] : null;
            if (!m || !pt) return { html: '', summary: '', hexes: /** @type {string[]} */ ([]) };
            const refs = m.refs || {};
            const values = m.values || {};
            const hexes = Object.keys(refs).filter(h => refs[h] === idx && Number.isFinite(values[h]));
            const times = hexes.map(h => values[h]).sort((a, b) => a - b);
            const typical = median(times) || 0;
            const people = (lookupMetric('population') || {}).values || {};
            const residents = Math.round(hexes.reduce((s, h) => s + (people[h] || 0), 0));
            const name = String(pt.name || pt.id);
            const from = pt.source === 'osm' ? 'From OpenStreetMap' : 'Added in the city’s settings';
            /** @param {number} v */
            const time = (v) => fmtMetric(v, m.format);
            const reach = times.length > 0
                ? statRow('Nearest station for', fmtNum(hexes.length) + (hexes.length === 1 ? ' hex' : ' hexes')) +
                  (residents > 0 ? statRow('Residents there', fmtNum(residents)) : '') +
                  statRow('Typical ' + esc(m.label.toLowerCase()), time(typical)) +
                  statRow('Quickest to slowest', time(times[0]) + ' – ' + time(times[times.length - 1]))
                : statNote('No hex of this city is nearest to it.');
            return {
                html: '<h3 id="hex-popup-title">' + esc(name) + '</h3><div class="hex-sub">' + esc(pointsLabel(pointsMetricKey()).replace(/s$/, '')) + ' · ' + from + '</div>' +
                    '<div class="hex-group">' + reach + '</div>' +
                    (times.length > 0 ? '<div class="hex-sub">The outlined hexes are the ones it is nearest to.</div>' : ''),
                summary: name + ': nearest station for ' + hexes.length + (hexes.length === 1 ? ' hex' : ' hexes') + (residents > 0 ? ', ' + fmtNum(residents) + ' residents' : '') +
                    (times.length > 0 ? ', typical ' + m.label.toLowerCase() + ' ' + time(typical) : ''),
                hexes: hexes,
            };
        }

        // selectHexMetric switches "Color by": repaints the hex layer from the
        // same blended source, redraws the legend and the points layer, and
        // records the choice in the URL (counterpart of selectCity/selectScope).
        /** @param {string} key @param {{push?: boolean}} [opts] */
        function selectHexMetric(key, opts) {
            closeHexPopup();
            if (cityLoading) {
                // Whether the city has it shows once its data is in:
                // fetchCityData then draws it, or falls back.
                hexMetric = key;
                if (!opts || opts.push !== false) Router.push();
                return;
            }
            hexMetric = (key && metricAvailable(key)) ? key : DEFAULT_METRIC;
            populateMetricSelect();
            const src = /** @type {maplibregl.GeoJSONSource | undefined} */ (map.getSource('hexgrid'));
            if (src) src.setData(buildBlendedHexFC());
            if (map.getLayer('hex-fill')) map.setPaintProperty('hex-fill', 'fill-color', hexFillColor());
            renderLegend();
            updateMetricPoints();
            if (!opts || opts.push !== false) Router.push();
        }
        {
            const metricSel = selectById('hex-metric');
            if (metricSel) metricSel.addEventListener('change', () => selectHexMetric(metricSel.value));
        }

        // The selected region's hexes, outlined on the map over the heatmap
        // while the region card is open, in the theme's strongest text
        // color, which shows on every color of the scales under it.
        // Cleared with the card (its close and Clear selection buttons), and
        // on a city change.
        /** @param {any[]} features */
        function setRegionHighlight(features) { setHighlight('region-highlight', features); }
        function clearRegionHighlight() { clearHighlight('region-highlight'); }
        // The hexes an open station popup counts are outlined the same way
        // ('served-highlight'), until the popup closes.
        const HIGHLIGHTS = ['region-highlight', 'served-highlight'];
        // hexFeatures are the outlines to highlight for hexes by id.
        /** @param {string[]} hexIds */
        function hexFeatures(hexIds) {
            return hexIds.filter(h => hexGeomById[h]).map(h => ({ type: 'Feature', geometry: hexGeomById[h], properties: { hex_id: h } }));
        }
        /** @param {string} id @param {any[]} features */
        function setHighlight(id, features) {
            const data = /** @type {GeoJSON.FeatureCollection} */ ({ type: 'FeatureCollection', features });
            const src = /** @type {maplibregl.GeoJSONSource | undefined} */ (map.getSource(id));
            if (src) { src.setData(data); return; }
            map.addSource(id, { type: 'geojson', data });
            map.addLayer({
                id: id, type: 'line', source: id,
                // Thin while the hexes are small on screen, so the outlines
                // do not cover the colors they enclose.
                paint: { 'line-color': cssVar('--text-strong'), 'line-width': ['interpolate', ['linear'], ['zoom'], 11, 0.6, 13, 1.2, 15, 2.5] },
            });
        }
        /** @param {string} id */
        function clearHighlight(id) {
            if (map.getLayer(id)) map.removeLayer(id);
            if (map.getSource(id)) map.removeSource(id);
        }
        document.addEventListener('pvmt:themechange', () => {
            for (const id of HIGHLIGHTS) if (map.getLayer(id)) map.setPaintProperty(id, 'line-color', cssVar('--text-strong'));
        });

        // --- Drag-to-select region -> aggregate totals ---------------------
        // Lets the user drag a rectangle on the map and see aggregate totals
        // (hex count, area, area-weighted % covered, total est. cost) for the
        // hexes whose centroid falls inside the rectangle. Operates entirely on
        // the currently-visible city's blended hex FC (buildBlendedHexFC, which
        // already respects activeTypes + currentScope); no backend calls.
        (function setupRegionSelect() {
            const btn = buttonById('region-select-btn');
            const band = elementById('region-rubberband');
            if (!btn || !band) return;
            const mapEl = elementById('map');

            /** @type {{x: number, y: number} | null} */
            let startPt = null; // where the drag began, in map-container pixels
            // A press that moves less than this is a click, as MapLibre has it.
            const MIN_DRAG_PX = 4;

            // Centroid of a GeoJSON polygon as the average of its outer-ring
            // vertices (plain JS, no turf). Documented approximation: hexes whose
            // centroid straddles the selection edge may be in/excluded.
            /** @param {GeoJSON.Geometry | null | undefined} geom */
            function polyCentroid(geom) {
                const ring = outerRing(geom);
                if (!ring || ring.length === 0) return null;
                let sx = 0, sy = 0, n = 0;
                for (const v of ring) { sx += v[0]; sy += v[1]; n++; }
                return n ? [sx / n, sy / n] : null;
            }

            // relPoint is where an event is on the map, in its pixels: a
            // mouse's, or a touch's first finger (its last, once lifted).
            /** @param {Event} e */
            function relPoint(e) {
                const r = mapEl.getBoundingClientRect();
                const touch = /** @type {Partial<TouchEvent>} */ (e);
                const p = /** @type {{clientX: number, clientY: number}} */ (
                    (touch.touches && touch.touches[0]) || (touch.changedTouches && touch.changedTouches[0]) || e);
                return { x: p.clientX - r.left, y: p.clientY - r.top };
            }

            /** @param {{x: number, y: number}} a @param {{x: number, y: number}} b */
            function setBand(a, b) {
                const left = Math.min(a.x, b.x), top = Math.min(a.y, b.y);
                band.style.left = left + 'px';
                band.style.top = top + 'px';
                band.style.width = Math.abs(a.x - b.x) + 'px';
                band.style.height = Math.abs(a.y - b.y) + 'px';
                band.hidden = false;
            }

            // cancelDrag drops the box being drawn and leaves selection on.
            function cancelDrag() {
                startPt = null;
                band.hidden = true;
            }

            // Tear down selection mode and restore normal map interaction. Safe
            // to call from any exit path (release, Esc, error). ALWAYS re-enables
            // dragPan so panning works again afterward.
            function stopSelecting() {
                selecting = false;
                cancelDrag();
                btn.setAttribute('aria-pressed', 'false');
                map.dragPan.enable();
                PvmtCommon.setTapDragZoom(map, true);
                mapEl.classList.remove('selecting-region');
                map.getCanvas().style.cursor = '';
            }

            function startSelecting() {
                closeHexPopup(); // it would sit over the region being dragged
                selecting = true;
                btn.setAttribute('aria-pressed', 'true');
                map.dragPan.disable();
                PvmtCommon.setTapDragZoom(map, false);
                mapEl.classList.add('selecting-region');
                map.getCanvas().style.cursor = 'crosshair';
            }

            btn.addEventListener('click', () => {
                if (btn.disabled) return;
                if (selecting) { stopSelecting(); return; }
                startSelecting();
            });

            // A drag starts on the map, whose own events leave its controls
            // alone, and is followed on the window, so it goes on and ends
            // over the panels too. A second finger is a pinch, not a region.
            const start = (/** @type {maplibregl.MapMouseEvent | maplibregl.MapTouchEvent} */ e) => {
                if (!selecting || btn.disabled) return;
                if (/** @type {Partial<MouseEvent>} */ (e.originalEvent).button) return; // the left button draws
                const touch = /** @type {Partial<TouchEvent>} */ (e.originalEvent);
                if (touch.touches && touch.touches.length > 1) { cancelDrag(); return; }
                startPt = relPoint(e.originalEvent);
                setBand(startPt, startPt);
            };
            const move = (/** @type {Event} */ e) => {
                if (selecting && startPt) setBand(startPt, relPoint(e));
            };
            const end = (/** @type {Event} */ e) => {
                if (!selecting || !startPt || /** @type {Partial<MouseEvent>} */ (e).button) return;
                const a = startPt, b = relPoint(e);
                // A click or a tap draws no box: wait for the drag.
                if (Math.hypot(b.x - a.x, b.y - a.y) < MIN_DRAG_PX) { cancelDrag(); return; }
                try {
                    const p1 = map.unproject([a.x, a.y]), p2 = map.unproject([b.x, b.y]);
                    const bbox = [Math.min(p1.lng, p2.lng), Math.min(p1.lat, p2.lat), Math.max(p1.lng, p2.lng), Math.max(p1.lat, p2.lat)];
                    // The box is kept, so a toggle re-aggregates the same region.
                    openDetail(() => renderRegionDetail(bbox));
                } catch (err) {
                    // unproject (or anything else) failed — still restore the map.
                    console.error('region select failed', err);
                } finally {
                    stopSelecting();
                }
            };
            map.on('mousedown', start);
            map.on('touchstart', start);
            window.addEventListener('mousemove', move);
            window.addEventListener('touchmove', move);
            window.addEventListener('mouseup', end);
            window.addEventListener('touchend', end);
            window.addEventListener('touchcancel', cancelDrag);

            // Esc cancels mid-drag (or while armed) without aggregating.
            document.addEventListener('keydown', (e) => {
                if (e.key === 'Escape' && selecting) stopSelecting();
            });

            // regionHexes are the ids of the city's hexes whose center is in
            // the box, paved or not: everything a region shows is over these.
            /** @param {number[]} bbox */
            function regionHexes(bbox) {
                return new Set(Object.keys(hexGeomById).filter(hid => {
                    const c = polyCentroid(hexGeomById[hid]);
                    return !!c && c[0] >= bbox[0] && c[0] <= bbox[2] && c[1] >= bbox[1] && c[1] <= bbox[3];
                }));
            }

            // regionFigureCards are the city panel's cards over the region:
            // the resources' rows (types), and for each stored metric with a
            // figure there, the total, the share within its threshold (a hex
            // no facility reaches counts against it, as for the city), and for
            // a time, a width or a density the median hex. Then the
            // per-resident and per-home card, each ratio as the region's
            // Σ numerator / Σ denominator.
            /** @param {Set<string>} hexes @param {(prop: PvmtDeriveProp) => number} total @param {string[]} types */
            function regionFigureCards(hexes, total, types) {
                const metas = (lastCityMeta && lastCityMeta.metrics) || {};
                /** @type {{key: string, rows: string}[]} */
                const metrics = [];
                for (const key of byMetricOrder(Object.keys(hexMetrics), k => hexMetrics[k])) {
                    const m = hexMetrics[key];
                    // Read loosely: threshold_s is absent for most metrics.
                    /** @type {any} */
                    const s = metas[key] || {};
                    const values = m.values || {};
                    const vals = [...hexes].filter(hid => Object.hasOwn(values, hid)).map(hid => values[hid]);
                    const unreachable = (m.unreachable || []).filter(hid => hexes.has(hid)).length;
                    if (vals.length + unreachable === 0) continue;
                    const sum = vals.reduce((a, b) => a + b, 0);
                    const within = s.threshold_s > 0 ? vals.filter(v => v <= s.threshold_s).length / (vals.length + unreachable) : null;
                    metrics.push({ key, rows:
                        metricTotalRows(m.label, m.format, { total: s.total != null ? sum : null, threshold: s.threshold_s, within: within }) +
                        (vals.length > 0 ? medianHexRow(m, median(vals) || 0) : '') + unreachableRow(unreachable) });
                }
                return figureCards(types, metrics) + ratioCardHTML(hid => hexes.has(hid), total, ' (region)');
            }

            // renderRegionDetail totals the hexes in the box, outlines them on
            // the map, and renders the region into #stats with the city
            // panel's cards: a summary (hex count, land and paved area, the
            // share paved — over all the region's land, paved hexes' or not —
            // and est. year-1 cost), then regionFigureCards.
            // An empty selection shows zeros, not an error.
            /** @param {number[]} bbox */
            function renderRegionDetail(bbox) {
                const hexes = regionHexes(bbox);
                let land = 0;
                const sum = { area: 0, year1_need: 0, spaces: 0 };
                /** @type {Record<string, {area: number, cost: number, spaces: number}>} */
                const byType = {};
                let hasCost = false;
                for (const hid of hexes) {
                    const fig = hexFigures(hid);
                    land += fig.land;
                    sum.area += fig.total.area;
                    sum.year1_need += fig.total.cost;
                    sum.spaces += fig.total.spaces;
                    if (fig.total.hasCost) hasCost = true;
                    for (const t of fig.types) {
                        const acc = byType[t.type] || (byType[t.type] = { area: 0, cost: 0, spaces: 0 });
                        acc.area += t.area;
                        acc.cost += t.cost;
                        acc.spaces += t.spaces;
                    }
                }
                setRegionHighlight(hexFeatures([...hexes]));
                // In the city panel's order.
                const order = ((lastCityMeta && lastCityMeta.stats) || []).map((/** @type {PvmtStat} */ s) => s.resource_type);
                const types = Object.keys(byType).sort((a, b) => order.indexOf(a) - order.indexOf(b)).map(t => {
                    const b = byType[t];
                    return typeRows(t, b.area, b.spaces, hasCost ? statRow(esc(capitalize(t) + ' ' + metricLabel('year1_need').toLowerCase()), fmtMoney(b.cost)) : '');
                });

                const statsEl = document.getElementById('stats');
                if (!statsEl) return;
                statsEl.innerHTML =
                    '<div class="region-detail">' +
                    '<div class="stat-card summary-card">' +
                    '<h3>Selected region<button class="close-btn" id="close-region" type="button" aria-label="Close region selection">&times;</button></h3>' +
                    statRow('Hexes selected', fmtNum(hexes.size), '', 'hexes') +
                    statRow('Land area (' + areaLargeUnit() + ')', fmtNum1(toAreaLarge(land)), '', 'land') +
                    statRow('Maintained area (' + areaLargeUnit() + ')', fmtNum1(toAreaLarge(sum.area)), '', 'maintained') +
                    statRow('Maintained share (of land)', pct1(land > 0 ? sum.area / land : 0), '', 'share') +
                    (hasCost ? statRow(metricLabel('year1_need'), fmtMoney(sum.year1_need), '', 'need') : '') +
                    '<button type="button" class="region-clear" id="clear-region">Clear selection</button>' +
                    '</div>' +
                    regionFigureCards(hexes, prop => sum[/** @type {keyof typeof sum} */ (prop)] || 0, types) +
                    '</div>';
            }
        })();

        // Show/hide for the floating stats panel. Collapsed, it is a tab with
        // the city name and the toggle. The choice is the viewer's, kept in
        // localStorage across visits; with none stored the panel starts open
        // on a wide screen and shut on a phone, and the toggle still works.
        const PANEL_COLLAPSED_KEY = 'pvmtPanelCollapsed';
        (function setupPanelToggle() {
            const panel = elementById('panel');
            const body = elementById('panel-body');
            const btn = buttonById('panel-toggle');
            if (!panel || !body || !btn) return;
            /** @param {boolean} collapsed */
            function setCollapsed(collapsed) {
                panel.classList.toggle('collapsed', collapsed);
                body.hidden = collapsed;
                btn.setAttribute('aria-expanded', String(!collapsed));
                btn.title = collapsed ? 'Show details' : 'Hide details';
            }
            // With no choice stored, a phone starts with the panel shut: open,
            // it covers the lower half of the map.
            const stored = storageGet(PANEL_COLLAPSED_KEY);
            setCollapsed(stored === '1' || (stored == null && !!window.matchMedia && window.matchMedia('(max-width: 640px)').matches));
            btn.addEventListener('click', () => {
                const collapsed = btn.getAttribute('aria-expanded') === 'true';
                setCollapsed(collapsed);
                storageSet(PANEL_COLLAPSED_KEY, collapsed ? '1' : '0');
            });
        })();

        // Start the city's data once the style is in: adding sources and
        // layers needs nothing more. Not on 'load', which also waits for every
        // basemap tile and fires only from inside a render. A tile that fails
        // with anything but a 404 (a blocked or rate-limited tile server, no
        // network) is marked errored without asking for another frame, so
        // when the last tiles fail the map is loaded() with no render left to
        // say so and 'load' never fires, which would leave the dashboard
        // blank. 'load' stays as a fallback; the flag keeps
        // the two from loading the city twice.
        let mapDataStarted = false;
        function startMapData() {
            if (mapDataStarted) return;
            mapDataStarted = true;
            loadCityData();
        }
        map.once('style.load', startMapData);
        map.once('load', startMapData);

        // setCityHeading names the shown city in the panel heading and the
        // browser tab, so tabs, bookmarks, history and link previews follow
        // the selected city rather than the first one in the config.
        /** @param {string} name */
        function setCityHeading(name) {
            if (!name) return;
            queryEl('#panel h2').textContent = name;
            document.title = 'Solvent Streets \u2014 ' + name;
        }

        // reloadCity loads every file of the city and snapshot in view again,
        // after either changed.
        function reloadCity() {
            loadCityData();
            loadFinancials();
            reloadMaterialsIfActive();
        }

        // City switcher
        /** @param {string} slug @param {{push?: boolean}} [opts] */
        function selectCity(slug, opts) {
            const sel = selectById('city-select');
            if (!sel) return;
            // A city the filters leave out has no option yet, and the one
            // that was in view keeps its own only while it is.
            if (sel.querySelector('optgroup[data-in-view]') || !Array.from(sel.options).some(o => o.value === slug)) {
                PvmtSelectors.rebuildCitySelect(sel, CITIES, TAG_DIMS, selectedTags, slug);
            }
            if (sel.value !== slug) sel.value = slug;
            const city = cityBySlug(slug);
            if (!city) return;
            DATA_PREFIX = cityPrefix(slug);
            // A budget belongs to one city: drop it before Router.push below
            // writes the URL, so the new city's entry doesn't carry it.
            resetBudget(null);
            // So do the model settings: the new city starts from its own seed.
            pendingModel = parseModel({});
            setStrategy(DEFAULT_STRATEGY);
            // bbox is [west, south, east, north], fitBounds' own order.
            if (city.bbox) frameMap([[city.bbox[0], city.bbox[1]], [city.bbox[2], city.bbox[3]]]);
            setCityHeading(city.name);
            renderCityPills();
            // Each city has its own snapshot list. Reset the picker on city
            // change so a snapshot the new city lacks is never requested.
            const snapEl = selectById('snapshot-picker');
            if (snapEl) snapEl.value = '';
            loadSnapshots(slug);
            reloadCity();
            // With no columns picked Compare follows the city in view.
            if (activeTab() === 'compare-tab') loadCompareData();
            if (!opts || opts.push !== false) Router.push();
        }
        const citySelect = selectById('city-select');
        if (citySelect) {
            citySelect.addEventListener('change', () => selectCity(citySelect.value));
        }

        // Snapshot picker (live server only). loadSnapshots fetches the list
        // for the current city and populates options; selectSnapshot is the
        // counterpart of selectCity / selectTab / selectScope.
        //
        // The default option ("") is what the server pinned: the newest
        // snapshot, or for a city with none its latest compute. "latest"
        // (?snapshot=latest) is the latest compute, snapshotted or not.
        const LATEST_COMPUTE_LABEL = 'Latest compute (not snapshotted)';
        // Bumped per call, so a list arriving for a city already left is
        // dropped instead of replacing the new city's.
        let snapshotListGen = 0;
        /** @param {string} slug @param {string|null} [want] snapshot to select once the list lands */
        async function loadSnapshots(slug, want) {
            const sel = selectById('snapshot-picker');
            if (!sel) return; // static export
            const gen = ++snapshotListGen;
            const url = PvmtCommon.siteURL(slug ? 'api/cities/' + slug + '/snapshots' : 'api/snapshots');
            /** @type {PvmtSnapshotInfo[] | null} */
            const list = await loadJSON(url);
            if (gen !== snapshotListGen) return;
            // Without an explicit want, the URL names the snapshot: a
            // back/forward entry's, since popstate's selectCity passes none.
            if (want == null) want = Router.read().snapshot;
            if (!list || list.length === 0) {
                sel.innerHTML = '<option value="">' + LATEST_COMPUTE_LABEL + '</option>';
                return;
            }
            /** @param {string} ts */
            const fmt = (ts) => {
                try { return new Date(ts).toISOString().slice(0, 16).replace('T', ' '); }
                catch (e) { return ts; }
            };
            // Snapshots are named (`pvmt snapshots create <name>`); names are
            // [A-Za-z0-9._-] only, so they need no escaping in URLs.
            // The default option is the snapshot the server pinned (`served`):
            // the newest, unless `pvmt serve --snapshot` named another.
            const served = list.find(s => s.served) || list[0];
            const label = served === list[0] ? 'Newest' : 'Served';
            sel.innerHTML = '<option value="">' + label + ' (' + esc(served.name) + ', ' + esc(fmt(served.created_at).slice(0, 10)) + ')</option>' +
                '<option value="latest">' + LATEST_COMPUTE_LABEL + '</option>' +
                list.map(s => '<option value="' + esc(s.name) + '" title="' + esc((s.config_hash || '').slice(0, 12)) + '">' + esc(s.name) + ' ' + esc(fmt(s.created_at)) + '</option>').join('');
            if (want && (String(want) === 'latest' || list.some(s => s.name === String(want)))) {
                const prev = sel.value;
                sel.value = String(want);
                // Boot's initial loadCityData/loadFinancials ran with the picker
                // empty, so reload once for the deep-linked snapshot and put it
                // back in the URL the boot's replace wrote without it.
                if (sel.value !== prev) {
                    reloadCity();
                    Router.replace();
                }
            }
        }

        /** @param {string | null | undefined} id @param {{push?: boolean}} [opts] */
        function selectSnapshot(id, opts) {
            const sel = selectById('snapshot-picker');
            if (!sel) return;
            const target = id == null ? '' : String(id);
            if (sel.value !== target) sel.value = target;
            reloadCity();
            if (!opts || opts.push !== false) Router.push();
        }
        const snapshotPicker = selectById('snapshot-picker');
        if (snapshotPicker) {
            snapshotPicker.addEventListener('change', () => selectSnapshot(snapshotPicker.value));
        }

        // Financials

        // Shared forecast helpers, used by the Financials, Materials, and
        // interactive-forecast views.
        //
        // Cost tiers. The city's schedule is FORECAST_SEED.cost_tiers
        // ({min_pci, max_pci, cost_per_sqm, label}; the defaults are
        // preventive / rehab / reconstruction, and a config can set its own
        // bands and labels). Everything the page derives from a tier goes
        // through the helpers below: which tier a PCI falls in, a tier's
        // color, the chart legend, and the cohort table's PCI badge.
        //
        // rankedCostTiers is the schedule from the best condition (highest
        // PCI, cheapest work) to the worst.
        function rankedCostTiers() {
            const tiers = (FORECAST_SEED && FORECAST_SEED.cost_tiers) || [];
            return tiers.slice().sort((a, b) => b.min_pci - a.min_pci);
        }
        // tierForPCI is the tier whose band [min_pci, max_pci) holds pci. A
        // schedule may leave gaps, so a PCI in none takes the nearest band (as
        // Go's TieredCostProjector.TierForPCI does). null with no schedule.
        /** @param {number} pci @returns {PvmtCostTier | null} */
        function tierForPCI(pci) {
            let best = null, bestDist = Infinity;
            for (const t of rankedCostTiers()) {
                if (pci >= t.min_pci && pci < t.max_pci) return t;
                const d = pci < t.min_pci ? t.min_pci - pci : pci - t.max_pci;
                if (d < bestDist) { bestDist = d; best = t; }
            }
            return best;
        }
        // Tier colors run good (best) to poor (worst) by rank, through fair:
        // three tiers get exactly the three stops. They are the theme's
        // good-to-bad colors, the same in both themes.
        const TIER_STOPS = ['--good', '--fair', '--poor'];
        /** @param {number} rank @param {number} count */
        function tierRampColor(rank, count) {
            const ramp = TIER_STOPS.map(v => [1, 3, 5].map(k => parseInt(cssVar(v).slice(k, k + 2), 16)));
            const pos = count > 1 ? rank / (count - 1) * (ramp.length - 1) : 0;
            const i = Math.min(Math.floor(pos), ramp.length - 2), f = pos - i;
            return '#' + ramp[i].map((c, k) =>
                Math.round(c + (ramp[i + 1][k] - c) * f).toString(16).padStart(2, '0')).join('');
        }
        // tierColor is the color of the tier with this label. Material tiers
        // carry the default labels whatever the city's cost schedule, so a
        // label the schedule lacks takes its default color; any other is gray.
        const DEFAULT_TIER_LABELS = ['preventive', 'rehab', 'reconstruction'];
        /** @param {string | undefined} label */
        function tierColor(label) {
            const tiers = rankedCostTiers();
            const rank = tiers.findIndex(t => t.label === label);
            if (rank >= 0) return tierRampColor(rank, tiers.length);
            const dflt = DEFAULT_TIER_LABELS.indexOf(/** @type {string} */ (label));
            return dflt >= 0 ? tierRampColor(dflt, DEFAULT_TIER_LABELS.length) : cssVar('--status-unknown');
        }
        // Chart.js legend items for the Financials tier-colored bar charts:
        // the city's cost tiers, best first.
        // A legend built with generateLabels draws its text in the item's
        // fontColor, and Chart.js leaves an item without one black, so the
        // tier legends set it to the theme's chart text color. It is read
        // on every draw, so a theme switch recolors the legend too.
        /** @param {string | undefined} label @param {string} color */
        function tierLegendItem(label, color) {
            const name = String(label || '');
            // The theme sets Chart.defaults.color to a plain color string.
            return { text: capitalize(name), fillStyle: color, strokeStyle: color, fontColor: /** @type {string} */ (Chart.defaults.color) };
        }
        function tierLegendLabels() {
            return rankedCostTiers().map(t => tierLegendItem(t.label, tierColor(t.label)));
        }
        // needTierBars is the tier chart's stack, worst tier at the bottom:
        // each year's need, split by the condition of the streets it is for.
        /** @param {PvmtScenarioYear[]} years */
        function needTierBars(years) {
            return rankedCostTiers().reverse().map(t => ({
                label: capitalize(String(t.label || '')),
                data: years.map(y => {
                    const part = (y.need_by_tier || []).find(b => b.tier === t.label);
                    return part ? part.need : 0;
                }),
                backgroundColor: tierColor(t.label)
            }));
        }
        // Material tiers are banded on their own, not by the city's cost
        // tiers (forecast.MaterialTier), so the Materials view colors and
        // lists them by their own rank, best condition first.
        // rankedMaterialTiers is seed.material_tiers in that order.
        /** @param {any} seed @returns {{label: string, min_pci: number}[]} */
        function rankedMaterialTiers(seed) {
            const tiers = (seed && seed.material_tiers) || [];
            return tiers.slice().sort((/** @type {any} */ a, /** @type {any} */ b) => b.min_pci - a.min_pci);
        }
        /** @param {string} label @param {{label: string}[]} ranked */
        function materialTierColor(label, ranked) {
            const rank = ranked.findIndex(t => t.label === label);
            return rank >= 0 ? tierRampColor(rank, ranked.length) : cssVar('--status-unknown');
        }
        /** @param {{label: string}[]} ranked */
        function materialTierLegendLabels(ranked) {
            return ranked.map(t => tierLegendItem(t.label, materialTierColor(t.label, ranked)));
        }
        // pciTooltipLabel is a PCI chart's tooltip line, at the shown PCI.
        /** @param {any} ctx */
        function pciTooltipLabel(ctx) {
            return ctx.dataset.label + ': ' + shownPCI(ctx.parsed.y);
        }
        // pciBadgeClass is the cohort table's condition badge for a PCI: good
        // in the best tier, poor in the worst, fair in between.
        /** @param {number} pci */
        function pciBadgeClass(pci) {
            const tiers = rankedCostTiers();
            const rank = tiers.indexOf(/** @type {PvmtCostTier} */ (tierForPCI(pci)));
            if (rank <= 0) return 'pci-good';
            return rank === tiers.length - 1 ? 'pci-poor' : 'pci-fair';
        }
        // The forecast horizon. A config has one (forecast.horizon_years), exported as
        // horizon_years on every city's seed. Every "N-Year" label and every
        // figure "at the horizon" on Financials, Compare and Aggregate goes
        // through the helpers below, so a label and the figure under it name
        // the same year.
        //
        // FORECAST_DEFAULTS are the Go-owned forecast settings (the page seed's,
        // else the config defaults), for a value a city's seed omits.
        // DEFAULT_HORIZON_YEARS labels a page that has no forecast to read a
        // horizon from.
        const FORECAST_DEFAULTS = PVMT_CONFIG.forecast_defaults;
        const DEFAULT_HORIZON_YEARS = FORECAST_DEFAULTS.horizon_years;
        // forecastHorizon is one city's horizon in years: the seed's
        // horizon_years, else the length of its series, else 0.
        /** @param {PvmtForecastSeed | null | undefined} seed @param {PvmtScenarioYear[] | null | undefined} years */
        function forecastHorizon(seed, years) {
            const h = seed ? Number(seed.horizon_years) : 0;
            if (h > 0) return h;
            return years ? years.length : 0;
        }
        // yearAtHorizon is the entry of a per-year series for year `horizon`
        // (years[0] is year 1). A series that stops short of the horizon gives
        // its last year; an empty one gives null.
        /** @param {PvmtScenarioYear[] | null | undefined} years @param {number} horizon */
        function yearAtHorizon(years, horizon) {
            if (!years || years.length === 0 || horizon <= 0) return null;
            return years[Math.min(horizon, years.length) - 1];
        }
        // applyRegionHorizon settles the horizon for a set of cities shown
        // together (Compare, Aggregate) and stores each city's figures at it.
        // The horizon is the config's, which every city's seed carries; if
        // the cities disagree (a seed without horizon_years falls back to its
        // series length) the longest wins. A city whose series stops short
        // shows its last year, and m.shortSeriesYears is that year so the page
        // can flag it (shortSeriesNote). Returns 0 when no city has a forecast.
        /** @param {CityMetrics[]} allMetrics */
        function applyRegionHorizon(allMetrics) {
            let horizon = 0;
            allMetrics.forEach((m) => {
                if (m.hasForecasts && m.horizon > horizon) horizon = m.horizon;
            });
            allMetrics.forEach((m) => {
                const at = m.hasForecasts ? yearAtHorizon(m.baselineYears, horizon) : null;
                m.horizonNeed = at ? (at.annual_need || 0) : 0;
                m.horizonBacklog = at ? (at.deferred_backlog || 0) : 0;
                // The backlog is over the area of the year it belongs to (the
                // network grown to that year), else the scope's maintained area.
                m.horizonAreaLarge = at && at.area > 0 ? toAreaLarge(at.area) : m.scopeAreaLarge;
                m.horizonBacklogPerAreaUnit = m.horizonAreaLarge > 0 ? m.horizonBacklog / m.horizonAreaLarge : 0;
                m.shortSeriesYears = (at && m.baselineYears.length < horizon) ? m.baselineYears.length : 0;
            });
            return horizon;
        }
        // shortSeriesNote is the inline flag for a city whose figure at the
        // horizon is its last forecast year instead (HTML; '' for most cities).
        // The two area figures the site shows, named the same everywhere:
        // the paved area counts the ground once
        // where a sidewalk or lot meets a road; the maintained area sums the
        // resources the forecast prices, so a sidewalk beside a road counts in
        // both.
        const PAVED_AREA_TIP = 'Paved area: the ground covered by pavement, in the scope in view, with overlaps between roads, sidewalks and lots counted once.';
        const MAINTAINED_AREA_TIP = 'Maintained area: roads + parking + sidewalks summed as the forecast prices them, so a sidewalk beside a road counts in both. Larger than the paved area.';
        const PER_AREA_TIP = 'Divides by the maintained area the forecast prices that year, in the current scope (city-maintained or all owners), shown beside each city. The network grows over the forecast, so a later year divides by a larger area.';

        // scopeName names the current scope for an area label.
        function scopeName() {
            return currentScope === 'city' ? 'city-maintained' : 'all owners';
        }

        // perAreaNote shows a per-area row's denominator: area, else the
        // scope's maintained area.
        // year, when given, names the forecast year the area is of: each
        // per-area figure divides by the network it prices, which grows, so
        // one city's year-1 and year-30 rows name different areas.
        /** @param {any} m @param {number} [area] @param {string} [year] */
        function perAreaNote(m, area, year) {
            const a = area === undefined ? m.scopeAreaLarge : area;
            if (!(a > 0)) return '';
            const of = year && a !== m.scopeAreaLarge ? ' in ' + year : '';
            return ' <span class="fig-note" title="' + PER_AREA_TIP + '">(÷ ' + fmtNum(a) + ' ' + areaLargeUnit() + of + ')</span>';
        }

        /** @param {CityMetrics} m */
        function shortSeriesNote(m) {
            if (!m.shortSeriesYears) return '';
            return ' <span class="fig-note" title="This city’s forecast ends at year ' + m.shortSeriesYears +
                '; its last year is shown.">(through year ' + m.shortSeriesYears + ')</span>';
        }

        // findBaseline is the no-intervention scenario of a scope's set: the
        // entry whose strategy is 'do_nothing' or whose name is 'baseline'.
        // compare.json keeps only that scenario per scope,
        // stripped to its years, so a set whose entries carry no scenario
        // metadata is its first entry. null when the set has no baseline.
        /** @param {any} s */
        function isBaselineScenario(s) {
            return !!s.scenario && (s.scenario.strategy === 'do_nothing' || s.scenario.name === 'baseline');
        }
        /**
         * @template {{scenario?: object}} T
         * @param {T[] | null | undefined} scenarios
         * @returns {T | null}
         */
        function findBaseline(scenarios) {
            if (!scenarios || scenarios.length === 0) return null;
            const marked = scenarios.find(isBaselineScenario);
            if (marked) return marked;
            return scenarios.some(s => s.scenario) ? null : scenarios[0];
        }

        // describedScenarios is the entries of a scope's set the charts plot one
        // line each for: those carrying their scenario's name and label, in the
        // set's own order. Go defines the set
        // (forecast.ReferenceScenarios); compare.json's stripped entries carry
        // no scenario and are never charted.
        /** @param {PvmtScenarioResult[]} scenarios */
        function describedScenarios(scenarios) {
            return scenarios.filter(s => s.scenario);
        }
        // boundScenarios is the two bounds of a described set that the
        // Financials and Materials charts draw: the do-nothing baseline and
        // full funding. The partial funding levels in the set (25%, 50%)
        // only crowd the charts.
        /** @param {PvmtScenarioResult[]} scenarios */
        function boundScenarios(scenarios) {
            const baseline = findBaseline(scenarios);
            return describedScenarios(scenarios).filter(s => s === baseline || !!s.scenario.full_funding);
        }
        // scenarioColor is a charted scenario's line color, by what the
        // scenario is: the do-nothing baseline a neutral reference, the
        // funded bound the first of the scenario colors.
        /** @param {any} s @param {string} [alpha] */
        function scenarioColor(s, alpha) {
            return themed(isBaselineScenario(s) ? '--scenario-baseline' : '--scenario-full', alpha);
        }
        // scenarios.json / city.scenarios is scope-keyed ({city, all, summary}).
        // effectiveScope resolves a preferred scope to one actually present;
        // scenariosForScope selects the list for a scope with the city→all
        // fallback every caller uses.
        /** @param {PvmtScenarios} byScope @param {string} preferred */
        function effectiveScope(byScope, preferred) {
            if (preferred === 'city' && !byScope.city && byScope.all) return 'all';
            if (preferred === 'all' && !byScope.all && byScope.city) return 'city';
            return preferred;
        }
        /** @param {PvmtScenarios} byScope @param {string} scope */
        function scenariosForScope(byScope, scope) {
            return byScope[scope] || byScope.city || byScope.all;
        }

        // Vertical crosshair plugin: hover line + click-to-pin
        const verticalCrosshairPlugin = {
            id: 'verticalCrosshair',
            /** @param {Chart} chart */
            afterInit(chart) {
                chart.$crosshair = { x: null, pinnedX: null, pinnedIndex: null };
            },
            // The plugin listens for pointer events only, which carry x and y.
            /** @param {Chart} chart @param {{event: {type: string, x: number, y: number}, changed?: boolean}} args */
            afterEvent(chart, args) {
                if (/** @type {import('chart.js').ChartOptions} */ (chart.config.options).plugins?.verticalCrosshair === false) return;
                const evt = args.event;
                const area = chart.chartArea;
                if (!area) return;
                const inArea = evt.x >= area.left && evt.x <= area.right &&
                               evt.y >= area.top && evt.y <= area.bottom;
                if (evt.type === 'mousemove') {
                    chart.$crosshair.x = inArea ? evt.x : null;
                    chart.canvas.style.cursor = inArea ? 'crosshair' : 'default';
                    args.changed = true;
                }
                if (evt.type === 'mouseout') {
                    chart.$crosshair.x = null;
                    chart.canvas.style.cursor = 'default';
                    args.changed = true;
                }
                if (evt.type === 'click' && inArea) {
                    const xScale = chart.scales.x;
                    const idx = xScale.getValueForPixel(evt.x);
                    const snapped = xScale.getPixelForValue(/** @type {number} */ (idx));
                    if (chart.$crosshair.pinnedIndex === idx) {
                        chart.$crosshair.pinnedX = null;
                        chart.$crosshair.pinnedIndex = null;
                    } else {
                        chart.$crosshair.pinnedX = snapped;
                        chart.$crosshair.pinnedIndex = idx;
                    }
                    args.changed = true;
                }
            },
            /** @param {Chart} chart */
            afterDraw(chart) {
                const cs = chart.$crosshair;
                if (!cs) return;
                if (/** @type {import('chart.js').ChartOptions} */ (chart.config.options).plugins?.verticalCrosshair === false) return;
                const area = chart.chartArea;
                const ctx = chart.ctx;
                if (cs.pinnedX !== null) {
                    ctx.save();
                    ctx.beginPath();
                    ctx.moveTo(cs.pinnedX, area.top);
                    ctx.lineTo(cs.pinnedX, area.bottom);
                    ctx.lineWidth = 1.5;
                    ctx.strokeStyle = cssVar('--text-muted');
                    ctx.setLineDash([]);
                    ctx.stroke();
                    ctx.restore();
                }
                if (cs.x !== null && (cs.pinnedX === null || Math.abs(cs.x - cs.pinnedX) > 3)) {
                    ctx.save();
                    ctx.beginPath();
                    ctx.moveTo(cs.x, area.top);
                    ctx.lineTo(cs.x, area.bottom);
                    ctx.lineWidth = 1;
                    ctx.strokeStyle = cssVar('--text-muted');
                    ctx.setLineDash([4, 4]);
                    ctx.stroke();
                    ctx.restore();
                }
            }
        };
        Chart.register(verticalCrosshairPlugin);

        // On a phone a 2:1 chart is about 170px tall, and its legend and
        // rotated labels leave the plot a sliver: the charts that keep an
        // aspect ratio keep a taller one there.
        if (window.matchMedia && window.matchMedia('(max-width: 640px)').matches) {
            Chart.defaults.aspectRatio = 1.1;
        }

        function applyChartTheme() {
            Chart.defaults.color = cssVar('--text-muted');
            Chart.defaults.borderColor = cssVar('--border');
        }
        applyChartTheme();

        // retheme gives a drawn chart's axes the current theme's gridline and
        // text colors. Chart.js copies the scale defaults into a chart's own
        // scale options when it first builds it, so the new Chart.defaults
        // alone leave the axes in the old theme's colors.
        /** @param {Chart} chart */
        function retheme(chart) {
            const grid = cssVar('--border');
            const text = cssVar('--text-muted');
            const scales = /** @type {Record<string, any>} */ ((chart.config.options || {}).scales || {});
            for (const scale of Object.values(scales)) {
                if (!scale) continue;
                scale.grid = Object.assign(scale.grid || {}, { color: grid });
                scale.border = Object.assign(scale.border || {}, { color: grid });
                scale.ticks = Object.assign(scale.ticks || {}, { color: text });
                scale.title = Object.assign(scale.title || {}, { color: text });
            }
        }

        document.addEventListener('pvmt:themechange', () => {
            applyChartTheme();
            // Fires only on a toggle, after every chart list is declared.
            [...currentCharts, ...compareCharts, ...aggregateCharts, ...materialsCharts]
                .forEach(c => { retheme(c); c.update('none'); });
        });

        /** @type {PvmtScenarios | null} */
        let scenarioData = null;
        // True once THIS city's forecast_seed.json has landed and been applied to
        // FORECAST_SEED and the interactive controls. Reset by loadFinancials'
        // teardown, so it always describes the city currently on screen.
        let forecastSeedReady = false;
        /** @type {Chart[]} */
        const currentCharts = [];

        // The Financials charts are drawn without the entry animation. The
        // interactive lines (today's budget, the what-if) are added right after each chart is
        // built and pushed with update('none'), which would leave the other
        // series frozen partway through their first animation (Cumulative
        // Spending lines starting below $0 and ending ~20% low, with the data
        // correct). With nothing animating, every element sits at
        // its final position from the first frame.
        const FINANCIAL_CHART_ANIMATION = false;

        // LINE_BASE is what every forecast line shares: a smoothed stroke with
        // no fill and no point markers.
        const LINE_BASE = { backgroundColor: 'transparent', tension: 0.3, pointRadius: 0 };

        // moneyAxis is a chart axis in dollars, titled title.
        /** @param {string} title */
        function moneyAxis(title) {
            return { title: { display: true, text: title }, ticks: { callback: (/** @type {any} */ v) => fmtMoney(Number(v)) } };
        }

        // destroyCharts destroys every chart in charts and empties it.
        /** @param {Chart[]} charts */
        function destroyCharts(charts) {
            charts.forEach(c => c.destroy());
            charts.length = 0;
        }

        // yearlyLines draws dollars by forecast year on the canvas canvasId,
        // each line in its theme token's color. A lone line is filled to the
        // axis, since there is nothing behind it to hide.
        /**
         * @param {string} canvasId @param {string[]} yearLabels @param {string} axis
         * @param {{label: string, data: (number | null)[], token: string}[]} lines
         * @param {boolean} [named] name each line, at its end where there is room, else in a legend
         * @returns {Chart}
         */
        function yearlyLines(canvasId, yearLabels, axis, lines, named) {
            const lone = lines.length === 1;
            const ends = !!named && canvasById(canvasId).clientWidth >= LINE_NAMES_MIN_PX;
            return drawChart(canvasById(canvasId), {
                type: 'line',
                data: { labels: yearLabels, datasets: lines.map(l => ({ label: l.label, data: l.data, borderColor: themed(l.token), backgroundColor: themed(l.token, lone ? '22' : undefined), fill: lone, tension: 0.3, borderWidth: 2.5, ...(named ? { pointRadius: 0, pointHoverRadius: 4 } : {}) })) },
                options: {
                    responsive: true,
                    scales: { y: { ...moneyAxis(axis), beginAtZero: true } },
                    layout: { padding: { right: ends ? LINE_NAMES_PX : 0 } },
                    plugins: { verticalCrosshair: false, legend: { display: !!named && !ends, position: 'bottom' }, tooltip: { callbacks: { label: (c) => (lone && !named ? '' : c.dataset.label + ': ') + fmtMoney(Number(c.raw)) } } },
                    interaction: { mode: 'index', intersect: false }
                },
                plugins: ends ? [lineNamesPlugin] : [],
            });
        }

        // lineNamesPlugin writes each line's name past its last point, beside
        // a dash of its color, moved down where two would overlap. It takes
        // LINE_NAMES_PX of the chart, so one under LINE_NAMES_MIN_PX wide has
        // a legend instead.
        const LINE_NAMES_PX = 190;
        const LINE_NAMES_MIN_PX = 640;
        /** @type {import('chart.js').Plugin} */
        const lineNamesPlugin = {
            id: 'lineNames',
            afterDatasetsDraw(chart) {
                const ends = chart.data.datasets.map((ds, i) => {
                    const pts = chart.getDatasetMeta(i).data.filter((_, j) => ds.data[j] != null);
                    const last = pts[pts.length - 1];
                    return { name: ds.label || '', at: last ? last.y : NaN, i: i };
                }).filter(e => !Number.isNaN(e.at)).sort((a, b) => a.at - b.at);
                const step = 16, ctx = chart.ctx, x = chart.chartArea.right + 8;
                // Down from the first, then up from the axis if they ran past it.
                ends.forEach((e, k) => { if (k > 0) e.at = Math.max(e.at, ends[k - 1].at + step); });
                for (let k = ends.length - 1, floor = chart.chartArea.bottom; k >= 0; k--, floor -= step) ends[k].at = Math.min(ends[k].at, floor);
                ctx.save();
                ctx.font = '12px system-ui, sans-serif';
                ctx.textBaseline = 'middle';
                for (const e of ends) {
                    ctx.fillStyle = String(chart.getDatasetMeta(e.i).controller.getStyle(0, false).borderColor);
                    ctx.fillRect(x, e.at - 1.5, 12, 3);
                    ctx.fillStyle = cssVar('--text');
                    ctx.fillText(e.name, x + 18, e.at, LINE_NAMES_PX - 30);
                }
                ctx.restore();
            },
        };

        // lineOptions is a scenario line chart's options: the lines compared
        // year by year in one tooltip, y as given, legend below.
        /**
         * @param {any} y @param {(ctx: any) => string} label
         * @returns {import('chart.js').ChartOptions<'line'>}
         */
        function lineOptions(y, label) {
            return { responsive: true, interaction: { mode: 'index', intersect: false }, scales: { y: y }, plugins: { legend: { position: 'bottom' }, tooltip: { callbacks: { label: label } } } };
        }

        // financialLineOptions is lineOptions for a Financials chart, which
        // does not animate (see FINANCIAL_CHART_ANIMATION).
        /**
         * @param {any} y @param {(ctx: any) => string} label
         * @returns {import('chart.js').ChartOptions<'line'>}
         */
        function financialLineOptions(y, label) {
            return { ...lineOptions(y, label), animation: FINANCIAL_CHART_ANIMATION };
        }

        // moneyLineOptions is financialLineOptions over a dollar axis.
        function moneyLineOptions() {
            return financialLineOptions(moneyAxis('Dollars ($)'), ctx => ctx.dataset.label + ': ' + fmtMoney(ctx.parsed.y));
        }

        // renderFinancials draws the Financials charts for scenarios, each kept
        // under its key in chartRefs for the interactive lines, then re-applies
        // the what-if when one is active, unless the caller is about to do it
        // itself (see deferCustomScenario).
        /** @param {PvmtScenarioResult[] | null | undefined} scenarios @param {string} scope */
        function renderFinancials(scenarios, scope) {
            chartRefs = { pci: null, backlog: null, spending: null, tier: null };
            drawnReference = scenarios;
            drawFinancialCharts(scenarios, scope);
            if (customActive && wasmReady && !deferCustomScenario) {
                runCustomScenario();
            }
        }

        /** @param {PvmtScenarioResult[] | null | undefined} scenarios @param {string} scope */
        function drawFinancialCharts(scenarios, scope) {
            if (!scenarios || scenarios.length === 0) {
                elementById('charts').innerHTML = '';
                return;
            }

            destroyCharts(currentCharts);

            const baseline = findBaseline(scenarios);
            if (!baseline) return;

            // Charts
            const chartsDiv = elementById('charts');
            chartsDiv.innerHTML = '';
            // addChart draws one chart in its own card, kept as chartRefs[key].
            /** @param {keyof ChartRefs} key @param {string} title @param {import('chart.js').ChartConfiguration<'line'> | import('chart.js').ChartConfiguration<'bar'>} config */
            const addChart = (key, title, config) => {
                chartRefs[key] = addChartCard(chartsDiv, currentCharts, title, key, config);
            };

            // The two bounds, one line each (boundScenarios). The interactive
            // lines (today's budget, the what-if) fall between them.
            const fundingScenarios = boundScenarios(scenarios);

            // 1. PCI over time
            if (fundingScenarios.length > 0) {
                addChart('pci', 'PCI over time', {
                    type: 'line',
                    data: {
                        labels: fundingScenarios[0].years.map(y => 'Year ' + y.year),
                        datasets: fundingScenarios.map(s => ({
                            label: s.scenario.label,
                            data: s.years.map(y => y.pci),
                            ...LINE_BASE,
                            borderColor: scenarioColor(s)
                        }))
                    },
                    options: financialLineOptions({ min: 0, max: 100, title: { display: true, text: 'PCI' } }, pciTooltipLabel)
                });
            }

            // 2. Deferred backlog growth
            if (fundingScenarios.length > 0) {
                addChart('backlog', 'Backlog', {
                    type: 'line',
                    data: {
                        labels: fundingScenarios[0].years.map(y => 'Year ' + y.year),
                        datasets: fundingScenarios.map(s => ({
                            label: s.scenario.label,
                            data: s.years.map(y => y.deferred_backlog),
                            ...LINE_BASE,
                            borderColor: scenarioColor(s),
                            backgroundColor: scenarioColor(s, '20'),
                            fill: s === baseline
                        }))
                    },
                    options: moneyLineOptions()
                });
            }

            // 3. Cumulative cost (exclude baseline)
            const fundedScenarios = fundingScenarios.filter(s => s !== baseline);
            if (fundedScenarios.length > 0) {
                addChart('spending', 'Spending so far', {
                    type: 'line',
                    data: {
                        labels: fundedScenarios[0].years.map(y => 'Year ' + y.year),
                        datasets: fundedScenarios.map(s => {
                            let cum = 0;
                            return {
                                label: s.scenario.label,
                                data: s.years.map(y => { cum += y.annual_spend; return cum; }),
                                ...LINE_BASE,
                                borderColor: scenarioColor(s)
                            };
                        })
                    },
                    options: moneyLineOptions()
                });
            }

            // 4. Annual cost by tier (baseline)
            if (baseline) {
                addChart('tier', 'Yearly need by condition tier', {
                    type: 'bar',
                    data: {
                        labels: baseline.years.map(y => 'Year ' + y.year),
                        datasets: needTierBars(baseline.years)
                    },
                    options: {
                        responsive: true,
                        animation: FINANCIAL_CHART_ANIMATION,
                        scales: { x: { stacked: true }, y: { ...moneyAxis('Dollars ($)'), stacked: true } },
                        plugins: {
                            verticalCrosshair: false,
                            tooltip: { callbacks: { label: (/** @type {import('chart.js').TooltipItem<'bar'>} */ ctx) => ctx.dataset.label + ': ' + fmtMoney(/** @type {number} */ (ctx.parsed.y)) } },
                            legend: {
                                display: true,
                                position: 'bottom',
                                labels: { generateLabels: tierLegendLabels }
                            }
                        }
                    }
                });
            }
        }

        /** @type {PvmtForecastEntry[] | null} */
        var forecastData = null;
        /** @type {PvmtTableHandle<PvmtCohortSummary> | null} */
        let cohortTable = null;
        /** @type {PvmtTableSort} */
        let cohortSort = { key: 'area', dir: -1 };

        // The kinds of road Road Network Composition stacks, minor to major,
        // and the map's road classes in each. Seven classes were too many
        // shades of one color to tell apart.
        /** @type {{label: string, classes: string[], token: string}[]} */
        const ROAD_KINDS = [
            { label: 'Service roads', classes: ['service'], token: '--ord-1' },
            { label: 'Residential', classes: ['residential'], token: '--ord-2' },
            { label: 'Connecting streets', classes: ['tertiary', 'secondary'], token: '--ord-3' },
            { label: 'Main roads and highways', classes: ['primary', 'trunk', 'motorway'], token: '--ord-4' },
            { label: 'Other', classes: [], token: '--series-muted' },
        ];
        // streetTypeName is a road class in plain words: the kind of road it
        // belongs to (ROAD_KINDS), with the map's own class name where the
        // kind holds several.
        /** @param {string} cls */
        function streetTypeName(cls) {
            const kind = ROAD_KINDS.find(k => k.classes.includes(cls));
            if (!kind) return capitalize(cls).replace(/_/g, ' ');
            return kind.classes.length > 1 ? kind.label + ' (' + cls + ')' : kind.label;
        }

        // renderCohortBreakdown fills the "By type of street" table, over the
        // horizon the tiles are labeled with. The sort is the reader's, kept
        // as the budget moves. One type alone would repeat the tiles, and a
        // type with no area says nothing: neither is shown.
        /** @param {PvmtCohortSummary[] | null | undefined} cohorts */
        function renderCohortBreakdown(cohorts) {
            const rows = (cohorts || []).filter(c => c.area > 0);
            elementById('cohort-section').hidden = rows.length < 2;
            if (rows.length < 2) return;
            const yrs = financialsHorizon();
            const sum = (/** @type {(c: PvmtCohortSummary) => number} */ of) => rows.reduce((s, c) => s + (of(c) || 0), 0);
            const total = sum(c => c.area);
            const money = (/** @type {number} */ v) => fmtMoney(v || 0, { full: true });
            /** @param {string} key @param {string} label @param {(c: PvmtCohortSummary) => number} value @param {(c: PvmtCohortSummary) => string} html @param {{title?: string, total?: string}} [more] @returns {PvmtTableColumn<PvmtCohortSummary>} */
            const col = (key, label, value, html, more) => ({ key, label, cls: 'number', value, html, ...more });
            /** @type {PvmtTableColumn<PvmtCohortSummary>[]} */
            const columns = [
                // A name sorts as it reads in the table, not by its class.
                { key: 'type', label: 'Type of street', ascending: true, value: c => streetTypeName(c.classification),
                  html: c => esc(streetTypeName(c.classification)), total: 'Total' },
                // "End area": CohortSummary.Area is the final year's, grown
                // one, so at a growth rate above 0 it runs over today's paved
                // area elsewhere on the page.
                col('area', 'End area (' + areaLargeUnit() + ')', c => c.area, c => fmtNum1(toAreaLarge(c.area)), { total: fmtNum1(toAreaLarge(total)),
                    title: 'Maintained area in year ' + yrs + ', after growth: larger than today’s at a growth rate above 0.' }),
                col('share', 'Share of area', c => c.area, c => pct1(c.area / total), { total: '100%' }),
                col('wear', 'Wear per year', c => c.decay_rate, c => (100 * c.decay_rate).toFixed(1) + '%',
                    { title: 'The share of its condition a street loses each year with no repairs (the decay rate)' }),
                // The badge follows the number it shows.
                col('pci', 'End PCI', c => c.end_pci, c => '<span class="pci-badge ' + pciBadgeClass(shownPCI(c.end_pci)) + '">' + shownPCI(c.end_pci) + '</span>',
                    { title: 'Pavement Condition Index, out of 100, at the end of the forecast' }),
                col('spend', yrs + '-year spend', c => c.total_spend || 0, c => money(c.total_spend), { total: money(sum(c => c.total_spend)) }),
                col('backlog', yrs + '-year backlog', c => c.deferred_backlog || 0, c => money(c.deferred_backlog), { total: money(sum(c => c.deferred_backlog)) }),
            ];
            if (!cohortTable) {
                cohortTable = PvmtTable.create(/** @type {HTMLTableElement} */ (elementById('cohort-table')), {
                    columns, key: c => c.classification, sort: cohortSort, onSort: (s) => { cohortSort = s; },
                });
            }
            cohortTable.set(columns, cohortSort);
            cohortTable.setRows(rows);
        }

        // financialsHorizon is the horizon the Forecast page labels and reads
        // its headline tiles at: this city's (forecastHorizon over the seed
        // and the exported series of the active scope), or the default while
        // neither is loaded.
        function financialsHorizon() {
            const scenarios = scenarioData ? scenariosForScope(scenarioData, currentScope) : null;
            const baseline = findBaseline(scenarios);
            const years = baseline ? baseline.years : null;
            return forecastHorizon(FORECAST_SEED, years) || DEFAULT_HORIZON_YEARS;
        }

        // applyHorizonLabels names the horizon on the headline tiles, which are
        // read at financialsHorizon(). Called twice per load: once before the
        // fetches off the previous seed, once from the render pass after this
        // city's seed has landed.
        function applyHorizonLabels() {
            const yrs = financialsHorizon();
            elementById('hl-spend-label').textContent = yrs + '-year spend';
            elementById('hl-deficit-label').textContent = yrs + '-year backlog';
        }

        // Render the Forecast page from data already in memory: scenarioData,
        // FORECAST_SEED, and forecastData. Split out of loadFinancials so a
        // display-unit change can re-render in place. loadFinancials is a
        // teardown-and-refetch path — it nulls forecastData, hides the solvency
        // headline / tiles / cohort table, and rebuilds the PCI slider and
        // cost-tier inputs from the seed — so driving a units toggle through it
        // refetched three JSON files, blanked the headline mid-flight, and
        // silently discarded whatever the user had typed into the controls.
        //
        // Safe to call before any city has loaded: scenarioData is null then and
        // this is a no-op.
        function renderFinancialsFromCache() {
            if (!scenarioData) return;
            const scenarios = financialScenarios(currentScope);
            if (!scenarios || scenarios.length === 0) return;
            applyHorizonLabels();
            // Either branch below settles the cohort table itself, so
            // renderFinancials must not simulate on the way through. When the WASM branch
            // is not taken the sim would be wrong anyway — that is what
            // forecastSeedReady guards.
            deferCustomScenario = true;
            try {
                renderFinancials(scenarios, currentScope);
            } finally {
                deferCustomScenario = false;
            }

            // The heads-up matters only where the city has parking or
            // sidewalks, and only the simulator leaves them out: the exported
            // set, shown without it, covers them.
            elementById('financials-roads-note').hidden = !(wasmReady && forecastSeedReady && seedHasOtherTypes());
            // The tiles wait for the simulator (runCustomScenario): the status
            // quo is a run at the city's budget, which the export does not
            // ship, and the baseline's figures would be doing nothing's.
            renderSolvencyHeadline();

            // Cohort table: WASM drives it when the simulator is up, and the
            // static forecast.json baseline stands in when it is not. Without
            // the fallback the table never appeared at all in a no-WASM browser
            // until the user happened to toggle scope. Mirrors selectScope.
            //
            // forecastSeedReady gates the WASM branch: if this city's
            // forecast_seed.json failed to load, FORECAST_SEED, the PCI slider and
            // the tier inputs still hold the PREVIOUS city's parameters, and
            // runCustomScenario would simulate those — then overwrite the correct
            // baseline tiles above (it calls fillTiles) and draw a custom
            // line from the wrong city. Fall back to the static baseline instead,
            // which is this city's (forecast.json is fetched separately).
            if (wasmReady && forecastSeedReady) {
                // Re-reveal the interactive controls. loadFinancials strips
                // .visible on every teardown, but onWasmReady — the only other
                // place that adds it — fires once per page load, so without this
                // the PCI slider and tier inputs vanished for the rest of the
                // session the first time the user switched city after WASM came
                // up. Gated on the same condition as the sim below: with no seed
                // the controls still describe the PREVIOUS city, so showing them
                // would invite edits against the wrong parameters.
                elementById('forecast-controls').classList.add('visible');
                runCustomScenario();
            } else {
                renderCohortFromForecast(currentScope);
            }
        }

        /** @type {{key: string, files: Promise<any[]>} | null} */
        let cityForecast = null;
        // cityForecastFiles is the city's scenarios.json, forecast_seed.json
        // and forecast.json (see loadJSON for one that is absent or failed),
        // for the city and snapshot in view. Forecast loads them (fresh) and
        // Materials reads the same ones. A load with a failure is not kept, so
        // the next asks again.
        /** @param {boolean} [fresh] */
        function cityForecastFiles(fresh) {
            const urls = ['scenarios.json', 'forecast_seed.json', 'forecast.json'].map(f => dataURL(DATA_PREFIX, f));
            if (fresh || !cityForecast || cityForecast.key !== urls[0]) {
                const load = { key: urls[0], files: Promise.all(urls.map(u => loadJSON(u))) };
                cityForecast = load;
                load.files.then(files => { if (files.includes(undefined) && cityForecast === load) cityForecast = null; });
            }
            return cityForecast.files;
        }

        // loadFinancials loads the city's forecast for Financials, under its
        // loading note.
        function loadFinancials() {
            elementById('summary-none').hidden = true;
            financialsLoading = true;
            const load = fetchFinancials();
            const gen = financialsLoadGen;
            // Summary says so when the load leaves no forecast to show.
            return whileLoading('financials-loading', load.finally(() => {
                if (gen !== financialsLoadGen) return;
                financialsLoading = false;
                settleScopeToggle();
                elementById('summary-none-why').textContent = financialsFailed ? 'The forecast for this city could not be loaded.' : 'There is no forecast for this city yet.';
                elementById('summary-none').hidden = !elementById('solvency-headline').hidden || !elementById('summary-whatif').hidden;
            }));
        }

        async function fetchFinancials() {
            const gen = ++financialsLoadGen; // bail stale loads after each await
            let tidyURL = false;
            // A reload of the same city (a snapshot switch) keeps the reader's
            // model settings, unless the URL or a city switch has pended others.
            if (pendingModel === null && forecastSeedReady) pendingModel = currentModel();
            forecastSeedReady = false;
            validTiers = null;
            noStreetsHid = [];
            // Clear any prior city's solvency headline up front. forecastData is
            // only reassigned on a successful forecast.json load below, so
            // without this an early return (no scenarios) or a failed
            // forecast.json fetch would leave the previous city's metrics on
            // screen — a wrong dollar claim under the new city's name.
            forecastData = null;
            liveSolvency = null;
            headlineSolvency = null;
            budgetAnchors = { today: 0, hold: 0 };
            // A tier error dimmed the previous city's figures; they are being
            // replaced, and a city without a seed never re-validates.
            markForecastStale(false);
            renderSolvencyHeadline();
            // Drop the previous city's scenarios for the same
            // reason, and so renderFinancialsFromCache — which any units toggle can
            // fire at any moment — has no stale city to render. Without this, a
            // toggle landing inside this load's fetch window would repaint the
            // previous city's charts and (via fillTiles) un-hide its dollar
            // tiles under the new city's name; if this load then took either early
            // return below, those tiles would stay on screen for good.
            scenarioData = null;
            // Also hide the previous city's headline tiles, cohort table, and
            // forecast controls up front, mirroring the solvency-headline reset
            // above: an early return below (no scenarios / failed fetch) must not
            // leave stale dollar tiles or a cohort table under the new city name.
            elementById('headlines').hidden = true;
            elementById('summary-whatif').hidden = true;
            elementById('whatif-section').hidden = true;
            elementById('cohort-section').hidden = true;
            elementById('forecast-controls').classList.remove('visible');
            // Label off the outgoing seed so the tiles aren't unlabeled while the
            // fetches are in flight; the render pass below relabels off this
            // city's seed once it lands.
            applyHorizonLabels();
            // The three files are independent, so fetch them at once: the tab
            // waits for the slowest, not the sum. They are applied in order
            // below, and nothing renders until all three have landed.
            const [loadedScenarios, seed, loadedForecast] = await cityForecastFiles(true);
            if (gen !== financialsLoadGen) return; // a newer load superseded us
            scenarioData = loadedScenarios;
            financialsFailed = [loadedScenarios, seed, loadedForecast].includes(undefined);
            if (!scenarioData) {
                destroyCharts(currentCharts);
                showNoData('charts', financialsFailed ? 'The forecast for this city could not be loaded.' : 'No financial data available. Run <code>pvmt forecast</code> and <code>pvmt export</code> first.');
                return;
            }

            // Fall back if currentScope is unsupported by the loaded
            // scenarios (e.g. URL said scope=city but this city only has
            // all-scope data). Mirrors the same repair in loadCityData.
            currentScope = effectiveScope(scenarioData, currentScope);
            syncScopeToggle();
            maybeRevealScopeToggle();
            const scenarios = scenariosForScope(scenarioData, currentScope);

            if (!scenarios || scenarios.length === 0) {
                destroyCharts(currentCharts);
                showNoData('charts', 'No scenario data found.');
                return;
            }

            // The per-city forecast seed, for the WASM interactive controls.
            {
                if (seed) {
                    FORECAST_SEED = seed;
                    // Reset the interactive controls to the new city's seed, then
                    // put the linked model settings over it. Only this fetch path
                    // does so — a units toggle must not, or it throws away the
                    // values the user typed.
                    const linked = pendingModel;
                    applyModel(linked || parseModel({}));
                    pendingModel = null;
                    // Tidy the address bar once the seed can tell which linked
                    // settings are the city's own (and so need no URL).
                    tidyURL = !!linked && Object.values(linked).some(v => v != null);
                    // Gate the WASM sim: until this lands, FORECAST_SEED and the
                    // controls still describe the *previous* city (see
                    // renderFinancialsFromCache).
                    forecastSeedReady = true;
                }
            }

            // forecast.json: the static, WASM-free source for the cohort table
            // and the solvency headline; also used by the scope toggle.
            if (loadedForecast) forecastData = loadedForecast;

            // Single render pass once everything above has landed: charts,
            // headline tiles, solvency headline, and the cohort table. Rendering
            // here rather than before the awaits also means the WASM custom
            // scenario runs against this city's seed and controls, not the
            // previous city's.
            renderFinancialsFromCache();
            // Materials draws its streets-only set from this city's Financials
            // data (materialsStreets): redraw it if it drew before this landed.
            reloadMaterialsIfActive();
            if (tidyURL) Router.replace();
        }

        // Materials
        //
        // Go computes the material each scenario year's spending lays
        // (forecast.WithMaterials): every condition band's treated area at the
        // material tier of its own condition, split by tier
        // (materials_by_tier). scenarios.json ships it, and the simulator
        // returns it with every run. The headline uses the funded bound as the
        // "network kept in repair" figure.

        function destroyMaterialsCharts() {
            destroyCharts(materialsCharts);
        }

        // Reactive reload for city/scope/snapshot changes, and for this city's
        // Financials data landing (Materials' streets-only set is drawn from
        // it). Only the active tab refreshes; opening the tab (selectTab /
        // deep link) reloads unconditionally, so a change made while
        // elsewhere is still reflected on next open.
        function reloadMaterialsIfActive() {
            if (materialsShown()) loadMaterials();
        }

        // Metric tonnes by default; US short tons under imperial display (barrels
        // are unit-neutral). Mirrors the UNIT_SYSTEM branch in the area helpers.
        /** @param {number} tonnes */
        function fmtMass(tonnes) {
            return fmtDisplayMass(massToDisplay(tonnes));
        }
        // massToDisplay converts tonnes to the display mass unit, so a chart
        // plots display units and its axis ticks land on round numbers.
        /** @param {number} tonnes */
        function massToDisplay(tonnes) {
            return UNIT_SYSTEM === 'metric' ? tonnes : tonnes / TONNES_PER_SHORT_TON;
        }
        // fmtDisplayMass formats a mass already in display units.
        /** @param {number} v */
        function fmtDisplayMass(v) {
            return fmtNum(v) + (UNIT_SYSTEM === 'metric' ? ' t' : ' tons');
        }
        /** @param {number} bbl */
        function fmtBarrels(bbl) {
            return fmtNum(bbl) + ' bbl';
        }
        // A tonne is 1000 kg; a US short ton is 907.18474 kg.
        const TONNES_PER_SHORT_TON = 0.90718474;
        const LB_PER_KG = 2.20462262185;
        // massUnitSingular names the unit fmtMass prints, for rates ("per tonne").
        function massUnitSingular() {
            return UNIT_SYSTEM === 'metric' ? 'metric ton' : 'ton';
        }
        // perTonneToDisplay converts a per-tonne rate to per-massUnitSingular().
        /** @param {number} perTonne */
        function perTonneToDisplay(perTonne) {
            return UNIT_SYSTEM === 'metric' ? perTonne : perTonne * TONNES_PER_SHORT_TON;
        }
        // The tier table's intensities: kg/m² and barrels per 1000 m² in
        // metric, lb/sq ft and barrels per 10,000 sq ft (~929 m²) in imperial.
        /** @param {number} kgPerSqm */
        function intensityToDisplay(kgPerSqm) {
            return UNIT_SYSTEM === 'metric' ? kgPerSqm : kgPerSqm * LB_PER_KG / SQM_TO_SQFT;
        }
        function intensityUnit() {
            return UNIT_SYSTEM === 'metric' ? 'kg/m²' : 'lb/sq ft';
        }
        /** @param {number} per1000Sqm */
        function oilIntensityToDisplay(per1000Sqm) {
            return UNIT_SYSTEM === 'metric' ? per1000Sqm : per1000Sqm * 10 / SQM_TO_SQFT;
        }
        function oilIntensityUnit() {
            return UNIT_SYSTEM === 'metric' ? 'bbl/1000 m²' : 'bbl/10,000 sq ft';
        }

        // materialSeries is one scenario's per-year material demand, in tonnes
        // and barrels, as scenarios.json carries it: only for a run whose
        // every year carries them (hasMaterials).
        /** @param {PvmtScenarioResult} scenario */
        function materialSeries(scenario) {
            return scenario.years.map((y) => {
                return {
                    year: y.year,
                    mixTonnes: /** @type {PvmtMaterials} */ (y.materials).mix_tonnes,
                    binderTonnes: /** @type {PvmtMaterials} */ (y.materials).binder_tonnes,
                    oilBarrels: /** @type {PvmtMaterials} */ (y.materials).oil_barrels,
                    // The mix by material tier: the condition spread puts a
                    // year's treatment in several.
                    byTier: y.materials_by_tier || []
                };
            });
        }

        // hasMaterials reports whether every scenario year carries its material
        // demand; an export from before scenarios.json shipped it does not.
        /** @param {PvmtScenarioResult[]} scenarios */
        function hasMaterials(scenarios) {
            return scenarios.every((s) => {
                return s.years.every((y) => { return !!y.materials; });
            });
        }

        /** @typedef {ReturnType<typeof materialSeries>[number]} MaterialRow */

        /** @param {PvmtMaterialTier[]} tiers */
        function renderMaterialTierTable(tiers) {
            const section = elementById('materials-tier-section');
            const tbody = queryEl('#materials-tier-table tbody');
            if (!tiers || tiers.length === 0) { section.hidden = true; return; }
            const ranked = rankedMaterialTiers({ material_tiers: tiers });
            // Headers and cells follow the unit system.
            const metric = UNIT_SYSTEM === 'metric';
            elementById('materials-mix-th').textContent = 'Mix (' + intensityUnit() + ')';
            elementById('materials-binder-th').textContent = 'Binder (' + intensityUnit() + ')';
            elementById('materials-oil-th').textContent = 'Oil (' + oilIntensityUnit() + ')';
            tbody.innerHTML = tiers.map((t) => {
                // Tonnes of binder over 1000 m^2 is kilograms per m^2.
                const binderKgSqM = t.per_1000_sqm.binder_tonnes;
                const oilPer1000 = t.per_1000_sqm.oil_barrels;
                const dot = '<span style="display:inline-block;width:10px;height:10px;border-radius:2px;margin-right:6px;background:' +
                    materialTierColor(t.label, ranked) + '"></span>';
                // Material tiers are chosen by condition,
                // so the row names its PCI band; the top band's exclusive 101 reads 100.
                const band = (typeof t.min_pci === 'number' && typeof t.max_pci === 'number')
                    ? ' <span class="nowrap" style="color:var(--text-muted)">PCI ' + t.min_pci + '–' + Math.min(100, t.max_pci) + '</span>' : '';
                return '<tr>' +
                    '<td><span class="nowrap">' + dot + esc(capitalize(t.label)) + '</span>' + band + '</td>' +
                    '<td class="number">' + intensityToDisplay(t.mix_kg_per_sqm).toFixed(metric ? 0 : 1) + '</td>' +
                    '<td class="number">' + pct1(t.binder_share) + '</td>' +
                    '<td class="number">' + intensityToDisplay(binderKgSqM).toFixed(metric ? 1 : 2) + '</td>' +
                    '<td class="number">' + oilIntensityToDisplay(oilPer1000).toFixed(1) + '</td>' +
                    '</tr>';
            }).join('');
            section.hidden = false;
        }

        // showMaterialsEmpty is the Materials view with nothing to chart: the
        // headline tiles, tier table and note hidden, and msg in their place.
        /** @param {string} msg */
        function showMaterialsEmpty(msg) {
            destroyMaterialsCharts();
            elementById('materials-lead').hidden = true;
            elementById('materials-headlines').hidden = true;
            elementById('materials-tier-section').hidden = true;
            elementById('materials-note').hidden = true;
            showNoData('materials-charts', msg);
        }

        // materialsNote is the note under the Materials headlines: what the
        // figures count, and which of the network's area they cover.
        /** @param {number} cycleYears @param {number} asphaltShare @param {boolean} streetsOnly @returns {string} */
        function materialsNote(cycleYears, asphaltShare, streetsOnly) {
            let noteText = 'Each year’s spending retreats part of the ~1/' + Math.round(cycleYears) + ' of the network ' +
                'scheduled for it (area ÷ treatment cycle): all of it at full funding. Each stretch takes the ' +
                'material of its own condition, so worse streets take more. Planning-grade estimates.';
            // Say so when the area basis here is narrower than the network area
            // shown on the other tabs, rather than leaving the reader to wonder
            // why the figures do not reconcile.
            if (streetsOnly) {
                // The streets are all asphalt-surfaced: no share to report.
            } else if (asphaltShare <= 0) {
                // A concrete-only network: asphalt_area_share is legitimately 0
                // (see the asphalt_area_share comment in seeds.go for why that
                // is reachable). Every headline above is a zero, so the
                // percentage sentence has no percentage to report — printing
                // "0%" reads as a rounding artifact and clamping it up to "1%"
                // would be an outright false claim about the network.
                noteText += ' None of this network area is asphalt-surfaced — it is concrete ' +
                    'sidewalks, which consume no asphalt binder — so these figures are all zero.';
            } else if (asphaltShare < 1) {
                // Round, then clamp the TOP only. toFixed(0) printed "100%" for
                // any share in [0.995, 1) — reachable wherever OSM sidewalk
                // coverage is sparse — so the note claimed sidewalks were
                // excluded AND that the figures covered the whole network in one
                // breath. 99 is the honest ceiling while a nonzero area is
                // excluded.
                //
                // Math.round, not Math.floor: flooring biases every share down
                // by up to a point (0.899 -> "89%"), so the note would stop
                // agreeing with the share derivable from the Overview tab. The
                // bottom needs no clamp — this branch only runs for a strictly
                // positive share, and a share under 0.005 rounding to "0%" is
                // the correct reading of a network that is essentially all
                // concrete.
                const shownPct = Math.min(99, Math.round(asphaltShare * 100));
                noteText += ' Concrete sidewalks are excluded — they consume no asphalt binder — so these ' +
                    'figures cover the ' + shownPct + '% of network area that is ' +
                    'asphalt-surfaced (roads and parking).';
            }
            return noteText;
        }

        // addMaterialsChart draws a Materials chart in a new card titled
        // title (keyed key) at the end of chartsDiv.
        /** @param {HTMLElement} chartsDiv @param {string} title @param {string} key @param {any} config */
        function addMaterialsChart(chartsDiv, title, key, config) {
            addChartCard(chartsDiv, materialsCharts, title, key, config);
        }

        // renderMaterials draws the Materials view from a scenario set carrying
        // material quantities. todayRun, when given, is the run at the city's
        // cited budget, drawn as Today's budget beside the bounds. streetsOnly
        // marks a set over the streets alone (materialsStreets), which the
        // tab then says, in place of the asphalt-share note.
        /**
         * @param {PvmtScenarioResult[] | null | undefined} scenarios @param {PvmtForecastSeed | null} seed @param {string} scope
         * @param {PvmtScenarioResult | null} [todayRun] @param {boolean} [streetsOnly]
         */
        function renderMaterials(scenarios, seed, scope, todayRun, streetsOnly) {
            const chartsDiv = elementById('materials-charts');
            destroyMaterialsCharts();
            chartsDiv.innerHTML = '';
            if (!scenarios || scenarios.length === 0) {
                showMaterialsEmpty('No scenario data found.');
                return;
            }
            const tiers = (seed && seed.material_tiers) || [];
            // An older export, or a seed that failed to load: say so rather than
            // draw nothing.
            if (tiers.length === 0 || !tiers[0].per_1000_sqm || !hasMaterials(scenarios)) {
                showMaterialsEmpty('No material quantities in the forecast data. Re-run <code>pvmt export</code> to refresh it.');
                return;
            }
            const barrelsPerTonBinder = (seed && seed.barrels_per_ton_binder) || FORECAST_DEFAULTS.barrels_per_ton_binder;
            const cycleYears = (seed && seed.treatment_cycle_years) || FORECAST_DEFAULTS.treatment_cycle_years;
            // The share of the network area the figures cover, for the note
            // below. Scope-selected the same way the forecast controls pick
            // their area and cohorts: the all-scope share unless a city scope
            // is actually loaded.
            const asphaltShare = (scope === 'all' || !(seed && seed.city_maintained_area))
                ? (seed && seed.asphalt_area_share)
                : (seed && seed.city_asphalt_area_share);

            // Material is what spending lays, so the do-nothing baseline lays
            // none: the lines are the funded bound and Today's budget.
            const baselineScenario = findBaseline(scenarios);
            let fundingScenarios = boundScenarios(scenarios).filter((s) => { return s !== baselineScenario; });
            if (fundingScenarios.length === 0) fundingScenarios = scenarios.slice(0, 1);

            /** @type {Record<string, MaterialRow[]>} */
            const seriesByName = {};
            fundingScenarios.forEach((s) => {
                seriesByName[s.scenario.name] = materialSeries(s);
            });

            // Final-year PCI, tolerant of an empty years array.
            /** @param {PvmtScenarioResult} s */
            const finalPci = function(s) {
                const ys = s.years;
                return ys && ys.length ? ys[ys.length - 1].pci : 0;
            };
            // "Kept in repair" figure: the funded run ending at the highest PCI.
            const best = fundingScenarios.reduce((a, b) => {
                return finalPci(b) > finalPci(a) ? b : a;
            });
            const bestSeries = seriesByName[best.scenario.name];
            const n = bestSeries.length || 1;
            const avgMix = bestSeries.reduce((acc, r) => { return acc + r.mixTonnes; }, 0) / n;
            const avgBinder = bestSeries.reduce((acc, r) => { return acc + r.binderTonnes; }, 0) / n;
            const avgOil = bestSeries.reduce((acc, r) => { return acc + r.oilBarrels; }, 0) / n;

            elementById('hl-mix').textContent = fmtMass(avgMix) + '/yr';
            elementById('hl-binder').textContent = fmtMass(avgBinder) + '/yr';
            elementById('hl-oil').textContent = fmtBarrels(avgOil) + '/yr';
            elementById('hl-mix-sub').textContent = 'Average per year to keep it in repair (' + best.scenario.label + ')';
            elementById('hl-oil-sub').textContent = '~' + Number(perTonneToDisplay(barrelsPerTonBinder).toFixed(1)) +
                ' bbl per ' + massUnitSingular() + ' binder';
            elementById('materials-headlines').hidden = false;
            // The cards are what keeping the network in repair takes (the
            // funded bound); with a cited budget the lead also says what that
            // budget lays, the line the tier chart below shows.
            const todayMix = todayRun ? (function(ts) {
                return ts.length ? ts.reduce((acc, r) => { return acc + r.mixTonnes; }, 0) / ts.length : 0;
            })(materialSeries(todayRun)) : 0;
            elementById('materials-lead-text').innerHTML = 'Keeping ' + esc(currentCityName()) +
                (streetsOnly ? '’s streets' : '’s pavement') + ' in repair takes about <span class="num">' + esc(fmtMass(avgMix)) + '</span> of asphalt mix a year' +
                (todayRun ? '; at today’s budget it lays about <span class="num" id="materials-today-mix">' + esc(fmtMass(todayMix)) + '</span>.' : '.');
            elementById('materials-lead').hidden = false;

            const note = elementById('materials-note');
            elementById('materials-roads-note').hidden = !streetsOnly;
            // The seed is in by now: a missing one has no material tiers.
            note.textContent = materialsNote(cycleYears, /** @type {number} */ (asphaltShare), !!streetsOnly);
            note.hidden = false;

            renderMaterialTierTable(tiers);

            const labels = bestSeries.map((r) => { return 'Year ' + r.year; });
            // The series are plotted in display mass units (massToDisplay), so
            // the axis ticks are round in tons as well as tonnes. It starts at
            // zero, so a line's rise reads at its size.
            const massAxis = function() { return { beginAtZero: true, title: { display: true, text: UNIT_SYSTEM === 'metric' ? 'Metric tons' : 'Tons' }, ticks: { callback: function(/** @type {number} */ v) { return fmtDisplayMass(v); } } }; };
            // materialLines is the charts' lines, each carrying its series: the
            // bounds, then Today's budget when there is one, solid in the
            // Forecast page's status-quo color.
            const todaySeries = todayRun ? materialSeries(todayRun) : null;
            /** @param {(r: MaterialRow) => number} pick */
            const materialLines = function(pick) {
                const lines = fundingScenarios.map((s) => {
                    const series = seriesByName[s.scenario.name];
                    return { label: s.scenario.label, series: series, data: series.map(pick), ...LINE_BASE, borderColor: scenarioColor(s) };
                });
                if (todaySeries) {
                    lines.push({ label: TODAY_LINE, series: todaySeries, data: todaySeries.map(pick), ...LINE_BASE, borderColor: themed('--scenario-today') });
                }
                return lines;
            };

            // 1. Annual asphalt mix by funding level.
            addMaterialsChart(chartsDiv, 'Yearly asphalt mix', 'mix', {
                type: 'line',
                data: {
                    labels: labels,
                    datasets: materialLines((r) => { return massToDisplay(r.mixTonnes); })
                },
                options: lineOptions(massAxis(), (ctx) => { return ctx.dataset.label + ': ' + fmtDisplayMass(ctx.parsed.y); })
            });

            // 2. Annual binder / oil demand by funding level.
            addMaterialsChart(chartsDiv, 'Yearly binder and oil-equivalent demand', 'binder', {
                type: 'line',
                data: {
                    labels: labels,
                    datasets: materialLines((r) => { return massToDisplay(r.binderTonnes); })
                },
                options: lineOptions(massAxis(), (ctx) => { return ctx.dataset.label + ': ' + fmtDisplayMass(ctx.parsed.y) + ' · ' + fmtBarrels(ctx.dataset.series[ctx.dataIndex].oilBarrels); })
            });

            // 3. Annual mix by condition tier, stacked: today's budget, else
            // the funded bound. As the streets wear, more of it goes to the
            // heavier tiers.
            {
                const series = todaySeries || bestSeries;
                const ranked = rankedMaterialTiers(seed);
                addMaterialsChart(chartsDiv, 'Yearly mix by condition tier (' + (todaySeries ? TODAY_LINE : best.scenario.label) + ')', 'tier-mix', {
                    type: 'bar',
                    data: {
                        labels: series.map((r) => { return 'Year ' + r.year; }),
                        datasets: ranked.slice().reverse().map((t) => {
                            return {
                                label: capitalize(t.label),
                                data: series.map((r) => {
                                    const m = r.byTier.find((b) => { return b.tier === t.label; });
                                    return massToDisplay(m ? m.mix_tonnes : 0);
                                }),
                                backgroundColor: materialTierColor(t.label, ranked)
                            };
                        })
                    },
                    options: {
                        responsive: true,
                        scales: { x: { stacked: true }, y: Object.assign(massAxis(), { stacked: true }) },
                        plugins: {
                            verticalCrosshair: false,
                            legend: { display: true, position: 'bottom', labels: { generateLabels: function() { return /** @type {any} */ (materialTierLegendLabels(ranked)); } } },
                            tooltip: { callbacks: { label: function(/** @type {import('chart.js').TooltipItem<'bar'>} */ ctx) { return ctx.dataset.label + ': ' + fmtDisplayMass(/** @type {number} */ (ctx.parsed.y)); } } }
                        }
                    }
                });
            }
        }

        /** @type {Chart[]} */
        const materialsCharts = [];
        let materialsLoadGen = 0;

        // loadMaterials draws the Materials view for the city, under its
        // loading note.
        function loadMaterials() {
            return whileLoading('materials-loading', fetchMaterials());
        }

        async function fetchMaterials() {
            const gen = ++materialsLoadGen; // bail stale loads after each await
            const [scenarios, seed] = await cityForecastFiles();
            if (gen !== materialsLoadGen) return;
            if (!scenarios) {
                showMaterialsEmpty(scenarios === undefined ? 'The forecast for this city could not be loaded.' : 'No material data available. Run <code>pvmt forecast</code> and <code>pvmt export</code> first.');
                return;
            }
            // Scope fallback mirrors loadFinancials: honor currentScope but fall
            // back when the loaded scenarios lack it.
            const scope = effectiveScope(scenarios, currentScope);
            const list = scenariosForScope(scenarios, scope);
            const streets = materialsStreets(scope, seed);
            if (streets) renderMaterials(streets.scenarios, seed, scope, streets.today, true);
            else renderMaterials(list, seed, scope, null, false);
        }

        // materialsStreets is the Materials view's streets-only set, as the
        // Forecast page forecasts it: its reference bounds (financialScenarios)
        // and the run at the city's cited budget, each with the material its
        // retreated streets take. null until the simulator and this city's
        // seed are up; the tab shows the exported set (all asphalt) until then.
        // The simulator returns each run with the material its spending lays.
        /** @param {string} scope @param {any} seed */
        function materialsStreets(scope, seed) {
            if (!wasmReady || !forecastSeedReady || !scenarioData || !seed) return null;
            const refs = financialScenarios(scope);
            if (!refs || refs.length === 0 || !hasMaterials(refs)) return null;
            const today = sliderRoadsAreWider() ? 0 : todayBudget();
            // At the settings the bounds ran at, so tiers that do not
            // validate are not run here either.
            const input = today > 0 ? getControlValues() : null;
            const run = input ? todayRun(Object.assign(input, referenceSettings().settings), today) : null;
            return { scenarios: refs, today: run && hasMaterials([run]) ? run : null };
        }

        // Set by renderAggregate once the region data loads: true when any
        // city in the config carries both city- and all-scope scenarios.
        var regionHasBothScopes = false;

        // Reveal the scope toggle only when BOTH city and all-scope data are
        // detectable in at least one data source (hex grid or scenarios).
        // Idempotent — both loaders call this after their fetches settle.
        // On the Totals page the toggle is region-wide, so honor whether
        // ANY city has both scopes rather than just the selected dropdown city.
        // While a city's map loads there is nothing to detect yet, so the row
        // stays as it is.
        function maybeRevealScopeToggle() {
            const haveCity = hasHexes('city') || !!(scenarioData && scenarioData.city);
            const haveAll = hasHexes('all') || !!(scenarioData && scenarioData.all);
            const aggActive = activeTab() === 'totals-tab';
            const reveal = (haveCity && haveAll) || (aggActive && regionHasBothScopes);
            if (!reveal && cityLoading) return;
            const row = elementById('scope-toggle');
            const revealed = reveal && row.hidden;
            row.hidden = !reveal;
            // Router.current writes ?scope= only while the row shows, and the
            // boot replace runs before any data reveals it, so a deep-linked
            // ?scope=all is rewritten into the address bar once it does.
            if (revealed && currentScope !== 'city') Router.replace();
        }

        // settleScopeToggle follows the end of either of a city's loads. Once
        // both are done, a row that is not shown leaves the address too.
        function settleScopeToggle() {
            maybeRevealScopeToggle();
            if (!cityLoading && !financialsLoading && elementById('scope-toggle').hidden && new URLSearchParams(location.search).has('scope')) Router.replace();
        }

        // Resolve the display name of the city currently in view from
        // DATA_PREFIX (cities/<slug>/). Falls back gracefully for single-city
        // exports or an unmatched slug.
        function currentCityName() {
            const slug = slugOfPrefix(DATA_PREFIX);
            const c = cityBySlug(slug);
            if (c) return c.name;
            if (CITIES.length > 0) return CITIES[0].name;
            // A single-city page lists no CITIES; the loaded meta.json names the
            // city. The last resort is read mid-sentence
            // ("At current funding, this city's ..."), so it is lower case.
            if (lastCityMeta && lastCityMeta.name) return lastCityMeta.name;
            return 'this city';
        }

        // forecastYearOne is the calendar year of forecast year 1: the year of
        // the loaded city's snapshot_date, so the page names the same years
        // whenever it is viewed. Without a meta.json it is the viewer's year.
        function forecastYearOne() {
            const d = lastCityMeta && lastCityMeta.snapshot_date;
            const y = typeof d === 'string' && /^\d{4}-/.test(d) ? parseInt(d.slice(0, 4), 10) : NaN;
            return y > 0 ? y : new Date().getFullYear();
        }

        // noTippingHTML says a city's backlog does not pass a full repair cycle
        // within the forecast ("None in 30 yrs"), which is good news, and all
        // a fully funded city can have. It names no calendar year: compared
        // cities can be snapshotted in different years.
        /** @param {number} horizon */
        function noTippingHTML(horizon) {
            return '<span title="No tipping point within the ' + horizon +
                '-year forecast">None in ' + horizon + ' yrs</span>';
        }

        // gapText is a funding gap in percent of today's budget: "+83%" is
        // what the budget would have to grow by, "61% to spare" what a fully
        // funded city could do without.
        /** @param {number} pct */
        function gapText(pct) {
            const n = Math.round(pct);
            return n < 0 ? -n + '% to spare' : (n > 0 ? '+' : '') + Math.abs(n) + '%';
        }

        // Render the roads-only solvency headline above the Financials charts
        // from the per-city forecast.json (the selected city's forecastData).
        // With a cited budget it leads with the share of the hold-steady
        // budget the city funds, then the two budgets, and the tipping point
        // (the year the repairs put off add up to a full treatment cycle of
        // upkeep) only when it falls within the forecast. Where condition goes
        // is the first tile's (fillTiles). Without a budget it states
        // the hold-steady budget.
        // Roads/streets only, and labeled so.
        function renderSolvencyHeadline() {
            drawSolvencyHeadline();
            renderSummaryFacts();
        }

        function drawSolvencyHeadline() {
            const el = document.getElementById('solvency-headline');
            if (!el) return;
            // The headline states the city as its data has it: at the seeded
            // Initial PCI, multiplier and tiers (headlineSolvency, the WASM
            // figures, else forecast.json's, which they reproduce). Moving
            // those controls adds a line (liveSolvency) but never rewrites the
            // claim about the city.
            const fe = roadsForecast(forecastData);
            const roads = headlineSolvency || fe;
            if (!roads || !(roads.break_even_budget > 0)) {
                el.hidden = true;
                return;
            }
            const name = esc(currentCityName());
            const breakEven = roads.break_even_budget;
            let lead, detail;
            const hasBudget = roads.current_budget > 0;
            if (hasBudget) {
                const budget = roads.current_budget;
                const funded = budget >= breakEven;
                const atLeast = isLowerBound(fe && fe.funding) ? 'at least ' : '';
                lead = funded
                    ? name + ' fully funds its streets’ upkeep.'
                    : name + ' funds ' + atLeast + '<span class="num">' + fundedShareText(budget, breakEven) + '</span> of its streets’ upkeep.';
                detail = 'It spends ' + atLeast + fmtMoney(budget) + (funded ? ' a year, at least the ' : ' of the ')
                    + fmtMoney(breakEven) + ' a year it takes to hold its streets steady'
                    + (funded ? '.' : ': ' + (atLeast ? 'up to ' : '') + fmtMoney(breakEven - budget) + ' a year short.');
                if (budget > MAX_SCORED_COVERAGE * breakEven) {
                    lead = name + ' has no Solvency Score.';
                    detail += ' Not scored: ' + MISMATCH_NOTE + '.';
                }
                if (roads.tipping_point_year) {
                    const cycle = Math.round((FORECAST_SEED && FORECAST_SEED.treatment_cycle_years) || FORECAST_DEFAULTS.treatment_cycle_years);
                    detail += (atLeast ? ' If that is all it spends, by' : ' By') + ' <span class="num">' + (forecastYearOne() + roads.tipping_point_year - 1)
                        + '</span> the repairs it has put off add up to ' + cycle + ' years’ worth of upkeep: its '
                        + aboutLink('what-solvent-means-here', 'tipping point') + '.';
                }
            } else {
                lead = 'Holding ' + name + '’s streets steady would take <span class="num">' + fmtMoney(breakEven) + '/yr</span>.';
                detail = 'No cited street budget for ' + name + ' is on file, so the share it funds isn’t shown.';
            }
            // The headline prices city-maintained streets whatever the scope
            // (headlineRoadCohorts); under every owner's scope the tiles
            // below do not, so say which is which.
            if (activeScopeName() === 'all' && FORECAST_SEED && (FORECAST_SEED.city_cohorts || []).length > 0) {
                detail += ' <span id="headline-scope-note">These figures are for the streets ' + name +
                    ' maintains' + (hasBudget ? ', which its budget pays for' : '') + '; the charts and tiles below cover every owner’s roads.</span>';
            }
            const seededPCI = FORECAST_SEED ? Number(FORECAST_SEED.initial_pci) : NaN;
            const defaultPCI = !!fe && fe.initial_pci_source === 'default';
            el.innerHTML = '<div class="lead">' + lead + '</div><div class="detail">' + detail
                + '</div><div class="city-pills" id="headline-pills" role="group" aria-label="The city\'s data">' + cityTagsHTML(currentCitySlug(), DATA_DIMS, PILL_LEAD) + '</div>'
                + sourcesHTML(fe) + yourSettingsHTML(roads) + (defaultPCI ? '<div class="detail default-pci-detail">' + DEFAULT_PCI_NOTE
                    + ' (' + seededPCI + '). Set Initial PCI under Advanced options to test another.</div>' : '')
                + '<div class="detail cost-regime" id="cost-regime-note">' + costRegimeText(hasBudget) + '</div>';
            el.hidden = false;
        }

        // renderSummaryFacts fills Summary's key facts: how much road the
        // figures are about, how many people live along it, and what holding
        // it steady comes to for each of them. It reads the city's meta.json
        // and the headline's forecast, whichever has landed.
        function renderSummaryFacts() {
            elementById('summary-city-name').textContent = currentCityName() || 'this city';
            const meta = lastCityMeta;
            let html = '';
            const pop = meta ? metaPopulation(meta) : 0;
            if (meta) {
                const sc = dataScope(meta);
                const roads = dataStat(sc, 'roads');
                if (roads && roads.length_m > 0) {
                    html += headlineTile('Road length', lengthText(roads.length_m), whoseText(meta, 'roads'));
                }
                if (pop > 0) html += headlineTile('Residents', fmtNum(pop), 'From the 2020 Census');
            }
            // Under every owner's scope the tiles above are about every
            // owner's streets, which the city's own budget does not pay for.
            const wider = sliderRoadsAreWider();
            const roads = headlineSolvency || roadsForecast(forecastData);
            const hold = wider ? everyOwnerHold() : roads ? roads.break_even_budget : 0;
            if (pop > 0 && hold > 0) {
                html += headlineTile('Needed per resident', fmtMoney(hold / pop) + '/yr',
                    'To hold ' + (wider ? 'every owner’s streets' : 'the streets') + ' steady' +
                    (!wider && roads && roads.current_budget > 0 ? '. The city spends ' + fmtMoney(roads.current_budget / pop) + ' per resident now' : ''));
            }
            elementById('summary-facts').innerHTML = html;
            showSummaryFacts();
        }

        // showSummaryFacts shows the facts section while it has a fact or
        // the city's outline to show.
        function showSummaryFacts() {
            elementById('summary-facts-section').hidden = !elementById('summary-facts').innerHTML && elementById('summary-outline').hidden;
        }

        // renderSummaryOutline draws the city's boundary as a small shape
        // that links to the Map: its outer rings, east-west distances
        // shortened for the latitude, thinned to a few hundred points.
        /** @param {any} fc the boundary GeoJSON, or null for no shape */
        function renderSummaryOutline(fc) {
            const el = elementById('summary-outline');
            /** @type {number[][][]} */
            const rings = [];
            PvmtCommon.eachPolygon(fc && fc.features, poly => { if (poly && poly[0] && poly[0].length > 2) rings.push(poly[0]); });
            // A sliver of a part would thin to a stray line: leave it out.
            const areas = rings.map(ringDegArea);
            const largest = areas.reduce((m, a) => Math.max(m, a), 0);
            const kept = rings.filter((_, i) => areas[i] >= 0.02 * largest);
            const box = PvmtCommon.ringsBounds(kept);
            el.hidden = !box;
            showSummaryFacts();
            if (!box) { el.innerHTML = ''; return; }
            const w = box[0][0], s = box[0][1], n = box[1][1];
            const k = Math.cos((n + s) / 2 * Math.PI / 180);
            const width = (box[1][0] - w) * k, height = n - s;
            const unit = 100 / Math.max(width, height, 1e-9);
            const d = kept.map(ring => {
                const step = Math.max(1, Math.ceil(ring.length / 300));
                return 'M' + ring.filter((_, i) => i % step === 0)
                    .map(p => ((p[0] - w) * k * unit).toFixed(1) + ' ' + ((n - p[1]) * unit).toFixed(1)).join('L') + 'Z';
            }).join('');
            el.innerHTML = '<svg viewBox="-2 -2 ' + (width * unit + 4).toFixed(1) + ' ' + (height * unit + 4).toFixed(1) +
                '" aria-hidden="true"><path d="' + d + '"/></svg><span>See it on the map</span>';
        }

        // A grade C budget is one project or one line of the pavement program
        // (config.Funding.Grade), so the city may spend more: what it funds is
        // a lower bound.
        /** @param {PvmtFunding | null | undefined} funding */
        function isLowerBound(funding) { return !!funding && funding.grade === 'C'; }

        // budgetCaveat says what keeps a budget from being the whole pavement
        // program: '' when it is that, or when the config does not say.
        /** @param {PvmtFunding | null | undefined} funding */
        function budgetCaveat(funding) {
            if (!funding) return '';
            if (funding.one_off === undefined && funding.partial === undefined && isLowerBound(funding)) return 'one project or one part of its pavement program, so the city may spend more';
            if (funding.one_off) return 'one project’s or one year’s estimate, so the city may spend more';
            if (funding.partial) return 'one part of its pavement program, so the city may spend more';
            if (funding.reported) return 'what the city reported spending on its streets, not a budget it set';
            if (funding.scope === 'streets') return 'drawn from a program that also pays for sidewalks and curbs';
            if (funding.scope === 'highways') return 'all road spending, more than pavement alone';
            return '';
        }

        // citationHTML links a cited figure's source. The config refuses a URL
        // that is not http(s); the check here covers a site exported by hand.
        /** @param {PvmtCitation} c */
        function citationHTML(c) {
            const text = esc(c.source);
            return /^https?:\/\//.test(c.url)
                ? '<a href="' + esc(c.url) + '" target="_blank" rel="noopener"' + (c.accessed ? ' title="Read ' + esc(c.accessed) + '"' : '') + '>' + text + '</a>'
                : text;
        }

        // sourceItems is a city's citations as list items: where its budget
        // and its starting condition come from. [] when neither is cited.
        /** @param {PvmtForecastEntry | null | undefined} fe @returns {string[]} */
        function sourceItems(fe) {
            if (!fe) return [];
            const items = [];
            const funding = fe.funding;
            if (funding && funding.lines && funding.lines.length > 0) {
                const lines = funding.lines;
                const caveat = budgetCaveat(funding);
                const years = (funding.years || []).map(String);
                items.push('<li>' + (funding.reported ? 'Spending' : 'Budget') + (years.length > 0 ? ' (fiscal ' + years.join('–') + ')' : '') + ': '
                    + lines.map((l) => { return (lines.length > 1 ? fmtMoney(l.amount) + ', ' : '') + citationHTML(l); }).join('; ')
                    + (caveat ? '. It is ' + caveat + '.' : '') + '</li>');
            }
            if (fe.initial_pci_cite) items.push('<li>Condition: ' + citationHTML(fe.initial_pci_cite) + '</li>');
            return items;
        }

        // sourcesHTML is the Financials headline's citations, folded; ''
        // when there are none.
        /** @param {PvmtForecastEntry | null | undefined} fe */
        function sourcesHTML(fe) {
            const items = sourceItems(fe);
            return items.length > 0
                ? '<details class="detail headline-sources" id="headline-sources"><summary>Sources</summary><ul>' + items.join('') + '</ul></details>'
                : '';
        }

        // yourSettingsHTML is the headline's line for controls moved off the
        // city's data: what holding its streets steady would take, and the
        // share its budget would fund, at the Initial PCI, multiplier and
        // tiers on the controls (liveSolvency, which runCustomScenario sets
        // only when they are off the seed). '' otherwise.
        /** @param {any} roads */
        function yourSettingsHTML(roads) {
            if (!liveSolvency || !(liveSolvency.break_even_budget > 0)) return '';
            const be = liveSolvency.break_even_budget;
            let text = 'With your settings, holding the streets steady would take ' + fmtMoney(be) + ' a year';
            if (roads.current_budget > 0) {
                text += roads.current_budget >= be ? ', which today\u2019s budget covers.'
                    : ', of which today\u2019s budget covers ' + fundedShareText(roads.current_budget, be) + '.';
            } else {
                text += '.';
            }
            return '<div class="detail your-settings" id="headline-your-settings">' + text + '</div>';
        }

        // Name the cost basis. At the default 1x this is not a hedge: the model's
        // system output is already loaded-equivalent — bare tiers x the condition
        // spread x the 12-year treatment cycle reproduce Berkeley's cited real
        // hold-steady spend, which is itself a loaded municipal figure. Saying
        // "comparable to a published pavement budget" is the accurate claim, and
        // it is the claim a reader needs in order to use the number.
        //
        // Names the multiplier the headline was priced at, the seed's (what
        // forecast.json was priced at). The calibration claim is made only for
        // a city with a cited budget; without one the page says the costs are
        // the model's.
        /** @param {boolean} hasBudget */
        function costRegimeText(hasBudget) {
            const how = aboutLink('how-the-forecast-works', 'How the forecast works') + '.';
            const mult = FORECAST_SEED && Number(FORECAST_SEED.cost_multiplier);
            if (!Number.isFinite(mult) || mult <= 1) {
                return (hasBudget ? 'Calibrated against real city pavement budgets. ' : 'Costs are the model\u2019s defaults, calibrated against other cities\u2019 budgets. ') + how;
            }
            return 'Figures carry a <strong>' + fmtMultiplier(mult)
                + '\u00d7 cost multiplier</strong> over the calibrated default \u2014 set for this city in <code>forecast.cost_multiplier</code>.';
        }

        // The slider moves the interactive line's basis and the live headline, so
        // keep its label honest while the user drags.
        function renderMultiplierRegimeLabel() {
            const el = document.getElementById('multiplier-value');
            if (!el) return;
            el.title = currentMultiplier() <= 1
                ? 'Calibrated default cost basis'
                : fmtMultiplier(currentMultiplier()) + '\u00d7 the calibrated default cost basis';
        }

        // Render the cohort breakdown from the scope-appropriate forecast
        // baseline. Extracted so selectScope can call it without duplicating
        // the all/city baseline-picking logic.
        /** @param {string} scope */
        function renderCohortFromForecast(scope) {
            if (!forecastData) return;
            const roads = roadsForecast(forecastData);
            const src = roads && ((scope !== 'all' && roads.city_baseline) || roads.baseline);
            renderCohortBreakdown(src && src.final_cohorts);
        }

        // Single fan-out for a scope change. Updates currentScope, the
        // toggle DOM state, the map heatmap, the financials view, and the
        // URL — every other code path (button click, popstate, internal
        // fallback) goes through here so the four views never drift apart.
        // syncScopeToggle marks the scope toggle's button for currentScope.
        function syncScopeToggle() {
            markPressed(queryAll('#scope-toggle button'), b => b.dataset.scope === currentScope);
        }
        /** @param {string} scope @param {{push?: boolean}} [opts] */
        function selectScope(scope, opts) {
            const btn = document.querySelector('#scope-toggle button[data-scope="' + scope + '"]');
            if (!btn) return;
            const push = !opts || opts.push !== false;
            if (push) Router.beforePush(() => applyScope(scope));
            else applyScope(scope);
            if (push) Router.push();
        }
        // applyScope redraws every page for the scope.
        /** @param {string} scope */
        function applyScope(scope) {
            currentScope = scope;
            syncScopeToggle();

            // updateHexGrid refreshes the panel and the Data tab after the
            // blend; with no grid to redraw it returns first, so the Map
            // panel's and Data tab's pavement figures follow the scope here.
            if (map.getSource('hexgrid')) updateHexGrid();
            else refreshCityStats();

            renderFinancialsFromCache();

            // Compare and Aggregate read currentScope through extractMetrics,
            // so they follow the toggle as they follow units and tag filters.
            rerenderTagScopedTabs();

            // Materials is per-city like Financials, so it must follow the scope
            // toggle too — but only when it's the active tab (it re-fetches, unlike
            // the in-memory renderFinancials re-render above).
            reloadMaterialsIfActive();
        }
        queryAll('#scope-toggle button').forEach(btn => {
            btn.addEventListener('click', () => selectScope(/** @type {string} */ (btn.dataset.scope)));
        });

        // disclosure wires btn to open and close panel, a popover: btn
        // toggles it and says so in aria-expanded, and a click outside both,
        // or Escape, closes it (Escape returns focus to btn). isOpen and show
        // read and set the panel's open state. Returns the function that
        // sets both.
        /**
         * @param {HTMLElement} btn @param {HTMLElement} panel
         * @param {() => boolean} isOpen @param {(open: boolean) => void} show
         */
        function disclosure(btn, panel, isOpen, show) {
            /** @param {boolean} open */
            const setOpen = (open) => {
                show(open);
                btn.setAttribute('aria-expanded', open ? 'true' : 'false');
            };
            // Not stopped here: the click has to reach the other
            // disclosures, which close on it.
            btn.addEventListener('click', () => setOpen(!isOpen()));
            document.addEventListener('click', (e) => {
                if (!isOpen()) return;
                // The path as clicked: a control in the panel may have
                // redrawn itself, and what was clicked with it.
                const path = e.composedPath();
                if (path.includes(panel) || path.includes(btn)) return;
                setOpen(false);
            });
            document.addEventListener('keydown', (e) => {
                if (e.key === 'Escape' && isOpen()) {
                    setOpen(false);
                    btn.focus();
                }
            });
            return setOpen;
        }

        // The nav as a sidebar, on a narrow screen. It opens with the focus on
        // the page in view, scrolled to on a short screen. It closes once a
        // page is picked, which takes the focus the sidebar would lose; when
        // the focus moves on to what it covers; on Back or Forward; and when
        // the window is resized past the width that shows its button.
        (function initSidebar() {
            const btn = elementById('nav-btn');
            const nav = elementById('site-nav');
            const isOpen = () => nav.classList.contains('open');
            const setOpen = disclosure(btn, nav, isOpen, (open) => {
                // It slides only when opened or closed, not when a resize
                // turns the row in the bar into a closed sidebar.
                nav.classList.add('slides');
                nav.classList.toggle('open', open);
                if (!open) return;
                const here = queryEl('.tab-btn.active');
                here.focus({ preventScroll: true });
                nav.scrollTop = here.offsetTop - (nav.clientHeight - here.offsetHeight) / 2;
            });
            nav.addEventListener('click', (e) => {
                const picked = e.target instanceof Element && e.target.closest('.tab-btn, .nav-link');
                if (!picked || !isOpen()) return;
                setOpen(false);
                queryEl('.tab-content.active').focus({ preventScroll: true });
            });
            document.addEventListener('focusin', (e) => {
                if (isOpen() && e.target instanceof Node && e.target !== btn && !nav.contains(e.target)) setOpen(false);
            });
            window.addEventListener('popstate', () => {
                if (!isOpen()) return;
                setOpen(false);
                btn.focus({ preventScroll: true });
            });
            window.addEventListener('resize', () => {
                if (isOpen() && getComputedStyle(btn).display === 'none') setOpen(false);
                nav.classList.remove('slides');
            });
        })();

        // The skip link steps over the nav to whichever page is in view. Its
        // href would put a fragment in the address the Router writes.
        elementById('skip-link').addEventListener('click', (e) => {
            e.preventDefault();
            queryEl('.tab-content.active').focus({ preventScroll: true });
        });

        // Gear popover: the reader's preferences (snapshot, theme, units)
        // behind a single settings affordance. A disclosure (button
        // with aria-expanded), not an ARIA menu: it holds form controls, not
        // menu items. Closes on outside click or Escape.
        (function initGearMenu() {
            // The map's Layers list opens the same way.
            for (const [btnId, menuId] of [['gear-btn', 'gear-menu'], ['layers-btn', 'layers-menu']]) {
                const btn = document.getElementById(btnId);
                const menu = document.getElementById(menuId);
                if (btn && menu) disclosure(btn, menu, () => !menu.hidden, (open) => { menu.hidden = !open; });
            }
        })();

        // drawChart draws config on canvas: the one place the page constructs
        // a chart, so every chart gets the registered plugins and theme.
        /** @template {'bar' | 'line'} T @param {HTMLCanvasElement} canvas @param {import('chart.js').ChartConfiguration<T>} config @returns {import('chart.js').Chart} */
        function drawChart(canvas, config) {
            return new Chart(/** @type {CanvasRenderingContext2D} */ (canvas.getContext('2d')), /** @type {any} */ (config));
        }
        // addChartCard draws config in a new card titled title (keyed key) at
        // the end of container, and keeps the chart in list for teardown.
        /** @param {HTMLElement} container @param {import('chart.js').Chart[]} list @param {string} title @param {string} key @param {any} config */
        function addChartCard(container, list, title, key, config) {
            const card = makeChartCard(title, key);
            container.appendChild(card);
            const chart = drawChart(/** @type {HTMLCanvasElement} */ (card.querySelector('canvas')), config);
            list.push(chart);
            return chart;
        }

        // makeChartCard is a chart's card: its title and canvas, the canvas
        // keyed data-chart=key when given, so a test can find the chart.
        /** @param {string} title @param {string} [key] */
        function makeChartCard(title, key) {
            const div = document.createElement('div');
            div.className = 'chart-card';
            const keyAttr = key ? ' data-chart="' + esc(key) + '"' : '';
            div.innerHTML = '<h3>' + esc(title) + '</h3><canvas role="img" aria-label="' + esc(title) + ' chart"' + keyAttr + '></canvas>';
            return div;
        }

        // The forecast seed of the city in view, for the interactive controls:
        // the page's own until fetchFinancials has the city's.
        /** @type {PvmtForecastSeed} */
        let FORECAST_SEED = PVMT_CONFIG.forecast_seed;
        // seedIsCitys reports whether that seed is the city in view's. On a page
        // of many cities the page's own seed adds them all up, so nothing may be
        // simulated from it.
        function seedIsCitys() {
            return forecastSeedReady || CITIES.length === 0;
        }

        let wasmReady = false;
        /** @typedef {{pci: Chart | null, backlog: Chart | null, spending: Chart | null, tier: Chart | null}} ChartRefs */
        /** @type {ChartRefs} */
        let chartRefs = { pci: null, backlog: null, spending: null, tier: null };
        let customActive = false;
        // Set by a caller that will run runCustomScenario() itself immediately
        // after renderFinancials returns, so the renderFinancials wrapper below
        // does not run a second, identical simulation. Each runCustomScenario is
        // TWO WASM sims (the year-1 baseline inside getControlValues plus the
        // result), so the duplicate was four sims per render, not two.
        //
        // The wrapper cannot simply own the re-run instead: it fires INSIDE
        // renderFinancials, before renderFinancialsFromCache has finished
        // the render, so dropping the caller's call would draw the
        // interactive lines against a half-rendered tab.
        let deferCustomScenario = false;

        // The shipped track (min/max/step) of each seeded range input, captured
        // the first time that input is seeded. Every sync restores it before
        // deciding whether this city's seed needs the track widened. Without the
        // restore the widening ACCUMULATES across city switches: a city seeded
        // at 4x leaves max=4 for every city after it, and a city seeded at 0.83
        // leaves a step ladder of 0.83/0.88/.../0.98/1.03 on which the default
        // 1.0 is not reachable at all.
        const shippedTracks = new WeakMap();

        // Whether v lands on the input's step ladder, which starts at its min
        // (HTML: the step base is the min content attribute). Computed with a
        // tolerance because the steps are not binary-exact — (1.33 - 1) / 0.05
        // is 6.6000000000000005, not 6.6. A non-numeric step is step="any",
        // which accepts everything.
        /** @param {number} v @param {number} base @param {number} step @returns {boolean} */
        function isStepAligned(v, base, step) {
            if (!Number.isFinite(step) || step <= 0) return true;
            const n = (v - base) / step;
            return Math.abs(n - Math.round(n)) < 1e-6;
        }

        // The markup carries aria-valuenow alongside the native value, and AT
        // honors the ARIA value over the native one. Nothing kept it in step,
        // so a screen reader read the shipped default (70 / 1x) for the life of
        // the page no matter where the slider actually sat. Call this wherever
        // a slider's value changes: at seed time and on every drag.
        /** @param {HTMLInputElement} slider */
        function syncAriaValueNow(slider) {
            slider.setAttribute('aria-valuenow', slider.value);
        }

        // seedRangeInput sets a range input to a seeded value EXACTLY, and
        // returns the value the control ended up holding.
        //
        // There are two ways a range input silently refuses a value, and both
        // put the interactive line on a different basis from the static export
        // lines drawn on the same chart — the divergence seeding exists to
        // prevent:
        //
        //   - Out of [min,max]: the UA clamps. Config validation is wider than
        //     the markup's track on both sliders (initial_pci is legal down to
        //     0 against a 50 floor; cost_multiplier up to 5 against a 2.5
        //     ceiling), so widen the track to admit the seed rather than
        //     clamping the seed into the track.
        //   - Step-mismatched: the UA rounds to the nearest step-aligned value
        //     (HTML, the Range state's value sanitization algorithm). A legal
        //     cost_multiplier of 1.33 on step=0.05 becomes 1.35 in a browser while
        //     costRegimeText keeps printing "1.33x". jsdom implements the clamp
        //     but NOT the snap, so no amount of reading back .value in a test
        //     can see it — drop to step="any" whenever the seed is off-ladder.
        //
        // step="any" costs this: on a city whose configured multiplier is off the
        // ladder, dragging then yields arbitrary-precision values, and the label
        // (toFixed(2)) can round away up to 0.005x of what the sim prices at.
        // That is the better trade — the alternative silently misprices the
        // SEEDED value for every visitor at page load, and the obvious way to
        // keep a 0.05 ladder while admitting 1.33 is to move min up to 1.03,
        // which makes the default 1.0 unreachable all over again.
        /** @param {HTMLInputElement} slider @param {number} v @returns {number} */
        function seedRangeInput(slider, v) {
            let track = shippedTracks.get(slider);
            if (!track) {
                track = { min: slider.min, max: slider.max, step: slider.step };
                shippedTracks.set(slider, track);
            }
            slider.min = track.min;
            slider.max = track.max;
            slider.step = track.step;

            if (v > parseFloat(slider.max)) slider.max = String(v);
            if (v < parseFloat(slider.min)) slider.min = String(v);
            if (!isStepAligned(v, parseFloat(slider.min), parseFloat(track.step))) slider.step = 'any';

            slider.setAttribute('aria-valuemin', slider.min);
            slider.setAttribute('aria-valuemax', slider.max);
            slider.value = String(v);
            syncAriaValueNow(slider);
            // Read back rather than returning v: the caller labels the control
            // with this, and the label has to say what the control actually
            // holds. If a UA still refuses the value, a visibly wrong label is
            // the bug surfacing, not a second bug on top of it.
            return parseFloat(slider.value);
        }

        // snapToShippedStep puts a slider seeded off its shipped step back on
        // it: seedRangeInput leaves step="any" for an off-step seed, or keeps
        // the step but counts it from a bound it widened to a fractional seed
        // (45.5 makes every stop fractional). The value and the widened bounds
        // are rounded onto the shipped step. The Initial PCI slider calls it on
        // each drag: a fractional initial_pci is shown and simulated exactly,
        // and dragging moves in whole points from there.
        /** @param {HTMLInputElement} slider */
        function snapToShippedStep(slider) {
            const track = shippedTracks.get(slider);
            if (!track) return;
            const step = parseFloat(track.step);
            if (slider.step === track.step && isStepAligned(parseFloat(slider.min), parseFloat(track.min), step)) return;
            const snap = (/** @type {number} */ x) => Math.round(x / step) * step;
            slider.min = String(Math.min(parseFloat(track.min), Math.floor(parseFloat(slider.min) / step) * step));
            slider.max = String(Math.max(parseFloat(track.max), Math.ceil(parseFloat(slider.max) / step) * step));
            const v = snap(parseFloat(slider.value));
            slider.step = track.step;
            slider.value = String(v);
            slider.setAttribute('aria-valuemin', slider.min);
            slider.setAttribute('aria-valuemax', slider.max);
        }

        // Config validation accepts initial_pci anywhere in 0-100 and
        // NormalizeForecast only replaces <=0 or >100, so a city configured at
        // 45 reaches the seed intact — while the markup's track floors at 50.
        // Clamping it started the interactive line, and the End PCI / N-year
        // Spend / N-Year Deficit tiles it overwrites, from a condition the city
        // never configured. Widen, don't clamp — the same call the multiplier
        // slider makes. Like the multiplier slider it always goes through
        // seedRangeInput, which restores the shipped track: a seed with no
        // usable initial_pci falls back to the markup default (seededPCI)
        // rather than keeping the previous city's track and value.
        function syncPCISliderFromSeed() {
            const slider = inputById('pci-slider');
            if (!slider) return;
            const v = seedRangeInput(slider, seededPCI());
            elementById('pci-value').textContent = String(v);
        }
        syncPCISliderFromSeed();

        // Cost multiplier: scales every cost tier. The default is 1.0 — the
        // shipped tiers plus the treatment cycle are already calibrated against
        // real municipal hold-steady spending, so no load is applied on top (see
        // Methodology). Seeded per city from forecast_seed.json so
        // the interactive line prices work the same way the static export lines
        // did — the same reason the treatment cycle is seeded rather than
        // hardcoded. A missing or non-finite value falls back to 1.0 (bare)
        // rather than to the config default, matching the WASM bridge's clamp:
        // if the seed is stale, showing construction-only dollars is recoverable,
        // and showing $0 is not.
        // The markup's 1-2.5 range covers every plausible load stack, but config
        // validation accepts cost_multiplier up to 5, and the seed is the source
        // of truth: see seedRangeInput for why the track is widened (and
        // un-stepped) to admit it rather than the other way round.
        function syncMultiplierSliderFromSeed() {
            const slider = inputById('multiplier-slider');
            if (!slider) return;
            seedRangeInput(slider, seededMultiplier());
            renderMultiplierValue();
        }

        // seededMultiplier is the multiplier the seed prices at (see above).
        function seededMultiplier() {
            const seeded = FORECAST_SEED && Number(FORECAST_SEED.cost_multiplier);
            return Number.isFinite(seeded) && seeded > 0 ? seeded : 1;
        }

        function renderMultiplierValue() {
            const slider = inputById('multiplier-slider');
            if (!slider) return;
            elementById('multiplier-value').textContent =
                fmtMultiplier(parseFloat(slider.value)) + '\u00d7';
        }

        // currentMultiplier is what getControlValues ships to the WASM bridge.
        function currentMultiplier() {
            const slider = inputById('multiplier-slider');
            const v = slider ? parseFloat(slider.value) : NaN;
            return Number.isFinite(v) && v > 0 ? v : 1;
        }
        syncMultiplierSliderFromSeed();

        /** @param {number} v */
        function roundCents(v) { return Math.round(v * 100) / 100; }

        // validateTierInputs checks the Advanced-options tier table before it
        // reaches the simulator, against the bounds the simulator enforces
        // (forecast.Inputs.Validate): finite numbers, a cost above zero, PCI
        // bounds in 0-100 with min below max, and no two tiers covering the
        // same PCI. Invalid fields are marked and the reasons shown next to
        // the table, in the units on screen; it returns false so the sim is
        // not run on them, and a bad value never surfaces as the page-level
        // error banner.
        function validateTierInputs() {
            /** @type {string[]} */
            const errs = [];
            /** @type {{name: string, lo: number, hi: number, el: HTMLInputElement}[]} */
            const ranges = [];
            queryAll('#tier-inputs input').forEach(el => el.removeAttribute('aria-invalid'));
            (FORECAST_SEED.cost_tiers || []).forEach((t, i) => {
                const name = capitalize(t.label || 'Tier ' + (i + 1));
                const get = (/** @type {string} */ field) => queryInput('[data-tier="' + i + '"][data-field="' + field + '"]');
                const minEl = get('min_pci'), maxEl = get('max_pci'), costEl = get('cost_per_sqm');
                if (!minEl || !maxEl || !costEl) return;
                const bad = (/** @type {HTMLInputElement} */ el, /** @type {string} */ msg) => { el.setAttribute('aria-invalid', 'true'); errs.push(name + ': ' + msg); };
                const min = parseFloat(minEl.value), max = parseFloat(maxEl.value), cost = parseFloat(costEl.value);
                if (costEl.value !== '' && !(Number.isFinite(cost) && cost > 0)) bad(costEl, 'cost must be more than $0/' + areaUnit());
                const minOK = minEl.value === '' || (Number.isFinite(min) && min >= 0 && min <= 100);
                const maxOK = maxEl.value === '' || (Number.isFinite(max) && max >= 0 && max <= 100);
                if (!minOK) bad(minEl, 'minimum PCI must be between 0 and 100');
                if (!maxOK) bad(maxEl, 'maximum PCI must be between 0 and 100');
                if (!minOK || !maxOK) return;
                const lo = minEl.value === '' ? t.min_pci : min;
                const hi = maxEl.value === '' ? t.max_pci : (max >= 100 ? Math.max(100, t.max_pci) : max);
                if (lo >= hi) { bad(minEl, 'minimum PCI must be below its maximum'); return; }
                ranges.push({ name, lo, hi, el: minEl });
            });
            ranges.sort((a, b) => a.lo - b.lo);
            for (let k = 1; k < ranges.length; k++) {
                if (ranges[k].lo < ranges[k - 1].hi) {
                    ranges[k].el.setAttribute('aria-invalid', 'true');
                    errs.push(ranges[k - 1].name + ' and ' + ranges[k].name + ' overlap (PCI ' + ranges[k].lo + '\u2013' + Math.min(100, ranges[k - 1].hi) + ')');
                }
            }
            const box = document.getElementById('tier-errors');
            if (box) {
                box.hidden = errs.length === 0;
                box.textContent = errs.length ? 'Not run: ' + errs.join('; ') + '.' : '';
            }
            markForecastStale(errs.length > 0);
            return errs.length === 0;
        }

        // markForecastStale dims the figures the interactive forecast draws on
        // Forecast and Summary. While the tier inputs are invalid it is not
        // run, so they still show the last valid run: dim them, and say why,
        // on Summary in a line of its own, since the inputs are not there. The list
        // is inline, not a const: loadFinancials calls this during boot,
        // before a const declared here would be initialized.
        /** @param {boolean} stale */
        function markForecastStale(stale) {
            elementById('summary-stale').hidden = !stale;
            ['solvency-headline', 'headlines', 'cohort-section', 'charts', 'summary-tiles', 'whatif-what', 'summary-what'].forEach(id => {
                const el = document.getElementById(id);
                if (!el) return;
                el.classList.toggle('forecast-stale', stale);
                if (stale) el.setAttribute('title', 'Not updated: fix the cost tiers under Advanced options');
                else el.removeAttribute('title');
            });
        }

        function rebuildTierInputs() {
            const tierDiv = elementById('tier-inputs');
            tierDiv.innerHTML = '';
            (FORECAST_SEED.cost_tiers || []).forEach((t, i) => {
                const row = document.createElement('div');
                row.className = 'tier-row';
                // cost_per_sqm is stored/simulated in $/sq m (metric internal); show
                // it in the live unit so the value and its label agree. runCustomScenario
                // converts the entered value back to $/sq m before it reaches the sim.
                // data-sqm carries the canonical $/sq m alongside the displayed value so
                // a units toggle can re-derive the display from it exactly (see
                // syncTierCostInputsToUnits) instead of rounding the visible number.
                //
                // The shown cost is rounded to cents; the sim reads data-sqm, so
                // rounding never moves the numbers. The open top bound (max_pci
                // 101, an internal sentinel so PCI 100 falls inside) shows as 100
                // and reads back as the seed's own top.
                const costDisplay = costPerAreaToDisplay(t.cost_per_sqm);
                const name = esc(capitalize(t.label || 'Tier ' + (i+1)));
                row.innerHTML =
                    '<span>' + name + '</span>' +
                    '<input type="number" data-tier="' + i + '" data-field="min_pci" value="' + t.min_pci + '" step="1" min="0" max="100" aria-label="' + name + ' minimum PCI">' +
                    '<input type="number" data-tier="' + i + '" data-field="max_pci" value="' + Math.min(100, t.max_pci) + '" step="1" min="0" max="100" aria-label="' + name + ' maximum PCI">' +
                    '<input type="number" data-tier="' + i + '" data-field="cost_per_sqm" data-sqm="' + t.cost_per_sqm + '" value="' + roundCents(costDisplay) + '" step="0.01" min="0" aria-label="' + name + ' cost per ' + areaUnit() + '">';
                tierDiv.appendChild(row);
            });
            // Label the cost column header with the live unit (the input values are
            // shown in $/<live area unit>, converted back to $/sq m on read).
            elementById('tier-cost-th').textContent = '$/' + areaUnit();
            queryAll('#tier-inputs input').forEach(el => {
                const inp = /** @type {HTMLInputElement} */ (el);
                if (inp.dataset.field === 'cost_per_sqm') {
                    // Keep data-sqm in step with what the user types, in the same
                    // $/sq m basis getControlValues converts to.
                    inp.addEventListener('input', () => {
                        const v = parseFloat(inp.value);
                        if (Number.isFinite(v)) {
                            inp.dataset.sqm = String(costPerAreaFromDisplay(v));
                        }
                    });
                }
                inp.addEventListener('input', () => {
                    refreshFinancials();
                    Router.replaceSoon();
                });
                // A typed value is committed on blur or Enter.
                inp.addEventListener('change', () => Router.flushSoon());
            });
        }

        function onWasmReady() {
            wasmReady = true;
            if (seedIsCitys()) elementById('forecast-controls').classList.add('visible');
            // Run the first simulation, which fills the cohort table. The
            // reference lines came from scenarios.json until now, which covers
            // parking and sidewalks too and knows nothing of a link's
            // settings, so they are redrawn with it.
            if (scenarioData && forecastSeedReady) renderFinancialsFromCache();
            else runCustomScenario();
            // Populate tier inputs from the fallback seed when this city's has
            // not landed: once it has, loadFinancials built them, with any
            // linked tier costs, and a rebuild would drop those.
            if (!forecastSeedReady) rebuildTierInputs();
            // Materials drew the exported set (all asphalt) while it waited:
            // redraw it over the streets.
            reloadMaterialsIfActive();
        }

        // seedCohortsFor is the seed's cohorts of one resource type for a
        // scope (PvmtCommon.scopeCohorts's rule).
        /** @param {string} type @param {string} scope */
        function seedCohortsFor(type, scope) {
            return PvmtCommon.scopeCohorts(FORECAST_SEED, scope).filter(c => c.resource_type === type);
        }

        // seedTypes is the resource types the seed has cohorts for, in seed order.
        function seedTypes() {
            return Array.from(new Set((FORECAST_SEED.cohorts || []).concat(FORECAST_SEED.city_cohorts || []).map(c => c.resource_type)));
        }

        function activeScopeName() {
            const activeScope = queryEl('#scope-toggle button.active');
            return activeScope ? /** @type {string} */ (activeScope.dataset.scope) : 'city';
        }

        // scopeSeedCohorts is the seed cohorts of the active scope, resource
        // by resource (seedCohortsFor): the network the budget slider simulates.
        function scopeSeedCohorts() {
            const scope = activeScopeName();
            return seedTypes().flatMap(t => seedCohortsFor(t, scope));
        }

        // headlineRoadCohorts is the roads the solvency headline prices: the
        // city scope's, whatever the scope toggle says, because the cited
        // budget it is measured against pays for city-maintained streets.
        function headlineRoadCohorts() {
            return seedCohortsFor('roads', 'city');
        }

        // sliderRoadsAreWider reports that the slider's streets are every
        // jurisdiction's while the headline's are the city's own, so the two
        // hold-steady budgets on the page are different figures and the
        // slider's must say so (renderBudgetSlider).
        function sliderRoadsAreWider() {
            return activeScopeName() === 'all' &&
                (FORECAST_SEED.city_cohorts || []).some(c => c.resource_type === 'roads');
        }

        // seedHasOtherTypes reports whether this city's seed covers more than
        // the forecast's streets, so scenarios.json's reference set (every
        // resource) must be re-simulated over the streets alone.
        function seedHasOtherTypes() {
            return scopeSeedCohorts().some(c => !FORECAST_TYPES.includes(c.resource_type));
        }

        // referenceCache memoizes the re-simulated reference lines (see
        // financialScenarios) by their inputs.
        /** @type {{key: string, value: PvmtScenarioResult[] | null}} */
        const referenceCache = { key: '', value: null };

        // seededSettings is the city's own Initial PCI, cost multiplier and
        // cost tiers, whatever the controls say.
        function seededSettings() {
            return {
                initial_pci: FORECAST_SEED.initial_pci,
                cost_tiers: FORECAST_SEED.cost_tiers || [],
                cost_multiplier: Number(FORECAST_SEED.cost_multiplier) > 0 ? Number(FORECAST_SEED.cost_multiplier) : 1,
            };
        }

        // referenceSettings is the Initial PCI, cost multiplier and cost tiers
        // the reference lines are simulated at: the controls', so Full
        // Funding and Do Nothing start where Today's budget does, once the
        // controls describe this city (forecastSeedReady) and the tiers are
        // valid; else the seed's.
        function referenceSettings() {
            const seeded = seededSettings();
            if (!forecastSeedReady || !validateTierInputs()) return { settings: seeded, seededSettings: seeded, seeded: true };
            const pci = parseFloat(inputById('pci-slider').value);
            const settings = {
                initial_pci: Number.isFinite(pci) ? pci : seeded.initial_pci,
                cost_tiers: readTierInputs(),
                cost_multiplier: currentMultiplier(),
            };
            // Compared value by value: a seed tier may carry fields the
            // inputs do not, and a value read back may differ by float noise.
            const same = (/** @type {number} */ a, /** @type {number} */ b) => Math.abs(Number(a) - Number(b)) < 1e-9;
            const tiersSame = settings.cost_tiers.length === seeded.cost_tiers.length && settings.cost_tiers.every((t, i) => {
                const o = seeded.cost_tiers[i];
                return same(t.min_pci, o.min_pci) && same(t.max_pci, o.max_pci) && same(t.cost_per_sqm, o.cost_per_sqm);
            });
            return { settings: settings, seededSettings: seeded,
                seeded: same(settings.initial_pci, seeded.initial_pci) && same(settings.cost_multiplier, seeded.cost_multiplier) && tiersSame };
        }

        // seedInput is a simulator input for cohorts at the seed's own growth,
        // horizon and treatment cycle. at gives the rest: the condition, the
        // costs and the budget.
        /** @param {PvmtSimInput['cohorts']} cohorts @param {Pick<PvmtSimInput, 'initial_pci' | 'cost_tiers' | 'cost_multiplier'> & Partial<PvmtSimInput>} at @returns {PvmtSimInput} */
        function seedInput(cohorts, at) {
            return Object.assign({
                area: (cohorts || []).reduce((sum, c) => sum + (c.area || 0), 0),
                decay_rate: FORECAST_SEED.decay_rate,
                growth_rate: FORECAST_SEED.growth_rate,
                horizon_years: FORECAST_SEED.horizon_years,
                treatment_cycle_years: FORECAST_SEED.treatment_cycle_years,
                annual_budget: 0,
                strategy: DEFAULT_STRATEGY,
                cohorts: cohorts,
            }, at);
        }

        // financialScenarios is the reference set (baseline and funding levels)
        // the Financials charts draw for `scope`. scenarios.json covers every
        // resource at the seeded settings. The set is re-simulated over the
        // streets alone when the city has parking or sidewalks, and at the
        // controls' Initial PCI, multiplier and tiers when they are off the
        // seed (referenceSettings), so the reference lines answer the same
        // question as the interactive ones. Without the simulator or this
        // city's seed, the exported set stands in.
        /** @param {string} scope */
        function financialScenarios(scope) {
            const exported = scenariosForScope(/** @type {PvmtScenarios} */ (scenarioData), scope);
            if (!exported || !wasmReady || !forecastSeedReady) return exported;
            const ref = referenceSettings();
            if (ref.seeded && !seedHasOtherTypes()) return exported;
            const cohorts = scopeSeedCohorts().filter(c => FORECAST_TYPES.includes(c.resource_type));
            if (cohorts.length === 0) return exported;
            const input = seedInput(cohorts, { ...ref.settings, scenarios: true });
            const key = JSON.stringify(input);
            if (key !== referenceCache.key) {
                const r = safeSimulate(input);
                referenceCache.key = key;
                referenceCache.value = r && r.scenarios && r.scenarios.length ? r.scenarios : null;
            }
            return referenceCache.value || exported;
        }

        // readTierInputs reads the cost tiers from the Advanced-options inputs,
        // falling back to the seed field by field.
        function readTierInputs() {
            return (FORECAST_SEED.cost_tiers || []).map((t, i) => {
                const minInput = queryInput('[data-tier="' + i + '"][data-field="min_pci"]');
                const maxInput = queryInput('[data-tier="' + i + '"][data-field="max_pci"]');
                const costInput = queryInput('[data-tier="' + i + '"][data-field="cost_per_sqm"]');
                // A cleared input yields parseFloat('') === NaN, which serializes
                // to JSON null and zeroes the tier in the WASM sim. Fall back to
                // the seed value whenever the parse isn't a finite number.
                const minV = minInput ? parseFloat(minInput.value) : NaN;
                const maxRaw = maxInput ? parseFloat(maxInput.value) : NaN;
                // 100 is shown for the open top bound; reading it back keeps the
                // seed's own top (the 101 sentinel, where it uses one).
                const maxV = maxRaw >= 100 ? Math.max(100, t.max_pci) : maxRaw;
                // The cost is read from data-sqm, the exact $/sq m the input
                // stands for (the sim's and the static lines' unit), kept in
                // step with typing; the shown value is rounded to cents, so
                // re-parsing it would move the custom line off the seed. A
                // cleared box falls back to the seed below.
                const costV = (costInput && costInput.value !== '') ? parseFloat(costInput.dataset.sqm || '') : NaN;
                return {
                    min_pci: Number.isFinite(minV) ? minV : t.min_pci,
                    max_pci: Number.isFinite(maxV) ? maxV : t.max_pci,
                    cost_per_sqm: Number.isFinite(costV) ? costV : t.cost_per_sqm,
                    label: t.label
                };
            });
        }

        // seededPCI is the Initial PCI the slider is seeded at: the seed's,
        // exactly as configured (a fractional one included, so the live
        // forecast starts where forecast.json and Compare do), else (no seed
        // yet, or one without a usable initial_pci) the markup's.
        function seededPCI() {
            return FORECAST_SEED && typeof FORECAST_SEED.initial_pci === 'number' && Number.isFinite(FORECAST_SEED.initial_pci)
                ? FORECAST_SEED.initial_pci
                : parseFloat(inputById('pci-slider').defaultValue);
        }

        // currentModel is the model settings on the controls, each null where
        // it is the seed's (see pendingModel). Tiers that do not validate are
        // not a setting to keep or link to.
        /** @returns {ModelSettings} */
        function currentModel() {
            const pci = parseFloat(inputById('pci-slider').value);
            const cost = currentMultiplier();
            const seedTiers = FORECAST_SEED.cost_tiers || [];
            const tiers = readTierInputs().map(t => ({ min_pci: t.min_pci, max_pci: t.max_pci, cost_per_sqm: t.cost_per_sqm }));
            const tiersSeeded = tiers.every((t, i) => t.min_pci === seedTiers[i].min_pci &&
                t.max_pci === seedTiers[i].max_pci && t.cost_per_sqm === seedTiers[i].cost_per_sqm);
            return {
                strategy: currentStrategy !== DEFAULT_STRATEGY ? currentStrategy : null,
                pci: pci !== seededPCI() ? pci : null,
                cost: Math.abs(cost - seededMultiplier()) > 1e-9 ? cost : null,
                tiers: tiersSeeded || !validateTierInputs() ? null : tiers,
            };
        }

        // applyModel resets the controls to the seed and puts m's settings over
        // it. Linked tiers are applied only when there are as many as the seed
        // has, since each input row is one of the seed's tiers.
        /** @param {ModelSettings} m */
        function applyModel(m) {
            syncPCISliderFromSeed();
            syncMultiplierSliderFromSeed();
            rebuildTierInputs();
            setStrategy(m.strategy || DEFAULT_STRATEGY);
            if (m.pci != null) {
                elementById('pci-value').textContent = String(seedRangeInput(inputById('pci-slider'), m.pci));
            }
            if (m.cost != null) {
                seedRangeInput(inputById('multiplier-slider'), m.cost);
                renderMultiplierValue();
            }
            renderMultiplierRegimeLabel();
            const seedTiers = FORECAST_SEED.cost_tiers || [];
            if (m.tiers && m.tiers.length === seedTiers.length) {
                m.tiers.forEach((t, i) => {
                    const get = (/** @type {string} */ field) => queryInput('[data-tier="' + i + '"][data-field="' + field + '"]');
                    const minEl = get('min_pci'), maxEl = get('max_pci'), costEl = get('cost_per_sqm');
                    if (!minEl || !maxEl || !costEl) return;
                    minEl.value = String(t.min_pci);
                    maxEl.value = String(Math.min(100, t.max_pci));
                    costEl.dataset.sqm = String(t.cost_per_sqm);
                    costEl.value = String(roundCents(costPerAreaToDisplay(t.cost_per_sqm)));
                });
            }
            // Linked settings that live under Advanced options open it, so
            // what moved the figures is on screen.
            if (m.pci != null || m.cost != null || m.tiers) {
                /** @type {HTMLDetailsElement} */ (elementById('advanced-controls')).open = true;
            }
        }

        // setStrategy selects a repair strategy and its button.
        /** @param {string} strategy */
        function setStrategy(strategy) {
            currentStrategy = strategy;
            markPressed(queryAll('#strategy-buttons button'), b => b.dataset.strategy === strategy);
        }

        // getControlValues is the simulator input the controls describe, null
        // for a scope with pavement but no streets, which has no forecast.
        /** @returns {PvmtSimInput | null} */
        function getControlValues() {
            const initialPCI = parseFloat(inputById('pci-slider').value);

            // Read tier values from inputs (advanced), fallback to seed
            const tiers = readTierInputs();

            // Area/cohorts for the active scope: city-scoped data by default,
            // all-jurisdiction data when scope === 'all'.
            const scope = activeScopeName();
            const area = (scope === 'all' || !FORECAST_SEED.city_maintained_area)
                ? FORECAST_SEED.maintained_area
                : FORECAST_SEED.city_maintained_area;
            // Simulate the streets only (the cohort filter computeLiveSolvency
            // applies for the headline). The bridge reads `area` only when
            // there are no cohorts (a fresh DB).
            const every = scopeSeedCohorts();
            const seedCohorts = every.filter(c => FORECAST_TYPES.includes(c.resource_type));
            if (every.length > 0 && seedCohorts.length === 0) return null;

            return seedInput(seedCohorts, {
                area: area,
                initial_pci: initialPCI,
                cost_tiers: tiers,
                cost_multiplier: currentMultiplier(),
                annual_budget: budgetDollars,
                strategy: currentStrategy,
            });
        }

        // memoSolvency runs a solvency probe of input through the bridge (the
        // worst-first hold-steady budget, plus the insolvency year at
        // input.annual_budget) and caches the last answer, so a budget drag that
        // leaves the probe unchanged costs no bisection.
        /** @param {SolvencyCache} cache @param {PvmtSimInput} probe */
        function memoSolvency(cache, probe) {
            const key = JSON.stringify(probe);
            if (key !== cache.key) {
                cache.key = key;
                cache.value = /** @type {PvmtSolvencyOutput | null} */ (safeSimulate(Object.assign({}, probe, { solvency: true })));
            }
            return cache.value;
        }
        /** @typedef {{key: string, value: PvmtSolvencyOutput | null}} SolvencyCache */
        /** @type {SolvencyCache} */
        const holdCache = { key: '', value: null };
        /** @type {SolvencyCache} */
        const headlineCache = { key: '', value: null };
        /** @type {SolvencyCache} */
        const everyOwnerCache = { key: '', value: null };

        // holdSteadyBudget is the budget that holds the network the slider
        // simulates (the seeded cohorts of the active scope) steady at the live
        // settings: the slider's "Hold steady" anchor.
        /** @param {PvmtSimInput} input @param {SolvencyCache} [cache] */
        function holdSteadyBudget(input, cache) {
            const r = memoSolvency(cache || holdCache, Object.assign({}, input, { annual_budget: 0, strategy: DEFAULT_STRATEGY }));
            return r && r.break_even_budget > 0 ? r.break_even_budget : 0;
        }

        // everyOwnerHold is the budget that holds every owner's streets steady
        // at the city's own settings, as the headline prices the city's own
        // streets: whatever the controls say, and whether or not they are valid.
        function everyOwnerHold() {
            if (!wasmReady || !seedIsCitys()) return 0;
            const streets = scopeSeedCohorts().filter(c => FORECAST_TYPES.includes(c.resource_type));
            return holdSteadyBudget(seedInput(streets, seededSettings()), everyOwnerCache);
        }

        // todayBudget is the city's cited annual street budget, 0 when none.
        function todayBudget() {
            return citedBudget(forecastData);
        }

        // liveSolvency recomputes the roads-only solvency headline at the live
        // settings: the same cohorts, horizon and budget
        // forecast.json's roads entry used, so it reproduces the exported figures
        // at the seeded settings and follows Initial PCI, the cost multiplier and
        // the tiers when they move. null when there is no roads forecast.
        /** @param {PvmtSimInput} input */
        function computeLiveSolvency(input) {
            const roads = roadsForecast(forecastData);
            const cohorts = headlineRoadCohorts();
            if (!roads || cohorts.length === 0) return null;
            const current = citedBudget(forecastData);
            const r = memoSolvency(headlineCache, Object.assign({}, input, {
                cohorts: cohorts,
                area: cohorts.reduce((sum, c) => sum + (c.area || 0), 0),
                annual_budget: current,
                strategy: DEFAULT_STRATEGY,
            }));
            if (!r || !(r.break_even_budget > 0)) return null;
            return {
                break_even_budget: r.break_even_budget,
                current_budget: current,
                tipping_point_year: current > 0 && r.tipping_point_year ? r.tipping_point_year : null,
            };
        }

        // defaultBudget is where the budget control starts, and what its reset
        // goes back to: the city's cited budget, else hold steady.
        /** @param {number} today @param {number} hold */
        function defaultBudget(today, hold) { return today > 0 ? today : hold; }

        // applyBudget settles the interactive budget for this run: follows the
        // default until the reader sets one (slider, anchor or ?budget=), then
        // re-ranges the slider and its anchors around it. Returns the dollars to
        // simulate. resetBudget (boot, city switch, back/forward) owns the
        // per-city reset; the guard here only covers a path that skipped it.
        /** @param {PvmtSimInput} input */
        function applyBudget(input) {
            const today = todayBudget();
            const hold = holdSteadyBudget(input);
            if (budgetCity !== DATA_PREFIX) resetBudget(null);
            if (!budgetUserSet) budgetDollars = defaultBudget(today, hold);
            const cap = BUDGET_MAX_ANCHOR_MULT * Math.max(today, hold);
            if (budgetUserSet && cap > 0 && budgetDollars > cap) {
                // Clamp a linked budget, and say so in the address bar.
                budgetDollars = cap;
                Router.replace();
            }
            renderBudgetSlider(today, hold);
            return budgetDollars;
        }

        // The budget slider's track is a percentage of the hold-steady budget,
        // in tenths of a percent: 0 to 150%, with Hold steady always at the same
        // place (two-thirds along) and a notch every 25%. Every cited city spends
        // well under hold steady (31-80% in docs/validation.md), so 150% leaves
        // room to explore catching up without wasting the track. The budget
        // itself stays in dollars (budgetDollars, ?budget=); the range only
        // grows, in 25% steps, to fit a cited or linked budget beyond 150%.
        // budgetScale converts between the two for the input handler.
        const BUDGET_TOP_PCT = 1.5;
        const BUDGET_NOTCH_PCT = 0.25;
        const BUDGET_MAX_NOTCHES = 40;
        /** @type {{base: number, top: number}} */
        let budgetScale = { base: 1, top: BUDGET_TOP_PCT };
        // budgetSnaps is today's budget and hold steady in dollars: a drag that
        // ends within BUDGET_SNAP of one lands on it exactly. (A <datalist>
        // would snap natively, but Chromium draws its own ticks off our
        // notches and Firefox/Safari don't snap at all.)
        /** @type {number[]} */
        let budgetSnaps = [];
        const BUDGET_SNAP = 0.015;
        // Under the keyboard only the position that stands for an anchor is
        // it, or a key press next to one would be pulled back.
        const BUDGET_KEY_SNAP = 0.0005;
        let budgetSnap = BUDGET_SNAP;

        // tidyBudget rounds a budget to a step four significant figures below
        // the hold-steady budget: up, so 25% along the track is never read out
        // as 24% (fundedShareText).
        /** @param {number} dollars */
        function tidyBudget(dollars) {
            const step = Math.pow(10, Math.floor(Math.log10(budgetScale.base)) - 3);
            return step > 0 && Number.isFinite(step) ? Math.ceil(dollars / step - 1e-6) * step : dollars;
        }

        // nextPercentBudget is the budget a whole percent up or down from the
        // share of hold steady shown. Hold steady is its own 100%, and today's
        // budget its percent where it is that percent to a slider step, so
        // the keys that leave one come back to it.
        /** @param {number} by 1 or -1 */
        function nextPercentBudget(by) {
            const { base, top } = budgetScale;
            const pct = Math.max(0, Math.min(100 * top, parseInt(fundedShareText(budgetDollars, base), 10) + by));
            if (pct === 100) return base;
            const dollars = base * pct / 100;
            const today = todayBudget();
            if (Math.abs(today - dollars) <= BUDGET_KEY_SNAP * base && fundedShareText(today, base) === pct + '%') return today;
            return tidyBudget(dollars);
        }

        // budgetFromSlider is the dollars at a slider position, tidied
        // (tidyBudget) unless it is one of budgetSnaps.
        /** @param {number} permille */
        function budgetFromSlider(permille) {
            const dollars = budgetScale.base * permille / 1000;
            for (const v of budgetSnaps) {
                if (Math.abs(dollars - v) <= budgetSnap * budgetScale.base) return v;
            }
            return tidyBudget(dollars);
        }

        /** @param {number} today @param {number} hold */
        function renderBudgetSlider(today, hold) {
            const slider = inputById('budget-slider');
            const base = hold > 0 ? hold : (today > 0 ? today : Math.max(budgetDollars, 1));
            // Grow past 150% only for a budget beyond it, to the next notch. The
            // 1% slack absorbs the tidy rounding at the top end, so a drag to the
            // end can't widen the range under the pointer.
            const need = Math.max(BUDGET_TOP_PCT, today / base, budgetDollars / base);
            const top = Math.ceil(need / BUDGET_NOTCH_PCT - 0.01) * BUDGET_NOTCH_PCT;
            budgetScale = { base: base, top: top };
            slider.max = String(Math.round(top * 1000));
            slider.step = '1';
            slider.value = String(Math.round(1000 * budgetDollars / base));
            slider.setAttribute('aria-valuemax', slider.max);
            syncAriaValueNow(slider);
            // The thumb against the % notches shows the share of hold steady;
            // a screen reader hears it with the dollars.
            slider.setAttribute('aria-valuetext', fmtMoney(budgetDollars) + ' a year' +
                (hold > 0 ? ', ' + coverageText(budgetDollars, hold) + ' hold-steady' : ''));
            elementById('budget-value').textContent = fmtMoney(budgetDollars) + '/yr';
            // Name the network when it isn't the headline's (city-maintained
            // streets), so this hold-steady budget can't be read as the one
            // the headline quotes: other resource types, or every
            // jurisdiction's streets under the all-jurisdiction scope.
            elementById('budget-share').textContent = sliderRoadsAreWider() ? 'for every owner’s streets' : '';

            budgetSnaps = [today, hold].filter(v => v > 0);

            // Notches, in % of hold steady; each names its dollars on hover.
            // Without a hold-steady budget the percentages mean nothing: hide.
            const scale = elementById('budget-scale');
            scale.hidden = !(hold > 0);
            queryAll('.budget-notch', scale).forEach(n => n.remove());
            const at = (/** @type {number} */ f) => 'calc(var(--thumb) / 2 + (100% - var(--thumb)) * ' + (f / top) + ')';
            // At most BUDGET_MAX_NOTCHES ticks: a wider range ticks every whole
            // multiple of 25% that keeps it under the cap.
            const notchPct = BUDGET_NOTCH_PCT * Math.max(1, Math.ceil(top / BUDGET_NOTCH_PCT / BUDGET_MAX_NOTCHES));
            const count = Math.round(top / notchPct);
            // A range grown past 150% keeps every tick but labels fewer of them
            // (about seven), always the ends and 100%, so phones don't crowd.
            const every = Math.ceil(count / 6);
            const holdIdx = Math.round(1 / notchPct);
            for (let i = 0; i <= count; i++) {
                const f = i * notchPct;
                const n = document.createElement('span');
                // Labeled: the ends, 100%, and every `every`-th notch that
                // isn't crowding the end label or 100%'s.
                const hold100 = i === holdIdx && Math.abs(f - 1) < 1e-9;
                const quiet = !(i === 0 || i === count || hold100) &&
                    (i % every !== 0 || count - i < every || Math.abs(i - holdIdx) < every);
                n.className = 'budget-notch' + (i === 0 ? ' first' : '') + (i === count ? ' last' : '') + (hold100 ? ' hold' : '') + (quiet ? ' quiet' : '');
                n.style.left = i === 0 ? '0' : (i === count ? '100%' : at(f));
                // 100% is labeled by the hold-steady button (its dollars).
                n.textContent = hold100 ? '' : Math.round(f * 100) + '%';
                n.title = fmtMoney(f * base) + '/yr';
                n.setAttribute('aria-hidden', 'true');
                scale.appendChild(n);
            }
            const holdBtn = buttonById('budget-hold');
            holdBtn.hidden = !(hold > 0);
            holdBtn.dataset.budget = String(hold);
            holdBtn.style.left = at(1);
            queryEl('.num', holdBtn).textContent = fmtMoney(hold);
            holdBtn.setAttribute('aria-label', 'Hold steady, ' + fmtMoney(hold) + ' a year');
            const todayBtn = buttonById('budget-today');
            todayBtn.hidden = !(today > 0);
            todayBtn.dataset.budget = String(today);
            queryEl('.num', todayBtn).textContent = fmtMoney(today);
            // Twice today's budget is the question a resident asks first.
            const doubleBtn = buttonById('budget-double');
            doubleBtn.hidden = !(today > 0);
            doubleBtn.dataset.budget = String(2 * today);
            doubleBtn.title = 'Set the budget to ' + fmtMoney(2 * today) + ' a year, twice today’s';
            elementById('budget-scale-note').hidden = !(hold > 0);
            // Summary's budget control is the same budget on the same scale.
            const mirror = inputById('summary-budget');
            mirror.max = slider.max;
            mirror.value = slider.value;
            for (const a of ['aria-valuemax', 'aria-valuenow', 'aria-valuetext']) mirror.setAttribute(a, slider.getAttribute(a) || '');
            elementById('summary-budget-value').textContent = fmtMoney(budgetDollars) + '/yr';
            queryAll('#summary-whatif [data-budget-from]').forEach(b => {
                const from = buttonById(/** @type {string} */ (b.dataset.budgetFrom));
                b.hidden = from.hidden;
                b.dataset.budget = from.dataset.budget;
                b.setAttribute('aria-pressed', String(Math.abs(budgetDollars - Number(from.dataset.budget)) < 1));
            });
            budgetAnchors = { today: today, hold: hold };
        }

        // drawnReference is the reference set the Financials charts were last
        // drawn with (financialScenarios' result), so refreshFinancials can
        // tell when a control change moved the reference lines.
        let drawnReference = /** @type {any} */ (null);

        // refreshFinancials follows a change to the Initial PCI, multiplier or
        // tiers: the charts are redrawn when the reference lines moved with
        // it, else only the interactive lines and tiles are.
        function refreshFinancials() {
            if (scenarioData && wasmReady && forecastSeedReady && financialScenarios(currentScope) !== drawnReference) {
                renderFinancialsFromCache();
                return;
            }
            runCustomScenario();
        }

        // noStreetsHid are the sections of this city's last run that a scope
        // with no streets hid. They return, dimmed, with a scope that has
        // some while the tiers are invalid and nothing new is run.
        /** @type {HTMLElement[]} */
        let noStreetsHid = [];

        // validTiers are the cost tiers of this city's last run, null before
        // the first.
        /** @type {PvmtSimInput['cost_tiers'] | null} */
        let validTiers = null;

        function runCustomScenario() {
            if (!wasmReady || !seedIsCitys()) return;
            const valid = validateTierInputs();
            const input = getControlValues();
            if (!input) {
                for (const id of ['headlines', 'summary-whatif', 'whatif-section', 'cohort-section']) {
                    const el = elementById(id);
                    if (!el.hidden) noStreetsHid.push(el);
                    el.hidden = true;
                }
                return;
            }
            if (valid) {
                validTiers = input.cost_tiers;
                noStreetsHid = []; // the run shows its own
            } else input.cost_tiers = validTiers || seededSettings().cost_tiers;
            input.annual_budget = applyBudget(input);
            if (!valid) {
                for (const el of noStreetsHid.splice(0)) el.hidden = false;
                // No forecast is run, but the budget keeps up with the
                // controls and the scope, at the last tiers that were valid.
                const today = sliderRoadsAreWider() ? 0 : todayBudget();
                renderWhatIfHead(today > 0 && isWhatIf(today), today > 0);
                return;
            }
            // The headline is priced at the city's own settings, whatever the
            // controls say; the "with your settings" line at the controls',
            // only once they are off the city's data.
            const ref = referenceSettings();
            headlineSolvency = computeLiveSolvency(Object.assign({}, input, ref.seededSettings));
            liveSolvency = ref.seeded ? null : computeLiveSolvency(input);
            renderSolvencyHeadline();

            // The status quo runs at the city's cited budget, worst-first, at
            // the same Initial PCI, multiplier and tiers as the what-if: those
            // are assumptions about the city, which the headline follows too.
            // Only the budget and the strategy make a what-if. Under the
            // all-jurisdictions scope the cited budget pays for a smaller
            // network than the slider's, so there is no status quo to draw.
            // It runs first, so the controls' own run is the last.
            const today = sliderRoadsAreWider() ? 0 : todayBudget();
            const todayResult = today > 0 ? todayRun(input, today) : null;
            const whatIf = !!todayResult && isWhatIf(today);

            const result = safeSimulate(input);
            if (!result) return;

            customActive = true;
            updateCustomScenario(result, todayResult, whatIf);
            // One row of tiles, the controls' run; under a what-if each
            // also says what it reads at today's budget.
            fillTiles(result, budgetDollars, input.initial_pci, whatIf ? todayResult : null);
            fillSummary(result, input.initial_pci, whatIf ? todayResult : null);
            elementById('whatif-section').hidden = false;
            renderWhatIfHead(whatIf, !!todayResult);

            // Update cohort breakdown from WASM result
            renderCohortBreakdown(result.final_cohorts);
        }

        // todayCache memoizes the status-quo run (todayRun) on its inputs, like
        // the solvency probes (memoSolvency), so a re-render or a budget drag
        // costs one scenario simulation, the controls' own.
        const todayCache = { key: '', value: /** @type {any} */ (null) };

        // todayRun is the forecast at the city's cited budget, worst-first,
        // with the what-if's other settings.
        /** @param {any} input @param {number} today */
        function todayRun(input, today) {
            const run = Object.assign({}, input, { annual_budget: today, strategy: DEFAULT_STRATEGY });
            const key = JSON.stringify(run);
            if (key !== todayCache.key) {
                todayCache.key = key;
                todayCache.value = safeSimulate(run);
            }
            return todayCache.value;
        }

        // isWhatIf reports whether the controls describe something other than
        // the default strategy at budget, the status quo's or the default.
        /** @param {number} budget */
        function isWhatIf(budget) {
            return Math.abs(budgetDollars - budget) >= 1 || currentStrategy !== DEFAULT_STRATEGY;
        }

        // renderWhatIfHead says, above the controls, what the what-if changes
        // from the status quo, and offers the way back once there is one.
        /** @param {boolean} whatIf @param {boolean} hasToday */
        function renderWhatIfHead(whatIf, hasToday) {
            const what = elementById('whatif-what');
            const parts = [];
            if (whatIf) {
                if (Math.abs(budgetDollars - todayBudget()) >= 1) parts.push(fmtMoney(budgetDollars) + ' a year');
                if (currentStrategy !== DEFAULT_STRATEGY) {
                    const btn = queryEl('#strategy-buttons [data-strategy="' + currentStrategy + '"]');
                    parts.push((btn ? btn.textContent || '' : currentStrategy).toLowerCase());
                }
            }
            what.textContent = whatIf
                ? 'Showing ' + parts.join(', ') + ' against today’s budget.'
                : hasToday
                    ? 'Move the budget or the strategy to compare with today’s budget.'
                    : 'Move the budget to see where the streets go.';
            // Summary names what its tiles show: a strategy set on Forecast
            // would otherwise move them unseen, as would every owner's roads.
            elementById('summary-what').textContent = (whatIf ? 'Showing ' + parts.join(', ') + '. ' : 'Move the budget to see where the streets go. ') +
                (sliderRoadsAreWider() ? 'The budget here covers every owner’s streets.' : '');
            // The reset goes back to where the controls start, once they have
            // left it.
            const reset = buttonById('whatif-reset');
            const { today, hold } = budgetAnchors;
            reset.hidden = !isWhatIf(defaultBudget(today, hold));
            reset.textContent = today > 0 ? 'Back to today’s budget' : 'Back to hold steady';
        }

        // resetWhatIf returns the controls to the status quo: the cited budget
        // (hold steady for a city with none) and the default strategy.
        // Initial PCI, the multiplier and the tiers stay, since the headline
        // follows them too.
        function resetWhatIf() {
            resetBudget(null);
            setStrategy(DEFAULT_STRATEGY);
            runCustomScenario();
            Router.replace();
        }

        // tileFigures are the three figures a run's tiles show, read at the
        // horizon the tiles are labeled with (applyHorizonLabels). spend
        // counts only spend that buys condition.
        /** @param {PvmtScenarioResult} result */
        function tileFigures(result) {
            const horizon = financialsHorizon();
            const years = (result.years || []).slice(0, horizon);
            const at = yearAtHorizon(years, horizon);
            return {
                years: years.length,
                endPCI: shownPCI(at ? at.pci : 0),
                spend: years.reduce((s, y) => s + y.annual_spend, 0),
                backlog: at ? at.deferred_backlog : 0,
            };
        }

        // fillSummary fills Summary's tiles from the same run: where the
        // streets go, the budget that takes them there, and hold steady to
        // read it against.
        /** @param {PvmtScenarioResult} result @param {number} startPCI @param {PvmtScenarioResult | null} todayResult the status quo, under a what-if */
        function fillSummary(result, startPCI, todayResult) {
            const f = tileFigures(result);
            const t = todayResult ? tileFigures(todayResult) : null;
            const start = shownPCI(startPCI);
            const fe = roadsForecast(forecastData);
            const assumed = !!fe && fe.initial_pci_source === 'default' && startPCI === seededPCI();
            const hold = budgetAnchors.hold;
            const endYear = forecastYearOne() + financialsHorizon() - 1;
            // Under a what-if each figure that moved says where today's
            // budget leaves it, since the headline above stays at today's.
            elementById('summary-tiles').innerHTML =
                headlineTile('Street condition <abbr title="Pavement Condition Index">(PCI)</abbr>', start + ' → ' + f.endPCI,
                    'Out of 100: ' + pciWord(start) + ' today' + (assumed ? ' (assumed, as no survey is on file)' : '') + ', ' + pciWord(f.endPCI) + ' in ' + endYear +
                    (t ? '. At today’s budget: ' + t.endPCI : '')) +
                headlineTile('Yearly budget', fmtMoney(budgetDollars),
                    (hold > 0 ? capitalize(coverageText(budgetDollars, hold)) + ' what holding steady takes' : 'Spent on street repairs') +
                    (t ? '. Today: ' + fmtMoney(budgetAnchors.today) : '')) +
                (hold > 0 ? headlineTile('Holding steady takes', fmtMoney(hold),
                    'A year, to keep the streets from getting worse') : '') +
                headlineTile('Repairs put off by ' + endYear, fmtMoney(f.backlog),
                    'Work the streets need that the budget did not cover' + (t ? '. At today’s budget: ' + fmtMoney(t.backlog) : ''));
            elementById('summary-whatif').hidden = false;
            elementById('summary-none').hidden = true;
        }

        // pciWord is the plain word for a PCI: good in the best cost tier,
        // poor in the worst, fair in between, as the table's badges color it.
        /** @param {number} pci */
        function pciWord(pci) {
            return pciBadgeClass(pci).replace('pci-', '');
        }

        // fillTiles fills the Forecast tiles from the controls' run. budget
        // is the annual budget it ran at. The spend is below budget x years
        // once a class has more money than it can use, so the sub-line names
        // the budget too. todayResult, given under a what-if, adds a line
        // under each figure with what today's budget comes to.
        /** @param {PvmtScenarioResult} result @param {number} budget @param {number} startPCI the Initial PCI the run started at @param {PvmtScenarioResult | null} todayResult */
        function fillTiles(result, budget, startPCI, todayResult) {
            const f = tileFigures(result);
            const start = shownPCI(startPCI);
            /** @param {string} id @param {string} text */
            const set = (id, text) => { elementById('hl-' + id).textContent = text; };
            set('start-pci', String(start));
            set('end-pci', String(f.endPCI));
            const endYear = forecastYearOne() + financialsHorizon() - 1;
            set('pci-sub', 'Out of 100: ' + pciWord(start) + ' today, ' + pciWord(f.endPCI) + ' in ' + endYear);
            set('total-spend', fmtMoney(f.spend));
            const budgeted = (budget || 0) * f.years;
            set('spend-sub', budgeted > 0 && f.spend < budgeted * 0.995
                ? 'Spent on repairs, of ' + fmtMoney(budgeted) + ' budgeted'
                : 'Spent on repairs');
            set('total-deficit', fmtMoney(f.backlog));
            const t = todayResult ? tileFigures(todayResult) : null;
            /** @param {string} id @param {string} text */
            const today = (id, text) => {
                const el = elementById('hl-' + id + '-today');
                el.hidden = !t;
                el.textContent = t ? 'At today’s budget: ' + text : '';
            };
            today('pci', t ? start + ' → ' + t.endPCI : '');
            today('spend', t ? fmtMoney(t.spend) : '');
            today('deficit', t ? fmtMoney(t.backlog) : '');
            elementById('headlines').hidden = false;
        }

        // The interactive lines: the status quo, solid, and the what-if,
        // dashed. A city with no cited budget (or the all-jurisdictions
        // scope) has no status quo, and its one interactive line is the
        // what-if.
        const TODAY_LINE = 'Today’s budget';
        const WHATIF_LINE = 'What-if';

        // updateCustomScenario draws the interactive lines: today's budget
        // whenever there is one, and the what-if while the controls describe
        // one (always, without a status quo). The tier chart shows the run the
        // tiles show.
        /** @param {any} result @param {any} todayResult @param {boolean} whatIf */
        function updateCustomScenario(result, todayResult, whatIf) {
            const showWhatIf = whatIf || !todayResult;
            /** @param {(ys: PvmtScenarioYear[]) => number[]} pick */
            const lines = (pick) => [
                { label: TODAY_LINE, run: todayResult, color: themed('--scenario-today'), dash: [], show: !!todayResult },
                { label: WHATIF_LINE, run: result, color: themed('--scenario-whatif'), dash: [6, 3], show: showWhatIf },
            ].map(l => ({ label: l.label, color: l.color, dash: l.dash, data: l.show ? pick(l.run.years || []) : null }));
            /** @param {PvmtScenarioYear[]} ys */
            const cumulative = (ys) => { let cum = 0; return ys.map(y => { cum += y.annual_spend; return cum; }); };
            setInteractiveLines(chartRefs.pci, lines(ys => ys.map(y => y.pci)));
            setInteractiveLines(chartRefs.backlog, lines(ys => ys.map(y => y.deferred_backlog)));
            setInteractiveLines(chartRefs.spending, lines(cumulative));
            // The tier chart shows one set of bars, the run the tiles show:
            // the do-nothing baseline's stands in only until the simulator runs.
            if (chartRefs.tier) {
                /** @type {PvmtScenarioYear[]} */
                const years = (showWhatIf ? result : todayResult).years || [];
                chartRefs.tier.data.datasets = needTierBars(years);
                chartRefs.tier.update('none');
            }
        }

        // setInteractiveLines replaces a chart's interactive lines, after its
        // reference lines: each with data is drawn, each without removed.
        /** @param {Chart | null} chart @param {Array<{label: string, color: () => string, dash: number[], data: number[] | null}>} lines */
        function setInteractiveLines(chart, lines) {
            if (!chart) return;
            const labels = lines.map(l => l.label);
            chart.data.datasets = chart.data.datasets.filter(ds => !labels.includes(/** @type {string} */ (ds.label)));
            for (const l of lines) {
                if (!l.data) continue;
                chart.data.datasets.push({
                    label: l.label,
                    data: l.data,
                    ...LINE_BASE,
                    borderColor: l.color,
                    borderDash: l.dash
                });
            }
            chart.update('none');
        }


        // Control event bindings. Each listener is bound to its own slider, so it
        // closes over the typed element rather than narrowing e.target.
        const budgetSlider = inputById('budget-slider');
        // The sliders fire on every input event (keyboard repeat included),
        // so they record the URL with Router.replaceSoon; clicks use
        // Router.replace.
        /** @param {number} dollars @param {boolean} [soon] */
        function setBudget(dollars, soon) {
            budgetDollars = dollars;
            budgetUserSet = true;
            runCustomScenario();
            if (soon) Router.replaceSoon();
            else Router.replace();
        }
        for (const el of [budgetSlider, inputById('summary-budget')]) {
            el.addEventListener('pointerdown', () => { budgetSnap = BUDGET_SNAP; });
            // An arrow key moves to the next whole percent of hold steady;
            // the slider's own step, a tenth of one, is too fine to use.
            el.addEventListener('keydown', (e) => {
                budgetSnap = BUDGET_KEY_SNAP;
                const up = e.key === 'ArrowRight' || e.key === 'ArrowUp';
                if (!(up || e.key === 'ArrowLeft' || e.key === 'ArrowDown') || e.altKey || e.ctrlKey || e.metaKey) return;
                e.preventDefault();
                setBudget(nextPercentBudget(up ? 1 : -1), true);
            });
            el.addEventListener('input', () => setBudget(budgetFromSlider(parseFloat(el.value) || 0), true));
            flushOnRelease(el);
        }
        queryAll('#budget-today, #budget-double, #budget-hold, #summary-whatif [data-budget-from]').forEach(btn => {
            btn.addEventListener('click', () => setBudget(parseFloat(btn.dataset.budget || '0') || 0));
        });
        const changeCity = document.getElementById('summary-change-city');
        if (changeCity) changeCity.addEventListener('click', () => {
            const sel = selectById('city-select');
            sel.focus();
            // The list opens where the browser allows a script to open it.
            try { sel.showPicker(); } catch (_) { /* focus alone */ }
        });
        const pciSlider = inputById('pci-slider');
        pciSlider.addEventListener('input', () => {
            snapToShippedStep(pciSlider);
            elementById('pci-value').textContent = pciSlider.value;
            syncAriaValueNow(pciSlider);
            refreshFinancials();
            Router.replaceSoon();
        });
        flushOnRelease(pciSlider);
        const multiplierSlider = inputById('multiplier-slider');
        multiplierSlider.addEventListener('input', () => {
            renderMultiplierValue();
            renderMultiplierRegimeLabel();
            syncAriaValueNow(multiplierSlider);
            refreshFinancials();
            Router.replaceSoon();
        });
        flushOnRelease(multiplierSlider);
        queryAll('#strategy-buttons button').forEach(btn => {
            btn.addEventListener('click', () => {
                setStrategy(btn.dataset.strategy || DEFAULT_STRATEGY);
                runCustomScenario();
                Router.replace();
            });
        });
        elementById('whatif-reset').addEventListener('click', resetWhatIf);

        // ── Every city's data ──
        /** @type {Chart[]} */
        const compareCharts = [];
        /** @type {Chart[]} */
        const aggregateCharts = [];
        // Aggregate's contribution table and the sort it keeps as it redraws.
        /** @type {PvmtTableHandle<Record<string, any>> | null} */
        let contribTable = null;
        /** @type {PvmtTableSort} */
        let contribSort = { key: 'need', dir: -1 };
        // cityMetricsCache is every city's figures as last worked out, for
        // the scope and units named by its key (loadCityMetrics).
        /** @type {{key: string, list: Record<string, any>[], horizon: number} | null} */
        let cityMetricsCache = null;
        /** @type {Promise<PvmtCityData[]> | null} */
        let allCityDataPromise = null;

        // Shared per-city fetch for the Compare and Totals pages. Cache the
        // in-flight Promise (not the resolved data) so two near-simultaneous
        // openings — e.g. a deep-link plus a click — dedupe to one fan-out
        // instead of both observing an undefined data var and re-fetching.
        // loadAllCityData resolves every city's Compare/Aggregate inputs
        // ({slug, name, meta, scenarios, seed, forecast}). A static export ships
        // them in one rollup, compare.json, holding just the slice of each data
        // file those tabs read; a city missing from it
        // reads as missing files, with no banner. `pvmt serve` has no rollup, so
        // a 404 (or a version this page does not know) falls back to fetching
        // the four files per city, a few cities at a time: four hundred
        // cities at once exhaust the browser's connections and most fetches
        // fail.
        function loadAllCityData() {
            if (!allCityDataPromise) {
                allCityDataPromise = (async function() {
                    /** @type {PvmtCompareFile | null} */
                    const rollup = await loadJSON(PvmtCommon.siteURL('compare.json'), { silent404: true });
                    if (rollup === undefined) {
                        // Not a site without one: asking for four files a
                        // city would only pile onto whatever failed. The
                        // next page opened tries again.
                        allCityDataPromise = null;
                        throw new Error('compare.json could not be loaded');
                    }
                    if (rollup && rollup.v === PVMT_CONFIG.compare_version && Array.isArray(rollup.cities)) {
                        /** @type {Map<string, any>} */
                        const bySlug = new Map(rollup.cities.map(c => [c.slug, c]));
                        return CITIES.map((city) => {
                            const c = bySlug.get(city.slug) || {};
                            return {
                                slug: city.slug, name: city.name,
                                meta: c.meta || null, scenarios: c.scenarios || null,
                                seed: c.seed || null, forecast: c.forecast || null,
                            };
                        });
                    }
                    return mapLimit(CITIES, ROLLUP_FALLBACK_CONCURRENCY, async (city) => {
                        // Every city's latest data: the picker's snapshot is
                        // the city in view's, so it is not asked for here.
                        const prefix = cityPrefix(city.slug);
                        const [meta, scenarios, seed, forecast] = await Promise.all([
                            loadJSON(PvmtCommon.dataURL(prefix, 'meta.json')),
                            loadJSON(PvmtCommon.dataURL(prefix, 'scenarios.json')),
                            loadJSON(PvmtCommon.dataURL(prefix, 'forecast_seed.json')),
                            loadJSON(PvmtCommon.dataURL(prefix, 'forecast.json'))
                        ]);
                        return { slug: city.slug, name: city.name, meta, scenarios, seed, forecast };
                    });
                })();
            }
            return allCityDataPromise;
        }

        // drawAllCities draws a page of every city's figures once draw has
        // them, or says in its loading note that they could not be loaded.
        /** @param {string} noteId @param {() => Promise<void>} draw */
        async function drawAllCities(noteId, draw) {
            if (CITIES.length === 0) return;
            const note = elementById(noteId);
            try {
                await loadAllCityData();
            } catch {
                note.textContent = 'The cities’ figures could not be loaded. Reload the page to try again.';
                return;
            }
            await draw();
            note.hidden = true;
        }

        // ROLLUP_FALLBACK_CONCURRENCY is how many cities' files loadAllCityData
        // fetches at once without a rollup: four files each, so a couple of
        // dozen requests in flight, which the browser queues, where every
        // city at once is more than it will hold.
        const ROLLUP_FALLBACK_CONCURRENCY = 6;

        /**
         * mapLimit maps items through fn with at most limit calls in flight,
         * keeping items' order in its result.
         * @template T, R
         * @param {T[]} items
         * @param {number} limit
         * @param {(item: T) => Promise<R>} fn
         * @returns {Promise<R[]>}
         */
        async function mapLimit(items, limit, fn) {
            /** @type {R[]} */
            const out = new Array(items.length);
            let next = 0;
            async function worker() {
                while (next < items.length) {
                    const i = next++;
                    out[i] = await fn(items[i]);
                }
            }
            await Promise.all(Array.from({ length: Math.min(limit, items.length) }, worker));
            return out;
        }

        // cityTagsForSlug maps a slug to its tags. The fetched per-city data
        // objects carry slug/name/meta but not tags; CITIES (the flat config
        // array) carries them. Returns [] for an untagged or unknown city.
        /** @param {string} slug */
        function cityTagsForSlug(slug) {
            const c = cityBySlug(slug);
            return (c && c.tags) || [];
        }

        // scopeCityData filters fetched per-city data to the tag filters.
        // Filtering happens here at the render step — NOT inside
        // loadAllCityData, whose single cached promise must always hold every
        // city so changing the filters never serves a stale subset.
        /** @param {PvmtCityData[]} cityData */
        function scopeCityData(cityData) {
            return cityData.filter((city) => {
                return PvmtSelectors.matches(cityTagsForSlug(city.slug), selectedTags);
            });
        }

        function loadAggregateData() {
            return drawAllCities('aggregate-loading', async () => renderAggregate(scopeCityData(await loadAllCityData())));
        }

        // rerenderTagScopedTabs re-runs whichever of Explore, Compare and
        // Aggregate is active after the tag filters, scope or units changed.
        // Another picks the change up when next opened.
        function rerenderTagScopedTabs() {
            const id = activeTab();
            if (id === 'compare-tab') loadCompareData();
            else if (id === 'explore-tab') loadExplore();
            else if (id === 'totals-tab') loadAggregateData();
        }

        // canFilter reports whether filtering by tag can leave any city out.
        /** @param {string} tag */
        function canFilter(tag) {
            const dim = (TAG_DIMS || []).find(d => d.name === PvmtSelectors.dimOf(tag));
            return !!dim && PvmtSelectors.offered(dim);
        }

        // pillHTML is a tag that can filter, as a pill. By default it is a
        // toggle: it adds the tag to the filters, or drops it when it is among
        // them. opts.link makes it a link to Explore filtered by the tag, for
        // the pages that show no list of cities to filter; opts.remove draws
        // it with an ×, for a list of the filters in force. The click handler
        // below serves all three.
        /** @param {string} tag @param {{remove?: boolean, link?: boolean}} [opts] */
        function pillHTML(tag, opts) {
            const { remove = false, link = false } = opts || {};
            const label = PvmtSelectors.tagLabel(tag, TAG_DIMS);
            const known = PILL_NOTES[tag];
            const on = PvmtSelectors.hasTag(selectedTags, tag);
            const note = known ? known.note + '. ' : '';
            const attrs = ' class="pill' + (known && known.weak ? ' pill-weak' : '') + (on && !remove ? ' on' : '') + '" data-tag="' + esc(tag) + '"';
            const text = (on && !remove ? '<span aria-hidden="true">✓</span> ' : '') + esc(label);
            if (link) {
                const href = '?tab=explore&' + PvmtSelectors.linkQuery(currentCitySlug(), PvmtSelectors.withTag(selectedTags, tag), TAG_DIMS).slice(1);
                const goes = 'show matching cities on Explore';
                return '<a' + attrs + ' href="' + esc(href) + '" aria-label="' + esc(label + (on ? ' (filter on)' : '') + ': ' + goes) + '"' +
                    ' title="' + esc(note + capitalize(goes)) + '.">' + text + '</a>';
            }
            return '<button type="button"' + attrs +
                (remove ? ' aria-label="Remove filter: ' + esc(label) + '"' : ' aria-pressed="' + on + '"') +
                ' title="' + esc(note + (on ? 'Remove this filter' : 'Show only these cities')) + '.">' +
                text + (remove ? ' <span aria-hidden="true">×</span>' : '') + '</button>';
        }
        document.addEventListener('click', (e) => {
            const pill = /** @type {HTMLElement | null} */ (e.target instanceof Element ? e.target.closest('.pill[data-tag]') : null);
            if (!pill) return;
            const tag = pill.dataset.tag || '';
            if (pill instanceof HTMLAnchorElement) {
                if (!isPlainClick(e)) return;
                e.preventDefault();
                // applyFilters records both changes, as one step of history.
                selectTab('explore-tab', { push: false });
                applyFilters(PvmtSelectors.withTag(selectedTags, tag));
                return;
            }
            const drop = PvmtSelectors.hasTag(selectedTags, tag);
            // The pill is redrawn, so focus moves to the control it was in.
            const control = /** @type {HTMLElement | null} */ (pill.closest('.filter-control'));
            applyFilters((drop ? PvmtSelectors.withoutTag : PvmtSelectors.withTag)(selectedTags, tag));
            if (control) queryEl('.filter-add', control).focus();
        });

        // cityTags is a city's tags in dimension order; dims limits them to
        // some dimensions.
        /** @param {string} slug @param {string[]} [dims] */
        function cityTags(slug, dims) {
            const tags = cityTagsForSlug(slug);
            return (TAG_DIMS || []).filter(d => !dims || dims.includes(d.name))
                .flatMap(d => tags.filter(t => PvmtSelectors.dimOf(t) === d.name));
        }

        // cityTagsHTML is a city's tags where the page is about that city:
        // links for those that can filter, after lead, then the rest, which
        // every city here has, as plain text.
        /** @param {string} slug @param {string[]} [dims] @param {string} [lead] */
        function cityTagsHTML(slug, dims, lead) {
            const tags = cityTags(slug, dims);
            const pills = tags.filter(canFilter).map(t => pillHTML(t, { link: true })).join('');
            const facts = tags.filter(t => !canFilter(t)).map(t => {
                const known = PILL_NOTES[t];
                return '<span' + (known ? ' title="' + esc(known.note) + '."' : '') + '>' + esc(PvmtSelectors.tagLabel(t, TAG_DIMS)) + '</span>';
            }).join(' <span aria-hidden="true">·</span> ');
            return (pills && lead ? '<span class="pill-lead">' + esc(lead) + '</span>' : '') + pills +
                (facts ? '<span class="tag-facts">' + facts + '</span>' : '');
        }

        // renderCityPills shows the tags about the data of the city in view
        // under the Financials headline, once it is drawn.
        function renderCityPills() {
            const fin = document.getElementById('headline-pills');
            if (fin) fin.innerHTML = cityTagsHTML(currentCitySlug(), DATA_DIMS, PILL_LEAD);
        }

        // setFilters puts filters in force and shows them, keeping city, the
        // one in view, selected. It re-renders no tab.
        /** @param {PvmtFilters} filters @param {string} city */
        function setFilters(filters, city) {
            selectedTags = filters;
            const sel = selectById('city-select');
            if (sel && CITIES.length > 0) PvmtSelectors.rebuildCitySelect(sel, CITIES, TAG_DIMS, filters, city);
            syncFilters();
        }

        // applyFilters is a reader's change of the filters: every tab they
        // scope follows, and the URL records them.
        /** @param {PvmtFilters} filters */
        function applyFilters(filters) {
            const sel = selectById('city-select');
            setFilters(filters, sel ? sel.value : '');
            rerenderTagScopedTabs();
            Router.push();
        }

        // syncFilters shows the filters in force: the chip by the city
        // selector, each filter control, and the leads that count cities.
        function syncFilters() {
            PvmtSelectors.syncFilterChip(document, CITIES, selectedTags, TAG_DIMS);
            queryAll('.filter-control').forEach(renderFilterControl);
            renderCityPills();
            const shown = PvmtSelectors.filterCities(CITIES, selectedTags).length;
            const one = shown === 1;
            const cities = Object.keys(selectedTags).length > 0
                ? 'the ' + shown + (one ? ' city that matches' : ' cities that match') + ' your filters'
                : (one ? 'the one city' : 'all ' + shown + ' cities');
            syncPicks();
            const exp = document.getElementById('explore-scope');
            if (exp) exp.textContent = capitalize(cities) + ', and how ' + (one ? 'it is' : 'they are') + ' doing.';
            const agg = document.getElementById('aggregate-scope');
            if (agg) agg.textContent = capitalize(cities) +
                ' as one fiscal entity: what does it cost to keep ' + (one ? 'it' : 'them') + ' solvent?';
        }

        // onChoose runs fn with the value the reader chooses from an "Add"
        // list. In a closed list some browsers change the value on every arrow
        // key or letter, so a change made that way waits for Enter, and is
        // dropped when the focus leaves without it.
        /** @param {HTMLSelectElement} select @param {(value: string) => void} fn */
        function onChoose(select, fn) {
            let browsing = false;
            select.addEventListener('pointerdown', () => { browsing = false; });
            select.addEventListener('keydown', (e) => {
                if (e.key === 'Enter' && browsing && select.value) {
                    // Or the key press would land on what fn focuses.
                    e.preventDefault();
                    browsing = false;
                    fn(select.value);
                    return;
                }
                // Alt+arrow, F4 and Space open the list; a space can also be
                // part of a name being typed.
                const opens = e.altKey || e.key === 'F4' || (e.key === ' ' && !select.value);
                browsing = !opens && e.key !== 'Enter';
            });
            select.addEventListener('change', () => { if (!browsing && select.value) fn(select.value); });
            select.addEventListener('blur', () => { browsing = false; select.value = ''; });
        }

        // renderFilterControl fills one filter control (the filter_control
        // partial): the filters in force as pills with a way to clear them,
        // and a list to add one from, each with the cities it would show. A
        // value that would show none is left out.
        /** @param {HTMLElement} control */
        function renderFilterControl(control) {
            const tags = PvmtSelectors.listTags(selectedTags, TAG_DIMS);
            queryEl('.filter-pills', control).innerHTML = tags.length === 0 ? '' :
                tags.map(t => pillHTML(t, { remove: true })).join('') + '<button type="button" class="filter-clear">Clear</button>';
            const add = /** @type {HTMLSelectElement} */ (queryEl('.filter-add', control));
            add.innerHTML = '<option value="">+ Add filter</option>' + (TAG_DIMS || []).filter(PvmtSelectors.offered).map((d) => {
                const counts = PvmtSelectors.tagCounts(CITIES, selectedTags, d);
                const options = d.values.filter(v => !tags.includes(v.tag) && counts.get(v.tag)).map(v =>
                    '<option value="' + esc(v.tag) + '">' + esc(v.label) + ' (' + counts.get(v.tag) + ')</option>').join('');
                return options && '<optgroup label="' + esc(d.label) + '">' + options + '</optgroup>';
            }).join('');
        }
        queryAll('.filter-control').forEach((control) => {
            const add = /** @type {HTMLSelectElement} */ (queryEl('.filter-add', control));
            onChoose(add, tag => applyFilters(PvmtSelectors.withTag(selectedTags, tag)));
            queryEl('.filter-pills', control).addEventListener('click', (e) => {
                if (!(e.target instanceof Element) || !e.target.closest('.filter-clear')) return;
                applyFilters({});
                add.focus();
            });
        });
        {
            const chip = document.getElementById('filter-chip');
            if (chip) chip.addEventListener('click', () => {
                applyFilters({});
                elementById('city-select').focus();
            });
        }

        // --- Units toggle (gear menu) --------------------------------------
        // Display units are a client-side preference; the data is raw metric, so
        // a switch only re-runs the unit-dependent render paths. It touches the
        // map layers as little as possible: the stats panel re-renders from the
        // cached meta, hex tooltips read UNIT_SYSTEM live on hover, and each
        // data-tab re-renders through its own path.
        function syncUnitsToggle() {
            markPressed(queryAll('#units-toggle button'), b => b.dataset.units === UNIT_SYSTEM);
        }
        // Re-derive the cost-tier inputs for the live display unit. The inputs show
        // $/<live area unit> and getControlValues reads UNIT_SYSTEM live, so the
        // number on screen has to move with the unit or the same typed cost would
        // silently change meaning by ~10.76x. rebuildTierInputs() converts too, but
        // it rebuilds from the seed and so discards what the user typed — the bug
        // this path exists to avoid.
        //
        // Reads data-sqm (the canonical $/sq m, kept current by rebuildTierInputs
        // and the input listener) rather than rescaling the displayed number, so
        // this is exactly the value rebuildTierInputs would render — no rounding,
        // and toggling back and forth is an identity, not a slow drift away from
        // the configured cost.
        function syncTierCostInputsToUnits() {
            queryAll('#tier-inputs input[data-field="cost_per_sqm"]').forEach((el) => {
                const inp = /** @type {HTMLInputElement} */ (el);
                const label = inp.getAttribute('aria-label');
                if (label) inp.setAttribute('aria-label', label.replace(/cost per .*$/, 'cost per ' + areaUnit()));
                // A cleared or unparsable box stays as the user left it —
                // getControlValues falls back to the seed for it.
                if (!Number.isFinite(parseFloat(inp.value))) return;
                const sqm = parseFloat(/** @type {string} */ (inp.dataset.sqm));
                if (!Number.isFinite(sqm)) return;
                inp.value = String(roundCents(costPerAreaToDisplay(sqm)));
            });
            // Header follows the values (rebuildTierInputs sets it the same way).
            elementById('tier-cost-th').textContent = '$/' + areaUnit();
        }

        /** @param {string | undefined} sys */
        function selectUnits(sys) {
            if ((sys !== 'metric' && sys !== 'imperial') || sys === UNIT_SYSTEM) return;
            UNIT_SYSTEM = sys;
            storageSet('pvmtUnits', sys);
            syncUnitsToggle();
            // Stats panel is always visible — re-render it in place (no map
            // rebuild), an open detail panel included.
            refreshCityStats();
            // The Color-by legend's edges are round in the display units, and
            // the map paints at them.
            renderLegend();
            if (map.getLayer('hex-fill')) map.setPaintProperty('hex-fill', 'fill-color', hexFillColor());
            // Financials is loaded once per city and is NOT re-triggered by
            // selectTab, so re-render it now regardless of the active tab. Render
            // from the cached data rather than calling loadFinancials(): a display
            // preference must not refetch, and must not reset the PCI slider or
            // the cost-tier inputs the user has typed into. The tier inputs are
            // re-derived (not rebuilt) first, from their canonical $/sq m, so
            // runCustomScenario below simulates the same costs it did a moment ago.
            syncTierCostInputsToUnits();
            renderFinancialsFromCache();
            // Materials reloads unconditionally on tab open, so only the active
            // tab needs an immediate reload.
            reloadMaterialsIfActive();
            // Explore, Compare and Aggregate format from cached data: no refetch.
            rerenderTagScopedTabs();
        }
        queryAll('#units-toggle button').forEach((b) => {
            b.addEventListener('click', () => { selectUnits(b.dataset.units); });
        });
        syncUnitsToggle();

        // scopeAreaLarge is the maintained area, in display large-area units,
        // that a city's scope-selected forecast dollars and PCI cover:
        // seed.city_maintained_area under the city scope, else
        // seed.maintained_area. Those sum the resources as the forecast prices
        // them (the cohort basis), so dollars and area share one basis. It is
        // the denominator of every per-area figure and the weight of the
        // area-weighted PCI on Compare and Aggregate. m.totalAreaLarge (the
        // stats sum in the scope in view) is the same basis; it stands in
        // only for a city whose seed carries no area.
        /** @param {PvmtCityData} city @param {CityMetrics} m */
        function scopeAreaLarge(city, m) {
            let sqm = 0;
            if (city.seed) {
                sqm = (currentScope === 'city' && city.seed.city_maintained_area)
                    ? city.seed.city_maintained_area
                    : (city.seed.maintained_area || 0);
            }
            return sqm > 0 ? toAreaLarge(sqm) : m.totalAreaLarge;
        }

        // DEFAULT_PCI_NOTE is what Financials says of a city whose condition is
        // the default PCI because its config cites no survey (forecast.json's
        // initial_pci_source "default").
        const DEFAULT_PCI_NOTE = 'Condition assumed: no cited pavement survey, so the forecast starts at the default PCI';
        // cityWidth is what Explore and Compare read of a city's road widths
        // (meta.json widths, the same object in compare.json): the average
        // width its roads are drawn to, the width map tags alone would give,
        // and the range the true average probably lies in, all in meters. null
        // for a city with no stored summary.
        /** @param {PvmtMeta | null} meta */
        function cityWidth(meta) {
            const w = meta && meta.widths;
            if (!w || !w.total || !(w.total.length_m > 0) || !(w.total.mean_width_m > 0)) return null;
            const u = w.uncertainty || null;
            const used = w.total.mean_width_m;
            // The range the true average probably lies in. Road area is
            // length times width, so an error in area is the same share of
            // the width. A sample's two errors are independent and add in
            // quadrature. Other cities' averages run high, so an unmeasured
            // city's range is centered below the width used.
            const error = u ? Math.sqrt(u.area_error * u.area_error + (u.sampling_error || 0) * (u.sampling_error || 0)) : 0;
            const center = used / (1 + ((u && u.area_bias) || 0));
            return {
                used: used,
                tags: w.total.mean_tag_width_m,
                range: error > 0 ? [center * (1 - error), center * (1 + error)] : null,
            };
        }

        /**
         * One city's Compare/Aggregate figures (extractMetrics): a bag
         * filled in field by field, some keyed by resource type
         * (roadsAreaLarge, parkingSqM, ...), and read by the figures and
         * charts by name.
         * @typedef {Record<string, any>} CityMetrics
         */
        /** @param {PvmtCityData} city @returns {CityMetrics} */
        function extractMetrics(city) {
            /** @type {CityMetrics} */
            const m = { name: city.name, slug: city.slug };
            const listed = cityBySlug(city.slug);
            // The Data tab's count; a site without it in the rollup lists one.
            m.population = metaPopulation(city.meta) || (listed && listed.population) || 0;
            m.initialPCI = city.seed && city.seed.initial_pci > 0 ? city.seed.initial_pci : null;
            m.width = cityWidth(city.meta);
            m.missing = missingLayers(city.meta);
            m.partial = partialLayers(city.meta);
            // unranked: the layers a figure that reads them cannot trust.
            m.unranked = m.missing.concat(m.partial);

            // Per-type area from meta, in the scope in view: the city's own
            // (city_stats) under the city scope when it has any, else every
            // owner's (dataScope, the Map panel's and Data tab's rule).
            const sc = city.meta ? dataScope(city.meta) : null;
            /** @type {Record<string, PvmtStat>} */
            const statByType = {};
            m.measured = !!sc && sc.stats.length > 0;
            if (sc && m.measured) {
                sc.stats.forEach((st) => { statByType[st.resource_type] = st; });
                m.totalAreaLarge = sc.stats.reduce((s, st) => { return s + toAreaLarge(st.area || 0); }, 0);
                m.totalSqM = sc.stats.reduce((s, st) => { return s + (st.area || 0); }, 0);
            } else {
                m.totalAreaLarge = 0; m.totalSqM = 0;
            }
            // roadsAreaLarge, roadsSqM and the like for each resource type.
            // A layer without a row is none of it: one nobody has data for is
            // in m.missing.
            for (const t of RESOURCE_TYPES) {
                m[t + 'AreaLarge'] = toAreaLarge(statByType[t] ? statByType[t].area || 0 : 0);
                m[t + 'SqM'] = statByType[t] ? statByType[t].area : 0;
            }
            // Estimated parking spaces (lots + garages); 0 when the city was
            // computed before the estimate existed, which shows as no
            // figure rather than none.
            m.parkingSpaces = statByType.parking ? (statByType.parking.parking_spaces || 0) : 0;

            // City area and pct paved from meta
            m.cityAreaLarge = toAreaLarge(city.meta && city.meta.city_area ? city.meta.city_area : 0);
            m.pctPaved = sc && sc.share ? sc.share * 100 : 0;
            // Union-based total paved (sq m), in the same scope. The paved
            // footprint is the cross-resource union the Go side keeps precisely
            // so it does NOT double-count road/sidewalk/parking buffer overlap;
            // the Map and Compare Paved Share use it. Fall back to the
            // per-resource stats sum only when absent.
            m.totalPavedSqM = sc && sc.paved ? sc.paved : m.totalSqM;

            // Ratios
            m.sidewalkToRoadPct = m.roadsSqM > 0 ? (m.sidewalksSqM / m.roadsSqM * 100) : null;
            m.cityPct = 0;

            // Road cohorts from seed
            m.cohorts = {};
            if (city.seed && city.seed.cohorts) {
                city.seed.cohorts.forEach((c) => {
                    if (c.resource_type === 'roads') {
                        m.cohorts[c.classification] = c.area;
                    }
                });
            }
            if (city.seed && city.seed.city_maintained_area && city.seed.maintained_area) {
                m.cityPct = city.seed.city_maintained_area / city.seed.maintained_area * 100;
            }

            // Blended decay (area-weighted) over the active scope's cohorts
            // (PvmtCommon.scopeCohorts's rule).
            m.blendedDecay = 0;
            const decayCohorts = city.seed ? PvmtCommon.scopeCohorts(city.seed, currentScope) : null;
            if (decayCohorts) {
                let totalArea = 0, weightedDecay = 0;
                decayCohorts.forEach((c) => {
                    totalArea += c.area;
                    weightedDecay += c.area * c.decay_rate;
                });
                m.blendedDecay = totalArea > 0 ? weightedDecay / totalArea : 0;
            }

            // Scenarios baseline for the active scope. scenarios.json is
            // scope-keyed ({city, all, summary}); mirror loadFinancials'
            // selection and honor currentScope (driven by the ?scope= param).
            m.baselineYears = [];
            const scenarios = city.scenarios
                ? (scenariosForScope(city.scenarios, currentScope) || null)
                : null;
            const baseline = findBaseline(scenarios);
            if (baseline) {
                const years = baseline.years || [];
                m.baselineYears = years;
                m.year1Need = years.length > 0 ? years[0].annual_need : 0;
                m.hasForecasts = true;
            } else {
                m.year1Need = 0;
                m.hasForecasts = false;
            }
            // This city's own horizon. The figures at the horizon
            // (horizonNeed, horizonBacklog, horizonBacklogPerAreaUnit) are
            // filled in by applyRegionHorizon once the set of cities is known.
            m.horizon = m.hasForecasts ? forecastHorizon(city.seed, m.baselineYears) : 0;
            // Per-area figures divide the scope-selected dollars by the area in
            // the same scope.
            m.scopeAreaLarge = scopeAreaLarge(city, m);
            // The year-1 need prices the year-1 area (the scope's area after
            // one year of growth), so it is the per-area denominator when the
            // scenario carries it.
            const year1Area = m.baselineYears.length > 0 ? (m.baselineYears[0].area || 0) : 0;
            m.year1AreaLarge = year1Area > 0 ? toAreaLarge(year1Area) : m.scopeAreaLarge;
            m.year1PerAreaUnit = m.year1AreaLarge > 0 ? m.year1Need / m.year1AreaLarge : 0;

            // Roads-only solvency metrics from forecast.json (an array of
            // per-resource ForecastExport — find the roads element). These are
            // nullable: tippingPointYear/fundingGap are present only for cities
            // with a configured (cited) current_budget; breakEvenBudget is
            // present for any city with roads.
            m.breakEvenBudget = null; m.tippingPointYear = null; m.fundingGap = null; m.currentBudget = 0;
            // The file may hold something other than a list.
            if (city.forecast && /** @type {Partial<PvmtForecastEntry[]>} */ (city.forecast).find) {
                const roadsFe = roadsForecast(city.forecast);
                if (roadsFe) {
                    if (roadsFe.break_even_budget > 0) m.breakEvenBudget = roadsFe.break_even_budget;
                    m.currentBudget = roadsFe.current_budget || 0;
                    if (roadsFe.current_budget > 0) {
                        // tipping_point_year is null when solvent through horizon.
                        if (roadsFe.tipping_point_year) m.tippingPointYear = roadsFe.tipping_point_year;
                        if (roadsFe.funding_gap !== null && roadsFe.funding_gap !== undefined) {
                            m.fundingGap = roadsFe.funding_gap * 100; // percent
                        }
                    }
                }
            }

            // Solvency Score: today's budget over the hold-steady budget, roads
            // only (docs/methodology.md). 100 = break-even, 50 = needs ~2x;
            // a surplus is capped at 100. Coverage is uncapped, so it ranks
            // over-funded cities apart. null without a cited budget. Rounded
            // down like the Financials headline's share (fundedShareText), so
            // the two agree and a city short of need never scores 100.
            m.solvCoverage = m.currentBudget > 0 && m.breakEvenBudget > 0 ? m.currentBudget / m.breakEvenBudget : null;
            // Past MAX_SCORED_COVERAGE neither it nor the funding gap, the
            // same ratio, says anything about the city; the dollars still show.
            m.mismatched = m.solvCoverage !== null && m.solvCoverage > MAX_SCORED_COVERAGE;
            if (m.mismatched) { m.solvCoverage = null; m.fundingGap = null; }
            m.solvScore = m.solvCoverage === null ? null : Math.floor(Math.min(100, m.solvCoverage * 100));

            return m;
        }

        // ── Explore tab ──

        // exploreShown is the search, columns and filters last drawn: while
        // they stand, a redraw keeps the page of rows in view.
        let exploreShown = '';
        /** @type {PvmtTableHandle<Record<string, any>> | null} */
        let exploreTable = null;

        /**
         * One figure the site shows for every city: a column of Explore and a
         * line of its opened row.
         * value is what it is and sorts by, null for a city without it.
         * @typedef {object} Figure
         * @property {string} key
         * @property {string} label
         * @property {'money' | 'streets' | 'upkeep'} group
         * @property {string} [note] what the figure means
         * @property {boolean} [cityOnly] it is about the streets the city maintains, whatever the scope
         * @property {string[]} [needs] the layers it reads: a city missing one has no figure
         * @property {(m: CityMetrics) => number | null} value
         * @property {(m: CityMetrics) => number | null} [sort] what it sorts by, when not value
         * @property {(v: number, horizon: number) => string} fmt HTML
         * @property {(m: CityMetrics, horizon: number) => string} [detail] what the opened row adds (HTML)
         * @property {(ms: CityMetrics[]) => string} [typical] what a tag's column on Compare adds under the median (HTML)
         * @property {(m: CityMetrics) => string} [why] why a city has no figure
         */

        // FIGURE_GROUPS are the column sets, with the figure each opens
        // sorted by.
        /** @type {{key: Figure['group'], label: string, sort: string}[]} */
        const FIGURE_GROUPS = [
            { key: 'money', label: 'Money', sort: 'score' },
            { key: 'streets', label: 'Streets', sort: 'maintained' },
            { key: 'upkeep', label: 'Upkeep', sort: 'backlog' },
        ];

        // figures lists every figure, at the live units and scope and the
        // horizon the cities share. This is the one definition of each.
        /** @param {number} horizon @returns {Figure[]} */
        function figures(horizon) {
            /** @param {number | null | undefined} v */
            const some = (v) => v != null && v > 0 ? v : null;
            /** @param {number} v */
            const money = (v) => fmtMoney(v);
            // An area too small to round to one is not the zero of a city
            // that has none.
            /** @param {number} v */
            const area = (v) => v > 0 && v < 0.5 ? 'under 1' : fmtNum(v);
            /** @param {CityMetrics} m */
            const noBudget = (m) => m.mismatched ? 'Not scored: ' + MISMATCH_NOTE : m.currentBudget > 0 ? 'No hold-steady budget for this city' : 'No street budget is on file';
            const per = areaLargeUnitSingular();
            return [
                { key: 'score', label: 'Solvency Score (of 100)', group: 'money', cityOnly: true, needs: ['roads'],
                  value: m => m.solvScore, sort: m => m.solvCoverage, fmt: v => String(Math.floor(v)), why: noBudget,
                  note: 'The share of its hold-steady street budget a city spends today. 100 is enough to keep the streets as they are; 50 needs about twice today\u2019s budget.' },
                { key: 'pci', label: 'PCI', group: 'money', value: m => m.initialPCI, fmt: v => String(shownPCI(v)),
                  typical: (ms) => {
                      const assumed = ms.filter(m => cityTagsForSlug(m.slug).includes('condition:Assumed PCI')).length;
                      return assumed > 0 ? fmtNum(assumed) + ' of ' + fmtNum(ms.length) + ' assumed' : '';
                  },
                  note: 'Pavement Condition Index the forecast starts from, out of 100. Assumed for a city that cites no survey.' },
                { key: 'budget', label: 'Budget', group: 'money', cityOnly: true, value: m => some(m.currentBudget), fmt: v => money(v) + '/yr', why: noBudget,
                  note: 'What the city spends on its street pavement a year, from its own budget or its reports to the state.' },
                { key: 'hold', label: 'Hold steady', group: 'money', cityOnly: true, needs: ['roads'], value: m => some(m.breakEvenBudget), fmt: v => money(v) + '/yr',
                  note: 'The yearly budget that keeps the city\u2019s streets at today\u2019s condition.' },
                { key: 'gap', label: 'Funding gap (raise needed)', group: 'money', cityOnly: true, needs: ['roads'], value: m => m.fundingGap, fmt: gapText, why: noBudget,
                  note: 'How much the budget would have to grow to hold the streets steady, or how much of it is to spare.' },
                // Not within the forecast is an answer, later than any year.
                { key: 'tipping', label: 'Tipping point', group: 'money', cityOnly: true, needs: ['roads'],
                  value: m => m.currentBudget > 0 ? (m.tippingPointYear || Infinity) : null, why: noBudget,
                  fmt: v => v === Infinity ? noTippingHTML(horizon) : inYearsText(Math.round(v)),
                  note: 'When, at today\u2019s budget, the repairs put off add up to a full cycle of work: more than the city could catch up on.' },

                { key: 'maintained', label: 'Maintained ' + areaLargeUnit(), group: 'streets', needs: RESOURCE_TYPES, value: m => some(m.totalAreaLarge), fmt: fmtNum, note: MAINTAINED_AREA_TIP },
                { key: 'population', label: 'Residents', group: 'streets', value: m => some(m.population), fmt: fmtNum, note: 'From the 2020 Census.' },
                { key: 'city-area', label: 'City ' + areaLargeUnit(), group: 'streets', value: m => some(m.cityAreaLarge), fmt: fmtNum,
                  note: 'The OpenStreetMap city boundary with open water removed. What a boundary takes in varies (Nashville\u2019s is its whole county), so compare with care.' },
                { key: 'paved', label: 'Paved share', group: 'streets', needs: RESOURCE_TYPES, value: m => some(m.pctPaved), fmt: v => pct1(v / 100),
                  note: 'The paved area over the city\u2019s land area. What a boundary takes in varies, so compare with care.' },
                { key: 'width', label: 'Road width', group: 'streets', cityOnly: true, value: m => m.width ? toLengthShort(m.width.used) : null, fmt: v => v.toFixed(1) + ' ' + lengthShortUnit(),
                  detail: m => m.width.range ? '<br><small>probably ' + m.width.range.map((/** @type {number} */ v) => toLengthShort(v).toFixed(1)).join('–') + '; map tags alone, ' + toLengthShort(m.width.tags).toFixed(1) + '</small>' : '',
                  note: 'How wide the city\u2019s roads are on average, curb to curb.' },
                { key: 'sidewalks', label: 'Sidewalk to road', group: 'streets', needs: ['roads', 'sidewalks'], value: m => m.sidewalkToRoadPct, fmt: v => pct1(v / 100),
                  note: 'Sidewalk area as a share of road area.' },
                { key: 'parking', label: 'Parking ' + areaLargeUnit(), group: 'streets', needs: ['parking'], value: m => m.measured ? m.parkingAreaLarge : null, fmt: area,
                  note: 'The area of mapped parking lots and garages.' },
                { key: 'spaces', label: 'Parking spaces', group: 'streets', needs: ['parking'], value: m => m.parkingAreaLarge > 0 || !m.measured ? some(m.parkingSpaces) : m.parkingSpaces, fmt: fmtNum,
                  note: 'Estimated room in mapped lots and garages: the mapped capacity where there is one, else the footprint ÷ ' + lotAreaText(PARKING_SPACE_SQM) + ' a space. Street parking is not counted.' },
                { key: 'owned', label: 'City-owned', group: 'streets', needs: RESOURCE_TYPES, value: m => some(m.cityPct), fmt: v => share(v / 100),
                  note: 'The share of the roads, parking and sidewalks that the city itself maintains.' },

                { key: 'decay', label: 'Decay rate', group: 'upkeep', needs: RESOURCE_TYPES, value: m => some(m.blendedDecay), fmt: v => (v * 100).toFixed(2) + '%/yr',
                  note: 'How fast the pavement wears with no repairs, averaged over the network by area.' },
                { key: 'need', label: 'Year-1 need per ' + per, group: 'upkeep', needs: RESOURCE_TYPES, value: m => some(m.year1PerAreaUnit), fmt: money,
                  detail: m => perAreaNote(m, m.year1AreaLarge, 'year 1'),
                  note: 'What the network needs in repairs in the first year. ' + PER_AREA_TIP },
                { key: 'backlog', label: horizon + '-year backlog per ' + per, group: 'upkeep', needs: RESOURCE_TYPES, value: m => some(m.horizonBacklogPerAreaUnit), fmt: money,
                  detail: m => perAreaNote(m, m.horizonAreaLarge, 'year ' + (m.shortSeriesYears || horizon)) + shortSeriesNote(m),
                  note: 'The repairs put off by the last forecast year if nothing is spent. ' + PER_AREA_TIP },
            ];
        }

        // figureOf is a city's value for a figure (or what it sorts by): null
        // when it has none, or lacks a layer the figure reads, whose zero
        // would pass for a measurement.
        /** @param {Figure} f @param {CityMetrics} m @param {boolean} [sorting] @returns {number | null} */
        function figureOf(f, m, sorting) {
            if ((f.needs || []).some(rt => m.unranked.includes(rt))) return null;
            const v = sorting && f.sort ? f.sort(m) : f.value(m);
            return v == null || Number.isNaN(v) ? null : v;
        }

        // figureLabel is a figure's label (HTML), saying where it is not
        // every owner's when the rest of the page is.
        /** @param {Figure} f */
        function figureLabel(f) {
            return esc(f.label) + (f.cityOnly && currentScope === 'all' ? ' <small>city streets only</small>' : '');
        }

        // figureHTML is that value as text, or a dash that says why not.
        /** @param {Figure} f @param {CityMetrics} m @param {number} horizon */
        function figureHTML(f, m, horizon) {
            const v = figureOf(f, m);
            if (v !== null) return f.fmt(v, horizon);
            const lacks = (f.needs || []).some(rt => m.unranked.includes(rt));
            const why = lacks ? unrankedLabel(m) : (f.why ? f.why(m) : 'No figure for this city');
            return '<span class="no-figure" title="' + esc(why) + '">—</span>';
        }

        // loadCityMetrics is every city's figures in the live scope and
        // units, whatever the filters: a city's figures do not depend on which
        // others are shown.
        async function loadCityMetrics() {
            const data = await loadAllCityData();
            const key = currentScope + ' ' + UNIT_SYSTEM;
            if (!cityMetricsCache || cityMetricsCache.key !== key) {
                const list = data.map(extractMetrics);
                const horizon = applyRegionHorizon(list) || DEFAULT_HORIZON_YEARS;
                cityMetricsCache = { key: key, list: list, horizon: horizon };
            }
            return cityMetricsCache;
        }

        // exploreSort is the sort in force: the reader's, else the column
        // set's own.
        /** @returns {PvmtTableSort} */
        function exploreSort() {
            const group = FIGURE_GROUPS.find(g => g.key === explore.cols) || FIGURE_GROUPS[0];
            return explore.sort || { key: group.sort, dir: -1 };
        }

        // exploreURLState is Explore's share of Router.current: ?q=, ?cols=
        // and ?sort= (a leading - for largest first), each only when it is not
        // the default.
        /** @param {boolean} on */
        function exploreURLState(on) {
            return {
                q:    on && explore.q ? explore.q : null,
                cols: on && explore.cols !== 'money' ? explore.cols : null,
                sort: on && explore.sort ? (explore.sort.dir === -1 ? '-' : '') + explore.sort.key : null,
            };
        }

        // setExploreState takes Explore's state from a URL or history entry.
        // An unknown column set is the first; an unknown sort is dropped when
        // the columns are known (renderExplore).
        /** @param {{q?: string | null, cols?: string | null, sort?: string | null}} s */
        function setExploreState(s) {
            const cols = queryAll('#explore-cols button').map(b => b.dataset.cols);
            const sort = s.sort || '';
            explore = {
                q: s.q || '',
                cols: s.cols && cols.includes(s.cols) ? s.cols : 'money',
                sort: sort ? { key: sort.replace(/^-/, ''), dir: sort.startsWith('-') ? -1 : 1 } : null,
            };
            const search = document.getElementById('explore-search');
            if (search instanceof HTMLInputElement) search.value = explore.q;
        }

        function loadExplore() {
            return drawAllCities('explore-loading', async () => renderExplore(await loadCityMetrics()));
        }

        // searchText is text as the search compares it: no case, accents or
        // punctuation, so "canada flintridge" finds La Cañada Flintridge and
        // "coeur dalene" Coeur d'Alene.
        /** @param {string} s */
        function searchText(s) {
            return s.normalize('NFD').replace(/[\p{M}'’.]/gu, '').toLowerCase().replace(/\p{P}/gu, ' ');
        }

        // exploreMatches reports whether every word of the search is in the
        // city's name or one of its tags.
        /** @param {CityMetrics} m @param {string[]} words */
        function exploreMatches(m, words) {
            const text = searchText([m.name].concat(cityTagsForSlug(m.slug).map(t => PvmtSelectors.tagLabel(t, TAG_DIMS))).join('\n'));
            return words.every(w => text.includes(w));
        }

        // renderExplore draws the table for the filters, search, column set
        // and sort in force.
        /** @param {{list: CityMetrics[], horizon: number}} metrics */
        function renderExplore(metrics) {
            const horizon = metrics.horizon;
            const all = figures(horizon);
            // PCI is what upkeep starts from, so it leads that set too.
            const shown = all.filter(f => f.group === explore.cols || (explore.cols === 'upkeep' && f.key === 'pci'));
            /** @type {PvmtTableColumn<CityMetrics>[]} */
            const columns = [{
                key: 'city', label: 'City', ascending: true, value: m => m.name, order: PvmtSelectors.byName, html: exploreCityHTML,
            }];
            shown.forEach((f, i) => {
                columns.push({
                    key: f.key, label: figureLabel(f), title: esc(f.note || ''),
                    cls: 'number' + (i >= 2 ? ' hide-sm' : ''),
                    value: m => figureOf(f, m, true), html: m => figureHTML(f, m, horizon),
                });
            });
            const sortKey = explore.sort && explore.sort.key;
            if (sortKey && !columns.some(c => c.key === sortKey)) {
                console.warn('Ignoring ?sort=' + sortKey + ': these columns have no such figure');
                explore.sort = null;
                if (activeTab() === 'explore-tab') Router.replace();
            }
            if (!exploreTable) {
                exploreTable = PvmtTable.create(/** @type {HTMLTableElement} */ (elementById('explore-table')), {
                    columns: columns, key: m => m.slug, noun: ['city', 'cities'], pager: elementById('explore-pager'),
                    sort: exploreSort(), empty: 'No city matches the search and filters.',
                    onSort: (s) => { explore.sort = s; Router.replace(); },
                    detail: exploreDetail,
                });
            }
            markPressed(queryAll('#explore-cols button'), b => b.dataset.cols === explore.cols);
            const words = searchText(explore.q).split(/\s+/).filter(Boolean);
            exploreTable.set(columns, exploreSort());
            const showing = JSON.stringify([explore.q, explore.cols, selectedTags]);
            exploreTable.setRows(metrics.list.filter(m => PvmtSelectors.matches(cityTagsForSlug(m.slug), selectedTags) && exploreMatches(m, words)), showing === exploreShown);
            exploreShown = showing;
            elementById('explore-content').hidden = false;
        }

        // ROW_PILL_DIMS are the tags an Explore row shows: the state is in the
        // city's name already. A tag every city has is left out, since it
        // would repeat on every row.
        const ROW_PILL_DIMS = ['group', 'size'].concat(DATA_DIMS);

        /** @param {CityMetrics} m */
        function exploreCityHTML(m) {
            return '<div class="city-cell">' + pickBox(m) + '<button type="button" class="row-toggle" aria-label="Details of ' + esc(m.name) + '"></button>' +
                '<div><button type="button" class="city-link" data-open-city="' + esc(m.slug) + '">' + esc(m.name) + '</button>' +
                '<div class="city-pills">' + cityTags(m.slug, ROW_PILL_DIMS).filter(canFilter).map(t => pillHTML(t)).join('') + '</div></div></div>';
        }

        // exploreDetail fills an opened row: every figure, what makes any of
        // them uncertain, and where the budget and condition come from, which
        // the city's own forecast.json carries and the rollup does not.
        /** @param {CityMetrics} m @param {HTMLElement} into */
        function exploreDetail(m, into) {
            const horizon = cityMetricsCache ? cityMetricsCache.horizon : DEFAULT_HORIZON_YEARS;
            const all = figures(horizon);
            const weak = cityTagsForSlug(m.slug).filter(t => PILL_NOTES[t] && PILL_NOTES[t].weak);
            into.innerHTML = '<div class="row-figures">' + FIGURE_GROUPS.map(g =>
                '<div><h4>' + g.label + '</h4><dl>' + all.filter(f => f.group === g.key).map(f =>
                    '<div><dt' + (f.note ? ' title="' + esc(f.note) + '"' : '') + '>' + figureLabel(f) + '</dt><dd>' + figureHTML(f, m, horizon) +
                    (f.detail && figureOf(f, m) !== null ? f.detail(m, horizon) : '') + '</dd></div>').join('') + '</dl></div>').join('') + '</div>' +
                '<ul class="row-notes">' + weak.map(t => '<li>' + esc(PILL_NOTES[t].note) + '.</li>').join('') + '</ul>' +
                '<div class="row-actions"><button type="button" data-open-city="' + esc(m.slug) + '">Open its finances</button>' +
                '<button type="button" data-open-city="' + esc(m.slug) + '" data-open-tab="map-tab">Show on map</button></div>';
            loadJSON(PvmtCommon.dataURL(cityPrefix(m.slug), 'forecast.json')).then((forecast) => {
                queryEl('.row-notes', into).insertAdjacentHTML('beforeend', sourceItems(roadsForecast(forecast)).join(''));
            });
        }

        {
            const search = document.getElementById('explore-search');
            if (search instanceof HTMLInputElement) search.addEventListener('input', () => {
                explore.q = search.value.trim();
                loadExplore();
                Router.replaceSoon();
            });
            queryAll('#explore-cols button').forEach(b => b.addEventListener('click', () => {
                explore.cols = b.dataset.cols || 'money';
                explore.sort = null;
                loadExplore();
                Router.replace();
            }));
        }

        // currentCitySlug is the slug of the city in view.
        function currentCitySlug() {
            return slugOfPrefix(DATA_PREFIX);
        }

        // ── Compare tab ──
        // Up to COMPARE_MAX columns side by side, each a city or a tag, whose
        // column is its typical city: the median over its cities. A column is
        // named by an id: a city's slug, a tag in its URL form ("group:Bay
        // Area"), or COMPARE_ALL for every city. comparePicks holds the ids
        // the reader chose; with none chosen the city in view is set against
        // its own tags. The tag filters do not touch it: it shows exactly the
        // columns picked.

        // COMPARE_PEER_DIMS are the dimensions the opening columns come from.
        // The data-quality ones describe a city's data, not the city.
        const COMPARE_PEER_DIMS = ['group', 'size', 'state'];
        // COMPARE_PEERS_MIN is the fewest cities whose median says something
        // about the city beside them.
        const COMPARE_PEERS_MIN = 5;

        // tagID is a tag's column id; tagOfID the tag back, undefined when no
        // city carries it.
        /** @param {string} tag @returns {string} */
        function tagID(tag) {
            return PvmtSelectors.urlTags({ [PvmtSelectors.dimOf(tag)]: [tag] }, TAG_DIMS)[0];
        }
        /** @param {string} id @returns {string | undefined} */
        function tagOfID(id) {
            return (TAG_DIMS || []).flatMap(d => d.values).map(v => v.tag).find(t => tagID(t) === id);
        }

        // compareLabel names a column.
        /** @param {string} id */
        function compareLabel(id) {
            if (id === COMPARE_ALL) return 'All cities';
            const city = cityBySlug(id);
            return city ? city.name : PvmtSelectors.tagLabel(tagOfID(id) || id, TAG_DIMS);
        }

        // parsePicks keeps the ids that name a city or a tag, once each, up
        // to COMPARE_MAX.
        /** @param {string[] | null | undefined} ids @returns {string[]} */
        function parsePicks(ids) {
            return Array.from(new Set(ids || [])).filter(id => id === COMPARE_ALL || !!cityBySlug(id) || !!tagOfID(id)).slice(0, COMPARE_MAX);
        }

        // peerColumns is the opening set for a city: itself and its tags, or
        // every city when none of its tags has enough of them.
        /** @param {string} slug @returns {string[]} */
        function peerColumns(slug) {
            const tags = cityTagsForSlug(slug);
            const peers = COMPARE_PEER_DIMS.flatMap(dim => tags.filter(t => PvmtSelectors.dimOf(t) === dim))
                .filter(t => CITIES.filter(c => (c.tags || []).includes(t)).length >= COMPARE_PEERS_MIN).map(tagID);
            return [slug].concat(peers.length > 0 ? peers : [COMPARE_ALL]).slice(0, COMPARE_MAX);
        }

        // compareColumns is the ids in view.
        function compareColumns() {
            return comparePicks.length > 0 ? comparePicks : peerColumns(currentCitySlug());
        }

        // setPicks is a reader's change of the columns, from Compare or
        // Explore. Dropping the last one returns to the opening set. It
        // resolves once they are drawn.
        /** @param {string[]} ids */
        async function setPicks(ids) {
            comparePicks = parsePicks(ids);
            syncPicks();
            if (activeTab() !== 'compare-tab') return;
            Router.push();
            await loadCompareData();
        }

        // focusUnpick moves the focus to the i-th button in list that drops a
        // column, or the last, or, with none left, the control that adds one.
        /** @param {Element} list @param {number} i */
        function focusUnpick(list, i) {
            const left = /** @type {NodeListOf<HTMLElement>} */ (list.querySelectorAll('[data-unpick]'));
            const next = left[Math.min(i, left.length - 1)] ||
                document.getElementById(activeTab() === 'compare-tab' ? 'compare-add' : 'explore-search');
            if (next) next.focus();
        }

        // pickPill is a column as a pill that drops it.
        /** @param {string} id */
        function pickPill(id) {
            const label = esc(compareLabel(id));
            return '<button type="button" class="pill" data-unpick="' + esc(id) + '" aria-label="Stop comparing ' + label + '">' + label + ' <span aria-hidden="true">×</span></button>';
        }

        // pickBox is Explore's checkbox for a city: off when there is no room
        // for another column.
        /** @param {CityMetrics} m */
        function pickBox(m) {
            const on = comparePicks.includes(m.slug);
            const full = !on && comparePicks.length >= COMPARE_MAX;
            return '<input type="checkbox" class="row-pick" data-pick="' + esc(m.slug) + '" aria-label="Compare ' + esc(m.name) + '"' +
                (on ? ' checked' : '') + (full ? ' disabled' : '') + ' title="' + (full ? COMPARE_FULL_NOTE : 'Compare this city') + '">';
        }

        // syncPicks shows the picks on Explore: each row's box, and the bar
        // that lists them and leads to Compare. The boxes change in place, so
        // the one just clicked keeps the focus.
        function syncPicks() {
            const full = comparePicks.length >= COMPARE_MAX;
            queryAll('#explore-table .row-pick').forEach((box) => {
                if (!(box instanceof HTMLInputElement)) return;
                box.checked = comparePicks.includes(box.dataset.pick || '');
                box.disabled = full && !box.checked;
                box.title = box.disabled ? COMPARE_FULL_NOTE : 'Compare this city';
            });
            const bar = document.getElementById('pick-bar');
            if (bar) {
                bar.hidden = comparePicks.length === 0;
                elementById('pick-full').textContent = full ? COMPARE_FULL_NOTE : '';
                queryEl('.pick-list', bar).innerHTML = comparePicks.map(pickPill).join('');
            }
            const tags = document.getElementById('compare-tags');
            if (tags) {
                tags.hidden = Object.keys(selectedTags).length === 0;
                tags.textContent = filterColumns().length > COMPARE_MAX ? 'Compare these tags (first ' + COMPARE_MAX + ' columns)' : 'Compare these tags';
            }
        }

        // filterColumns is what "Compare these tags" asks for: the cities
        // already picked, then a column for each filter in force.
        function filterColumns() {
            return comparePicks.filter(id => !!cityBySlug(id)).concat(PvmtSelectors.listTags(selectedTags, TAG_DIMS).map(tagID));
        }

        document.addEventListener('click', (e) => {
            const btn = /** @type {HTMLElement | null} */ (e.target instanceof Element ? e.target.closest('[data-unpick], [data-open-city]') : null);
            if (!btn) return;
            if (btn.dataset.unpick) {
                const list = btn.closest('.pick-list') || elementById('compare-table');
                const at = Array.from(list.querySelectorAll('[data-unpick]')).indexOf(btn);
                setPicks(compareColumns().filter(id => id !== btn.dataset.unpick)).then(() => focusUnpick(list, at));
                return;
            }
            const slug = btn.dataset.openCity || '';
            if (slug !== currentCitySlug()) selectCity(slug, { push: false });
            selectTab(btn.dataset.openTab || 'summary-tab');
        });
        {
            const table = document.getElementById('explore-table');
            if (table) table.addEventListener('change', (e) => {
                const box = e.target;
                if (!(box instanceof HTMLInputElement) || !box.dataset.pick) return;
                const slug = box.dataset.pick;
                setPicks(box.checked ? comparePicks.concat(slug) : comparePicks.filter(id => id !== slug));
            });
            /** @param {string} id @param {() => void} fn */
            const onClick = (id, fn) => {
                const el = document.getElementById(id);
                if (el) el.addEventListener('click', fn);
            };
            onClick('pick-go', () => selectTab('compare-tab'));
            // Both buttons hide themselves.
            onClick('pick-clear', () => { setPicks([]); elementById('explore-search').focus(); });
            onClick('compare-reset', async () => { await setPicks([]); elementById('compare-add').focus(); });
            onClick('compare-tags', () => {
                comparePicks = parsePicks(filterColumns());
                syncPicks();
                selectTab('compare-tab');
            });
            const add = selectById('compare-add');
            if (add) onChoose(add, async (id) => {
                await setPicks(compareColumns().concat(id));
                // The sixth column turns the list off under the focus.
                if (add.disabled) focusUnpick(elementById('compare-table'), COMPARE_MAX);
            });
        }

        function loadCompareData() {
            return drawAllCities('compare-loading', async () => renderCompare(await loadCityMetrics()));
        }

        // median is the middle of vals (the mean of the two middle ones when
        // they are even in number), null when there are none.
        /** @param {number[]} vals @returns {number | null} */
        function median(vals) {
            if (vals.length === 0) return null;
            const s = vals.slice().sort((a, b) => (a === b ? 0 : a < b ? -1 : 1));
            const mid = Math.floor(s.length / 2);
            return s.length % 2 === 1 ? s[mid] : (s[mid - 1] + s[mid]) / 2;
        }

        // compareColors keeps a column's color while it is in view, whatever
        // is added or dropped beside it.
        /** @param {string[]} ids */
        function compareColors(ids) {
            for (const id of compareSlots.keys()) if (!ids.includes(id)) compareSlots.delete(id);
            for (const id of ids) {
                if (compareSlots.has(id)) continue;
                const used = Array.from(compareSlots.values());
                compareSlots.set(id, Array.from({ length: COMPARE_MAX }, (_, i) => i + 1).find(n => !used.includes(n)) || 1);
            }
        }

        /**
         * One column: a city (one member) or a tag (all of its cities).
         * @typedef {{id: string, label: string, isCity: boolean, members: CityMetrics[], token: string}} CompareColumn
         */

        // renderCompare draws the columns in view: their table, then the
        // charts.
        /** @param {{list: CityMetrics[], horizon: number}} metrics */
        function renderCompare(metrics) {
            const ids = compareColumns();
            compareColors(ids);
            /** @type {CompareColumn[]} */
            const cols = ids.map((id) => {
                const tag = tagOfID(id);
                return {
                    id: id, label: compareLabel(id), isCity: !!cityBySlug(id), token: '--cat-' + compareSlots.get(id),
                    members: metrics.list.filter(m => id === COMPARE_ALL || m.slug === id || (tag !== undefined && cityTagsForSlug(m.slug).includes(tag))),
                };
            });
            const chosen = comparePicks.length > 0;
            elementById('compare-scope').textContent = chosen ? (cols.length > 3 ? cols.length + ' columns' : cols.map(c => c.label).join(' · ')) + ', side by side'
                : 'How does ' + currentCityName() + ' compare with cities like it?';
            elementById('compare-reset').hidden = !chosen;
            renderCompareAdd(ids);
            elementById('compare-table').innerHTML = compareTableHTML(cols, metrics.horizon);
            elementById('compare-content').hidden = false;
            drawCompareCharts(cols, metrics.horizon);
        }

        // renderCompareAdd fills the list a column is added from: tags with
        // how many cities each has, then the cities.
        /** @param {string[]} ids */
        function renderCompareAdd(ids) {
            const add = selectById('compare-add');
            if (!add) return;
            const full = ids.length >= COMPARE_MAX;
            /** @param {string} id @param {string} text */
            const option = (id, text) => (ids.includes(id) ? '' : '<option value="' + esc(id) + '">' + esc(text) + '</option>');
            add.innerHTML = '<option value="">+ Add a city or tag</option>' + option(COMPARE_ALL, 'All cities') +
                (TAG_DIMS || []).map(d => '<optgroup label="' + esc(d.label) + '">' + d.values.map(v =>
                    option(tagID(v.tag), v.label + ' (' + CITIES.filter(c => (c.tags || []).includes(v.tag)).length + ')')).join('') + '</optgroup>').join('') +
                '<optgroup label="Cities">' + CITIES.slice().sort(PvmtSelectors.byName).map(c => option(c.slug, c.name)).join('') + '</optgroup>';
            add.value = '';
            add.disabled = full;
            elementById('compare-full').textContent = full ? COMPARE_FULL_NOTE : '';
        }

        // compareTableHTML is the table: a column each, a row for every
        // figure, in the groups Explore's column sets have.
        /** @param {CompareColumn[]} cols @param {number} horizon */
        function compareTableHTML(cols, horizon) {
            const all = figures(horizon);
            // The dot is part of the name, so it stays beside one that wraps.
            /** @param {CompareColumn} c */
            const named = c => '<span class="cat-dot" style="background:var(' + c.token + ')"></span>' + esc(c.label);
            const head = cols.map(c => '<th scope="col"><div class="compare-head">' +
                (c.isCity ? '<button type="button" class="city-link" data-open-city="' + esc(c.id) + '">' + named(c) + '</button>' : '<span>' + named(c) + '</span>') +
                (cols.length > 1 ? '<button type="button" class="compare-drop" data-unpick="' + esc(c.id) + '" aria-label="Remove ' + esc(c.label) + '">×</button>' : '') + '</div>' +
                (c.isCity ? '<div class="city-pills">' + cityTagsHTML(c.id, DATA_DIMS) + '</div>'
                    : '<small>typical of ' + fmtNum(c.members.length) + (c.members.length === 1 ? ' city' : ' cities') + '</small>') + '</th>').join('');
            /** @param {Figure} f @param {CompareColumn} c */
            const cell = (f, c) => {
                if (c.isCity) return c.members.map(m => figureHTML(f, m, horizon) + (f.detail && figureOf(f, m) !== null ? '<small>' + f.detail(m, horizon) + '</small>' : '')).join('');
                const vals = c.members.map(m => figureOf(f, m)).filter(v => v !== null);
                const mid = median(vals);
                if (mid === null) return '<span class="no-figure" title="None of these cities has this figure">—</span>';
                const about = f.typical ? f.typical(c.members) : '';
                return f.fmt(mid, horizon) + (vals.length < c.members.length ? '<small>known for ' + fmtNum(vals.length) + ' of ' + fmtNum(c.members.length) + ' cities</small>' : '') +
                    (about ? '<small>' + about + '</small>' : '');
            };
            return '<thead><tr><td></td>' + head + '</tr></thead>' + FIGURE_GROUPS.map((g, i) =>
                // The names again, for a reader who has scrolled past them.
                '<tbody><tr class="compare-group"><th scope="rowgroup">' + g.label + '</th>' +
                cols.map(c => '<td class="number" aria-hidden="true">' + (i > 0 ? named(c) : '') + '</td>').join('') + '</tr>' +
                all.filter(f => f.group === g.key).map(f => '<tr data-figure="' + f.key + '"><th scope="row"' + (f.note ? ' title="' + esc(f.note) + '"' : '') + '>' + figureLabel(f) + '</th>' +
                    cols.map(c => '<td class="number">' + cell(f, c) + '</td>').join('') + '</tr>').join('') + '</tbody>').join('');
        }

        // priced is a column's cities whose per-area dollars can be drawn:
        // with a forecast, an area to divide by, and every layer it prices.
        /** @param {CompareColumn} c */
        function priced(c) {
            return c.members.filter(m => m.unranked.length === 0 && m.baselineYears.length > 0 && m.scopeAreaLarge > 0);
        }

        // drawCompareCharts draws the columns' charts. The dollars are per
        // unit of area, so a small and a large city compare fairly; a tag's
        // are the median over its cities, year by year.
        /** @param {CompareColumn[]} cols @param {number} horizon */
        function drawCompareCharts(cols, horizon) {
            destroyCharts(compareCharts);
            const per = areaLargeUnitSingular();
            elementById('compare-cost-title').textContent = horizon + '-year backlog per ' + per;
            elementById('compare-need-title').textContent = 'Year 1 vs year ' + horizon + ' need per ' + per;
            const drawn = cols.filter(c => priced(c).length > 0);
            const left = cols.filter(c => !drawn.includes(c)).map(c => c.label);
            queryAll('#compare-tab [data-left-out]').forEach((el) => {
                el.textContent = left.length > 0 ? 'Left out for want of data: ' + left.join('; ') + '.' : '';
            });

            /** @param {CityMetrics} m @param {number} i */
            const backlogAt = (m, i) => {
                const y = m.baselineYears[i];
                return y ? y.deferred_backlog / (y.area > 0 ? toAreaLarge(y.area) : m.scopeAreaLarge) : null;
            };
            const years = Array.from({ length: horizon }, (_, i) => i);
            compareCharts.push(yearlyLines('compare-cost-chart', years.map(i => 'Year ' + (i + 1)), 'Backlog per ' + per + ' ($)', drawn.map(c => ({
                label: c.label, token: c.token,
                data: years.map(i => median(priced(c).map(m => backlogAt(m, i)).filter(v => v !== null))),
            })), true));

            // Two grays, now and later: the columns' colors and the road
            // classes' violet mean something else on this tab.
            compareCharts.push(drawChart(canvasById('compare-need-chart'), {
                type: 'bar',
                data: {
                    labels: drawn.map(c => c.label),
                    datasets: [
                        { label: 'Year 1', data: drawn.map(c => median(priced(c).map(m => m.year1PerAreaUnit))), backgroundColor: themed('--evidence-2') },
                        { label: 'Year ' + horizon, data: drawn.map(c => median(priced(c).map(m => m.horizonNeed / m.horizonAreaLarge))), backgroundColor: themed('--evidence-5') },
                    ],
                },
                options: {
                    responsive: true,
                    scales: { y: { ...moneyAxis('Need per ' + per + ' ($)'), beginAtZero: true } },
                    plugins: { verticalCrosshair: false, legend: { position: 'top' }, tooltip: { callbacks: { label: (ctx) => ctx.dataset.label + ': ' + fmtMoney(Number(ctx.raw)) } } },
                },
            }));

            // Kinds of road are a hierarchy, so they stack and shade in its
            // order; a class outside it is Other, muted. A tag's bar averages
            // its cities' shares, which still sum to 100.
            const mixed = cols.map(c => ({ label: c.label, shares: c.members.map(roadShares).filter(s => s !== null) })).filter(c => c.shares.length > 0);
            const kinds = ROAD_KINDS.filter(k => mixed.some(c => c.shares.some(s => s[k.label] > 0)));
            compareCharts.push(drawChart(canvasById('compare-mix-chart'), {
                type: 'bar',
                data: {
                    labels: mixed.map(c => c.label),
                    datasets: kinds.map(k => ({
                        label: k.label,
                        data: mixed.map(c => c.shares.reduce((sum, s) => sum + (s[k.label] || 0), 0) / c.shares.length),
                        backgroundColor: themed(k.token),
                    })),
                },
                options: {
                    responsive: true,
                    scales: { x: { stacked: true }, y: { stacked: true, max: 100, title: { display: true, text: '% of Road Network' }, ticks: { callback: v => v + '%' } } },
                    plugins: { verticalCrosshair: false, legend: { position: 'top' }, tooltip: { callbacks: { label: ctx => ctx.dataset.label + ': ' + Number(ctx.raw).toFixed(1) + '%' } } },
                },
            }));
        }

        // roadShares is a city's road area by kind (ROAD_KINDS), in percent;
        // null without roads.
        /** @param {CityMetrics} m @returns {Record<string, number> | null} */
        function roadShares(m) {
            /** @type {[string, number][]} */
            const areas = Object.entries(m.cohorts);
            const total = areas.reduce((s, [, v]) => s + v, 0);
            if (!(total > 0) || m.unranked.includes('roads')) return null;
            /** @type {Record<string, number>} */
            const shares = {};
            areas.forEach(([cls, area]) => {
                const kind = (ROAD_KINDS.find(k => k.classes.includes(cls)) || ROAD_KINDS[ROAD_KINDS.length - 1]).label;
                shares[kind] = (shares[kind] || 0) + area / total * 100;
            });
            return shares;
        }

        // Whole-config region rollup: treat every city as one fiscal entity
        // and sum element-wise over what Compare already fetched. Honors the
        // active scope (extractMetrics reads currentScope live) and re-runs on
        // every scope toggle, so it must be free of one-shot side-effects.
        // incompleteNote names the cities whose totals leave out a layer that
        // was never ingested, so a summed figure does not pass for complete.
        /** @param {CityMetrics[]} allMetrics */
        function incompleteNote(allMetrics) {
            const gaps = allMetrics.filter((m) => { return m.unranked.length > 0; })
                .map((m) => { return m.name + ' (' + unrankedLabel(m).toLowerCase() + ')'; });
            return gaps.length > 0 ? ' Totals omit or undercount layers with no or partial data: ' + gaps.join('; ') + '.' : '';
        }

        /** @param {PvmtCityData[]} cityData */
        function renderAggregate(cityData) {
            const allMetrics = cityData.map(extractMetrics);
            const fc = allMetrics.filter((m) => { return m.hasForecasts && m.baselineYears.length > 0; });

            // Does the region as a whole support both scopes? Drives the
            // region-wide scope-toggle reveal (maybeRevealScopeToggle).
            regionHasBothScopes = cityData.some((city) => {
                return city.scenarios && city.scenarios.city && city.scenarios.all;
            });
            maybeRevealScopeToggle();

            // The horizon and each city's figures at it, by the same call
            // Compare makes. The summed trajectories below run to it too, so
            // the headline backlog is the backlog chart's final point.
            const horizonYears = applyRegionHorizon(allMetrics);

            // Region area sums (every city, forecast or not).
            const typeTotals = RESOURCE_TYPES.map(() => 0);
            let totalNetwork = 0, totalCityArea = 0, totalPaved = 0, totalSpaces = 0;
            allMetrics.forEach((m) => {
                RESOURCE_TYPES.forEach((t, i) => { typeTotals[i] += m[t + 'AreaLarge']; });
                totalSpaces += m.parkingSpaces || 0;
                totalNetwork += m.totalAreaLarge; totalCityArea += m.cityAreaLarge;
                // Union-based paved area (large units) for an apples-to-apples
                // Paved Share that matches the Map/Compare Paved Share, instead of the
                // overlap-double-counting per-resource sum (totalNetwork).
                totalPaved += toAreaLarge(m.totalPavedSqM || 0);
            });

            // Dollar + PCI sums over forecast cities only, so the weighted PCI
            // denominator and the trajectories stay honest. The area is the one
            // the scope's dollars and PCI cover (scopeAreaLarge), not the
            // all-jurisdiction Maintained Area above.
            let fcArea = 0, fcYear1Area = 0, pciWeighted = 0, regionYear1 = 0, regionBacklog = 0;
            fc.forEach((m) => {
                fcArea += m.scopeAreaLarge;
                fcYear1Area += m.year1AreaLarge;
                pciWeighted += (m.baselineYears[0].pci || 0) * m.scopeAreaLarge;
                regionYear1 += m.baselineYears[0].annual_need || 0;
                regionBacklog += m.horizonBacklog;
            });
            const weightedPCI = fcArea > 0 ? pciWeighted / fcArea : null;
            // The year-1 need over the year-1 area it prices, as Compare's
            // per-area need divides.
            const perArea = fcYear1Area > 0 ? regionYear1 / fcYear1Area : null;
            const unit = areaLargeUnit();
            // Growth, or a city without a forecast, sets the area divided by
            // apart from the Maintained Area card's, so say which it is.
            const perAreaSub = fc.length === 0 ? 'No forecast data for these cities' :
                'Year-1 need ÷ ' + (fmtNum(fcYear1Area) === fmtNum(totalNetwork) ? 'the maintained area'
                    : fmtNum(fcYear1Area) + ' ' + unit + ', the maintained area' +
                        (fmtNum(fcYear1Area) !== fmtNum(fcArea) ? ' after a year of growth' : '') +
                        (fc.length < allMetrics.length ? ' in the cities with a forecast' : '')) +
                ' (' + scopeName() + ')';
            // A config with cities but no computed forecasts (e.g. exported
            // before `forecast`) has no horizon; drop the "N-Year" prefix and
            // dash out the forecast-dependent figures rather than show "0-Year".
            const hasFc = fc.length > 0;
            const horizon = hasFc ? horizonYears + '-year ' : '';

            // Cities with no parking at all have no spaces; ones with parking
            // and no spaces were computed before the estimate.
            const noParking = allMetrics.every(m => m.measured && !m.unranked.includes('parking') && !(m.parkingAreaLarge > 0));

            // Headline cards.
            elementById('aggregate-headlines').innerHTML = [
                headlineTile('Maintained area', fmtNum(totalNetwork) + ' ' + unit, 'Roads + parking + sidewalks, ' + scopeName() + ', across ' + allMetrics.length + (allMetrics.length === 1 ? ' city' : ' cities')),
                headlineTile('Paved share', totalCityArea > 0 ? pct1(totalPaved / totalCityArea) : '—', 'Of the cities’ land, ' + scopeName() + ', shared ground counted once'),
                // baselineYears[0] is year 1, after one year's decay from the
                // configured starting PCI, so say so.
                headlineTile('Area-weighted PCI', weightedPCI === null ? '—' : weightedPCI.toFixed(0), 'Year-1 condition, after one year of decay with no spend'),
                headlineTile('Year-1 need', hasFc ? fmtMoney(regionYear1) : '—', 'Year 1\'s share of the treatment cycle, before any backlog; the hold-steady budget is on Forecast'),
                headlineTile(capitalize(horizon + 'backlog'), hasFc ? fmtMoney(regionBacklog) : '—', hasFc ? 'Repairs put off by year ' + horizonYears + ' if nothing is spent, on roads, parking and sidewalks' : 'No forecast data for these cities'),
                headlineTile('Year-1 need per ' + areaLargeUnitSingular(), perArea === null ? '—' : fmtMoney(perArea, { full: true }), perAreaSub),
                headlineTile('Parking spaces', totalSpaces > 0 || noParking ? fmtNum(totalSpaces) : '—', 'Lots and garages, ' + scopeName() + ': OSM capacity, else footprint ÷ ' + lotAreaText(PARKING_SPACE_SQM) + '/space')
            ].join('');

            // Forecast divergence note: per-city [forecast] can override
            // every setting that moves a city's dollars (initial PCI, decay,
            // growth, treatment cycle, cost multiplier, cost tiers), and summed
            // dollars would then mix cost bases. forecast_seed.json carries
            // them all. The horizon is one per config, so it is not part of
            // the signature.
            /** @type {Record<string, boolean>} */
            const sigs = {};
            cityData.forEach((city, idx) => {
                if (!allMetrics[idx].hasForecasts || !city.seed) return;
                const s = city.seed;
                sigs[JSON.stringify([s.initial_pci, s.decay_rate, s.growth_rate, s.treatment_cycle_years,
                    s.cost_multiplier, s.cost_tiers])] = true;
            });
            const noteEl = elementById('aggregate-divergence-note');
            if (Object.keys(sigs).length > 1) {
                noteEl.hidden = false;
                noteEl.textContent = 'Heads up: these cities use different forecast settings ' +
                    '(initial PCI, decay, growth, treatment cycle, cost multiplier or cost tiers). ' +
                    'Summed dollars may mix cost bases.';
            } else {
                noteEl.hidden = true;
            }

            // Dynamic, horizon-derived chart titles (never hardcode the number).
            elementById('agg-cost-title').textContent = capitalize('yearly need' + (hasFc ? ' over ' + horizonYears + ' years' : ''));
            elementById('agg-backlog-title').textContent = capitalize(horizon + 'backlog');

            // Element-wise summed trajectories to the horizon. A city whose
            // forecast stops short carries its last year forward, the value
            // its row in the contribution table shows.
            const yearLabels = [], costSeries = [], backlogSeries = [];
            for (let y = 0; y < horizonYears; y++) {
                let needSum = 0, backSum = 0;
                fc.forEach((m) => {
                    // fc holds only cities with a forecast year, so there is one.
                    const at = /** @type {PvmtScenarioYear} */ (yearAtHorizon(m.baselineYears, y + 1));
                    needSum += at.annual_need || 0;
                    backSum += at.deferred_backlog || 0;
                });
                yearLabels.push('Year ' + (y + 1));
                costSeries.push(needSum);
                backlogSeries.push(backSum);
            }
            destroyCharts(aggregateCharts);

            aggregateCharts.push(
                yearlyLines('aggregate-cost-chart', yearLabels, 'Yearly need ($)', [{ label: 'Yearly need', data: costSeries, token: '--series' }]),
                yearlyLines('aggregate-backlog-chart', yearLabels, 'Backlog ($)', [{ label: 'Backlog', data: backlogSeries, token: '--series' }]));

            aggregateCharts.push(drawChart(canvasById('aggregate-mix-chart'), {
                type: 'bar',
                data: {
                    labels: RESOURCE_TYPES.map(t => RESOURCE_NAMES[t]),
                    datasets: [{ label: 'Maintained area (' + unit + ')', data: typeTotals, backgroundColor: RESOURCE_TYPES.map(t => layerColors[t]) }]
                },
                options: {
                    indexAxis: 'y',
                    responsive: true,
                    scales: { x: { beginAtZero: true, title: { display: true, text: 'Maintained area (' + unit + ')' }, ticks: { callback: function(v) { return fmtNum(Number(v)); } } } },
                    plugins: { verticalCrosshair: false, legend: { display: false }, tooltip: { callbacks: { label: function(c) { return fmtNum(Number(c.raw)) + ' ' + unit; } } } }
                }
            }));

            // Per-city contribution table: what each city adds to the totals.
            /** @param {string} key @param {string} label @param {(m: CityMetrics) => number} of @param {(v: number) => string} fmt @returns {PvmtTableColumn<CityMetrics>} */
            const forecastCol = (key, label, of, fmt) => ({
                key: key, label: label, cls: 'number',
                value: (m) => m.hasForecasts ? of(m) : null,
                html: (m) => m.hasForecasts ? fmt(of(m)) : '—',
            });
            /** @param {number} total */
            const shareOf = (total) => (/** @type {number} */ v) => total > 0 ? pct1(v / total) : '—';
            /** @type {PvmtTableColumn<CityMetrics>[]} */
            const columns = [
                { key: 'name', label: 'City', ascending: true, value: m => m.name, order: PvmtSelectors.byName,
                  html: m => esc(m.name) + (m.hasForecasts ? shortSeriesNote(m) : ' <span class="fig-note" title="No forecast data">(no forecast)</span>') },
                { key: 'area', label: 'Maintained area', cls: 'number', title: 'Roads + parking + sidewalks in the scope in view, summed as the forecast prices them',
                  value: m => m.totalAreaLarge, html: m => fmtNum(m.totalAreaLarge) + ' ' + unit },
                forecastCol('need', 'Year-1 need', m => m.year1Need, fmtMoney),
                forecastCol('need-share', 'Year-1 share', m => m.year1Need, shareOf(regionYear1)),
                forecastCol('backlog', hasFc ? horizonYears + '-year backlog' : 'Backlog', m => m.horizonBacklog, fmtMoney),
                forecastCol('backlog-share', 'Backlog share', m => m.horizonBacklog, shareOf(regionBacklog)),
            ];
            if (!contribTable) {
                contribTable = PvmtTable.create(/** @type {HTMLTableElement} */ (elementById('aggregate-contrib-table')), {
                    columns: columns, key: m => m.slug, noun: ['city', 'cities'], pager: elementById('aggregate-contrib-pager'),
                    sort: contribSort, onSort: (s) => { contribSort = s; },
                });
            }
            contribTable.set(columns, contribSort);
            contribTable.setRows(allMetrics);

            const excluded = allMetrics.length - fc.length;
            elementById('aggregate-footnote').textContent =
                'Area-weighted PCI is each city’s condition after a year with no spending, weighted by its maintained area. ' +
                'The charts add up the cities’ forecasts with no spending' +
                (excluded > 0 ? ' (' + excluded + ' without a forecast left out)' : '') +
                '. Costs are in today’s dollars.' +
                incompleteNote(allMetrics);

            elementById('aggregate-content').hidden = false;
        }

        // Start loading: the city's forecast, the page in view, the snapshot
        // list, and the forecast simulator. The city's map files start with the
        // map (startMapData).
        loadFinancials();
        loadTab(activeTab());
        loadSnapshots(currentCitySlug(), bootSnapshot);
        // A page that runs the simulator has just booted it (loadTab). Elsewhere
        // it waits until the map has drawn and the browser is idle, so its
        // ~1 MB download does not compete with the hex grid on first paint.
        // The page works without it (the static exports stand in), so a
        // browser with no WebAssembly is not an error.
        {
            const idle = window.requestIdleCallback || ((fn) => setTimeout(fn, 0));
            if (!window._map) bootWasm();
            else window._map.once('idle', () => idle(bootWasm));
        }
