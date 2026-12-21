import type { CodeEditorLang, UiSelectItem } from '../../components/ui';
import type { HTTPResponseSpec } from '../../lib/types';

export const BODY_PREVIEW_LIMIT = 64 * 1024;
export const MAX_JSON_DETECT_BYTES = 64 * 1024;
export const ALLOWED_METHODS = new Set(['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS']);
export const BLOCKED_HEADER_KEYS = new Set(['__proto__', 'constructor', 'prototype']);

export type HttpTopMode = 'client' | 'webhooks' | 'traffic';
export type HttpClientProtocol = 'rest' | 'graphql' | 'ws' | 'sse';
export type HttpWorkspaceMode = 'client' | 'graphql' | 'ws' | 'sse' | 'webhooks';
export type HttpAuthType = 'none' | 'bearer' | 'basic' | 'api-key';

const SECRET_KEY_PARTS = [
  'token',
  'secret',
  'password',
  'passwd',
  'api_key',
  'apikey',
  'auth',
  'bearer',
  'credential',
  'cookie',
];

export function isSecretKeyName(name: string): boolean {
  const low = name.trim().toLowerCase();
  if (!low) return false;
  return SECRET_KEY_PARTS.some((kw) => low.includes(kw));
}

export const METHOD_OPTIONS: UiSelectItem[] = [
  { value: 'GET', label: 'GET' },
  { value: 'POST', label: 'POST' },
  { value: 'PUT', label: 'PUT' },
  { value: 'PATCH', label: 'PATCH' },
  { value: 'DELETE', label: 'DELETE' },
  { value: 'HEAD', label: 'HEAD' },
  { value: 'OPTIONS', label: 'OPTIONS' },
];

export const AUTH_OPTIONS: UiSelectItem[] = [
  { value: 'none', label: 'No Auth' },
  { value: 'bearer', label: 'Bearer Token' },
  { value: 'basic', label: 'Basic Auth' },
  { value: 'api-key', label: 'API Key' },
];

const encoder = new TextEncoder();

export function formatStatusLabel(r: HTTPResponseSpec): string {
  const text = (r.statusText || '').trim();
  if (!text) return String(r.status);
  if (text.startsWith(`${r.status}`)) return text;
  return `${r.status} ${text}`;
}

export function formatBytes(text: string): string {
  const bytes = encoder.encode(text).length;
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MiB`;
}

export function statusTone(status: number): string {
  if (status >= 200 && status < 300) return 'ok';
  if (status >= 300 && status < 400) return 'warn';
  return 'red';
}

export function methodBadgeTone(m: string): string {
  const up = m.toUpperCase();
  if (up === 'DELETE') return 'red';
  if (up === 'POST' || up === 'PUT' || up === 'PATCH') return 'warn';
  if (up === 'GET' || up === 'HEAD') return 'ok';
  return 'off';
}

export function headerEntries(headers: Record<string, string> | undefined): Array<[string, string]> {
  if (!headers) return [];
  return Object.entries(headers);
}

export function headersToText(headers: Record<string, string> | undefined): string {
  return headerEntries(headers)
    .map(([k, v]) => `${k}: ${v}`)
    .join('\n');
}

export function isLocalOrTestURL(raw: string): boolean {
  try {
    const parsed = new URL(raw.trim());
    const host = parsed.hostname.toLowerCase();
    return (
      host === '127.0.0.1' ||
      host === 'localhost' ||
      host === '::1' ||
      host === '[::1]' ||
      host.endsWith('.test') ||
      host.endsWith('.localhost')
    );
  } catch {
    return false;
  }
}

export function hasContentTypeHeader(raw: string): boolean {
  for (const line of raw.split('\n')) {
    const idx = line.indexOf(':');
    if (idx > 0 && line.slice(0, idx).trim().toLowerCase() === 'content-type') return true;
  }
  return false;
}

export function getHeaderValue(headers: Record<string, string> | undefined, name: string): string {
  if (!headers) return '';
  const needle = name.toLowerCase();
  for (const [k, v] of Object.entries(headers)) {
    if (k.toLowerCase() === needle) return v;
  }
  return '';
}

export function firstNonWsChar(s: string): string {
  for (let i = 0; i < s.length; i++) {
    if (s.charCodeAt(i) > 32) return s[i];
  }
  return '';
}

export function detectBodyLang(content: string, contentType?: string): CodeEditorLang {
  if (!content || content === '(empty body)' || content === 'Loading payload…') return 'text';
  if (contentType && /json/i.test(contentType)) return 'json';
  const first = firstNonWsChar(content);
  if (first === '{' || first === '[') return 'json';
  return 'text';
}

export function sanitizeLogURL(raw: string): string {
  try {
    const parsed = new URL(raw);
    parsed.username = '';
    parsed.password = '';
    parsed.search = '';
    parsed.hash = '';
    return parsed.toString();
  } catch {
    return raw.replace(/\/\/[^/@\s]+@/, '//').split(/[?#]/)[0];
  }
}

export function sanitizeURLsInText(text: string): string {
  return text.replace(/https?:\/\/[^\s"'<>]+/gi, (m) => sanitizeLogURL(m));
}

export function parseHeaders(raw: string): Record<string, string> {
  const out = Object.create(null) as Record<string, string>;
  for (const line of raw.split('\n')) {
    const idx = line.indexOf(':');
    if (idx > 0) {
      const key = line.slice(0, idx).trim();
      if (!key || BLOCKED_HEADER_KEYS.has(key.toLowerCase())) continue;
      out[key] = line.slice(idx + 1).trim();
    }
  }
  return out;
}

export function formatJson(raw: string, mode: 'pretty' | 'minify'): string | null {
  try {
    const parsed = JSON.parse(raw);
    return mode === 'pretty' ? JSON.stringify(parsed, null, 2) : JSON.stringify(parsed);
  } catch {
    return null;
  }
}

export function shellQuote(s: string): string {
  return `'${s.replace(/'/g, `'\\''`)}'`;
}

export function buildCurlCommand(method: string, url: string, headersText: string, reqBody: string): string {
  const parts = ['curl', '-X', method, shellQuote(url.trim())];
  const hdrs = parseHeaders(headersText);
  for (const [k, v] of Object.entries(hdrs)) {
    parts.push('-H', shellQuote(`${k}: ${v}`));
  }
  if (method !== 'GET' && method !== 'HEAD' && reqBody) {
    parts.push('--data-raw', shellQuote(reqBody));
  }
  return parts.join(' ');
}

export function tokenizeShell(input: string): string[] {
  const tokens: string[] = [];
  let cur = '';
  let inSingle = false;
  let inDouble = false;
  let escaped = false;
  const normalized = input.replace(/\\\r?\n/g, ' ');
  for (let i = 0; i < normalized.length; i++) {
    const ch = normalized[i];
    if (escaped) {
      cur += ch;
      escaped = false;
      continue;
    }
    if (ch === '\\' && !inSingle) {
      escaped = true;
      continue;
    }
    if (ch === "'" && !inDouble) {
      inSingle = !inSingle;
      continue;
    }
    if (ch === '"' && !inSingle) {
      inDouble = !inDouble;
      continue;
    }
    if (/\s/.test(ch) && !inSingle && !inDouble) {
      if (cur) {
        tokens.push(cur);
        cur = '';
      }
      continue;
    }
    cur += ch;
  }
  if (cur) tokens.push(cur);
  return tokens;
}

export interface ParsedCurl {
  method: string;
  url: string;
  headers: string[];
  body: string;
}

export function parseCurlCommand(raw: string): { result?: ParsedCurl; error?: string } {
  const tokens = tokenizeShell(raw.trim());
  if (tokens.length === 0) return { error: 'Paste a cURL command first.' };
  let idx = tokens[0].toLowerCase() === 'curl' ? 1 : 0;
  let nextMethod = '';
  let nextURL = '';
  const nextHeaders: string[] = [];
  let nextBody = '';

  for (; idx < tokens.length; idx++) {
    const tok = tokens[idx];
    if ((tok === '-X' || tok === '--request') && tokens[idx + 1]) {
      nextMethod = tokens[++idx].toUpperCase();
    } else if ((tok === '-H' || tok === '--header') && tokens[idx + 1]) {
      nextHeaders.push(tokens[++idx]);
    } else if (
      (tok === '-d' || tok === '--data' || tok === '--data-raw' || tok === '--data-binary') &&
      tokens[idx + 1]
    ) {
      nextBody = tokens[++idx];
    } else if (tok === '--url' && tokens[idx + 1]) {
      nextURL = tokens[++idx];
    } else if (!tok.startsWith('-') && !nextURL && /^https?:\/\//i.test(tok)) {
      nextURL = tok;
    }
  }
  if (!nextURL) return { error: 'No http:// or https:// URL found in cURL command.' };
  return {
    result: {
      method: nextMethod && ALLOWED_METHODS.has(nextMethod) ? nextMethod : nextBody ? 'POST' : 'GET',
      url: nextURL,
      headers: nextHeaders,
      body: nextBody,
    },
  };
}
