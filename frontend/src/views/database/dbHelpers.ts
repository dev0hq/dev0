import type { DBConnection, ForeignKeyEdge } from '../../lib/types';
import type { QueryResultSet } from '../../modules/database/api';

export const MAX_SQL_DROP_BYTES = 16 * 1024 * 1024;
export const MAX_CELL_PREVIEW = 512;
export const TABLE_PAGE_SIZE = 50;
export const QUERY_PAGE_SIZE = 200;

export type BottomTab = 'data' | 'schema' | 'plan' | 'er' | 'diff' | 'backups';

export type PendingSQLImport =
  | { kind: 'path'; filePath: string; fileName: string; sizeBytes?: number }
  | { kind: 'text'; fileName: string; sizeBytes: number; sqlText: string };

export interface CellPreview {
  isNull: boolean;
  text: string;
  isTrunc: boolean;
  length: number;
}

export interface EditCellState {
  pkValues: Record<string, unknown>;
  pkSummary: string;
  rowKey: string;
  col: string;
  val: string;
  isNull: boolean;
}

export interface StagedRowEdit {
  id: string;
  op: 'update' | 'delete';
  rowKey: string;
  key: Record<string, unknown>;
  keySummary: string;
  targetCol?: string;
  newVal?: unknown;
}

export interface InspectCellState {
  col: string;
  raw: string;
  formatted: string;
  isJSON: boolean;
  isNull: boolean;
}

export interface DeleteRowTarget {
  connId: string;
  connLabel: string;
  table: string;
  pkValues: Record<string, unknown>;
  pkSummary: string;
}

export function buildRowPKValues(pkCols: string[], columns: string[], row: unknown[]): Record<string, unknown> | null {
  if (pkCols.length === 0) return null;
  const out: Record<string, unknown> = {};
  for (const col of pkCols) {
    const idx = columns.indexOf(col);
    if (idx < 0 || idx >= row.length) return null;
    out[col] = row[idx];
  }
  return out;
}

export function formatPKSummary(pkValues: Record<string, unknown>): string {
  return Object.keys(pkValues)
    .sort()
    .map((k) => `${k}=${String(pkValues[k])}`)
    .join(', ');
}

export function serializeRowPK(pkValues: Record<string, unknown>): string {
  const ordered: Record<string, unknown> = {};
  for (const k of Object.keys(pkValues).sort()) ordered[k] = pkValues[k];
  return JSON.stringify(ordered);
}

export function emptyConnForm(): DBConnection {
  return {
    id: '',
    label: '',
    engine: 'postgres',
    host: '127.0.0.1',
    port: 5432,
    username: '',
    databaseName: '',
    filePath: '',
    secretRef: '',
    sshHostId: '',
    env: 'local',
    readOnly: false,
    tlsMode: '',
  };
}

export function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MiB`;
}

export function quoteIdentForEngine(engine: string, ident: string): string {
  return engine === 'mysql' ? `\`${ident.replace(/`/g, '``')}\`` : `"${ident.replace(/"/g, '""')}"`;
}

export function buildForeignKeyJumpSQL(engine: string, fk: ForeignKeyEdge, cellVal: unknown): string {
  const isNum = typeof cellVal === 'number' || (typeof cellVal === 'string' && /^-?\d+(\.\d+)?$/.test(cellVal.trim()));
  const literal = isNum ? String(cellVal).trim() : `'${String(cellVal).replace(/'/g, "''")}'`;
  return `SELECT * FROM ${quoteIdentForEngine(engine, fk.toTable)} WHERE ${quoteIdentForEngine(engine, fk.toColumn)} = ${literal} LIMIT 50;`;
}

export function joinExportPath(dir: string, fileName: string): string {
  const d = dir.trim().replace(/[\\/]+$/, '');
  const sep = d.includes('\\') ? '\\' : '/';
  return `${d}${sep}${fileName.trim()}`;
}

/** Strips SQL comments and string literals to safely check for a single read-only statement. */
export function isSingleReadOnlyQuery(raw: string): boolean {
  let out = '';
  let i = 0;
  while (i < raw.length) {
    const ch = raw[i];
    const next = raw[i + 1];
    if (ch === '-' && next === '-') {
      while (i < raw.length && raw[i] !== '\n') i++;
      out += ' ';
      continue;
    }
    if (ch === '/' && next === '*') {
      i += 2;
      while (i < raw.length && !(raw[i] === '*' && raw[i + 1] === '/')) i++;
      i += 2;
      out += ' ';
      continue;
    }
    if (ch === "'" || ch === '"' || ch === '`') {
      const quote = ch;
      i++;
      while (i < raw.length) {
        if (raw[i] === quote) {
          if (raw[i + 1] === quote) {
            i += 2;
            continue;
          }
          i++;
          break;
        }
        i++;
      }
      out += ' ';
      continue;
    }
    out += ch;
    i++;
  }
  const cleaned = out
    .trim()
    .replace(/;+\s*$/, '')
    .trim();
  if (!cleaned || cleaned.includes(';')) return false;
  if (/^(SELECT|EXPLAIN)\b/i.test(cleaned)) return true;
  if (/^WITH\b/i.test(cleaned)) {
    return !/\b(INSERT|UPDATE|DELETE|MERGE|REPLACE|DROP|ALTER|CREATE|TRUNCATE)\b/i.test(cleaned);
  }
  return false;
}

export function buildCellPreviews(resultSet: QueryResultSet | null): CellPreview[][] {
  if (!resultSet) return [];
  return resultSet.rows.map((row) =>
    row.map((cell) => {
      if (cell === null) return { isNull: true, text: 'NULL', isTrunc: false, length: 4 };
      const rawStr = String(cell);
      const isTrunc = rawStr.length > MAX_CELL_PREVIEW;
      return {
        isNull: false,
        text: isTrunc ? `${rawStr.slice(0, MAX_CELL_PREVIEW)}… (${rawStr.length})` : rawStr,
        isTrunc,
        length: rawStr.length,
      };
    }),
  );
}

export function inspectCellValue(col: string, cell: unknown): InspectCellState {
  if (cell === null) {
    return { col, raw: 'NULL', formatted: 'SQL NULL (no value)', isJSON: false, isNull: true };
  }
  const raw = String(cell);
  let formatted = raw;
  let isJSON = false;
  const trimmed = raw.trim();
  if ((trimmed.startsWith('{') && trimmed.endsWith('}')) || (trimmed.startsWith('[') && trimmed.endsWith(']'))) {
    try {
      formatted = JSON.stringify(JSON.parse(trimmed), null, 2);
      isJSON = true;
    } catch {
      // Keep raw string.
    }
  }
  return { col, raw, formatted, isJSON, isNull: false };
}
