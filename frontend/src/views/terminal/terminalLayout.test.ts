import assert from 'node:assert/strict';
import test from 'node:test';
import { loadTerminalLayout, saveTerminalLayout, terminalLayoutStorageKey } from './terminalLayout.ts';

test('terminalLayoutStorageKey normalizes workspace paths and falls back to default', () => {
  assert.equal(terminalLayoutStorageKey(''), 'dev0-term-layout:default');
  assert.equal(terminalLayoutStorageKey('C:\\www\\Shop App'), 'dev0-term-layout:c_www_shop_app');
});

test('saveTerminalLayout and loadTerminalLayout round-trip per workspace', () => {
  const bag = new Map<string, string>();
  const mockStorage = {
    getItem: (k: string) => bag.get(k) ?? null,
    setItem: (k: string, v: string) => {
      bag.set(k, v);
    },
  };

  saveTerminalLayout(
    'shop.test',
    {
      tabs: [
        { workDir: 'C:\\www\\shop', shell: 'pwsh', title: 'shop', customTitle: false },
        { workDir: 'C:\\www\\shop\\api', shell: 'bash', title: 'API', customTitle: true },
      ],
      activeIdx: 1,
      splitMode: 'horizontal',
      secondaryIdx: 0,
    },
    mockStorage,
  );

  const loaded = loadTerminalLayout('shop.test', mockStorage);
  assert.ok(loaded);
  assert.equal(loaded.tabs.length, 2);
  assert.equal(loaded.activeIdx, 1);
  assert.equal(loaded.splitMode, 'horizontal');
  assert.equal(loaded.secondaryIdx, 0);
  assert.equal(loaded.tabs[1].customTitle, true);
  assert.equal(loadTerminalLayout('other.test', mockStorage), null);
});
