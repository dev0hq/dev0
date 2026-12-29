import assert from 'node:assert/strict';
import test from 'node:test';
import { connTone, envGuardItems, fileIconKind, formatSftpSize } from './sshDrawerHelpers.ts';

test('connTone maps SSH states to UI tone tokens', () => {
  assert.equal(connTone('connected'), 'ok');
  assert.equal(connTone('connecting'), 'warn');
  assert.equal(connTone('error'), 'err');
  assert.equal(connTone('disconnected'), 'idle');
});

test('envGuardItems exposes confirm-prod default option', () => {
  assert.equal(envGuardItems.length, 2);
  assert.equal(envGuardItems[0]?.value, 'confirm-prod');
});

test('fileIconKind classifies directories and dot/settings files', () => {
  assert.equal(fileIconKind({ name: 'src', path: '/src', isDir: true, size: 0, modTime: '' }), 'folder');
  assert.equal(
    fileIconKind({ name: '.env.production', path: '/.env.production', isDir: false, size: 10, modTime: '' }),
    'settings',
  );
  assert.equal(
    fileIconKind({ name: '.htaccess', path: '/.htaccess', isDir: false, size: 10, modTime: '' }),
    'settings',
  );
  assert.equal(
    fileIconKind({ name: 'config.yaml', path: '/config.yaml', isDir: false, size: 10, modTime: '' }),
    'settings',
  );
});

test('fileIconKind classifies code, db, image, archive, doc, and generic files', () => {
  const mk = (name: string) => ({ name, path: `/${name}`, isDir: false, size: 1, modTime: '' });
  assert.equal(fileIconKind(mk('server.go')), 'code');
  assert.equal(fileIconKind(mk('schema.sql')), 'database');
  assert.equal(fileIconKind(mk('logo.webp')), 'image');
  assert.equal(fileIconKind(mk('dump.tar.gz')), 'archive');
  assert.equal(fileIconKind(mk('README.md')), 'doc');
  assert.equal(fileIconKind(mk('binary.dat')), 'file');
});

test('formatSftpSize formats B, KB, and MB accurately', () => {
  assert.equal(formatSftpSize(0), '0 B');
  assert.equal(formatSftpSize(512), '512 B');
  assert.equal(formatSftpSize(2048), '2.0 KB');
  assert.equal(formatSftpSize(5 * 1024 * 1024), '5.0 MB');
});

test('fileIconKind is case-insensitive on extensions', () => {
  assert.equal(fileIconKind({ name: 'PHOTO.PNG', path: '/PHOTO.PNG', isDir: false, size: 1, modTime: '' }), 'image');
  assert.equal(
    fileIconKind({ name: 'DUMP.SQLITE3', path: '/DUMP.SQLITE3', isDir: false, size: 1, modTime: '' }),
    'database',
  );
});
