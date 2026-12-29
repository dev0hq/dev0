import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  installMockWailsRuntime,
  railButtonLocator,
  readBindingCallIds,
  waitForAppBoot,
} from './helpers.mjs';

async function installGrpcStreamingRuntime(page) {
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
  bind(httpIds, 'ListHTTPCollections', []);
  bind(httpIds, 'ListHTTPSavedRequests', []);
  bind(httpIds, 'ListHTTPHistory', []);
  bind(httpIds, 'ListHTTPEnvironments', []);
  bind(httpIds, 'ListHTTPCookies', []);
  bind(httpIds, 'ListWebhookEvents', []);
  bind(httpIds, 'TrafficProxyStatus', { running: false, listenAddr: '127.0.0.1:4800', targetURL: '', count: 0 });
  bind(httpIds, 'ListCapturedTraffic', []);
  bind(httpIds, 'ListRequestTraces', []);
  bind(httpIds, 'GetRequestTraceStatus', { enabled: false });
  bind(httpIds, 'ParseGRPCProtoSchema', {
    package: 'acme.v1',
    messages: [{ name: 'acme.v1.Ping', fields: [{ name: 'msg', type: 'string', number: 1 }] }],
    services: [
      {
        name: 'acme.v1.StreamService',
        methods: [{ name: 'Watch', fullName: 'acme.v1.StreamService/Watch', clientStreaming: false, serverStreaming: true }],
      },
    ],
  });

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
  });
}

test.describe('HTTP gRPC Live Streaming E2E', () => {
  attachErrorCollectors(test);

  test('renders gRPC tester pane cleanly at 1280x720', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installGrpcStreamingRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'HTTP').click();
    await page.getByRole('tab', { name: 'gRPC' }).click();
    await expect(page.locator('.fatal')).toHaveCount(0);
    await assertNoHorizontalOverflow(page, 'grpc stream 1280x720');
  });

  test('keeps gRPC pane readable at narrow 1024x680 viewport', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installGrpcStreamingRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'HTTP').click();
    await page.getByRole('tab', { name: 'gRPC' }).click();
    await assertNoHorizontalOverflow(page, 'grpc stream 1024x680');
  });

  test('preserves Reflect button in gRPC streaming mode', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installGrpcStreamingRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'HTTP').click();
    await page.getByRole('tab', { name: 'gRPC' }).click();
    await expect(page.getByRole('button', { name: /Reflect/i }).first()).toBeVisible();
  });

  test('cycles between gRPC, Traffic, and Client modes cleanly', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installGrpcStreamingRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'HTTP').click();
    for (const tab of ['gRPC', 'Traffic', 'Client', 'gRPC']) {
      await page.getByRole('tab', { name: tab }).click();
      await assertNoHorizontalOverflow(page, `grpc cycle ${tab}`);
    }
  });

  test('keeps shell chrome visible while inside gRPC streaming tab', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installGrpcStreamingRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'HTTP').click();
    await page.getByRole('tab', { name: 'gRPC' }).click();
    await expect(page.locator('header.titlebar')).toBeVisible();
    await expect(page.locator('footer.statusbar')).toBeVisible();
  });
});
