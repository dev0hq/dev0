import * as wailsServices from '../../../bindings/github.com/dev0hq/dev0/internal/app/servicesapi';
import { invoke } from '../../lib/invoke';

export interface MailpitHTMLAuditIssue {
  severity: 'err' | 'warn' | 'info' | string;
  rule: string;
  message: string;
  snippet?: string;
}

export interface MailpitHTMLAuditReport {
  linkCount: number;
  imageCount: number;
  passed: boolean;
  issues: MailpitHTMLAuditIssue[];
}

export interface SMTPFallbackStatus {
  running: boolean;
  addr: string;
  port: number;
  messageCount: number;
  unreadCount: number;
}

export interface MailpitMessageDiagnostics {
  messageId: string;
  mimeValid: boolean;
  contentType: string;
  hasMessageId: boolean;
  hasDate: boolean;
  spfStatus: string;
  dkimStatus: string;
  warnings?: string[];
}

export interface MailpitLoopbackLinkCheck {
  url: string;
  loopback: boolean;
  statusCode?: number;
  ok: boolean;
  error?: string;
}
import type {
  ComposerStatus,
  MailpitExtractedAction,
  MailpitMessageDetail,
  MailpitMessagePage,
  MailpitMessageSummary,
  MeiliIndex,
  MeiliSearchResult,
  NodeVersion,
  PHPABI,
  PHPExtensionDLL,
  PHPPoolStatus,
  S3Bucket,
  S3Object,
  ScheduledJob,
  ScheduledJobRun,
  ServiceManifest,
  ServiceStatus,
  SiteNodeVersion,
  StackTopology,
  StackTopologyV7,
  WatcherStatus,
} from '../../lib/types';

export const servicesApi = {
  listServices: () =>
    invoke<ServiceStatus[]>(
      'ServicesAPI',
      'ListServices',
      () => wailsServices.ListServices(),
      () => import('../../lib/fallbackBoot').then((m) => m.FALLBACK_BOOT.services),
    ),
  scanRuntimes: () =>
    invoke<ServiceStatus[]>(
      'ServicesAPI',
      'ScanRuntimes',
      () => wailsServices.ScanRuntimes(),
      () => import('../../lib/fallbackBoot').then((m) => m.FALLBACK_BOOT.services),
    ),
  reloadManifests: () =>
    invoke<ServiceStatus[]>(
      'ServicesAPI',
      'ReloadManifests',
      () => wailsServices.ReloadManifests(),
      () => import('../../lib/fallbackBoot').then((m) => m.FALLBACK_BOOT.services),
    ),
  startService: (id: string) =>
    invoke<ServiceStatus>('ServicesAPI', 'StartService', () => wailsServices.StartService(id)),
  stopService: (id: string) => invoke<void>('ServicesAPI', 'StopService', () => wailsServices.StopService(id)),
  restartService: (id: string) =>
    invoke<ServiceStatus>('ServicesAPI', 'RestartService', () => wailsServices.RestartService(id)),
  startAllServices: () =>
    invoke<ServiceStatus[]>('ServicesAPI', 'StartAllServices', () => wailsServices.StartAllServices()),
  stopAllServices: () =>
    invoke<ServiceStatus[]>('ServicesAPI', 'StopAllServices', () => wailsServices.StopAllServices()),
  setServicePort: (id: string, port: number) =>
    invoke<ServiceStatus[]>('ServicesAPI', 'SetServicePort', () => wailsServices.SetServicePort(id, port)),
  setServiceBinary: (id: string, bin: string) =>
    invoke<ServiceStatus[]>('ServicesAPI', 'SetServiceBinary', () => wailsServices.SetServiceBinary(id, bin)),
  startWatcher: (site: string, name: string, command: string, workDir: string) =>
    invoke<WatcherStatus>('ServicesAPI', 'StartWatcher', () =>
      wailsServices.StartWatcher(site, name, command, workDir),
    ),
  stopWatcher: (id: string) => invoke<void>('ServicesAPI', 'StopWatcher', () => wailsServices.StopWatcher(id)),
  listWatchers: () =>
    invoke<WatcherStatus[]>(
      'ServicesAPI',
      'ListWatchers',
      () => wailsServices.ListWatchers(),
      () => [],
    ),
  mailpitUnread: () =>
    invoke<number>(
      'ServicesAPI',
      'MailpitUnread',
      () => wailsServices.MailpitUnread(),
      () => 0,
    ),
  mailpitListMessages: () =>
    invoke<MailpitMessageSummary[]>(
      'ServicesAPI',
      'MailpitListMessages',
      () => wailsServices.MailpitListMessages(),
      () => [],
    ),
  mailpitGetMessage: (id: string) =>
    invoke<MailpitMessageDetail>('ServicesAPI', 'MailpitGetMessage', () => wailsServices.MailpitGetMessage(id)),
  mailpitDeleteMessage: (id: string) =>
    invoke<void>('ServicesAPI', 'MailpitDeleteMessage', () => wailsServices.MailpitDeleteMessage(id)),
  mailpitDeleteAll: () => invoke<void>('ServicesAPI', 'MailpitDeleteAll', () => wailsServices.MailpitDeleteAll()),
  mailpitSearchMessages: (query: string, start: number, limit: number) =>
    invoke<MailpitMessagePage>(
      'ServicesAPI',
      'MailpitSearchMessages',
      () => wailsServices.MailpitSearchMessages(query, start, limit),
      () => ({ total: 0, unread: 0, start, messages: [] }),
    ),
  mailpitGetRawMessage: (id: string) =>
    invoke<string>('ServicesAPI', 'MailpitGetRawMessage', () => wailsServices.MailpitGetRawMessage(id)),
  mailpitMarkRead: (id: string, read: boolean) =>
    invoke<void>('ServicesAPI', 'MailpitMarkRead', () => wailsServices.MailpitMarkRead(id, read)),
  mailpitMarkAllRead: () => invoke<void>('ServicesAPI', 'MailpitMarkAllRead', () => wailsServices.MailpitMarkAllRead()),
  listServicePresets: () =>
    invoke<ServiceManifest[]>(
      'ServicesAPI',
      'ListServicePresets',
      () => wailsServices.ListServicePresets(),
      () => [],
    ),
  installServicePreset: (id: string) =>
    invoke<ServiceManifest>('ServicesAPI', 'InstallServicePreset', () => wailsServices.InstallServicePreset(id)),
  listNodeVersions: () =>
    invoke<NodeVersion[]>(
      'ServicesAPI',
      'ListNodeVersions',
      () => wailsServices.ListNodeVersions(),
      () => [],
    ),
  getSiteNodeVersion: (sitePath: string) =>
    invoke<SiteNodeVersion>(
      'ServicesAPI',
      'GetSiteNodeVersion',
      () => wailsServices.GetSiteNodeVersion(sitePath),
      () => ({ version: '', source: '' }),
    ),
  setSiteNodeVersion: (siteKey: string, version: string) =>
    invoke<void>('ServicesAPI', 'SetSiteNodeVersion', () => wailsServices.SetSiteNodeVersion(siteKey, version)),
  getComposerStatus: () =>
    invoke<ComposerStatus>(
      'ServicesAPI',
      'GetComposerStatus',
      () => wailsServices.GetComposerStatus(),
      () => ({ installed: false }),
    ),
  installComposer: (expectedSHA256: string) =>
    invoke<ComposerStatus>('ServicesAPI', 'InstallComposer', () => wailsServices.InstallComposer(expectedSHA256)),
  inspectPHPABI: (phpExe: string) =>
    invoke<PHPABI>('ServicesAPI', 'InspectPHPABI', () => wailsServices.InspectPHPABI(phpExe)),
  listPHPExtensionDLLs: (phpDir: string) =>
    invoke<PHPExtensionDLL[]>(
      'ServicesAPI',
      'ListPHPExtensionDLLs',
      () => wailsServices.ListPHPExtensionDLLs(phpDir),
      () => [],
    ),
  installPHPExtensionDLL: (phpDir: string, sourcePath: string, enableInIni: boolean) =>
    invoke<PHPExtensionDLL>('ServicesAPI', 'InstallPHPExtensionDLL', () =>
      wailsServices.InstallPHPExtensionDLL(phpDir, sourcePath, enableInIni),
    ),
  listPHPPools: () =>
    invoke<PHPPoolStatus[]>(
      'ServicesAPI',
      'ListPHPPools',
      () => wailsServices.ListPHPPools(),
      () => [],
    ),
  startPHPPool: (version: string) =>
    invoke<PHPPoolStatus>('ServicesAPI', 'StartPHPPool', () => wailsServices.StartPHPPool(version)),
  startPHPPoolWithWorkers: (version: string, workers: number) =>
    invoke<PHPPoolStatus>('ServicesAPI', 'StartPHPPoolWithWorkers', () =>
      wailsServices.StartPHPPoolWithWorkers(version, workers),
    ),
  setPHPPoolWorkers: (version: string, workers: number) =>
    invoke<PHPPoolStatus[]>('ServicesAPI', 'SetPHPPoolWorkers', () =>
      wailsServices.SetPHPPoolWorkers(version, workers),
    ),
  stopPHPPool: (version: string) =>
    invoke<void>('ServicesAPI', 'StopPHPPool', () => wailsServices.StopPHPPool(version)),
  syncSitePHPPools: () =>
    invoke<PHPPoolStatus[]>('ServicesAPI', 'SyncSitePHPPools', () => wailsServices.SyncSitePHPPools()),
  mailpitGetHeaders: (id: string) =>
    invoke<Record<string, string[]>>('ServicesAPI', 'MailpitGetHeaders', () => wailsServices.MailpitGetHeaders(id)),
  mailpitExtractQuickActions: (id: string) =>
    invoke<MailpitExtractedAction[]>(
      'ServicesAPI',
      'MailpitExtractQuickActions',
      () => wailsServices.MailpitExtractQuickActions(id),
      () => [],
    ),
  mailpitSaveAttachment: (msgID: string, partID: string, fileName: string) =>
    invoke<string>('ServicesAPI', 'MailpitSaveAttachment', () =>
      wailsServices.MailpitSaveAttachment(msgID, partID, fileName),
    ),
  mailpitListTags: () =>
    invoke<string[]>(
      'ServicesAPI',
      'MailpitListTags',
      () => wailsServices.MailpitListTags(),
      () => [],
    ),
  mailpitSearchMessagesByTag: (query: string, tag: string, start: number, limit: number) =>
    invoke<MailpitMessagePage>(
      'ServicesAPI',
      'MailpitSearchMessagesByTag',
      () => wailsServices.MailpitSearchMessagesByTag(query, tag, start, limit),
      () => ({ total: 0, unread: 0, start, messages: [] }),
    ),
  mailpitDeleteBySearch: (query: string, confirmRemote = false) =>
    invoke<number>('ServicesAPI', 'MailpitDeleteBySearch', () =>
      wailsServices.MailpitDeleteBySearch(query, confirmRemote),
    ),
  mailpitIsLoopback: () =>
    invoke<boolean>(
      'ServicesAPI',
      'MailpitIsLoopback',
      () => wailsServices.MailpitIsLoopback(),
      () => true,
    ),
  mailpitWebURL: () =>
    invoke<string>(
      'ServicesAPI',
      'MailpitWebURL',
      () => wailsServices.MailpitWebURL(),
      () => '',
    ),
  mailpitAuditMessageHTML: (id: string) =>
    invoke<MailpitHTMLAuditReport>(
      'ServicesAPI',
      'MailpitAuditMessageHTML',
      () => wailsServices.MailpitAuditMessageHTML(id),
      () => ({ linkCount: 0, imageCount: 0, passed: true, issues: [] }),
    ),
  mailpitStartLiveRefresh: () =>
    invoke<void>(
      'ServicesAPI',
      'MailpitStartLiveRefresh',
      () => wailsServices.MailpitStartLiveRefresh(),
      () => undefined,
    ),
  mailpitStopLiveRefresh: () =>
    invoke<void>(
      'ServicesAPI',
      'MailpitStopLiveRefresh',
      () => wailsServices.MailpitStopLiveRefresh(),
      () => undefined,
    ),
  startSMTPFallback: (port = 1025) =>
    invoke<SMTPFallbackStatus>('ServicesAPI', 'StartSMTPFallback', () => wailsServices.StartSMTPFallback(port)),
  stopSMTPFallback: () => invoke<void>('ServicesAPI', 'StopSMTPFallback', () => wailsServices.StopSMTPFallback()),
  getSMTPFallbackStatus: () =>
    invoke<SMTPFallbackStatus>(
      'ServicesAPI',
      'GetSMTPFallbackStatus',
      () => wailsServices.GetSMTPFallbackStatus(),
      () => ({ running: false, addr: '', port: 0, messageCount: 0, unreadCount: 0 }),
    ),
  mailpitDiagnoseMessage: (id: string) =>
    invoke<MailpitMessageDiagnostics>('ServicesAPI', 'MailpitDiagnoseMessage', () =>
      wailsServices.MailpitDiagnoseMessage(id),
    ),
  mailpitCheckLoopbackLinks: (id: string) =>
    invoke<MailpitLoopbackLinkCheck[]>(
      'ServicesAPI',
      'MailpitCheckLoopbackLinks',
      () => wailsServices.MailpitCheckLoopbackLinks(id),
      () => [],
    ),
  listScheduledJobs: () =>
    invoke<ScheduledJob[]>(
      'ServicesAPI',
      'ListScheduledJobs',
      () => wailsServices.ListScheduledJobs(),
      () => [],
    ),
  saveScheduledJob: (job: ScheduledJob) =>
    invoke<ScheduledJob>('ServicesAPI', 'SaveScheduledJob', () =>
      wailsServices.SaveScheduledJob(job as unknown as Parameters<typeof wailsServices.SaveScheduledJob>[0]),
    ),
  deleteScheduledJob: (id: string) =>
    invoke<void>('ServicesAPI', 'DeleteScheduledJob', () => wailsServices.DeleteScheduledJob(id)),
  runScheduledJobNow: (id: string) =>
    invoke<ScheduledJobRun>('ServicesAPI', 'RunScheduledJobNow', () => wailsServices.RunScheduledJobNow(id)),
  listScheduledJobRuns: (jobId = '', limit = 30) =>
    invoke<ScheduledJobRun[]>(
      'ServicesAPI',
      'ListScheduledJobRuns',
      () => wailsServices.ListScheduledJobRuns(jobId, limit),
      () => [],
    ),
  inspectMinIOBuckets: (endpoint: string, accessKey: string, secretKey: string) =>
    invoke<S3Bucket[]>(
      'ServicesAPI',
      'InspectMinIOBuckets',
      () => wailsServices.InspectMinIOBuckets(endpoint, accessKey, secretKey),
      () => [],
    ),
  inspectMinIOObjects: (endpoint: string, bucket: string, prefix: string, accessKey: string, secretKey: string) =>
    invoke<S3Object[]>(
      'ServicesAPI',
      'InspectMinIOObjects',
      () => wailsServices.InspectMinIOObjects(endpoint, bucket, prefix, accessKey, secretKey),
      () => [],
    ),
  inspectMeilisearchIndexes: (endpoint: string, apiKey: string) =>
    invoke<MeiliIndex[]>(
      'ServicesAPI',
      'InspectMeilisearchIndexes',
      () => wailsServices.InspectMeilisearchIndexes(endpoint, apiKey),
      () => [],
    ),
  searchMeilisearchIndex: (endpoint: string, indexUID: string, query: string, apiKey: string) =>
    invoke<MeiliSearchResult>('ServicesAPI', 'SearchMeilisearchIndex', () =>
      wailsServices.SearchMeilisearchIndex(endpoint, indexUID, query, apiKey),
    ),
  getStackTopology: () =>
    invoke<StackTopology>(
      'ServicesAPI',
      'GetStackTopology',
      () => wailsServices.GetStackTopology(),
      () => ({ generatedAt: new Date().toISOString(), nodes: [], edges: [], conflicts: [] }),
    ),
  getStackTopologySparklines: () =>
    invoke<StackTopologyV7>(
      'ServicesAPI',
      'GetStackTopologySparklines',
      () => wailsServices.GetStackTopologySparklines(),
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
  startTopologySampler: () =>
    invoke(
      'ServicesAPI',
      'StartTopologySampler',
      () => wailsServices.StartTopologySampler(),
      () => ({ running: false, intervalSec: 5, samplesTaken: 0 }),
    ),
  stopTopologySampler: () =>
    invoke(
      'ServicesAPI',
      'StopTopologySampler',
      () => wailsServices.StopTopologySampler(),
      () => ({ running: false, intervalSec: 5, samplesTaken: 0 }),
    ),
};
