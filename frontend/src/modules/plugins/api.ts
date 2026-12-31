import * as wailsDb from '../../../bindings/github.com/dev0hq/dev0/internal/app/dbapi';
import * as wailsLogs from '../../../bindings/github.com/dev0hq/dev0/internal/app/logsapi';
import * as wailsPlugins from '../../../bindings/github.com/dev0hq/dev0/internal/app/pluginsapi';
import type * as wapp from '../../../bindings/github.com/dev0hq/dev0/internal/app/models';
import type * as wplugins from '../../../bindings/github.com/dev0hq/dev0/internal/plugins/models';
import { invoke } from '../../lib/invoke';
import type { LogEntry } from '../../lib/types';

export type PluginPack = wplugins.Pack;
export interface PackLoadError {
  file: string;
  error: string;
}
export interface PacksLoadResult {
  packs: PluginPack[];
  errors?: PackLoadError[];
}
export interface PluginPanelUpdateEvent {
  pluginId: string;
  schema: PluginPanelSchema;
}

export type SessionTokenInfo = wplugins.SessionTokenInfo;

export type PluginInfo = wapp.PluginInfo & {
  protocolVersion?: number;
  features?: string[];
  sessionToken?: SessionTokenInfo;
};
export type PluginApproval = wapp.PluginApproval;
export type PluginStatus = wplugins.PluginStatus;
export type PluginTabInfo = wapp.PluginTabInfo;
export type PluginMCPToolInfo = wapp.PluginMCPToolInfo;
export type DBQueryStreamChunk = wplugins.DBQueryStreamChunk;
export type PluginDBStreamResult = wapp.PluginDBStreamResult;

export type RegistrySignatureMode = 'any' | 'ed25519' | 'cosign';

export interface VerifiedRegistryCheckRequest {
  indexUrl: string;
  mode?: RegistrySignatureMode;
  pinnedEd25519Key?: string;
  cosignBundleJson?: string;
  cosignBundleUrl?: string;
  cosignPublicKeyPem?: string;
}

export interface RegistryTrustSummary {
  mode: string;
  keyFingerprint?: string;
  tofuFirstSeen?: boolean;
  cosignRekorIndex?: number;
  verifiedAt: string;
}

export interface VerifiedRegistryUpdatesResult {
  trust: RegistryTrustSummary;
  entries: RegistryEntryStatus[];
}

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

export interface RegistryEntryStatus {
  entry: RegistryEntry;
  installed: boolean;
  installedVersion?: string;
  installedSha256?: string;
  updateAvailable: boolean;
  shaChanged: boolean;
  addedCapabilities?: string[];
  removedCapabilities?: string[];
}

export interface RegistryBookmark {
  id: string;
  name: string;
  url: string;
  publicKey?: string;
  official?: boolean;
  createdAt?: string;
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

export const pluginsApi = {
  listPacks: () =>
    invoke<PluginPack[]>(
      'PluginsAPI',
      'ListPacks',
      () => wailsPlugins.ListPacks(),
      () => [],
    ),
  listPacksDetailed: () =>
    invoke<PacksLoadResult>(
      'PluginsAPI',
      'ListPacksDetailed',
      () => wailsPlugins.ListPacksDetailed() as unknown as Promise<PacksLoadResult>,
      () => ({ packs: [], errors: [] }),
    ),
  reloadPacks: () =>
    invoke<PacksLoadResult>(
      'PluginsAPI',
      'ReloadPacks',
      () => wailsPlugins.ReloadPacks() as unknown as Promise<PacksLoadResult>,
      () => ({ packs: [], errors: [] }),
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
      () => wailsPlugins.ListPluginRegistry(indexURL) as unknown as Promise<RegistryEntry[]>,
      () => [],
    ),
  installFromRegistry: (entry: RegistryEntry) =>
    invoke<RegistryInstallResult>(
      'PluginsAPI',
      'InstallFromRegistry',
      () =>
        wailsPlugins.InstallFromRegistry(
          entry as unknown as wplugins.RegistryEntry,
        ) as unknown as Promise<RegistryInstallResult>,
    ),
  renderPluginPanel: (pluginID: string) =>
    invoke<PluginPanelSchema>(
      'PluginsAPI',
      'RenderPluginPanel',
      () => wailsPlugins.RenderPluginPanel(pluginID) as unknown as Promise<PluginPanelSchema>,
    ),
  queryPluginDB: (pluginID: string, query: string) =>
    invoke<unknown>('PluginsAPI', 'QueryPluginDB', () => wailsPlugins.QueryPluginDB(pluginID, query)),
  streamDBQueryViaPlugin: (
    pluginID: string,
    connID: string,
    sqlText: string,
    batchSize = 250,
    maxRows = 5000,
    confirmProd = false,
  ) =>
    invoke<PluginDBStreamResult>('DBAPI', 'StreamDBQueryViaPlugin', () =>
      wailsDb.StreamDBQueryViaPlugin(pluginID, connID, sqlText, batchSize, maxRows, confirmProd),
    ),
  parseLogsWithPlugin: (pluginID: string, source: string, lines: string[]) =>
    invoke<LogEntry[]>(
      'LogsAPI',
      'ParseLogsWithPlugin',
      () => wailsLogs.ParseLogsWithPlugin(pluginID, source, lines) as unknown as Promise<LogEntry[]>,
      () => [],
    ),
  proxyPluginLoopbackHTTP: (pluginID: string, method: string, rawURL: string, body: string) =>
    invoke<LoopbackHTTPResponse>('PluginsAPI', 'ProxyPluginLoopbackHTTP', () =>
      wailsPlugins.ProxyPluginLoopbackHTTP(pluginID, method, rawURL, body),
    ),
  uninstallPlugin: (id: string) =>
    invoke<void>('PluginsAPI', 'UninstallPlugin', () => wailsPlugins.UninstallPlugin(id)),
  uninstallPack: (id: string) => invoke<void>('PluginsAPI', 'UninstallPack', () => wailsPlugins.UninstallPack(id)),
  setPluginAutoStart: (id: string, enabled: boolean) =>
    invoke<void>('PluginsAPI', 'SetPluginAutoStart', () => wailsPlugins.SetPluginAutoStart(id, enabled)),
  checkRegistryUpdates: (indexURL: string) =>
    invoke<RegistryEntryStatus[]>(
      'PluginsAPI',
      'CheckRegistryUpdates',
      () => wailsPlugins.CheckRegistryUpdates(indexURL) as unknown as Promise<RegistryEntryStatus[]>,
      () => [],
    ),
  checkSignedRegistryUpdates: (indexURL: string, pinnedPublicKey: string) =>
    invoke<RegistryEntryStatus[]>(
      'PluginsAPI',
      'CheckSignedRegistryUpdates',
      () =>
        wailsPlugins.CheckSignedRegistryUpdates(indexURL, pinnedPublicKey) as unknown as Promise<RegistryEntryStatus[]>,
      () => [],
    ),
  checkRegistryUpdatesVerified: ({
    indexUrl,
    mode = 'any',
    pinnedEd25519Key = '',
    cosignBundleJson = '',
    cosignBundleUrl = '',
    cosignPublicKeyPem = '',
  }: VerifiedRegistryCheckRequest) =>
    invoke<VerifiedRegistryUpdatesResult>(
      'PluginsAPI',
      'CheckRegistryUpdatesVerified',
      () =>
        wailsPlugins.CheckRegistryUpdatesVerified({
          indexUrl,
          mode,
          pinnedEd25519Key,
          cosignBundleJson,
          cosignBundleUrl,
          cosignPublicKeyPem,
        }) as unknown as Promise<VerifiedRegistryUpdatesResult>,
      () => ({ trust: { mode: 'ed25519-tofu', verifiedAt: '' }, entries: [] }),
    ),
  revokePluginSessionToken: (id: string) =>
    invoke<void>('PluginsAPI', 'RevokePluginSessionToken', () => wailsPlugins.RevokePluginSessionToken(id)),
  clearRegistryBookmarkPin: (id: string) =>
    invoke<void>('PluginsAPI', 'ClearRegistryBookmarkPin', () => wailsPlugins.ClearRegistryBookmarkPin(id)),
  pinRegistryBookmarkKey: (id: string, pubkey: string) =>
    invoke<RegistryBookmark>('PluginsAPI', 'PinRegistryBookmarkKey', () =>
      wailsPlugins.PinRegistryBookmarkKey(id, pubkey),
    ),
  updateFromRegistry: (entry: RegistryEntry) =>
    invoke<RegistryInstallResult>(
      'PluginsAPI',
      'UpdateFromRegistry',
      () =>
        wailsPlugins.UpdateFromRegistry(
          entry as unknown as wplugins.RegistryEntry,
        ) as unknown as Promise<RegistryInstallResult>,
    ),
  officialRegistryPreset: () =>
    invoke<RegistryBookmark>(
      'PluginsAPI',
      'OfficialRegistryPreset',
      () => wailsPlugins.OfficialRegistryPreset(),
      () => ({
        id: 'official-dev0',
        name: 'Official dev0 Registry',
        url: 'https://dev0hq.github.io/plugin-registry/index.json',
        official: true,
      }),
    ),
  listRegistryBookmarks: () =>
    invoke<RegistryBookmark[]>(
      'PluginsAPI',
      'ListRegistryBookmarks',
      () => wailsPlugins.ListRegistryBookmarks(),
      () => [],
    ),
  saveRegistryBookmark: (name: string, url: string) =>
    invoke<RegistryBookmark>('PluginsAPI', 'SaveRegistryBookmark', () => wailsPlugins.SaveRegistryBookmark(name, url)),
  deleteRegistryBookmark: (id: string) =>
    invoke<void>('PluginsAPI', 'DeleteRegistryBookmark', () => wailsPlugins.DeleteRegistryBookmark(id)),
  listPluginTabs: () =>
    invoke<PluginTabInfo[]>(
      'PluginsAPI',
      'ListPluginTabs',
      () => wailsPlugins.ListPluginTabs(),
      () => [],
    ),
  formatSQLWithPlugin: (pluginId: string, sqlText: string) =>
    invoke<string>('PluginsAPI', 'FormatSQLWithPlugin', () => wailsPlugins.FormatSQLWithPlugin(pluginId, sqlText)),
  formatRedisWithPlugin: (pluginId: string, value: string) =>
    invoke<string>('PluginsAPI', 'FormatRedisWithPlugin', () => wailsPlugins.FormatRedisWithPlugin(pluginId, value)),
  listPluginMCPTools: (pluginId = '') =>
    invoke<PluginMCPToolInfo[]>(
      'PluginsAPI',
      'ListPluginMCPTools',
      () => wailsPlugins.ListPluginMCPTools(pluginId),
      () => [],
    ),
  callPluginMCPTool: (pluginId: string, toolName: string, args: Record<string, unknown>, mode = 'read-only') =>
    invoke<unknown>('PluginsAPI', 'CallPluginMCPTool', () =>
      wailsPlugins.CallPluginMCPTool(pluginId, toolName, args, mode),
    ),
};
