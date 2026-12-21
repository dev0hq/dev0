import type { UiTabItem } from '../../components/ui';
import type { ExecResult, ShellOption } from '../../lib/types';

export interface OpenRequest {
  seq: number;
  workDir: string;
  title?: string;
  shell?: string;
}

export interface TerminalTab {
  id: string;
  title: string;
  workDir: string;
  shell: string;
  status: 'connecting' | 'connected' | 'closed' | 'error';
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
  return `${tab.id}-${tab.seq}`;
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

export function dotTone(status: TerminalTab['status']): 'ok' | 'warn' | 'err' | 'off' {
  if (status === 'connected') return 'ok';
  if (status === 'connecting') return 'warn';
  if (status === 'error') return 'err';
  return 'off';
}
