import assert from 'node:assert/strict';
import test from 'node:test';
import type { TableFullSchema } from '../../lib/types.ts';
import {
  buildAlterOps,
  buildCreateColumnSpecs,
  buildCreateExtraOps,
  countPendingChanges,
  createDraftFromSchema,
  createEmptyDraft,
  filterExecutableStatements,
  getTypeSuggestions,
  newColumnDraft,
  validateDraft,
} from './tableDesignerState.svelte.ts';

const sampleSchema = (engine = 'mysql'): TableFullSchema => ({
  engine,
  database: 'app',
  table: 'users',
  createSql: 'CREATE TABLE `users` (`id` bigint NOT NULL PRIMARY KEY);',
  tableEngine: 'InnoDB',
  collation: 'utf8mb4_unicode_ci',
  comment: 'Account records',
  columns: [
    { name: 'id', type: 'bigint', nullable: false, primaryKey: true, autoIncrement: true, default: '' },
    { name: 'email', type: 'varchar(255)', nullable: false, primaryKey: false, unique: true, default: '' },
    { name: 'status', type: 'varchar(32)', nullable: true, primaryKey: false, default: "'active'" },
  ],
  indexes: [
    { name: 'PRIMARY', columns: ['id'], unique: true, primary: true },
    { name: 'idx_users_email', columns: ['email'], unique: true, primary: false },
  ],
  foreignKeys: [{ fromTable: 'users', fromColumn: 'org_id', toTable: 'orgs', toColumn: 'id' }],
  triggers: [],
});

test('getTypeSuggestions returns engine-specific datatypes', () => {
  assert.ok(getTypeSuggestions('mysql').includes('DATETIME'));
  assert.ok(getTypeSuggestions('postgres').includes('TIMESTAMPTZ'));
  assert.ok(getTypeSuggestions('postgres').includes('JSONB'));
  assert.ok(getTypeSuggestions('sqlite').includes('INTEGER'));
  assert.ok(!getTypeSuggestions('sqlite').includes('JSONB'));
});

test('create mode builds ColumnSpecInput[] and extra ops while skipping blank columns', () => {
  const draft = createEmptyDraft('postgres', 'posts');
  draft.columns.push(
    { ...newColumnDraft('postgres', 'c2'), name: 'title', type: 'TEXT', nullable: false },
    { ...newColumnDraft('postgres', 'c3'), name: '   ', type: 'TEXT' },
  );
  draft.indexes.push({ key: 'i1', name: 'idx_posts_title', columns: ['title'], unique: false, primary: false });
  draft.fks.push({
    key: 'f1',
    constraintName: '',
    fromColumn: 'user_id',
    toTable: 'users',
    toColumn: 'id',
    onUpdate: '',
    onDelete: 'CASCADE',
  });
  draft.comment = 'Blog posts';

  const specs = buildCreateColumnSpecs(draft);
  assert.deepEqual(
    specs.map((s) => s.name),
    ['id', 'title'],
  );
  assert.equal(specs[0].primaryKey, true);
  assert.equal(specs[0].nullable, false);
  const extra = buildCreateExtraOps(draft);
  assert.deepEqual(
    extra.map((op) => op.kind),
    ['AddIndex', 'AddForeignKey', 'SetTableComment'],
  );
  assert.equal(extra[1].constraintName, 'fk_posts_user_id');
  assert.equal(countPendingChanges(null, draft), 5);
});

test('alter mode returns zero ops when draft matches initial schema', () => {
  const schema = sampleSchema();
  const draft = createDraftFromSchema(schema);
  assert.deepEqual(buildAlterOps(schema, draft), []);
  assert.equal(countPendingChanges(schema, draft), 0);
});

test('alter mode diffs add, rename, drop, retype, nullability, and default column ops', () => {
  const schema = sampleSchema('mysql');
  const draft = createDraftFromSchema(schema);
  draft.columns = draft.columns.filter((c) => c.name !== 'status');
  const email = draft.columns.find((c) => c.origName === 'email')!;
  email.name = 'email_address';
  email.type = 'varchar(320)';
  email.nullable = true;
  email.defaultValue = "'unknown'";
  draft.columns.push({ ...newColumnDraft('mysql', 'new-bio'), name: 'bio', type: 'text' });

  const ops = buildAlterOps(schema, draft);
  assert.deepEqual(
    ops.map((o) => o.kind),
    ['DropColumn', 'RenameColumn', 'AlterColumnType', 'AlterColumnNullability', 'AlterColumnDefault', 'AddColumn'],
  );
  assert.equal(ops[0].columnName, 'status');
  assert.equal(ops[1].newColumnName, 'email_address');
  assert.equal(ops[2].newType, 'varchar(320)');
  assert.equal(ops[3].nullable, true);
  assert.equal(ops[3].newType, 'varchar(320)');
  assert.equal(ops[4].defaultValue, "'unknown'");
  assert.equal(ops[5].column.name, 'bio');
});

test('alter mode diffs index, fk, comment, and rename table (ordered last)', () => {
  const schema = sampleSchema('postgres');
  const draft = createDraftFromSchema(schema);
  draft.indexes = draft.indexes.filter((i) => i.name !== 'idx_users_email');
  draft.indexes.push({ key: 'i-new', name: 'idx_users_status', columns: ['status'], unique: false, primary: false });
  draft.fks = [
    {
      key: 'fk-new',
      constraintName: 'fk_users_tenant_id',
      fromColumn: 'tenant_id',
      toTable: 'tenants',
      toColumn: 'id',
      onUpdate: 'NO ACTION',
      onDelete: 'SET NULL',
    },
  ];
  draft.comment = 'Updated comment';
  draft.tableName = 'accounts';

  const ops = buildAlterOps(schema, draft);
  assert.deepEqual(
    ops.map((o) => o.kind),
    ['DropIndex', 'AddIndex', 'DropForeignKey', 'AddForeignKey', 'SetTableComment', 'RenameTable'],
  );
  assert.equal(ops[0].indexName, 'idx_users_email');
  assert.equal(ops[2].constraintName, 'fk_users_org_id');
  assert.equal(ops[5].newTableName, 'accounts');
});

test('validateDraft and filterExecutableStatements catch invalid drafts and comment-only SQL', () => {
  const draft = createEmptyDraft('sqlite', '');
  draft.columns.push({ ...draft.columns[0], key: 'dup', origName: undefined });
  draft.indexes.push({ key: 'i1', name: 'idx_bad', columns: [], unique: false, primary: false });
  draft.fks.push({
    key: 'f1',
    constraintName: 'fk_bad',
    fromColumn: 'user_id',
    toTable: '',
    toColumn: 'id',
    onUpdate: '',
    onDelete: '',
  });
  const errors = validateDraft(draft);
  assert.ok(errors.some((e) => e.includes('Table name')));
  assert.ok(errors.some((e) => e.includes('Duplicate column')));
  assert.ok(errors.some((e) => e.includes('idx_bad')));
  assert.ok(errors.some((e) => e.includes('fk_bad')));

  const filtered = filterExecutableStatements([
    '-- Advisory SQLite note.',
    'ALTER TABLE "users" ADD COLUMN "bio" TEXT;',
  ]);
  assert.equal(filtered.advisoryCount, 1);
  assert.deepEqual(filtered.executable, ['ALTER TABLE "users" ADD COLUMN "bio" TEXT;']);
});
