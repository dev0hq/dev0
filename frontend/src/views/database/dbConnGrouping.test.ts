import assert from 'node:assert/strict';
import test from 'node:test';
import type { DBConnection } from '../../lib/types.ts';
import {
  buildConnGroupTree,
  extractUniqueFolders,
  filterConnections,
  normalizeFolderPath,
  UNGROUPED_FOLDER_KEY,
} from './dbConnGrouping.ts';

const mk = (o: Partial<DBConnection>): DBConnection => ({
  id: o.id ?? 'c1',
  label: o.label ?? 'conn',
  engine: o.engine ?? 'postgres',
  host: o.host ?? '127.0.0.1',
  port: o.port ?? 5432,
  username: o.username ?? 'postgres',
  databaseName: o.databaseName ?? 'app',
  filePath: o.filePath ?? '',
  secretRef: o.secretRef ?? '',
  sshHostId: o.sshHostId ?? '',
  env: o.env ?? 'local',
  folder: o.folder ?? '',
  readOnly: o.readOnly ?? false,
});

const ids = (arr: { id: string }[]) => arr.map((x) => x.id);
const labels = (arr: { label: string }[]) => arr.map((x) => x.label);

test('normalizeFolderPath collapses backslashes, slashes, and whitespace', () => {
  assert.equal(normalizeFolderPath('  Clients \\\\ Acme /  Prod / '), 'Clients/Acme/Prod');
  assert.equal(normalizeFolderPath('///   \\\\\\'), '');
  assert.equal(normalizeFolderPath(undefined), '');
});

test('extractUniqueFolders returns sorted unique normalized paths', () => {
  const conns = [
    mk({ id: '1', folder: 'Work\\Prod' }),
    mk({ id: '2', folder: '  work / prod  ' }),
    mk({ id: '3', folder: 'Clients/Acme' }),
    mk({ id: '4', folder: '   ' }),
    mk({ id: '5', folder: 'Archive/2025' }),
  ];
  assert.deepEqual(extractUniqueFolders(conns), ['Archive/2025', 'Clients/Acme', 'Work/Prod']);
});

test('buildConnGroupTree flat mode keeps input order and handles empty', () => {
  assert.deepEqual(buildConnGroupTree([], 'flat'), []);
  const tree = buildConnGroupTree([mk({ id: 'b', label: 'Z' }), mk({ id: 'a', label: 'A' })], 'flat');
  assert.equal(tree.length, 1);
  assert.equal(tree[0].label, '');
  assert.equal(tree[0].totalCount, 2);
  assert.deepEqual(ids(tree[0].conns), ['b', 'a']);
});

test('buildConnGroupTree env mode orders production, staging, local', () => {
  const conns = [
    mk({ id: '1', label: 'Dev DB', env: 'local' }),
    mk({ id: '2', label: 'Prod DB', env: 'production' }),
    mk({ id: '3', label: 'Custom Env', env: 'sandbox' }),
  ];
  const tree = buildConnGroupTree(conns, 'env');
  assert.deepEqual(
    tree.map((n) => n.env),
    ['production', 'local'],
  );
  assert.equal(tree[0].label, 'Production');
  assert.deepEqual(labels(tree[1].conns), ['Custom Env', 'Dev DB']);
});

test('buildConnGroupTree folder mode nests normalized paths and places ungrouped last', () => {
  const conns = [
    mk({ id: '1', label: 'Core DB', folder: 'Work\\Prod\\Core' }),
    mk({ id: '2', label: 'Replica', folder: ' work / prod / core ' }),
    mk({ id: '3', label: 'Admin', folder: 'Work/Prod' }),
    mk({ id: '4', label: 'Single', folder: 'Analytics' }),
    mk({ id: '5', label: 'Scratch', folder: '' }),
  ];
  const tree = buildConnGroupTree(conns, 'folder');
  assert.deepEqual(labels(tree), ['Analytics', 'Work', 'Ungrouped']);
  assert.equal(tree[0].totalCount, 1);
  const prod = tree[1].children[0];
  assert.equal(tree[1].totalCount, 3);
  assert.equal(prod.depth, 1);
  assert.deepEqual(labels(prod.conns), ['Admin']);
  assert.equal(prod.children[0].label, 'Core');
  assert.equal(prod.children[0].depth, 2);
  assert.equal(prod.children[0].totalCount, 2);
  assert.equal(tree[2].key, UNGROUPED_FOLDER_KEY);
  assert.deepEqual(labels(tree[2].conns), ['Scratch']);
});

test('buildConnGroupTree folder mode omits header when no folders exist', () => {
  const tree = buildConnGroupTree([mk({ id: '1', label: 'B' }), mk({ id: '2', label: 'A' })], 'folder');
  assert.equal(tree.length, 1);
  assert.equal(tree[0].label, '');
  assert.deepEqual(labels(tree[0].conns), ['A', 'B']);
});

test('filterConnections matches label, folder, engine, host, database, and SSH bastion', () => {
  const ssh = new Map([['ssh-1', 'prod-bastion']]);
  const conns = [
    mk({
      id: '1',
      label: 'Primary',
      folder: 'Clients\\Acme\\Prod',
      engine: 'mysql',
      host: '10.0.1.5',
      databaseName: 'orders_db',
      sshHostId: 'ssh-1',
    }),
    mk({ id: '2', label: 'Local SQLite', engine: 'sqlite', host: '', databaseName: 'cache' }),
  ];
  for (const [q, id] of [
    ['primary', '1'],
    ['acme/prod', '1'],
    ['sqlite', '2'],
    ['10.0.1.5', '1'],
    ['orders_db', '1'],
    ['bastion', '1'],
  ]) {
    assert.deepEqual(ids(filterConnections(conns, q, ssh)), [id]);
  }
  assert.equal(filterConnections(conns, '   ', ssh).length, 2);
});
