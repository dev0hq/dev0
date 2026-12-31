import assert from 'node:assert/strict';
import { register } from 'node:module';
import test from 'node:test';

const invokeUrl = new URL('../../lib/invoke.ts', import.meta.url).href;
const bindingStub = `
export const calls = [];
const record = (name) => (...args) => {
  calls.push({ name, args });
  return Promise.resolve({ ok: true, name, args });
};
export const ListPacks = record('ListPacks');
export const ListPacksDetailed = record('ListPacksDetailed');
export const ReloadPacks = record('ReloadPacks');
export const ListPlugins = record('ListPlugins');
export const ApprovePlugin = record('ApprovePlugin');
export const RevokePlugin = record('RevokePlugin');
export const StartPlugin = record('StartPlugin');
export const StopPlugin = record('StopPlugin');
export const CallPluginAction = record('CallPluginAction');
export const ListPluginRegistry = record('ListPluginRegistry');
export const InstallFromRegistry = record('InstallFromRegistry');
export const RenderPluginPanel = record('RenderPluginPanel');
export const QueryPluginDB = record('QueryPluginDB');
export const StreamDBQueryViaPlugin = record('StreamDBQueryViaPlugin');
export const ParseLogsWithPlugin = record('ParseLogsWithPlugin');
export const ProxyPluginLoopbackHTTP = record('ProxyPluginLoopbackHTTP');
export const UninstallPlugin = record('UninstallPlugin');
export const UninstallPack = record('UninstallPack');
export const SetPluginAutoStart = record('SetPluginAutoStart');
export const CheckRegistryUpdates = record('CheckRegistryUpdates');
export const CheckSignedRegistryUpdates = record('CheckSignedRegistryUpdates');
export const CheckRegistryUpdatesVerified = record('CheckRegistryUpdatesVerified');
export const RevokePluginSessionToken = record('RevokePluginSessionToken');
export const ClearRegistryBookmarkPin = record('ClearRegistryBookmarkPin');
export const PinRegistryBookmarkKey = record('PinRegistryBookmarkKey');
export const UpdateFromRegistry = record('UpdateFromRegistry');
export const OfficialRegistryPreset = record('OfficialRegistryPreset');
export const ListRegistryBookmarks = record('ListRegistryBookmarks');
export const SaveRegistryBookmark = record('SaveRegistryBookmark');
export const DeleteRegistryBookmark = record('DeleteRegistryBookmark');
export const ListPluginTabs = record('ListPluginTabs');
export const FormatSQLWithPlugin = record('FormatSQLWithPlugin');
export const FormatRedisWithPlugin = record('FormatRedisWithPlugin');
export const ListPluginMCPTools = record('ListPluginMCPTools');
export const CallPluginMCPTool = record('CallPluginMCPTool');
`;
const bindingUrl = `data:text/javascript,${encodeURIComponent(bindingStub)}`;
const loaderSrc = `
export async function resolve(specifier, context, nextResolve) {
  if (specifier === '../../lib/invoke') {
    return { url: ${JSON.stringify(invokeUrl)}, shortCircuit: true };
  }
  if (specifier.includes('/bindings/')) {
    return { url: ${JSON.stringify(bindingUrl)}, shortCircuit: true };
  }
  return nextResolve(specifier, context);
}
`;
register(`data:text/javascript,${encodeURIComponent(loaderSrc)}`);

const { calls } = (await import(bindingUrl)) as { calls: Array<{ name: string; args: unknown[] }> };
const { pluginsApi } = await import('./api.ts');

test('pluginsApi returns empty list fallbacks in non-desktop browser preview', async () => {
  delete (globalThis as Record<string, unknown>).window;
  assert.deepEqual(await pluginsApi.listPacks(), []);
  assert.deepEqual(await pluginsApi.listPlugins(), []);
  assert.deepEqual(await pluginsApi.listPluginTabs(), []);
  assert.deepEqual(await pluginsApi.listPluginMCPTools(), []);
  assert.deepEqual(await pluginsApi.listRegistryBookmarks(), []);
});

test('pluginsApi returns detailed empty pack results and official registry preset fallback', async () => {
  delete (globalThis as Record<string, unknown>).window;
  assert.deepEqual(await pluginsApi.listPacksDetailed(), { packs: [], errors: [] });
  assert.deepEqual(await pluginsApi.reloadPacks(), { packs: [], errors: [] });
  const preset = await pluginsApi.officialRegistryPreset();
  assert.equal(preset.id, 'official-dev0');
  assert.equal(preset.official, true);
  assert.match(preset.url, /^https:\/\//);
});

test('pluginsApi returns empty arrays for registry and log parsing fallbacks', async () => {
  delete (globalThis as Record<string, unknown>).window;
  assert.deepEqual(await pluginsApi.listPluginRegistry('https://example.test/index.json'), []);
  assert.deepEqual(await pluginsApi.checkRegistryUpdates('https://example.test/index.json'), []);
  assert.deepEqual(await pluginsApi.checkSignedRegistryUpdates('https://example.test/index.json', 'pk'), []);
  assert.deepEqual(await pluginsApi.parseLogsWithPlugin('p1', 'src', ['line']), []);
});

test('pluginsApi rejects mutations without desktop runtime', async () => {
  delete (globalThis as Record<string, unknown>).window;
  await assert.rejects(() => pluginsApi.approvePlugin('p1'), /PluginsAPI\.ApprovePlugin requires desktop runtime/);
  await assert.rejects(() => pluginsApi.startPlugin('p1'), /PluginsAPI\.StartPlugin requires desktop runtime/);
  await assert.rejects(
    () => pluginsApi.queryPluginDB('p1', 'SELECT 1'),
    /PluginsAPI\.QueryPluginDB requires desktop runtime/,
  );
  await assert.rejects(() => pluginsApi.uninstallPlugin('p1'), /PluginsAPI\.UninstallPlugin requires desktop runtime/);
});

test('pluginsApi rejects formatter and MCP tool calls without desktop runtime', async () => {
  delete (globalThis as Record<string, unknown>).window;
  await assert.rejects(
    () => pluginsApi.formatSQLWithPlugin('p1', 'select 1'),
    /PluginsAPI\.FormatSQLWithPlugin requires desktop runtime/,
  );
  await assert.rejects(
    () => pluginsApi.formatRedisWithPlugin('p1', 'ok'),
    /PluginsAPI\.FormatRedisWithPlugin requires desktop runtime/,
  );
  await assert.rejects(
    () => pluginsApi.callPluginMCPTool('p1', 'ping', {}),
    /PluginsAPI\.CallPluginMCPTool requires desktop runtime/,
  );
});

test('pluginsApi serializes CallPluginAction params as JSON when desktop bridge exists', async () => {
  calls.length = 0;
  (globalThis as Record<string, unknown>).window = { wails: { invoke: () => {} } };
  try {
    await pluginsApi.callPluginAction('plug-1', 'sync', { dryRun: true });
    await pluginsApi.callPluginAction('plug-1', 'reset', null);
    assert.deepEqual(calls, [
      { name: 'CallPluginAction', args: ['plug-1', 'sync', '{"dryRun":true}'] },
      { name: 'CallPluginAction', args: ['plug-1', 'reset', '{}'] },
    ]);
  } finally {
    delete (globalThis as Record<string, unknown>).window;
  }
});

test('pluginsApi applies streamDBQueryViaPlugin and callPluginMCPTool default arguments', async () => {
  calls.length = 0;
  (globalThis as Record<string, unknown>).window = { wails: { invoke: () => {} } };
  try {
    await pluginsApi.streamDBQueryViaPlugin('p1', 'c1', 'SELECT 1');
    await pluginsApi.callPluginMCPTool('p1', 'query', { q: 1 });
    await pluginsApi.checkSignedRegistryUpdates('https://example.test/i.json', 'ed25519:abc');
    assert.deepEqual(calls[0], {
      name: 'StreamDBQueryViaPlugin',
      args: ['p1', 'c1', 'SELECT 1', 250, 5000, false],
    });
    assert.deepEqual(calls[1], {
      name: 'CallPluginMCPTool',
      args: ['p1', 'query', { q: 1 }, 'read-only'],
    });
    assert.deepEqual(calls[2], {
      name: 'CheckSignedRegistryUpdates',
      args: ['https://example.test/i.json', 'ed25519:abc'],
    });
  } finally {
    delete (globalThis as Record<string, unknown>).window;
  }
});

test('pluginsApi wires trust audit, verified registry check, and pin rotation RPCs', async () => {
  calls.length = 0;
  (globalThis as Record<string, unknown>).window = { wails: { invoke: () => {} } };
  try {
    await pluginsApi.checkRegistryUpdatesVerified({ indexUrl: 'https://example.test/i.json', mode: 'cosign' });
    await pluginsApi.revokePluginSessionToken('p1');
    await pluginsApi.clearRegistryBookmarkPin('bm-1');
    await pluginsApi.pinRegistryBookmarkKey('bm-1', 'abcd');
    assert.deepEqual(calls, [
      {
        name: 'CheckRegistryUpdatesVerified',
        args: [
          {
            indexUrl: 'https://example.test/i.json',
            mode: 'cosign',
            pinnedEd25519Key: '',
            cosignBundleJson: '',
            cosignBundleUrl: '',
            cosignPublicKeyPem: '',
          },
        ],
      },
      { name: 'RevokePluginSessionToken', args: ['p1'] },
      { name: 'ClearRegistryBookmarkPin', args: ['bm-1'] },
      { name: 'PinRegistryBookmarkKey', args: ['bm-1', 'abcd'] },
    ]);
  } finally {
    delete (globalThis as Record<string, unknown>).window;
  }
});
