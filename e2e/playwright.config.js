import { defineConfig, devices } from '@playwright/test';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const e2eDir = path.dirname(fileURLToPath(import.meta.url));
const port = Number(process.env.VOLE_E2E_PORT || 18080);
const baseURL = process.env.VOLE_E2E_BASE_URL || `http://127.0.0.1:${port}`;
const externalServer = process.env.VOLE_E2E_EXTERNAL === '1';

export default defineConfig({
  testDir: path.join(e2eDir, 'tests'),
  fullyParallel: false,
  workers: 1,
  retries: 0,
  timeout: 30_000,
  expect: { timeout: 5_000 },
  reporter: [['line']],
  snapshotPathTemplate: '{testDir}/../baselines/{arg}{ext}',
  use: {
    baseURL,
    locale: 'en-US',
    timezoneId: 'UTC',
    colorScheme: 'dark',
    reducedMotion: 'reduce',
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    video: 'off',
  },
  projects: [
    {
      name: 'functional',
      testMatch: /.*\.functional\.spec\.js/,
      use: {
        ...devices['Desktop Chrome'],
        viewport: { width: 1440, height: 1000 },
      },
    },
    {
      name: 'visual',
      testMatch: /.*\.visual\.spec\.js/,
      use: {
        ...devices['Desktop Chrome'],
        viewport: { width: 1440, height: 1000 },
      },
    },
    {
      name: 'capture',
      testMatch: /.*\.capture\.spec\.js/,
      use: {
        ...devices['Desktop Chrome'],
        viewport: { width: 1440, height: 1000 },
      },
    },
  ],
  webServer: externalServer
    ? undefined
    : {
        command: 'bash scripts/start-server.sh',
        cwd: e2eDir,
        url: `${baseURL}/-/healthz`,
        reuseExistingServer: false,
        timeout: 120_000,
        stdout: 'pipe',
        stderr: 'pipe',
      },
});
