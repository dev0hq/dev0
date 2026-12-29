import assert from 'node:assert/strict';
import test from 'node:test';
import { buildRowMenuItems, isValidHTTPSURL, sparklinePoints } from './serviceTableHelpers.ts';

test('isValidHTTPSURL accepts https URLs and rejects http/javascript/invalid', () => {
  assert.equal(isValidHTTPSURL('https://dev0.sh/releases'), true);
  assert.equal(isValidHTTPSURL('http://dev0.sh'), false);
  assert.equal(isValidHTTPSURL('javascript:alert(1)'), false);
  assert.equal(isValidHTTPSURL('not a url'), false);
});

test('sparklinePoints returns empty string for fewer than 2 samples', () => {
  assert.equal(sparklinePoints(undefined), '');
  assert.equal(sparklinePoints([]), '');
  assert.equal(sparklinePoints([10]), '');
});

test('sparklinePoints generates bounded SVG polyline coordinates', () => {
  const pts = sparklinePoints([0, 50, 100]);
  const pairs = pts.split(' ');
  assert.equal(pairs.length, 3);
  assert.equal(pairs[0], '0.0,13.0');
  assert.equal(pairs[2], '52.0,1.0');
});

test('buildRowMenuItems shows install and mailpit actions when applicable', () => {
  const noop = () => {};
  const items = buildRowMenuItems(
    {
      id: 'mailpit',
      name: 'Mailpit',
      category: 'mail',
      status: 'missing',
      port: 0,
      pid: 0,
      binaryPath: '',
      installed: false,
    },
    undefined,
    0,
    {
      busy: '',
      onOpenInstall: noop,
      onOpenMailpit: noop,
      onOpenPortEdit: noop,
      onCopyAddress: noop,
      onAssignFreePort: noop,
      onRequestKill: noop,
    },
  );
  assert.ok(items.some((i) => i.id === 'install'));
  assert.ok(items.some((i) => i.id === 'mailpit'));
  assert.equal(
    items.some((i) => i.id === 'copy-addr'),
    false,
  );
});

test('buildRowMenuItems adds conflict actions and guards isSelf PID kill', () => {
  const noop = () => {};
  const deps = {
    busy: '',
    onOpenInstall: noop,
    onOpenMailpit: noop,
    onOpenPortEdit: noop,
    onCopyAddress: noop,
    onAssignFreePort: noop,
    onRequestKill: noop,
  };
  const selfConflict = buildRowMenuItems(
    {
      id: 'nginx',
      name: 'Nginx',
      category: 'web',
      status: 'conflict',
      port: 80,
      pid: 0,
      binaryPath: '',
      installed: true,
    },
    { pid: 100, name: 'dev0', isSelf: true },
    80,
    deps,
  );
  assert.ok(selfConflict.some((i) => i.id === 'free-port'));
  assert.equal(
    selfConflict.some((i) => i.id === 'kill-pid'),
    false,
  );

  const otherConflict = buildRowMenuItems(
    {
      id: 'nginx',
      name: 'Nginx',
      category: 'web',
      status: 'conflict',
      port: 80,
      pid: 0,
      binaryPath: '',
      installed: true,
    },
    { pid: 222, name: 'httpd', isSelf: false },
    80,
    deps,
  );
  assert.equal(otherConflict.find((i) => i.id === 'kill-pid')?.label, 'Stop PID 222');
});

test('buildRowMenuItems disables actions while busy', () => {
  const noop = () => {};
  const items = buildRowMenuItems(
    {
      id: 'redis',
      name: 'Redis',
      category: 'cache',
      status: 'missing',
      port: 6379,
      pid: 0,
      binaryPath: '',
      installed: false,
    },
    undefined,
    6379,
    {
      busy: 'redis',
      onOpenInstall: noop,
      onOpenMailpit: noop,
      onOpenPortEdit: noop,
      onCopyAddress: noop,
      onAssignFreePort: noop,
      onRequestKill: noop,
    },
  );
  assert.equal(items.find((i) => i.id === 'install')?.disabled, true);
  assert.equal(items.find((i) => i.id === 'edit-port')?.disabled, true);
});
