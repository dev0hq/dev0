import type { FileAnalyticsResult } from '../../modules/database/api';

function neutralizeCSVFormula(val: string): string {
  if (/^[=+\-@\t\r]/.test(val)) return `'${val}`;
  return val;
}

function escapeCSVCell(v: unknown): string {
  if (v === null || v === undefined) return '';
  const raw = typeof v === 'object' ? JSON.stringify(v) : String(v);
  const safe = neutralizeCSVFormula(raw);
  if (/[",\r\n]/.test(safe)) return `"${safe.replaceAll('"', '""')}"`;
  return safe;
}

/** Formats analytics query results as RFC 4180 CSV with formula-injection neutralization. */
export function formatAnalyticsCSV(res: FileAnalyticsResult): string {
  const header = res.columns.map(escapeCSVCell).join(',');
  const lines = res.rows.map((row) => row.map(escapeCSVCell).join(','));
  return [header, ...lines].join('\r\n');
}

/** Formats analytics query results as an indented JSON array of row objects. */
export function formatAnalyticsJSON(res: FileAnalyticsResult): string {
  const records = res.rows.map((row) => {
    const obj: Record<string, unknown> = {};
    for (let i = 0; i < res.columns.length; i++) {
      obj[res.columns[i]] = row[i] ?? null;
    }
    return obj;
  });
  return JSON.stringify(records, null, 2);
}
