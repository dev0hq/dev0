import * as wailsLogs from '../../../wailsjs/go/app/LogsAPI';
import { FALLBACK_BOOT } from '../../lib/coreApi';
import { invoke } from '../../lib/invoke';
import type { LogEntry } from '../../lib/types';

export const logsApi = {
  queryLogs: (source: string, level: string, search: string, limit: number) =>
    invoke<LogEntry[]>('LogsAPI', 'QueryLogs', () => wailsLogs.QueryLogs(source, level, search, limit), () => FALLBACK_BOOT.logs),
  clearLogs: () => invoke<void>('LogsAPI', 'ClearLogs', () => wailsLogs.ClearLogs(), () => undefined),
  listLogFiles: () => invoke<string[]>('LogsAPI', 'ListLogFiles', () => wailsLogs.ListLogFiles(), () => []),
  tailLogFile: (path: string, parser: string, maxLines: number) =>
    invoke<LogEntry[]>('LogsAPI', 'TailLogFile', () => wailsLogs.TailLogFile(path, parser, maxLines), () => []),
  listLogParsers: () => invoke<string[]>('LogsAPI', 'ListLogParsers', () => wailsLogs.ListLogParsers(), () => ['plain', 'nginx', 'laravel', 'json']),
};
