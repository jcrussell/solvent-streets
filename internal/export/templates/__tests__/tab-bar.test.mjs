// The bar at the top: the pages in their groups, the sidebar that holds
// them on a narrow screen, and the gear, a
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
    ['This city', ['map-tab', 'financials-tab', 'materials-tab', 'data-tab', 'config-tab']],
    ['All cities', ['explore-tab', 'compare-tab', 'aggregate-tab']],
    ['This site', ['about-tab', 'nav-link']],
  ]);
  // The page's one tablist is the Data tab's sections.
  assert.deepEqual($$('[role="tablist"]').map((l) => l.id), ['data-views']);
  assert.ok($('#site-nav').getAttribute('aria-label'));
});

test('the page in view is marked, and named on the sidebar button', async () => {
  const h = await page('https://example.test/index.html?tab=about');
  const state = () => [h.$$('[aria-current="page"]').map((b) => b.dataset.tab), h.$('#nav-here').textContent];
  assert.deepEqual(state(), [['about-tab'], 'About']);
  h.$('#config-tab-btn').click();
  assert.deepEqual(state(), [['config-tab'], 'Config']);
});

test('the sidebar closes on a page, Escape, a click outside and a hidden button', async () => {
  const h = await page();
  const [btn, panel] = ['#nav-btn', '#site-nav'];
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

test('the sidebar closes when the focus moves past it, but not to its button', async () => {
  const h = await page();
  h.$('#nav-btn').click();
  h.$('a.nav-link').focus();
  h.$('#nav-btn').focus();
  assert.ok(isOpen(h, '#nav-btn', '#site-nav'));
  h.$('#city-select').focus();
  assert.equal(isOpen(h, '#nav-btn', '#site-nav'), false);
  assert.equal(h.doc.activeElement.id, 'city-select', 'closing took the focus back');
});

test('Back closes the sidebar over the page it returns to', async () => {
  const h = await page();
  h.$('#financials-tab-btn').click();
  h.$('#nav-btn').style.display = 'block';
  h.$('#nav-btn').click();
  h.win.history.back();
  await h.flush();
  assert.equal(h.$('.tab-content.active').id, 'map-tab');
  assert.equal(isOpen(h, '#nav-btn', '#site-nav'), false);
  assert.equal(h.doc.activeElement.id, 'nav-btn');
});

test('the skip link goes to the page in view and leaves the address alone', async () => {
  const h = await page('https://example.test/index.html?tab=data');
  const before = h.win.location.href;
  assert.equal(h.$('a, button, select, input'), h.$('#skip-link'), 'something comes before the skip link');
  h.$('#skip-link').click();
  assert.equal(h.doc.activeElement.id, 'data-tab');
  assert.equal(h.win.location.href, before);
});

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
