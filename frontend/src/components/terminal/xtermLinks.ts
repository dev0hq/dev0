import type { IDisposable, ILink, Terminal } from '@xterm/xterm';

export type TerminalLinkKind = 'url' | 'test-domain' | 'file';

export interface TerminalLinkMatch {
  kind: TerminalLinkKind;
  start: number; // 0-based column index
  end: number; // exclusive 0-based column index
  text: string;
  url?: string;
  filePath?: string;
  line?: number;
  col?: number;
}

const URL_RE = /https?:\/\/[^\s"'<>)\]`]+/g;
const TEST_DOMAIN_RE =
  /(?<![A-Za-z0-9_@:/.-])([A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*\.test(?::\d{2,5})?(?:\/[^\s"'<>)\]`]*)?)/g;
const WIN_FILE_RE = /\b([A-Za-z]:\\[^\s"'<>|:*?]+):(\d+)(?::(\d+))?/g;
const UNIX_FILE_RE =
  /(?<![A-Za-z0-9_:@.-])(\/(?:[A-Za-z0-9_.@+-]+\/)+[A-Za-z0-9_.@+-]+\.[A-Za-z0-9]{1,10}):(\d+)(?::(\d+))?/g;
const REL_FILE_RE =
  /(?<![A-Za-z0-9_\\/:@.-])((?:\.\.?[/\\])?(?:[A-Za-z0-9_.-]+[/\\])+[A-Za-z0-9_.-]+\.[A-Za-z0-9]{1,10}):(\d+)(?::(\d+))?/g;
const BARE_FILE_RE =
  /(?<![A-Za-z0-9_\\/:@.-])([A-Za-z0-9_.-]+\.(?:go|ts|tsx|js|jsx|mjs|cjs|svelte|php|py|rb|rs|css|scss|html|json|yaml|yml|md|sql)):(\d+)(?::(\d+))?/g;

function trimTrailingPunct(s: string): string {
  let out = s;
  while (out.length > 0 && /[.,;:!?)]$/.test(out)) {
    const last = out[out.length - 1];
    if (last === ')') {
      const opens = (out.match(/\(/g) ?? []).length;
      const closes = (out.match(/\)/g) ?? []).length;
      if (closes <= opens) break;
    }
    out = out.slice(0, -1);
  }
  return out;
}

function overlaps(matches: TerminalLinkMatch[], start: number, end: number): boolean {
  for (const m of matches) {
    if (start < m.end && end > m.start) return true;
  }
  return false;
}

export function findTerminalLinks(lineText: string): TerminalLinkMatch[] {
  if (!lineText) return [];
  const matches: TerminalLinkMatch[] = [];

  for (const m of lineText.matchAll(URL_RE)) {
    const raw = m[0];
    const clean = trimTrailingPunct(raw);
    const start = m.index ?? 0;
    const end = start + clean.length;
    if (clean.length < 8 || overlaps(matches, start, end)) continue;
    matches.push({ kind: 'url', start, end, text: clean, url: clean });
  }

  for (const m of lineText.matchAll(TEST_DOMAIN_RE)) {
    const raw = m[1] || m[0];
    const clean = trimTrailingPunct(raw);
    const start = m.index ?? 0;
    const end = start + clean.length;
    if (!clean || overlaps(matches, start, end)) continue;
    matches.push({ kind: 'test-domain', start, end, text: clean, url: `http://${clean}` });
  }

  for (const re of [WIN_FILE_RE, UNIX_FILE_RE, REL_FILE_RE, BARE_FILE_RE]) {
    for (const m of lineText.matchAll(re)) {
      const full = m[0];
      const filePath = m[1];
      const lineNum = Number(m[2]);
      const colNum = m[3] ? Number(m[3]) : undefined;
      const start = m.index ?? 0;
      const end = start + full.length;
      if (!filePath || !Number.isFinite(lineNum) || lineNum <= 0 || overlaps(matches, start, end)) continue;
      matches.push({
        kind: 'file',
        start,
        end,
        text: full,
        filePath,
        line: lineNum,
        col: colNum,
      });
    }
  }

  matches.sort((a, b) => a.start - b.start);
  return matches;
}

export function isAbsolutePath(p: string): boolean {
  return /^[A-Za-z]:[\\/]/.test(p) || p.startsWith('/');
}

export function resolveTerminalFileDir(filePath: string, workDir: string): string {
  const cleanFile = filePath.trim();
  const base = workDir.trim();
  let joined = cleanFile;
  if (!isAbsolutePath(cleanFile) && base && base !== '.') {
    const sep = base.includes('\\') ? '\\' : '/';
    const trimmedBase = base.replace(/[\\/]+$/, '');
    const normalizedRel = cleanFile.replace(/^\.[\\/]/, '').replace(/[\\/]+/g, sep);
    joined = `${trimmedBase}${sep}${normalizedRel}`;
  }
  const idx = Math.max(joined.lastIndexOf('/'), joined.lastIndexOf('\\'));
  if (idx <= 0) return base || '.';
  const dir = joined.slice(0, idx);
  if (/^[A-Za-z]:$/.test(dir)) return `${dir}\\`;
  return dir;
}

export interface TerminalLinkHandlers {
  onOpenUrl: (url: string, kind: 'url' | 'test-domain') => void;
  onOpenFile: (filePath: string, line: number, col?: number) => void;
}

export function registerTerminalLinkProvider(term: Terminal, handlers: TerminalLinkHandlers): IDisposable {
  return term.registerLinkProvider({
    provideLinks(bufferLineNumber: number, callback: (links: ILink[] | undefined) => void) {
      const bufLine = term.buffer.active.getLine(bufferLineNumber - 1);
      if (!bufLine) {
        callback(undefined);
        return;
      }
      const text = bufLine.translateToString(true);
      const found = findTerminalLinks(text);
      if (found.length === 0) {
        callback(undefined);
        return;
      }
      const links: ILink[] = found.map((item) => ({
        range: {
          start: { x: item.start + 1, y: bufferLineNumber },
          end: { x: item.end, y: bufferLineNumber },
        },
        text: item.text,
        decorations: { pointerCursor: true, underline: true },
        activate: () => {
          if (item.kind === 'file' && item.filePath && item.line) {
            handlers.onOpenFile(item.filePath, item.line, item.col);
          } else if (item.url) {
            handlers.onOpenUrl(item.url, item.kind === 'test-domain' ? 'test-domain' : 'url');
          }
        },
      }));
      callback(links);
    },
  });
}
