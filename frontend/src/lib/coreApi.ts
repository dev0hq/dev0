import * as wailsApp from '../../bindings/github.com/dev0hq/dev0/internal/app/app';
import * as wailsRuntime from '../../bindings/github.com/dev0hq/dev0/internal/app/runtimeapi';
import type * as wconfig from '../../bindings/github.com/dev0hq/dev0/internal/config/models';
import type * as wimporter from '../../bindings/github.com/dev0hq/dev0/internal/importer/models';
import type * as wphp from '../../bindings/github.com/dev0hq/dev0/internal/phpmgr/models';
import { invoke, isDesktop } from './invoke';
import type {
  BootstrapPayload,
  Config,
  DetectedStack,
  DoctorReport,
  EditorInfo,
  ModuleManifest,
  PHPIniPatch,
  PHPIniSettings,
  PHPVersion,
  PortOwner,
  ReleaseAsset,
  ServiceStatus,
  UpdateStatus,
} from './types';

export const coreApi = {
  isDesktop: () => isDesktop('App'),
  bootstrap: () =>
    invoke<BootstrapPayload>(
      'App',
      'Bootstrap',
      () => wailsApp.Bootstrap(),
      () => import('./fallbackBoot').then((m) => structuredClone(m.FALLBACK_BOOT)),
    ),
  listModules: () =>
    invoke<ModuleManifest[]>(
      'App',
      'ListModules',
      () => wailsApp.ListModules(),
      () => [],
    ),
  saveConfig: (c: Config) =>
    invoke<Config>(
      'App',
      'SaveConfig',
      () => wailsApp.SaveConfig(c as unknown as wconfig.Config),
      () => c,
    ),
  saveLastView: (v: string) =>
    invoke<void>(
      'App',
      'SaveLastView',
      () => wailsApp.SaveLastView(v),
      () => undefined,
    ),
  openPath: (target: string) =>
    invoke<void>(
      'App',
      'OpenPath',
      () => wailsApp.OpenPath(target),
      () => undefined,
    ),
  openAbsoluteDir: (dir: string) =>
    invoke<void>(
      'App',
      'OpenAbsoluteDir',
      () => wailsApp.OpenAbsoluteDir(dir),
      () => undefined,
    ),
  pickDirectory: (title: string, defaultDir = '') =>
    invoke<string>(
      'App',
      'PickDirectory',
      () => wailsApp.PickDirectory(title, defaultDir),
      () => '',
    ),
  pickFile: (title: string, filterName = '', pattern = '') =>
    invoke<string>(
      'App',
      'PickFile',
      () => wailsApp.PickFile(title, filterName, pattern),
      () => '',
    ),
  readKnownHosts: () =>
    invoke<string>(
      'App',
      'ReadKnownHosts',
      () => wailsApp.ReadKnownHosts(),
      () => '',
    ),
  removeKnownHost: (targetLine: string) =>
    invoke<string>('App', 'RemoveKnownHost', () => wailsApp.RemoveKnownHost(targetLine)),
  getSecretsHealth: () =>
    invoke<string>(
      'App',
      'GetSecretsHealth',
      () => wailsApp.GetSecretsHealth(),
      () => 'Browser preview mode',
    ),
  windowMinimize: () =>
    invoke<void>(
      'App',
      'WindowMinimize',
      () => wailsApp.WindowMinimize(),
      () => undefined,
    ),
  windowToggleMaximize: () =>
    invoke<void>(
      'App',
      'WindowToggleMaximize',
      () => wailsApp.WindowToggleMaximize(),
      () => undefined,
    ),
  windowHideToTray: () =>
    invoke<void>(
      'App',
      'WindowHideToTray',
      () => wailsApp.WindowHideToTray(),
      () => undefined,
    ),
  windowClose: () =>
    invoke<void>(
      'App',
      'WindowClose',
      () => wailsApp.WindowClose(),
      () => undefined,
    ),
  windowControl: (windowName: string, action: 'minimize' | 'toggle-maximize' | 'close') =>
    invoke<void>(
      'App',
      'WindowControl',
      () => wailsApp.WindowControl(windowName, action),
      () => undefined,
    ),
  restoreWindow: () =>
    invoke<void>(
      'App',
      'RestoreWindow',
      () => wailsApp.RestoreWindow(),
      () => undefined,
    ),
  quitApp: () =>
    invoke<void>(
      'App',
      'QuitApp',
      () => wailsApp.QuitApp(),
      () => undefined,
    ),
  getAutostartStatus: () =>
    invoke<boolean>(
      'App',
      'GetAutostartStatus',
      () => wailsApp.GetAutostartStatus(),
      () => false,
    ),
  saveFileWithDialog: (title: string, defaultFilename: string, filterName: string, pattern: string, content: string) =>
    invoke<string>(
      'App',
      'SaveFileWithDialog',
      () => wailsApp.SaveFileWithDialog(title, defaultFilename, filterName, pattern, content),
      () => '',
    ),
  openModuleWindow: (moduleId: string, targetId = '') =>
    invoke<void>(
      'App',
      'OpenModuleWindow',
      () => wailsApp.OpenModuleWindow(moduleId, targetId),
      () => undefined,
    ),
  getUpdateStatus: () =>
    invoke<UpdateStatus>(
      'App',
      'GetUpdateStatus',
      () => wailsApp.GetUpdateStatus(),
      () => ({
        state: 'unconfigured',
        currentVersion: '1.0.0',
        available: false,
        signed: false,
      }),
    ),
  checkForUpdates: () =>
    invoke<UpdateStatus>(
      'App',
      'CheckForUpdates',
      () => wailsApp.CheckForUpdates(),
      () => ({
        state: 'unconfigured',
        currentVersion: '1.0.0',
        available: false,
        signed: false,
      }),
    ),
  installUpdate: () => invoke<void>('App', 'InstallUpdate', () => wailsApp.InstallUpdate()),
  restartToUpdate: () => invoke<void>('App', 'RestartToUpdate', () => wailsApp.RestartToUpdate()),
  sendTestNotification: () => invoke<void>('App', 'SendTestNotification', () => wailsApp.SendTestNotification()),
  openSSHHostContextMenu: (hostId: string, x: number, y: number, windowName = 'main') =>
    invoke<void>('App', 'OpenSSHHostContextMenu', () => wailsApp.OpenSSHHostContextMenu(hostId, windowName, x, y)),
  setClipboardText: (text: string) =>
    invoke<boolean>(
      'App',
      'SetClipboardText',
      () => wailsApp.SetClipboardText(text),
      () => false,
    ),
  getClipboardText: () =>
    invoke<string>(
      'App',
      'GetClipboardText',
      () => wailsApp.GetClipboardText(),
      () => '',
    ),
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
      'App',
      'OpenURL',
      () => wailsApp.OpenURL(safeUrl),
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
      () => ({ checks: [], logsBytes: 0, backupsBytes: 0 }),
    ),
};
