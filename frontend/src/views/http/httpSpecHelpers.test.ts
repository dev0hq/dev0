import assert from 'node:assert/strict';
import { register } from 'node:module';
import test from 'node:test';

const savedCollections: Array<Record<string, unknown>> = [];
const savedRequests: Array<Record<string, unknown>> = [];
(globalThis as Record<string, unknown>).__httpSpecMock = { savedCollections, savedRequests };

const loaderSrc = `
export async function resolve(specifier, context, nextResolve) {
  if (specifier === '../../modules/http/api') {
    return {
      url: 'data:text/javascript,' + encodeURIComponent(\`
        export const httpApi = {
          async saveHTTPCollection(col) {
            const out = { ...col, id: 'col-' + (globalThis.__httpSpecMock.savedCollections.length + 1) };
            globalThis.__httpSpecMock.savedCollections.push(out);
            return out;
          },
          async saveHTTPRequest(req) {
            globalThis.__httpSpecMock.savedRequests.push(req);
            return { ...req, id: 'req-' + globalThis.__httpSpecMock.savedRequests.length };
          },
        };
      \`),
      shortCircuit: true,
    };
  }
  return nextResolve(specifier, context);
}
`;
register(`data:text/javascript,${encodeURIComponent(loaderSrc)}`);

const {
  buildSideDiffRows,
  looksLikeCurlCommand,
  looksLikeHARExport,
  looksLikeInsomniaExport,
  saveImportedCollection,
  toResponseSnapshot,
} = await import('./httpSpecHelpers.ts');

test('toResponseSnapshot clones headers and fills empty body', () => {
  const srcHeaders: Record<string, string> = { 'Content-Type': 'application/json' };
  const snap = toResponseSnapshot({
    status: 200,
    statusText: 'OK',
    durationMs: 42,
    headers: srcHeaders,
    body: undefined as never,
  } as never);
  srcHeaders['X-Mutated'] = '1';
  assert.equal(snap.status, 200);
  assert.equal(snap.body, '');
  assert.equal(snap.headers['X-Mutated'], undefined);
});

test('buildSideDiffRows pairs adjacent remove+add hunks and pads solo lines', () => {
  const rows = buildSideDiffRows([
    { op: 'equal', leftNo: 1, rightNo: 1, text: '{' },
    { op: 'remove', leftNo: 2, text: '  "v": 1' },
    { op: 'add', rightNo: 2, text: '  "v": 2' },
    { op: 'remove', leftNo: 3, text: '  "old": true' },
    { op: 'add', rightNo: 3, text: '  "new": true' },
    { op: 'add', rightNo: 4, text: '  "extra": 1' },
  ] as never);
  assert.equal(rows.length, 4);
  assert.equal(rows[1].leftOp, 'remove');
  assert.equal(rows[1].rightOp, 'add');
  assert.equal(rows[3].leftOp, 'empty');
  assert.equal(rows[3].rightText, '  "extra": 1');
});

test('format sniffers recognize Insomnia, HAR, and cURL payloads', () => {
  assert.equal(looksLikeInsomniaExport('{"_type":"export","resources":[]}'), true);
  assert.equal(looksLikeInsomniaExport('{"__export_format":4}'), true);
  assert.equal(looksLikeInsomniaExport('not-json'), false);

  assert.equal(looksLikeHARExport('{"log":{"entries":[]}}'), true);
  assert.equal(looksLikeHARExport('{"log":{"version":"1.2"}}'), true);
  assert.equal(looksLikeHARExport('{"log":{}}'), false);

  assert.equal(looksLikeCurlCommand('  curl https://app.test'), true);
  assert.equal(looksLikeCurlCommand('CURL'), true);
  assert.equal(looksLikeCurlCommand('curlify https://app.test'), false);
});

test('saveImportedCollection saves collection, joins folder names, and strips undefined headers', async () => {
  savedCollections.length = 0;
  savedRequests.length = 0;
  const res = await saveImportedCollection({
    name: '  ',
    requests: [
      {
        folder: 'Auth',
        name: 'Login',
        request: {
          method: 'POST',
          url: 'https://app.test/login',
          headers: { Accept: 'application/json', 'X-Skip': undefined },
          multipart: { file: 'a.txt', empty: undefined },
        },
      },
      {
        folder: '',
        name: '',
        request: { method: 'GET', url: 'https://app.test/ping', headers: {} },
      },
    ],
  } as never);
  assert.deepEqual(res, { name: 'Imported Collection', count: 2 });
  assert.equal(savedRequests.length, 2);
  assert.equal(savedRequests[0].name, 'Auth / Login');
  assert.deepEqual((savedRequests[0].request as { headers: Record<string, string> }).headers, {
    Accept: 'application/json',
  });
  assert.equal(savedRequests[1].name, 'GET https://app.test/ping');
});
