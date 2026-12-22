import * as wailsLogs from '../../../bindings/github.com/dev0hq/dev0/internal/app/logsapi';
import { invoke } from '../../lib/invoke';
import type { ErrorGroup, LogEntry, LogFilterPreset, LogQueryResult, LogQueryV2Options } from '../../lib/types';

export const logsApi = {
  queryLogsV2: (opts: LogQueryV2Options) =>
    invoke<LogQueryResult>(
      'LogsAPI',
      'QueryLogsV2',
      () => wailsLogs.QueryLogsV2(opts as unknown as Parameters<typeof wailsLogs.QueryLogsV2>[0]),
      () => import('../../lib/fallbackBoot').then((m) => ({ entries: m.FALLBACK_BOOT.logs })),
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
      () => ['auto', 'plain', 'nginx', 'caddy', 'laravel', 'symfony', 'json'],
    ),
  listLogFilterPresets: () =>
    invoke<LogFilterPreset[]>(
      'LogsAPI',
      'ListLogFilterPresets',
      () => wailsLogs.ListLogFilterPresets(),
      () => [],
    ),
  saveLogFilterPreset: (preset: LogFilterPreset) =>
    invoke<LogFilterPreset>('LogsAPI', 'SaveLogFilterPreset', () =>
      wailsLogs.SaveLogFilterPreset(preset as unknown as Parameters<typeof wailsLogs.SaveLogFilterPreset>[0]),
    ),
  deleteLogFilterPreset: (id: string) =>
    invoke<void>('LogsAPI', 'DeleteLogFilterPreset', () => wailsLogs.DeleteLogFilterPreset(id)),
  groupLogEntries: (source: string, minLevel: string, search: string, limit: number) =>
    invoke<ErrorGroup[]>(
      'LogsAPI',
      'GroupLogEntries',
      () => wailsLogs.GroupLogEntries(source, minLevel, search, limit),
      () => [],
    ),
  tailMergedLogFiles: (paths: string[], limit: number) =>
    invoke<LogEntry[]>(
      'LogsAPI',
      'TailMergedLogFiles',
      () => wailsLogs.TailMergedLogFiles(paths, limit),
      () => [],
    ),
};
