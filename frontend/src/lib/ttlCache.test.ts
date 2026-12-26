import assert from 'node:assert/strict';
import test from 'node:test';
import { cachedFetch, getCached, invalidateCache, setCached } from './ttlCache.ts';

test('setCached and getCached expire entries after ttlMs', () => {
  invalidateCache();
  const realNow = Date.now;
  let now = 1_000;
  Date.now = () => now;
  try {
    setCached('k1', { v: 42 }, 500);
    assert.deepEqual(getCached('k1'), { v: 42 });
    now = 1_500;
    assert.deepEqual(getCached('k1'), { v: 42 });
    now = 1_501;
    assert.equal(getCached('k1'), undefined);
  } finally {
    Date.now = realNow;
    invalidateCache();
  }
});

test('cachedFetch deduplicates inflight calls and supports force refresh', async () => {
  invalidateCache();
  let calls = 0;
  const loader = async () => {
    calls++;
    await new Promise((r) => setTimeout(r, 10));
    return calls;
  };
  const [a, b] = await Promise.all([cachedFetch('req:1', 5000, loader), cachedFetch('req:1', 5000, loader)]);
  assert.equal(a, 1);
  assert.equal(b, 1);
  assert.equal(calls, 1);

  assert.equal(await cachedFetch('req:1', 5000, loader), 1);
  assert.equal(await cachedFetch('req:1', 5000, loader, true), 2);
  assert.equal(calls, 2);
  invalidateCache();
});

test('cachedFetch clears inflight slot on rejection', async () => {
  invalidateCache();
  let attempt = 0;
  await assert.rejects(
    cachedFetch('fail:1', 5000, async () => {
      attempt++;
      throw new Error('boom');
    }),
    /boom/,
  );
  const ok = await cachedFetch('fail:1', 5000, async () => {
    attempt++;
    return 'recovered';
  });
  assert.equal(ok, 'recovered');
  assert.equal(attempt, 2);
  invalidateCache();
});

test('invalidateCache removes matching prefix or all entries', () => {
  invalidateCache();
  setCached('sites:1', 'a', 5000);
  setCached('sites:2', 'b', 5000);
  setCached('db:1', 'c', 5000);
  invalidateCache('sites:');
  assert.equal(getCached('sites:1'), undefined);
  assert.equal(getCached('sites:2'), undefined);
  assert.equal(getCached('db:1'), 'c');
  invalidateCache();
  assert.equal(getCached('db:1'), undefined);
});

test('setCached overwrites existing value and resets TTL', () => {
  invalidateCache();
  setCached('k', 'v1', 5000);
  setCached('k', 'v2', 5000);
  assert.equal(getCached('k'), 'v2');
  invalidateCache();
});

test('invalidateCache with unmatched prefix preserves all other entries', () => {
  invalidateCache();
  setCached('keep:1', 1, 5000);
  invalidateCache('other:');
  assert.equal(getCached('keep:1'), 1);
  invalidateCache();
});

test('getCached returns undefined for missing keys', () => {
  invalidateCache();
  assert.equal(getCached('does-not-exist'), undefined);
});
