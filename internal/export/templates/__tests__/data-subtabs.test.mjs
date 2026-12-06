// The Data tab's sub-tabs: a tablist of its own under the headline tiles,
// one section in view at a time, named in the URL as ?view=.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load } from './harness.mjs';
import { fullData } from './fixtures.mjs';

const params = (win) => new URLSearchParams(win.location.search);

async function open(query = '?city=alpha-ca&tab=data') {
  const page = load({ data: fullData, url: 'https://example.test/index.html' + query });
  await page.flush();
  await page.win.loadCityData();
  await page.flush();
  return page;
}

// shown is the sub-tab in view: the selected button's view, checked against
// the one panel that is not hidden.
function shown($$) {
  const on = $$('.subtab-btn').filter(b => b.getAttribute('aria-selected') === 'true');
  assert.equal(on.length, 1, 'exactly one sub-tab is selected');
  const open = $$('.subtab-panel').filter(p => !p.hidden).map(p => p.id);
  assert.deepEqual(open, [on[0].getAttribute('aria-controls')], 'only the selected sub-tab\'s panel shows');
  assert.equal(on[0].getAttribute('tabindex'), '0');
  return on[0].dataset.view;
}

test('the Data tab opens on Pavement, with its sections a named tablist', async () => {
  const { $, $$, win } = await open();
  assert.ok($('#data-tab').classList.contains('active'));
  assert.equal(shown($$), 'pavement');
  const list = $('#data-views');
  assert.equal(list.getAttribute('role'), 'tablist');
  assert.ok((list.getAttribute('aria-label') || '').trim().length > 0, 'the sub-tablist has no accessible name');
  for (const b of $$('.subtab-btn')) {
    assert.equal(b.getAttribute('role'), 'tab');
    const panel = $('#' + b.getAttribute('aria-controls'));
    assert.ok(panel, `${b.dataset.view} controls no panel`);
    assert.equal(panel.getAttribute('role'), 'tabpanel');
    assert.equal(panel.getAttribute('aria-labelledby'), b.id);
    assert.ok($('#data-tab').contains(panel));
  }
  // Pavement is the default and is not written.
  assert.equal(params(win).get('view'), null);
});

test('a sub-tab is not a page tab: opening one leaves the page\'s tab and its tab code alone', async () => {
  const { $, $$, win, flush } = await open();
  assert.equal($$('#data-tab .tab-btn, #data-tab .tab-content').length, 0);
  $('#data-view-roads-btn').click();
  await flush();
  assert.equal(shown($$), 'roads');
  assert.equal($$('.tab-btn.active').length, 1);
  assert.equal($('.tab-btn.active').dataset.tab, 'data-tab');
  assert.equal(params(win).get('tab'), 'data');
  assert.equal(params(win).get('view'), 'roads');
});

test('?view= opens a section, and an unknown one opens Pavement', async () => {
  let page = await open('?city=alpha-ca&tab=data&view=roads');
  assert.equal(shown(page.$$), 'roads');
  assert.equal(params(page.win).get('view'), 'roads', 'the boot replace dropped ?view=');
  page = await open('?city=alpha-ca&tab=data&view=nonsense');
  assert.equal(shown(page.$$), 'pavement');
  assert.equal(params(page.win).get('view'), null);
});

test('?view= belongs to the Data tab: another tab neither reads nor writes it', async () => {
  const { $, $$, win, flush } = await open('?city=alpha-ca&tab=config&view=roads');
  assert.equal(params(win).get('view'), null, 'Config kept a ?view= it does nothing with');
  assert.equal(shown($$), 'pavement');
  win.selectTab('data-tab');
  await flush();
  $('#data-view-roads-btn').click();
  await flush();
  win.selectTab('map-tab');
  await flush();
  assert.equal(params(win).get('view'), null);
  // Coming back, the section in view is still the one left.
  win.selectTab('data-tab');
  await flush();
  assert.equal(shown($$), 'roads');
  assert.equal(params(win).get('view'), 'roads');
});

test('back and forward move between sections', async () => {
  const { $, $$, win, flush } = await open();
  $('#data-view-roads-btn').click();
  await flush();
  win.history.back();
  await flush();
  assert.equal(shown($$), 'pavement');
  win.history.forward();
  await flush();
  assert.equal(shown($$), 'roads');
});

test('arrow keys move between the sections on show, and the page\'s tab keys ignore them', async () => {
  const { $, $$, win, flush } = await open();
  const key = (el, k) => el.dispatchEvent(new win.KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }));
  key($('#data-view-pavement-btn'), 'ArrowRight');
  await flush();
  assert.equal(shown($$), 'roads');
  assert.equal(win.document.activeElement.id, 'data-view-roads-btn');
  key($('#data-view-roads-btn'), 'Home');
  await flush();
  assert.equal(shown($$), 'pavement');
  // From the first, left wraps to the last section on show.
  key($('#data-view-pavement-btn'), 'ArrowLeft');
  await flush();
  const last = $$('.subtab-btn').filter(b => !b.hidden).pop();
  assert.equal(shown($$), last.dataset.view);
  assert.equal($('.tab-btn.active').dataset.tab, 'data-tab', 'a sub-tab key moved the page\'s tab');
  // And the page's own arrow keys step over page tabs only.
  key($('#data-tab-btn'), 'ArrowLeft');
  await flush();
  assert.equal($('.tab-btn.active').dataset.tab, 'materials-tab');
});
