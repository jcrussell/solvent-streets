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
    ['This city', ['summary-tab', 'map-tab', 'forecast-tab', 'data-tab']],
    ['All cities', ['explore-tab', 'compare-tab', 'totals-tab']],
    ['This site', ['about-tab', 'nav-link']],
  ]);
  // The tablists are the sections of Forecast and of Data.
  assert.deepEqual($$('[role="tablist"]').map((l) => l.id), ['forecast-views', 'data-views']);
  assert.ok($('#site-nav').getAttribute('aria-label'));
});

test('the page in view is marked, and named on the sidebar button', async () => {
  const h = await page('https://example.test/index.html?tab=about');
  const state = () => [h.$$('[aria-current="page"]').map((b) => b.dataset.tab), h.$('#nav-here').textContent];
  assert.deepEqual(state(), [['about-tab'], 'About']);
  h.$('#data-tab-btn').click();
  assert.deepEqual(state(), [['data-tab'], 'Data']);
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
  h.$('#forecast-tab-btn').click();
  h.$('#nav-btn').style.display = 'block';
  h.$('#nav-btn').click();
  h.win.history.back();
  await h.flush();
  assert.equal(h.$('.tab-content.active').id, 'summary-tab');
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

// Each page's entry is a link, so it can be opened in a new tab or copied:
// its address names the page and keeps the city in view.
test('a page entry is a link to that page for the city in view', async () => {
  const h = await page('https://example.test/index.html?city=alpha-ca');
  const link = h.$('#data-tab-btn');
  assert.equal(link.tagName, 'A');
  const to = new URL(link.href);
  assert.equal(to.searchParams.get('tab'), 'data');
  assert.equal(to.searchParams.get('city'), new URLSearchParams(h.win.location.search).get('city'));
});

test('a plain click switches pages in place; a modified click is left to the browser', async () => {
  const h = await page();
  const link = h.$('#data-tab-btn');
  const click = (init) => {
    const e = new h.win.MouseEvent('click', { bubbles: true, cancelable: true, button: 0, ...init });
    link.dispatchEvent(e);
    return e;
  };
  assert.equal(click({ ctrlKey: true }).defaultPrevented, false, 'a ctrl-click was taken from the browser');
  assert.equal(h.$('#data-tab').classList.contains('active'), false, 'a ctrl-click switched pages here');
  assert.equal(click({}).defaultPrevented, true, 'a plain click followed the link and reloaded');
  assert.ok(h.$('#data-tab').classList.contains('active'));
});

test('the pages sit in one main landmark', async () => {
  const { $, $$ } = await page();
  assert.equal($$('main').length, 1);
  for (const p of $$('.tab-content')) assert.equal(p.closest('main'), $('main'), p.id);
});

test('the map\'s Layers list opens from the map toolbar', async () => {
  const { $ } = await page();
  const btn = $('#layers-btn');
  const list = $('#layers-menu');
  assert.ok(btn.closest('#map-toolbar'), 'Layers is not a map control');
  assert.equal(list.hidden, true);
  btn.click();
  assert.equal(list.hidden, false);
  assert.equal(btn.getAttribute('aria-expanded'), 'true');
  assert.ok(list.querySelector('#toggles'));
});

test('the gear holds preferences only', async () => {
  const { $ } = await page();
  assert.ok($('#gear-menu #theme-toggle'));
  assert.ok($('#gear-menu #units-toggle'));
  for (const sel of ['#toggles', '.filter-control', '#scope-toggle']) assert.equal($('#gear-menu ' + sel), null, sel);
});

test('the work-in-progress notice can be hidden, and gives its height back', async () => {
  const h = await page();
  const notice = h.$('#wip-banner');
  assert.equal(notice.hidden, false);
  h.$('#wip-dismiss').click();
  assert.equal(notice.hidden, true);
  assert.equal(h.doc.documentElement.style.getPropertyValue('--banner-h'), '0px');
});

test('the settings menu ends with the version, on every page', () => {
  const { $ } = load();
  const line = $('#gear-menu').lastElementChild;
  assert.equal(line.className, 'gear-version');
  assert.ok($('.nav-version').textContent.trim(), 'fixture: a version is built in');
  assert.equal(line.textContent, $('.nav-version').textContent, 'the side bar names another version');
  assert.equal($('#gear-menu').closest('.tab-content'), null, 'the menu belongs to one page');
});
