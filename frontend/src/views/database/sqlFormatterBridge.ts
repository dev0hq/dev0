import * as wailsPlugins from '../../../bindings/github.com/dev0hq/dev0/internal/app/pluginsapi';
import type * as wapp from '../../../bindings/github.com/dev0hq/dev0/internal/app/models';
import { invoke } from '../../lib/invoke';

export interface SqlFormatterPlugin {
  id: string;
  name: string;
  version: string;
}

/**
 * Discovers approved, running plugins declaring the `formatter:sql` capability.
 * Uses Wails bindings directly to avoid editing modules/plugins/api.ts.
 */
export async function listSqlFormatterPlugins(): Promise<SqlFormatterPlugin[]> {
  try {
    const list = await invoke<wapp.PluginInfo[]>(
      'PluginsAPI',
      'ListPlugins',
      () => wailsPlugins.ListPlugins(),
      () => [],
    );
    return list
      .filter(
        (p) =>
          p.approved &&
          p.running &&
          Array.isArray(p.manifest?.capabilities) &&
          p.manifest.capabilities.includes('formatter:sql'),
      )
      .map((p) => ({
        id: p.manifest.id,
        name: p.manifest.name || p.manifest.id,
        version: p.manifest.version || '',
      }));
  } catch {
    return [];
  }
}

/** Invokes `formatter.sql` on an approved running plugin holding `formatter:sql`. */
export function formatSqlWithPlugin(pluginId: string, sqlText: string): Promise<string> {
  return invoke<string>('PluginsAPI', 'FormatSQLWithPlugin', () => wailsPlugins.FormatSQLWithPlugin(pluginId, sqlText));
}
