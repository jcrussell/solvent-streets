// table.js: sorting, paging and opening the rows of a table. It is pure DOM
// logic, so these specs build their own window.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { JSDOM } from 'jsdom';

const TABLE_JS = readFileSync(join(dirname(fileURLToPath(import.meta.url)), '..', 'table.js'), 'utf8');

const columns = [
  { key: 'name', label: 'Name', ascending: true, value: (r) => r.name, html: (r) => '<button class="row-toggle">+</button>' + r.name },
  { key: 'n', label: 'N', value: (r) => r.n, html: (r) => String(r.n) },
  { key: 'plain', label: 'Plain', html: () => '<a href="#">x</a>' },
];

function table(rows, opts = {}) {
  const dom = new JSDOM('<!doctype html><table></table><div id="p"></div>', { runScripts: 'outside-only' });
  const { window: win } = dom;
  const doc = win.document;
  win.Element.prototype.scrollIntoView = () => {};
  win.eval(TABLE_JS);
  const h = win.PvmtTable.create(doc.querySelector('table'), {
    columns, key: (r) => r.name, noun: ['thing', 'things'], sort: { key: 'n', dir: -1 }, pager: doc.getElementById('p'), ...opts,
  });
  h.setRows(rows);
  return {
    win, doc, h,
    names: () => Array.from(doc.querySelectorAll('tbody tr[data-key]')).map((r) => r.dataset.key),
    head: (key) => doc.querySelector(`th button[data-sort="${key}"]`),
    count: () => doc.querySelector('.table-count').textContent,
    step: (n) => doc.querySelector(`button[data-step="${n}"]`),
  };
}

test('a missing value sorts last in both directions, and an infinite one is a value', () => {
  const t = table([{ name: 'a', n: 1 }, { name: 'b', n: null }, { name: 'c', n: 3 }, { name: 'd', n: NaN }, { name: 'e', n: Infinity }]);
  assert.deepEqual(t.names(), ['e', 'c', 'a', 'b', 'd']);
  t.head('n').click();
  assert.deepEqual(t.names(), ['a', 'c', 'e', 'b', 'd']);
});

test('a header button sorts, says so, keeps the focus and reports the sort', () => {
  const sorts = [];
  const t = table([{ name: 'b', n: 1 }, { name: 'a', n: 2 }], { onSort: (s) => sorts.push({ ...s }) });
  assert.equal(t.head('n').closest('th').getAttribute('aria-sort'), 'descending');
  t.head('name').click();
  assert.deepEqual(t.names(), ['a', 'b'], 'text sorts from A first');
  assert.equal(t.head('name').closest('th').getAttribute('aria-sort'), 'ascending');
  assert.equal(t.head('n').closest('th').hasAttribute('aria-sort'), false);
  assert.equal(t.doc.activeElement, t.head('name'));
  t.head('name').click();
  assert.deepEqual(sorts, [{ key: 'name', dir: 1 }, { key: 'name', dir: -1 }]);
  assert.equal(t.head('plain'), null, 'a column with no value has no sort button');
});

test('twenty-five rows to a page, and a new sort or new rows return to the first', () => {
  const rows = Array.from({ length: 60 }, (_, i) => ({ name: 'r' + i, n: i }));
  const t = table(rows);
  assert.equal(t.count(), '1–25 of 60 things');
  assert.equal(t.step(-1).disabled, true);
  t.step(1).click();
  t.step(1).click();
  assert.equal(t.count(), '51–60 of 60 things');
  assert.equal(t.step(1).disabled, true);
  t.head('n').click();
  assert.equal(t.count(), '1–25 of 60 things');
  t.step(1).click();
  t.h.setRows(rows.slice(0, 40), true);
  assert.equal(t.count(), '26–40 of 40 things', 'stay keeps the page');
  t.h.setRows(rows.slice(0, 1));
  assert.equal(t.count(), '1 thing');
  assert.equal(t.doc.querySelector('.table-pages').hidden, true);
  t.h.setRows([]);
  assert.ok(t.doc.querySelector('.table-empty'));
});

test('a row opens from its button or itself, not from its links, and stays open when redrawn', () => {
  const t = table([{ name: 'a', n: 1 }, { name: 'b', n: 2 }], { detail: (r, into) => { into.textContent = 'about ' + r.name; } });
  const row = (k) => t.doc.querySelector(`tr[data-key="${k}"]`);
  const detail = (k) => { const n = row(k).nextElementSibling; return n && n.classList.contains('table-detail') ? n : null; };
  row('a').querySelector('a').click();
  assert.equal(detail('a'), null);
  row('a').querySelector('.row-toggle').click();
  assert.equal(detail('a').textContent, 'about a');
  assert.equal(row('a').querySelector('.row-toggle').getAttribute('aria-expanded'), 'true');
  t.head('n').click();
  assert.equal(detail('a').textContent, 'about a');
  row('a').cells[1].click();
  assert.equal(detail('a'), null);
});

test('the focus stays in the pager at its last and first pages', () => {
  const t = table(Array.from({ length: 30 }, (_, i) => ({ name: 'r' + i, n: i })));
  t.step(1).focus();
  t.step(1).click();
  assert.equal(t.doc.activeElement, t.step(-1), 'the button pressed turned off and dropped the focus');
  t.step(-1).click();
  assert.equal(t.doc.activeElement, t.step(1));
});

test('without a pager every row shows, over a total row that does not sort', () => {
  const withTotal = columns.map((c) => (c.key === 'n' ? { ...c, total: '435' } : c));
  const t = table(Array.from({ length: 30 }, (_, i) => ({ name: 'r' + i, n: i })), { columns: withTotal, pager: undefined, noun: undefined });
  assert.equal(t.names().length, 30);
  const last = () => t.doc.querySelector('tbody').lastElementChild;
  assert.ok(last().classList.contains('total-row'));
  assert.deepEqual(Array.from(last().cells, (c) => c.textContent), ['', '435', '']);
  t.head('n').click();
  assert.equal(t.names()[0], 'r0');
  assert.ok(last().classList.contains('total-row'));
});

test('a column with its own order sorts by it, both ways', () => {
  const byLength = columns.map((c) => (c.key === 'name' ? { ...c, order: (a, b) => a.name.length - b.name.length } : c));
  const t = table([{ name: 'aaa', n: 1 }, { name: 'c', n: 2 }, { name: 'bb', n: 3 }], { columns: byLength });
  t.head('name').click();
  assert.deepEqual(t.names(), ['c', 'bb', 'aaa']);
  t.head('name').click();
  assert.deepEqual(t.names(), ['aaa', 'bb', 'c']);
});
