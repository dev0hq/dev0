// Shared frontend types.
// Plain data models without union narrowing or Record<string, ...> overrides are re-exported
// directly as type-only bindings from Wails v3 generated models (zero runtime bundle cost).

export type {
  BundleExportResult,
  BundleImportResult,
  DBCatalogHit,
  GlobalSearchHit,
  HTTPRuleEvalResult,
  MCPToolSessionRule,
  OpenWindowInfo,
  PullRequestBatch,
  ShareTunnelRequest,
  StackTopology,
  StackTopologyV7,
  TopologyConflict,
  TopologyEdge,
  TopologyNode,
  TopologyNodeSparkline,
  TopologySparklineSample,
  UpdateStatus,
  WindowSyncBroadcastResult,
  WorkspaceOverlayInfo,
  WorkspaceOverlayResult,
} from '../../bindings/github.com/dev0hq/dev0/internal/app/models';

export type {
  ConnectionLockEntry,
  DetachedPaneState,
  WindowState,
  WindowStatePatch,
} from '../../bindings/github.com/dev0hq/dev0/internal/daemon/models';

export type {
  DaemonConfig,
  EditorConfig,
  Paths,
  ProxyConfig,
  RemotesConfig,
  StackProfile,
  WatcherSpec,
  WindowSyncConfig,
} from '../../bindings/github.com/dev0hq/dev0/internal/config/models';

export type {
  BackupInfo,
  ColumnDetail,
  ColumnInfo,
  ConnectionTestResult,
  DatabaseInfo,
  DataDiffOptions,
  DataDiffResult,
  DBObjectInfo,
  ERDiagram,
  ERTable,
  ExportResult,
  ForeignKeyEdge,
  ImportDataRequest,
  ImportDataResult,
  ImportPreview,
  ImportResult,
  IndexInfo,
  QueryResult,
  QueryResultSet,
  RowEdit,
  SchemaDiff,
  ServerKV,
  ServerProcess,
  ServerSummary,
  ServerUser,
  SQLExportOptions,
  TableDDL,
  TableDetails,
  TableFullSchema,
  TableSortSpec,
} from '../../bindings/github.com/dev0hq/dev0/internal/db/models';

export type {
  Check as DoctorCheck,
  Report as DoctorReport,
} from '../../bindings/github.com/dev0hq/dev0/internal/doctor/models';

export type { ReleaseAsset } from '../../bindings/github.com/dev0hq/dev0/internal/downloader/models';
export type { DetectedBinary } from '../../bindings/github.com/dev0hq/dev0/internal/runtimescan/models';
export type { EditorInfo } from '../../bindings/github.com/dev0hq/dev0/internal/editors/models';

export type {
  DiffFile,
  PullRequest,
  PullRequestThread,
  ReviewCapabilities,
  ReviewComment,
} from '../../bindings/github.com/dev0hq/dev0/internal/githost/models';

export type { Status as GitStatus, WorktreeInfo } from '../../bindings/github.com/dev0hq/dev0/internal/gitlocal/models';

export type {
  AssertionResult,
  AssertionRule,
  ExtractorRule,
  GraphQLRequest as GraphQLRequestSpec,
  GraphQLSchemaSummary,
  GraphQLTypeSummary,
  ImportedCollection,
  ResponseDiffResult,
  ResponseExtractorRule,
  ResponseSnapshot,
  WebhookForwardRule,
} from '../../bindings/github.com/dev0hq/dev0/internal/httpclient/models';

export type { DetectedStack } from '../../bindings/github.com/dev0hq/dev0/internal/importer/models';
export type { ErrorGroup } from '../../bindings/github.com/dev0hq/dev0/internal/logs/models';

export type {
  Attachment as MailpitAttachment,
  ExtractedAction as MailpitExtractedAction,
  MessageDetail as MailpitMessageDetail,
  MessagePage as MailpitMessagePage,
  MessageSummary as MailpitMessageSummary,
} from '../../bindings/github.com/dev0hq/dev0/internal/mailpit/models';

export type {
  ComposerStatus,
  NodeVersion,
  SiteNodeVersion,
} from '../../bindings/github.com/dev0hq/dev0/internal/nodemgr/models';

export type {
  PHPABI,
  PHPExtension,
  PHPExtensionDLL,
  PHPVersion,
} from '../../bindings/github.com/dev0hq/dev0/internal/phpmgr/models';

export type { PortOwner } from '../../bindings/github.com/dev0hq/dev0/internal/ports/models';
export type {
  MeiliIndex,
  MeiliSearchResult,
  S3Bucket,
  S3Object,
} from '../../bindings/github.com/dev0hq/dev0/internal/presetsinspect/models';
export type { ExecResult, ShellOption } from '../../bindings/github.com/dev0hq/dev0/internal/pty/models';

export type {
  KeyDetail as RedisKeyDetail,
  KeyInfo as RedisKeyInfo,
  KeyMemoryEntry as RedisKeyMemoryEntry,
  MemoryStats as RedisMemoryStats,
  PipelineCmdResult as RedisPipelineCmdResult,
  PrefixMemNode as RedisPrefixMemNode,
  ScanResult as RedisScanResult,
  SlowlogEntry as RedisSlowlogV2Entry,
  StreamEntry as RedisStreamEntry,
  StreamRangeResult as RedisStreamRangeResult,
} from '../../bindings/github.com/dev0hq/dev0/internal/redisx/models';

export type { Result as QuickAppResult } from '../../bindings/github.com/dev0hq/dev0/internal/scaffold/models';

export type {
  PHPPoolStatus,
  ScheduledJob,
  ScheduledJobRun,
  WatcherStatus,
} from '../../bindings/github.com/dev0hq/dev0/internal/services/models';

export type {
  ProviderStatus as ShareProviderStatus,
  TunnelInfo as ShareTunnelInfo,
} from '../../bindings/github.com/dev0hq/dev0/internal/share/models';

export type {
  CommandResult as SSHCommandResult,
  GeneratedKeyInfo,
  MultiHostResult,
  SFTPEntry,
  SFTPTextFile,
  SSHConfigHost,
  TunnelStatus as SSHTunnelStatus,
} from '../../bindings/github.com/dev0hq/dev0/internal/ssh/models';

export interface SFTPTransferProgress {
  transferId: string;
  hostId: string;
  direction: 'download' | 'upload' | string;
  remotePath: string;
  localPath: string;
  fileName: string;
  bytesDone: number;
  totalBytes: number;
  percent: number;
  bytesPerSecond: number;
  status: 'starting' | 'running' | 'completed' | 'cancelled' | 'error' | string;
  error?: string;
}

export type {
  DNSStatus,
  ProjectTask,
  VhostSyncResult,
} from '../../bindings/github.com/dev0hq/dev0/internal/vhosts/models';

import type * as wapp from '../../bindings/github.com/dev0hq/dev0/internal/app/models';
import type * as wdb from '../../bindings/github.com/dev0hq/dev0/internal/db/models';
import type * as whttp from '../../bindings/github.com/dev0hq/dev0/internal/httpclient/models';
import type * as wscaffold from '../../bindings/github.com/dev0hq/dev0/internal/scaffold/models';
import type * as wstore from '../../bindings/github.com/dev0hq/dev0/internal/store/models';
import type {
  DaemonConfig,
  EditorConfig,
  Paths,
  ProxyConfig,
  RemotesConfig,
  StackProfile,
  WatcherSpec,
  WindowSyncConfig,
} from '../../bindings/github.com/dev0hq/dev0/internal/config/models';
import type { DetectedBinary } from '../../bindings/github.com/dev0hq/dev0/internal/runtimescan/models';
import type { Status as GitStatus } from '../../bindings/github.com/dev0hq/dev0/internal/gitlocal/models';
import type { PHPExtension } from '../../bindings/github.com/dev0hq/dev0/internal/phpmgr/models';
import type { WatcherStatus } from '../../bindings/github.com/dev0hq/dev0/internal/services/models';
import type { TunnelInfo as ShareTunnelInfo } from '../../bindings/github.com/dev0hq/dev0/internal/share/models';
import type { ModuleManifest } from './moduleTypes';

export type { ModuleManifest };

type OptionalField<T, K extends keyof T> = Omit<T, K> & Partial<Pick<T, K>>;

export type SavedQuery = OptionalField<wapp.SavedQuery, 'updatedAt'>;
export type HTTPCollection = OptionalField<wapp.HTTPCollection, 'createdAt'>;
export type LogFilterPreset = OptionalField<wapp.LogFilterPreset, 'createdAt'>;
export type LogQueryResult = Omit<wapp.LogQueryResult, 'entries'> & { entries: LogEntry[] };
export type SavedTunnel = OptionalField<wapp.SavedTunnel, 'createdAt'>;
export type RegisteredSite = OptionalField<wstore.RegisteredSite, 'createdAt'>;
export type Snippet = OptionalField<wstore.Snippet, 'createdAt'>;
export type QuickAppRequest = OptionalField<wscaffold.Request, 'wwwRoot' | 'tld'>;
export type PlanNode = Omit<wdb.PlanNode, 'cost' | 'rows'> & { cost?: number; rows?: number };
export type QueryPlan = Omit<wdb.QueryPlan, 'nodes'> & { nodes: PlanNode[] };
export type HTTPSavedRequest = Omit<wapp.HTTPSavedRequest, 'request' | 'updatedAt'> & {
  request: HTTPRequestSpec;
  updatedAt?: string;
};
export type HTTPHistoryItem = Omit<wapp.HTTPHistoryItem, 'request'> & { request: HTTPRequestSpec };
export type HTTPEnvironment = Omit<wapp.HTTPEnvironment, 'variables' | 'updatedAt'> & {
  variables: Record<string, string>;
  updatedAt?: string;
};
export type WebhookEvent = Omit<whttp.WebhookEvent, 'headers'> & { headers: Record<string, string> };
export type WebhookSnapshot = Omit<wapp.WebhookSnapshot, 'events'> & { events: WebhookEvent[] };
export type WebhookMock = Omit<whttp.WebhookMock, 'headers'> & { headers?: Record<string, string> };

export type ThemeMode = 'system' | 'dark' | 'light';
export type Density = 'compact' | 'comfortable';

// Interfaces with strict Record<string, ...> maps, narrowed unions, or frontend-only event payloads:

export interface PHPIniSettings {
  iniPath: string;
  extensions: PHPExtension[];
  directives: Record<string, string>;
}

export interface PHPIniPatch {
  extensions: Record<string, boolean>;
  directives: Record<string, string>;
}

export interface MCPConfig {
  enabled: boolean;
  mode?: 'read-only' | 'interactive-write' | string;
  port?: number;
}

export interface LogQueryV2Options {
  query?: string;
  source?: string;
  level?: string;
  minLevel?: string;
  since?: string;
  limit?: number;
}
export interface Config {
  schemaVersion?: number;
  theme: ThemeMode;
  accentOverride?: string;
  density: Density;
  fontSize: number;
  wwwRoots: string[];
  tld: string;
  bindAddress: string;
  runtimeDir: string;
  backupDir: string;
  backupRetention: number;
  backupSchedule?: 'off' | 'hourly' | 'daily' | string;
  logRotateMaxMb?: number;
  logRotateKeep?: number;
  activePhp?: string;
  defaultEditor?: string;
  customEditors?: EditorConfig[];
  profiles?: StackProfile[];
  launchAtStartup: boolean;
  startMinimized: boolean;
  autoStartServices: boolean;
  autoStartTray: boolean;
  minimizeToTray: boolean;
  notificationsEnabled?: boolean;
  autoCheckUpdates?: boolean;
  updateChannel?: 'stable' | 'prerelease' | string;
  mcp?: MCPConfig;
  translucentBackdrop?: boolean;
  globalHotkey?: string;
  safeModeDefault: boolean;
  enabledModules: string[];
  disabledModules?: string[];
  keybindings: Record<string, string>;
  hooks: Record<string, string>;
  servicePorts?: Record<string, number>;
  serviceBinaries?: Record<string, string>;
  siteNodeVersions?: Record<string, string>;
  dnsEnabled?: boolean;
  dnsPort?: number;
  daemon?: DaemonConfig;
  remotes?: RemotesConfig;
  proxy?: ProxyConfig;
  windowSync?: WindowSyncConfig;
  activeOverlay?: string;
}

export interface DroppedFileInfo {
  path: string;
  name: string;
  kind: 'sql' | 'dir' | 'key' | 'file' | string;
}

export interface ServiceReadiness {
  probe?: string;
  intervalMs?: number;
  timeoutSec?: number;
  initialDelayMs?: number;
}
export interface ServiceManifest {
  id: string;
  name: string;
  category: string;
  binaryNames: string[];
  detectGlobs?: string[];
  defaultPorts: number[];
  argsTemplate?: string[];
  env?: Record<string, string>;
  logPaths?: string[];
  healthProbe?: string;
  downloadUrl?: string;
  downloadSha256?: string;
  version?: string;
  enabled: boolean;
  builtIn: boolean;
  dependsOn?: string[];
  restartPolicy?: string;
  autoStart?: boolean | null;
  stopBinary?: string;
  stopArgs?: string[];
  stopTimeoutSec?: number;
  readiness?: ServiceReadiness;
  gracefulStopSignal?: string;
  envFromVault?: string[];
  memoryLimitMb?: number;
  cpuLimitPct?: number;
}

export interface ServiceStatus {
  id: string;
  name: string;
  category: string;
  version: string;
  source: string;
  binaryPath: string;
  ports: number[];
  activePort: number;
  status: 'running' | 'stopped' | 'conflict' | 'missing' | 'error';
  pid: number;
  startedAt?: string;
  lastError?: string;
  builtIn: boolean;
  enabled: boolean;
  healthProbe?: string;
  healthy?: boolean;
  probeLatencyMs?: number;
  dependsOn?: string[];
  restartPolicy?: string;
  autoStart?: boolean;
  downloadUrl?: string;
  memoryMb?: number;
  cpuPercent?: number;
  processCount?: number;
  memoryHistory?: number[];
  candidates: DetectedBinary[];
}

export interface ProjectManifest {
  name?: string;
  domain?: string;
  runtime?: string;
  phpVersion?: string;
  editor?: string;
  proxyPort?: number;
  docRoot?: string;
  services?: string[];
  watchers?: WatcherSpec[];
  logFiles?: string[];
  env?: Record<string, string>;
}

export interface Site {
  id: string;
  name: string;
  domain: string;
  aliases?: string[];
  path: string;
  docRoot: string;
  runtime: string;
  proxyPort: number;
  tlsEnabled: boolean;
  hasEnv: boolean;
  manual?: boolean;
  git: GitStatus;
  manifest?: ProjectManifest | null;
}

export interface LogEntry {
  id: number;
  ts: string;
  tsUnixMilli?: number;
  source: string;
  level: string;
  message: string;
  raw: string;
  details?: string;
  fields?: Record<string, string>;
  fingerprint?: string;
}

export interface SSHHost {
  id: string;
  label: string;
  host: string;
  port: number;
  username: string;
  authType: string;
  keyPath: string;
  secretRef: string;
  jumpHostId: string;
  env: 'local' | 'staging' | 'production' | string;
  folder: string;
  forwardAgent?: boolean;
  createdAt?: string;
}

export interface DBConnection {
  id: string;
  label: string;
  engine: 'mysql' | 'mariadb' | 'postgres' | 'mssql' | 'sqlite' | 'redis' | string;
  host: string;
  port: number;
  username: string;
  databaseName: string;
  filePath: string;
  secretRef: string;
  sshHostId: string;
  env: string;
  folder?: string;
  readOnly: boolean;
  tlsMode?: string;
  mode?: string;
  masterName?: string;
  sentinelAddrs?: string[];
  clusterAddrs?: string[];
  createdAt?: string;
}

export interface ExportProgress {
  rows: number;
  bytes: number;
  format: string;
  outPath: string;
  done?: boolean;
}

export interface QueryBookmark {
  id: string;
  connectionId: string;
  name: string;
  statement: string;
  createdAt?: string;
}

export interface RedisSlowLogEntry {
  id: number;
  time: string;
  durationUs: number;
  args: string[];
}

export interface RedisPubSubMessage {
  kind: 'message' | 'pmessage' | string;
  channel: string;
  pattern?: string;
  payload: string;
  timestamp: string;
}

export interface GitAccount {
  id: string;
  provider: 'github' | 'gitlab' | 'bitbucket' | 'gitea' | 'forgejo' | 'azuredevops' | string;
  label: string;
  baseUrl: string;
  secretRef?: string;
  enabled: boolean;
  createdAt?: string;
}

export interface HTTPRequestSpec {
  method: string;
  url: string;
  headers: Record<string, string>;
  body: string;
  timeoutSec?: number;
  authType?: 'none' | 'bearer' | 'basic' | 'api-key' | string;
  authUser?: string;
  authToken?: string;
  authHeader?: string;
  multipart?: Record<string, string>;
}

export interface HTTPResponseSpec {
  status: number;
  statusText: string;
  durationMs: number;
  headers: Record<string, string>;
  body: string;
}

export interface StreamFrame {
  kind: 'open' | 'message' | 'sent' | 'event' | 'error' | 'closed' | string;
  event?: string;
  id?: string;
  data?: string;
  timestamp: string;
}

export interface BootstrapPayload {
  version: string;
  platform: string;
  goVersion: string;
  paths: Paths;
  config: Config;
  modules?: ModuleManifest[];
  moduleData?: Record<string, unknown>;
  services: ServiceStatus[];
  sites: Site[];
  watchers: WatcherStatus[];
  shareTunnels: ShareTunnelInfo[];
  mailpitUnread: number;
  lastView: string;
  logs: LogEntry[];
}
