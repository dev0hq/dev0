import assert from 'node:assert/strict';
import test from 'node:test';
import { buildHttpClientMenuItems } from './httpMenus.ts';

const noop = () => {};

test('buildHttpClientMenuItems includes REST-only actions and site origins', () => {
  let applied = '';
  const sites = Array.from({ length: 10 }, (_, i) => ({
    name: `s${i}`,
    domain: `app${i}.test`,
    path: `/www/app${i}`,
    runtime: 'php',
    tlsEnabled: i % 2 === 0,
  }));
  const items = buildHttpClientMenuItems({
    protocol: 'rest',
    saveBarOpen: false,
    sessionVarCount: 3,
    sites,
    onToggleSaveBar: noop,
    onCopyCurl: noop,
    onOpenPasteCurl: noop,
    onOpenImport: noop,
    onOpenEnvs: noop,
    onOpenVars: noop,
    onApplySiteOrigin: (o) => {
      applied = o;
    },
  });
  assert.equal(items.find((i) => i.id === 'save-req')?.label, 'Save request…');
  assert.ok(items.some((i) => i.id === 'copy-curl'));
  assert.equal(items.find((i) => i.id === 'session-vars')?.label, 'Session variables (3)…');
  // Caps site shortcuts at 8.
  const siteItems = items.filter((i) => i.id.startsWith('site-'));
  assert.equal(siteItems.length, 8);
  const firstSite = siteItems[0];
  assert.ok(firstSite && 'onSelect' in firstSite && firstSite.onSelect);
  firstSite.onSelect();
  assert.equal(applied, 'https://app0.test');
});

test('buildHttpClientMenuItems omits REST-only actions on grpc protocol', () => {
  const items = buildHttpClientMenuItems({
    protocol: 'grpc',
    saveBarOpen: true,
    sessionVarCount: 0,
    sites: [{ name: 'a', domain: 'a.test', path: '/a', runtime: 'php', tlsEnabled: false }],
    onToggleSaveBar: noop,
    onCopyCurl: noop,
    onOpenPasteCurl: noop,
    onOpenImport: noop,
    onOpenEnvs: noop,
    onOpenVars: noop,
    onApplySiteOrigin: noop,
  });
  assert.equal(
    items.some((i) => i.id === 'copy-curl'),
    false,
  );
  assert.equal(
    items.some((i) => i.id.startsWith('site-')),
    false,
  );
  assert.equal(items.find((i) => i.id === 'session-vars')?.label, 'Session variables…');
  assert.ok(items.some((i) => i.id === 'import-spec'));
});

test('buildHttpClientMenuItems toggles save bar label', () => {
  const items = buildHttpClientMenuItems({
    protocol: 'rest',
    saveBarOpen: true,
    sessionVarCount: 0,
    sites: [],
    onToggleSaveBar: noop,
    onCopyCurl: noop,
    onOpenPasteCurl: noop,
    onOpenImport: noop,
    onOpenEnvs: noop,
    onOpenVars: noop,
    onApplySiteOrigin: noop,
  });
  assert.equal(items.find((i) => i.id === 'save-req')?.label, 'Hide save bar');
});

test('buildHttpClientMenuItems generates http origin when tlsEnabled is false', () => {
  let applied = '';
  const items = buildHttpClientMenuItems({
    protocol: 'rest',
    saveBarOpen: false,
    sessionVarCount: 0,
    sites: [{ name: 'plain', domain: 'plain.test', path: '/p', runtime: 'static', tlsEnabled: false }],
    onToggleSaveBar: noop,
    onCopyCurl: noop,
    onOpenPasteCurl: noop,
    onOpenImport: noop,
    onOpenEnvs: noop,
    onOpenVars: noop,
    onApplySiteOrigin: (o) => {
      applied = o;
    },
  });
  const entry = items.find((i) => i.id === 'site-plain.test');
  assert.ok(entry && 'onSelect' in entry && entry.onSelect);
  entry.onSelect();
  assert.equal(applied, 'http://plain.test');
});

test('buildHttpClientMenuItems keeps environment manager available across protocols', () => {
  for (const proto of ['rest', 'graphql', 'ws', 'sse', 'grpc'] as const) {
    const items = buildHttpClientMenuItems({
      protocol: proto,
      saveBarOpen: false,
      sessionVarCount: 1,
      sites: [],
      onToggleSaveBar: noop,
      onCopyCurl: noop,
      onOpenPasteCurl: noop,
      onOpenImport: noop,
      onOpenEnvs: noop,
      onOpenVars: noop,
      onApplySiteOrigin: noop,
    });
    assert.ok(items.some((i) => i.id === 'manage-envs'));
  }
});
