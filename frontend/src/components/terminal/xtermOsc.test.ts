import assert from 'node:assert/strict';
import test from 'node:test';
import { parseOsc133Marker, parseOsc7Cwd, registerTerminalOscHandlers } from './xtermOsc.ts';

test('parseOsc7Cwd handles empty and malformed inputs', () => {
  assert.equal(parseOsc7Cwd(''), null);
  assert.equal(parseOsc7Cwd('   '), null);
  assert.equal(parseOsc7Cwd('file://host-without-slash'), null);
});

test('parseOsc7Cwd normalizes Windows and POSIX paths with trailing slashes', () => {
  assert.deepEqual(parseOsc7Cwd('file://DEVBOX/C:/Users/dev/project///'), {
    path: 'C:\\Users\\dev\\project',
    basename: 'project',
  });
  assert.deepEqual(parseOsc7Cwd('C:/work/app/'), {
    path: 'C:\\work\\app',
    basename: 'app',
  });
  assert.deepEqual(parseOsc7Cwd('file://localhost/'), {
    path: '/',
    basename: '/',
  });
  assert.deepEqual(parseOsc7Cwd('file://host/C:/'), {
    path: 'C:\\',
    basename: 'C:',
  });
});

test('parseOsc7Cwd preserves malformed percent encoding gracefully', () => {
  assert.deepEqual(parseOsc7Cwd('file://localhost/tmp/bad%ZZdir'), {
    path: '/tmp/bad%ZZdir',
    basename: 'bad%ZZdir',
  });
});

test('parseOsc133Marker covers A/B/C/D variants and unknown codes', () => {
  assert.equal(parseOsc133Marker(''), null);
  assert.equal(parseOsc133Marker('Z'), null);
  assert.deepEqual(parseOsc133Marker('a'), { kind: 'prompt-start', state: 'idle', exitCode: null });
  assert.deepEqual(parseOsc133Marker('B'), { kind: 'command-start', state: 'idle', exitCode: null });
  assert.deepEqual(parseOsc133Marker('c;k=s'), { kind: 'command-exec', state: 'running', exitCode: null });
  assert.deepEqual(parseOsc133Marker('D'), { kind: 'command-end', state: 'ok', exitCode: null });
  assert.deepEqual(parseOsc133Marker('D;'), { kind: 'command-end', state: 'ok', exitCode: null });
  assert.deepEqual(parseOsc133Marker('D;0'), { kind: 'command-end', state: 'ok', exitCode: 0 });
  assert.deepEqual(parseOsc133Marker('D;2;aid=1'), { kind: 'command-end', state: 'err', exitCode: 2 });
  assert.deepEqual(parseOsc133Marker('D;notanumber'), { kind: 'command-end', state: 'ok', exitCode: null });
});

test('registerTerminalOscHandlers dispatches callbacks and disposes cleanly', () => {
  const registered = new Map<number, (data: string) => boolean>();
  const disposed: number[] = [];
  const fakeTerm = {
    parser: {
      registerOscHandler(code: number, cb: (data: string) => boolean) {
        registered.set(code, cb);
        return {
          dispose() {
            disposed.push(code);
          },
        };
      },
    },
  };
  const cwds: Array<[string, string]> = [];
  const states: Array<[string, number | null]> = [];
  const dispose = registerTerminalOscHandlers(fakeTerm as never, {
    onCwdChange: (p, b) => cwds.push([p, b]),
    onCommandState: (s, c) => states.push([s, c]),
  });

  assert.equal(registered.get(7)?.('file://host/home/dev/repo'), true);
  assert.equal(registered.get(7)?.(''), true);
  assert.equal(registered.get(133)?.('C'), true);
  assert.equal(registered.get(133)?.('D;1'), true);
  assert.equal(registered.get(133)?.('unknown'), true);

  assert.deepEqual(cwds, [['/home/dev/repo', 'repo']]);
  assert.deepEqual(states, [
    ['running', null],
    ['err', 1],
  ]);

  dispose();
  assert.deepEqual(disposed, [7, 133]);
});

test('parseOsc7Cwd accepts raw POSIX and Windows paths without file:// scheme', () => {
  assert.deepEqual(parseOsc7Cwd('/opt/app/current'), { path: '/opt/app/current', basename: 'current' });
  assert.deepEqual(parseOsc7Cwd('D:\\projects\\dev0\\'), { path: 'D:\\projects\\dev0', basename: 'dev0' });
});

test('parseOsc7Cwd decodes UTF-8 percent-encoded directory names', () => {
  assert.deepEqual(parseOsc7Cwd('file://host/home/dev/caf%C3%A9%20app'), {
    path: '/home/dev/café app',
    basename: 'café app',
  });
});

test('parseOsc133Marker handles negative and large exit codes', () => {
  assert.deepEqual(parseOsc133Marker('D;137'), { kind: 'command-end', state: 'err', exitCode: 137 });
  assert.deepEqual(parseOsc133Marker('D;-1'), { kind: 'command-end', state: 'err', exitCode: -1 });
});
