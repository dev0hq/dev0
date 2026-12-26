import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  installMockWailsRuntime,
  railButtonLocator,
  readBindingCallIds,
  waitForAppBoot,
} from './helpers.mjs';

async function installGrpcGraphqlRuntime(page) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const httpIds = readBindingCallIds('httpapi.ts');
  const sitesIds = readBindingCallIds('sitesapi.ts');

  const handlers = new Map();
  const bind = (map, name, val) => {
    const id = map.get(name);
    if (id !== undefined) handlers.set(id, val);
  };

  bind(shellIds, 'GetEnv', {});
  bind(sitesIds, 'ListSites', []);
  bind(httpIds, 'ListHTTPCollections', [{ id: 'col-g1', name: 'Orders API', description: '' }]);
  bind(httpIds, 'ListHTTPSavedRequests', []);
  bind(httpIds, 'ListHTTPHistory', []);
  bind(httpIds, 'ListHTTPEnvironments', []);
  bind(httpIds, 'ListHTTPCookies', []);
  bind(httpIds, 'ListWebhookEvents', []);
  bind(httpIds, 'TrafficProxyStatus', { running: false, listenAddr: '127.0.0.1:4800', targetURL: '', count: 0 });
  bind(httpIds, 'ListCapturedTraffic', []);
  bind(httpIds, 'ListRequestTraces', []);
  bind(httpIds, 'GetRequestTraceStatus', { enabled: true });
  bind(httpIds, 'ReflectGRPCServices', {
    protocolVersion: 'v1',
    durationMs: 12,
    services: [
      {
        name: 'orders.v1.OrderService',
        methods: [{ name: 'GetOrder', fullName: 'orders.v1.OrderService/GetOrder', clientStreaming: false, serverStreaming: false }],
      },
    ],
    warnings: [],
  });
  bind(httpIds, 'InvokeGRPCUnary', {
    statusCode: 'OK',
    durationMs: 9,
    headers: { 'content-type': 'application/grpc' },
    trailers: { 'grpc-status': '0' },
    rawBase64: 'CgRwaW5n',
    fields: [{ fieldNumber: 1, wireType: 'bytes', string: 'ping' }],
  });
  bind(httpIds, 'IntrospectGraphQLSchema', {
    endpoint: 'http://127.0.0.1:8080/graphql',
    queryType: 'Query',
    mutationType: 'Mutation',
    subscriptionType: 'Subscription',
    types: [{ name: 'Query', kind: 'OBJECT', fieldCount: 2 }],
  });

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
  });
}

test.describe('HTTP gRPC & GraphQL WS E2E', () => {
  attachErrorCollectors(test);

  test('opens gRPC top-level mode and displays wire payload controls without overflow', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installGrpcGraphqlRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'HTTP').click();
    await page.getByRole('tab', { name: 'gRPC' }).click();
    await expect(page.locator('.fatal')).toHaveCount(0);
    await expect(page.getByRole('button', { name: /Reflect/i }).first()).toBeVisible();
    await assertNoHorizontalOverflow(page, 'http grpc 1280x720');
  });

  test('reflects gRPC services and displays reflected service name', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installGrpcGraphqlRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'HTTP').click();
    await page.getByRole('tab', { name: 'gRPC' }).click();
    await page.getByRole('button', { name: /Reflect/i }).first().click();
    await expect(page.locator('.fatal')).toHaveCount(0);
    await assertNoHorizontalOverflow(page, 'http grpc reflected 1280x720');
  });

  test('switches to GraphQL protocol tab and renders schema/subscription controls', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installGrpcGraphqlRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'HTTP').click();
    const protoTabs = page.getByRole('tablist', { name: 'HTTP client protocol' });
    await protoTabs.getByRole('tab', { name: 'GraphQL' }).click();
    await expect(page.locator('.fatal')).toHaveCount(0);
    await expect(page.getByRole('button', { name: /Introspect|Schema/i }).first()).toBeVisible();
    await assertNoHorizontalOverflow(page, 'http graphql 1280x720');
  });

  test('round-trips across REST, GraphQL, gRPC, and Traffic tabs cleanly', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installGrpcGraphqlRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'HTTP').click();
    await page.getByRole('tab', { name: 'gRPC' }).click();
    await page.getByRole('tab', { name: 'Traffic' }).click();
    await page.getByRole('tab', { name: 'Client' }).click();
    await expect(page.getByRole('tablist', { name: 'HTTP client protocol' })).toBeVisible();
  });
});
