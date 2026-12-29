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

const { remotesApi } = await import('./api.ts');

test('remotesApi preview saveRemote normalizes fields and listRemotes sorts by name', async () => {
  delete (globalThis as Record<string, unknown>).window;
  const savedB = await remotesApi.saveRemote({
    id: ' box-b ',
    name: ' Beta ',
    host: ' BETA.TEST ',
    port: 22,
    user: ' deploy ',
    env: 'dev',
    supervisor: 'SYSTEMD',
    services: ['worker', 'nginx', 'worker', ''],
    tunnels: [{ name: 'db', bindAddr: '', localPort: 5432, remoteHost: '', remotePort: 5432 }],
  } as never);
  await remotesApi.saveRemote({
    id: 'box-a',
    name: 'Alpha',
    host: 'alpha.test',
    port: 22,
    user: 'ubuntu',
    env: 'dev',
    supervisor: 'systemd',
    services: ['api'],
    tunnels: [],
  } as never);

  assert.equal(savedB.id, 'box-b');
  assert.equal(savedB.host, 'beta.test');
  assert.equal(savedB.supervisor, 'systemd');
  assert.deepEqual(savedB.services, ['nginx', 'worker']);
  assert.equal(savedB.tunnels[0].bindAddr, '127.0.0.1');

  const list = await remotesApi.listRemotes();
  assert.deepEqual(
    list.map((b) => b.name),
    ['Alpha', 'Beta'],
  );
});

test('remotesApi preview listRemotesWithTrust reports untrusted devboxes initially', async () => {
  const items = await remotesApi.listRemotesWithTrust();
  const alpha = items.find((i) => i.devbox.id === 'box-a');
  assert.ok(alpha);
  assert.equal(alpha.trust.trusted, false);
  assert.match(alpha.trust.currentSha256 ?? '', /^[a-f0-9]{64}$/);
  assert.match(alpha.trust.reason ?? '', /not yet trusted/);
});

test('remotesApi preview trustRemote unlocks checkRemoteStatus', async () => {
  const rec = await remotesApi.trustRemote('box-a');
  assert.equal(rec.id, 'box-a');
  assert.match(rec.specSha256, /^[a-f0-9]{64}$/);

  const report = await remotesApi.checkRemoteStatus('box-a');
  assert.equal(report.trust.trusted, true);
  assert.equal(report.services.length, 1);
  assert.equal(report.services[0].name, 'api');
});

test('remotesApi preview detects canonical spec drift after saveRemote update', async () => {
  await remotesApi.saveRemote({
    id: 'box-a',
    name: 'Alpha',
    host: 'alpha-v2.test',
    port: 22,
    user: 'ubuntu',
    env: 'dev',
    supervisor: 'systemd',
    services: ['api'],
    tunnels: [],
  } as never);

  const items = await remotesApi.listRemotesWithTrust();
  const alpha = items.find((i) => i.devbox.id === 'box-a');
  assert.ok(alpha);
  assert.equal(alpha.trust.trusted, false);
  assert.match(alpha.trust.reason ?? '', /drift detected/);
  await assert.rejects(() => remotesApi.checkRemoteStatus('box-a'), /drift detected/);
});

test('remotesApi preview revokeRemoteTrust revokes previously approved box', async () => {
  await remotesApi.trustRemote('box-b');
  await remotesApi.revokeRemoteTrust('box-b');
  await assert.rejects(() => remotesApi.checkRemoteStatus('box-b'), /not yet trusted/);
});

test('remotesApi preview validateRemoteTunnels validates saved tunnels and rejects missing ids', async () => {
  const res = await remotesApi.validateRemoteTunnels('box-b', false);
  assert.equal(res.valid, true);
  assert.equal(res.normalized.length, 1);
  await assert.rejects(async () => remotesApi.validateRemoteTunnels('missing-id', false), /not found/);
});

test('remotesApi preview deleteRemote cleans up devbox and trust records', async () => {
  await remotesApi.deleteRemote('box-a');
  await remotesApi.deleteRemote('box-b');
  assert.deepEqual(await remotesApi.listRemotes(), []);
  assert.deepEqual(await remotesApi.listSSHHosts(), []);
  assert.deepEqual(await remotesApi.listRemoteLogStreams(), []);
  assert.deepEqual(await remotesApi.listActiveTunneledEndpoints(), []);
  assert.deepEqual(await remotesApi.autoStartRemoteTunnels(), []);
  assert.deepEqual(await remotesApi.syncWorkspaceRemotes(), { synced: [], skipped: [], errors: [] });
});
