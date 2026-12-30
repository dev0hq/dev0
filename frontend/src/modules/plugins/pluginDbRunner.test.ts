import assert from 'node:assert/strict';
import { register } from 'node:module';
import test from 'node:test';

const stubSource = `
export const calls = {
  listPlugins: [],
  queryPluginDB: [],
  streamDBQueryViaPlugin: [],
};
export const pluginsApi = {
  listPlugins: async () => calls.listPlugins.shift() ?? [],
  queryPluginDB: async (pluginId, query) => {
    calls.queryPluginDB.push({ pluginId, query });
    return calls.queryPluginDBResult;
  },
  streamDBQueryViaPlugin: async (pluginId, connId, sqlText, batchSize, maxRows, confirmProd) => {
    calls.streamDBQueryViaPlugin.push({ pluginId, connId, sqlText, batchSize, maxRows, confirmProd });
    return calls.streamResult;
  },
};
`;
const stubUrl = `data:text/javascript,${encodeURIComponent(stubSource)}`;
const loaderSrc = `
export async function resolve(specifier, context, nextResolve) {
  if (specifier === './api') {
    return { url: ${JSON.stringify(stubUrl)}, shortCircuit: true };
  }
  return nextResolve(specifier, context);
}
`;
register(`data:text/javascript,${encodeURIComponent(loaderSrc)}`);

const { calls } = (await import(stubUrl)) as {
  calls: {
    listPlugins: unknown[];
    queryPluginDB: Array<{ pluginId: string; query: string }>;
    queryPluginDBResult: unknown;
    streamDBQueryViaPlugin: Array<{
      pluginId: string;
      connId: string;
      sqlText: string;
      batchSize: number;
      maxRows: number;
      confirmProd: boolean;
    }>;
    streamResult: unknown;
  };
};

const {
  PluginDbRunner,
  hasDbDriverCapability,
  hasDbStreamCapability,
  isApprovedDbDriverPlugin,
  listActiveDbDriverPlugins,
  runPluginDbQuery,
  streamPluginDbQuery,
} = await import('./pluginDbRunner.ts');

function makePlugin(
  overrides: Partial<{ approved: boolean; digestOk: boolean; running: boolean; caps: string[] }> = {},
) {
  return {
    approved: overrides.approved ?? true,
    digestOk: overrides.digestOk ?? true,
    running: overrides.running ?? true,
    manifest: { id: 'plug-1', name: 'Plug 1', version: '1.0.0', capabilities: overrides.caps },
  } as never;
}

test('hasDbDriverCapability and hasDbStreamCapability detect declared capabilities accurately', () => {
  assert.equal(hasDbDriverCapability(makePlugin({ caps: ['db:driver'] })), true);
  assert.equal(hasDbDriverCapability(makePlugin({ caps: ['db:driver:stream'] })), false);
  assert.equal(hasDbDriverCapability(makePlugin({ caps: undefined })), false);

  assert.equal(hasDbStreamCapability(makePlugin({ caps: ['db:driver:stream'] })), true);
  assert.equal(hasDbStreamCapability(makePlugin({ caps: ['db:driver'] })), false);
  assert.equal(hasDbStreamCapability(makePlugin({ caps: undefined })), false);
});

test('isApprovedDbDriverPlugin requires approved, digestOk, running, and a DB capability', () => {
  assert.equal(isApprovedDbDriverPlugin(makePlugin({ caps: ['db:driver'] })), true);
  assert.equal(isApprovedDbDriverPlugin(makePlugin({ caps: ['db:driver:stream'] })), true);
  assert.equal(isApprovedDbDriverPlugin(makePlugin({ approved: false, caps: ['db:driver'] })), false);
  assert.equal(isApprovedDbDriverPlugin(makePlugin({ digestOk: false, caps: ['db:driver'] })), false);
  assert.equal(isApprovedDbDriverPlugin(makePlugin({ running: false, caps: ['db:driver'] })), false);
  assert.equal(isApprovedDbDriverPlugin(makePlugin({ caps: ['log:parser'] })), false);
});

test('listActiveDbDriverPlugins filters down to approved running DB plugins', async () => {
  const good1 = makePlugin({ caps: ['db:driver'] });
  const good2 = makePlugin({ caps: ['db:driver:stream'] });
  const bad1 = makePlugin({ running: false, caps: ['db:driver'] });
  const bad2 = makePlugin({ caps: ['mcp:tool'] });
  calls.listPlugins.push([good1, bad1, good2, bad2]);

  const active = await listActiveDbDriverPlugins();
  assert.deepEqual(active, [good1, good2]);
});

test('runPluginDbQuery rejects blank queries without calling plugin API', async () => {
  calls.queryPluginDB.length = 0;
  await assert.rejects(() => runPluginDbQuery('duckdb', '   \n\t '), /Enter a query/);
  assert.equal(calls.queryPluginDB.length, 0);
});

test('runPluginDbQuery trims query and formats object results as pretty JSON', async () => {
  calls.queryPluginDB.length = 0;
  calls.queryPluginDBResult = { rows: [[1, 'ok']] };

  const res = await runPluginDbQuery('duckdb', '  SELECT 1  ');
  assert.equal(res.pluginId, 'duckdb');
  assert.equal(res.query, 'SELECT 1');
  assert.equal(res.formatted, JSON.stringify({ rows: [[1, 'ok']] }, null, 2));
  assert.ok(res.durationMs >= 0);
  assert.deepEqual(calls.queryPluginDB, [{ pluginId: 'duckdb', query: 'SELECT 1' }]);
});

test('runPluginDbQuery preserves raw string results without double-encoding', async () => {
  calls.queryPluginDBResult = 'plain-text-output';
  const res = await runPluginDbQuery('duckdb', 'EXPLAIN 1');
  assert.equal(res.formatted, 'plain-text-output');
  assert.equal(res.raw, 'plain-text-output');
});

test('streamPluginDbQuery rejects blank queries', async () => {
  calls.streamDBQueryViaPlugin.length = 0;
  await assert.rejects(() => streamPluginDbQuery('duckdb', ''), /Enter a query to stream/);
  assert.equal(calls.streamDBQueryViaPlugin.length, 0);
});

test('streamPluginDbQuery forwards defaults and exposes stream metadata', async () => {
  calls.streamDBQueryViaPlugin.length = 0;
  calls.streamResult = { totalRows: 42, truncated: true, columns: ['id'], rows: [] };

  const res = await streamPluginDbQuery('duckdb', '  SELECT * FROM events  ');
  assert.deepEqual(calls.streamDBQueryViaPlugin, [
    {
      pluginId: 'duckdb',
      connId: '',
      sqlText: 'SELECT * FROM events',
      batchSize: 250,
      maxRows: 5000,
      confirmProd: false,
    },
  ]);
  assert.equal(res.streamed, true);
  assert.equal(res.totalRows, 42);
  assert.equal(res.truncated, true);
  assert.equal(res.formatted, JSON.stringify(calls.streamResult, null, 2));
});

test('streamPluginDbQuery honors explicit batchSize and maxRows overrides', async () => {
  calls.streamDBQueryViaPlugin.length = 0;
  calls.streamResult = { totalRows: 10, truncated: false };

  await streamPluginDbQuery('duckdb', 'SELECT 1', 50, 1000);
  assert.equal(calls.streamDBQueryViaPlugin[0].batchSize, 50);
  assert.equal(calls.streamDBQueryViaPlugin[0].maxRows, 1000);
  assert.equal(PluginDbRunner.runPluginDbQuery, runPluginDbQuery);
});
