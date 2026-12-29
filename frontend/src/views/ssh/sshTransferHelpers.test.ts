import assert from 'node:assert/strict';
import test from 'node:test';
import {
  formatBytesCompact,
  formatTransferEta,
  formatTransferSpeed,
  parentLocalDir,
  sanitizeDownloadName,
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
