// The bar at the top: the pages in their groups, the two menus that hold
// them (More on a wide screen, a sidebar on a narrow one), and the gear, a
// disclosure rather than a menu, since it holds selects and toggles, not
// menu items.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load } from './harness.mjs';
import { metaJSON } from './fixtures.mjs';

async function page(url) {
  const h = load({ data: { 'meta.json': metaJSON }, url });
  await h.flush();
  return h;
}
const isOpen = (h, btn, panel) => {
  const open = h.$(panel).classList.contains('open');
  assert.equal(h.$(btn).getAttribute('aria-expanded'), String(open), `${btn} misreports its menu`);
  return open;
};

test('the pages come in three named groups, Play among them as a link', async () => {
  const { $, $$, doc } = await page();
  const groups = $$('#site-nav [role="group"]').map((g) => [
    doc.getElementById(g.getAttribute('aria-labelledby')).textContent,
    Array.from(g.querySelectorAll('button, a')).map((b) => b.dataset.tab || b.className),
  ]);
  assert.deepEqual(groups, [
    ['This city', ['map-tab', 'financials-tab', 'materials-tab', 'data-tab']],
    ['All cities', ['explore-tab', 'compare-tab', 'aggregate-tab']],
    ['More', ['config-tab', 'about-tab', 'nav-link']],
  ]);
  // The page's one tablist is the Data tab's sections.
  assert.deepEqual($$('[role="tablist"]').map((l) => l.id), ['data-views']);
  assert.ok($('#site-nav').getAttribute('aria-label'));
});

test('the page in view is marked, and named on the buttons that hide it', async () => {
  const h = await page();
  const state = () => ({
    current: h.$$('[aria-current="page"]').map((b) => b.dataset.tab),
    here: h.$('#nav-here').textContent,
    more: h.$('#nav-more-label').textContent,
    lit: h.$('#nav-more-btn').classList.contains('active'),
  });
  assert.deepEqual(state(), { current: ['map-tab'], here: 'Map', more: 'More', lit: false });
  h.$('#config-tab-btn').click();
  assert.deepEqual(state(), { current: ['config-tab'], here: 'Config', more: 'More: Config', lit: true });
  h.$('#data-tab-btn').click();
  assert.deepEqual(state(), { current: ['data-tab'], here: 'Data', more: 'More', lit: false });
});

test('a link to a page under More names it there', async () => {
  const h = await page('https://example.test/index.html?tab=about');
  assert.equal(h.$('#nav-more-label').textContent, 'More: About');
  assert.equal(h.$('#nav-here').textContent, 'About');
});

for (const [name, btn, panel] of [['More', '#nav-more-btn', '#nav-more'], ['the sidebar', '#nav-btn', '#site-nav']]) {
  test(`${name} closes on a page, Escape, a click outside and a hidden button`, async () => {
    const h = await page();
    // jsdom's window is narrow enough to hide More, and a hidden button
    // cannot take the focus.
    h.$(btn).style.display = 'block';
    const open = () => { h.$(btn).click(); assert.ok(isOpen(h, btn, panel), 'did not open'); };

    open();
    h.$('#about-tab-btn').click();
    assert.equal(isOpen(h, btn, panel), false, 'stayed open over the page picked');
    assert.equal(h.doc.activeElement.id, 'about-tab', 'the page picked did not take the focus');

    open();
    h.doc.dispatchEvent(new h.win.KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    assert.equal(isOpen(h, btn, panel), false, 'Escape left it open');
    assert.equal(h.doc.activeElement, h.$(btn));

    open();
    h.$('#gear-btn').click();
    assert.equal(isOpen(h, btn, panel), false, 'opening the gear left it open');
    h.$('#gear-btn').click();

    open();
    h.win.dispatchEvent(new h.win.Event('resize'));
    assert.ok(isOpen(h, btn, panel), 'a resize that keeps its button closed it');
    h.$(btn).style.display = 'none';
    h.win.dispatchEvent(new h.win.Event('resize'));
    assert.equal(isOpen(h, btn, panel), false, 'stayed open with its button gone');
  });
}

test('the sidebar opens with the focus on the page in view', async () => {
  const h = await page('https://example.test/index.html?tab=data');
  h.$('#nav-btn').click();
  assert.equal(h.doc.activeElement.id, 'data-tab-btn');
});

test('the gear is a disclosure, not a menu', async () => {
  const { $ } = await page();
  const btn = $('#gear-btn');
  const menu = $('#gear-menu');
  assert.equal(menu.getAttribute('role') === 'menu', false, 'role=menu holds form controls, not menuitems');
  assert.equal(btn.hasAttribute('aria-haspopup'), false, 'aria-haspopup announces a menu that is not there');
  assert.equal(btn.getAttribute('aria-controls'), 'gear-menu');
  assert.equal(btn.getAttribute('aria-expanded'), 'false');
  btn.click();
  assert.equal(btn.getAttribute('aria-expanded'), 'true');
  assert.equal(menu.hidden, false);
});
