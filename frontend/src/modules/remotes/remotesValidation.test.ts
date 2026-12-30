import assert from 'node:assert/strict';
import { register } from 'node:module';
import test from 'node:test';

const invokeUrl = new URL('../../lib/invoke.ts', import.meta.url).href;
const prodEnvUrl = new URL('../../lib/prodEnv.ts', import.meta.url).href;
const bindingUrl = `data:text/javascript,${encodeURIComponent('export {};')}`;
const loaderSrc = `
export async function resolve(specifier, context, nextResolve) {
  if (specifier === '../../lib/invoke') {
    return { url: ${JSON.stringify(invokeUrl)}, shortCircuit: true };
  }
  if (specifier === '../../lib/prodEnv') {
    return { url: ${JSON.stringify(prodEnvUrl)}, shortCircuit: true };
  }
  if (specifier.includes('/bindings/')) {
    return { url: ${JSON.stringify(bindingUrl)}, shortCircuit: true };
  }
  return nextResolve(specifier, context);
}
`;
register(`data:text/javascript,${encodeURIComponent(loaderSrc)}`);

const { validateTunnelsLocal } = await import('./api.ts');

test('validateTunnelsLocal normalizes blank bindAddr and remoteHost to 127.0.0.1', () => {
  const res = validateTunnelsLocal(
    [{ name: ' pg ', bindAddr: '', localPort: 5432, remoteHost: '', remotePort: 5432 }],
    'dev',
    false,
  );
  assert.equal(res.valid, true);
  assert.equal(res.requiresProdConfirm, false);
  assert.deepEqual(res.errors, []);
  assert.deepEqual(res.normalized, [
    { name: 'pg', bindAddr: '127.0.0.1', localPort: 5432, remoteHost: '127.0.0.1', remotePort: 5432 },
  ]);
});

test('validateTunnelsLocal rejects non-loopback bind addresses', () => {
  const res = validateTunnelsLocal(
    [
      { name: 'bad1', bindAddr: '0.0.0.0', localPort: 8080, remoteHost: '127.0.0.1', remotePort: 80 },
      { name: 'bad2', bindAddr: '10.0.0.5', localPort: 8081, remoteHost: '127.0.0.1', remotePort: 81 },
    ],
    'dev',
    false,
  );
  assert.equal(res.valid, false);
  assert.equal(res.errors.length, 2);
  assert.match(res.errors[0], /loopback-only/);
  assert.match(res.errors[1], /loopback-only/);
});

test('validateTunnelsLocal rejects invalid local and remote ports', () => {
  const res = validateTunnelsLocal(
    [
      { name: 'p0', bindAddr: '127.0.0.1', localPort: 0, remoteHost: '127.0.0.1', remotePort: 80 },
      { name: 'pHigh', bindAddr: '127.0.0.1', localPort: 5432, remoteHost: '127.0.0.1', remotePort: 65536 },
      { name: 'pFloat', bindAddr: '127.0.0.1', localPort: 80.5, remoteHost: '127.0.0.1', remotePort: 80 },
    ],
    'dev',
    false,
  );
  assert.equal(res.valid, false);
  assert.equal(res.errors.length, 3);
  assert.match(res.errors[0], /local port 0/);
  assert.match(res.errors[1], /remote port 65536/);
  assert.match(res.errors[2], /local port 80\.5/);
});

test('validateTunnelsLocal detects conflicts across localhost, blank, and 127.0.0.1', () => {
  const res = validateTunnelsLocal(
    [
      { name: 'a', bindAddr: 'localhost', localPort: 5432, remoteHost: '127.0.0.1', remotePort: 5432 },
      { name: 'b', bindAddr: '', localPort: 5432, remoteHost: '127.0.0.1', remotePort: 5433 },
    ],
    'dev',
    false,
  );
  assert.equal(res.valid, false);
  assert.equal(res.conflicts.length, 1);
  assert.match(res.conflicts[0], /127\.0\.0\.1:5432 conflicts/);
});

test('validateTunnelsLocal allows identical ports on distinct loopback families', () => {
  const res = validateTunnelsLocal(
    [
      { name: 'v4', bindAddr: '127.0.0.1', localPort: 5432, remoteHost: '127.0.0.1', remotePort: 5432 },
      { name: 'v6', bindAddr: '[::1]', localPort: 5432, remoteHost: '::1', remotePort: 5432 },
    ],
    'dev',
    false,
  );
  assert.equal(res.valid, true);
  assert.deepEqual(res.conflicts, []);
});

test('validateTunnelsLocal blocks production environments until confirmProd is true', () => {
  const blocked = validateTunnelsLocal([], 'production', false);
  assert.equal(blocked.valid, false);
  assert.equal(blocked.requiresProdConfirm, true);
  assert.match(blocked.errors[0], /confirmProd=true/);

  const confirmed = validateTunnelsLocal([], 'production', true);
  assert.equal(confirmed.valid, true);
  assert.equal(confirmed.requiresProdConfirm, false);
  assert.deepEqual(confirmed.errors, []);
});

test('validateTunnelsLocal accepts empty tunnel list on non-prod env', () => {
  const res = validateTunnelsLocal([], 'staging', false);
  assert.equal(res.valid, true);
  assert.equal(res.normalized.length, 0);
  assert.equal(res.requiresProdConfirm, false);
});

test('validateTunnelsLocal combines tunnel conflict and prod confirm errors', () => {
  const res = validateTunnelsLocal(
    [
      { name: 'a', bindAddr: '127.0.0.1', localPort: 3306, remoteHost: '127.0.0.1', remotePort: 3306 },
      { name: 'b', bindAddr: '127.0.0.1', localPort: 3306, remoteHost: '127.0.0.1', remotePort: 3307 },
    ],
    'live-eu',
    false,
  );
  assert.equal(res.valid, false);
  assert.equal(res.conflicts.length, 1);
  assert.equal(res.requiresProdConfirm, true);
  assert.equal(res.errors.length, 2);
});
