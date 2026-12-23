import type { DBConnection, ForeignKeyEdge, TableSortSpec } from '../../lib/types';
import type { QueryResultSet } from '../../modules/database/api';

export type { TableSortSpec };

export const MAX_SQL_DROP_BYTES = 16 * 1024 * 1024;
export const MAX_CELL_PREVIEW = 512;
export const MAX_WHERE_HISTORY = 15;
export const DATA_PAGE_SIZES = [50, 100, 500, 1000] as const;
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
  charLength?: number;
  byteLength?: number;
}

export interface DeleteRowTarget {
  connId: string;
  connLabel: string;
  database?: string;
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
    folder: '',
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
    return {
      col,
      raw: 'NULL',
      formatted: 'SQL NULL (no value)',
      isJSON: false,
      isNull: true,
      charLength: 0,
      byteLength: 0,
    };
  }
  const raw = String(cell);
  const byteLength = new TextEncoder().encode(raw).length;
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
  return { col, raw, formatted, isJSON, isNull: false, charLength: raw.length, byteLength };
}

/** Formats UTF-8 bytes of a cell string into a bounded hex + ASCII preview dump. */
export function formatBytesHexPreview(text: string, maxBytes = 256): string {
  if (!text) return '(empty)';
  const allBytes = new TextEncoder().encode(text);
  const slice = allBytes.slice(0, Math.max(16, maxBytes));
  const lines: string[] = [];
  for (let i = 0; i < slice.length; i += 16) {
    const chunk = slice.slice(i, i + 16);
    const offset = i.toString(16).padStart(4, '0');
    const hexParts: string[] = [];
    let ascii = '';
    for (let j = 0; j < 16; j++) {
      if (j < chunk.length) {
        const b = chunk[j];
        hexParts.push(b.toString(16).padStart(2, '0'));
        ascii += b >= 0x20 && b <= 0x7e ? String.fromCharCode(b) : '.';
      } else {
        hexParts.push('  ');
      }
    }
    lines.push(`${offset}: ${hexParts.slice(0, 8).join(' ')}  ${hexParts.slice(8).join(' ')}  |${ascii}|`);
  }
  if (allBytes.length > slice.length) {
    lines.push(`… (${allBytes.length} bytes total, showing first ${slice.length})`);
  }
  return lines.join('\n');
}

/** Prepends a trimmed WHERE clause into history, deduplicating and bounding length. */
export function pushWhereHistory(existing: string[], clause: string, max = MAX_WHERE_HISTORY): string[] {
  const trimmed = clause.trim();
  if (!trimmed) return existing.slice(0, max);
  return [trimmed, ...existing.filter((item) => item !== trimmed)].slice(0, max);
}

/** Estimates an auto-fit column width (px) from header and up to 100 sample rows. */
export function computeAutoFitColWidth(col: string, colIdx: number, rows: unknown[][]): number {
  let maxLen = col.length + 4;
  const sample = Math.min(rows.length, 100);
  for (let i = 0; i < sample; i++) {
    const cell = rows[i]?.[colIdx];
    const len = cell === null || cell === undefined ? 4 : String(cell).length;
    if (len > maxLen) maxLen = len;
  }
  return Math.round(Math.min(480, Math.max(80, maxLen * 7.8 + 32)));
}

/** Computes virtualized row window and top/bottom spacer heights. */
export function computeVirtualRange(
  totalRows: number,
  viewportHeight: number,
  scrollTop: number,
  rowHeight = 30,
  overscan = 6,
  maxMounted = 76,
): { start: number; end: number; topPad: number; bottomPad: number } {
  if (totalRows === 0) return { start: 0, end: 0, topPad: 0, bottomPad: 0 };
  const count = Math.min(maxMounted, Math.max(20, Math.ceil(viewportHeight / rowHeight) + overscan * 2));
  const start = Math.max(0, Math.min(totalRows - 1, Math.floor(scrollTop / rowHeight) - overscan));
  const end = Math.min(totalRows, start + count);
  return { start, end, topPad: start * rowHeight, bottomPad: Math.max(0, (totalRows - end) * rowHeight) };
}

/** Splits staged row edits into quick lookup maps for cell updates and deleted row keys. */
export function buildStagedEditMaps(edits: StagedRowEdit[]): {
  updates: Map<string, unknown>;
  deletes: Set<string>;
} {
  const updates = new Map<string, unknown>();
  const deletes = new Set<string>();
  for (const ed of edits) {
    if (ed.op === 'update' && ed.targetCol) updates.set(`${ed.rowKey}::${ed.targetCol}`, ed.newVal);
    else if (ed.op === 'delete') deletes.add(ed.rowKey);
  }
  return { updates, deletes };
}

/** Resolves the next grid cell coordinates for arrow-key navigation across visible columns. */
export function resolveGridArrowTarget(
  key: string,
  rIdx: number,
  cIdx: number,
  totalRows: number,
  visibleCols: number[],
): { r: number; c: number } | null {
  const pos = visibleCols.indexOf(cIdx);
  if (key === 'ArrowDown') return { r: Math.min(totalRows - 1, rIdx + 1), c: cIdx };
  if (key === 'ArrowUp') return { r: Math.max(0, rIdx - 1), c: cIdx };
  if (key === 'ArrowRight' && pos >= 0 && pos < visibleCols.length - 1) return { r: rIdx, c: visibleCols[pos + 1] };
  if (key === 'ArrowLeft' && pos > 0) return { r: rIdx, c: visibleCols[pos - 1] };
  return null;
}

/** Resolves sort direction and 1-based rank for a column header. */
export function getColumnSortMeta(
  col: string,
  sorts: TableSortSpec[],
  sortCol: string,
  sortDir: 'ASC' | 'DESC' | '',
): { dir: 'ASC' | 'DESC' | ''; rank: number } {
  if (sorts.length > 0) {
    const idx = sorts.findIndex((s) => s.column === col);
    if (idx < 0) return { dir: '', rank: 0 };
    const rawDir = (sorts[idx].dir ?? '').toUpperCase();
    const dir = rawDir === 'DESC' ? 'DESC' : rawDir === 'ASC' ? 'ASC' : '';
    return { dir, rank: sorts.length > 1 ? idx + 1 : 0 };
  }
  return sortCol === col && sortDir ? { dir: sortDir, rank: 0 } : { dir: '', rank: 0 };
}
