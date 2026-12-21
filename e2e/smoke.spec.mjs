import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, test } from '@playwright/test';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const screenshotDir = process.env.E2E_SCREENSHOT_DIR || path.join(__dirname, 'screenshots');

const EXPECTED_VIEWS = [
  'Services',
  'Sites',
  'Logs',
  'SSH',
  'Databases',
  'Redis',
  'HTTP',
  'Reviews',
  'Terminal',
  'Settings',
  'Workspaces',
  'Remotes',
];

function escapeRegExp(value) {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function railButtonLocator(page, label) {
  const nav = page.getByRole('navigation', { name: 'Primary modules' });
  const pattern = new RegExp(`^${escapeRegExp(label)}(?:\\s*\\(.*\\))?$`);
  return nav.getByRole('button', { name: pattern });
}

async function ensureScreenshotDir() {
  fs.mkdirSync(screenshotDir, { recursive: true });
}

async function waitForAppBoot(page) {
  await page.goto('/');
  await expect(page.locator('header.titlebar')).toBeVisible();
  await expect(page.locator('.fatal')).toHaveCount(0);
  await expect(page.getByRole('navigation', { name: 'Primary modules' })).toBeVisible();
  await expect(page.locator('main.main')).toBeVisible();
  await expect(railButtonLocator(page, 'Services')).toBeVisible();
}

async function openPalette(page) {
  await page.keyboard.press('Control+k');
  const dialog = page.getByRole('dialog', { name: 'Command palette' });
  await expect(dialog).toBeVisible();
  return dialog;
}

async function runPaletteCommand(page, label) {
  const dialog = await openPalette(page);
  const input = dialog.getByLabel('Filter commands');
  await input.fill(label);
  const option = dialog.getByRole('option', { name: label, exact: true });
  await expect(option).toBeVisible();
  await option.click();
  await expect(dialog).toBeHidden();
}

test.describe('dev0 smoke suite', () => {
  /** @type {string[]} */
  let consoleErrors = [];
  /** @type {string[]} */
  let pageErrors = [];

  test.beforeEach(async ({ page }) => {
    consoleErrors = [];
    pageErrors = [];
    page.on('console', (msg) => {
      if (msg.type() === 'error') {
        consoleErrors.push(msg.text());
      }
    });
    page.on('pageerror', (err) => {
      pageErrors.push(err.message || String(err));
    });
    await ensureScreenshotDir();
  });

  test.afterEach(async () => {
    expect(pageErrors, `Unexpected page errors:\n${pageErrors.join('\n')}`).toEqual([]);
    expect(consoleErrors, `Unexpected console errors:\n${consoleErrors.join('\n')}`).toEqual([]);
  });

  test('boots without errors and renders primary shell', async ({ page }) => {
    await waitForAppBoot(page);
    await page.screenshot({ path: path.join(screenshotDir, '01-boot.png') });
  });

  test('navigates across all primary module views', async ({ page }) => {
    await waitForAppBoot(page);
    const main = page.locator('main.main');

    for (const label of EXPECTED_VIEWS) {
      const btn = railButtonLocator(page, label);
      await expect(btn, `Missing rail button for ${label}`).toBeVisible();
      await btn.click();
      await expect(btn).toHaveAttribute('aria-current', 'page');
      await expect(main).toBeVisible();
      await expect(main.locator(':scope > *').first()).toBeVisible();
      const slug = label.toLowerCase().replace(/[^a-z0-9]+/g, '-');
      await page.screenshot({ path: path.join(screenshotDir, `view-${slug}.png`) });
    }
  });

  test('navigates to Remotes and renders its empty state cleanly', async ({ page }) => {
    await waitForAppBoot(page);
    const btn = railButtonLocator(page, 'Remotes');
    await expect(btn).toBeVisible();
    await btn.click();
    await expect(btn).toHaveAttribute('aria-current', 'page');

    const main = page.locator('main.main');
    await expect(main).toBeVisible();
    await expect(main.locator(':scope > *').first()).toBeVisible();
    await expect(page.locator('.fatal')).toHaveCount(0);
    await expect(main).toContainText(/remote|devbox/i);
    await page.screenshot({ path: path.join(screenshotDir, 'remotes-empty.png') });
  });

  test('opens Ctrl+K command palette and closes with Escape', async ({ page }) => {
    await waitForAppBoot(page);
    const dialog = await openPalette(page);
    await expect(dialog.getByLabel('Filter commands')).toBeFocused();
    await page.screenshot({ path: path.join(screenshotDir, 'command-palette.png') });
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
  });

  test('toggles between light and dark themes via command palette', async ({ page }) => {
    await waitForAppBoot(page);
    const root = page.locator('html');
    const initialTheme = await root.getAttribute('data-resolved-theme');

    await runPaletteCommand(page, 'Theme: Light');
    await expect(root).toHaveAttribute('data-resolved-theme', 'light');
    await page.screenshot({ path: path.join(screenshotDir, 'theme-light.png') });

    await runPaletteCommand(page, 'Theme: Dark');
    await expect(root).toHaveAttribute('data-resolved-theme', 'dark');
    await page.screenshot({ path: path.join(screenshotDir, 'theme-dark.png') });

    if (initialTheme === 'light') {
      await runPaletteCommand(page, 'Theme: Light');
      await expect(root).toHaveAttribute('data-resolved-theme', 'light');
    }
  });
});
