import assert from 'node:assert/strict';
import test from 'node:test';
import { buildDbToolbarMenuItems } from './dbToolbarMenu.ts';

const baseOpts = {
  active: null,
  activeTable: '',
  importingSQL: false,
  dumping: false,
  pluginCount: 0,
  pluginDbOpen: false,
  onNewConn: () => {},
  onNewDatabase: () => {},
  onNewTable: () => {},
  onOpenDdl: () => {},
  onOpenDesigner: () => {},
  onTogglePluginDb: () => {},
  onExportSQL: () => {},
  onImportSQL: () => {},
  onSnapshot: () => {},
  onRefresh: () => {},
};

test('buildDbToolbarMenuItems disables mutations without an active connection', () => {
  const items = buildDbToolbarMenuItems(baseOpts);
  assert.equal(items.find((i) => i.id === 'new-db')?.disabled, true);
  assert.equal(items.find((i) => i.id === 'new-table')?.disabled, true);
  assert.equal(items.find((i) => i.id === 'export-sql')?.disabled, true);
  assert.equal(
    items.some((i) => i.id === 'plugin-db'),
    false,
  );
});

test('buildDbToolbarMenuItems disables new-db for sqlite and readOnly connections', () => {
  const sqlite = buildDbToolbarMenuItems({
    ...baseOpts,
    active: {
      id: 'c1',
      label: 'Local SQLite',
      engine: 'sqlite',
      env: 'local',
      host: '',
      port: 0,
      database: 'a.db',
      readOnly: false,
    },
  });
  assert.equal(sqlite.find((i) => i.id === 'new-db')?.disabled, true);
  assert.equal(sqlite.find((i) => i.id === 'new-table')?.disabled, false);

  const ro = buildDbToolbarMenuItems({
    ...baseOpts,
    active: {
      id: 'c2',
      label: 'RO PG',
      engine: 'postgres',
      env: 'local',
      host: '127.0.0.1',
      port: 5432,
      database: 'app',
      readOnly: true,
    },
  });
  assert.equal(ro.find((i) => i.id === 'new-db')?.disabled, true);
  assert.equal(ro.find((i) => i.id === 'import-sql')?.disabled, true);
});

test('buildDbToolbarMenuItems switches DDL item label based on activeTable', () => {
  const active = {
    id: 'c2',
    label: 'PG',
    engine: 'postgres',
    env: 'local',
    host: '127.0.0.1',
    port: 5432,
    database: 'app',
    readOnly: false,
  };
  const noTbl = buildDbToolbarMenuItems({ ...baseOpts, active, activeTable: '' });
  assert.equal(noTbl.find((i) => i.id === 'table-ddl')?.label, 'DDL SQL designer…');
  const withTbl = buildDbToolbarMenuItems({ ...baseOpts, active, activeTable: 'users' });
  assert.equal(withTbl.find((i) => i.id === 'table-ddl')?.label, 'Inspect table DDL…');
});

test('buildDbToolbarMenuItems renders plugin drawer toggle when plugins exist', () => {
  const closed = buildDbToolbarMenuItems({ ...baseOpts, pluginCount: 2, pluginDbOpen: false });
  assert.equal(closed.find((i) => i.id === 'plugin-db')?.label, 'Plugins (2)');
  const open = buildDbToolbarMenuItems({ ...baseOpts, pluginCount: 2, pluginDbOpen: true });
  assert.equal(open.find((i) => i.id === 'plugin-db')?.label, 'Hide Plugins drawer');
});

test('buildDbToolbarMenuItems reflects busy importing and dumping states', () => {
  const active = {
    id: 'c2',
    label: 'PG',
    engine: 'postgres',
    env: 'local',
    host: '127.0.0.1',
    port: 5432,
    database: 'app',
    readOnly: false,
  };
  const items = buildDbToolbarMenuItems({ ...baseOpts, active, importingSQL: true, dumping: true });
  assert.equal(items.find((i) => i.id === 'import-sql')?.label, 'Importing…');
  assert.equal(items.find((i) => i.id === 'import-sql')?.disabled, true);
  assert.equal(items.find((i) => i.id === 'snapshot')?.label, 'Saving…');
  assert.equal(items.find((i) => i.id === 'snapshot')?.disabled, true);
});
