// The Data tab's Services section: how much of the city in view a service
// reaches within its threshold (meta.json metrics, the coverage ones). It
// is on show only for a city with such a metric.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { openCity } from './harness.mjs';
import { fullData, metaJSON, readFixture } from './fixtures.mjs';

// The exporter's hex-metrics.json, which titles each service's section.
const metricsFile = readFixture('hex-metrics.json');

function open(meta = metaJSON, query = '?city=alpha-ca&tab=data&view=services') {
  return openCity({ data: { ...fullData, 'meta.json': meta, 'hex-metrics.json': metricsFile }, url: 'https://example.test/index.html' + query });
}
const fire = metaJSON.metrics.fire_response_s;
const withFire = (over) => ({ ...metaJSON, metrics: { ...metaJSON.metrics, fire_response_s: { ...fire, ...over } } });
const tiles = (root) => Object.fromEntries(Array.from(root.querySelectorAll('.headline-card')).map(c => [c.querySelector('.label').textContent, c]));
const legend = (root) => Array.from(root.querySelectorAll('.service-share li')).map(li => [li.children[1].textContent, li.querySelector('.pct').textContent]);

test('the fixture city\'s fire coverage: one hex of three within the threshold, one not reached', async () => {
  // The exporter's own summary of the fixture: hexes at 5:00 and 11:40 and
  // one no station reaches.
  assert.ok(fire.threshold_s > 0 && fire.unreachable_count === 1, 'the fixture lost its fire coverage summary');
  const { $, win } = await open();
  assert.equal($('#data-view-services-btn').hidden, false);
  assert.equal($('#data-view-services').hidden, false);
  const sec = $('#data-view-services section.service');
  assert.equal(sec.dataset.metric, 'fire_response_s');
  assert.equal(sec.querySelector('h3').textContent, metricsFile.metrics.fire_response_s.label);
  const limit = win.minSecText(fire.threshold_s);
  const share = Math.round(100 * fire.within_threshold_share) + '%';
  const t = tiles(sec);
  assert.equal(t['Within ' + limit].querySelector('.value').textContent, share);
  assert.equal(t['Typical time'].querySelector('.value').textContent, win.minSecText(fire.median));
  assert.match(win.minSecText(fire.median), /^\d+ min( \d+ s)?$/);
  assert.equal(t[fire.point_label].querySelector('.value').textContent, String(fire.point_count));
  assert.equal(t['Places not reached'].querySelector('.value').textContent, '1');
  assert.match(sec.querySelector('.service-lead').textContent, new RegExp('^' + share + ' of the places a road reaches are reached within ' + limit + '\\.'));
});

test('the bar splits the city into reached and not reached within the threshold, in words too', async () => {
  const { $ } = await open(withFire({ within_threshold_share: 0.8, threshold_s: 320 }));
  const sec = $('#data-view-services section.service');
  assert.deepEqual(legend(sec), [['Reached within 5 min 20 s', '80%'], ['Not reached within 5 min 20 s', '20%']]);
  const segs = Array.from(sec.querySelectorAll('.service-share .bar span'));
  assert.deepEqual(segs.map(s => Number(s.style.flexGrow)), [0.8, 0.2]);
  assert.equal(sec.querySelector('.service-share .bar').getAttribute('aria-label'), '80% of the places a road reaches are reached within 5 min 20 s.');
  // Met and not met, never the map's worst-value color for a good result.
  assert.deepEqual(segs.map(s => s.className), ['share-good', 'share-rest']);
  assert.match(sec.textContent, /5 min 20 s is the target this site holds every city to/);
});

test('full coverage needs no bar, and a sliver short of it is not rounded up to all', async () => {
  let page = await open(withFire({ within_threshold_share: 1, unreachable_count: 0 }));
  let sec = page.$('#data-view-services section.service');
  assert.equal(sec.querySelector('.service-share'), null, 'a bar of one segment says nothing the tile does not');
  assert.equal(tiles(sec)['Within 5 min 20 s'].querySelector('.value').textContent, '100%');
  assert.equal(tiles(sec)['Places not reached'], undefined);
  page = await open(withFire({ within_threshold_share: 0.996 }));
  sec = page.$('#data-view-services section.service');
  assert.deepEqual(legend(sec).map(l => l[1]), ['>99%', '<1%']);
});

test('stations outside the city are said to be, and a sparse station list carries its caveat', async () => {
  const { $ } = await open(withFire({ point_count: 3, outside_point_count: 1, points_caveat: 'No station inside the city is mapped <b>here</b>.' }));
  const sec = $('#data-view-services section.service');
  assert.match(tiles(sec)[fire.point_label].querySelector('.sub').textContent, /^1 of them outside the city$/);
  const caveat = sec.querySelector('.points-caveat');
  assert.equal(caveat.textContent, 'No station inside the city is mapped <b>here</b>.');
  assert.equal(caveat.querySelector('b'), null, 'the caveat was inserted as markup');
});

test('a city with no coverage metric has no Services section, and a link to it opens Pavement', async () => {
  const rest = Object.fromEntries(Object.entries(metaJSON.metrics).filter(([key]) => key !== 'fire_response_s'));
  const { $, win } = await open({ ...metaJSON, metrics: rest });
  assert.equal($('#data-view-services-btn').hidden, true);
  assert.equal($('#data-view-services').innerHTML, '');
  assert.equal($('#data-view-pavement').hidden, false);
  assert.equal(new URLSearchParams(win.location.search).get('view'), null);
});
