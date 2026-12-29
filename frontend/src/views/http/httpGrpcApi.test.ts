import assert from 'node:assert/strict';
import { register } from 'node:module';
import test from 'node:test';

const httpApiStub = `export const httpApi = {};`;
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

const { buildProtoSampleJSON, findReflectedMethod, parseGRPCMetadata, streamResultToResponse } =
  await import('./httpGrpcApi.ts');

test('parseGRPCMetadata trims entries, preserves colons in values, and ignores malformed lines', () => {
  const raw = [
    '',
    'authorization: Bearer tok:abc',
    '  x-trace-id :  12345  ',
    ':missing-key',
    'no-colon-here',
  ].join('\n');
  assert.deepEqual(parseGRPCMetadata(raw), {
    authorization: 'Bearer tok:abc',
    'x-trace-id': '12345',
  });
});

test('streamResultToResponse summarizes last frame and default frame count message', () => {
  const res = streamResultToResponse({
    target: '127.0.0.1:50051',
    fullMethod: '/acme.v1.Watch/Stream',
    httpStatus: 200,
    grpcStatus: 0,
    grpcStatusStr: 'OK',
    headers: { 'content-type': 'application/grpc' },
    trailers: { 'grpc-status': '0' },
    frames: [
      { index: 0, payloadBytes: 4, payloadBase64: 'AAAA', receivedMs: 5 },
      { index: 1, payloadBytes: 8, payloadBase64: 'BBBB', decodedJson: { ok: true }, receivedMs: 12 },
    ],
    frameCount: 2,
    totalBytes: 12,
    truncated: false,
    durationMs: 25,
  });

  assert.equal(res.grpcMessage, '2 stream frame(s)');
  assert.equal(res.payloadBase64, 'BBBB');
  assert.equal(res.payloadBytes, 12);
  assert.deepEqual(res.decodedJson, { ok: true });
});

test('streamResultToResponse handles empty frames and preserves explicit grpcMessage', () => {
  const res = streamResultToResponse({
    target: '127.0.0.1:50051',
    fullMethod: '/acme.v1.Watch/Empty',
    httpStatus: 200,
    grpcStatus: 13,
    grpcStatusStr: 'INTERNAL',
    grpcMessage: 'upstream closed',
    headers: {},
    trailers: {},
    frames: [],
    frameCount: 0,
    totalBytes: 0,
    durationMs: 3,
  });

  assert.equal(res.grpcMessage, 'upstream closed');
  assert.equal(res.payloadBase64, undefined);
  assert.equal(res.decodedFields, undefined);
});

test('findReflectedMethod locates service/method and handles missing entries', () => {
  const services = [
    { name: 'acme.v1.Ping', methods: [{ name: 'Call', fullMethod: '/acme.v1.Ping/Call' }] },
    { name: 'acme.v1.Empty' },
  ];
  assert.equal(findReflectedMethod(services, 'acme.v1.Ping', 'Call')?.fullMethod, '/acme.v1.Ping/Call');
  assert.equal(findReflectedMethod(services, 'acme.v1.Ping', 'Missing'), undefined);
  assert.equal(findReflectedMethod(services, 'acme.v1.Empty', 'Call'), undefined);
  assert.equal(findReflectedMethod(services, 'unknown.Svc', 'Call'), undefined);
});

test('buildProtoSampleJSON populates scalar defaults accurately', () => {
  const summary = {
    package: 'demo',
    services: [],
    messages: [
      {
        name: 'demo.Scalars',
        fields: [
          { name: 's', type: 'string', number: 1 },
          { name: 'b', type: 'bool', number: 2 },
          { name: 'i', type: 'int64', number: 3 },
          { name: 'f', type: 'double', number: 4 },
          { name: 'raw', type: 'bytes', number: 5 },
          { name: 'enumish', type: 'MyEnum', number: 6 },
        ],
      },
    ],
  };
  assert.deepEqual(JSON.parse(buildProtoSampleJSON(summary, '.Scalars')), {
    s: '',
    b: false,
    i: 0,
    f: 0,
    raw: '',
    enumish: '',
  });
});

test('buildProtoSampleJSON wraps repeated fields and resolves nested messages by suffix', () => {
  const summary = {
    package: 'pkg.v1',
    services: [],
    messages: [
      { name: 'pkg.v1.Item', fields: [{ name: 'id', type: 'uint32', number: 1 }] },
      {
        name: 'pkg.v1.Order',
        fields: [
          { name: 'items', type: 'Item', number: 1, repeated: true },
          { name: 'primary', type: 'Item', number: 2 },
        ],
      },
    ],
  };
  assert.deepEqual(JSON.parse(buildProtoSampleJSON(summary, 'Order')), {
    items: [{ id: 0 }],
    primary: { id: 0 },
  });
});

test('buildProtoSampleJSON picks only the first field of each oneof group', () => {
  const summary = {
    services: [],
    messages: [
      {
        name: 'Choice',
        fields: [
          { name: 'email', type: 'string', number: 1, oneof: 'contact' },
          { name: 'phone', type: 'string', number: 2, oneof: 'contact' },
          { name: 'active', type: 'bool', number: 3 },
        ],
      },
    ],
  };
  assert.deepEqual(JSON.parse(buildProtoSampleJSON(summary, 'Choice')), {
    email: '',
    active: false,
  });
});

test('buildProtoSampleJSON generates sample entries for scalar and message maps', () => {
  const summary = {
    services: [],
    messages: [
      { name: 'Meta', fields: [{ name: 'v', type: 'int32', number: 1 }] },
      {
        name: 'MapHolder',
        fields: [
          { name: 'labels', type: 'map', number: 1, mapKey: 'string', mapValue: 'string' },
          { name: 'flags', type: 'map', number: 2, mapKey: 'bool', mapValue: 'bool' },
          { name: 'byId', type: 'map', number: 3, mapKey: 'int32', mapValue: 'Meta' },
        ],
      },
    ],
  };
  assert.deepEqual(JSON.parse(buildProtoSampleJSON(summary, 'MapHolder')), {
    labels: { key: '' },
    flags: { true: false },
    byId: { '1': { v: 0 } },
  });
});

test('buildProtoSampleJSON breaks recursive message cycles cleanly', () => {
  const summary = {
    services: [],
    messages: [
      {
        name: 'Node',
        fields: [
          { name: 'id', type: 'string', number: 1 },
          { name: 'next', type: 'Node', number: 2 },
        ],
      },
    ],
  };
  assert.deepEqual(JSON.parse(buildProtoSampleJSON(summary, 'Node')), {
    id: '',
    next: {},
  });
});
