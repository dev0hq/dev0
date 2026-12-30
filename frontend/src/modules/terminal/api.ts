import * as wailsTerminal from '../../../bindings/github.com/dev0hq/dev0/internal/app/terminalapi';
import type { PTYSessionInfo } from '../../../bindings/github.com/dev0hq/dev0/internal/daemon/models';
import { invoke } from '../../lib/invoke';
import type { ExecResult, ShellOption } from '../../lib/types';

export type { PTYSessionInfo };

export const terminalApi = {
  listShells: () =>
    invoke<ShellOption[]>(
      'TerminalAPI',
      'ListShells',
      () => wailsTerminal.ListShells(),
      () => [{ id: 'powershell', label: 'PowerShell 5.1', path: 'powershell.exe' }],
    ),
  runLocalCommand: (workDir: string, cmd: string) =>
    invoke<ExecResult>('TerminalAPI', 'RunLocalCommand', () => wailsTerminal.RunLocalCommand(workDir, cmd)),
  localCommandHistory: () =>
    invoke<ExecResult[]>(
      'TerminalAPI',
      'LocalCommandHistory',
      () => wailsTerminal.LocalCommandHistory(),
      () => [],
    ),
  localCommandHistoryWithPreview: (includeOutput: boolean) =>
    invoke<ExecResult[]>(
      'TerminalAPI',
      'LocalCommandHistoryWithPreview',
      () => wailsTerminal.LocalCommandHistoryWithPreview(includeOutput),
      () => [],
    ),
  startLocalPTYWithShell: (sessionId: string, workDir: string, shell: string, cols: number, rows: number) =>
    invoke<void>('TerminalAPI', 'StartLocalPTYWithShell', () =>
      wailsTerminal.StartLocalPTYWithShell(sessionId, workDir, shell, cols, rows),
    ),
  writeLocalPTY: (sessionId: string, data: string) =>
    invoke<void>('TerminalAPI', 'WriteLocalPTY', () => wailsTerminal.WriteLocalPTY(sessionId, data)),
  resizeLocalPTY: (sessionId: string, cols: number, rows: number) =>
    invoke<void>('TerminalAPI', 'ResizeLocalPTY', () => wailsTerminal.ResizeLocalPTY(sessionId, cols, rows)),
  closeLocalPTY: (sessionId: string) =>
    invoke<void>(
      'TerminalAPI',
      'CloseLocalPTY',
      () => wailsTerminal.CloseLocalPTY(sessionId),
      () => undefined,
    ),
  killLocalPTY: (sessionId: string) =>
    invoke<void>(
      'TerminalAPI',
      'KillLocalPTY',
      () => wailsTerminal.KillLocalPTY(sessionId),
      () => undefined,
    ),
  listDaemonPTYs: () =>
    invoke<PTYSessionInfo[]>(
      'TerminalAPI',
      'ListDaemonPTYs',
      () => wailsTerminal.ListDaemonPTYs(),
      () => [],
    ),
};
