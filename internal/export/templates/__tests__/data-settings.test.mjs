// Data's Settings section on a multi-city page: it shows the
// settings of the page's city, from its meta.json settings_toml, instead of dumping the whole combined config
// (hundreds of kilobytes) for every city.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, openCity } from './harness.mjs';
import { fullData, metaJSON } from './fixtures.mjs';

test('the fixture meta.json carries the city settings the exporter resolved', () => {
  // REAL BuildMeta output (js_harness_test.go): the city's own [[cities]]
  // entry, not the whole config.
  assert.match(metaJSON.settings_toml, /\[\[cities\]\]/);
  assert.match(metaJSON.settings_toml, /name = "Alpha, CA"/);
  assert.equal((metaJSON.settings_toml.match(/\[\[cities\]\]/g) || []).length, 1, 'one city, not the whole file');
});

test('the Settings tab shows the city\'s own settings, and only those', async () => {
  const { $, $$ } = await openCity({ data: fullData, url: '/cities/alpha-ca/?tab=data&view=settings' });
  assert.equal($('#config-city-name').textContent, metaJSON.name);
  assert.equal($('#config-city-toml').textContent, metaJSON.settings_toml);
  assert.equal($$('#data-view-settings pre').length, 1, 'a multi-city page does not render the whole combined file');
});

test('a city whose meta.json fails to load says so in place of its settings', async () => {
  const data = { ...fullData };
  delete data['meta.json'];
  const { $, flush, fireMap } = load({ data, url: '/cities/beta-ca/?tab=data&view=settings' });
  fireMap('style.load'); await flush(10);
  // A message, not anyone's TOML.
  assert.ok($('#config-city-toml').textContent.trim().length > 0);
  assert.doesNotMatch($('#config-city-toml').textContent, /\[\[cities\]\]|=/);
  assert.equal($('#stats').innerHTML, '');
});
