import { Call as $Call } from '@wailsio/runtime';
import * as wailsServices from '../../../bindings/github.com/dev0hq/dev0/internal/app/servicesapi';
import { invoke } from '../../lib/invoke';
import type {
  MailpitMessageDetail,
  MailpitMessagePage,
  MailpitMessageSummary,
  ServiceStatus,
  WatcherStatus,
} from '../../lib/types';

export interface ServicePresetManifest {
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
}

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
    invoke<ServicePresetManifest[]>(
      'ServicesAPI',
      'ListServicePresets',
      () => $Call.ByName('github.com/dev0hq/dev0/internal/app.ServicesAPI.ListServicePresets'),
      () => [],
    ),
  installServicePreset: (id: string) =>
    invoke<ServicePresetManifest>('ServicesAPI', 'InstallServicePreset', () =>
      $Call.ByName('github.com/dev0hq/dev0/internal/app.ServicesAPI.InstallServicePreset', id),
    ),
};
