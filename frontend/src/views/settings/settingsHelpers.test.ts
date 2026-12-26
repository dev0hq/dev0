import assert from 'node:assert/strict';
import { register } from 'node:module';
import test from 'node:test';

const uiUrl = new URL('../../lib/ui.ts', import.meta.url).href;
const loaderSrc = `
export async function resolve(specifier, context, nextResolve) {
  if (specifier === '../../lib/ui') {
    return { url: ${JSON.stringify(uiUrl)}, shortCircuit: true };
  }
  return nextResolve(specifier, context);
}
`;
register(`data:text/javascript,${encodeURIComponent(loaderSrc)}`);

const {
  SETTINGS_TABS,
  filterSettingsTabs,
  getSecretsTone,
  getUpdateStateLabel,
  getUpdateTone,
  normalizeSettingsTab,
  plainEqual,
  validateAccent,
  validateBindAddress,
  validateDaemonIdleTimeout,
  validateDnsPort,
  validateFontSize,
  validateMcpPort,
  validateProxyPort,
  validateRemotesTimeout,
  validateRetention,
  validateTld,
} = await import('./settingsHelpers.ts');

test('normalizeSettingsTab maps legacy aliases and rejects unknown tabs', () => {
  assert.equal(normalizeSettingsTab('paths'), 'stack');
  assert.equal(normalizeSettingsTab('  SAFETY '), 'security');
  assert.equal(normalizeSettingsTab('ai'), 'ai');
  assert.equal(normalizeSettingsTab('bogus'), null);
});

test('filterSettingsTabs searches both labels and keywords', () => {
  assert.equal(filterSettingsTabs('').length, SETTINGS_TABS.length);
  assert.deepEqual(
    filterSettingsTabs('wcag').map((t) => t.id),
    ['appearance'],
  );
  assert.deepEqual(
    filterSettingsTabs('claude').map((t) => t.id),
    ['ai'],
  );
});

test('plainEqual compares nested objects, arrays, and ignores undefined keys', () => {
  assert.equal(plainEqual({ a: 1, b: undefined }, { a: 1 }), true);
  assert.equal(plainEqual([1, { x: true }], [1, { x: true }]), true);
  assert.equal(plainEqual([1, 2], [1, 3]), false);
  assert.equal(plainEqual({ a: 1 }, null), false);
});

test('numeric and network validators enforce bounds strictly', () => {
  assert.equal(validateDaemonIdleTimeout('0'), '');
  assert.equal(validateDaemonIdleTimeout('86400'), '');
  assert.notEqual(validateDaemonIdleTimeout('86401'), '');
  assert.notEqual(validateDaemonIdleTimeout('abc'), '');

  assert.equal(validateMcpPort(''), '');
  assert.equal(validateMcpPort('0'), '');
  assert.equal(validateMcpPort('19876'), '');
  assert.notEqual(validateMcpPort('70000'), '');

  assert.equal(validateFontSize('14'), '');
  assert.notEqual(validateFontSize('10'), '');
  assert.equal(validateRetention('10'), '');
  assert.notEqual(validateRetention('0'), '');

  assert.equal(validateTld('local.test'), '');
  assert.notEqual(validateTld('.test'), '');
  assert.equal(validateBindAddress('127.0.0.1'), '');
  assert.notEqual(validateBindAddress('127.0.0.1 bad'), '');

  assert.equal(validateDnsPort('53'), '');
  assert.equal(validateDnsPort('5353'), '');
  assert.notEqual(validateDnsPort('80'), '');

  assert.equal(validateProxyPort('443', 'HTTPS'), '');
  assert.notEqual(validateProxyPort('0', 'HTTP'), '');
  assert.equal(validateRemotesTimeout('30'), '');
  assert.notEqual(validateRemotesTimeout('2'), '');

  assert.equal(validateAccent(''), '');
  assert.equal(validateAccent('#E5A93B'), '');
  assert.notEqual(validateAccent('red'), '');
});

test('getSecretsTone, getUpdateTone, and getUpdateStateLabel summarize status cleanly', () => {
  assert.equal(getSecretsTone('checking'), 'off');
  assert.equal(getSecretsTone('Keyring unavailable'), 'err');
  assert.equal(getSecretsTone('Preview fallback'), 'warn');
  assert.equal(getSecretsTone('Windows Credential Manager'), 'ok');

  assert.equal(getUpdateTone({ state: 'ready' } as never), 'warn');
  assert.equal(getUpdateTone({ state: 'up-to-date' } as never), 'ok');
  assert.equal(getUpdateTone(null), 'off');

  assert.equal(getUpdateStateLabel({ state: 'ready' } as never), 'Restart to apply update');
  assert.equal(
    getUpdateStateLabel({ state: 'idle', available: true, latestVersion: '9.0.0' } as never),
    'v9.0.0 available',
  );
  assert.equal(getUpdateStateLabel({ state: 'up-to-date' } as never), 'Up to date');
  assert.equal(getUpdateStateLabel(null), 'Not configured');
});

test('validateTld rejects empty, spaces, and leading hyphens', () => {
  assert.notEqual(validateTld(''), '');
  assert.notEqual(validateTld('-lead.test'), '');
  assert.notEqual(validateTld('bad test'), '');
  assert.equal(validateTld('dev.local'), '');
});

test('validateDnsPort rejects non-53 privileged ports and out-of-range values', () => {
  assert.notEqual(validateDnsPort('1023'), '');
  assert.notEqual(validateDnsPort('65536'), '');
  assert.equal(validateDnsPort('1024'), '');
  assert.equal(validateDnsPort('65535'), '');
});

test('validateProxyPort includes caller label in error message', () => {
  assert.match(validateProxyPort('0', 'Custom HTTP'), /Custom HTTP/);
  assert.match(validateProxyPort('abc', 'Custom HTTPS'), /Custom HTTPS/);
});

test('plainEqual distinguishes arrays from plain objects and checks key counts', () => {
  assert.equal(plainEqual([], {}), false);
  assert.equal(plainEqual({ a: 1 }, { a: 1, b: 2 }), false);
  assert.equal(plainEqual(NaN, NaN), true);
});
