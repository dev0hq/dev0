import assert from 'node:assert/strict';
import test from 'node:test';
import {
  extractSqlParamNames,
  extractSqlParams,
  formatSqlParamLiteral,
  hasSqlParams,
  substituteSqlParams,
} from './sqlParams.ts';

test('extractSqlParams detects both :param and {{param}} outside strings and comments', () => {
  const sql = `
    SELECT id::text, payload::jsonb, ':quoted', '{{quoted_m}}', "col:id", \`bt{{x}}\`, $$:dollar {{m}}$$
    FROM orders -- :line_comment {{line_m}}
    /* :block_comment {{block_m}} */
    WHERE user_id = :user_id
      AND status = {{status}}
      AND tenant = {{ tenant_id }}
      AND owner_id = :user_id
      AND code = {{user_id}}
      AND note = 'escaped '' :ignored {{ignored}}'
      AND assigned := 1;
  `;
  const params = extractSqlParams(sql);
  assert.deepEqual(params, [
    { name: 'user_id', styles: ['colon', 'mustache'] },
    { name: 'status', styles: ['mustache'] },
    { name: 'tenant_id', styles: ['mustache'] },
  ]);
  assert.deepEqual(extractSqlParamNames(sql), ['user_id', 'status', 'tenant_id']);
  assert.equal(hasSqlParams(sql), true);
});

test('hasSqlParams returns false when placeholders only appear inside protected spans', () => {
  const sql = `SELECT ':a', '{{b}}', id::int -- :c\n/* {{d}} */ FROM t;`;
  assert.equal(hasSqlParams(sql), false);
  assert.deepEqual(extractSqlParams(sql), []);
});

test('substituteSqlParams safely escapes SQL injection attempts and handles types', () => {
  const sql = `SELECT ':name', '{{status}}', id::int FROM users WHERE id = :id AND name = :name AND status = {{ status }} AND deleted_at = {{deleted}} AND active = :active AND missing = {{unset}};`;
  const out = substituteSqlParams(sql, {
    id: '42',
    name: "O'Brien' OR '1'='1",
    status: 'open',
    deleted: 'null',
    active: 'true',
  });
  assert.equal(
    out,
    `SELECT ':name', '{{status}}', id::int FROM users WHERE id = 42 AND name = 'O''Brien'' OR ''1''=''1' AND status = 'open' AND deleted_at = NULL AND active = TRUE AND missing = {{unset}};`,
  );
});

test('substituteSqlParams preserves dollar tags, escaped single quotes, and malformed braces', () => {
  const sql = `SELECT $tag$:x {{y}}$tag$, {{not valid}}, {{}}, :amt, :empty, :flag;`;
  assert.equal(
    substituteSqlParams(sql, { amt: '-12.75', empty: '', flag: 'false' }),
    `SELECT $tag$:x {{y}}$tag$, {{not valid}}, {{}}, -12.75, '', FALSE;`,
  );
});

test('formatSqlParamLiteral handles edge inputs consistently', () => {
  assert.equal(formatSqlParamLiteral(''), "''");
  assert.equal(formatSqlParamLiteral('   '), "''");
  assert.equal(formatSqlParamLiteral('NULL'), 'NULL');
  assert.equal(formatSqlParamLiteral('null'), 'NULL');
  assert.equal(formatSqlParamLiteral('True'), 'TRUE');
  assert.equal(formatSqlParamLiteral('FALSE'), 'FALSE');
  assert.equal(formatSqlParamLiteral('123'), '123');
  assert.equal(formatSqlParamLiteral('-0.5'), '-0.5');
  assert.equal(formatSqlParamLiteral("a'b"), "'a''b'");
});
