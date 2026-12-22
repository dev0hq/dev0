import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  applyQueryParamsToUrl,
  buildAuthHeaders,
  buildCurlCommand,
  kvRowsToHeadersText,
  makeKvRow,
  parseHeadersToKvRows,
  parseQueryParamsFromUrl,
} from './httpHelpers.ts';

describe('httpHelpers KV and query sync', () => {
  it('round-trips query params while keeping {{var}} placeholders intact', () => {
    const raw = 'https://{{baseUrl}}/api/items?page=2&token={{api_token}}#top';
    const rows = parseQueryParamsFromUrl(raw);
    assert.equal(rows.length, 2);
    assert.equal(rows[0].key, 'page');
    assert.equal(rows[0].value, '2');
    assert.equal(rows[1].key, 'token');
    assert.equal(rows[1].value, '{{api_token}}');

    const rebuilt = applyQueryParamsToUrl(raw, [...rows, makeKvRow('q', 'hello world', true)]);
    assert.equal(rebuilt, 'https://{{baseUrl}}/api/items?page=2&token={{api_token}}&q=hello%20world#top');
  });

  it('skips disabled KV rows in headers and query params', () => {
    const rows = [makeKvRow('Accept', 'application/json', true), makeKvRow('X-Debug', '1', false)];
    assert.equal(kvRowsToHeadersText(rows), 'Accept: application/json');
    assert.equal(parseHeadersToKvRows('Accept: application/json\nX-Test: ok').length, 2);
  });

  it('builds multipart cURL with -F flags', () => {
    const curl = buildCurlCommand('POST', 'http://127.0.0.1:8000/upload', 'Accept: application/json', '', {
      title: 'report',
    });
    assert.ok(curl.includes("-F 'title=report'"));
    assert.ok(!curl.includes('--data-raw'));
  });

  it('builds auth headers for bearer and api-key', () => {
    const bearer = buildAuthHeaders({ Accept: '*/*' }, 'bearer', '', 'tok123', '');
    assert.equal(bearer.Authorization, 'Bearer tok123');
    const apiKey = buildAuthHeaders({}, 'api-key', '', 'k999', 'X-Custom-Key');
    assert.equal(apiKey['X-Custom-Key'], 'k999');
  });
});
