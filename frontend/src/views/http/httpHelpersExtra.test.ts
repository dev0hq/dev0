import assert from 'node:assert/strict';
import test from 'node:test';
import {
  detectBodyLang,
  formatBytes,
  formatJson,
  formatStatusLabel,
  getHeaderValue,
  hasContentTypeHeader,
  isLocalOrTestURL,
  isSecretKeyName,
  kvRowsToRecord,
  makeKvRow,
  methodBadgeTone,
  parseCurlCommand,
  parseHeaders,
  parseHeadersToKvRows,
  sanitizeLogURL,
  sanitizeURLsInText,
  statusTone,
  tokenizeShell,
} from './httpHelpers.ts';

test('parseHeaders and kvRowsToRecord block prototype-pollution keys', () => {
  const rec = parseHeaders('__proto__: bad\nConstructor: bad\nprototype: bad\nX-Ok: yes');
  assert.equal(Object.getPrototypeOf(rec), null);
  assert.deepEqual(Object.entries(rec), [['X-Ok', 'yes']]);

  const kv = parseHeadersToKvRows('__proto__: evil\nAccept: */*');
  assert.equal(kv.length, 1);
  assert.equal(kv[0].key, 'Accept');

  const out = kvRowsToRecord([makeKvRow('__proto__', '1'), makeKvRow('X-Safe', '2'), makeKvRow('X-Off', '3', false)]);
  assert.deepEqual(Object.entries(out), [['X-Safe', '2']]);
});

test('tokenizeShell handles single quotes, double quotes, escapes, and line continuations', () => {
  const tokens = tokenizeShell(`curl -X POST \\\n  'https://api.test/a b' -H "X-Quote: \\"ok\\""`);
  assert.deepEqual(tokens, ['curl', '-X', 'POST', 'https://api.test/a b', '-H', 'X-Quote: "ok"']);
});

test('parseCurlCommand parses headers, body, and infers POST when body is supplied', () => {
  const res = parseCurlCommand(`curl -H 'Accept: application/json' --data-raw '{"a":1}' https://api.test/items`);
  assert.equal(res.error, undefined);
  assert.deepEqual(res.result, {
    method: 'POST',
    url: 'https://api.test/items',
    headers: ['Accept: application/json'],
    body: '{"a":1}',
  });

  assert.match(parseCurlCommand('   ').error ?? '', /Paste a cURL/);
  assert.match(parseCurlCommand('curl -X GET').error ?? '', /No http/);
});

test('sanitizeLogURL and sanitizeURLsInText strip credentials, query strings, and fragments', () => {
  assert.equal(
    sanitizeLogURL('https://user:secret@api.test/path?token=xyz#frag'),
    'https://api.test/path',
  );
  assert.equal(
    sanitizeURLsInText('calling https://u:p@a.test/x?k=1 and http://b.test/y#h'),
    'calling https://a.test/x and http://b.test/y',
  );
});

test('isLocalOrTestURL recognizes loopback and .test/.localhost hosts only', () => {
  assert.equal(isLocalOrTestURL('http://127.0.0.1:8000/api'), true);
  assert.equal(isLocalOrTestURL('http://localhost:3000'), true);
  assert.equal(isLocalOrTestURL('http://[::1]:8080'), true);
  assert.equal(isLocalOrTestURL('https://shop.test/v1'), true);
  assert.equal(isLocalOrTestURL('https://sub.localhost/v1'), true);
  assert.equal(isLocalOrTestURL('https://api.example.com'), false);
  assert.equal(isLocalOrTestURL('not-a-url'), false);
});

test('detectBodyLang detects JSON via content-type or leading brace/bracket', () => {
  assert.equal(detectBodyLang('(empty body)', 'application/json'), 'text');
  assert.equal(detectBodyLang('plain', 'application/vnd.api+json'), 'json');
  assert.equal(detectBodyLang('  {"ok":true}'), 'json');
  assert.equal(detectBodyLang('\n[1,2]'), 'json');
  assert.equal(detectBodyLang('<html></html>', 'text/html'), 'text');
});

test('isSecretKeyName matches sensitive header/variable fragments case-insensitively', () => {
  for (const name of ['api_key', 'AUTH_TOKEN', 'dbPassword', 'SessionCookie', 'bearerToken']) {
    assert.equal(isSecretKeyName(name), true, name);
  }
  assert.equal(isSecretKeyName('baseUrl'), false);
  assert.equal(isSecretKeyName('   '), false);
});

test('header lookup, status/method tones, byte formatting, and JSON helpers work accurately', () => {
  assert.equal(hasContentTypeHeader('Accept: */*\nContent-Type: text/plain'), true);
  assert.equal(hasContentTypeHeader('Accept: */*'), false);
  assert.equal(getHeaderValue({ 'X-Rate': '10' }, 'x-rate'), '10');
  assert.equal(getHeaderValue(undefined, 'x-rate'), '');

  assert.equal(statusTone(204), 'ok');
  assert.equal(statusTone(302), 'warn');
  assert.equal(statusTone(500), 'red');

  assert.equal(methodBadgeTone('delete'), 'red');
  assert.equal(methodBadgeTone('patch'), 'warn');
  assert.equal(methodBadgeTone('get'), 'ok');
  assert.equal(methodBadgeTone('options'), 'off');

  assert.equal(formatStatusLabel({ status: 200, statusText: 'OK' } as never), '200 OK');
  assert.equal(formatStatusLabel({ status: 200, statusText: '200 OK' } as never), '200 OK');
  assert.equal(formatStatusLabel({ status: 204, statusText: '' } as never), '204');

  assert.equal(formatBytes('hello'), '5 B');
  assert.equal(formatBytes('a'.repeat(2048)), '2.0 KiB');
  assert.equal(formatJson('{"a":1}', 'pretty'), '{\n  "a": 1\n}');
  assert.equal(formatJson('{\n  "a": 1\n}', 'minify'), '{"a":1}');
  assert.equal(formatJson('{bad', 'pretty'), null);
});
