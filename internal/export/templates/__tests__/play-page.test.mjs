// The Play page around the board: it follows the dashboard's stored theme,
// and carries what the dashboard shows beside its figures — the build
// version, the date of the data, the work-in-progress notice and a way to
// the About tab.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, served, cityOptions } from './harness.mjs';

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
  assert.ok(boot.compareDocumentPosition(head.querySelector('link[rel="stylesheet"]')) & 4, 'the theme boot runs after the page styles');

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
    assert.equal(el.textContent, 'Snapshot of 2026-11-20');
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

test('Play honors ?tag= and clears it from the chip, keeping the city', async () => {
  const went = [];
  const { win, $, flush } = load({ page: 'play', navigate: (u) => went.push(String(u)),
    url: 'https://example.test/play.html?city=beta-ca&tag=state:CA' });
  await flush();
  assert.deepEqual(cityOptions($('#city-select')), ['alpha-ca', 'beta-ca']);
  assert.equal($('#filter-chip').hidden, false);
  assert.match($('#filter-chip').textContent, /2 of 3/);

  $('#filter-chip').click();
  assert.equal($('#filter-chip').hidden, true);
  assert.equal($('#city-select').value, 'beta-ca');
  assert.equal(win.location.search, '?city=beta-ca');
  assert.deepEqual(went, [], 'the board reloaded for the same city');
});

test('Play carries the dashboard\'s work-in-progress notice', () => {
  const notice = (file) => served(file).querySelector('.wip-banner');
  assert.ok(notice('play.html'), 'no work-in-progress notice');
  assert.equal(notice('play.html').textContent, notice('index.html').textContent);
});
