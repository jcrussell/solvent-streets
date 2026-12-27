// A sortable, paged table with rows that open for detail, for the index page
// (app.js). It knows nothing of cities: the page gives it columns and rows.
// Loaded as a plain classic script BEFORE app.js, exposing a single
// window.PvmtTable namespace, like selectors.js.
window.PvmtTable = (function () {
    'use strict';

    const PAGE_SIZE = 25;

    /**
     * compare orders two column values, dir 1 smallest first and -1 largest
     * first. A missing one (null or NaN) comes last either way, so sorting
     * never leads with cities that have no figure.
     * @param {string | number | null} a @param {string | number | null} b @param {1 | -1} dir
     */
    function compare(a, b, dir) {
        const noA = a === null || Number.isNaN(a), noB = b === null || Number.isNaN(b);
        if (noA || noB) return Number(noA) - Number(noB);
        if (typeof a === 'string' || typeof b === 'string') return String(a).localeCompare(String(b)) * dir;
        return a === b ? 0 : (Number(a) < Number(b) ? -dir : dir);
    }

    /**
     * create draws rows into table and its page buttons into opts.pager;
     * without a pager it shows every row. Under the rows goes a total when
     * the columns carry one. Every string a column gives or its html returns,
     * and the detail's, is inserted as HTML, so the caller escapes it.
     * @template T
     * @param {HTMLTableElement} table
     * @param {PvmtTableOptions<T>} opts
     * @returns {PvmtTableHandle<T>}
     */
    function create(table, opts) {
        const doc = table.ownerDocument;
        let columns = opts.columns;
        let sort = opts.sort;
        /** @type {T[]} */
        let rows = [];
        let page = 0;
        /** @type {Set<string>} */
        const open = new Set();
        const thead = table.tHead || table.createTHead();
        const tbody = table.tBodies[0] || table.createTBody();

        const pager = opts.pager;
        if (pager) {
            pager.classList.add('table-pager');
            pager.innerHTML = '<span class="table-count" role="status"></span>' +
                '<span class="table-pages"><button type="button" data-step="-1">‹ Previous</button>' +
                '<span class="table-page"></span><button type="button" data-step="1">Next ›</button></span>';
            pager.addEventListener('click', (e) => {
                const btn = e.target instanceof Element ? e.target.closest('button') : null;
                if (!btn) return;
                page += Number(btn.dataset.step);
                draw();
                // At the last page, or the first, the button pressed turns
                // off, which would drop the focus: the other one takes it.
                if (btn.disabled) /** @type {HTMLElement} */ (pager.querySelector('button:not(:disabled)')).focus();
                // The new page is read from its top, which may be off screen.
                if (table.getBoundingClientRect().top < 0) table.scrollIntoView({ block: 'start' });
            });
        }

        /** @param {PvmtTableColumn<T>} c */
        function firstDir(c) {
            return c.ascending ? 1 : -1;
        }

        thead.addEventListener('click', (e) => {
            const btn = /** @type {HTMLElement | null} */ (e.target instanceof Element ? e.target.closest('button[data-sort]') : null);
            const col = btn && columns.find((c) => { return c.key === btn.dataset.sort; });
            if (!col) return;
            const dir = sort.key === col.key ? (sort.dir === 1 ? -1 : 1) : firstDir(col);
            sort = { key: col.key, dir: dir };
            page = 0;
            draw();
            // The header was redrawn under the focus.
            const again = /** @type {HTMLElement | null} */ (thead.querySelector('button[data-sort="' + col.key + '"]'));
            if (again) again.focus();
            if (opts.onSort) opts.onSort(sort);
        });

        // A row opens from its own button or, with a mouse, from anywhere on
        // it that is not a control.
        tbody.addEventListener('click', (e) => {
            if (!opts.detail || !(e.target instanceof Element)) return;
            const toggle = e.target.closest('.row-toggle');
            if (!toggle && e.target.closest('a, button, input, label, .table-detail')) return;
            const tr = /** @type {HTMLElement | null} */ (e.target.closest('tr[data-key]'));
            if (tr) toggleRow(tr);
        });

        /** @param {HTMLElement} tr */
        function toggleRow(tr) {
            const key = tr.dataset.key || '';
            const row = rows.find((r) => { return opts.key(r) === key; });
            if (!row) return;
            if (open.has(key)) {
                open.delete(key);
                if (tr.nextElementSibling) tr.nextElementSibling.remove();
            } else {
                open.add(key);
                tr.after(detailRow(row));
            }
            const btn = tr.querySelector('.row-toggle');
            if (btn) btn.setAttribute('aria-expanded', String(open.has(key)));
        }

        /** @param {T} row */
        function detailRow(row) {
            const tr = doc.createElement('tr');
            tr.className = 'table-detail';
            const td = tr.insertCell();
            td.colSpan = columns.length;
            const box = doc.createElement('div');
            td.append(box);
            if (opts.detail) opts.detail(row, box);
            return tr;
        }

        /** @param {PvmtTableColumn<T>} c */
        function headerHTML(c) {
            const on = sort.key === c.key;
            return '<th scope="col" class="' + (c.cls || '') + '"' + (on ? ' aria-sort="' + (sort.dir === 1 ? 'ascending' : 'descending') + '"' : '') + '>' +
                (c.value
                    ? '<button type="button" data-sort="' + c.key + '"' + (c.title ? ' title="' + c.title + '"' : '') + '><span>' + c.label + '</span>' +
                        '<span class="sort-arrow" aria-hidden="true">' + (on ? (sort.dir === 1 ? '▲' : '▼') : '') + '</span></button>'
                    : c.label) + '</th>';
        }

        const CONTROLS = 'button, input, a[href]';
        // keepFocus notes which control in the rows has the focus, for a
        // redraw that removes it, and returns what gives it back: the same
        // control in the same row or, once that row is gone, in the first.
        function keepFocus() {
            const at = doc.activeElement;
            const tr = at && tbody.contains(at) ? /** @type {HTMLElement | null} */ (at.closest('tr[data-key]')) : null;
            if (!at || !tr) return () => {};
            const i = Array.from(tr.querySelectorAll(CONTROLS)).indexOf(at);
            const key = tr.dataset.key;
            return () => {
                const same = Array.from(tbody.rows).find((r) => { return r.dataset.key === key; }) || tbody.rows[0];
                const controls = /** @type {NodeListOf<HTMLElement>} */ (same.querySelectorAll(CONTROLS));
                const next = controls[Math.min(i, controls.length - 1)];
                if (next) next.focus({ preventScroll: same.dataset.key === key });
            };
        }

        function draw() {
            const col = columns.find((c) => { return c.key === sort.key; });
            const value = col && col.value, order = col && col.order;
            const sorted = value ? rows.slice().sort((a, b) => {
                return order ? order(a, b) * sort.dir : compare(value(a), value(b), sort.dir);
            }) : rows;
            const size = pager ? PAGE_SIZE : Math.max(1, sorted.length);
            const pages = Math.max(1, Math.ceil(sorted.length / size));
            page = Math.min(Math.max(page, 0), pages - 1);
            const from = page * size;
            const shown = sorted.slice(from, from + size);

            const refocus = keepFocus();
            thead.innerHTML = '<tr>' + columns.map(headerHTML).join('') + '</tr>';
            tbody.textContent = '';
            for (const row of shown) {
                const tr = tbody.insertRow();
                const key = opts.key(row);
                tr.dataset.key = key;
                tr.innerHTML = columns.map((c) => { return '<td class="' + (c.cls || '') + '">' + c.html(row) + '</td>'; }).join('');
                if (!opts.detail) continue;
                tr.classList.add('table-opens');
                const btn = tr.querySelector('.row-toggle');
                if (btn) btn.setAttribute('aria-expanded', String(open.has(key)));
                if (open.has(key)) tr.after(detailRow(row));
            }
            if (shown.length === 0) {
                tbody.innerHTML = '<tr><td class="table-empty" colspan="' + columns.length + '">' + (opts.empty || 'Nothing matches.') + '</td></tr>';
            }

            if (shown.length > 0 && columns.some((c) => { return c.total; })) {
                const tr = tbody.insertRow();
                tr.className = 'total-row';
                tr.innerHTML = columns.map((c) => { return '<td class="' + (c.cls || '') + '">' + (c.total || '') + '</td>'; }).join('');
            }

            refocus();
            if (pager) drawPager(pager, from, shown.length, sorted.length, pages);
        }

        /** @param {HTMLElement} into @param {number} from @param {number} shown @param {number} all @param {number} pages */
        function drawPager(into, from, shown, all, pages) {
            /** @param {string} sel */
            const part = (sel) => { return /** @type {HTMLElement} */ (into.querySelector(sel)); };
            const [one, many] = opts.noun || ['row', 'rows'];
            part('.table-count').textContent = all > PAGE_SIZE
                ? (from + 1) + '–' + (from + shown) + ' of ' + all + ' ' + many
                : all + ' ' + (all === 1 ? one : many);
            part('.table-pages').hidden = pages === 1;
            part('.table-page').textContent = 'Page ' + (page + 1) + ' of ' + pages;
            into.querySelectorAll('button').forEach((b) => {
                b.disabled = b.dataset.step === '1' ? page === pages - 1 : page === 0;
            });
        }

        return {
            draw: draw,
            // setRows shows other rows, from the first page unless stay.
            setRows: function (next, stay) {
                rows = next;
                if (!stay) page = 0;
                draw();
            },
            // set changes the columns and the sort together, without drawing:
            // the caller's setRows follows.
            set: function (nextColumns, nextSort) {
                columns = nextColumns;
                sort = nextSort;
            },
        };
    }

    return { create: create, compare: compare };
})();
