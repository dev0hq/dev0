import * as wailsLogs from '../../../bindings/github.com/dev0hq/dev0/internal/app/logsapi';
import { invoke } from '../../lib/invoke';
import type { LogEntry, LogQueryResult } from '../../lib/types';

export const logsApi = {
  queryLogs: (source: string, level: string, search: string, limit: number) =>
    invoke<LogEntry[]>(
      'LogsAPI',
      'QueryLogs',
      () => wailsLogs.QueryLogs(source, level, search, limit),
      () => import('../../lib/fallbackBoot').then((m) => m.FALLBACK_BOOT.logs),
    ),
  clearLogs: () =>
    invoke<void>(
      'LogsAPI',
      'ClearLogs',
      () => wailsLogs.ClearLogs(),
      () => undefined,
    ),
  listLogFiles: () =>
    invoke<string[]>(
      'LogsAPI',
      'ListLogFiles',
      () => wailsLogs.ListLogFiles(),
      () => [],
    ),
  tailLogFile: (path: string, parser: string, maxLines: number) =>
    invoke<LogEntry[]>(
      'LogsAPI',
      'TailLogFile',
      () => wailsLogs.TailLogFile(path, parser, maxLines),
      () => [],
    ),
  queryLogsChecked: (source: string, level: string, minLevel: string, search: string, limit: number) =>
    invoke<LogQueryResult>(
      'LogsAPI',
      'QueryLogsChecked',
      () => wailsLogs.QueryLogsChecked(source, level, minLevel, search, limit),
      () => import('../../lib/fallbackBoot').then((m) => ({ entries: m.FALLBACK_BOOT.logs })),
    ),
  watchLogFile: (path: string, parserName: string) =>
    invoke<void>('LogsAPI', 'WatchLogFile', () => wailsLogs.WatchLogFile(path, parserName)),
  stopLogFileWatch: (path: string) =>
    invoke<void>('LogsAPI', 'StopLogFileWatch', () => wailsLogs.StopLogFileWatch(path)),
  listLogParsers: () =>
    invoke<string[]>(
      'LogsAPI',
      'ListLogParsers',
      () => wailsLogs.ListLogParsers(),
      () => ['plain', 'nginx', 'laravel', 'json'],
    ),
};
