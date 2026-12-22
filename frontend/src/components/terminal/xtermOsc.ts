import type { Terminal } from '@xterm/xterm';

export interface Osc7Cwd {
  path: string;
  basename: string;
}

export type Osc133CommandState = 'idle' | 'running' | 'ok' | 'err';

export interface Osc133Event {
  kind: 'prompt-start' | 'command-start' | 'command-exec' | 'command-end';
  state: Osc133CommandState;
  exitCode: number | null;
}

export function parseOsc7Cwd(data: string): Osc7Cwd | null {
  const raw = data.trim();
  if (!raw) return null;
  let p = raw;
  if (/^file:\/\//i.test(raw)) {
    const rest = raw.slice('file://'.length);
    const slashIdx = rest.indexOf('/');
    if (slashIdx < 0) return null;
    p = rest.slice(slashIdx);
  }
  try {
    p = decodeURIComponent(p);
  } catch {
    // Keep partially decoded string if percent-encoding is malformed.
  }
  // Normalize Windows drive URI form `/C:/Users/dev` -> `C:\Users\dev`.
  if (/^\/[A-Za-z]:[\\/]/.test(p)) {
    p = p.slice(1).replace(/\//g, '\\');
  } else if (/^[A-Za-z]:\//.test(p)) {
    p = p.replace(/\//g, '\\');
  }
  // Strip trailing slashes except root `/` or `C:\`.
  if (p.length > 1 && !/^[A-Za-z]:\\$/.test(p)) {
    p = p.replace(/[\\/]+$/, '');
  }
  if (!p) return null;
  const parts = p.split(/[\\/]/).filter(Boolean);
  const basename = parts[parts.length - 1] || p;
  return { path: p, basename };
}

export function parseOsc133Marker(data: string): Osc133Event | null {
  const trimmed = data.trim();
  if (!trimmed) return null;
  const parts = trimmed.split(';');
  const code = parts[0].toUpperCase();
  if (code === 'A') return { kind: 'prompt-start', state: 'idle', exitCode: null };
  if (code === 'B') return { kind: 'command-start', state: 'idle', exitCode: null };
  if (code === 'C') return { kind: 'command-exec', state: 'running', exitCode: null };
  if (code === 'D') {
    let exitCode: number | null = null;
    if (parts.length > 1 && parts[1] !== '') {
      const parsed = Number.parseInt(parts[1], 10);
      if (Number.isFinite(parsed)) exitCode = parsed;
    }
    const state: Osc133CommandState = exitCode === null || exitCode === 0 ? 'ok' : 'err';
    return { kind: 'command-end', state, exitCode };
  }
  return null;
}

export interface TerminalOscHandlers {
  onCwdChange?: (cwd: string, basename: string) => void;
  onCommandState?: (state: Osc133CommandState, exitCode: number | null) => void;
}

export function registerTerminalOscHandlers(term: Terminal, handlers: TerminalOscHandlers): () => void {
  const d7 = term.parser.registerOscHandler(7, (data: string) => {
    const parsed = parseOsc7Cwd(data);
    if (parsed) handlers.onCwdChange?.(parsed.path, parsed.basename);
    return true;
  });
  const d133 = term.parser.registerOscHandler(133, (data: string) => {
    const ev = parseOsc133Marker(data);
    if (ev) handlers.onCommandState?.(ev.state, ev.exitCode);
    return true;
  });
  return () => {
    d7.dispose();
    d133.dispose();
  };
}
