import { pluginsApi, type PluginDBStreamResult, type PluginInfo } from './api';

export interface PluginDbQueryResult {
  pluginId: string;
  query: string;
  durationMs: number;
  raw: unknown;
  formatted: string;
  streamed?: boolean;
  totalRows?: number;
  truncated?: boolean;
}

export function hasDbDriverCapability(p: PluginInfo): boolean {
  return (p.manifest.capabilities ?? []).includes('db:driver');
}

export function hasDbStreamCapability(p: PluginInfo): boolean {
  return (p.manifest.capabilities ?? []).includes('db:driver:stream');
}

export function isApprovedDbDriverPlugin(p: PluginInfo): boolean {
  return Boolean(p.approved && p.digestOk && p.running && (hasDbDriverCapability(p) || hasDbStreamCapability(p)));
}

export async function listActiveDbDriverPlugins(): Promise<PluginInfo[]> {
  const list = await pluginsApi.listPlugins();
  return list.filter(isApprovedDbDriverPlugin);
}

export async function runPluginDbQuery(pluginId: string, query: string): Promise<PluginDbQueryResult> {
  const cleanQuery = query.trim();
  if (!cleanQuery) {
    throw new Error('Enter a query to run against the plugin driver.');
  }
  const t0 = performance.now();
  const raw = await pluginsApi.queryPluginDB(pluginId, cleanQuery);
  const durationMs = Math.max(0, Math.round(performance.now() - t0));
  const formatted = typeof raw === 'string' ? raw : JSON.stringify(raw, null, 2);
  return {
    pluginId,
    query: cleanQuery,
    durationMs,
    raw,
    formatted,
  };
}

export async function streamPluginDbQuery(
  pluginId: string,
  query: string,
  batchSize = 250,
  maxRows = 5000,
): Promise<PluginDbQueryResult> {
  const cleanQuery = query.trim();
  if (!cleanQuery) {
    throw new Error('Enter a query to stream through the plugin driver.');
  }
  const t0 = performance.now();
  const res: PluginDBStreamResult = await pluginsApi.streamDBQueryViaPlugin(
    pluginId,
    '',
    cleanQuery,
    batchSize,
    maxRows,
    false,
  );
  const durationMs = Math.max(0, Math.round(performance.now() - t0));
  return {
    pluginId,
    query: cleanQuery,
    durationMs,
    raw: res,
    formatted: JSON.stringify(res, null, 2),
    streamed: true,
    totalRows: res.totalRows,
    truncated: res.truncated,
  };
}

export const PluginDbRunner = {
  hasDbDriverCapability,
  hasDbStreamCapability,
  isApprovedDbDriverPlugin,
  listActiveDbDriverPlugins,
  runPluginDbQuery,
  streamPluginDbQuery,
};
