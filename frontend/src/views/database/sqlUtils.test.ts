import assert from 'node:assert/strict';
import test from 'node:test';
import {
  extractNamedParams,
  extractStatementAtCursor,
  formatSQL,
  SQL_SNIPPETS,
  splitSqlStatementSpans,
  substituteNamedParams,
} from './sqlUtils.ts';

test('splitSqlStatementSpans ignores semicolons inside quotes and comments', () => {
  const sql = `SELECT 'a;b' AS x; -- comment ; ignored\nSELECT "c;d" FROM t;`;
  const spans = splitSqlStatementSpans(sql);
  assert.equal(spans.length, 2);
  assert.equal(spans[0].text, `SELECT 'a;b' AS x`);
  assert.ok(spans[1].text.includes(`SELECT "c;d" FROM t`));
});

test('extractStatementAtCursor picks the statement containing the caret', () => {
  const sql = `SELECT * FROM users;\nSELECT * FROM orders WHERE total > 10;\nSELECT 1;`;
  assert.equal(extractStatementAtCursor(sql, 5), 'SELECT * FROM users');
  assert.equal(extractStatementAtCursor(sql, 30), 'SELECT * FROM orders WHERE total > 10');
  assert.equal(extractStatementAtCursor(sql, sql.length), 'SELECT 1');
});

test('formatSQL formats major clauses while preserving string literals', () => {
  const formatted = formatSQL(
    `select id, name from users where status = 'select from where' and active = true order by id desc limit 20;`,
  );
  assert.equal(
    formatted,
    [
      'SELECT id, name',
      'FROM users',
      "WHERE status = 'select from where'",
      '  AND active = TRUE',
      'ORDER BY id DESC',
      'LIMIT 20;',
    ].join('\n'),
  );
});

test('SQL_SNIPPETS exposes the core HeidiSQL query templates', () => {
  const labels = SQL_SNIPPETS.map((s) => s.label);
  for (const required of ['SELECT', 'LEFT JOIN', 'CTE', 'UPSERT', 'CREATE INDEX']) {
    assert.ok(labels.includes(required), `missing snippet ${required}`);
  }
});

test('extractNamedParams finds unique params and ignores quotes, comments, and ::type casts', () => {
  const sql = `
    SELECT id::text, payload::jsonb, 'not :quoted', "col:ident", \`bt:name\`, $$:dollar$$
    FROM users -- :line_comment
    /* :block_comment */
    WHERE id = :user_id
      AND org_id = :org_id
      AND parent_id = :user_id
      AND note = 'escaped '' :ignored'
      AND meta = 'foo:bar'
      AND url = 'https://example.com'
      AND tag := 'x'
      AND updated_at::timestamp > :since;
  `;
  assert.deepEqual(extractNamedParams(sql), ['user_id', 'org_id', 'since']);
});

test('substituteNamedParams safely replaces literals and skips protected spans', () => {
  const sql = `SELECT ':name' AS lit, id::int FROM users -- :name\nWHERE id = :id AND id2 = :id_list AND name = :name AND active = :active AND deleted_at = :deleted AND missing = :unknown;`;
  const out = substituteNamedParams(sql, {
    id: '42',
    id_list: '99',
    name: "O'Brien",
    active: 'true',
    deleted: 'null',
  });
  assert.equal(
    out,
    `SELECT ':name' AS lit, id::int FROM users -- :name\nWHERE id = 42 AND id2 = 99 AND name = 'O''Brien' AND active = TRUE AND deleted_at = NULL AND missing = :unknown;`,
  );
});

test('substituteNamedParams handles empty string and negative decimals and dollar tags', () => {
  const sql = `SELECT $tag$:x$tag$, :empty, :amt, :flag;`;
  assert.equal(
    substituteNamedParams(sql, { empty: '', amt: '-12.5', flag: 'FALSE' }),
    `SELECT $tag$:x$tag$, '', -12.5, FALSE;`,
  );
});
