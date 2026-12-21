export type ThemeMode = 'system' | 'dark' | 'light';
export type Density = 'compact' | 'comfortable';

export interface EditorConfig {
  id: string;
  name: string;
  path: string;
  args?: string[];
}

export interface EditorInfo {
  id: string;
  name: string;
  path: string;
  args: string[];
  source: 'detected' | 'custom' | string;
  found: boolean;
}

export interface PHPVersion {
  version: string;
  dir: string;
  phpExe: string;
  cgiExe: string;
  iniPath: string;
  source: string;
  port: number;
}

export interface PHPExtension {
  name: string;
  enabled: boolean;
  lineKind: string;
  present: boolean;
}

export interface PHPIniSettings {
  iniPath: string;
  extensions: PHPExtension[];
  directives: Record<string, string>;
}

export interface PHPABI {
  version: string;
  majorMinor: string;
  threadSafety: string;
  architecture: string;
  compiler: string;
  extDir: string;
}

export interface PHPExtensionDLL {
  name: string;
  fileName: string;
  path: string;
  size: number;
  enabled: boolean;
  lineKind: string;
}

export interface NodeVersion {
  version: string;
  dir: string;
  nodeExe: string;
  npmExe?: string;
  source: string;
  active: boolean;
}

export interface SiteNodeVersion {
  version: string;
  source: string;
}

export interface ComposerStatus {
  installed: boolean;
  path?: string;
  pharPath?: string;
  version?: string;
  source?: string;
  shaVerified?: boolean;
  sha256?: string;
}

export interface PHPIniPatch {
  extensions: Record<string, boolean>;
  directives: Record<string, string>;
}

export interface PortOwner {
  port: number;
  pid: number;
  processName: string;
  isSelf: boolean;
}

export interface QuickAppRequest {
  name: string;
  template: string;
  wwwRoot?: string;
  tld?: string;
  phpVersion?: string;
  editor?: string;
  createDb?: boolean;
  dbName?: string;
  enableTls?: boolean;
  dbEngine?: string;
}

export interface QuickAppResult {
  name: string;
  dir: string;
  domain: string;
  dbName?: string;
  notes?: string;
}

export interface ImportResult {
  filePath: string;
  statements: number;
  durationMs: number;
}

export interface DetectedStack {
  kind: string;
  rootDir: string;
  wwwRoots: string[];
  services: Record<string, string>;
  phpVersions: string[];
  siteCount: number;
}

export interface StackProfile {
  name: string;
  activePhp?: string;
  defaultEditor?: string;
  webServer?: string;
  nodeVersion?: string;
  servicePorts?: Record<string, number>;
  enabledServices?: string[];
}

export interface ReleaseAsset {
  serviceId: string;
  version: string;
  url: string;
  sha256: string;
  pageUrl: string;
}

export interface MailpitAttachment {
  partId: string;
  fileName: string;
  contentType: string;
  size: number;
}

export interface MailpitMessageSummary {
  id: string;
  from: string;
  to: string;
  cc?: string;
  bcc?: string;
  replyTo?: string;
  subject: string;
  snippet: string;
  tags?: string[];
  attachments?: number;
  read: boolean;
  created: string;
  size: number;
}

export interface MailpitMessagePage {
  total: number;
  unread: number;
  start: number;
  messages: MailpitMessageSummary[];
}

export interface MailpitMessageDetail {
  id: string;
  from: string;
  to: string;
  cc?: string;
  bcc?: string;
  replyTo?: string;
  subject: string;
  created: string;
  tags?: string[];
  attachments?: MailpitAttachment[];
  text: string;
  html: string;
}

export interface DoctorCheck {
  id: string;
  title: string;
  status: 'ok' | 'warn' | 'err' | string;
  summary: string;
  detail?: string;
  actionView?: string;
  actionSection?: string;
  actionLabel?: string;
}

export interface DoctorReport {
  checks: DoctorCheck[];
  logsBytes: number;
  backupsBytes: number;
  runtimesBytes?: number;
  certExpiry?: string;
  certThumbprint?: string;
}

export interface DaemonConfig {
  enabled: boolean;
  autoStart: boolean;
  idleTimeoutSec: number;
}

export interface RemotesConfig {
  defaultTimeoutSec: number;
  allowAutoTunnel: boolean;
}

export interface ProxyConfig {
  engine: 'nginx' | 'caddy' | 'apache' | 'native' | string;
  httpPort: number;
  httpsPort: number;
  trafficCapture: boolean;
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
  mcpEnabled?: boolean;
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
  webServer?: 'nginx' | 'caddy' | 'apache' | 'native' | string;
  dnsEnabled?: boolean;
  dnsPort?: number;
  daemon?: DaemonConfig;
  remotes?: RemotesConfig;
  proxy?: ProxyConfig;
}

export interface UpdateStatus {
  state: string;
  currentVersion: string;
  latestVersion?: string;
  notes?: string;
  available: boolean;
  signed: boolean;
  error?: string;
}

export interface DroppedFileInfo {
  path: string;
  name: string;
  kind: 'sql' | 'dir' | 'key' | 'file' | string;
}

export interface Paths {
  baseDir: string;
  configFile: string;
  database: string;
  servicesDir: string;
  logsDir: string;
  runtimesDir: string;
  backupsDir: string;
  certsDir: string;
}

export interface DetectedBinary {
  serviceId: string;
  source: string;
  path: string;
  version: string;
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

export interface PHPPoolStatus {
  version: string;
  port: number;
  binaryPath: string;
  status: 'running' | 'stopped' | 'conflict' | 'missing' | 'error' | string;
  pid: number;
  memoryMb?: number;
  cpuPercent?: number;
  processCount?: number;
  lastError?: string;
  siteCount: number;
}

export interface WatcherSpec {
  name: string;
  command: string;
  workDir?: string;
  autoStart?: boolean;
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

export interface GitStatus {
  isRepo: boolean;
  branch: string;
  dirty: number;
  ahead: number;
  behind: number;
  remote: string;
  summary: string;
}

export interface RegisteredSite {
  id: string;
  domain: string;
  path: string;
  runtime: string;
  proxyPort: number;
  tlsEnabled: boolean;
  createdAt?: string;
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

export interface WatcherStatus {
  id: string;
  site: string;
  name: string;
  command: string;
  workDir: string;
  status: string;
  pid: number;
  memoryMb?: number;
  cpuPercent?: number;
  processCount?: number;
  memoryHistory?: number[];
  lastError?: string;
}

export interface WorktreeInfo {
  path: string;
  head: string;
  branch: string;
  isMain: boolean;
  detached: boolean;
  bare: boolean;
  locked: boolean;
  prunable: boolean;
}

export interface ShareTunnelRequest {
  site: string;
  provider: string;
  localUrl: string;
  subdomain?: string;
  domain?: string;
}

export interface DNSStatus {
  running: boolean;
  listenAddr: string;
  port: number;
  tld: string;
  queries: number;
}

export interface ShareTunnelInfo {
  site: string;
  provider: string;
  localUrl: string;
  publicUrl: string;
  pid: number;
  startedAt: string;
  status: string;
  lastError?: string;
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

export interface LogFilterPreset {
  id: string;
  name: string;
  source: string;
  level: string;
  minLevel: string;
  search: string;
  createdAt?: string;
}

export interface ErrorGroup {
  fingerprint: string;
  level: string;
  source: string;
  sampleMessage: string;
  details?: string;
  count: number;
  firstTs: string;
  lastTs: string;
}

export interface MailpitExtractedAction {
  kind: 'otp' | 'link' | string;
  label: string;
  value: string;
}

export interface ImportPreview {
  format: string;
  columns: string[];
  sampleRows: string[][];
  totalEstimate: number;
}

export interface ImportDataRequest {
  connectionId: string;
  database?: string;
  table: string;
  filePath: string;
  format: 'csv' | 'json' | string;
  columnMap?: Record<string, string>;
  hasHeader: boolean;
  confirmProd: boolean;
}

export interface ImportDataResult {
  rowsInserted: number;
  durationMs: number;
}

export interface LogQueryResult {
  entries: LogEntry[];
  error?: string;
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

export interface SSHCommandResult {
  hostId: string;
  command: string;
  output: string;
  exitCode: number;
  durationMs: number;
}

export interface SSHTunnelStatus {
  id: string;
  hostId: string;
  kind?: 'local' | 'remote' | 'socks' | string;
  localAddr: string;
  remoteAddr: string;
  active: boolean;
  startedAt: string;
}

export interface SavedTunnel {
  id: string;
  label: string;
  hostId: string;
  kind: 'local' | 'remote' | 'socks' | string;
  localPort: number;
  remotePort: number;
  remoteAddr: string;
  localAddr: string;
  createdAt?: string;
}

export interface SSHConfigHost {
  alias: string;
  hostName: string;
  user?: string;
  port: number;
  identityFile?: string;
  proxyJump?: string;
}

export interface SFTPEntry {
  name: string;
  path: string;
  isDir: boolean;
  size: number;
  mode: string;
  modTime: string;
}

export interface Snippet {
  id: string;
  name: string;
  command: string;
  category: string;
  envGuard: string;
  createdAt?: string;
}

export interface DBConnection {
  id: string;
  label: string;
  engine: 'mysql' | 'postgres' | 'sqlite' | 'redis' | string;
  host: string;
  port: number;
  username: string;
  databaseName: string;
  filePath: string;
  secretRef: string;
  sshHostId: string;
  env: string;
  readOnly: boolean;
  tlsMode?: string;
  mode?: string;
  masterName?: string;
  sentinelAddrs?: string[];
  clusterAddrs?: string[];
  createdAt?: string;
}

export interface ColumnInfo {
  name: string;
  type: string;
  nullable: boolean;
  primaryKey: boolean;
  default?: string;
}

export interface QueryResultSet {
  columns: string[];
  rows: unknown[][];
  rowCount: number;
  truncated?: boolean;
  warning?: string;
}

export interface QueryResult {
  columns: string[];
  rows: unknown[][];
  rowCount: number;
  affectedRows: number;
  durationMs: number;
  executedSql: string;
  truncated?: boolean;
  warning?: string;
  resultSets?: QueryResultSet[];
}

export interface PlanNode {
  id: string;
  parentId?: string;
  op: string;
  relation?: string;
  detail?: string;
  cost?: number;
  rows?: number;
  extra?: Record<string, unknown>;
}

export interface QueryPlan {
  engine: string;
  format: string;
  statement: string;
  rawJson?: string;
  columns?: string[];
  rawRows?: unknown[][];
  nodes: PlanNode[];
  durationMs: number;
}

export interface ExportProgress {
  rows: number;
  bytes: number;
  format: string;
  outPath: string;
  done?: boolean;
}

export interface ExportResult {
  outPath: string;
  format: string;
  rows: number;
  bytes: number;
  durationMs: number;
}

export interface QueryBookmark {
  id: string;
  connectionId: string;
  name: string;
  statement: string;
  createdAt?: string;
}

export interface SavedQuery {
  id: string;
  folder: string;
  title: string;
  connId: string;
  sqlText: string;
  updatedAt?: string;
}

export interface IndexInfo {
  name: string;
  columns?: string[];
  unique: boolean;
  primary?: boolean;
  ddl?: string;
}

export interface TableDDL {
  engine: string;
  table: string;
  createSql: string;
  indexes: IndexInfo[];
}

export interface RowEdit {
  op: 'update' | 'delete' | 'insert' | string;
  key?: Record<string, unknown>;
  targetCol?: string;
  newVal?: unknown;
  values?: Record<string, unknown>;
}

export interface TableDetails {
  table: string;
  ddl: string;
  indexes: string[];
  triggers: string[];
  rowCount: number;
}

export interface SchemaDiff {
  missingInTarget: string[];
  missingInSource: string[];
  columnDiffs: string[];
  patchPreview: string;
}

export interface BackupInfo {
  name: string;
  path: string;
  size: number;
  createdAt: string;
}

export interface RedisKeyInfo {
  key: string;
  type: string;
  ttlMs: number;
}

export interface RedisScanResult {
  keys: RedisKeyInfo[];
  cursor: number;
}

export interface RedisKeyDetail {
  key: string;
  type: string;
  ttlMs: number;
  value: string;
}

export interface RedisSlowLogEntry {
  id: number;
  time: string;
  durationUs: number;
  args: string[];
}

export interface RedisSlowlogV2Entry {
  id: number;
  timestamp: string;
  durationUs: number;
  args: string[];
}

export interface RedisKeyMemoryEntry {
  key: string;
  type: string;
  bytes: number;
}

export interface RedisMemoryStats {
  sampledKeys: number;
  totalBytes: number;
  topKeys: RedisKeyMemoryEntry[];
}

export interface RedisStreamEntry {
  id: string;
  values: Record<string, string>;
}

export interface RedisStreamRangeResult {
  key: string;
  length: number;
  entries: RedisStreamEntry[];
}

export interface RedisPubSubMessage {
  kind: 'message' | 'pmessage' | string;
  channel: string;
  pattern?: string;
  payload: string;
  timestamp: string;
}

export interface ReviewCapabilities {
  canApprove: boolean;
  canRequestChanges: boolean;
  canComment: boolean;
  canMerge: boolean;
  canViewCILogs: boolean;
  notes?: string;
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

export interface PullRequest {
  id: string;
  number: number;
  title: string;
  repo: string;
  author: string;
  state: string;
  draft: boolean;
  headBranch: string;
  baseBranch: string;
  ciStatus: string;
  webUrl: string;
  updatedAt: string;
  accountId: string;
  provider: string;
  scope: string;
}

export interface PullRequestBatch {
  items: PullRequest[];
  errors?: string[];
  page: number;
}

export interface DiffFile {
  path: string;
  patch: string;
}

export interface ReviewComment {
  id: string;
  author: string;
  body: string;
  createdAt: string;
  path?: string;
  line?: number;
  side?: 'RIGHT' | 'LEFT' | string;
  kind: 'comment' | 'inline' | 'review' | string;
  state?: string;
}

export interface PullRequestThread {
  title: string;
  description: string;
  author: string;
  state: string;
  createdAt: string;
  comments: ReviewComment[];
}

export interface ExecResult {
  command: string;
  workDir: string;
  output: string;
  exitCode: number;
  durationMs: number;
}

export interface ShellOption {
  id: string;
  label: string;
  path: string;
}

export interface VhostSyncResult {
  webServer?: string;
  nginxDir: string;
  caddyFile?: string;
  apacheFile: string;
  apacheError?: string;
  sitesCount: number;
  validated: boolean;
  reloaded: boolean;
  testOutput?: string;
}

export interface ForeignKeyEdge {
  fromTable: string;
  fromColumn: string;
  toTable: string;
  toColumn: string;
}

export interface ERTable {
  name: string;
  columns: ColumnInfo[];
}

export interface ERDiagram {
  tables: ERTable[];
  edges: ForeignKeyEdge[];
  mermaid: string;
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

export interface HTTPCollection {
  id: string;
  name: string;
  parentId: string;
  createdAt?: string;
}

export interface HTTPSavedRequest {
  id: string;
  collectionId: string;
  name: string;
  request: HTTPRequestSpec;
  updatedAt?: string;
}

export interface HTTPHistoryItem {
  id: number;
  request: HTTPRequestSpec;
  status: number;
  durationMs: number;
  executedAt: string;
}

export interface HTTPEnvironment {
  id: string;
  name: string;
  variables: Record<string, string>;
  updatedAt?: string;
}

export interface WebhookEvent {
  id: string;
  time: string;
  method: string;
  path: string;
  headers: Record<string, string>;
  body: string;
  hmacValid?: boolean | null;
}

export interface WebhookMock {
  status: number;
  headers?: Record<string, string>;
  body?: string;
  delayMs?: number;
  hmacHeader?: string;
  hmacSecret?: string;
}

export interface WebhookSnapshot {
  running: boolean;
  port: number;
  events: WebhookEvent[];
}

export interface StreamFrame {
  kind: 'open' | 'message' | 'sent' | 'event' | 'error' | 'closed' | string;
  event?: string;
  id?: string;
  data?: string;
  timestamp: string;
}

export interface GraphQLRequestSpec {
  url: string;
  query: string;
  variables?: string;
  operationName?: string;
  headers?: Record<string, string>;
  authType?: string;
  authUser?: string;
  authToken?: string;
  authHeader?: string;
  timeoutSec?: number;
}

export interface GraphQLTypeSummary {
  name: string;
  kind: string;
  fields?: string[];
}

export interface ExtractorRule {
  id: string;
  requestId: string;
  targetVar: string;
  source: 'json' | 'header' | string;
  expression: string;
  isSecret: boolean;
}

export interface AssertionRule {
  id: string;
  requestId: string;
  kind: 'status' | 'header' | 'jsonPath' | 'bodyContains' | string;
  target: string;
  operator: 'eq' | 'neq' | 'contains' | 'exists' | string;
  expected: string;
}

export interface AssertionResult {
  ruleId: string;
  passed: boolean;
  actual: string;
  message: string;
}

export interface HTTPRuleEvalResult {
  extracted: Record<string, string>;
  secretVarNames?: string[];
  assertions: AssertionResult[];
}

export interface WebhookForwardRule {
  id: string;
  name: string;
  pathPrefix: string;
  headerName?: string;
  headerValue?: string;
  targetUrl: string;
  enabled: boolean;
}

export interface SFTPTextFile {
  path: string;
  content: string;
  size: number;
  modTimeUnix: number;
}

export interface GeneratedKeyInfo {
  name: string;
  privatePath: string;
  publicPath: string;
  publicKey: string;
  fingerprint: string;
}

export interface MultiHostResult {
  hostId: string;
  label: string;
  output: string;
  exitCode: number;
  error?: string;
  durationMs: number;
}

export interface ProjectTask {
  id: string;
  source: 'npm' | 'composer' | 'make' | 'taskfile' | 'artisan' | string;
  name: string;
  command: string;
  description?: string;
}

export interface ScheduledJob {
  id: string;
  name: string;
  site?: string;
  command: string;
  workDir?: string;
  schedule: string;
  timeoutSec: number;
  enabled: boolean;
  lastRunAt?: string;
  lastStatus?: string;
  lastError?: string;
}

export interface ScheduledJobRun {
  id: string;
  jobId: string;
  startedAt: string;
  finishedAt: string;
  exitCode: number;
  status: string;
  output: string;
}

export interface S3Bucket {
  name: string;
  creationDate: string;
}

export interface S3Object {
  key: string;
  size: number;
  lastModified: string;
}

export interface MeiliIndex {
  uid: string;
  primaryKey?: string;
}

export interface MeiliSearchResult {
  hits: Record<string, unknown>[];
  estimatedTotalHits: number;
  processingTimeMs: number;
}

import type { ModuleManifest } from './moduleTypes';

export type { ModuleManifest };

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
