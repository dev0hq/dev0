import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, test } from '@playwright/test';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const screenshotDir = process.env.E2E_SCREENSHOT_DIR || path.join(__dirname, 'screenshots');

const RAIL_CLUSTERS = [
  { label: 'Local Stack', modules: ['Services', 'Sites', 'Workspaces'] },
  { label: 'Data & API', modules: ['Databases', 'Redis', 'HTTP'] },
  { label: 'Remote & Shell', modules: ['Terminal', 'SSH', 'Remotes'] },
  { label: 'Inspect & Code', modules: ['Logs', 'Reviews'] },
];

const EXPECTED_VIEWS = [
  ...RAIL_CLUSTERS.flatMap((c) => c.modules),
  'Settings',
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

async function assertNoHorizontalOverflow(page, contextLabel) {
  const metrics = await page.evaluate(() => ({
    scrollWidth: document.documentElement.scrollWidth,
    clientWidth: document.documentElement.clientWidth,
  }));
  expect(
    metrics.scrollWidth,
    `Horizontal overflow detected (${contextLabel}): scrollWidth=${metrics.scrollWidth} > clientWidth=${metrics.clientWidth}`,
  ).toBeLessThanOrEqual(metrics.clientWidth);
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

async function setDensityViaSettings(page, densityLabel) {
  await railButtonLocator(page, 'Settings').click();
  const appearanceTab = page.getByRole('tab', { name: 'Appearance' });
  await expect(appearanceTab).toBeVisible();
  await appearanceTab.click();
  const densityTrigger = page.locator('#settings-density');
  await expect(densityTrigger).toBeVisible();
  await densityTrigger.click();
  const opt = page.getByRole('option', { name: new RegExp(densityLabel, 'i') }).first();
  await expect(opt).toBeVisible();
  await opt.click();
}

test.describe('dev0 smoke & Quiet Graphite v4 visual/a11y matrix', () => {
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

  test('boots without errors and renders Quiet Graphite 64px vertical frame', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await assertNoHorizontalOverflow(page, 'boot 1280x720');
    await page.screenshot({ path: path.join(screenshotDir, '01-boot.png') });
  });

  test('exposes accessible 4-cluster LeftRail and navigates every primary module view', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    const nav = page.getByRole('navigation', { name: 'Primary modules' });

    const toggleBtn = nav.getByRole('button', { name: /Expand navigation rail|Collapse navigation rail/ });
    await expect(toggleBtn).toBeVisible();
    if ((await toggleBtn.getAttribute('aria-expanded')) !== 'true') {
      await toggleBtn.click();
    }
    await expect(toggleBtn).toHaveAttribute('aria-expanded', 'true');

    for (const cluster of RAIL_CLUSTERS) {
      await expect(nav.locator('.rail-group-head', { hasText: cluster.label })).toBeVisible();
    }

    const main = page.locator('main.main');
    for (const label of EXPECTED_VIEWS) {
      const btn = railButtonLocator(page, label);
      await expect(btn, `Missing rail button for ${label}`).toBeVisible();
      await btn.click();
      await expect(btn).toHaveAttribute('aria-current', 'page');
      await expect(main).toBeVisible();
      await expect(main.locator(':scope > :not(.hidden)').first()).toBeVisible();
      await expect(page.locator('.fatal')).toHaveCount(0);
      await assertNoHorizontalOverflow(page, `view ${label} 1280x720`);
      const slug = label.toLowerCase().replace(/[^a-z0-9]+/g, '-');
      await page.screenshot({ path: path.join(screenshotDir, `view-${slug}.png`) });
    }

    await toggleBtn.click();
    await expect(toggleBtn).toHaveAttribute('aria-expanded', 'false');
  });

  test('navigates to Remotes without nested main landmark', async ({ page }) => {
    await waitForAppBoot(page);
    const btn = railButtonLocator(page, 'Remotes');
    await expect(btn).toBeVisible();
    await btn.click();
    await expect(btn).toHaveAttribute('aria-current', 'page');

    await expect(page.locator('main')).toHaveCount(1);
    const main = page.locator('main.main');
    await expect(main).toBeVisible();
    await expect(main).toContainText(/remote|devbox/i);
    await page.screenshot({ path: path.join(screenshotDir, 'remotes-empty.png') });
  });

  test('opens Ctrl+K command palette (lazy-loaded) and closes with Escape', async ({ page }) => {
    await waitForAppBoot(page);
    const dialog = await openPalette(page);
    await expect(dialog.getByLabel('Filter commands')).toBeFocused();
    await page.screenshot({ path: path.join(screenshotDir, 'command-palette.png') });
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
  });

  test('verifies dark/light themes and compact/comfortable densities', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    const root = page.locator('html');

    await runPaletteCommand(page, 'Theme: Light');
    await expect(root).toHaveAttribute('data-resolved-theme', 'light');
    await assertNoHorizontalOverflow(page, 'light theme 1280x720');
    await page.screenshot({ path: path.join(screenshotDir, 'theme-light.png') });

    await setDensityViaSettings(page, 'Compact');
    await expect(root).toHaveAttribute('data-density', 'compact');
    await assertNoHorizontalOverflow(page, 'light compact 1280x720');
    await page.screenshot({ path: path.join(screenshotDir, 'density-compact-light.png') });

    await runPaletteCommand(page, 'Theme: Dark');
    await expect(root).toHaveAttribute('data-resolved-theme', 'dark');
    await assertNoHorizontalOverflow(page, 'dark compact 1280x720');
    await page.screenshot({ path: path.join(screenshotDir, 'theme-dark.png') });

    await setDensityViaSettings(page, 'Comfortable');
    await expect(root).toHaveAttribute('data-density', 'comfortable');
    await assertNoHorizontalOverflow(page, 'dark comfortable 1280x720');
  });

  test('narrow 768x640 viewport and 200% zoom guard prevent horizontal overflow', async ({ page }) => {
    await page.setViewportSize({ width: 768, height: 640 });
    await waitForAppBoot(page);
    await assertNoHorizontalOverflow(page, 'narrow 768x640 Services');
    await page.screenshot({ path: path.join(screenshotDir, 'narrow-768x640-services.png') });

    for (const label of ['Sites', 'Databases', 'HTTP', 'Settings']) {
      await railButtonLocator(page, label).click();
      await expect(railButtonLocator(page, label)).toHaveAttribute('aria-current', 'page');
      await assertNoHorizontalOverflow(page, `narrow 768x640 ${label}`);
    }

    // 200% zoom equivalent of 1280x720 desktop window (640x360 CSS pixels)
    await page.setViewportSize({ width: 640, height: 360 });
    for (const label of ['Services', 'Sites', 'Logs', 'Settings']) {
      await railButtonLocator(page, label).click();
      await expect(railButtonLocator(page, label)).toHaveAttribute('aria-current', 'page');
      await expect(page.locator('main.main')).toBeVisible();
      await assertNoHorizontalOverflow(page, `200% zoom (640x360) ${label}`);
    }
    await page.screenshot({ path: path.join(screenshotDir, 'zoom-200-settings.png') });
  });
});
