import type { UiTabItem } from '../../components/ui';
import type { Osc133CommandState } from '../../components/terminal/xtermOsc';
import type { ExecResult, ShellOption } from '../../lib/types';

export interface OpenRequest {
  seq: number;
  workDir: string;
  title?: string;
  shell?: string;
}

export interface DispatchRequest {
  seq: number;
  command: string;
  workDir?: string;
  execute?: boolean;
  newTab?: boolean;
}

export interface TerminalActionRequest {
  seq: number;
  action: 'new-tab' | 'split-horizontal' | 'split-vertical' | 'clear' | 'find';
}

export interface TerminalTab {
  id: string;
  title: string;
  customTitle?: boolean;
  workDir: string;
  cwd?: string;
  shell: string;
  status: 'connecting' | 'connected' | 'closed' | 'error';
  commandState?: Osc133CommandState;
  lastExitCode?: number | null;
  daemonSessionId?: string;
  seq: number;
}

export interface TerminalConfirmState {
  title: string;
  message: string;
  detail?: string;
  confirmLabel: string;
  danger: boolean;
  run: () => void;
}

export const MAX_OUTPUT_BYTES = 64 * 1024;
export const MAX_TABS = 12;
export const DEFAULT_SHELLS: ShellOption[] = [{ id: 'powershell', label: 'PowerShell 5.1', path: 'powershell.exe' }];

export const MODE_ITEMS: UiTabItem[] = [
  { id: 'interactive', label: 'Shell' },
  { id: 'runner', label: 'Runner' },
];

export function ptySessionId(tab: TerminalTab): string {
  return tab.daemonSessionId || `${tab.id}-${tab.seq}`;
}

export function formatOutputPreview(raw: string): string {
  if (raw.length <= MAX_OUTPUT_BYTES) return raw;
  return `${raw.slice(0, MAX_OUTPUT_BYTES)}\n\n…[output truncated at 64 KiB; ${raw.length} chars total]`;
}

export function stripHistoryOutputs(items: ExecResult[]): ExecResult[] {
  return items.map((item) => ({ ...item, output: '' }));
}

export function baseFolderName(dir: string): string {
  if (!dir || dir === '.') return '';
  const cleaned = dir.replace(/[\\/]+$/, '');
  const parts = cleaned.split(/[\\/]/);
  return parts[parts.length - 1] || dir;
}

export function defaultTitle(workDir: string, num: number): string {
  const name = baseFolderName(workDir);
  return name ? `${name}` : `Shell ${num}`;
}

export function dotTone(tab: Pick<TerminalTab, 'status' | 'commandState'>): 'ok' | 'warn' | 'err' | 'off' {
  if (tab.status === 'error') return 'err';
  if (tab.status === 'connecting') return 'warn';
  if (tab.status !== 'connected') return 'off';
  if (tab.commandState === 'running') return 'warn';
  if (tab.commandState === 'err') return 'err';
  return 'ok';
}
