import assert from 'node:assert/strict';
import test from 'node:test';
import { FRAME_CTRL, FRAME_DATA, encodeFrame, findBufferMatches, stripControlSeqs } from './xtermHelpers.ts';

test('encodeFrame prepends tag byte without mutating payload', () => {
  const payload = new Uint8Array([1, 2, 3]);
  const dataFrame = encodeFrame(FRAME_DATA, payload);
  assert.deepEqual([...dataFrame], [0x00, 1, 2, 3]);
  const ctrlFrame = encodeFrame(FRAME_CTRL, payload);
  assert.deepEqual([...ctrlFrame], [0x01, 1, 2, 3]);
});

test('stripControlSeqs removes ANSI colors, OSC titles, DCS, and C0 controls', () => {
  const raw = '\x1b]0;Window Title\x07\x1b[32mOK\x1b[0m\x1bPignored\x1b\\!\r\n\t';
  assert.equal(stripControlSeqs(raw), 'OK!');
});

test('stripControlSeqs leaves plain printable text untouched', () => {
  assert.equal(stripControlSeqs('dev0 v10.0.0 ready'), 'dev0 v10.0.0 ready');
});

test('findBufferMatches performs case-insensitive scan across active lines', () => {
  const lines = ['Booting dev0d', 'Listening on pipe', 'ERROR: timeout', 'error recovered'];
  const mockTerm = {
    buffer: {
      active: {
        length: lines.length,
        getLine: (i: number) => ({ translateToString: () => lines[i] ?? '' }),
      },
    },
  } as unknown as Parameters<typeof findBufferMatches>[0];

  assert.deepEqual(findBufferMatches(mockTerm, ''), []);
  assert.deepEqual(findBufferMatches(mockTerm, '   '), []);
  assert.deepEqual(findBufferMatches(mockTerm, 'ERROR'), [2, 3]);
  assert.deepEqual(findBufferMatches(mockTerm, 'missing'), []);
});

test('encodeFrame handles empty payload', () => {
  assert.deepEqual([...encodeFrame(FRAME_CTRL, new Uint8Array([]))], [FRAME_CTRL]);
});
