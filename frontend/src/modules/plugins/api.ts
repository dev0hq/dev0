import * as wailsPlugins from '../../../bindings/github.com/dev0hq/dev0/internal/app/pluginsapi';
import type * as wapp from '../../../bindings/github.com/dev0hq/dev0/internal/app/models';
import type * as wplugins from '../../../bindings/github.com/dev0hq/dev0/internal/plugins/models';
import { invoke } from '../../lib/invoke';

export type PluginPack = wplugins.Pack;
export type PluginInfo = wapp.PluginInfo;
export type PluginApproval = wapp.PluginApproval;
export type PluginStatus = wplugins.PluginStatus;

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
};
