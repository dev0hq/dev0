export const MAX_SQL_TABS = 8;

export interface SqlTab {
  id: string;
  title: string;
  sql: string;
  dirty?: boolean;
}

export interface SqlSnippet {
  id: string;
  label: string;
  sql: string;
}

export const SQL_SNIPPETS: SqlSnippet[] = [
  { id: 'select', label: 'SELECT', sql: 'SELECT *\nFROM table_name\nWHERE id = :id\nORDER BY id DESC\nLIMIT 50;' },
  {
    id: 'left-join',
    label: 'LEFT JOIN',
    sql: 'SELECT a.*, b.name\nFROM table_a a\nLEFT JOIN table_b b ON b.a_id = a.id\nLIMIT 50;',
  },
  {
    id: 'cte',
    label: 'CTE',
    sql: 'WITH scoped AS (\n  SELECT *\n  FROM table_name\n  WHERE status = :status\n)\nSELECT * FROM scoped\nLIMIT 100;',
  },
  {
    id: 'upsert',
    label: 'UPSERT',
    sql: 'INSERT INTO table_name (id, name)\nVALUES (:id, :name)\nON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name;',
  },
  { id: 'create-index', label: 'CREATE INDEX', sql: 'CREATE INDEX idx_table_col\nON table_name (column_name);' },
];

interface SqlSpan {
  start: number;
  end: number;
  text: string;
}

function matchDollarTag(sql: string, pos: number): string {
  if (sql[pos] !== '$') return '';
  if (sql[pos + 1] === '$') return '$$';
  let j = pos + 1;
  if (j >= sql.length || !/[A-Za-z_]/.test(sql[j])) return '';
  j++;
  while (j < sql.length && /[A-Za-z0-9_]/.test(sql[j])) j++;
  if (sql[j] === '$') return sql.slice(pos, j + 1);
  return '';
}

/** Splits a SQL buffer into semicolon-delimited statement spans, ignoring strings and comments. */
export function splitSqlStatementSpans(sql: string): SqlSpan[] {
  const spans: SqlSpan[] = [];
  let start = 0;
  let inSingle = false;
  let inDouble = false;
  let inBacktick = false;
  let inLineComment = false;
  let inBlockComment = false;
  let dollarTag = '';

  const pushSpan = (end: number) => {
    const raw = sql.slice(start, end);
    const trimmed = raw.trim();
    if (trimmed.length > 0) {
      spans.push({ start, end, text: trimmed });
    }
    start = end + 1;
  };

  for (let i = 0; i < sql.length; i++) {
    const ch = sql[i];
    const next = sql[i + 1] ?? '';

    if (inLineComment) {
      if (ch === '\n') inLineComment = false;
      continue;
    }
    if (inBlockComment) {
      if (ch === '*' && next === '/') {
        inBlockComment = false;
        i++;
      }
      continue;
    }
    if (dollarTag) {
      if (ch === '$' && sql.startsWith(dollarTag, i)) {
        i += dollarTag.length - 1;
        dollarTag = '';
      }
      continue;
    }
    if (inSingle) {
      if (ch === '\\' && next) {
        i++;
        continue;
      }
      if (ch === "'") {
        if (next === "'") i++;
        else inSingle = false;
      }
      continue;
    }
    if (inDouble) {
      if (ch === '"') {
        if (next === '"') i++;
        else inDouble = false;
      }
      continue;
    }
    if (inBacktick) {
      if (ch === '`') {
        if (next === '`') i++;
        else inBacktick = false;
      }
      continue;
    }

    if (ch === '-' && next === '-') {
      inLineComment = true;
      i++;
      continue;
    }
    if (ch === '/' && next === '*') {
      inBlockComment = true;
      i++;
      continue;
    }
    if (ch === "'") {
      inSingle = true;
      continue;
    }
    if (ch === '"') {
      inDouble = true;
      continue;
    }
    if (ch === '`') {
      inBacktick = true;
      continue;
    }
    if (ch === '$') {
      const tag = matchDollarTag(sql, i);
      if (tag) {
        dollarTag = tag;
        i += tag.length - 1;
        continue;
      }
    }
    if (ch === ';') {
      pushSpan(i);
    }
  }
  pushSpan(sql.length);
  return spans;
}

/** Returns the SQL statement under cursorOffset (or nearest preceding statement if after trailing ';'). */
export function extractStatementAtCursor(sql: string, cursorOffset: number): string {
  const spans = splitSqlStatementSpans(sql);
  if (spans.length === 0) return '';
  const pos = Math.max(0, Math.min(sql.length, cursorOffset));
  for (const sp of spans) {
    if (pos >= sp.start && pos <= sp.end) return sp.text;
  }
  for (let i = spans.length - 1; i >= 0; i--) {
    if (spans[i].end <= pos) return spans[i].text;
  }
  return spans[0].text;
}

const MAJOR_CLAUSES = new Set([
  'SELECT',
  'FROM',
  'WHERE',
  'HAVING',
  'LIMIT',
  'OFFSET',
  'VALUES',
  'SET',
  'RETURNING',
  'WITH',
  'UNION',
  'INTERSECT',
  'EXCEPT',
  'JOIN',
]);

const TWO_WORD_CLAUSES = new Set([
  'INNER JOIN',
  'LEFT JOIN',
  'RIGHT JOIN',
  'FULL JOIN',
  'CROSS JOIN',
  'OUTER JOIN',
  'GROUP BY',
  'ORDER BY',
  'UNION ALL',
  'INSERT INTO',
  'DELETE FROM',
]);

const INDENT_CLAUSES = new Set(['AND', 'OR', 'ON']);

const UPPER_KEYWORDS = new Set([
  ...MAJOR_CLAUSES,
  ...INDENT_CLAUSES,
  'AS',
  'ASC',
  'DESC',
  'DISTINCT',
  'ALL',
  'IN',
  'IS',
  'NOT',
  'NULL',
  'LIKE',
  'ILIKE',
  'BETWEEN',
  'EXISTS',
  'CASE',
  'WHEN',
  'THEN',
  'ELSE',
  'END',
  'INNER',
  'LEFT',
  'RIGHT',
  'FULL',
  'CROSS',
  'OUTER',
  'GROUP',
  'ORDER',
  'BY',
  'INSERT',
  'INTO',
  'UPDATE',
  'DELETE',
  'CREATE',
  'ALTER',
  'DROP',
  'TABLE',
  'INDEX',
  'VIEW',
  'PRIMARY',
  'KEY',
  'FOREIGN',
  'REFERENCES',
  'DEFAULT',
  'UNIQUE',
  'CONSTRAINT',
  'EXPLAIN',
  'ANALYZE',
  'TRUE',
  'FALSE',
]);

type Tok = { kind: 'word' | 'raw' | 'space' | 'semi' | 'lparen' | 'rparen' | 'comma'; text: string };

function tokenizeSQL(sql: string): Tok[] {
  const toks: Tok[] = [];
  let i = 0;
  while (i < sql.length) {
    const ch = sql[i];
    const next = sql[i + 1] ?? '';

    if (/\s/.test(ch)) {
      while (i < sql.length && /\s/.test(sql[i])) i++;
      toks.push({ kind: 'space', text: ' ' });
      continue;
    }
    if (ch === '-' && next === '-') {
      const start = i;
      while (i < sql.length && sql[i] !== '\n') i++;
      toks.push({ kind: 'raw', text: sql.slice(start, i) });
      continue;
    }
    if (ch === '/' && next === '*') {
      const start = i;
      i += 2;
      while (i < sql.length && !(sql[i] === '*' && sql[i + 1] === '/')) i++;
      i = Math.min(sql.length, i + 2);
      toks.push({ kind: 'raw', text: sql.slice(start, i) });
      continue;
    }
    if (ch === "'" || ch === '"' || ch === '`') {
      const quote = ch;
      const start = i++;
      while (i < sql.length) {
        if (quote === "'" && sql[i] === '\\' && i + 1 < sql.length) {
          i += 2;
          continue;
        }
        if (sql[i] === quote) {
          if (sql[i + 1] === quote) {
            i += 2;
            continue;
          }
          i++;
          break;
        }
        i++;
      }
      toks.push({ kind: 'raw', text: sql.slice(start, i) });
      continue;
    }
    if (ch === '$') {
      const tag = matchDollarTag(sql, i);
      if (tag) {
        const start = i;
        const endIdx = sql.indexOf(tag, i + tag.length);
        i = endIdx >= 0 ? endIdx + tag.length : sql.length;
        toks.push({ kind: 'raw', text: sql.slice(start, i) });
        continue;
      }
    }
    if (ch === ';') {
      toks.push({ kind: 'semi', text: ';' });
      i++;
      continue;
    }
    if (ch === '(') {
      toks.push({ kind: 'lparen', text: '(' });
      i++;
      continue;
    }
    if (ch === ')') {
      toks.push({ kind: 'rparen', text: ')' });
      i++;
      continue;
    }
    if (ch === ',') {
      toks.push({ kind: 'comma', text: ',' });
      i++;
      continue;
    }
    if (/[A-Za-z_]/.test(ch)) {
      const start = i;
      while (i < sql.length && /[A-Za-z0-9_]/.test(sql[i])) i++;
      toks.push({ kind: 'word', text: sql.slice(start, i) });
      continue;
    }
    const start = i;
    while (i < sql.length && !/[\s'"`();,A-Za-z_$-]/.test(sql[i]) && !(sql[i] === '/' && sql[i + 1] === '*')) i++;
    if (i === start) i++;
    toks.push({ kind: 'raw', text: sql.slice(start, i) });
  }
  return toks;
}

/** Lightweight SQL formatter (Shift+Alt+F): uppercases keywords and formats major top-level clauses. */
export function formatSQL(sql: string): string {
  const trimmed = sql.trim();
  if (!trimmed) return '';
  const toks = tokenizeSQL(trimmed).filter((t) => t.kind !== 'space');
  let out = '';
  let depth = 0;

  const appendSpaceIfNeeded = () => {
    if (out.length > 0 && !out.endsWith(' ') && !out.endsWith('\n') && !out.endsWith('(')) {
      out += ' ';
    }
  };

  for (let i = 0; i < toks.length; i++) {
    const tok = toks[i];
    if (tok.kind === 'lparen') {
      if (out.length > 0 && !out.endsWith(' ') && !out.endsWith('\n') && !out.endsWith('(')) {
        const prev = toks[i - 1];
        if (prev?.kind === 'word' && UPPER_KEYWORDS.has(prev.text.toUpperCase())) out += ' ';
      }
      out += '(';
      depth++;
      continue;
    }
    if (tok.kind === 'rparen') {
      depth = Math.max(0, depth - 1);
      out = out.replace(/[ \t]+$/, '');
      out += ')';
      continue;
    }
    if (tok.kind === 'comma') {
      out = out.replace(/[ \t]+$/, '');
      out += ', ';
      continue;
    }
    if (tok.kind === 'semi') {
      out = out.replace(/[ \t]+$/, '');
      out += i < toks.length - 1 ? ';\n\n' : ';';
      depth = 0;
      continue;
    }
    if (tok.kind === 'word') {
      const up = tok.text.toUpperCase();
      const next = toks[i + 1];
      const pair = next?.kind === 'word' ? `${up} ${next.text.toUpperCase()}` : '';
      if (depth === 0 && pair && TWO_WORD_CLAUSES.has(pair)) {
        if (out.length > 0 && !out.endsWith('\n')) out = out.replace(/[ \t]+$/, '') + '\n';
        out += pair;
        i++;
        continue;
      }
      if (depth === 0 && MAJOR_CLAUSES.has(up)) {
        if (out.length > 0 && !out.endsWith('\n')) out = out.replace(/[ \t]+$/, '') + '\n';
        out += up;
        continue;
      }
      if (depth === 0 && INDENT_CLAUSES.has(up)) {
        if (out.length > 0 && !out.endsWith('\n')) out = out.replace(/[ \t]+$/, '') + '\n  ';
        out += up;
        continue;
      }
      appendSpaceIfNeeded();
      out += UPPER_KEYWORDS.has(up) ? up : tok.text;
      continue;
    }
    if (tok.text.startsWith('--')) {
      if (out.length > 0 && !out.endsWith('\n')) out += ' ';
      out += tok.text + '\n';
      continue;
    }
    appendSpaceIfNeeded();
    out += tok.text;
  }

  return out.replace(/[ \t]+\n/g, '\n').trim();
}

function scanSqlParams(sql: string, onParam: (name: string) => string | undefined): string {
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
    } else if (mode === 'block') {
      const end = ch === '*' && next === '/';
      out += end ? '*/' : ch;
      i += end ? 2 : 1;
      if (end) mode = '';
    } else if (dollarTag) {
      const end = ch === '$' && sql.startsWith(dollarTag, i);
      out += end ? dollarTag : ch;
      i += end ? dollarTag.length : 1;
      if (end) dollarTag = '';
    } else if (quote) {
      const esc = (quote === "'" && ch === '\\' && next) || (ch === quote && next === quote);
      if (esc) {
        out += ch + next;
        i += 2;
      } else {
        if (ch === quote) quote = '';
        out += ch;
        i++;
      }
    } else if (ch === '-' && next === '-') {
      mode = 'line';
      out += '--';
      i += 2;
    } else if (ch === '/' && next === '*') {
      mode = 'block';
      out += '/*';
      i += 2;
    } else if (ch === "'" || ch === '"' || ch === '`') {
      quote = ch;
      out += ch;
      i++;
    } else if (ch === '$') {
      dollarTag = matchDollarTag(sql, i);
      out += dollarTag || ch;
      i += dollarTag ? dollarTag.length : 1;
    } else if (ch === ':' && next === ':') {
      let j = i;
      while (j < n && sql[j] === ':') j++;
      out += sql.slice(i, j);
      i = j;
    } else if (ch === ':' && (i === 0 || !/[A-Za-z0-9_:]/.test(sql[i - 1])) && /[A-Za-z_]/.test(next)) {
      let j = i + 2;
      while (j < n && /[A-Za-z0-9_]/.test(sql[j])) j++;
      out += onParam(sql.slice(i + 1, j)) ?? sql.slice(i, j);
      i = j;
    } else {
      out += ch;
      i++;
    }
  }
  return out;
}

function formatSqlParamLiteral(raw: string): string {
  const t = raw.trim();
  if (t === '') return "''";
  if (/^null$/i.test(t)) return 'NULL';
  if (/^(true|false)$/i.test(t)) return t.toUpperCase();
  return /^-?\d+(?:\.\d+)?$/.test(t) ? t : `'${raw.replace(/'/g, "''")}'`;
}

/** Extracts unique `:name` placeholders, ignoring strings, comments, dollar quotes, and `::type` casts. */
export function extractNamedParams(sql: string): string[] {
  const seen = new Set<string>();
  scanSqlParams(sql, (name) => (seen.add(name), undefined));
  return [...seen];
}

/** Substitutes `:name` placeholders outside strings, comments, dollar quotes, and `::type` casts. */
export function substituteNamedParams(sql: string, params: Record<string, string>): string {
  return scanSqlParams(sql, (name) =>
    Object.prototype.hasOwnProperty.call(params, name) ? formatSqlParamLiteral(params[name]) : undefined,
  );
}
