// Financials sliders write the URL once input pauses (Router.replaceSoon).
// A finished edit must still reach the history entry
// when the reader leaves at once: by leaving the page, or by Back right
// after letting go of the slider.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { withSimulator, params, slide } from './harness.mjs';
import { fullData } from './fixtures.mjs';

function ready() {
  return withSimulator({ data: fullData, url: 'https://example.test/index.html?tab=financials' });
}
const pciParam = (win) => params(win).get('pci');

// drag moves the PCI slider to a value it does not already hold, without the
// release.
function drag(win) {
  const v = String(Number(win.document.querySelector('#pci-slider').value) === 60 ? 61 : 60);
  return { el: slide(win, '#pci-slider', v), v };
}

test('leaving the page inside the debounce window writes the last edit', async () => {
  const { win } = await ready();
  const { v } = drag(win);
  win.dispatchEvent(new win.Event('pagehide'));
  assert.equal(pciParam(win), v);
});

test('Back right after releasing a slider keeps the edit on the entry left', async () => {
  const { win, flush } = await ready();
  win.selectTab('map-tab');
  win.selectTab('financials-tab');
  const { el, v } = drag(win);
  el.dispatchEvent(new win.Event('pointerup', { bubbles: true }));
  win.history.back();
  await flush();
  win.history.forward();
  await flush();
  assert.equal(pciParam(win), v);
  assert.equal(win.document.querySelector('#pci-slider').value, v);
});

test('a key press on a slider writes its edit when the key is released', async () => {
  const { win } = await ready();
  const { el, v } = drag(win);
  el.dispatchEvent(new win.KeyboardEvent('keyup', { key: 'ArrowRight', bubbles: true }));
  assert.equal(pciParam(win), v);
});
