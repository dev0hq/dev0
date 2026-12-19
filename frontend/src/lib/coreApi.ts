import * as wailsApp from '../../wailsjs/go/app/App';
import * as wailsRuntime from '../../wailsjs/go/app/RuntimeAPI';
import type { config as wconfig, importer as wimporter, phpmgr as wphp } from '../../wailsjs/go/models';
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
} from './types';

export const FALLBACK_BOOT: BootstrapPayload = {
  version: '1.0.0',
  platform: 'windows/amd64',
  goVersion: 'go1.26.0',
  paths: {
    baseDir: '%AppData%\\dev0',
    configFile: '%AppData%\\dev0\\config.json',
    database: '%AppData%\\dev0\\dev0.db',
    servicesDir: '%AppData%\\dev0\\services.d',
    logsDir: '%AppData%\\dev0\\logs',
    runtimesDir: '%AppData%\\dev0\\runtimes',
    backupsDir: '%AppData%\\dev0\\backups',
    certsDir: '%AppData%\\dev0\\certs',
  },
  config: {
    theme: 'system',
    density: 'comfortable',
    fontSize: 14,
    wwwRoots: ['D:\\www'],
    tld: 'test',
    bindAddress: '127.0.0.1',
    runtimeDir: '%AppData%\\dev0\\runtimes',
    backupDir: '%AppData%\\dev0\\backups',
    backupRetention: 10,
    launchAtStartup: false,
    startMinimized: false,
    autoStartServices: false,
    autoStartTray: false,
    minimizeToTray: true,
    safeModeDefault: true,
    enabledModules: ['services', 'sites', 'logs', 'ssh', 'database', 'redis', 'http', 'reviews', 'terminal', 'settings'],
    keybindings: { palette: 'Ctrl+K', logs: 'Ctrl+`' },
    hooks: {},
  },
  modules: [],
  moduleData: {},
  services: [
    { id: 'nginx', name: 'Nginx', category: 'web', version: '1.27', source: 'missing', binaryPath: '', ports: [80, 443], activePort: 80, status: 'missing', pid: 0, builtIn: true, enabled: true, healthProbe: 'tcp:80', candidates: [] },
    { id: 'php', name: 'PHP-CGI / FPM', category: 'runtime', version: '8.3', source: 'missing', binaryPath: '', ports: [9000], activePort: 9000, status: 'missing', pid: 0, builtIn: true, enabled: true, healthProbe: 'tcp:9000', candidates: [] },
    { id: 'mysql', name: 'MySQL / MariaDB', category: 'database', version: '8.4', source: 'missing', binaryPath: '', ports: [3306], activePort: 3306, status: 'missing', pid: 0, builtIn: true, enabled: true, healthProbe: 'tcp:3306', candidates: [] },
    { id: 'postgres', name: 'PostgreSQL', category: 'database', version: '17', source: 'missing', binaryPath: '', ports: [5432], activePort: 5432, status: 'missing', pid: 0, builtIn: true, enabled: true, healthProbe: 'tcp:5432', candidates: [] },
    { id: 'redis', name: 'Redis', category: 'cache', version: '7.4', source: 'missing', binaryPath: '', ports: [6379], activePort: 6379, status: 'missing', pid: 0, builtIn: true, enabled: true, healthProbe: 'tcp:6379', candidates: [] },
    { id: 'mailpit', name: 'Mailpit', category: 'mail', version: '1.21', source: 'missing', binaryPath: '', ports: [8025, 1025], activePort: 8025, status: 'missing', pid: 0, builtIn: true, enabled: true, healthProbe: 'http:http://127.0.0.1:8025/api/v1/messages', candidates: [] },
  ],
  sites: [],
  watchers: [],
  shareTunnels: [],
  mailpitUnread: 0,
  lastView: 'services',
  logs: [
    { id: 1, ts: '12:00:00', source: 'app', level: 'ok', message: 'dev0 1.0.0 ready (browser preview mode)', raw: 'dev0 1.0.0 ready' },
  ],
};

export const coreApi = {
  isDesktop: () => isDesktop('App'),
  bootstrap: () => invoke<BootstrapPayload>('App', 'Bootstrap', () => wailsApp.Bootstrap(), () => structuredClone(FALLBACK_BOOT)),
  listModules: () => invoke<ModuleManifest[]>('App', 'ListModules', () => wailsApp.ListModules(), () => []),
  saveConfig: (c: Config) => invoke<Config>('App', 'SaveConfig', () => wailsApp.SaveConfig(c as wconfig.Config), () => c),
  saveLastView: (v: string) => invoke<void>('App', 'SaveLastView', () => wailsApp.SaveLastView(v), () => undefined),
  openPath: (target: string) => invoke<void>('App', 'OpenPath', () => wailsApp.OpenPath(target), () => undefined),
  openAbsoluteDir: (dir: string) => invoke<void>('App', 'OpenAbsoluteDir', () => wailsApp.OpenAbsoluteDir(dir), () => undefined),
  pickDirectory: (title: string, defaultDir = '') => invoke<string>('App', 'PickDirectory', () => wailsApp.PickDirectory(title, defaultDir), () => ''),
  pickFile: (title: string, filterName = '', pattern = '') => invoke<string>('App', 'PickFile', () => wailsApp.PickFile(title, filterName, pattern), () => ''),
  readKnownHosts: () => invoke<string>('App', 'ReadKnownHosts', () => wailsApp.ReadKnownHosts(), () => ''),
  getSecretsHealth: () => invoke<string>('App', 'GetSecretsHealth', () => wailsApp.GetSecretsHealth(), () => 'Browser preview mode'),
  windowMinimize: () => invoke<void>('App', 'WindowMinimize', () => wailsApp.WindowMinimize(), () => undefined),
  windowToggleMaximize: () => invoke<void>('App', 'WindowToggleMaximize', () => wailsApp.WindowToggleMaximize(), () => undefined),
  windowHideToTray: () => invoke<void>('App', 'WindowHideToTray', () => wailsApp.WindowHideToTray(), () => undefined),
  windowClose: () => invoke<void>('App', 'WindowClose', () => wailsApp.WindowClose(), () => undefined),
  quitApp: () => invoke<void>('App', 'QuitApp', () => wailsApp.QuitApp(), () => undefined),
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
    return invoke<void>('App', 'OpenURL', () => wailsApp.OpenURL(safeUrl), () => {
      window.open(safeUrl, '_blank', 'noopener,noreferrer');
    });
  },
};

export const runtimeApi = {
  listPHPVersions: () => invoke<PHPVersion[]>('RuntimeAPI', 'ListPHPVersions', () => wailsRuntime.ListPHPVersions(), () => []),
  readPHPIni: (iniPath: string) => invoke<PHPIniSettings>('RuntimeAPI', 'ReadPHPIni', () => wailsRuntime.ReadPHPIni(iniPath)),
  writePHPIni: (iniPath: string, patch: PHPIniPatch) => invoke<string>('RuntimeAPI', 'WritePHPIni', () => wailsRuntime.WritePHPIni(iniPath, patch as wphp.PHPIniPatch)),
  setActivePHP: (version: string) => invoke<ServiceStatus[]>('RuntimeAPI', 'SetActivePHP', () => wailsRuntime.SetActivePHP(version)),
  inspectServicePorts: () => invoke<Record<number, PortOwner>>('RuntimeAPI', 'InspectServicePorts', () => wailsRuntime.InspectServicePorts(), () => ({})),
  killPortProcess: (pid: number) => invoke<void>('RuntimeAPI', 'KillPortProcess', () => wailsRuntime.KillPortProcess(pid)),
  killPortOwner: (port: number, expectedPid: number, expectedName: string) =>
    invoke<void>('RuntimeAPI', 'KillPortOwner', () => wailsRuntime.KillPortOwner(port, expectedPid, expectedName)),
  assignFreeServicePort: (id: string, preferred: number) => invoke<number>('RuntimeAPI', 'AssignFreeServicePort', () => wailsRuntime.AssignFreeServicePort(id, preferred)),
  listEditors: () => invoke<EditorInfo[]>('RuntimeAPI', 'ListEditors', () => wailsRuntime.ListEditors(), () => []),
  openInEditor: (folderPath: string, editorId = '') => invoke<void>('RuntimeAPI', 'OpenInEditor', () => wailsRuntime.OpenInEditor(folderPath, editorId)),
  openStackShell: (folderPath: string) => invoke<void>('RuntimeAPI', 'OpenStackShell', () => wailsRuntime.OpenStackShell(folderPath)),
  officialDownloadPages: () => invoke<Record<string, string>>('RuntimeAPI', 'OfficialDownloadPages', () => wailsRuntime.OfficialDownloadPages(), () => ({})),
  resolveLatestRuntime: (serviceId: string) => invoke<ReleaseAsset>('RuntimeAPI', 'ResolveLatestRuntime', () => wailsRuntime.ResolveLatestRuntime(serviceId)),
  installServiceRuntime: (serviceId: string, url: string, expectedSha256: string) =>
    invoke<ServiceStatus[]>('RuntimeAPI', 'InstallServiceRuntime', () => wailsRuntime.InstallServiceRuntime(serviceId, url, expectedSha256)),
  scanExternalStacks: (extraDir = '') => invoke<DetectedStack[]>('RuntimeAPI', 'ScanExternalStacks', () => wailsRuntime.ScanExternalStacks(extraDir), () => []),
  applyStackImport: (stack: DetectedStack, addWWW: boolean, installApache: boolean, apachePort: number) =>
    invoke<Config>('RuntimeAPI', 'ApplyStackImport', () => wailsRuntime.ApplyStackImport(stack as wimporter.DetectedStack, addWWW, installApache, apachePort)),
  installApachePreset: (port = 8080) => invoke<ServiceStatus[]>('RuntimeAPI', 'InstallApachePreset', () => wailsRuntime.InstallApachePreset(port)),
  runDoctor: () => invoke<DoctorReport>('RuntimeAPI', 'RunDoctor', () => wailsRuntime.RunDoctor(), () => ({ checks: [], logsBytes: 0, backupsBytes: 0 })),
};
