import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { test as base, expect } from '@playwright/test';

const e2eDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');

export function fixtureInfo() {
  const file = process.env.VOLE_E2E_FIXTURE || path.join(e2eDir, '.tmp', 'fixture.json');
  return JSON.parse(fs.readFileSync(file, 'utf8'));
}

export const test = base.extend({
  page: async ({ page, baseURL }, use) => {
    const problems = [];
    page.on('console', (msg) => {
      if (msg.type() === 'error') problems.push(`console: ${msg.text()}`);
    });
    page.on('pageerror', (err) => problems.push(`pageerror: ${err.message}`));
    page.on('requestfailed', (req) => {
      if (!baseURL || req.url().startsWith(baseURL)) {
        const failure = req.failure();
        problems.push(`requestfailed: ${req.method()} ${req.url()} ${failure ? failure.errorText : ''}`.trim());
      }
    });
    page.on('response', (res) => {
      if (!baseURL || !res.url().startsWith(baseURL)) return;
      if (res.status() >= 400) problems.push(`response: HTTP ${res.status()} ${res.request().method()} ${res.url()}`);
    });
    await use(page);
    expect(problems, 'browser reported errors or failed requests').toEqual([]);
  },
});

export { expect };
