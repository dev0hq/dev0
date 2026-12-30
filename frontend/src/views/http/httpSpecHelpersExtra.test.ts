import assert from 'node:assert/strict';
import { register } from 'node:module';
import test from 'node:test';

const httpApiStub = `
export const calls = { collections: [], requests: [] };
export const httpApi = {
  saveHTTPCollection: async (col) => {
    calls.collections.push(col);
    return { ...col, id: 'col-99' };
  },
  saveHTTPRequest: async (req) => {
    calls.requests.push(req);
    return req;
  },
};
`;
const stubUrl = `data:text/javascript,${encodeURIComponent(httpApiStub)}`;
const loaderSrc = `
export async function resolve(specifier, context, nextResolve) {
  if (specifier === '../../modules/http/api') {
    return { url: ${JSON.stringify(stubUrl)}, shortCircuit: true };
  }
  return nextResolve(specifier, context);
}
`;
register(`data:text/javascript,${encodeURIComponent(loaderSrc)}`);

const { calls } = (await import(stubUrl)) as {
  calls: { collections: Array<Record<string, unknown>>; requests: Array<Record<string, unknown>> };
};
const {
  buildSideDiffRows,
  looksLikeCurlCommand,
  looksLikeHARExport,
  looksLikeInsomniaExport,
  saveImportedCollection,
  toResponseSnapshot,
} = await import('./httpSpecHelpers.ts');

test('toResponseSnapshot clones headers and defaults missing body/headers', () => {
  const original = {
    status: 201,
    statusText: 'Created',
    durationMs: 14,
    headers: { 'Content-Type': 'application/json' },
    body: '{"id":1}',
  } as never;
  const snap = toResponseSnapshot(original);
  snap.headers['X-Mutated'] = 'yes';
  assert.equal((original as { headers: Record<string, string> }).headers['X-Mutated'], undefined);
  assert.equal(snap.body, '{"id":1}');

  const bare = toResponseSnapshot({ status: 204, statusText: 'No Content', durationMs: 2 } as never);
  assert.deepEqual(bare.headers, {});
  assert.equal(bare.body, '');
});

test('buildSideDiffRows pairs remove+add hunks and keeps standalone hunks aligned', () => {
  const rows = buildSideDiffRows([
    { op: 'equal', leftNo: 1, rightNo: 1, text: 'same' },
    { op: 'remove', leftNo: 2, text: 'old' },
    { op: 'add', rightNo: 2, text: 'new' },
    { op: 'remove', leftNo: 3, text: 'gone' },
    { op: 'equal', leftNo: 4, rightNo: 3, text: 'mid' },
    { op: 'add', rightNo: 4, text: 'extra' },
  ] as never);

  assert.equal(rows.length, 5);
  assert.deepEqual(rows[0], {
    leftNo: 1,
    leftText: 'same',
    leftOp: 'equal',
    rightNo: 1,
    rightText: 'same',
    rightOp: 'equal',
  });
  assert.deepEqual(rows[1], {
    leftNo: 2,
    leftText: 'old',
    leftOp: 'remove',
    rightNo: 2,
    rightText: 'new',
    rightOp: 'add',
  });
  assert.deepEqual(rows[2], { leftNo: 3, leftText: 'gone', leftOp: 'remove', rightText: '', rightOp: 'empty' });
  assert.deepEqual(rows[3], {
    leftNo: 4,
    leftText: 'mid',
    leftOp: 'equal',
    rightNo: 3,
    rightText: 'mid',
    rightOp: 'equal',
  });
  assert.deepEqual(rows[4], { leftText: '', leftOp: 'empty', rightNo: 4, rightText: 'extra', rightOp: 'add' });
});

test('looksLikeInsomniaExport detects v4 exports and rejects invalid input', () => {
  assert.equal(looksLikeInsomniaExport('{"_type":"export","resources":[]}'), true);
  assert.equal(looksLikeInsomniaExport('{"__export_format":4}'), true);
  assert.equal(looksLikeInsomniaExport('{"info":{}}'), false);
  assert.equal(looksLikeInsomniaExport('not json'), false);
});

test('looksLikeHARExport detects log.entries or 1.x version', () => {
  assert.equal(looksLikeHARExport('{"log":{"entries":[]}}'), true);
  assert.equal(looksLikeHARExport('{"log":{"version":"1.2"}}'), true);
  assert.equal(looksLikeHARExport('{"log":{"version":"2.0"}}'), false);
  assert.equal(looksLikeHARExport('{}'), false);
  assert.equal(looksLikeHARExport('{'), false);
});

test('looksLikeCurlCommand matches curl command prefix case-insensitively', () => {
  assert.equal(looksLikeCurlCommand('curl https://api.test'), true);
  assert.equal(looksLikeCurlCommand('  CURL\n  -X POST'), true);
  assert.equal(looksLikeCurlCommand('curl'), true);
  assert.equal(looksLikeCurlCommand('curling https://api.test'), false);
  assert.equal(looksLikeCurlCommand('   '), false);
});

test('saveImportedCollection uses fallback collection name, prefixes folder, and strips undefined records', async () => {
  calls.collections.length = 0;
  calls.requests.length = 0;

  const result = await saveImportedCollection({
    name: '   ',
    requests: [
      {
        folder: 'Users',
        name: 'List',
        request: {
          method: 'GET',
          url: 'https://api.test/users',
          headers: { Accept: 'application/json', 'X-Skip': undefined },
          multipart: { file: 'a.txt', empty: undefined },
        },
      },
    ],
  } as never);

  assert.deepEqual(result, { name: 'Imported Collection', count: 1 });
  assert.equal(calls.requests[0].collectionId, 'col-99');
  assert.equal(calls.requests[0].name, 'Users / List');
  const reqPayload = calls.requests[0].request as {
    headers: Record<string, string>;
    multipart: Record<string, string>;
  };
  assert.deepEqual(reqPayload.headers, { Accept: 'application/json' });
  assert.deepEqual(reqPayload.multipart, { file: 'a.txt' });
});

test('saveImportedCollection falls back to method and url when request name is blank', async () => {
  calls.collections.length = 0;
  calls.requests.length = 0;

  await saveImportedCollection({
    name: 'Acme',
    requests: [
      {
        folder: '',
        name: '',
        request: { method: 'POST', url: 'https://api.test/items', headers: {} },
      },
    ],
  } as never);

  assert.equal(calls.collections[0].name, 'Acme');
  assert.equal(calls.requests[0].name, 'POST https://api.test/items');
});
