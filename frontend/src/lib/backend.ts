import * as wailsApp from '../../wailsjs/go/app/App';
import type {
  config as wconfig,
  db as wdb,
  httpclient as whttp,
  importer as wimporter,
  phpmgr as wphp,
  scaffold as wscaffold,
  store as wstore,
} from '../../wailsjs/go/models';
import type {
  BackupInfo,
  BootstrapPayload,
  ColumnInfo,
  Config,
  DBConnection,
  DetectedStack,
  DiffFile,
  DoctorReport,
  EditorInfo,
  ERDiagram,
  ExecResult,
  GitAccount,
  HTTPRequestSpec,
  HTTPResponseSpec,
  ImportResult,
  LogEntry,
  MailpitMessageDetail,
  MailpitMessageSummary,
  PHPIniPatch,
  PHPIniSettings,
  PHPVersion,
  PortOwner,
  PullRequest,
  QueryResult,
  QuickAppRequest,
  QuickAppResult,
  RedisKeyDetail,
  RedisScanResult,
  ReleaseAsset,
  SchemaDiff,
  ServiceStatus,
  SFTPEntry,
  ShareTunnelInfo,
  Site,
  Snippet,
  SSHCommandResult,
  SSHHost,
  SSHTunnelStatus,
  StackProfile,
  VhostSyncResult,
  WatcherStatus,
  WebhookEvent,
  WebhookSnapshot,
} from './types';

interface WailsWindow {
  go?: {
    app?: {
      App?: Record<string, unknown>;
    };
  };
}

function isDesktop(): boolean {
  const win = window as unknown as WailsWindow;
  return Boolean(win.go?.app?.App);
}

function invoke<T>(label: string, callDesktop: () => Promise<unknown>, fallback?: () => T | Promise<T>): Promise<T> {
  if (isDesktop()) {
    return callDesktop() as Promise<T>;
  }
  if (fallback) return Promise.resolve(fallback());
  return Promise.reject(new Error(`${label} requires desktop runtime`));
}

// Keep browser-preview fallback data decoupled from Wails runtime availability.
const FALLBACK_BOOT: BootstrapPayload = {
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

export const backend = {
  isDesktop,
  bootstrap: () => invoke<BootstrapPayload>('Bootstrap', () => wailsApp.Bootstrap(), () => structuredClone(FALLBACK_BOOT)),
  saveConfig: (c: Config) => invoke<Config>('SaveConfig', () => wailsApp.SaveConfig(c as wconfig.Config), () => c),
  saveLastView: (v: string) => invoke<void>('SaveLastView', () => wailsApp.SaveLastView(v), () => undefined),
  openPath: (target: string) => invoke<void>('OpenPath', () => wailsApp.OpenPath(target), () => undefined),
  openAbsoluteDir: (dir: string) => invoke<void>('OpenAbsoluteDir', () => wailsApp.OpenAbsoluteDir(dir), () => undefined),
  pickDirectory: (title: string, defaultDir = '') => invoke<string>('PickDirectory', () => wailsApp.PickDirectory(title, defaultDir), () => ''),
  pickFile: (title: string, filterName = '', pattern = '') => invoke<string>('PickFile', () => wailsApp.PickFile(title, filterName, pattern), () => ''),
  exportProfile: () => invoke<string>('ExportProfile', () => wailsApp.ExportProfile(), () => JSON.stringify(FALLBACK_BOOT.config, null, 2)),
  readKnownHosts: () => invoke<string>('ReadKnownHosts', () => wailsApp.ReadKnownHosts(), () => ''),
  pruneBackupsNow: () => invoke<number>('PruneBackupsNow', () => wailsApp.PruneBackupsNow(), () => 0),
  getSecretsHealth: () => invoke<string>('GetSecretsHealth', () => wailsApp.GetSecretsHealth(), () => 'Browser preview mode'),
  windowMinimize: () => invoke<void>('WindowMinimize', () => wailsApp.WindowMinimize(), () => undefined),
  windowToggleMaximize: () => invoke<void>('WindowToggleMaximize', () => wailsApp.WindowToggleMaximize(), () => undefined),
  windowHideToTray: () => invoke<void>('WindowHideToTray', () => wailsApp.WindowHideToTray(), () => undefined),
  windowClose: () => invoke<void>('WindowClose', () => wailsApp.WindowClose(), () => undefined),
  quitApp: () => invoke<void>('QuitApp', () => wailsApp.QuitApp(), () => undefined),

  // Services & Watchers
  listServices: () => invoke<ServiceStatus[]>('ListServices', () => wailsApp.ListServices(), () => FALLBACK_BOOT.services),
  scanRuntimes: () => invoke<ServiceStatus[]>('ScanRuntimes', () => wailsApp.ScanRuntimes(), () => FALLBACK_BOOT.services),
  reloadManifests: () => invoke<ServiceStatus[]>('ReloadManifests', () => wailsApp.ReloadManifests(), () => FALLBACK_BOOT.services),
  startService: (id: string) => invoke<ServiceStatus>('StartService', () => wailsApp.StartService(id)),
  stopService: (id: string) => invoke<void>('StopService', () => wailsApp.StopService(id)),
  restartService: (id: string) => invoke<ServiceStatus>('RestartService', () => wailsApp.RestartService(id)),
  startAllServices: () => invoke<ServiceStatus[]>('StartAllServices', () => wailsApp.StartAllServices()),
  stopAllServices: () => invoke<ServiceStatus[]>('StopAllServices', () => wailsApp.StopAllServices()),
  setServicePort: (id: string, port: number) => invoke<ServiceStatus[]>('SetServicePort', () => wailsApp.SetServicePort(id, port)),
  setServiceBinary: (id: string, bin: string) => invoke<ServiceStatus[]>('SetServiceBinary', () => wailsApp.SetServiceBinary(id, bin)),
  startWatcher: (site: string, name: string, command: string, workDir: string) =>
    invoke<WatcherStatus>('StartWatcher', () => wailsApp.StartWatcher(site, name, command, workDir)),
  stopWatcher: (id: string) => invoke<void>('StopWatcher', () => wailsApp.StopWatcher(id)),
  listWatchers: () => invoke<WatcherStatus[]>('ListWatchers', () => wailsApp.ListWatchers(), () => []),
  mailpitUnread: () => invoke<number>('MailpitUnread', () => wailsApp.MailpitUnread(), () => 0),

  // Sites, .env, TLS, Hosts, Share Tunnels
  listSites: () => invoke<Site[]>('ListSites', () => wailsApp.ListSites(), () => []),
  readSiteEnv: (dir: string) => invoke<string>('ReadSiteEnv', () => wailsApp.ReadSiteEnv(dir), () => ''),
  writeSiteEnv: (dir: string, content: string) => invoke<string>('WriteSiteEnv', () => wailsApp.WriteSiteEnv(dir, content)),
  enableSiteTLS: (domain: string) => invoke<string>('EnableSiteTLS', () => wailsApp.EnableSiteTLS(domain)),
  trustLocalCA: () => invoke<void>('TrustLocalCA', () => wailsApp.TrustLocalCA()),
  previewHostsBlock: () => invoke<string>('PreviewHostsBlock', () => wailsApp.PreviewHostsBlock(), () => '# BEGIN DEV0\n# END DEV0'),
  syncHostsElevated: () => invoke<void>('SyncHostsElevated', () => wailsApp.SyncHostsElevated()),
  createSiteScaffold: (name: string, kind: string) => invoke<Site>('CreateSiteScaffold', () => wailsApp.CreateSiteScaffold(name, kind)),
  listShareProviders: () => invoke<string[]>('ListShareProviders', () => wailsApp.ListShareProviders(), () => ['cloudflared', 'ngrok']),
  startShareTunnel: (site: string, provider: string, localUrl: string) =>
    invoke<ShareTunnelInfo>('StartShareTunnel', () => wailsApp.StartShareTunnel(site, provider, localUrl)),
  stopShareTunnel: (site: string) => invoke<void>('StopShareTunnel', () => wailsApp.StopShareTunnel(site)),
  listShareTunnels: () => invoke<ShareTunnelInfo[]>('ListShareTunnels', () => wailsApp.ListShareTunnels(), () => []),

  // Logs & Local Terminal
  queryLogs: (source: string, level: string, search: string, limit: number) =>
    invoke<LogEntry[]>('QueryLogs', () => wailsApp.QueryLogs(source, level, search, limit), () => FALLBACK_BOOT.logs),
  clearLogs: () => invoke<void>('ClearLogs', () => wailsApp.ClearLogs(), () => undefined),
  listLogFiles: () => invoke<string[]>('ListLogFiles', () => wailsApp.ListLogFiles(), () => []),
  tailLogFile: (path: string, parser: string, maxLines: number) =>
    invoke<LogEntry[]>('TailLogFile', () => wailsApp.TailLogFile(path, parser, maxLines), () => []),
  listLogParsers: () => invoke<string[]>('ListLogParsers', () => wailsApp.ListLogParsers(), () => ['plain', 'nginx', 'laravel', 'json']),
  runLocalCommand: (workDir: string, cmd: string) => invoke<ExecResult>('RunLocalCommand', () => wailsApp.RunLocalCommand(workDir, cmd)),
  localCommandHistory: () => invoke<ExecResult[]>('LocalCommandHistory', () => wailsApp.LocalCommandHistory(), () => []),

  // SSH, SFTP, Tunnels, Snippets
  listSSHHosts: () => invoke<SSHHost[]>('ListSSHHosts', () => wailsApp.ListSSHHosts(), () => []),
  saveSSHHost: (h: SSHHost, secret: string) => invoke<SSHHost>('SaveSSHHost', () => wailsApp.SaveSSHHost(h as wstore.SSHHost, secret)),
  deleteSSHHost: (id: string) => invoke<void>('DeleteSSHHost', () => wailsApp.DeleteSSHHost(id)),
  trustSSHHostKey: (line: string) => invoke<void>('TrustSSHHostKey', () => wailsApp.TrustSSHHostKey(line)),
  trustSSHHostChallenge: (challengeId: string) => invoke<void>('TrustSSHHostChallenge', () => wailsApp.TrustSSHHostChallenge(challengeId)),
  runSSHCommand: (hostId: string, cmd: string) => invoke<SSHCommandResult>('RunSSHCommand', () => wailsApp.RunSSHCommand(hostId, cmd)),
  startSSHTunnel: (id: string, hostId: string, localPort: number, remoteAddr: string) =>
    invoke<SSHTunnelStatus>('StartSSHTunnel', () => wailsApp.StartSSHTunnel(id, hostId, localPort, remoteAddr)),
  stopSSHTunnel: (id: string) => invoke<void>('StopSSHTunnel', () => wailsApp.StopSSHTunnel(id)),
  listSSHTunnels: () => invoke<SSHTunnelStatus[]>('ListSSHTunnels', () => wailsApp.ListSSHTunnels(), () => []),
  sftpList: (hostId: string, dir: string) => invoke<SFTPEntry[]>('SFTPList', () => wailsApp.SFTPList(hostId, dir), () => []),
  sftpReadFile: (hostId: string, path: string) => invoke<string>('SFTPReadFile', () => wailsApp.SFTPReadFile(hostId, path)),
  sftpWriteFile: (hostId: string, path: string, content: string) =>
    invoke<void>('SFTPWriteFile', () => wailsApp.SFTPWriteFile(hostId, path, content)),
  listSnippets: () => invoke<Snippet[]>('ListSnippets', () => wailsApp.ListSnippets(), () => []),
  saveSnippet: (s: Snippet) => invoke<Snippet>('SaveSnippet', () => wailsApp.SaveSnippet(s as wstore.Snippet)),
  deleteSnippet: (id: string) => invoke<void>('DeleteSnippet', () => wailsApp.DeleteSnippet(id)),

  // Databases, Backups, Schema Diff
  listDBConnections: () => invoke<DBConnection[]>('ListDBConnections', () => wailsApp.ListDBConnections(), () => []),
  saveDBConnection: (c: DBConnection, pw: string) => invoke<DBConnection>('SaveDBConnection', () => wailsApp.SaveDBConnection(c as wstore.DBConnection, pw)),
  deleteDBConnection: (id: string) => invoke<void>('DeleteDBConnection', () => wailsApp.DeleteDBConnection(id)),
  testDBConnection: (id: string) => invoke<void>('TestDBConnection', () => wailsApp.TestDBConnection(id)),
  listDBTables: (id: string) => invoke<string[]>('ListDBTables', () => wailsApp.ListDBTables(id), () => []),
  describeDBTable: (id: string, table: string) => invoke<ColumnInfo[]>('DescribeDBTable', () => wailsApp.DescribeDBTable(id, table), () => []),
  previewDBTable: (connId: string, table: string, limit: number, offset: number) =>
    invoke<QueryResult>('PreviewDBTable', () => wailsApp.PreviewDBTable(connId, table, limit, offset)),
  runDBQuery: (queryId: string, connId: string, sql: string, limit: number, offset: number) =>
    invoke<QueryResult>('RunDBQuery', () => wailsApp.RunDBQuery(queryId, connId, sql, limit, offset)),
  cancelDBQuery: (queryId: string) => invoke<void>('CancelDBQuery', () => wailsApp.CancelDBQuery(queryId), () => undefined),
  exportQuery: (res: QueryResult, format: 'csv' | 'json') => invoke<string>('ExportQuery', () => wailsApp.ExportQuery(res as wdb.QueryResult, format)),
  diffDBSchemas: (srcId: string, tgtId: string) => invoke<SchemaDiff>('DiffDBSchemas', () => wailsApp.DiffDBSchemas(srcId, tgtId)),
  snapshotDB: (connId: string) => invoke<BackupInfo>('SnapshotDB', () => wailsApp.SnapshotDB(connId)),
  restoreDB: (connId: string, path: string) => invoke<void>('RestoreDB', () => wailsApp.RestoreDB(connId, path)),
  listDBBackups: () => invoke<BackupInfo[]>('ListDBBackups', () => wailsApp.ListDBBackups(), () => []),
  registeredDBEngines: () => invoke<string[]>('RegisteredDBEngines', () => wailsApp.RegisteredDBEngines(), () => ['mysql', 'postgres', 'sqlite']),

  // Redis
  redisScan: (connId: string, pattern: string, cursor: number, count: number) =>
    invoke<RedisScanResult>('RedisScan', () => wailsApp.RedisScan(connId, pattern, cursor, count)),
  redisGetKey: (connId: string, key: string) => invoke<RedisKeyDetail>('RedisGetKey', () => wailsApp.RedisGetKey(connId, key)),
  redisExec: (connId: string, cmd: string) => invoke<string>('RedisExec', () => wailsApp.RedisExec(connId, cmd)),

  // Git Host PR/MR Reader
  listGitAccounts: () => invoke<GitAccount[]>('ListGitAccounts', () => wailsApp.ListGitAccounts(), () => []),
  saveGitAccount: (acct: GitAccount, pat: string) => invoke<GitAccount>('SaveGitAccount', () => wailsApp.SaveGitAccount(acct as wstore.GitAccount, pat)),
  deleteGitAccount: (id: string) => invoke<void>('DeleteGitAccount', () => wailsApp.DeleteGitAccount(id)),
  listPullRequests: (scope: string) => invoke<PullRequest[]>('ListPullRequests', () => wailsApp.ListPullRequests(scope), () => []),
  getPullRequestDiff: (accountId: string, repo: string, num: number) =>
    invoke<DiffFile[]>('GetPullRequestDiff', () => wailsApp.GetPullRequestDiff(accountId, repo, num)),
  checkoutBranch: (dir: string, branch: string) => invoke<string>('CheckoutBranch', () => wailsApp.CheckoutBranch(dir, branch)),

  // PHP switcher & php.ini
  listPHPVersions: () => invoke<PHPVersion[]>('ListPHPVersions', () => wailsApp.ListPHPVersions(), () => []),
  readPHPIni: (iniPath: string) => invoke<PHPIniSettings>('ReadPHPIni', () => wailsApp.ReadPHPIni(iniPath)),
  writePHPIni: (iniPath: string, patch: PHPIniPatch) => invoke<string>('WritePHPIni', () => wailsApp.WritePHPIni(iniPath, patch as wphp.PHPIniPatch)),
  setActivePHP: (version: string) => invoke<ServiceStatus[]>('SetActivePHP', () => wailsApp.SetActivePHP(version)),
  renderSiteNginxVhost: (domain: string) => invoke<string>('RenderSiteNginxVhost', () => wailsApp.RenderSiteNginxVhost(domain), () => ''),

  // Port-conflict inspector & killer
  inspectServicePorts: () => invoke<Record<number, PortOwner>>('InspectServicePorts', () => wailsApp.InspectServicePorts(), () => ({})),
  killPortProcess: (pid: number) => invoke<void>('KillPortProcess', () => wailsApp.KillPortProcess(pid)),
  killPortOwner: (port: number, expectedPid: number, expectedName: string) =>
    invoke<void>('KillPortOwner', () => wailsApp.KillPortOwner(port, expectedPid, expectedName)),
  assignFreeServicePort: (id: string, preferred: number) => invoke<number>('AssignFreeServicePort', () => wailsApp.AssignFreeServicePort(id, preferred)),

  // Configurable editors & stack shell
  listEditors: () => invoke<EditorInfo[]>('ListEditors', () => wailsApp.ListEditors(), () => []),
  openInEditor: (folderPath: string, editorId = '') => invoke<void>('OpenInEditor', () => wailsApp.OpenInEditor(folderPath, editorId)),
  openStackShell: (folderPath: string) => invoke<void>('OpenStackShell', () => wailsApp.OpenStackShell(folderPath)),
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
    return invoke<void>('OpenURL', () => wailsApp.OpenURL(safeUrl), () => {
      window.open(safeUrl, '_blank', 'noopener,noreferrer');
    });
  },

  // Quick App scaffolder & SQL dump import
  quickCreateApp: (req: QuickAppRequest) => invoke<QuickAppResult>('QuickCreateApp', () => wailsApp.QuickCreateApp(req as wscaffold.Request)),
  importSQLDump: (connId: string, filePath: string) => invoke<ImportResult>('ImportSQLDump', () => wailsApp.ImportSQLDump(connId, filePath)),
  importSQLText: (connId: string, fileName: string, sqlText: string) =>
    invoke<ImportResult>('ImportSQLText', () => wailsApp.ImportSQLText(connId, fileName, sqlText)),

  // Apache preset & Laragon/XAMPP importer
  scanExternalStacks: (extraDir = '') => invoke<DetectedStack[]>('ScanExternalStacks', () => wailsApp.ScanExternalStacks(extraDir), () => []),
  applyStackImport: (stack: DetectedStack, addWWW: boolean, installApache: boolean, apachePort: number) =>
    invoke<Config>('ApplyStackImport', () => wailsApp.ApplyStackImport(stack as wimporter.DetectedStack, addWWW, installApache, apachePort)),
  installApachePreset: (port = 8080) => invoke<ServiceStatus[]>('InstallApachePreset', () => wailsApp.InstallApachePreset(port)),

  // Streaming PTYs (local ConPTY + SSH PTY)
  startLocalPTY: (sessionId: string, workDir: string, cols: number, rows: number) =>
    invoke<void>('StartLocalPTY', () => wailsApp.StartLocalPTY(sessionId, workDir, cols, rows)),
  writeLocalPTY: (sessionId: string, data: string) => invoke<void>('WriteLocalPTY', () => wailsApp.WriteLocalPTY(sessionId, data)),
  resizeLocalPTY: (sessionId: string, cols: number, rows: number) =>
    invoke<void>('ResizeLocalPTY', () => wailsApp.ResizeLocalPTY(sessionId, cols, rows)),
  closeLocalPTY: (sessionId: string) => invoke<void>('CloseLocalPTY', () => wailsApp.CloseLocalPTY(sessionId), () => undefined),
  startSSHPTY: (sessionId: string, hostId: string, cols: number, rows: number) =>
    invoke<void>('StartSSHPTY', () => wailsApp.StartSSHPTY(sessionId, hostId, cols, rows)),
  writeSSHPTY: (sessionId: string, data: string) => invoke<void>('WriteSSHPTY', () => wailsApp.WriteSSHPTY(sessionId, data)),
  resizeSSHPTY: (sessionId: string, cols: number, rows: number) =>
    invoke<void>('ResizeSSHPTY', () => wailsApp.ResizeSSHPTY(sessionId, cols, rows)),
  closeSSHPTY: (sessionId: string) => invoke<void>('CloseSSHPTY', () => wailsApp.CloseSSHPTY(sessionId), () => undefined),

  // Runtime installer
  officialDownloadPages: () => invoke<Record<string, string>>('OfficialDownloadPages', () => wailsApp.OfficialDownloadPages(), () => ({})),
  resolveLatestRuntime: (serviceId: string) => invoke<ReleaseAsset>('ResolveLatestRuntime', () => wailsApp.ResolveLatestRuntime(serviceId)),
  installServiceRuntime: (serviceId: string, url: string, expectedSha256: string) =>
    invoke<ServiceStatus[]>('InstallServiceRuntime', () => wailsApp.InstallServiceRuntime(serviceId, url, expectedSha256)),

  // Full MySQL / PG backups
  dumpDatabaseNow: (connId: string) => invoke<BackupInfo>('DumpDatabaseNow', () => wailsApp.DumpDatabaseNow(connId)),

  // Embedded Mailpit viewer
  mailpitListMessages: () => invoke<MailpitMessageSummary[]>('MailpitListMessages', () => wailsApp.MailpitListMessages(), () => []),
  mailpitGetMessage: (id: string) => invoke<MailpitMessageDetail>('MailpitGetMessage', () => wailsApp.MailpitGetMessage(id)),
  mailpitDeleteAll: () => invoke<void>('MailpitDeleteAll', () => wailsApp.MailpitDeleteAll()),

  // dev0 doctor & stack profiles
  runDoctor: () => invoke<DoctorReport>('RunDoctor', () => wailsApp.RunDoctor(), () => ({ checks: [], logsBytes: 0, backupsBytes: 0 })),
  saveStackProfile: (profile: StackProfile) =>
    invoke<Config>('SaveStackProfile', () => wailsApp.SaveStackProfile(profile as wconfig.StackProfile)),
  deleteStackProfile: (name: string) => invoke<Config>('DeleteStackProfile', () => wailsApp.DeleteStackProfile(name)),
  applyStackProfile: (name: string) => invoke<Config>('ApplyStackProfile', () => wailsApp.ApplyStackProfile(name)),

  // Vhost write + reload
  syncVhostsNow: (reload = true) => invoke<VhostSyncResult>('SyncVhostsNow', () => wailsApp.SyncVhostsNow(reload)),

  // Local Git actions & worktrees
  gitDiff: (dir: string) => invoke<string>('GitDiff', () => wailsApp.GitDiff(dir), () => ''),
  gitBranches: (dir: string) => invoke<string[]>('GitBranches', () => wailsApp.GitBranches(dir), () => []),
  gitCheckout: (dir: string, branch: string) => invoke<string>('GitCheckout', () => wailsApp.GitCheckout(dir, branch)),
  gitPull: (dir: string) => invoke<string>('GitPull', () => wailsApp.GitPull(dir)),
  gitStash: (dir: string, action: 'push' | 'pop') => invoke<string>('GitStash', () => wailsApp.GitStash(dir, action)),
  gitCreateWorktree: (repoDir: string, branch: string) => invoke<string>('GitCreateWorktree', () => wailsApp.GitCreateWorktree(repoDir, branch)),

  // DB ER diagram & row CRUD
  getDBERDiagram: (connId: string) => invoke<ERDiagram>('GetDBERDiagram', () => wailsApp.GetDBERDiagram(connId)),
  updateDBRow: (connId: string, table: string, pkCol: string, pkVal: unknown, targetCol: string, newVal: unknown) =>
    invoke<void>('UpdateDBRow', () => wailsApp.UpdateDBRow(connId, table, pkCol, pkVal, targetCol, newVal)),
  deleteDBRow: (connId: string, table: string, pkCol: string, pkVal: unknown) =>
    invoke<void>('DeleteDBRow', () => wailsApp.DeleteDBRow(connId, table, pkCol, pkVal)),
  insertDBRow: (connId: string, table: string, values: Record<string, unknown>) =>
    invoke<void>('InsertDBRow', () => wailsApp.InsertDBRow(connId, table, values)),

  // HTTP client & local webhook catcher
  sendHTTPRequest: (req: HTTPRequestSpec) => invoke<HTTPResponseSpec>('SendHTTPRequest', () => wailsApp.SendHTTPRequest(req as whttp.Request)),
  startWebhookCatcher: (port = 4040) => invoke<void>('StartWebhookCatcher', () => wailsApp.StartWebhookCatcher(port)),
  stopWebhookCatcher: () => invoke<void>('StopWebhookCatcher', () => wailsApp.StopWebhookCatcher(), () => undefined),
  webhookStatus: () => invoke<WebhookSnapshot>('WebhookStatus', () => wailsApp.WebhookStatus(), () => ({ running: false, port: 4040, events: [] })),
  webhookSummaries: () => invoke<WebhookSnapshot>('WebhookSummaries', () => wailsApp.WebhookSummaries(), () => ({ running: false, port: 4040, events: [] })),
  getWebhookEvent: (id: string) =>
    invoke<WebhookEvent>('GetWebhookEvent', () => wailsApp.GetWebhookEvent(id), () => {
      throw new Error('Not available in preview');
    }),
  clearWebhooks: () => invoke<void>('ClearWebhooks', () => wailsApp.ClearWebhooks(), () => undefined),
  replayWebhook: (eventId: string, targetUrl: string) => invoke<HTTPResponseSpec>('ReplayWebhook', () => wailsApp.ReplayWebhook(eventId, targetUrl)),

  // Encrypted profile export / import
  exportEncryptedProfile: (passphrase: string) => invoke<string>('ExportEncryptedProfile', () => wailsApp.ExportEncryptedProfile(passphrase)),
  importEncryptedProfile: (blob: string, passphrase: string) =>
    invoke<Config>('ImportEncryptedProfile', () => wailsApp.ImportEncryptedProfile(blob, passphrase)),
};
