import { pluginsApi, type PluginInfo } from './api';

export interface PluginDbQueryResult {
  pluginId: string;
  query: string;
  durationMs: number;
  raw: unknown;
  formatted: string;
}

export function isApprovedDbDriverPlugin(p: PluginInfo): boolean {
  return Boolean(p.approved && p.digestOk && p.running && (p.manifest.capabilities ?? []).includes('db:driver'));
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

export const PluginDbRunner = {
  isApprovedDbDriverPlugin,
  listActiveDbDriverPlugins,
  runPluginDbQuery,
};
