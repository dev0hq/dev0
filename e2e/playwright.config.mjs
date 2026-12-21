import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { defineConfig } from '@playwright/test';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const baseURL = process.env.E2E_BASE_URL || 'http://127.0.0.1:18080';
const screenshotDir = process.env.E2E_SCREENSHOT_DIR || path.join(__dirname, 'screenshots');

export default defineConfig({
  testDir: __dirname,
  testMatch: '*.spec.mjs',
  timeout: 30_000,
  expect: {
    timeout: 10_000,
  },
  fullyParallel: false,
  workers: 1,
  retries: process.env.CI ? 1 : 0,
  outputDir: path.join(__dirname, 'test-results'),
  reporter: [
    ['list'],
    ['html', { outputFolder: path.join(__dirname, 'playwright-report'), open: 'never' }],
  ],
  use: {
    baseURL,
    viewport: { width: 1240, height: 760 },
    screenshot: 'only-on-failure',
    trace: 'retain-on-failure',
  },
  metadata: {
    screenshotDir,
  },
});
