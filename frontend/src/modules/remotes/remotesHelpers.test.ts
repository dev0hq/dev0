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

const {
  DEVBOX_ID_RE,
  SERVICE_NAME_RE,
  canonicalSpec,
  canonicalTunnels,
  computeSpecSha256,
  isLoopbackBind,
  isProdEnv,
  shortSha,
} = await import('./api.ts');

test('DEVBOX_ID_RE enforces valid identifier shape and 64-char max length', () => {
  assert.equal(DEVBOX_ID_RE.test('a'), true);
  assert.equal(DEVBOX_ID_RE.test('devbox-01.us_east'), true);
  assert.equal(DEVBOX_ID_RE.test('a'.repeat(64)), true);
  assert.equal(DEVBOX_ID_RE.test('a'.repeat(65)), false);
  assert.equal(DEVBOX_ID_RE.test('-leading'), false);
  assert.equal(DEVBOX_ID_RE.test('has space'), false);
  assert.equal(DEVBOX_ID_RE.test(''), false);
});

test('SERVICE_NAME_RE allows systemd unit syntax and rejects malformed names', () => {
  assert.equal(SERVICE_NAME_RE.test('nginx.service'), true);
  assert.equal(SERVICE_NAME_RE.test('php-fpm@8.4'), true);
  assert.equal(SERVICE_NAME_RE.test('app:worker_1'), true);
  assert.equal(SERVICE_NAME_RE.test('a'.repeat(128)), true);
  assert.equal(SERVICE_NAME_RE.test('a'.repeat(129)), false);
  assert.equal(SERVICE_NAME_RE.test('.hidden'), false);
  assert.equal(SERVICE_NAME_RE.test('svc; rm -rf /'), false);
});

test('shortSha handles missing, short, and full 64-char hashes', () => {
  assert.equal(shortSha(undefined), '—');
  assert.equal(shortSha(''), '—');
  assert.equal(shortSha('0123456789abcdef'), '0123456789abcdef');
  assert.equal(shortSha('0123456789abcdef00001234'), '0123456789ab…1234');
});

test('isLoopbackBind accepts only valid loopback addresses', () => {
  assert.equal(isLoopbackBind(undefined), true);
  assert.equal(isLoopbackBind(''), true);
  assert.equal(isLoopbackBind('localhost'), true);
  assert.equal(isLoopbackBind('127.0.0.1'), true);
  assert.equal(isLoopbackBind('127.10.20.30'), true);
  assert.equal(isLoopbackBind('::1'), true);
  assert.equal(isLoopbackBind('[::1]'), true);

  assert.equal(isLoopbackBind('0.0.0.0'), false);
  assert.equal(isLoopbackBind('192.168.1.10'), false);
  assert.equal(isLoopbackBind('127.999.0.1'), false);
  assert.equal(isLoopbackBind('example.com'), false);
});

test('canonicalTunnels defaults hosts and sorts tunnels deterministically', () => {
  assert.equal(canonicalTunnels([]), '');
  const a = canonicalTunnels([
    { name: 'db', bindAddr: '', localPort: 5432, remoteHost: '', remotePort: 5432 },
    { name: 'redis', bindAddr: '::1', localPort: 6379, remoteHost: '10.0.0.2', remotePort: 6379 },
  ]);
  const b = canonicalTunnels([
    { name: 'redis-alt', bindAddr: '::1', localPort: 6379, remoteHost: '10.0.0.2', remotePort: 6379 },
    { name: 'db-alt', bindAddr: '127.0.0.1', localPort: 5432, remoteHost: '127.0.0.1', remotePort: 5432 },
  ]);
  assert.equal(a, b);
  assert.equal(a, '127.0.0.1:5432->127.0.0.1:5432,::1:6379->10.0.0.2:6379');
});

test('canonicalSpec normalizes casing, trims whitespace, deduplicates services, and defaults supervisor', () => {
  const spec = canonicalSpec({
    id: 'box-1',
    name: 'Box',
    host: '  DEV.Example.COM ',
    port: 22,
    user: ' deploy ',
    supervisor: undefined,
    services: [' worker ', 'nginx', 'worker', ''],
    tunnels: [],
  } as never);
  assert.equal(spec, 'v4:::dev.example.com:22:deploy:systemd:nginx,worker:');
});

test('computeSpecSha256 is stable across service ordering and sensitive to host/fingerprint drift', async () => {
  const base = {
    id: 'box-1',
    name: 'Box',
    sshHostId: 'ssh-1',
    sshHostFingerprint: 'SHA256:abc',
    host: 'dev.example.com',
    port: 22,
    user: 'deploy',
    supervisor: 'systemd',
    services: ['nginx', 'worker'],
    tunnels: [],
  } as never;
  const reordered = { ...(base as Record<string, unknown>), services: ['worker', 'nginx', 'worker'] } as never;
  const drifted = { ...(base as Record<string, unknown>), sshHostFingerprint: 'SHA256:xyz' } as never;

  const shaBase = await computeSpecSha256(base);
  const shaReordered = await computeSpecSha256(reordered);
  const shaDrifted = await computeSpecSha256(drifted);

  assert.match(shaBase, /^[a-f0-9]{64}$/);
  assert.equal(shaBase, shaReordered);
  assert.notEqual(shaBase, shaDrifted);
});

test('isProdEnv re-export classifies production environments consistently', () => {
  assert.equal(isProdEnv('prod'), true);
  assert.equal(isProdEnv('production-eu'), true);
  assert.equal(isProdEnv('staging'), false);
  assert.equal(isProdEnv('dev'), false);
});
