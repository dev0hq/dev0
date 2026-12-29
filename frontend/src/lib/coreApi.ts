import * as wailsShell from '../../bindings/github.com/dev0hq/dev0/internal/app/shellapi';
import * as wailsRuntime from '../../bindings/github.com/dev0hq/dev0/internal/app/runtimeapi';
import type * as wapp from '../../bindings/github.com/dev0hq/dev0/internal/app/models';
import type { MCPAuditPage, MCPAuditQuery } from '../../bindings/github.com/dev0hq/dev0/internal/app/models';
import type * as wconfig from '../../bindings/github.com/dev0hq/dev0/internal/config/models';
import type * as wdaemon from '../../bindings/github.com/dev0hq/dev0/internal/daemon/models';
import type * as wimporter from '../../bindings/github.com/dev0hq/dev0/internal/importer/models';
import type * as wphp from '../../bindings/github.com/dev0hq/dev0/internal/phpmgr/models';
import { invoke, isDesktop } from './invoke';
import { FALLBACK_APP_VERSION } from './version';
import type {
  BootstrapPayload,
  Config,
  DetectedStack,
  DoctorReport,
  EditorInfo,
  GlobalSearchHit,
  MCPToolSessionRule,
  OpenWindowInfo,
  PHPIniPatch,
  PHPIniSettings,
  PHPVersion,
  PortOwner,
  ReleaseAsset,
  ServiceStatus,
  StackTopologyV7,
  UpdateStatus,
  WindowState,
  WindowStatePatch,
  WindowSyncBroadcastResult,
} from './types';

export interface DaemonOwnershipStatus {
  enabled: boolean;
  autoStart: boolean;
  ownProxy: boolean;
  ownTunnels: boolean;
  ownScheduler: boolean;
  ownPTY: boolean;
  ownMCP: boolean;
  ownDataPlane: boolean;
  ownedLabels: string[];
  activeCount: number;
}

export function getDaemonOwnershipStatus(cfg?: Pick<Config, 'daemon'> | null): DaemonOwnershipStatus {
  const d = cfg?.daemon;
  const enabled = Boolean(d?.enabled);
  const autoStart = Boolean(d?.autoStart);
  const ownProxy = enabled && Boolean(d?.ownProxy);
  const ownTunnels = enabled && Boolean(d?.ownTunnels);
  const ownScheduler = enabled && Boolean(d?.ownScheduler);
  const ownPTY = enabled && Boolean(d?.ownPTY);
  const ownMCP = enabled && Boolean(d?.ownMCP);
  const ownDataPlane = enabled && Boolean(d?.ownDataPlane);
  const ownedLabels: string[] = [];
  if (ownProxy) ownedLabels.push('proxy');
  if (ownTunnels) ownedLabels.push('tunnels');
  if (ownScheduler) ownedLabels.push('scheduler');
  if (ownPTY) ownedLabels.push('pty');
  if (ownMCP) ownedLabels.push('mcp');
  if (ownDataPlane) ownedLabels.push('data');
  return {
    enabled,
    autoStart,
    ownProxy,
    ownTunnels,
    ownScheduler,
    ownPTY,
    ownMCP,
    ownDataPlane,
    ownedLabels,
    activeCount: ownedLabels.length,
  };
}

export const coreApi = {
  isDesktop: () => isDesktop('ShellAPI'),
  bootstrap: () =>
    invoke<BootstrapPayload>(
      'ShellAPI',
      'Bootstrap',
      () => wailsShell.Bootstrap(),
      () => import('./fallbackBoot').then((m) => structuredClone(m.FALLBACK_BOOT)),
    ),
  saveConfig: (c: Config) =>
    invoke<Config>(
      'ShellAPI',
      'SaveConfig',
      () => wailsShell.SaveConfig(c as unknown as wconfig.Config),
      () => c,
    ),
  saveLastView: (v: string) =>
    invoke<void>(
      'ShellAPI',
      'SaveLastView',
      () => wailsShell.SaveLastView(v),
      () => undefined,
    ),
  openPath: (target: string) =>
    invoke<void>(
      'ShellAPI',
      'OpenPath',
      () => wailsShell.OpenPath(target),
      () => undefined,
    ),
  openAbsoluteDir: (dir: string) =>
    invoke<void>(
      'ShellAPI',
      'OpenAbsoluteDir',
      () => wailsShell.OpenAbsoluteDir(dir),
      () => undefined,
    ),
  pickDirectory: (title: string, defaultDir = '') =>
    invoke<string>(
      'ShellAPI',
      'PickDirectory',
      () => wailsShell.PickDirectory(title, defaultDir),
      () => '',
    ),
  pickSavePath: (title: string, defaultFilename = '') =>
    invoke<string>(
      'ShellAPI',
      'PickSavePath',
      () => wailsShell.PickSavePath(title, defaultFilename),
      () => '',
    ),
  pickFile: (title: string, filterName = '', pattern = '') =>
    invoke<string>(
      'ShellAPI',
      'PickFile',
      () => wailsShell.PickFile(title, filterName, pattern),
      () => '',
    ),
  readKnownHosts: () =>
    invoke<string>(
      'ShellAPI',
      'ReadKnownHosts',
      () => wailsShell.ReadKnownHosts(),
      () => '',
    ),
  removeKnownHost: (targetLine: string) =>
    invoke<string>('ShellAPI', 'RemoveKnownHost', () => wailsShell.RemoveKnownHost(targetLine)),
  getSecretsHealth: () =>
    invoke<string>(
      'ShellAPI',
      'GetSecretsHealth',
      () => wailsShell.GetSecretsHealth(),
      () => 'Browser preview mode',
    ),
  windowMinimize: () =>
    invoke<void>(
      'ShellAPI',
      'WindowMinimize',
      () => wailsShell.WindowMinimize(),
      () => undefined,
    ),
  windowToggleMaximize: () =>
    invoke<void>(
      'ShellAPI',
      'WindowToggleMaximize',
      () => wailsShell.WindowToggleMaximize(),
      () => undefined,
    ),
  windowHideToTray: () =>
    invoke<void>(
      'ShellAPI',
      'WindowHideToTray',
      () => wailsShell.WindowHideToTray(),
      () => undefined,
    ),
  windowClose: () =>
    invoke<void>(
      'ShellAPI',
      'WindowClose',
      () => wailsShell.WindowClose(),
      () => undefined,
    ),
  windowControl: (windowName: string, action: 'minimize' | 'toggle-maximize' | 'close') =>
    invoke<void>(
      'ShellAPI',
      'WindowControl',
      () => wailsShell.WindowControl(windowName, action),
      () => undefined,
    ),
  restoreWindow: () =>
    invoke<void>(
      'ShellAPI',
      'RestoreWindow',
      () => wailsShell.RestoreWindow(),
      () => undefined,
    ),
  quitApp: () =>
    invoke<void>(
      'ShellAPI',
      'QuitApp',
      () => wailsShell.QuitApp(),
      () => undefined,
    ),
  quitGUIOnly: () =>
    invoke<void>(
      'ShellAPI',
      'QuitGUIOnly',
      () => wailsShell.QuitGUIOnly(),
      () => undefined,
    ),
  quitAndStopStack: () =>
    invoke<void>(
      'ShellAPI',
      'QuitAndStopStack',
      () => wailsShell.QuitAndStopStack(),
      () => undefined,
    ),
  getAutostartStatus: () =>
    invoke<boolean>(
      'ShellAPI',
      'GetAutostartStatus',
      () => wailsShell.GetAutostartStatus(),
      () => false,
    ),
  saveFileWithDialog: (title: string, defaultFilename: string, filterName: string, pattern: string, content: string) =>
    invoke<string>(
      'ShellAPI',
      'SaveFileWithDialog',
      () => wailsShell.SaveFileWithDialog(title, defaultFilename, filterName, pattern, content),
      () => '',
    ),
  openModuleWindow: (moduleId: string, targetId = '') =>
    invoke<void>(
      'ShellAPI',
      'OpenModuleWindow',
      () => wailsShell.OpenModuleWindow(moduleId, targetId),
      () => undefined,
    ),
  getUpdateStatus: () =>
    invoke<UpdateStatus>(
      'ShellAPI',
      'GetUpdateStatus',
      () => wailsShell.GetUpdateStatus(),
      () => ({
        state: 'unconfigured',
        currentVersion: FALLBACK_APP_VERSION,
        channel: 'stable',
        available: false,
        signed: false,
      }),
    ),
  setUpdateChannel: (channel: 'stable' | 'prerelease') =>
    invoke<UpdateStatus>(
      'ShellAPI',
      'SetUpdateChannel',
      () => wailsShell.SetUpdateChannel(channel),
      () => ({
        state: 'unconfigured',
        currentVersion: FALLBACK_APP_VERSION,
        channel,
        available: false,
        signed: false,
      }),
    ),
  checkForUpdates: () =>
    invoke<UpdateStatus>(
      'ShellAPI',
      'CheckForUpdates',
      () => wailsShell.CheckForUpdates(),
      () => ({
        state: 'unconfigured',
        currentVersion: FALLBACK_APP_VERSION,
        channel: 'stable',
        available: false,
        signed: false,
      }),
    ),
  installUpdate: () => invoke<void>('ShellAPI', 'InstallUpdate', () => wailsShell.InstallUpdate()),
  restartToUpdate: () => invoke<void>('ShellAPI', 'RestartToUpdate', () => wailsShell.RestartToUpdate()),
  sendTestNotification: () => invoke<void>('ShellAPI', 'SendTestNotification', () => wailsShell.SendTestNotification()),
  openSSHHostContextMenu: (hostId: string, x: number, y: number, windowName = 'main') =>
    invoke<void>('ShellAPI', 'OpenSSHHostContextMenu', () =>
      wailsShell.OpenSSHHostContextMenu(hostId, windowName, x, y),
    ),
  setClipboardText: (text: string) =>
    invoke<boolean>(
      'ShellAPI',
      'SetClipboardText',
      () => wailsShell.SetClipboardText(text),
      () => false,
    ),
  getClipboardText: () =>
    invoke<string>(
      'ShellAPI',
      'GetClipboardText',
      () => wailsShell.GetClipboardText(),
      () => '',
    ),
  globalSearchV2: (query: string, limit = 30) =>
    invoke<GlobalSearchHit[]>(
      'ShellAPI',
      'GlobalSearchV2',
      () => wailsShell.GlobalSearchV2(query, limit),
      () => [],
    ),
  listOpenWindows: () =>
    invoke<OpenWindowInfo[]>(
      'ShellAPI',
      'ListOpenWindows',
      () => wailsShell.ListOpenWindows(),
      () => [{ windowId: 'main', moduleId: 'shell', title: 'dev0', focused: true }],
    ),
  broadcastWindowSync: (topic: string, payload: string) =>
    invoke<WindowSyncBroadcastResult>(
      'ShellAPI',
      'BroadcastWindowSync',
      () => wailsShell.BroadcastWindowSync(topic, payload),
      () => ({ topic, sourceWindow: 'main', delivered: 0, seq: 0, viaDaemon: false }),
    ),
  getWindowSyncState: () =>
    invoke<WindowState>(
      'ShellAPI',
      'GetWindowSyncState',
      () => wailsShell.GetWindowSyncState(),
      () => ({ version: 0, detachedPanes: [], connectionLocks: [] }),
    ),
  setWindowSyncState: (patch: WindowStatePatch) =>
    invoke<WindowState>(
      'ShellAPI',
      'SetWindowSyncState',
      () => wailsShell.SetWindowSyncState(patch as unknown as wdaemon.WindowStatePatch),
      () => ({ version: 0, detachedPanes: [], connectionLocks: [] }),
    ),
  acquireWindowConnectionLock: (connId: string, kind: string, windowId: string, readOnly: boolean) =>
    invoke<void>(
      'ShellAPI',
      'AcquireWindowConnectionLock',
      () => wailsShell.AcquireWindowConnectionLock(connId, kind, windowId, readOnly),
      () => undefined,
    ),
  releaseWindowConnectionLock: (connId: string, windowId: string) =>
    invoke<boolean>(
      'ShellAPI',
      'ReleaseWindowConnectionLock',
      () => wailsShell.ReleaseWindowConnectionLock(connId, windowId),
      () => false,
    ),
  heartbeatWindowConnectionLock: (connId: string, windowId: string, leaseTTLSeconds = 30) =>
    invoke<wdaemon.ConnectionLockEntry>(
      'ShellAPI',
      'HeartbeatWindowConnectionLock',
      () => wailsShell.HeartbeatWindowConnectionLock(connId, windowId, leaseTTLSeconds),
      () => ({ connId, kind: 'db', windowId, leaseTtlSeconds: leaseTTLSeconds, readOnly: false }),
    ),
  listWindowConnectionLocks: () =>
    invoke<wdaemon.ConnectionLockEntry[]>(
      'ShellAPI',
      'ListWindowConnectionLocks',
      () => wailsShell.ListWindowConnectionLocks(),
      () => [],
    ),
  setMCPToolSessionRule: (tool: string, scope: 'once' | 'session') =>
    invoke<MCPToolSessionRule>('ShellAPI', 'SetMCPToolSessionRule', () =>
      wailsShell.SetMCPToolSessionRule(tool, scope),
    ),
  setMCPToolSessionRuleWithTTL: (tool: string, scope: 'once' | 'session', ttlMinutes: number) =>
    invoke<MCPToolSessionRule>('ShellAPI', 'SetMCPToolSessionRuleWithTTL', () =>
      wailsShell.SetMCPToolSessionRuleWithTTL(tool, scope, ttlMinutes),
    ),
  queryMCPAuditLog: (query: MCPAuditQuery) =>
    invoke<MCPAuditPage>(
      'ShellAPI',
      'QueryMCPAuditLog',
      () => wailsShell.QueryMCPAuditLog(query as unknown as wapp.MCPAuditQuery),
      () => ({ entries: [], total: 0, limit: query.limit ?? 100, offset: query.offset ?? 0, hasMore: false }),
    ),
  listMCPToolSessionRules: () =>
    invoke<MCPToolSessionRule[]>(
      'ShellAPI',
      'ListMCPToolSessionRules',
      () => wailsShell.ListMCPToolSessionRules(),
      () => [],
    ),
  clearMCPToolSessionRules: (tool = '') =>
    invoke<void>(
      'ShellAPI',
      'ClearMCPToolSessionRules',
      () => wailsShell.ClearMCPToolSessionRules(tool),
      () => undefined,
    ),
  exportMCPAuditLog: (format: 'json' | 'csv') =>
    invoke<string>(
      'ShellAPI',
      'ExportMCPAuditLog',
      () => wailsShell.ExportMCPAuditLog(format),
      () => (format === 'csv' ? 'id,time,tool,mode,status,summary\n' : '[]'),
    ),
  getStackTopologySparklines: () =>
    invoke<StackTopologyV7>(
      'ServicesAPI',
      'GetStackTopologySparklines',
      () =>
        import('../../bindings/github.com/dev0hq/dev0/internal/app/servicesapi').then((m) =>
          m.GetStackTopologySparklines(),
        ),
      () => ({
        generatedAt: new Date().toISOString(),
        nodes: [],
        edges: [],
        conflicts: [],
        sparklines: {},
        worktreeCount: 0,
        windowSec: 60,
      }),
    ),
  getDaemonOwnershipStatus,
  openURL: (url: string) => {
    let parsed: URL;
    try {
      parsed = new URL(url);
    } catch {
      return Promise.reject(new Error('Invalid URL'));
    }
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
      return Promise.reject(new Error('Only http:// and https:// URLs are allowed'));
    }
    const safeUrl = parsed.toString();
    return invoke<void>(
      'ShellAPI',
      'OpenURL',
      () => wailsShell.OpenURL(safeUrl),
      () => {
        window.open(safeUrl, '_blank', 'noopener,noreferrer');
      },
    );
  },
};

export const runtimeApi = {
  listPHPVersions: () =>
    invoke<PHPVersion[]>(
      'RuntimeAPI',
      'ListPHPVersions',
      () => wailsRuntime.ListPHPVersions(),
      () => [],
    ),
  readPHPIni: (iniPath: string) =>
    invoke<PHPIniSettings>('RuntimeAPI', 'ReadPHPIni', () => wailsRuntime.ReadPHPIni(iniPath)),
  writePHPIni: (iniPath: string, patch: PHPIniPatch) =>
    invoke<string>('RuntimeAPI', 'WritePHPIni', () =>
      wailsRuntime.WritePHPIni(iniPath, patch as unknown as wphp.PHPIniPatch),
    ),
  setActivePHP: (version: string) =>
    invoke<ServiceStatus[]>('RuntimeAPI', 'SetActivePHP', () => wailsRuntime.SetActivePHP(version)),
  inspectServicePorts: () =>
    invoke<Record<number, PortOwner>>(
      'RuntimeAPI',
      'InspectServicePorts',
      () => wailsRuntime.InspectServicePorts(),
      () => ({}),
    ),
  killPortProcess: (pid: number) =>
    invoke<void>('RuntimeAPI', 'KillPortProcess', () => wailsRuntime.KillPortProcess(pid)),
  killPortOwner: (port: number, expectedPid: number, expectedName: string) =>
    invoke<void>('RuntimeAPI', 'KillPortOwner', () => wailsRuntime.KillPortOwner(port, expectedPid, expectedName)),
  assignFreeServicePort: (id: string, preferred: number) =>
    invoke<number>('RuntimeAPI', 'AssignFreeServicePort', () => wailsRuntime.AssignFreeServicePort(id, preferred)),
  listEditors: () =>
    invoke<EditorInfo[]>(
      'RuntimeAPI',
      'ListEditors',
      () => wailsRuntime.ListEditors(),
      () => [],
    ),
  openInEditor: (folderPath: string, editorId = '') =>
    invoke<void>('RuntimeAPI', 'OpenInEditor', () => wailsRuntime.OpenInEditor(folderPath, editorId)),
  openStackShell: (folderPath: string) =>
    invoke<void>('RuntimeAPI', 'OpenStackShell', () => wailsRuntime.OpenStackShell(folderPath)),
  officialDownloadPages: () =>
    invoke<Record<string, string>>(
      'RuntimeAPI',
      'OfficialDownloadPages',
      () => wailsRuntime.OfficialDownloadPages(),
      () => ({}),
    ),
  resolveLatestRuntime: (serviceId: string) =>
    invoke<ReleaseAsset>('RuntimeAPI', 'ResolveLatestRuntime', () => wailsRuntime.ResolveLatestRuntime(serviceId)),
  installServiceRuntime: (serviceId: string, url: string, expectedSha256: string) =>
    invoke<ServiceStatus[]>('RuntimeAPI', 'InstallServiceRuntime', () =>
      wailsRuntime.InstallServiceRuntime(serviceId, url, expectedSha256),
    ),
  installServiceRuntimeVersion: (serviceId: string, version: string, url: string, expectedSha256: string) =>
    invoke<ServiceStatus[]>('RuntimeAPI', 'InstallServiceRuntimeVersion', () =>
      wailsRuntime.InstallServiceRuntimeVersion(serviceId, version, url, expectedSha256),
    ),
  scanExternalStacks: (extraDir = '') =>
    invoke<DetectedStack[]>(
      'RuntimeAPI',
      'ScanExternalStacks',
      () => wailsRuntime.ScanExternalStacks(extraDir),
      () => [],
    ),
  applyStackImport: (stack: DetectedStack, addWWW: boolean, installApache: boolean, apachePort: number) =>
    invoke<Config>('RuntimeAPI', 'ApplyStackImport', () =>
      wailsRuntime.ApplyStackImport(stack as unknown as wimporter.DetectedStack, addWWW, installApache, apachePort),
    ),
  installApachePreset: (port = 8080) =>
    invoke<ServiceStatus[]>('RuntimeAPI', 'InstallApachePreset', () => wailsRuntime.InstallApachePreset(port)),
  runDoctor: () =>
    invoke<DoctorReport>(
      'RuntimeAPI',
      'RunDoctor',
      () => wailsRuntime.RunDoctor(),
      () => ({ checks: [], logsBytes: 0, backupsBytes: 0, runtimesBytes: 0 }),
    ),
  probeDaemonStatus: () =>
    invoke<wapp.DaemonBridgeStatus>('RuntimeAPI', 'ProbeDaemonStatus', () => wailsRuntime.ProbeDaemonStatus()),
};
