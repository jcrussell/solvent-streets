// Unit tests for the shared selectors.js namespace: tag normalization, ?tag=
// parsing, matching (OR within a dimension, AND across them), and the client-side #city-select
// rebuild. These need no rendered fixture — selectors.js is pure DOM logic —
// so they build their own jsdom window.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { JSDOM } from 'jsdom';
import { plain } from './harness.mjs';

const HERE = dirname(fileURLToPath(import.meta.url));
const SELECTORS_JS = readFileSync(join(HERE, '..', 'selectors.js'), 'utf8');

function loadSelectors(html = '<body></body>') {
  const dom = new JSDOM(`<!doctype html><html>${html}</html>`, { runScripts: 'outside-only' });
  dom.window.eval(SELECTORS_JS);
  return { win: dom.window, doc: dom.window.document, S: dom.window.PvmtSelectors };
}

const dims = [
  { name: 'group', label: 'Group', values: [{ tag: 'Bay Area', label: 'Bay Area' }, { tag: 'Top 50', label: 'Top 50' }] },
  { name: 'state', label: 'State', values: [{ tag: 'state:CA', label: 'CA' }, { tag: 'state:TX', label: 'TX' }] },
];
const cities = [
  { slug: 'san-jose-ca', name: 'San Jose, CA', bbox: [1, 2, 3, 4], center: [1.5, 2.5], tags: ['Bay Area', 'Top 50', 'state:CA'] },
  { slug: 'oakland-ca', name: 'Oakland, CA', tags: ['Bay Area', 'state:CA'] },
  { slug: 'austin-tx', name: 'Austin, TX', tags: ['Top 50', 'state:TX'] },
  { slug: 'reno-nv', name: 'Reno, NV' },
];

test('normalizeTag prefixes bare labels with the default dimension', () => {
  const { S } = loadSelectors();
  assert.equal(S.normalizeTag('Bay Area'), 'group:Bay Area');
  assert.equal(S.normalizeTag('state:CA'), 'state:CA');
});

test('parseTags accepts dim:value ?tag= values and ignores unknown or unprefixed ones', () => {
  const { S } = loadSelectors();
  const p = new URLSearchParams('tag=group:Bay%20Area&tag=state:TX&tag=state:ZZ&tag=group:Nope');
  assert.deepEqual(plain(S.parseTags(p, dims)), { group: ['Bay Area'], state: ['state:TX'] });
  assert.deepEqual(plain(S.parseTags(new URLSearchParams('tag=group:Top%2050&tag=group:Bay%20Area&tag=group:Top%2050'), dims)), { group: ['Top 50', 'Bay Area'] },
    'a dimension keeps each value once');
  assert.deepEqual(plain(S.parseTags(new URLSearchParams('tag=Top%2050'), dims)), {},
    'a value without its dimension prefix is ignored');
  assert.deepEqual(plain(S.parseTags(new URLSearchParams(''), dims)), {});
  assert.deepEqual(plain(S.parseTags(new URLSearchParams('tag=x'), undefined)), {});
  // A dimension with a single value renders no filter, so a tag in it is
  // ignored rather than applied with no way to clear it.
  const one = dims.concat([{ name: 'metro', label: 'Metro', values: [{ tag: 'metro:X', label: 'X' }] }]);
  assert.deepEqual(plain(S.parseTags(new URLSearchParams('tag=metro:X&tag=state:CA'), one)), { state: ['state:CA'] });
});

test('urlTags serializes in dimension order using the normalized form', () => {
  const { S } = loadSelectors();
  assert.deepEqual(plain(S.urlTags({ state: ['state:CA'], group: ['Top 50', 'Bay Area'] }, dims)), ['group:Top 50', 'group:Bay Area', 'state:CA']);
  assert.deepEqual(plain(S.urlTags({}, dims)), []);
});

test('linkQuery carries the city and filters to the other page', () => {
  const { S } = loadSelectors();
  assert.equal(S.linkQuery('oakland-ca', { state: ['state:CA'], group: ['Bay Area'] }, dims),
    '?city=oakland-ca&tag=group%3ABay+Area&tag=state%3ACA');
  assert.equal(S.linkQuery(null, { state: ['state:TX'] }, dims), '?tag=state%3ATX');
  assert.equal(S.linkQuery('', {}, dims), '');
});

test('matches ORs within a dimension and ANDs across them', () => {
  const { S } = loadSelectors();
  const oakland = ['Bay Area', 'state:CA'];
  assert.equal(S.matches(oakland, {}), true);
  assert.equal(S.matches(oakland, { group: ['Bay Area'] }), true);
  assert.equal(S.matches(oakland, { group: ['Top 50', 'Bay Area'] }), true);
  assert.equal(S.matches(oakland, { group: ['Bay Area'], state: ['state:TX'] }), false);
  assert.equal(S.matches(undefined, { group: ['Bay Area'] }), false);
  assert.deepEqual(plain(S.filterCities(cities, { state: ['state:CA'] }).map((c) => c.slug)), ['san-jose-ca', 'oakland-ca']);
  assert.equal(S.sameFilters({ group: ['Bay Area', 'Top 50'] }, { group: ['Top 50', 'Bay Area'] }), true);
  assert.equal(S.sameFilters({ group: ['Bay Area'] }, { group: ['Top 50'] }), false);
});

test('withTag and withoutTag return changed copies', () => {
  const { S } = loadSelectors();
  const f = { group: ['Bay Area'] };
  assert.deepEqual(plain(S.withTag(f, 'state:CA')), { group: ['Bay Area'], state: ['state:CA'] });
  assert.deepEqual(plain(S.withTag(f, 'Top 50')), { group: ['Bay Area', 'Top 50'] });
  assert.deepEqual(plain(S.withTag(f, 'Bay Area')), f, 'a tag is listed once');
  assert.deepEqual(plain(S.withoutTag(f, 'Bay Area')), {}, 'an empty dimension is dropped');
  assert.deepEqual(f, { group: ['Bay Area'] }, 'the filters passed in are unchanged');
});

test('describe reads as the filters combine', () => {
  const { S } = loadSelectors();
  assert.equal(S.describe({}, dims), '');
  assert.equal(S.describe({ state: ['state:CA'], group: ['Bay Area', 'Top 50'] }, dims), 'Bay Area or Top 50, CA');
});

// A value's count ignores its own dimension's filters, since picking it adds
// to them, and follows every other dimension's.
test('tagCounts counts the cities each value would show', () => {
  const { S } = loadSelectors();
  const counts = (filters, i) => Object.fromEntries(S.tagCounts(cities, filters, dims[i]));
  assert.deepEqual(counts({}, 0), { 'Bay Area': 2, 'Top 50': 2 });
  assert.deepEqual(counts({ group: ['Bay Area'] }, 0), { 'Bay Area': 2, 'Top 50': 2 });
  assert.deepEqual(counts({ group: ['Bay Area'] }, 1), { 'state:CA': 2, 'state:TX': 0 });
});

test('rebuildCitySelect mirrors the server-side optgroup layout and keeps data attributes', () => {
  const { S, doc } = loadSelectors('<body><select id="city-select"></select></body>');
  const sel = doc.getElementById('city-select');
  const picked = S.rebuildCitySelect(sel, cities, dims, {});
  assert.equal(picked, 'oakland-ca', 'first option of the first group (sorted by name) wins when nothing was selected');
  const groups = Array.from(sel.querySelectorAll('optgroup')).map((g) => g.label);
  assert.deepEqual(plain(groups), ['Bay Area', 'Top 50']);
  const bayArea = Array.from(sel.querySelectorAll('optgroup')[0].querySelectorAll('option')).map((o) => o.value);
  assert.deepEqual(plain(bayArea), ['oakland-ca', 'san-jose-ca'], 'cities sort by name within a group');
  assert.equal(sel.querySelectorAll('option[value="san-jose-ca"]').length, 2, 'multi-tag city appears once per group');
  const bare = Array.from(sel.children).filter((el) => el.tagName === 'OPTION').map((o) => o.value);
  assert.deepEqual(plain(bare), ['reno-nv'], 'untagged city renders as a bare option after the groups');
  const sj = sel.querySelector('option[value="san-jose-ca"]');
  assert.equal(sj.dataset.bbox, '1,2,3,4');
  assert.equal(sel.querySelector('option[value="reno-nv"]').dataset.bbox, undefined);
});

test('rebuildCitySelect keeps the city in view, listing it first when the filters leave it out', () => {
  const { S, doc } = loadSelectors('<body><select id="city-select"></select></body>');
  const sel = doc.getElementById('city-select');
  const groups = () => Array.from(sel.querySelectorAll('optgroup')).map((g) => g.label);
  const listed = () => Array.from(sel.options).map((o) => o.value);
  assert.equal(S.rebuildCitySelect(sel, cities, dims, { group: ['Top 50'] }, 'austin-tx'), 'austin-tx');
  assert.ok(!groups().includes('In view'), 'a city that passes is not set apart');
  assert.equal(S.rebuildCitySelect(sel, cities, dims, { state: ['state:CA'] }, 'austin-tx'), 'austin-tx');
  assert.equal(sel.value, 'austin-tx');
  assert.equal(groups()[0], 'In view');
  assert.equal(listed()[0], 'austin-tx');
  assert.equal(S.rebuildCitySelect(sel, cities, dims, { state: ['state:CA'] }), 'oakland-ca', 'no city in view: the first listed');
  // Filters no city passes still leave one to look at.
  assert.equal(S.rebuildCitySelect(sel, cities, dims, { group: ['Bay Area'], state: ['state:TX'] }), 'austin-tx');
  assert.deepEqual(plain(listed()), ['austin-tx']);
});

test('openOn settles the filters and the city from the URL', () => {
  const { S, doc } = loadSelectors('<body><select id="city-select"></select></body>');
  const sel = doc.getElementById('city-select');
  const open = (qs, fallback) => S.openOn(sel, cities, dims, new URLSearchParams(qs), fallback);
  assert.deepEqual(plain(open('city=austin-tx&tag=state:CA')), { filters: { state: ['state:CA'] }, slug: 'austin-tx' },
    'a linked city outside the filters is shown, with the filters kept');
  assert.equal(open('tag=state:CA', 'san-jose-ca').slug, 'san-jose-ca', 'the served city, when it passes');
  assert.equal(open('tag=state:TX', 'san-jose-ca').slug, 'austin-tx', 'else the first that does');
  assert.equal(open('tag=state:TX&tag=group:Bay%20Area', 'reno-nv').slug, 'reno-nv', 'the served city, when none passes');
  assert.equal(open('city=nowhere', 'reno-nv').slug, 'reno-nv', 'an unknown city is no city');
});

test('the filter chip says how many cities are shown and hides with no filter', () => {
  const { S, doc } = loadSelectors('<body><button id="filter-chip" hidden><span class="filter-chip-count"></span><span class="filter-chip-of"></span></button></body>');
  const chip = doc.getElementById('filter-chip');
  S.syncFilterChip(doc, cities, { state: ['state:CA'] }, dims);
  assert.equal(chip.hidden, false);
  assert.equal(chip.textContent, '2 of 4');
  assert.match(chip.getAttribute('aria-label'), /2 of 4 cities: CA\. Clear/);
  S.syncFilterChip(doc, cities, {}, dims);
  assert.equal(chip.hidden, true);
});

// The rebuilt selector alphabetizes as cities.json does (Go's
// TestSortCitiesByName_PlaceThenState): by place, then state, so "Bell, CA"
// precedes "Bell Gardens, CA".
test('byName sorts by the place before ", ST", then the state', () => {
  const { S, doc } = loadSelectors('<body><select id="city-select"></select></body>');
  const names = ['Bell Gardens, CA', 'Bellflower, CA', 'Portland, OR', 'Bell, CA', 'Portland, ME', 'Bell'];
  const list = names.map((name, i) => ({ slug: 's' + i, name }));
  assert.deepEqual(list.slice().sort(S.byName).map((c) => c.name),
    ['Bell', 'Bell, CA', 'Bell Gardens, CA', 'Bellflower, CA', 'Portland, ME', 'Portland, OR']);
  S.rebuildCitySelect(doc.getElementById('city-select'), list, [], {});
  assert.deepEqual(Array.from(doc.querySelectorAll('#city-select option')).map((o) => o.textContent).slice(0, 3),
    ['Bell', 'Bell, CA', 'Bell Gardens, CA']);
});

test('parseTags warns about each ?tag= it ignores', () => {
  const { S, win } = loadSelectors();
  const warnings = [];
  win.console.warn = (msg) => warnings.push(String(msg));
  const one = dims.concat([{ name: 'metro', label: 'Metro', values: [{ tag: 'metro:X', label: 'X' }] }]);
  const p = new URLSearchParams('tag=Bay%20Area&tag=state:ZZ&tag=metro:X&tag=state:CA');
  assert.deepEqual(plain(S.parseTags(p, one)), { state: ['state:CA'] });
  assert.equal(warnings.length, 3, warnings.join('\n'));
  // Each warning quotes the parameter it ignored and gives its own reason;
  // a bare value is shown the dimension:value it should have been.
  const ignored = ['?tag=Bay Area', '?tag=state:ZZ', '?tag=metro:X'];
  ignored.forEach((tag, i) => assert.ok(warnings[i].includes(tag), warnings[i]));
  assert.ok(warnings[0].includes('?tag=group:Bay Area'), warnings[0]);
  const reasons = warnings.map((w, i) => w.replace(ignored[i], ''));
  assert.equal(new Set(reasons).size, 3, 'two faults share a reason: ' + reasons.join(' | '));
});
