// The site's tag filters are edited on the tabs they scope (Explore and
// Aggregate), all through one control (filter_control): the filters in force as
// pills and a list to add another. A chip by the city selector says they are
// on. The fixture's three cities carry a "group" dimension (Metro, Top 50), a
// "state" one (CA, OR) and the data-quality ones.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, served, cityOptions } from './harness.mjs';
import { fullData } from './fixtures.mjs';

const tags = (h) => new URLSearchParams(h.win.location.search).getAll('tag');
const pills = (h, root) => h.$$(root + ' .filter-pills .pill').map((p) => p.dataset.tag);

async function add(h, root, tag) {
  const sel = h.$(root + ' .filter-add');
  sel.value = tag;
  sel.dispatchEvent(new h.win.Event('change'));
  await h.flush(12);
}

test('the filters are on the pages they scope, not in the gear menu or the top bar', async () => {
  assert.ok(served('/explore/').querySelector('#explore-tab .filter-control'));
  assert.ok(served('/totals/').querySelector('#totals-tab .filter-control'));
  const h = load({ data: fullData, url: '/explore/' });
  await h.flush();
  assert.equal(h.$('#gear-menu .filter-control'), null);
  assert.equal(h.$('.tab-bar .filter-control'), null);
  assert.equal(h.$('#filter-chip').hidden, true, 'the chip shows with no filter set');
  assert.ok(h.$('#filter-chip').compareDocumentPosition(h.$('#city-select')) & h.win.Node.DOCUMENT_POSITION_FOLLOWING, 'the chip is not before the city selector');
  assert.equal(h.$('#filter-chip').parentElement, h.$('#city-select').parentElement);
});

// The first control showing after the page links takes the free space, so the
// bar's controls end at its right edge. A hidden chip must not take that part.
test('the bar\'s controls sit at its right edge, with or without the chip', async () => {
  const h = load({ data: fullData });
  await h.flush();
  const left = (sel) => h.win.getComputedStyle(h.$(sel)).marginLeft;
  h.$('#scope-toggle').hidden = false;
  assert.equal(h.$('#filter-chip').hidden, true);
  assert.equal(left('#scope-toggle'), 'auto', 'no chip');

  h.$('#filter-chip').hidden = false;
  assert.equal(left('#filter-chip'), 'auto', 'with the chip');
  assert.equal(left('#scope-toggle'), '8px', 'the toggle does not follow the chip');

  h.$('#scope-toggle').hidden = true;
  assert.equal(left('#city-select'), '8px', 'the selector does not follow the chip');
});

test('a filter narrows the city selector and Aggregate, and every control shows it', async () => {
  const h = load({ data: fullData, url: '/totals/' });
  await h.flush(12);
  assert.match(h.$('#aggregate-scope').textContent, /all 3 cities/i);

  await add(h, '#totals-tab', 'Metro');
  assert.deepEqual(cityOptions(h.$('#city-select')), ['', 'alpha-ca', 'beta-ca']);
  assert.equal(h.$$('#aggregate-contrib-table tbody tr').length, 2);
  assert.match(h.$('#aggregate-scope').textContent, /the 2 cities/i);
  assert.deepEqual(tags(h), ['group:Metro']);
  assert.match(h.$('#filter-chip').textContent, /2 of 3/);
  assert.deepEqual(pills(h, '#totals-tab'), ['Metro']);
});

test('the list counts the cities each value would show, and offers none that shows nothing', async () => {
  const h = load({ data: fullData, url: '/explore/?tag=group:Top%2050' });
  await h.flush();
  const option = (tag) => h.$$('#explore-tab .filter-add option').find((o) => o.value === tag);
  assert.equal(option('Top 50'), undefined, 'a filter in force is still offered');
  assert.match(option('Metro').textContent, /\(2\)/, 'another value of the same dimension adds its cities');
  assert.match(option('state:CA').textContent, /\(1\)/);
  assert.equal(option('state:OR'), undefined, 'a value no city would match is offered');
});

test('a pill removes its own filter, and Clear and the chip remove them all', async () => {
  const h = load({ data: fullData, url: '/explore/?tag=group:Metro&tag=state:CA' });
  await h.flush(12);
  h.$('#explore-tab .pill[data-tag="Metro"]').click();
  await h.flush();
  assert.deepEqual(tags(h), ['state:CA']);
  assert.equal(h.doc.activeElement, h.$('#explore-tab .filter-add'), 'focus was lost with the pill');

  h.$('#explore-tab .filter-pills .filter-clear').click();
  await h.flush();
  assert.deepEqual(tags(h), []);

  await add(h, '#explore-tab', 'state:OR');
  h.$('#filter-chip').click();
  await h.flush();
  assert.deepEqual(tags(h), []);
  assert.equal(h.$('#filter-chip').hidden, true);
});

// Weaker data is told apart by its words; the dashed style only repeats it.
test('a data-quality pill explains itself', async () => {
  const h = load({ data: fullData });
  await h.flush();
  const draw = (tag) => {
    const d = h.doc.createElement('div');
    d.innerHTML = h.win.pillHTML(tag);
    return d.firstElementChild;
  };
  const assumed = draw('condition:Assumed PCI');
  assert.equal(assumed.tagName, 'BUTTON');
  assert.equal(assumed.textContent, 'Assumed PCI');
  assert.ok(assumed.classList.contains('pill-weak'));
  assert.match(assumed.title, /default PCI/);
  assert.ok(!draw('condition:Cited PCI').classList.contains('pill-weak'));
  // One in force says so with more than color.
  h.win.applyFilters({ state: ['state:OR'] });
  assert.ok(draw('state:OR').classList.contains('on'));
  assert.match(draw('state:OR').textContent, /✓/);
});

test('a tag every city has is plain text beside a city, and left out of Explore rows', async () => {
  // Every city's widths are measured, so that tag filters nothing.
  const everyCity = (_cfg, site) => {
    site.cities.forEach((city) => { city.tags = (city.tags || []).filter((t) => !t.startsWith('widths:')).concat('widths:Measured widths'); });
    site.tag_dimensions = site.tag_dimensions.filter((d) => d.name !== 'widths')
      .concat({ name: 'widths', label: 'Widths', values: [{ tag: 'widths:Measured widths', label: 'Measured widths' }] });
  };
  const h = load({ data: fullData, config: everyCity });
  await h.flush();
  const pills = h.$('#headline-pills');
  assert.match(pills.querySelector('.tag-facts').textContent, /Measured widths/);
  assert.equal(pills.querySelector('[data-tag="widths:Measured widths"]'), null);
  assert.equal(pills.querySelector('.pill-lead').textContent, 'Filter cities by:');
  const explore = load({ data: fullData, url: '/explore/', config: everyCity });
  await explore.flush(12);
  assert.ok(explore.$('#explore-table .pill'));
  assert.doesNotMatch(explore.$('#explore-table').textContent, /Measured widths/);
});
