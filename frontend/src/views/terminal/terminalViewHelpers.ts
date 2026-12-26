import { resolveTerminalFileDir } from '../../components/terminal/xtermLinks';
import type { UiMenuItem, UiSelectItem } from '../../components/ui';
import { coreApi, runtimeApi } from '../../lib/coreApi';
import type { ProjectTask, Site } from '../../lib/types';
import type { TerminalTab } from './terminalHelpers';

export function buildTerminalWorkDirItems(sites: Site[], customDirs: string[]): UiSelectItem[] {
  const seen = new Set<string>(['.', ...sites.map((s) => s.path)]);
  const extraDirs = customDirs.filter((d) => {
    if (!d || seen.has(d)) return false;
    seen.add(d);
    return true;
  });
  return [
    { value: '.', label: 'Current folder' },
    ...sites.map((site) => ({ value: site.path, label: site.domain || site.name })),
    ...extraDirs.map((dir) => ({ value: dir, label: dir })),
  ];
}

export function openTerminalLinkUrl(
  sites: Site[],
  url: string,
  kind: 'url' | 'test-domain',
  onLog: (source: string, level: string, message: string) => void,
) {
  let targetUrl = url;
  if (kind === 'test-domain') {
    const host = url
      .replace(/^https?:\/\//i, '')
      .split(/[/:?#]/)[0]
      .toLowerCase();
    const matched = sites.find((s) => s.domain.toLowerCase() === host);
    if (matched?.tlsEnabled) targetUrl = url.replace(/^http:\/\//i, 'https://');
  }
  void coreApi.openURL(targetUrl).catch((err) => onLog('terminal', 'warn', `Failed to open link: ${String(err)}`));
}

export function openTerminalFileLink(
  tab: TerminalTab,
  filePath: string,
  onLog: (source: string, level: string, message: string) => void,
) {
  const dir = resolveTerminalFileDir(filePath, tab.cwd || tab.workDir);
  void runtimeApi.openInEditor(dir).catch(() => {
    const fallback = tab.cwd || tab.workDir;
    if (fallback && fallback !== '.') {
      void runtimeApi.openInEditor(fallback).catch((err) => onLog('terminal', 'warn', String(err)));
    }
  });
}

export function buildTerminalOverflowItems(args: {
  mode: 'interactive' | 'runner';
  activeTabId: string;
  daemonCount: number;
  showInteractiveHistory: boolean;
  runnerHistoryCollapsed: boolean;
  siteTasks: ProjectTask[];
  onBrowseWorkDir: () => void;
  onFind: () => void;
  onClear: () => void;
  onRestart: () => void;
  onKillSession: (tabId: string) => void;
  onOpenDaemonSessions: () => void;
  onToggleInteractiveHistory: () => void;
  onToggleRunnerHistory: () => void;
  onLaunchTask: (cmd: string) => void;
}): UiMenuItem[] {
  return [
    { id: 'browse', label: 'Browse folder…', icon: 'folder', onSelect: args.onBrowseWorkDir },
    ...(args.mode === 'interactive'
      ? [
          {
            id: 'find',
            label: 'Find in buffer',
            icon: 'search',
            shortcut: 'Ctrl+F',
            onSelect: args.onFind,
          },
          {
            id: 'clear',
            label: 'Clear buffer',
            icon: 'trash',
            shortcut: 'Ctrl+Shift+K',
            onSelect: args.onClear,
          },
          { id: 'restart', label: 'Restart shell', icon: 'refresh', onSelect: args.onRestart },
          ...(args.activeTabId
            ? [
                {
                  id: 'kill-session',
                  label: 'Kill shell session',
                  icon: 'trash',
                  danger: true,
                  onSelect: () => args.onKillSession(args.activeTabId),
                } as UiMenuItem,
              ]
            : []),
          {
            id: 'daemon-sessions',
            label: args.daemonCount > 0 ? `Daemon sessions (${args.daemonCount})…` : 'Daemon sessions…',
            icon: 'terminal',
            onSelect: args.onOpenDaemonSessions,
          },
          {
            id: 'history-toggle',
            label: args.showInteractiveHistory ? 'Hide recent commands' : 'Show recent commands',
            icon: 'history',
            onSelect: args.onToggleInteractiveHistory,
          },
        ]
      : [
          {
            id: 'runner-history-toggle',
            label: args.runnerHistoryCollapsed ? 'Show recent commands' : 'Hide recent commands',
            icon: 'history',
            onSelect: args.onToggleRunnerHistory,
          },
        ]),
    ...(args.siteTasks.length > 0
      ? [
          { kind: 'separator', id: 'sep-tasks' } as UiMenuItem,
          ...args.siteTasks.slice(0, 8).map((task) => ({
            id: `task-${task.source}-${task.name}`,
            label: `${task.source}: ${task.name}`,
            icon: 'play',
            onSelect: () => args.onLaunchTask(task.command),
          })),
        ]
      : []),
  ];
}
