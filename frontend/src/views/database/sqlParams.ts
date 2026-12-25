export type SqlParamStyle = 'colon' | 'mustache';

export interface SqlParamPlaceholder {
  name: string;
  styles: SqlParamStyle[];
}

function matchDollarTag(sql: string, pos: number): string {
  if (sql[pos] !== '$') return '';
  if (sql[pos + 1] === '$') return '$$';
  let j = pos + 1;
  if (j >= sql.length || !/[A-Za-z_]/.test(sql[j])) return '';
  j++;
  while (j < sql.length && /[A-Za-z0-9_]/.test(sql[j])) j++;
  return sql[j] === '$' ? sql.slice(pos, j + 1) : '';
}

function scanSqlPlaceholders(
  sql: string,
  onParam: (name: string, style: SqlParamStyle, raw: string) => string | undefined,
): string {
  let out = '';
  let i = 0;
  let quote = '';
  let mode: '' | 'line' | 'block' = '';
  let dollarTag = '';
  const n = sql.length;

  while (i < n) {
    const ch = sql[i];
    const next = sql[i + 1] ?? '';

    if (mode === 'line') {
      if (ch === '\n') mode = '';
      out += ch;
      i++;
      continue;
    }
    if (mode === 'block') {
      const end = ch === '*' && next === '/';
      out += end ? '*/' : ch;
      i += end ? 2 : 1;
      if (end) mode = '';
      continue;
    }
    if (dollarTag) {
      const end = ch === '$' && sql.startsWith(dollarTag, i);
      out += end ? dollarTag : ch;
      i += end ? dollarTag.length : 1;
      if (end) dollarTag = '';
      continue;
    }
    if (quote) {
      const esc = (quote === "'" && ch === '\\' && next) || (ch === quote && next === quote);
      if (esc) {
        out += ch + next;
        i += 2;
      } else {
        if (ch === quote) quote = '';
        out += ch;
        i++;
      }
      continue;
    }

    if (ch === '-' && next === '-') {
      mode = 'line';
      out += '--';
      i += 2;
      continue;
    }
    if (ch === '/' && next === '*') {
      mode = 'block';
      out += '/*';
      i += 2;
      continue;
    }
    if (ch === "'" || ch === '"' || ch === '`') {
      quote = ch;
      out += ch;
      i++;
      continue;
    }
    if (ch === '$') {
      dollarTag = matchDollarTag(sql, i);
      out += dollarTag || ch;
      i += dollarTag ? dollarTag.length : 1;
      continue;
    }

    // {{param}} mustache placeholders (with optional internal whitespace)
    if (ch === '{' && next === '{') {
      const closeIdx = sql.indexOf('}}', i + 2);
      if (closeIdx > i + 2) {
        const inner = sql.slice(i + 2, closeIdx).trim();
        if (/^[A-Za-z_][A-Za-z0-9_]*$/.test(inner)) {
          const raw = sql.slice(i, closeIdx + 2);
          out += onParam(inner, 'mustache', raw) ?? raw;
          i = closeIdx + 2;
          continue;
        }
      }
      out += '{{';
      i += 2;
      continue;
    }

    // Skip Postgres type casts (::type) and consecutive colons
    if (ch === ':' && next === ':') {
      let j = i;
      while (j < n && sql[j] === ':') j++;
      out += sql.slice(i, j);
      i = j;
      continue;
    }

    // :param named placeholders (not preceded by identifier char or colon, and not :=)
    if (ch === ':' && (i === 0 || !/[A-Za-z0-9_:]/.test(sql[i - 1])) && /[A-Za-z_]/.test(next)) {
      let j = i + 2;
      while (j < n && /[A-Za-z0-9_]/.test(sql[j])) j++;
      const name = sql.slice(i + 1, j);
      const raw = sql.slice(i, j);
      out += onParam(name, 'colon', raw) ?? raw;
      i = j;
      continue;
    }

    out += ch;
    i++;
  }

  return out;
}

/**
 * Formats a user-entered string into a safely escaped SQL literal.
 * Empty string becomes '', NULL becomes NULL, booleans become TRUE/FALSE,
 * and finite decimal/integer numbers stay unquoted.
 */
export function formatSqlParamLiteral(raw: string): string {
  const t = raw.trim();
  if (t === '') return "''";
  if (/^null$/i.test(t)) return 'NULL';
  if (/^(true|false)$/i.test(t)) return t.toUpperCase();
  if (/^-?\d+(?:\.\d+)?$/.test(t)) return t;
  return `'${raw.replace(/'/g, "''")}'`;
}

/** Extracts unique `:param` and `{{param}}` placeholders ignoring strings, comments, dollar-quotes, and `::type` casts. */
export function extractSqlParams(sql: string): SqlParamPlaceholder[] {
  const byName = new Map<string, Set<SqlParamStyle>>();
  scanSqlPlaceholders(sql, (name, style) => {
    let styles = byName.get(name);
    if (!styles) {
      styles = new Set<SqlParamStyle>();
      byName.set(name, styles);
    }
    styles.add(style);
    return undefined;
  });
  return [...byName.entries()].map(([name, styles]) => ({ name, styles: [...styles] }));
}

/** Convenience list of unique placeholder names in order of first appearance. */
export function extractSqlParamNames(sql: string): string[] {
  return extractSqlParams(sql).map((p) => p.name);
}

/** Returns true if the SQL contains at least one `:param` or `{{param}}` placeholder outside protected spans. */
export function hasSqlParams(sql: string): boolean {
  return extractSqlParams(sql).length > 0;
}

/** Safely substitutes `:param` and `{{param}}` placeholders outside strings, comments, dollar-quotes, and casts. */
export function substituteSqlParams(sql: string, values: Record<string, string>): string {
  return scanSqlPlaceholders(sql, (name) =>
    Object.prototype.hasOwnProperty.call(values, name) ? formatSqlParamLiteral(values[name]) : undefined,
  );
}
