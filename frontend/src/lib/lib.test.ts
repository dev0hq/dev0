import assert from 'node:assert/strict';
import test from 'node:test';
import { MODULE_REGISTRY } from './modules.ts';
import { accentInkFor, loadPref, savePref } from './ui.ts';

test('MODULE_REGISTRY has unique ids, settings pinned bottom, keepAlive on ssh/terminal', () => {
  const ids = MODULE_REGISTRY.map((m) => m.id);
  assert.equal(new Set(ids).size, ids.length);
  const settings = MODULE_REGISTRY.find((m) => m.id === 'settings');
  assert.equal(settings?.pinnedBottom, true);
  assert.equal(MODULE_REGISTRY.find((m) => m.id === 'ssh')?.keepAlive, true);
  assert.equal(MODULE_REGISTRY.find((m) => m.id === 'terminal')?.keepAlive, true);
});

test('accentInkFor returns dark ink on bright accents and light ink on dark accents', () => {
  assert.equal(accentInkFor('#e5a93b'), '#16130e');
  assert.equal(accentInkFor('#1e293b'), '#fcfbf8');
});

test('loadPref and savePref degrade gracefully without localStorage', () => {
  assert.equal(loadPref('missing', 'fallback'), 'fallback');
  assert.doesNotThrow(() => savePref('missing', 'val'));
});
