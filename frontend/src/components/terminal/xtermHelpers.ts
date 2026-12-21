import type { ITheme, Terminal } from '@xterm/xterm';

export const FRAME_DATA = 0x00;
export const FRAME_CTRL = 0x01;

export const textEncoder = new TextEncoder();
export const textDecoder = new TextDecoder();

export interface TermThemeSpec {
  key: string;
  theme: ITheme;
}

export function encodeFrame(tag: number, payload: Uint8Array): Uint8Array {
  const out = new Uint8Array(1 + payload.byteLength);
  out[0] = tag;
  out.set(payload, 1);
  return out;
}

export function stripControlSeqs(input: string): string {
  /* eslint-disable no-control-regex */
  return input
    .replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g, '')
    .replace(/\x1b[PX^_][\s\S]*?(?:\x1b\\|\x07)/g, '')
    .replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, '')
    .replace(/\x1b[@-Z\\-_]/g, '')
    .replace(/[\x00-\x1f\x7f-\x9f]/g, '');
  /* eslint-enable no-control-regex */
}

export function findBufferMatches(term: Terminal, query: string): number[] {
  const needle = query.trim().toLowerCase();
  if (!needle) return [];
  const buf = term.buffer.active;
  const hits: number[] = [];
  for (let i = 0; i < buf.length; i++) {
    const line = buf.getLine(i)?.translateToString(true) ?? '';
    if (line.toLowerCase().includes(needle)) hits.push(i);
  }
  return hits;
}

export function readTermThemeSpec(): TermThemeSpec {
  const css = getComputedStyle(document.documentElement);
  const isLight = document.documentElement.dataset.resolvedTheme === 'light';
  const background = css.getPropertyValue('--term-bg').trim() || (isLight ? '#f7f4ee' : '#11100e');
  const foreground = css.getPropertyValue('--term-fg').trim() || (isLight ? '#1e1b17' : '#e6dfd3');
  const cursor = css.getPropertyValue('--accent').trim() || (isLight ? '#835714' : '#e5a93b');
  const key = `${isLight ? 'light' : 'dark'}|${background}|${foreground}|${cursor}`;
  const ansi = isLight
    ? {
        selectionBackground: 'rgba(131, 87, 20, 0.22)',
        black: '#1e1b17',
        red: '#a82824',
        green: '#176659',
        yellow: '#8a5a0a',
        blue: '#1f4e8c',
        magenta: '#7c326e',
        cyan: '#0e6a73',
        white: '#5c554b',
        brightBlack: '#6f675c',
        brightRed: '#c0322d',
        brightGreen: '#1e7d6d',
        brightYellow: '#9e680c',
        brightBlue: '#2860a8',
        brightMagenta: '#943d84',
        brightCyan: '#14828d',
        brightWhite: '#1a1815',
      }
    : {
        selectionBackground: 'rgba(229, 169, 59, 0.26)',
        black: '#292520',
        red: '#f0736f',
        green: '#57b8a8',
        yellow: '#e5a93b',
        blue: '#79a8e8',
        magenta: '#cfa0d6',
        cyan: '#6dc5cf',
        white: '#d6cfc4',
        brightBlack: '#7d7468',
        brightRed: '#f89390',
        brightGreen: '#78cebf',
        brightYellow: '#f4ce82',
        brightBlue: '#9bc0f0',
        brightMagenta: '#e0bce5',
        brightCyan: '#8ed8e0',
        brightWhite: '#f2ede4',
      };
  return {
    key,
    theme: {
      background,
      foreground,
      cursor,
      cursorAccent: background,
      ...ansi,
    },
  };
}

type ThemeListener = (spec: TermThemeSpec) => void;
const themeListeners = new Set<ThemeListener>();
let sharedThemeObs: MutationObserver | null = null;
let lastSharedThemeKey = '';

export function syncSharedThemeKey(key: string) {
  lastSharedThemeKey = key;
}

export function subscribeTheme(listener: ThemeListener): () => void {
  themeListeners.add(listener);
  if (!sharedThemeObs && typeof MutationObserver !== 'undefined') {
    sharedThemeObs = new MutationObserver(() => {
      const next = readTermThemeSpec();
      if (next.key === lastSharedThemeKey) return;
      lastSharedThemeKey = next.key;
      for (const fn of themeListeners) fn(next);
    });
    sharedThemeObs.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ['data-resolved-theme', 'style'],
    });
  }
  return () => {
    themeListeners.delete(listener);
    if (themeListeners.size === 0 && sharedThemeObs) {
      sharedThemeObs.disconnect();
      sharedThemeObs = null;
      lastSharedThemeKey = '';
    }
  };
}
