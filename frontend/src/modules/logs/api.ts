import * as wailsLogs from '../../../bindings/github.com/dev0hq/dev0/internal/app/logsapi';
import { invoke } from '../../lib/invoke';
import type { ErrorGroup, LogEntry, LogFilterPreset, LogQueryResult, LogQueryV2Options } from '../../lib/types';

export interface LogAlertRule {
  id: string;
  name: string;
  source: string;
  minLevel: string;
  pattern: string;
  enabled: boolean;
  cooldownSec: number;
  createdAt?: string;
}

export interface LogAlertMatch {
  ruleId: string;
  ruleName: string;
  source: string;
  level: string;
  message: string;
  ts: string;
}

export interface LogWatchItem {
  workspaceKey: string;
  path: string;
  parser: string;
  createdAt?: string;
}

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
  listLogAlertRules: () =>
    invoke<LogAlertRule[]>(
      'LogsAPI',
      'ListLogAlertRules',
      () => wailsLogs.ListLogAlertRules(),
      () => [],
    ),
  saveLogAlertRule: (rule: LogAlertRule) =>
    invoke<LogAlertRule>('LogsAPI', 'SaveLogAlertRule', () =>
      wailsLogs.SaveLogAlertRule(rule as unknown as Parameters<typeof wailsLogs.SaveLogAlertRule>[0]),
    ),
  deleteLogAlertRule: (id: string) =>
    invoke<void>('LogsAPI', 'DeleteLogAlertRule', () => wailsLogs.DeleteLogAlertRule(id)),
  evaluateLogAlerts: (entries: LogEntry[]) =>
    invoke<LogAlertMatch[]>(
      'LogsAPI',
      'EvaluateLogAlerts',
      () => wailsLogs.EvaluateLogAlerts(entries as unknown as Parameters<typeof wailsLogs.EvaluateLogAlerts>[0]),
      () => [],
    ),
  exportLogs: (opts: LogQueryV2Options, format: 'jsonl' | 'csv' | 'log') =>
    invoke<string>(
      'LogsAPI',
      'ExportLogs',
      () => wailsLogs.ExportLogs(opts as unknown as Parameters<typeof wailsLogs.ExportLogs>[0], format),
      () => '',
    ),
  exportFileLogs: (
    paths: string[],
    parserName: string,
    maxLines: number,
    opts: LogQueryV2Options,
    format: 'jsonl' | 'csv' | 'log',
  ) =>
    invoke<string>(
      'LogsAPI',
      'ExportFileLogs',
      () =>
        wailsLogs.ExportFileLogs(
          paths,
          parserName,
          maxLines,
          opts as unknown as Parameters<typeof wailsLogs.ExportFileLogs>[3],
          format,
        ),
      () => '',
    ),
  listLogWatchSet: (workspaceKey: string) =>
    invoke<LogWatchItem[]>(
      'LogsAPI',
      'ListLogWatchSet',
      () => wailsLogs.ListLogWatchSet(workspaceKey),
      () => [],
    ),
  saveLogWatchSet: (workspaceKey: string, items: LogWatchItem[]) =>
    invoke<void>('LogsAPI', 'SaveLogWatchSet', () =>
      wailsLogs.SaveLogWatchSet(workspaceKey, items as unknown as Parameters<typeof wailsLogs.SaveLogWatchSet>[1]),
    ),
};
