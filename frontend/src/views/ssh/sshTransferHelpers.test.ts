import assert from 'node:assert/strict';
import test from 'node:test';
import {
  clearTerminalTransfers,
  formatBytesCompact,
  formatTransferEta,
  formatTransferSpeed,
  parentLocalDir,
  sanitizeDownloadName,
  summarizeTransferQueue,
  toggleSelectedPath,
  upsertSftpTransfer,
} from './sshTransferHelpers.ts';

test('sanitizeDownloadName handles invalid Windows chars and reserved names', () => {
  assert.equal(sanitizeDownloadName('app:2026*?.log'), 'app_2026__.log');
  assert.equal(sanitizeDownloadName('CON'), '_CON');
  assert.equal(sanitizeDownloadName('nul.txt'), '_nul.txt');
  assert.equal(sanitizeDownloadName('trailing. . '), 'trailing');
  assert.equal(sanitizeDownloadName('/var/log/nginx/error.log'), 'error.log');
  assert.equal(sanitizeDownloadName('..'), 'download');
});

test('parentLocalDir handles Windows and POSIX paths', () => {
  assert.equal(parentLocalDir('C:\\Users\\dev\\Downloads\\file.zip'), 'C:\\Users\\dev\\Downloads');
  assert.equal(parentLocalDir('C:\\file.zip'), 'C:\\');
  assert.equal(parentLocalDir('/tmp/backups/db.sql'), '/tmp/backups');
  assert.equal(parentLocalDir('/db.sql'), '/');
});

test('formatting helpers compute size, speed, and ETA', () => {
  assert.equal(formatBytesCompact(0), '0 B');
  assert.equal(formatBytesCompact(2048), '2.0 KB');
  assert.equal(formatBytesCompact(5 * 1024 * 1024), '5.0 MB');
  assert.equal(formatTransferSpeed(1024 * 1024), '1.0 MB/s');
  assert.equal(formatTransferEta(500, 1000, 100), '~5s left');
  assert.equal(formatTransferEta(0, 1200, 10), '~2m left');
  assert.equal(formatTransferEta(1000, 1000, 100), '');
});

test('upsertSftpTransfer keeps active transfers and caps recent terminal entries', () => {
  let list = upsertSftpTransfer([], {
    transferId: 'a',
    hostId: 'h1',
    direction: 'download',
    remotePath: '/a',
    localPath: '/tmp/a',
    fileName: 'a',
    bytesDone: 10,
    totalBytes: 100,
    percent: 10,
    bytesPerSecond: 10,
    status: 'running',
  });
  for (const id of ['d1', 'd2', 'd3', 'd4']) {
    list = upsertSftpTransfer(list, {
      transferId: id,
      hostId: 'h1',
      direction: 'download',
      remotePath: `/${id}`,
      localPath: `/tmp/${id}`,
      fileName: id,
      bytesDone: 100,
      totalBytes: 100,
      percent: 100,
      bytesPerSecond: 100,
      status: 'completed',
    });
  }
  assert.equal(list.length, 4);
  assert.equal(list[0].transferId, 'a');
  assert.deepEqual(
    list.slice(1).map((t) => t.transferId),
    ['d4', 'd3', 'd2'],
  );
});

test('queue helpers summarize, clear finished transfers, and toggle selection', () => {
  const base = {
    hostId: 'h1',
    direction: 'download' as const,
    remotePath: '/f',
    localPath: '/tmp/f',
    fileName: 'f',
    bytesDone: 0,
    totalBytes: 100,
    percent: 0,
    bytesPerSecond: 0,
  };
  const queue = [
    { ...base, transferId: '1', status: 'running' },
    { ...base, transferId: '2', status: 'queued' },
    { ...base, transferId: '3', status: 'completed' },
    { ...base, transferId: '4', status: 'error' },
  ];
  assert.deepEqual(summarizeTransferQueue(queue), {
    total: 4,
    active: 1,
    queued: 1,
    completed: 1,
    failed: 1,
    terminal: 2,
  });
  assert.deepEqual(
    clearTerminalTransfers(queue).map((t) => t.transferId),
    ['1', '2'],
  );
  assert.deepEqual(toggleSelectedPath(['/a'], '/b'), ['/a', '/b']);
  assert.deepEqual(toggleSelectedPath(['/a', '/b'], '/a'), ['/b']);
});
