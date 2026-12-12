// The Play page around the board: it follows the dashboard's stored theme,
// and carries what the dashboard shows beside its figures — the build
// version, the date of the data, the work-in-progress notice and a way to
// the About tab.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, served } from './harness.mjs';

/** stored is a beforeParse that stores theme as the dashboard's toggle does. @param {string} theme */
const stored = (theme) => (win) => win.localStorage.setItem('pvmtTheme', theme);
/** token is a theme token as the page resolves it. */
const token = (win, name) => win.getComputedStyle(win.document.documentElement).getPropertyValue(name).trim();

test('Play applies the stored theme before first paint', () => {
  // The boot script runs in <head>, ahead of the page's styles and body,
  // so the first paint is already in the reader's theme.
  const head = served('play.html').head;
  const boot = Array.from(head.querySelectorAll('script')).find((s) => s.textContent.includes('pvmtTheme'));
  assert.ok(boot, 'no theme boot script in the head');
  assert.ok(boot.compareDocumentPosition(head.querySelector('style')) & 4, 'the theme boot runs after the page styles');

  for (const [theme, panel] of [['dark', '#111827'], ['light', '#ffffff']]) {
    const { win } = load({ page: 'play', beforeParse: stored(theme) });
    assert.equal(win.document.documentElement.dataset.theme, theme);
    assert.equal(token(win, '--panel'), panel, `the ${theme} theme's panel color does not reach the page`);
  }
});

test('the version line shows the build version', () => {
  const { $ } = load({ page: 'play' });
  const footer = $('.site-footer');
  assert.ok(footer, 'no version line');
  // The fixture is rendered with BuildVersion "test".
  assert.match(footer.textContent, /^\s*test\s·/);
});

test('Play dates its data as the dashboard does, from the city\'s meta.json', async () => {
  const { $$, flush } = load({ page: 'play', data: { 'meta.json': { snapshot_date: '2026-11-20' } },
    url: 'https://example.test/play.html?city=beta-ca' });
  await flush();
  const lines = $$('.data-date');
  assert.equal(lines.length, 2, 'the date goes on the start screen and under the city');
  for (const el of lines) {
    assert.equal(el.hidden, false);
    assert.equal(el.textContent, 'Last computed 2026-11-20');
  }
});

test('Play shows no date for a city whose files carry none', async () => {
  const { $$, flush } = load({ page: 'play', data: {} });
  await flush();
  const lines = $$('.data-date');
  assert.equal(lines.length, 2);
  assert.ok(lines.every((el) => el.hidden), 'a date line shows with no date');
});

test('Play links to the dashboard\'s About tab on the same selection', async () => {
  const { $, flush } = load({ page: 'play', url: 'https://example.test/play.html?city=beta-ca&tag=state:CA' });
  await flush();
  const href = $('a.about-link').getAttribute('href');
  const u = new URL(href, 'https://example.test/');
  assert.equal(u.pathname, '/index.html');
  assert.equal(u.searchParams.get('tab'), 'about');
  assert.equal(u.searchParams.get('city'), 'beta-ca');
  assert.deepEqual(u.searchParams.getAll('tag'), ['state:CA']);

  // As served, before any script: About on the static site, and on the live
  // server's root.
  assert.equal(served('play.html').querySelector('a.about-link').getAttribute('href'), 'index.html?tab=about');
  assert.equal(served('play-live.html').querySelector('a.about-link').getAttribute('href'), '/?tab=about');
});

// phoneRules is the play page's style rules inside its phone-width media
// queries, keyed by selector: jsdom lays nothing out, so a spec reads the
// layout from the rules the browser would apply at 390 px.
function phoneRules(win) {
  const out = new Map();
  for (const sheet of win.document.styleSheets) {
    for (const rule of sheet.cssRules) {
      if (!rule.media || !rule.media.mediaText.includes('max-width: 640px')) continue;
      for (const r of rule.cssRules) {
        for (const sel of r.selectorText.split(',').map((x) => x.trim())) out.set(sel, r.style);
      }
    }
  }
  return out;
}

// On a phone the tag filters ran off the right edge of the one-row top bar
// ('Any Grou' cut, 'Any State' off screen; worse with examples/all's
// filters). A page with filters gives them a second row of the bar, each an
// equal, shrinkable share of it, and the bar grows to hold the row.
test('on a phone, Play\'s tag filters get a row of the top bar and share its width', () => {
  const doc = served('play.html');
  assert.ok(doc.querySelector('#topbar .tag-filters'), 'the fixture has no tag filters');
  assert.ok(doc.body.classList.contains('has-filters'), 'the page does not mark that it has filters');
  const { win } = load({ page: 'play' });
  const rules = phoneRules(win);
  const bar = rules.get('body.has-filters');
  assert.ok(bar, 'no phone rule for a page with filters');
  assert.ok(parseFloat(bar.getPropertyValue('--bar-h')) >= 72, 'the bar does not grow to two rows: ' + bar.getPropertyValue('--bar-h'));
  assert.match(bar.getPropertyValue('--top-h'), /--bar-h/, 'what sits below the bar does not move with it');
  assert.equal(rules.get('body.has-filters #topbar').getPropertyValue('flex-wrap'), 'wrap');
  assert.match(rules.get('#topbar .tag-filters').getPropertyValue('flex'), /^1 1 100%/, 'the filters do not take a row of their own');
  const filter = rules.get('#topbar select.tag-filter');
  assert.match(filter.getPropertyValue('flex'), /^1 1 0/, 'the filters do not share the row');
  assert.match(filter.getPropertyValue('min-width'), /^0(px)?$/, 'a filter cannot shrink below its text');
  assert.equal(filter.getPropertyValue('max-width'), '', 'a filter is still capped to a fixed share of the screen');
});

test('Play carries the dashboard\'s work-in-progress notice', () => {
  const notice = (file) => served(file).querySelector('.wip-banner');
  assert.ok(notice('play.html'), 'no work-in-progress notice');
  assert.equal(notice('play.html').textContent, notice('index.html').textContent);
});
