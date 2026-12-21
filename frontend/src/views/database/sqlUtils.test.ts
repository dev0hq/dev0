import assert from 'node:assert/strict';
import test from 'node:test';
import { extractStatementAtCursor, formatSQL, splitSqlStatementSpans } from './sqlUtils.ts';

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
