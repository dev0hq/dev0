import test from 'node:test';
import assert from 'node:assert/strict';
import { isProdEnv } from './prodEnv.ts';

test('isProdEnv matches unified backend production environment labels', () => {
  const prodCases = [
    'prod',
    'PROD',
    ' prod ',
    'production',
    'Production',
    'live',
    'LIVE',
    'prod-us',
    'prod_main',
    'production-eu',
    'production_primary',
    'live-eu',
    'live_main',
  ];
  for (const env of prodCases) {
    assert.equal(isProdEnv(env), true, `expected isProdEnv(${JSON.stringify(env)}) to be true`);
  }

  const safeCases = [
    undefined,
    null,
    '',
    '   ',
    'local',
    'dev',
    'development',
    'staging',
    'test',
    'preview',
    'product',
    'liveness',
  ];
  for (const env of safeCases) {
    assert.equal(isProdEnv(env), false, `expected isProdEnv(${JSON.stringify(env)}) to be false`);
  }
});
