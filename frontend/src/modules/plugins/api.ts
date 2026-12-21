import { Call as $Call } from '@wailsio/runtime';
import * as wailsPlugins from '../../../bindings/github.com/dev0hq/dev0/internal/app/pluginsapi';
import type * as wapp from '../../../bindings/github.com/dev0hq/dev0/internal/app/models';
import type * as wplugins from '../../../bindings/github.com/dev0hq/dev0/internal/plugins/models';
import { invoke } from '../../lib/invoke';

export type PluginPack = wplugins.Pack;
export type PluginInfo = wapp.PluginInfo;
export type PluginApproval = wapp.PluginApproval;
export type PluginStatus = wplugins.PluginStatus;

export interface RegistryEntry {
  id: string;
  name: string;
  kind: 'pack' | 'plugin';
  version: string;
  description?: string;
  capabilities?: string[];
  downloadUrl: string;
  sha256: string;
  homepage?: string;
}

export interface RegistryInstallResult {
  id: string;
  kind: 'pack' | 'plugin';
  version: string;
  path: string;
  sha256: string;
  approved: boolean;
}

export interface PanelCard {
  id: string;
  label: string;
  value: string;
  tone?: '' | 'ok' | 'warn' | 'err' | 'muted';
  hint?: string;
}

export interface PanelTable {
  id: string;
  title?: string;
  columns: string[];
  rows: string[][];
}

export interface PanelAction {
  id: string;
  label: string;
  method: string;
  tone?: '' | 'primary' | 'danger';
}

export interface PluginPanelSchema {
  title: string;
  cards?: PanelCard[];
  tables?: PanelTable[];
  actions?: PanelAction[];
}

export interface LoopbackHTTPResponse {
  statusCode: number;
  headers?: Record<string, string>;
  body: string;
  truncated?: boolean;
}

const PLUGINS_SERVICE = 'github.com/dev0hq/dev0/internal/app.PluginsAPI';

export const pluginsApi = {
  listPacks: () =>
    invoke<PluginPack[]>(
      'PluginsAPI',
      'ListPacks',
      () => wailsPlugins.ListPacks(),
      () => [],
    ),
  listPlugins: () =>
    invoke<PluginInfo[]>(
      'PluginsAPI',
      'ListPlugins',
      () => wailsPlugins.ListPlugins(),
      () => [],
    ),
  approvePlugin: (id: string) =>
    invoke<PluginApproval>('PluginsAPI', 'ApprovePlugin', () => wailsPlugins.ApprovePlugin(id)),
  revokePlugin: (id: string) => invoke<void>('PluginsAPI', 'RevokePlugin', () => wailsPlugins.RevokePlugin(id)),
  startPlugin: (id: string) => invoke<PluginStatus>('PluginsAPI', 'StartPlugin', () => wailsPlugins.StartPlugin(id)),
  stopPlugin: (id: string) => invoke<void>('PluginsAPI', 'StopPlugin', () => wailsPlugins.StopPlugin(id)),
  callPluginAction: (id: string, method: string, params: unknown) =>
    invoke<unknown>('PluginsAPI', 'CallPluginAction', () =>
      wailsPlugins.CallPluginAction(id, method, JSON.stringify(params ?? {})),
    ),
  listPluginRegistry: (indexURL: string) =>
    invoke<RegistryEntry[]>(
      'PluginsAPI',
      'ListPluginRegistry',
      () => $Call.ByName(`${PLUGINS_SERVICE}.ListPluginRegistry`, indexURL),
      () => [],
    ),
  installFromRegistry: (entry: RegistryEntry) =>
    invoke<RegistryInstallResult>('PluginsAPI', 'InstallFromRegistry', () =>
      $Call.ByName(`${PLUGINS_SERVICE}.InstallFromRegistry`, entry),
    ),
  renderPluginPanel: (pluginID: string) =>
    invoke<PluginPanelSchema>('PluginsAPI', 'RenderPluginPanel', () =>
      $Call.ByName(`${PLUGINS_SERVICE}.RenderPluginPanel`, pluginID),
    ),
  queryPluginDB: (pluginID: string, query: string) =>
    invoke<unknown>('PluginsAPI', 'QueryPluginDB', () =>
      $Call.ByName(`${PLUGINS_SERVICE}.QueryPluginDB`, pluginID, query),
    ),
  proxyPluginLoopbackHTTP: (pluginID: string, method: string, rawURL: string, body: string) =>
    invoke<LoopbackHTTPResponse>('PluginsAPI', 'ProxyPluginLoopbackHTTP', () =>
      $Call.ByName(`${PLUGINS_SERVICE}.ProxyPluginLoopbackHTTP`, pluginID, method, rawURL, body),
    ),
};
