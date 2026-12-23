export interface GridSelectionStats {
  count: number;
  numericCount: number;
  nullCount: number;
  distinctCount: number;
  sum: number;
  avg: number | null;
  min: number | null;
  max: number | null;
}

const NUMERIC_RE = /^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/;

function toNumeric(value: unknown): number | null {
  if (typeof value === 'number') {
    return Number.isFinite(value) ? value : null;
  }
  if (typeof value === 'string') {
    const trimmed = value.trim();
    if (!trimmed || !NUMERIC_RE.test(trimmed)) return null;
    const n = Number(trimmed);
    return Number.isFinite(n) ? n : null;
  }
  return null;
}

function toDistinctKey(value: unknown): string {
  if (typeof value === 'string') return `s:${value}`;
  if (typeof value === 'number' || typeof value === 'boolean' || typeof value === 'bigint') {
    return `${typeof value}:${String(value)}`;
  }
  try {
    return `o:${JSON.stringify(value)}`;
  } catch {
    return `o:${String(value)}`;
  }
}

export function computeGridStats(values: unknown[]): GridSelectionStats {
  let numericCount = 0;
  let nullCount = 0;
  let sum = 0;
  let min: number | null = null;
  let max: number | null = null;
  const distinct = new Set<string>();

  for (const val of values) {
    if (val === null || val === undefined) {
      nullCount += 1;
      continue;
    }
    distinct.add(toDistinctKey(val));
    const num = toNumeric(val);
    if (num !== null) {
      numericCount += 1;
      sum += num;
      if (min === null || num < min) min = num;
      if (max === null || num > max) max = num;
    }
  }

  return {
    count: values.length,
    numericCount,
    nullCount,
    distinctCount: distinct.size,
    sum,
    avg: numericCount > 0 ? sum / numericCount : null,
    min,
    max,
  };
}

export function computeRowSelectionStats(
  rows: unknown[][],
  selectedIndices: number[],
  colIdx: number | null,
): GridSelectionStats {
  const values: unknown[] = [];
  for (const rIdx of selectedIndices) {
    const row = rows[rIdx];
    if (!row) continue;
    if (colIdx !== null && colIdx >= 0) {
      if (colIdx < row.length) values.push(row[colIdx]);
    } else {
      for (const cell of row) values.push(cell);
    }
  }
  return computeGridStats(values);
}

export function formatStatNum(value: number | null): string {
  if (value === null || !Number.isFinite(value)) return '—';
  if (Number.isInteger(value)) return value.toLocaleString();
  return Number(value.toFixed(4)).toLocaleString(undefined, { maximumFractionDigits: 4 });
}
