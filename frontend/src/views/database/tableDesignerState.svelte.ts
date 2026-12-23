import type { ForeignKeyEdge, IndexInfo, TableFullSchema } from '../../lib/types';
import type { ColumnSpecInput, TableAlterOpInput } from '../../modules/database/api';

export type DesignerMode = 'alter' | 'create';
export type DesignerEngine = 'mysql' | 'postgres' | 'sqlite';

export interface DesignerColumnDraft {
  key: string;
  origName?: string;
  name: string;
  type: string;
  nullable: boolean;
  primaryKey: boolean;
  autoIncrement: boolean;
  unique: boolean;
  defaultValue: string;
  comment: string;
  collation: string;
  extra: string;
}

export interface DesignerIndexDraft {
  key: string;
  origName?: string;
  name: string;
  columns: string[];
  unique: boolean;
  primary: boolean;
}

export interface DesignerFkDraft {
  key: string;
  origKey?: string;
  constraintName: string;
  fromColumn: string;
  toTable: string;
  toColumn: string;
  onUpdate: string;
  onDelete: string;
}

export interface DesignerDraft {
  mode: DesignerMode;
  engine: DesignerEngine;
  initialTable: string;
  tableName: string;
  comment: string;
  tableEngine: string;
  collation: string;
  autoIncrement: string;
  columns: DesignerColumnDraft[];
  indexes: DesignerIndexDraft[];
  fks: DesignerFkDraft[];
}

export const FK_ACTION_OPTIONS: readonly string[] = ['', 'NO ACTION', 'RESTRICT', 'CASCADE', 'SET NULL', 'SET DEFAULT'];

const TYPE_SUGGESTIONS: Record<DesignerEngine, string[]> = {
  mysql: [
    'INT',
    'BIGINT',
    'SMALLINT',
    'TINYINT(1)',
    'DECIMAL(10, 2)',
    'FLOAT',
    'DOUBLE',
    'VARCHAR(255)',
    'VARCHAR(64)',
    'CHAR(36)',
    'TEXT',
    'MEDIUMTEXT',
    'LONGTEXT',
    'BOOLEAN',
    'DATE',
    'TIME',
    'DATETIME',
    'TIMESTAMP',
    'JSON',
    'BLOB',
    'VARBINARY(255)',
  ],
  postgres: [
    'BIGSERIAL',
    'SERIAL',
    'INTEGER',
    'BIGINT',
    'SMALLINT',
    'NUMERIC(10, 2)',
    'DOUBLE PRECISION',
    'REAL',
    'VARCHAR(255)',
    'VARCHAR(64)',
    'CHAR(36)',
    'TEXT',
    'BOOLEAN',
    'DATE',
    'TIME',
    'TIMESTAMP',
    'TIMESTAMPTZ',
    'UUID',
    'JSON',
    'JSONB',
    'BYTEA',
  ],
  sqlite: ['INTEGER', 'TEXT', 'REAL', 'NUMERIC', 'BLOB', 'BOOLEAN', 'DATETIME', 'VARCHAR(255)'],
};

const EMPTY_COL: ColumnSpecInput = { name: '', type: '', nullable: true, primaryKey: false };
let localSeq = 1;
const nextKey = (prefix: string): string => `${prefix}-${++localSeq}`;

export function normalizeDesignerEngine(raw: string): DesignerEngine {
  const low = raw.trim().toLowerCase();
  if (low === 'mysql' || low === 'postgres' || low === 'sqlite') return low;
  return low === 'postgresql' || low === 'pg' ? 'postgres' : 'sqlite';
}

export const getTypeSuggestions = (engine: string): string[] => TYPE_SUGGESTIONS[normalizeDesignerEngine(engine)];
export const defaultFkConstraintName = (table: string, fromColumn: string): string =>
  `fk_${table.trim().replaceAll('.', '_')}_${fromColumn.trim()}`;

const fkSig = (fk: { fromColumn: string; toTable: string; toColumn: string }): string =>
  `${fk.fromColumn.trim()}->${fk.toTable.trim()}.${fk.toColumn.trim()}`;
const normCols = (cols: string[] | undefined): string[] => (cols ?? []).map((c) => c.trim()).filter(Boolean);
const colsEqual = (a: string[], b: string[]): boolean => a.length === b.length && a.every((c, i) => c === b[i]);

export function newColumnDraft(engine: DesignerEngine, key?: string): DesignerColumnDraft {
  return {
    key: key ?? nextKey('col'),
    name: '',
    type: engine === 'mysql' ? 'VARCHAR(255)' : 'TEXT',
    nullable: true,
    primaryKey: false,
    autoIncrement: false,
    unique: false,
    defaultValue: '',
    comment: '',
    collation: '',
    extra: '',
  };
}

export function newIndexDraft(tableName: string, columns: string[] = [], key?: string): DesignerIndexDraft {
  const cleanTbl = tableName.trim().replaceAll('.', '_') || 'tbl';
  return {
    key: key ?? nextKey('idx'),
    name: `idx_${cleanTbl}_${columns.length > 0 ? columns.join('_') : 'col'}`,
    columns: [...columns],
    unique: false,
    primary: false,
  };
}

export function newFkDraft(tableName: string, fromColumn = '', key?: string): DesignerFkDraft {
  return {
    key: key ?? nextKey('fk'),
    constraintName: fromColumn ? defaultFkConstraintName(tableName, fromColumn) : '',
    fromColumn,
    toTable: '',
    toColumn: 'id',
    onUpdate: '',
    onDelete: '',
  };
}

export function createEmptyDraft(engineRaw: string, tableName = 'new_table'): DesignerDraft {
  const engine = normalizeDesignerEngine(engineRaw);
  const idType = engine === 'mysql' ? 'BIGINT UNSIGNED' : engine === 'postgres' ? 'BIGSERIAL' : 'INTEGER';
  return {
    mode: 'create',
    engine,
    initialTable: '',
    tableName,
    comment: '',
    tableEngine: engine === 'mysql' ? 'InnoDB' : '',
    collation: '',
    autoIncrement: '',
    columns: [
      {
        ...newColumnDraft(engine),
        name: 'id',
        type: idType,
        nullable: false,
        primaryKey: true,
        autoIncrement: engine !== 'postgres',
      },
    ],
    indexes: [],
    fks: [],
  };
}

export function createDraftFromSchema(schema: TableFullSchema): DesignerDraft {
  return {
    mode: 'alter',
    engine: normalizeDesignerEngine(schema.engine),
    initialTable: schema.table,
    tableName: schema.table,
    comment: schema.comment ?? '',
    tableEngine: schema.tableEngine ?? '',
    collation: schema.collation ?? '',
    autoIncrement: schema.autoIncrement ?? '',
    columns: (schema.columns ?? []).map((c, i) => ({
      key: `col-init-${i}-${c.name}`,
      origName: c.name,
      name: c.name,
      type: c.type,
      nullable: c.nullable,
      primaryKey: c.primaryKey,
      autoIncrement: Boolean(c.autoIncrement),
      unique: Boolean(c.unique),
      defaultValue: c.default ?? '',
      comment: c.comment ?? '',
      collation: c.collation ?? '',
      extra: c.extra ?? '',
    })),
    indexes: (schema.indexes ?? []).map((idx: IndexInfo, i) => ({
      key: `idx-init-${i}-${idx.name}`,
      origName: idx.name,
      name: idx.name,
      columns: normCols(idx.columns),
      unique: Boolean(idx.unique),
      primary: Boolean(idx.primary),
    })),
    fks: (schema.foreignKeys ?? []).map((fk: ForeignKeyEdge, i) => {
      const sig = fkSig(fk);
      return {
        key: `fk-init-${i}-${sig}`,
        origKey: sig,
        constraintName: defaultFkConstraintName(schema.table, fk.fromColumn),
        fromColumn: fk.fromColumn,
        toTable: fk.toTable,
        toColumn: fk.toColumn,
        onUpdate: '',
        onDelete: '',
      };
    }),
  };
}

const toSpec = (c: DesignerColumnDraft): ColumnSpecInput => ({
  name: c.name.trim(),
  type: c.type.trim(),
  nullable: c.primaryKey ? false : c.nullable,
  primaryKey: c.primaryKey,
  unique: c.primaryKey ? false : c.unique,
  default: c.defaultValue.trim(),
});

const toAddFkOp = (table: string, fk: DesignerFkDraft): TableAlterOpInput => ({
  kind: 'AddForeignKey',
  column: EMPTY_COL,
  columnName: fk.fromColumn.trim(),
  constraintName: fk.constraintName.trim() || defaultFkConstraintName(table, fk.fromColumn),
  refTable: fk.toTable.trim(),
  refColumn: fk.toColumn.trim(),
  onDelete: fk.onDelete,
  onUpdate: fk.onUpdate,
});

const fkComplete = (fk: DesignerFkDraft): boolean =>
  Boolean(fk.fromColumn.trim() && fk.toTable.trim() && fk.toColumn.trim());

export const buildCreateColumnSpecs = (draft: DesignerDraft): ColumnSpecInput[] =>
  draft.columns.filter((c) => c.name.trim() !== '' && c.type.trim() !== '').map(toSpec);

export function buildCreateExtraOps(draft: DesignerDraft): TableAlterOpInput[] {
  const ops: TableAlterOpInput[] = [];
  for (const idx of draft.indexes) {
    const cols = normCols(idx.columns);
    if (idx.name.trim() && cols.length > 0) {
      ops.push({
        kind: 'AddIndex',
        column: EMPTY_COL,
        indexName: idx.name.trim(),
        indexCols: cols,
        unique: idx.unique,
      });
    }
  }
  for (const fk of draft.fks) {
    if (fkComplete(fk)) ops.push(toAddFkOp(draft.tableName, fk));
  }
  if (draft.comment.trim() && draft.engine !== 'sqlite') {
    ops.push({ kind: 'SetTableComment', column: EMPTY_COL, tableComment: draft.comment.trim() });
  }
  return ops;
}

export function buildAlterOps(initial: TableFullSchema | null, draft: DesignerDraft): TableAlterOpInput[] {
  if (!initial || draft.mode !== 'alter') return [];
  const ops: TableAlterOpInput[] = [];
  const keptCols = new Set(draft.columns.map((c) => c.origName).filter((n): n is string => Boolean(n)));
  for (const orig of initial.columns ?? []) {
    if (!keptCols.has(orig.name)) ops.push({ kind: 'DropColumn', column: EMPTY_COL, columnName: orig.name });
  }

  const origCols = new Map((initial.columns ?? []).map((c) => [c.name, c]));
  for (const c of draft.columns) {
    const name = c.name.trim();
    const type = c.type.trim();
    if (!name) continue;
    if (!c.origName) {
      if (type) ops.push({ kind: 'AddColumn', column: toSpec(c) });
      continue;
    }
    const orig = origCols.get(c.origName);
    if (!orig) continue;
    let cur = orig.name;
    if (name !== orig.name) {
      ops.push({ kind: 'RenameColumn', column: EMPTY_COL, columnName: orig.name, newColumnName: name });
      cur = name;
    }
    if (type && type !== orig.type.trim()) {
      ops.push({ kind: 'AlterColumnType', column: EMPTY_COL, columnName: cur, newType: type });
    }
    if (c.nullable !== orig.nullable) {
      ops.push({
        kind: 'AlterColumnNullability',
        column: { ...toSpec(c), name: cur },
        columnName: cur,
        newType: type || orig.type.trim(),
        nullable: c.nullable,
      });
    }
    if (c.defaultValue.trim() !== (orig.default ?? '').trim()) {
      ops.push({ kind: 'AlterColumnDefault', column: EMPTY_COL, columnName: cur, defaultValue: c.defaultValue.trim() });
    }
  }

  const draftIdxByOrig = new Map(
    draft.indexes.filter((i) => !i.primary && i.origName).map((i) => [i.origName as string, i]),
  );
  for (const orig of (initial.indexes ?? []).filter((i) => !i.primary)) {
    const cur = draftIdxByOrig.get(orig.name);
    const curCols = cur ? normCols(cur.columns) : [];
    const changed =
      !cur ||
      cur.name.trim() !== orig.name ||
      cur.unique !== Boolean(orig.unique) ||
      !colsEqual(curCols, normCols(orig.columns));
    if (changed) ops.push({ kind: 'DropIndex', column: EMPTY_COL, indexName: orig.name });
    if (cur && changed && cur.name.trim() && curCols.length > 0) {
      ops.push({
        kind: 'AddIndex',
        column: EMPTY_COL,
        indexName: cur.name.trim(),
        indexCols: curCols,
        unique: cur.unique,
      });
    }
  }
  for (const cur of draft.indexes.filter((i) => !i.primary && !i.origName)) {
    const cols = normCols(cur.columns);
    if (cur.name.trim() && cols.length > 0) {
      ops.push({
        kind: 'AddIndex',
        column: EMPTY_COL,
        indexName: cur.name.trim(),
        indexCols: cols,
        unique: cur.unique,
      });
    }
  }

  const draftFkByOrig = new Map(draft.fks.filter((f) => f.origKey).map((f) => [f.origKey as string, f]));
  for (const orig of initial.foreignKeys ?? []) {
    const sig = fkSig(orig);
    const cur = draftFkByOrig.get(sig);
    const changed = !cur || fkSig(cur) !== sig || Boolean(cur.onDelete) || Boolean(cur.onUpdate);
    if (changed) {
      ops.push({
        kind: 'DropForeignKey',
        column: EMPTY_COL,
        constraintName: defaultFkConstraintName(initial.table, orig.fromColumn),
      });
    }
    if (cur && changed && fkComplete(cur)) ops.push(toAddFkOp(initial.table, cur));
  }
  for (const cur of draft.fks.filter((f) => !f.origKey && fkComplete(f))) ops.push(toAddFkOp(initial.table, cur));

  if (draft.comment.trim() !== (initial.comment ?? '').trim()) {
    ops.push({ kind: 'SetTableComment', column: EMPTY_COL, tableComment: draft.comment.trim() });
  }
  if (draft.tableName.trim() && draft.tableName.trim() !== initial.table) {
    ops.push({ kind: 'RenameTable', column: EMPTY_COL, newTableName: draft.tableName.trim() });
  }
  return ops;
}

export const countPendingChanges = (initial: TableFullSchema | null, draft: DesignerDraft): number =>
  draft.mode === 'create'
    ? buildCreateColumnSpecs(draft).length + buildCreateExtraOps(draft).length
    : buildAlterOps(initial, draft).length;

export function validateDraft(draft: DesignerDraft): string[] {
  const errors: string[] = [];
  if (!draft.tableName.trim()) errors.push('Table name is required.');
  const seen = new Set<string>();
  for (const c of draft.columns) {
    const name = c.name.trim();
    if (!name) {
      errors.push('Every column requires a name.');
      continue;
    }
    if (seen.has(name.toLowerCase())) errors.push(`Duplicate column name "${name}".`);
    seen.add(name.toLowerCase());
    if (!c.type.trim()) errors.push(`Column "${name}" requires a data type.`);
  }
  if (draft.mode === 'create' && buildCreateColumnSpecs(draft).length === 0) {
    errors.push('Add at least one valid column to create a table.');
  }
  for (const idx of draft.indexes.filter((i) => !i.primary)) {
    if (!idx.name.trim()) errors.push('Every index requires a name.');
    if (normCols(idx.columns).length === 0)
      errors.push(`Index "${idx.name || '(unnamed)'}" needs at least one column.`);
  }
  for (const fk of draft.fks) {
    if (!fkComplete(fk))
      errors.push(`Foreign key "${fk.constraintName || fk.fromColumn || '(unnamed)'}" is incomplete.`);
  }
  return errors;
}

export function filterExecutableStatements(statements: string[]): { executable: string[]; advisoryCount: number } {
  const executable: string[] = [];
  let advisoryCount = 0;
  for (const raw of statements) {
    const hasSql = raw.split(/\r?\n/).some((line) => line.trim() !== '' && !line.trim().startsWith('--'));
    if (hasSql) executable.push(raw.trim());
    else if (raw.trim() !== '') advisoryCount += 1;
  }
  return { executable, advisoryCount };
}
