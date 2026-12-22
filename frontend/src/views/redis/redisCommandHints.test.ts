import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { matchRedisHint } from './redisCommandHints.ts';

describe('matchRedisHint', () => {
  it('matches exact commands case-insensitively', () => {
    const h = matchRedisHint('xrevrange orders + - COUNT 10');
    assert.ok(h);
    assert.equal(h.cmd, 'XREVRANGE');
    assert.ok(h.syntax.includes('XREVRANGE'));
  });

  it('matches command prefixes while typing', () => {
    const h = matchRedisHint('xpe');
    assert.ok(h);
    assert.equal(h.cmd, 'XPENDING');
  });

  it('returns null for empty or unknown commands', () => {
    assert.equal(matchRedisHint('   '), null);
    assert.equal(matchRedisHint('ZZZZZ'), null);
  });
});
