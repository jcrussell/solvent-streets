        // ---- Template-injected payload (same wiring as index.html.tmpl) -------
        // Config injected by the template as window.PVMT_CONFIG (see
        // TemplateData.GameConfigJSON in internal/export/meta.go).
        const PVMT_CONFIG = window.PVMT_CONFIG;
        const CENTER = PVMT_CONFIG.center;
        // The Go package's forecast defaults, for a value the city's seed
        // omits. The seed itself is the city's forecast_seed.json, fetched at
        // boot; every forecast setting the board uses comes from it.
        const FORECAST_DEFAULTS = PVMT_CONFIG.forecast_defaults;
        // Single-city: data files are at data/<file> (DATA_PREFIX ''). Multi-city:
        // the live server injects the active city's slug (it re-renders per
        // ?city=<slug>); a static host leaves ActiveSlug empty, so the block below
        // resolves the city client-side from ?city= against the selector options.
        let DATA_PREFIX = /** @type {string} */ (PVMT_CONFIG.data_prefix);
        // Back-to-map target: absolute on the live server, relative on a static
        // host so navigation stays inside the exported tree wherever it is
        // mounted (e.g. a project subpath like /solvent-streets/).
        const MAP_HREF = PVMT_CONFIG.map_href;
        // mapHref is MAP_HREF carrying the active city and tag filters, so
        // the Map links (top bar and end banner) land on the dashboard's view
        // of the same selection — the reverse of the dashboard's Play link
        // (syncPlayLink in app.js). syncMapLinks keeps both in step, and the
        // About link, which opens the dashboard's About tab on the same
        // selection.
        let mapHref = MAP_HREF;
        /** @param {string} slug @param {PvmtFilters} filters */
        function syncMapLinks(slug, filters) {
            const query = PvmtSelectors.linkQuery(slug, filters, PVMT_CONFIG.tag_dimensions);
            mapHref = MAP_HREF + query;
            for (const a of document.querySelectorAll('a.map-link')) a.setAttribute('href', mapHref);
            const about = new URLSearchParams(query);
            about.set('tab', 'about');
            for (const a of document.querySelectorAll('a.about-link')) a.setAttribute('href', MAP_HREF + '?' + about);
        }
        // Number and money formatting, the error banner and the JSON fetch
        // wrapper are the shared ones from common.js, which the page loads
        // before this script.
        const { fmtNum, fmtMoney, shownPCI, markPressed, showError, loadJSON } = PvmtCommon;

        // Typed DOM accessors (common.js), as in app.js.
        const { elementById, inputById, selectById, queryAll } = PvmtCommon;
        const { roadsForecast, citedBudget, fundedShareText, inYearsText, hexgridReadable, hexScope } = PvmtCommon;

        // City dropdown (multi-city only). PvmtSelectors.openOn settles the
        // ?tag= filters and the city as it does on the dashboard; this page
        // has no control to change the filters, only the chip that clears
        // them. Changing the city reloads to <current-path>?city=<slug> — a
        // full reload is the clean reset for the stateful board (MapLibre
        // source + WASM game state + timers), and using location.href keeps
        // us on play.html (static) or /play (server). Clearing the filters
        // keeps the city, so it only rewrites the URL.
        // navigateTo is the one place the play page leaves for another URL; a
        // function declaration so the jsdom specs can observe it (jsdom cannot
        // navigate).
        /** @param {URL} u */
        function navigateTo(u) {
            // Test seam: jsdom cannot navigate, so the harness installs
            // window.__pvmtNavigate to observe where the page would have gone.
            if (typeof window.__pvmtNavigate === 'function') { window.__pvmtNavigate(u); return; }
            location.assign(u);
        }
        {
            const sel = selectById('city-select');
            if (sel) {
                const cities = PVMT_CONFIG.cities || [];
                const dims = PVMT_CONFIG.tag_dimensions;
                // On the live server the page was rendered FOR one city: its
                // data prefix, HUD title and seed are baked in.
                const served = PvmtCommon.slugOfPrefix(DATA_PREFIX);
                let { slug, filters } = PvmtSelectors.openOn(sel, cities, dims, new URLSearchParams(location.search), served || sel.value);
                /** @param {string} city */
                const urlFor = (city) => {
                    const u = new URL(location.href);
                    u.searchParams.delete('tag');
                    PvmtSelectors.urlTags(filters, dims).forEach(t => u.searchParams.append('tag', t));
                    u.searchParams.set('city', city);
                    return u;
                };
                // When the URL asks for another city than the one served, the
                // only consistent state is a re-render, so navigate to it. A
                // static page loads the city's data itself.
                if (served) {
                    if (slug && slug !== served) navigateTo(urlFor(slug));
                } else if (slug) {
                    DATA_PREFIX = PvmtCommon.cityPrefix(slug);
                }
                // The heading names the city the board shows; on a static host
                // that can be a ?city= other than the one the page was built
                // to open on.
                const heading = document.getElementById('hud-city');
                const shown = sel.selectedOptions[0];
                if (heading && shown) heading.textContent = shown.textContent;
                const syncFilters = () => {
                    PvmtSelectors.syncFilterChip(document, cities, filters, dims);
                    syncMapLinks(slug, filters);
                };
                syncFilters();
                sel.addEventListener('change', () => { navigateTo(urlFor(sel.value)); });
                // Back to this page restores the menu as it was left, on the
                // city navigated to; the board is still this one's.
                window.addEventListener('pageshow', () => { if (slug) sel.value = slug; });
                const chip = document.getElementById('filter-chip');
                if (chip) chip.addEventListener('click', () => {
                    filters = {};
                    slug = PvmtSelectors.rebuildCitySelect(sel, cities, dims, filters, slug);
                    syncFilters();
                    history.replaceState(null, '', urlFor(slug));
                    sel.focus();
                });
            }
        }

        // ---- The data's date ---------------------------------------------------
        // showDataDate dates the board's data under the city's name, as the
        // dashboard's panel does: "Snapshot of" and the city's
        // snapshot_date, from its meta.json. The page is not rendered per
        // city on a static host, so the date comes with the city's files; a
        // city without one leaves the line hidden.
        /** @param {{snapshot_date?: string} | null} meta */
        function showDataDate(meta) {
            const date = meta && meta.snapshot_date;
            for (const el of queryAll('.data-date')) {
                el.textContent = date ? 'Snapshot of ' + date : '';
                el.hidden = !date;
            }
        }
        loadJSON(PvmtCommon.dataURL(DATA_PREFIX, 'meta.json'), { silent404: true }).then(showDataDate);

        // ---- Tunables --------------------------------------------------------
        // Real-time → sim-time conversion: 1 sim-year ~ 3 real seconds.
        const SIM_YEARS_PER_SEC = 1 / 3;
        // Throttle WASM ticks to ~10/s regardless of frame rate.
        const TICK_INTERVAL_MS = 100;
        // Cap catch-up after the tab is backgrounded (rAF pauses, so the first
        // frame back reports a huge elapsed). Without this, one giant Tick
        // over-accrues backlog and can trip the loss ceiling — an instant,
        // spurious "game over" purely from tabbing away.
        const MAX_FRAME_MS = 250;
        // How long a finger's first points wait for a second one (startTouch).
        const PINCH_WAIT_MS = 80;
        // How soon after a touch a mouse press is the browser's echo of it.
        const TAP_CLICK_MS = 700;
        // The PCI ramp, band 0 (worst) … band N-1 (best): the dashboard's
        // map ramp (--metric-seq-*), darkest first. It runs one way in
        // lightness, so the bands read in order with a color vision
        // deficiency too (__tests__/palette.test.mjs measures it). Go owns
        // the band assignment (game.BandForPCI), JS only maps band→color
        // here. The palette length must match Go's game.BandCount, injected
        // below — checked at boot so a Go-side change can't silently gray out
        // bands. The colors are theme tokens, read once: the page has no
        // theme switch of its own.
        const { cssVar } = PvmtCommon;
        const BAND_COUNT = PVMT_CONFIG.band_count;
        const BAND_COLORS = [6, 5, 4, 3, 2, 1].map(stop => cssVar('--metric-seq-' + stop));
        const GRAVEL_COLOR = cssVar('--play-gravel');
        // The legend's ramp and gravel swatch are drawn from the same two
        // values the map paints with.
        function paintLegend() {
            for (const bar of queryAll('#legend .legend-bar')) {
                bar.style.backgroundImage = 'linear-gradient(90deg, ' + BAND_COLORS.join(', ') + ')';
            }
            for (const swatch of queryAll('#legend .gravel-swatch')) {
                swatch.style.backgroundColor = GRAVEL_COLOR;
            }
        }
        paintLegend();
        const HEX_SOURCE = 'play-board';
        const HEX_FILL = 'play-fill';

        // callWasm calls a window.gameXxx export of the forecast WASM and returns
        // its parsed state; a failure is shown in the error banner and returns
        // null.
        /** @param {string} fnName @param {...any} args */
        function callWasm(fnName, ...args) {
            return PvmtCommon.callWasm(fnName, args);
        }

        // ---- Map setup -------------------------------------------------------
        // A browser that cannot draw the map cannot play: it gets a note in
        // the board's place (PvmtCommon.createMap) and the board never boots,
        // so no start screen shows; the city and filter selects still work.
        const drawnMap = PvmtCommon.createMap({
            container: 'map',
            style: PvmtCommon.osmStyle(),
            center: CENTER,
            zoom: 13,
            // Always the full line: the panels sit above it (#bottom-dock).
            attributionControl: { compact: false }
        }, 'This browser can\u2019t draw the map, so Play can\u2019t run here: it needs WebGL, which is turned off or unsupported.');
        const map = drawnMap || PvmtCommon.inertMap();
        if (drawnMap) map.addControl(new maplibregl.NavigationControl(), 'top-right');
        else elementById('loading').style.display = 'none';
        // styleReady resolves once the style is parsed, which is all the board
        // needs (addSource/addLayer). 'load' alone is not enough: it waits for
        // every first-view basemap tile, so a tile server that hangs or is
        // unreachable would leave "Loading board…" up for good.
        // Registered here, at construction, so neither event can fire unheard.
        const styleReady = new Promise(resolve => {
            map.once('style.load', resolve);
            map.once('load', resolve);
        });

        // ---- Board framing -----------------------------------------------------
        // boardBounds is the board's [[west, south], [east, north]] extent, set
        // at boot; fitBoard frames it.
        /** @type {[[number, number], [number, number]] | null} */
        let boardBounds = null;
        /**
         * @param {any[]} features
         * @returns {[[number, number], [number, number]] | null}
         */
        function boardExtent(features) {
            /** @type {number[][][]} */
            const rings = [];
            PvmtCommon.eachPolygon(features, poly => { for (const ring of poly) rings.push(ring); });
            return PvmtCommon.ringsBounds(rings);
        }

        // boardFitPadding is the padding a fit to the board uses: the HUD and
        // the bottom dock's panels float over the map (on a phone the HUD is a
        // strip across the top and the dock one across the bottom), so each
        // pads the side it covers (PvmtCommon.fitPadding).
        function boardFitPadding() {
            return PvmtCommon.fitPadding(document.getElementById('map'),
                ['hud', 'controls', 'legend'].map(id => document.getElementById(id)));
        }
        function fitBoard() {
            if (boardBounds) map.fitBounds(boardBounds, { padding: boardFitPadding() });
        }

        // ---- Game state (JS holds only view/loop state, never rules) ---------
        // Treatments are always automatic: the engine picks the right tier per hex by
        // its condition. There is no manual tier selector, so this is fixed at 'auto'.
        const selectedTier = 'auto';
        let gameStatus = 'running';
        /** @type {number | null} */
        let rafId = null;
        let lastFrameTs = 0;
        let tickAccumMs = 0;
        // simSpeed multiplies sim-time per tick (1×/2×/4×); a view preference, so
        // it is NOT part of gameConfig and survives reset/horizon changes.
        let simSpeed = 1;
        // gameConfig is the last config handed to gameInit; reset()/horizon reuse
        // it. lastState/peakBacklog feed the end-of-game summary. gameConfig
        // is null until boot builds it, but typed non-null: the start overlay
        // and its projection only run once it exists, and the entry points
        // that can run before then check it.
        /** @type {PvmtGameConfig} */
        let gameConfig = /** @type {PvmtGameConfig} */ (/** @type {unknown} */ (null));
        /** @type {PvmtGameState | null} */
        let lastState = null;
        let peakBacklog = 0;
        // Paint-brush view state. The brush is always on: left-drag paints, so
        // dragPan is disabled and right-drag pans instead (see boot). brushSize is
        // the pixel radius; brushStroke dedupes hexes within one drag so each is
        // treated at most once. panning/panLast track an in-progress right-drag pan.
        let brushSize = 24;
        let painting = false;
        /** @type {Set<string> | null} */
        let brushStroke = null;
        let panning = false;
        /** @type {maplibregl.Point | null} */
        let panLast = null;

        // applyState: O(changed) repaint via setFeatureState + HUD refresh.
        // Colors come entirely from Go's band output (see BAND_COLORS / paint).
        /** @param {PvmtGameState | null} state */
        function applyState(state) {
            if (!state) return;
            lastState = state;
            if (Array.isArray(state.changed)) {
                for (const c of state.changed) {
                    map.setFeatureState(
                        { source: HEX_SOURCE, id: c.id },
                        { band: c.band, closed: !!c.closed }
                    );
                }
            }
            updateHUD(state);
            if (state.status && state.status !== gameStatus) {
                gameStatus = state.status;
                onStatusChange(gameStatus);
            }
        }

        /** @param {PvmtGameState} state */
        function updateHUD(state) {
            if (state.deferred_backlog != null && state.deferred_backlog > peakBacklog) peakBacklog = state.deferred_backlog;
            const endless = !!(gameConfig && gameConfig.endless);
            const horizon = gameConfig ? gameConfig.horizon_years : FORECAST_DEFAULTS.horizon_years;
            const yr = state.year != null ? state.year.toFixed(1) : '0';
            elementById('hud-year').textContent =
                endless ? (yr + ' (Endless)') : (yr + (horizon ? ' / ' + horizon : ''));
            const treasuryEl = elementById('hud-treasury');
            treasuryEl.textContent = fmtMoney(state.treasury);
            // Out of funds: can't afford the cheapest treatment anywhere (Go computes
            // this). Flag the treasury red and show the standing warning.
            const broke = !!state.out_of_funds;
            treasuryEl.classList.toggle('broke', broke);
            elementById('hud-funds-warn').style.display = broke ? 'block' : 'none';
            elementById('hud-pci').textContent =
                state.network_pci != null ? String(shownPCI(state.network_pci)) : '—';
            elementById('hud-backlog').textContent = fmtMoney(state.deferred_backlog);
        }

        /**
         * finalPCI is the end banner's whole-number PCI. After a PCI-floor loss
         * it is floored, not rounded: the network fell below the floor, and
         * 29.6 rounded to 30 would read as the floor itself.
         * @param {PvmtGameState} s the final state
         */
        function finalPCI(s) {
            return s.loss_reason === 'pci_floor' ? Math.floor(s.network_pci) : shownPCI(s.network_pci);
        }

        /**
         * lossText is the end banner's headline and explanation for a lost
         * game, from the condition Go reports as loss_reason. A backlog loss
         * with a treasury still holding a year's budget (or with nothing ever
         * treated) is money left unspent, not a budget decay outran: the
         * treasury only pays for the roads the player treats.
         * @param {PvmtGameState} s the final game state
         * @returns {{headline: string, sub: string}}
         */
        function lossText(s) {
            if (s.loss_reason === 'pci_floor') {
                return { headline: 'Roads failed.', sub: 'Network PCI fell below the failing floor — game over.' };
            }
            if (s.loss_reason === 'closures') {
                return { headline: 'Roads closed.', sub: 'More than half the network has closed to gravel — game over.' };
            }
            const treated = s.treatment_count || 0;
            // Only money actually left over is "unspent": at a $0 budget there
            // was never any to spend.
            const unspent = s.treasury > 0 && (treated === 0 || s.treasury >= s.annual_budget);
            if (s.loss_reason === 'backlog' && unspent) {
                return {
                    headline: 'Network insolvent.',
                    sub: fmtMoney(s.treasury) + ' went unspent' +
                        (treated === 0 ? ' and no roads were treated' : '') +
                        ', so deferred repairs piled up. The treasury only pays for roads you treat: drag over the map to treat them.'
                };
            }
            return { headline: 'Network insolvent.', sub: 'Deferred repairs outran the budget — game over.' };
        }

        /** @param {string} status */
        function onStatusChange(status) {
            if (status === 'running') return;
            stopLoop();
            const s = lastState || /** @type {PvmtGameState} */ ({});
            // The share of the board's road area that closed, as the
            // closures loss measures it.
            const gravelPct = 100 * (s.closed_share || 0);
            const won = status === 'won';
            /** @param {string} k @param {string} v */
            const row = (k, v) => '<div class="row"><span class="k">' + k + '</span><span class="v">' + v + '</span></div>';
            const text = won
                ? { headline: 'You stayed solvent!', sub: 'The network held through the horizon.' }
                : lossText(s);
            const banner = elementById('banner');
            banner.className = won ? 'won' : 'lost';
            banner.innerHTML =
                '<div class="headline">' + text.headline + '</div>' +
                '<div class="sub">' + text.sub + '</div>' +
                '<div class="banner-stats">' +
                    row('Years', (s.year != null ? s.year.toFixed(1) : '—')) +
                    row('Final PCI', (s.network_pci != null ? String(finalPCI(s)) : '—')) +
                    row('Total spent', fmtMoney(s.total_spend)) +
                    row('Treatments', fmtNum(s.treatment_count || 0)) +
                    row('Gravel', gravelPct.toFixed(0) + '%') +
                    row('Peak backlog', fmtMoney(peakBacklog)) +
                '</div>' +
                '<div class="banner-actions">' +
                    '<button class="btn" type="button" id="play-again">Play again</button>' +
                    '<a class="btn map-link" href="' + mapHref + '">&larr; Map</a>' +
                '</div>';
            elementById('play-again').addEventListener('click', showStartScreen);
        }

        // seedGame (re)initializes the engine from gameConfig (gameInit returns every
        // hex, so the board fully repaints) and starts the clock. Shared by reset()
        // (in-game restart) and startGame() (first run from the start screen). No
        // engine reset export is needed — gameInit replaces the game. Returns false
        // if gameInit failed (error already surfaced).
        function seedGame() {
            const initState = callWasm('gameInit', JSON.stringify(gameConfig));
            if (!initState) return false;
            gameStatus = 'running';
            peakBacklog = 0;
            // Normalize the segmented Speed control to the running speed (clears any
            // paused highlight, re-marks the active speed).
            setRate(simSpeed);
            stopLoop();
            applyState(initState); // changed == every hex → full repaint
            // The annual budget is chosen on the start overlay and baked into
            // gameConfig.annual_budget, so gameInit already seeds the engine at
            // the right rate — no post-seed budget sync needed.
            startLoop();
            return true;
        }

        function clearBanner() {
            const banner = elementById('banner');
            banner.className = ''; banner.innerHTML = '';
        }

        // setInGameUI toggles between the pre-game overlay and the in-game
        // panels. New panels belong here so startGame/showStartScreen stay in
        // sync.
        // playing is true while the in-game UI is up: the start overlay hides
        // the board between games, and Play again re-seeds a 'running' engine
        // behind it, so painting checks this as well as the game status.
        let playing = false;
        /** @param {boolean} inGame */
        function setInGameUI(inGame) {
            playing = inGame;
            elementById('start-overlay').style.display = inGame ? 'none' : 'block';
            for (const id of ['hud', 'controls', 'legend'])
                elementById(id).style.display = inGame ? 'block' : 'none';
        }

        // reset is the in-game Reset button: a fast same-horizon restart. Clears the
        // win/lose banner and re-seeds without returning to the start screen.
        function reset() {
            if (!gameConfig) return;
            clearBanner();
            seedGame();
        }

        // startGame launches play from the start screen: reveal the HUD/controls and
        // seed the engine with the chosen horizon.
        function startGame() {
            if (!gameConfig) return;
            setInGameUI(true);
            showHint();
            // Reframe under the in-game panels, which were hidden at boot.
            fitBoard();
            seedGame();
        }

        // showStartScreen returns to the pre-game start overlay ("Play again"
        // after a game ends) so the horizon can be (re)chosen. The finished
        // game's board and HUD would otherwise linger behind the overlay, so
        // the engine is re-seeded (clock stopped) to show a fresh board.
        function showStartScreen() {
            stopLoop();
            clearBanner();
            setInGameUI(false);
            elementById('brush-cursor').style.display = 'none';
            if (gameConfig && gameStatus !== 'running') {
                const fresh = callWasm('gameInit', JSON.stringify(gameConfig));
                if (fresh) { peakBacklog = 0; applyState(fresh); }
            }
        }

        // ---- Clock -----------------------------------------------------------
        /** @param {number} ts */
        function frame(ts) {
            if (!lastFrameTs) lastFrameTs = ts;
            const elapsedMs = Math.min(ts - lastFrameTs, MAX_FRAME_MS);
            lastFrameTs = ts;
            tickAccumMs += elapsedMs;
            if (tickAccumMs >= TICK_INTERVAL_MS) {
                const dtYears = (tickAccumMs / 1000) * SIM_YEARS_PER_SEC * simSpeed;
                tickAccumMs = 0;
                const state = callWasm('gameTick', dtYears);
                // A failed tick has been reported once (callWasm's banner
                // line); pause rather than report it again every tick.
                if (!state) { rafId = null; setRate(0); return; }
                applyState(state);
                if (gameStatus !== 'running') return; // applyState already stopped the loop
            }
            rafId = requestAnimationFrame(frame);
        }
        function startLoop() {
            if (rafId != null || gameStatus !== 'running') return;
            lastFrameTs = 0; tickAccumMs = 0;
            rafId = requestAnimationFrame(frame);
        }
        function stopLoop() {
            if (rafId != null) { cancelAnimationFrame(rafId); rafId = null; }
        }

        // setRate drives the segmented Pause/1×/2×/4× control: rate 0 pauses, any
        // other value sets the sim-speed multiplier and (re)starts the clock. The
        // four states are mutually exclusive, so exactly one button is highlighted.
        /** @param {number} rate */
        function setRate(rate) {
            if (rate === 0) {
                stopLoop();
            } else {
                simSpeed = rate;
                startLoop(); // no-op if the game is over or already looping
            }
            markPressed(queryAll('#speed-buttons .btn'), b => Number(b.dataset.speed) === rate);
        }

        // ---- Paint brush -----------------------------------------------------
        // The brush is always on: left-drag paints treatments (dragPan is disabled in
        // boot, right-drag pans instead). Each move treats every hex under a screen
        // box of radius brushSize via one gameTreatBatch call; a per-stroke Set keeps
        // each hex treated at most once.
        /** @param {maplibregl.Point} pt */
        function brushHexesAt(pt) {
            const r = brushSize;
            /** @type {maplibregl.PointLike | [maplibregl.PointLike, maplibregl.PointLike]} */
            const box = (r <= 1) ? pt : [[pt.x - r, pt.y - r], [pt.x + r, pt.y + r]];
            return map.queryRenderedFeatures(box, { layers: [HEX_FILL] }).map(f => f.id);
        }
        /** @param {maplibregl.Point} pt */
        function brushPaint(pt) {
            if (!playing || gameStatus !== 'running' || !brushStroke) return;
            /** @type {string[]} */
            const ids = [];
            for (const id of brushHexesAt(pt)) {
                const key = String(id);
                if (id != null && !brushStroke.has(key)) { brushStroke.add(key); ids.push(key); }
            }
            if (!ids.length) return; // all hexes under the brush already painted this stroke
            const state = callWasm('gameTreatBatch', JSON.stringify(ids), selectedTier);
            if (state) applyState(state);
            if (state && state.treatment_count > 0 && !hintDismissed) dismissHint();
        }
        /** @param {maplibregl.Point} pt */
        function brushCursorAt(pt) {
            const cur = elementById('brush-cursor');
            const rect = map.getCanvas().getBoundingClientRect();
            const d = Math.max(10, brushSize * 2);
            cur.style.width = d + 'px';
            cur.style.height = d + 'px';
            cur.style.left = (rect.left + pt.x) + 'px';
            cur.style.top = (rect.top + pt.y) + 'px';
            cur.style.display = 'block';
        }

        // ---- First-run hint --------------------------------------------------
        // The only instructions the board needs: how to treat roads, worded
        // for the input in hand (a coarse pointer is a finger: one-finger
        // drag paints, pinch zooms; a mouse left-drags to paint and
        // right-drags to pan). Shown on Start until it is dismissed or the
        // first road is treated, and not again once either has happened
        // (remembered in localStorage when storage works).
        const HINT_KEY = 'pvmtPlayHintSeen';
        const TOUCH = typeof window.matchMedia === 'function' && window.matchMedia('(pointer: coarse)').matches;
        function hintSeen() {
            return PvmtCommon.storageGet(HINT_KEY) === '1';
        }
        let hintDismissed = hintSeen();
        function dismissHint() {
            hintDismissed = true;
            elementById('onboard-hint').hidden = true;
            PvmtCommon.storageSet(HINT_KEY, '1');
        }
        function wireHint() {
            elementById('onboard-text').textContent = TOUCH
                ? 'Drag a finger over the roads to treat them; the treasury only pays for roads you treat. Pinch to zoom.'
                : 'Drag over the roads to treat them; the treasury only pays for roads you treat. Right-drag to pan, scroll to zoom.';
            elementById('brush-hint').textContent = TOUCH
                ? '(drag to treat, pinch to zoom)'
                : '(left-drag to treat, right-drag to pan)';
            elementById('onboard-dismiss').addEventListener('click', dismissHint);
        }
        function showHint() {
            elementById('onboard-hint').hidden = hintDismissed;
        }

        // wireControls binds the in-game controls (reset, speed, brush size). Called
        // from boot once gameConfig exists (reset mutates it).
        function wireControls() {
            wireHint();
            elementById('reset-btn').addEventListener('click', reset);
            // Segmented Pause/1×/2×/4× control.
            queryAll('#speed-buttons .btn').forEach(b =>
                b.addEventListener('click', () => setRate(Number(b.dataset.speed))));
            const size = inputById('brush-size');
            brushSize = parseInt(size.value, 10) || 0;
            size.addEventListener('input', () => { brushSize = parseInt(size.value, 10) || 0; });
        }

        // wireStartOverlay binds the pre-game start screen: the horizon buttons and
        // the annual-budget slider mutate gameConfig (horizon feeds the win
        // condition; budget is the fixed funding rate baked into annual_budget),
        // and each change refreshes the projected-insolvency preview. The Start
        // button launches play. Called from boot once gameConfig exists;
        // defaultBudget is the forecast-derived rate (pickStartingBudget).
        /**
         * @param {number} defaultBudget
         * @param {number} holdSteady roads break-even budget, or 0 when unknown
         * @param {boolean} cited whether defaultBudget is the city's cited budget
         */
        function wireStartOverlay(defaultBudget, holdSteady, cited) {
            startHoldSteady = holdSteady || 0;
            // Without a cited budget the slider opens at hold steady: say so,
            // so it does not read as the city's own budget.
            const note = document.getElementById('start-budget-note');
            if (note) {
                note.hidden = cited;
                note.textContent = cited ? '' : 'No cited street budget is on file for this city, so the budget starts at what holding its streets steady would take.';
            }
            const hwrap = elementById('horizon-buttons');
            offerHorizon(hwrap, gameConfig.horizon_years);
            const markActive = () => markPressed(queryAll('.btn', hwrap), b => {
                const h = b.dataset.horizon;
                return (h === 'endless') ? !!gameConfig.endless
                    : (!gameConfig.endless && Number(h) === gameConfig.horizon_years);
            });
            queryAll('.btn', hwrap).forEach(b => b.addEventListener('click', () => {
                const h = b.dataset.horizon;
                if (h === 'endless') gameConfig.endless = true;
                else { gameConfig.endless = false; gameConfig.horizon_years = Number(h); }
                markActive();
                refreshProjection(); // horizon changes the projected insolvency year
            }));
            markActive(); // highlight the default horizon on boot

            // Annual-budget slider: 0..2x the larger of the forecast-derived default
            // and the hold-steady (break-even) budget, so a solvent budget is always
            // reachable even when today's budget is far below it. Sets
            // gameConfig.annual_budget and refreshes the preview; there is no
            // in-game budget slider.
            const slider = inputById('start-budget-slider');
            const out = elementById('start-budget-value');
            const max = Math.max(1, 2 * Math.max(defaultBudget, holdSteady || 0));
            slider.min = '0';
            slider.max = String(max);
            slider.step = String(Math.max(1, Math.round(max / 200)));
            slider.value = String(defaultBudget);
            out.textContent = fmtMoney(defaultBudget);
            slider.addEventListener('input', () => {
                const rate = parseFloat(slider.value);
                gameConfig.annual_budget = rate;
                out.textContent = fmtMoney(rate);
                refreshProjection();
            });

            refreshProjection(); // initial preview for the default budget + horizon
            elementById('start-btn').addEventListener('click', startGame);
        }

        /**
         * offerHorizon adds a button for the city's own horizon when the
         * rendered start screen lacks one: the page renders its horizons from
         * the page's settings, which on a multi-city site are the region's.
         * The button goes in ascending order, before Endless.
         * @param {HTMLElement} wrap
         * @param {number} years
         */
        function offerHorizon(wrap, years) {
            const buttons = queryAll('.btn', wrap);
            if (!(years > 0) || buttons.some(b => Number(b.dataset.horizon) === years)) return;
            const btn = document.createElement('button');
            btn.className = 'btn';
            btn.type = 'button';
            btn.dataset.horizon = String(years);
            btn.textContent = years + 'y';
            const after = buttons.find(b => b.dataset.horizon === 'endless' || Number(b.dataset.horizon) > years);
            wrap.insertBefore(btn, after || null);
        }

        // ---- Pregame insolvency projection preview ---------------------------
        // refreshProjection updates the start-overlay "at this budget" line by
        // running the macro insolvency forecast in WASM for the current budget and
        // horizon, WITHOUT a board: the slim payload omits hexes so a 5k-hex city
        // isn't serialized on every slider tick. The forecast is cohort-based and
        // hex-count-independent, so it is cheap; the short debounce just coalesces
        // rapid drags. No insolvency_year => solvent through the horizon.
        /** @type {ReturnType<typeof setTimeout> | null} */
        let projectionTimer = null;
        // startHoldSteady is the roads hold-steady budget the start screen
        // measures a budget against (wireStartOverlay), 0 when unknown.
        let startHoldSteady = 0;
        function refreshProjection() {
            if (!gameConfig) return;
            if (projectionTimer) clearTimeout(projectionTimer);
            projectionTimer = setTimeout(() => {
                const slim = {
                    cohorts: gameConfig.cohorts,
                    initial_pci: gameConfig.initial_pci,
                    cost_tiers: gameConfig.cost_tiers,
                    cost_multiplier: gameConfig.cost_multiplier,
                    annual_budget: gameConfig.annual_budget,
                    horizon_years: gameConfig.horizon_years,
                    treatment_cycle_years: gameConfig.treatment_cycle_years,
                    growth_rate: gameConfig.growth_rate
                };
                const res = callWasm('gameProjectInsolvency', JSON.stringify(slim));
                const el = document.getElementById('start-projection');
                if (!el) return;
                if (!res) { el.className = ''; el.textContent = ''; return; }
                const yr = res.insolvency_year;
                // The projection is the tipping point (the repairs put off
                // add up to a full treatment cycle), not whether the budget
                // holds the streets steady: a budget short of that can still
                // reach no tipping point within the horizon. So it is named as
                // such, with the share of hold steady the budget funds, the
                // dashboard's measure of solvent.
                const budget = gameConfig.annual_budget;
                const share = startHoldSteady > 0 && budget < startHoldSteady
                    ? ', which funds ' + fundedShareText(budget, startHoldSteady) + ' of what holding the streets steady takes'
                    : '';
                if (yr == null) {
                    el.className = share ? '' : 'ok';
                    // Endless play has no fixed horizon, so "within the
                    // horizon" would misdescribe it — the projection only covers a
                    // finite preview window (horizon_years). Word it as a floor.
                    el.textContent = (gameConfig.endless
                        ? 'No tipping point for at least ' + gameConfig.horizon_years + ' years at this budget'
                        : 'No tipping point within the horizon at this budget') + share;
                } else {
                    el.className = 'bad';
                    el.innerHTML = 'Reaches its tipping point <span class="num">' + inYearsText(yr).toLowerCase() + '</span> at this budget' + share;
                }
            }, 60);
        }

        // ---- Board build + boot ----------------------------------------------
        /**
         * The roads forecast's hold-steady (break-even) budget, or 0.
         * @param {any} forecast
         * @returns {number}
         */
        function pickHoldSteady(forecast) {
            const roads = roadsForecast(forecast);
            return (roads && roads.break_even_budget > 0) ? roads.break_even_budget : 0;
        }

        /**
         * The budget the start screen opens at: the city's cited annual street
         * budget (forecast.json carries current_budget on the roads entry
         * only), else the roads hold-steady budget, which is where the
         * Financials budget slider opens for a city with no cited budget.
         * @param {any} forecast
         * @returns {number}
         */
        function pickStartingBudget(forecast) {
            return citedBudget(forecast) || pickHoldSteady(forecast);
        }

        /**
         * hasCitedBudget reports whether the roads forecast carries the city's
         * cited annual street budget.
         * @param {any} forecast
         * @returns {boolean}
         */
        function hasCitedBudget(forecast) {
            return citedBudget(forecast) > 0;
        }

        /**
         * playHex reads one hexgrid feature's properties as a board hex
         * {id, roads_area, decay_rate}, or null when it is not on the board. A
         * board hex carries k, its decay rate (city-jurisdiction roads); its
         * roads area is the city-scope roads area, read through city_same the
         * way the map reads it.
         * @param {any} props
         * @returns {{id: string, roads_area: number, decay_rate: number} | null}
         */
        function playHex(props) {
            if (!props || props.id == null || !(props.k > 0)) return null;
            const city = hexScope(props, 'city');
            const roads = city && city.roads;
            if (!roads || !(roads.area >= 0)) return null;
            return { id: props.id, roads_area: roads.area, decay_rate: props.k };
        }

        // boot loads the city's board and shows the start screen. It resolves
        // to false when there is no game to start, once the error banner says
        // why.
        async function boot() {
            // Palette ↔ Go band-count guard (see BAND_COLORS): surface a loud
            // error instead of silently graying out out-of-range bands.
            if (BAND_COLORS.length !== BAND_COUNT) {
                showError('band palette', 'BAND_COLORS has ' + BAND_COLORS.length +
                    ' entries but Go game.BandCount is ' + BAND_COUNT);
                return false;
            }

            // 1. Fetch the board (hexgrid.geojson: geometry, road area, k), the
            //    budget (forecast.json) and the forecast inputs
            //    (forecast_seed.json), all three from the SAME city. The page
            //    carries no seed of its own: on a multi-city site the only one it
            //    could carry is the region's, whose cohorts sum every city and
            //    would price this city's budget against the whole region.
            /** @type {[PvmtHexGrid | null, PvmtForecastEntry[] | null, PvmtForecastSeed | null]} */
            const [hexgrid, forecast, seed] = await Promise.all([
                loadJSON(PvmtCommon.dataURL(DATA_PREFIX, 'hexgrid.geojson')),
                loadJSON(PvmtCommon.dataURL(DATA_PREFIX, 'forecast.json')),
                loadJSON(PvmtCommon.dataURL(DATA_PREFIX, 'forecast_seed.json'))
            ]);
            if (!hexgrid || !hexgrid.features) {
                showError('board data', 'missing hexgrid');
                return false;
            }
            // loadJSON has already said which file failed. Without the
            // forecast inputs there is no game to start, and without the
            // forecast there is no budget to start it on: $0 would read as
            // the city's.
            if (!seed || !forecast) return false;
            // Same format gate as the map (app.js): a hexgrid of another shape
            // would read as an empty or wrong board with no error anywhere.
            if (!hexgridReadable(hexgrid, 'board data')) return false;

            // Whole hexes ship without geometry: rebuild them from the lattice.
            PvmtCommon.fillHexGeometry(hexgrid);

            // 2. The board is the hexgrid's city-jurisdiction road hexes: those
            //    carrying k (their decay rate). Road area is the map's own
            //    city-scope roads area, so Play bills exactly what the map shows.
            const playById = new Map();
            const features = [];
            for (const f of hexgrid.features) {
                const ph = playHex(f.properties);
                if (!ph) continue;                                    // out-of-bounds / non-playable
                playById.set(ph.id, ph);
                features.push({ type: 'Feature', id: ph.id, geometry: f.geometry, properties: { id: ph.id } });
            }
            if (features.length === 0) {
                showError('board data', 'no city road hexes in hexgrid');
                return false;
            }

            // 3. Add the board source (promoteId so feature ids == properties.id
            //    for setFeatureState) and a single fill layer driven by Go bands.
            map.addSource(HEX_SOURCE, {
                type: 'geojson',
                data: /** @type {GeoJSON.FeatureCollection} */ ({ type: 'FeatureCollection', features }),
                promoteId: 'id'
            });
            map.addLayer({
                id: HEX_FILL, type: 'fill', source: HEX_SOURCE,
                paint: {
                    'fill-color': /** @type {maplibregl.ExpressionSpecification} */ (/** @type {unknown} */ ([
                        'case',
                        ['==', ['feature-state', 'closed'], true], GRAVEL_COLOR,
                        // match arms built from BAND_COLORS so the paint rule
                        // can't drift from the palette.
                        ['match', ['feature-state', 'band'],
                            ...BAND_COLORS.flatMap((color, band) => [band, color]),
                            cssVar('--metric-none') // default before first paint
                        ]
                    ])),
                    'fill-opacity': 0.72
                }
            });
            map.addLayer({
                id: HEX_FILL + '-outline', type: 'line', source: HEX_SOURCE,
                paint: { 'line-color': cssVar('--map-outline'), 'line-width': 0.4, 'line-opacity': 0.45 }
            });

            // Fit the map to the ACTUAL board rather than the embedded region
            // CENTER (which, in multi-city static export, is the region centroid —
            // off-screen for wide configs). The initial center/zoom-13 is just a
            // pre-fetch placeholder; this overrides it once the real board is
            // known, and Start reframes it under the in-game panels.
            boardBounds = boardExtent(features);
            fitBoard();

            // 4. Interaction: the brush is always on. Disable dragPan so
            //    left-drag paints (instead of panning) and right-drag pans the map;
            //    suppress the context menu so the right-drag doesn't pop one. Touch:
            //    one-finger paints, pinch zooms — one-finger touch-pan is dropped.
            map.dragPan.disable();
            // Nor may two quick strokes, or one with Shift held, zoom.
            PvmtCommon.setTapDragZoom(map, false);
            map.doubleClickZoom.disable();
            map.boxZoom.disable();
            map.getCanvas().addEventListener('contextmenu', e => e.preventDefault());

            // startStroke routes by button: right (2) begins a pan, left (0)
            // begins a paint stroke (resetting the per-stroke dedupe Set). moveStroke
            // tracks the cursor ring and either pans by the pixel delta or paints.
            /** @param {maplibregl.MapMouseEvent} e */
            const startStroke = e => {
                // A browser follows a tap with a mouse click of its own, which
                // would treat, and charge for, the same hexes again.
                if (Date.now() - lastTouch < TAP_CLICK_MS) return;
                const btn = e.originalEvent.button;
                if (btn === 2) { panning = true; panLast = e.point; return; }
                if (btn !== 0) return; // ignore the middle button
                beginPaint(e.point);
            };
            /** @param {maplibregl.Point} pt */
            const beginPaint = pt => { painting = true; brushStroke = new Set(); brushPaint(pt); };
            /** @param {maplibregl.MapMouseEvent} e */
            const moveStroke = e => {
                brushCursorAt(e.point);
                if (panning && panLast) {
                    map.panBy([panLast.x - e.point.x, panLast.y - e.point.y], { duration: 0 });
                    panLast = e.point;
                    return;
                }
                if (painting) brushPaint(e.point);
            };
            const endStroke = () => { painting = false; panning = false; panLast = null; };

            // A finger may be the first of a pinch, and what it treats cannot
            // be undone: its points are held for PINCH_WAIT_MS, then painted
            // if no other finger has joined it. A lift paints them at once (a
            // tap); a second finger drops them and ends the stroke.
            /** @type {maplibregl.Point[] | null} */
            let held = null;
            let lastTouch = 0;
            /** @type {ReturnType<typeof setTimeout> | undefined} */
            let heldTimer;
            const dropHeld = () => { clearTimeout(heldTimer); held = null; };
            const paintHeld = () => {
                const pts = held;
                dropHeld();
                if (!pts) return;
                beginPaint(pts[0]);
                pts.slice(1).forEach(brushPaint);
            };
            /** @param {maplibregl.MapTouchEvent} e */
            const startTouch = e => {
                dropHeld();
                if (e.originalEvent.touches.length > 1) { endStroke(); return; }
                held = [e.point];
                heldTimer = setTimeout(paintHeld, PINCH_WAIT_MS);
            };
            /** @param {maplibregl.MapTouchEvent} e */
            const moveTouch = e => {
                if (e.originalEvent.touches.length > 1) return;
                if (!held && !painting) return; // the finger left of a pinch
                brushCursorAt(e.point);
                if (held) held.push(e.point);
                else brushPaint(e.point);
            };
            map.on('mousedown', startStroke);
            map.on('mousemove', moveStroke);
            map.on('touchstart', startTouch);
            map.on('touchmove', moveTouch);
            // End the stroke on release ANYWHERE: map.on('mouseup') only fires over
            // the canvas, so releasing over a panel (HUD/controls overlap the map)
            // would otherwise leave the brush "stuck on" and keep painting/panning.
            window.addEventListener('mouseup', endStroke);
            window.addEventListener('touchend', () => { lastTouch = Date.now(); paintHeld(); endStroke(); });
            window.addEventListener('touchcancel', () => { dropHeld(); endStroke(); });
            map.getCanvas().addEventListener('mouseleave', () => { elementById('brush-cursor').style.display = 'none'; });

            // 5. Build the gameInit config from the city's seed fetched above, so
            //    cohorts/cost_tiers/initial_pci/years/treatment_cycle_years/
            //    growth_rate all come from the SAME city as annual_budget
            //    (pickStartingBudget below).
            const startingBudget = pickStartingBudget(forecast);
            // The game must simulate exactly the hexes it renders: build cfg.hexes
            // from `features`, so no hex decays, closes or drives the loss
            // conditions without a cell on the map to treat it.
            const gameHexes = features.map(f => {
                const ph = playById.get(f.id);
                return { id: ph.id, roads_area: ph.roads_area, decay_rate: ph.decay_rate };
            });
            // Macro insolvency headline needs cohorts. City-scope cohorts are the
            // first choice, but `city_cohorts` is omitempty — fall back to the
            // all-scope cohorts so the headline isn't permanently "solvent" (and
            // the budget slider isn't inert) for cities lacking city-scope stats.
            // The city's roads, as the Financials headline prices them
            // (PvmtCommon.scopeCohorts): the board is road area, and the
            // insolvency year it must agree with is the roads forecast's. The
            // seed's cohort lists also carry the parking and sidewalks
            // classes, which billed the road budget for lots and sidewalks and
            // put Play's insolvency a year early.
            const macroCohorts = PvmtCommon.scopeCohorts(seed, 'city').filter(c => c.resource_type === 'roads');
            // Hoisted to module scope so reset() and the horizon buttons can
            // re-seed the game from the same config.
            gameConfig = {
                hexes: gameHexes,
                initial_pci: seed.initial_pci != null ? seed.initial_pci : FORECAST_DEFAULTS.initial_pci,
                cost_tiers: seed.cost_tiers || [],
                // The loaded-cost multiplier the forecast priced the budget
                // at; a seed without one is bare (0 reads as 1.0).
                cost_multiplier: seed.cost_multiplier || 0,
                annual_budget: startingBudget,
                horizon_years: seed.horizon_years || FORECAST_DEFAULTS.horizon_years,
                endless: false,
                treatment_cycle_years: seed.treatment_cycle_years || 0,
                growth_rate: seed.growth_rate || 0,
                cohorts: macroCohorts
            };

            // 6. Wire the in-game controls and the start screen (horizon + annual
            //    budget). Do NOT seed the engine or start the clock yet — the player
            //    picks the horizon and budget on the start overlay and presses Start
            //    (startGame() seeds). The budget default is the forecast-derived rate.
            wireControls();
            wireStartOverlay(startingBudget, pickHoldSteady(forecast), hasCitedBudget(forecast));

            elementById('loading').style.display = 'none';
            setInGameUI(false);
            return true;
        }

        // ---- WASM boot, then board boot --------------------------------------
        function onWasmReady() {
            // Wait for the map style (not its tiles) before adding the board.
            return styleReady.then(boot).then(ok => { if (!ok) startFailed(); });
        }
        // startFailed ends the wait: the loading note says there is no game,
        // under the error banner that says why.
        function startFailed() {
            elementById('loading').textContent = 'Play couldn\u2019t start. Reload the page to try again.';
        }

        // Without WebAssembly there is no engine to play against: the
        // loading note says so instead of waiting for good.
        if (drawnMap && typeof WebAssembly === 'undefined') {
            elementById('loading').textContent = 'Play can\u2019t run in this browser: it needs WebAssembly, which is turned off or unsupported here.';
        } else if (drawnMap) {
            PvmtCommon.loadWasm().then(onWasmReady)
                .catch(err => {
                    showError('forecast WASM', PvmtCommon.errorText(err));
                    startFailed();
                });
        }
