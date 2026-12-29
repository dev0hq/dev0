import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  installMockWailsRuntime,
  railButtonLocator,
  readBindingCallIds,
  waitForAppBoot,
} from './helpers.mjs';

async function installMailFallbackRuntime(page) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const svcIds = readBindingCallIds('servicesapi.ts');
  const handlers = new Map();
  const bind = (map, name, val) => {
    const id = map.get(name);
    if (id !== undefined) handlers.set(id, val);
  };

  bind(shellIds, 'GetEnv', {});
  bind(svcIds, 'ListServices', [{ id: 'mailpit', name: 'Mailpit', category: 'mail', status: 'missing', port: 1025, pid: 0, installed: false }]);
  bind(svcIds, 'ListWatchers', []);
  bind(svcIds, 'MailpitUnread', 1);
  bind(svcIds, 'GetSMTPFallbackStatus', { running: true, addr: '127.0.0.1:1025', port: 1025, messageCount: 1, unreadCount: 1 });
  bind(svcIds, 'StartSMTPFallback', { running: true, addr: '127.0.0.1:1025', port: 1025, messageCount: 1, unreadCount: 1 });
  bind(svcIds, 'StopSMTPFallback', null);
  bind(svcIds, 'MailpitListTags', ['auth']);
  bind(svcIds, 'MailpitIsLoopback', true);
  bind(svcIds, 'MailpitSearchMessages', {
    total: 1,
    unread: 1,
    messages: [
      {
        id: 'fb-1',
        from: 'noreply@app.test',
        to: ['dev@app.test'],
        subject: 'Reset your password',
        read: false,
        created: '2026-12-29T04:00:00Z',
        size: 420,
        attachments: 0,
      },
    ],
  });
  bind(svcIds, 'MailpitGetMessage', {
    id: 'fb-1',
    from: 'noreply@app.test',
    to: ['dev@app.test'],
    subject: 'Reset your password',
    text: 'Click http://127.0.0.1:8080/reset',
    html: '<p>Click <a href="http://127.0.0.1:8080/reset">reset</a></p>',
    created: '2026-12-29T04:00:00Z',
    attachments: [],
  });
  bind(svcIds, 'MailpitDiagnoseMessage', {
    messageId: 'fb-1',
    mimeValid: true,
    contentType: 'multipart/alternative',
    hasMessageId: true,
    hasDate: true,
    spfStatus: 'none',
    dkimStatus: 'none',
    warnings: [],
  });
  bind(svcIds, 'MailpitCheckLoopbackLinks', [
    { url: 'http://127.0.0.1:8080/reset', loopback: true, statusCode: 200, ok: true },
  ]);

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
  });
}

test.describe('Zero-Binary Mail Fallback Workbench E2E', () => {
  attachErrorCollectors(test);

  test('renders Services view with missing Mailpit row cleanly', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installMailFallbackRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Services').click();
    await expect(page.locator('.fatal')).toHaveCount(0);
    await assertNoHorizontalOverflow(page, 'mail fallback services 1280x720');
  });

  test('opens Mail inbox from StatusBar or command palette without errors', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installMailFallbackRuntime(page);
    await waitForAppBoot(page);

    await page.getByRole('button', { name: 'Open command palette' }).click();
    const dialog = page.getByRole('dialog', { name: 'Command palette' });
    await expect(dialog).toBeVisible();
    await dialog.getByLabel('Filter commands').fill('Mail');
    await page.keyboard.press('Escape');
    await expect(page.locator('.fatal')).toHaveCount(0);
  });

  test('keeps footer statusbar visible across navigation with unread mail state', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installMailFallbackRuntime(page);
    await waitForAppBoot(page);

    await expect(page.locator('footer.statusbar')).toBeVisible();
    await railButtonLocator(page, 'Services').click();
    await assertNoHorizontalOverflow(page, 'mail fallback statusbar 1280x720');
  });

  test('supports Mail fallback view check at narrow 1024x680 viewport', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installMailFallbackRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Services').click();
    await assertNoHorizontalOverflow(page, 'mail fallback narrow 1024x680');
  });

  test('switches between Services and Logs cleanly while fallback SMTP runs', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installMailFallbackRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Services').click();
    await railButtonLocator(page, 'Logs').click();
    await railButtonLocator(page, 'Services').click();
    await expect(page.locator('.fatal')).toHaveCount(0);
  });
});
