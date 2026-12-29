import assert from 'node:assert/strict';
import test from 'node:test';
import {
  MAX_OUTPUT_BYTES,
  baseFolderName,
  defaultTitle,
  dotTone,
  formatOutputPreview,
  ptySessionId,
  stripHistoryOutputs,
} from './terminalHelpers.ts';

test('ptySessionId prefers daemonSessionId when attached', () => {
  assert.equal(
    ptySessionId({
      id: 't1',
      title: 'S',
      workDir: '.',
      shell: 'pwsh',
      status: 'connected',
      seq: 3,
      daemonSessionId: 'd-99',
    }),
    'd-99',
  );
  assert.equal(
    ptySessionId({ id: 't1', title: 'S', workDir: '.', shell: 'pwsh', status: 'connected', seq: 3 }),
    't1-3',
  );
});

test('formatOutputPreview truncates payloads beyond 64 KiB', () => {
  assert.equal(formatOutputPreview('short'), 'short');
  const huge = 'x'.repeat(MAX_OUTPUT_BYTES + 20);
  const out = formatOutputPreview(huge);
  assert.ok(out.startsWith('x'.repeat(16)));
  assert.match(out, /output truncated at 64 KiB/);
});

test('stripHistoryOutputs clears output fields immutably', () => {
  const input = [{ command: 'ls', workDir: '.', exitCode: 0, output: 'big', durationMs: 1, timestamp: 't' }];
  const stripped = stripHistoryOutputs(input);
  assert.equal(stripped[0]?.output, '');
  assert.equal(input[0]?.output, 'big');
});

test('baseFolderName and defaultTitle handle windows and posix paths', () => {
  assert.equal(baseFolderName(''), '');
  assert.equal(baseFolderName('.'), '');
  assert.equal(baseFolderName('D:\\Go\\dev0\\'), 'dev0');
  assert.equal(baseFolderName('/home/user/proj/'), 'proj');
  assert.equal(defaultTitle('', 4), 'Shell 4');
  assert.equal(defaultTitle('D:\\Go\\dev0', 4), 'dev0');
});

test('dotTone maps tab status and OSC 133 command state accurately', () => {
  assert.equal(dotTone({ status: 'error' }), 'err');
  assert.equal(dotTone({ status: 'connecting' }), 'warn');
  assert.equal(dotTone({ status: 'closed' }), 'off');
  assert.equal(dotTone({ status: 'connected', commandState: 'running' }), 'warn');
  assert.equal(dotTone({ status: 'connected', commandState: 'err' }), 'err');
  assert.equal(dotTone({ status: 'connected', commandState: 'ok' }), 'ok');
});
