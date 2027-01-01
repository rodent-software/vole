import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, fixtureInfo, test } from './fixture.js';

const fixture = fixtureInfo();
const e2eDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const outDir = process.env.VOLE_E2E_SCREENSHOTS || path.join(e2eDir, 'artifacts', 'ui-screenshots');

const shots = [
  {
    file: 'desktop-request-conversation.png',
    viewport: { width: 1440, height: 1000 },
    path: `/${fixture.repo}/changes/${fixture.requestID}`,
    ready: '#request-discussion',
    description: 'Change request conversation with review cards, findings, replies, and discussion',
  },
  {
    file: 'desktop-request-files.png',
    viewport: { width: 1440, height: 1000 },
    path: `/${fixture.repo}/changes/${fixture.requestID}/files${fixture.openFindingPath}`,
    ready: `#inline-c-${fixture.openFindingID}`,
    description: 'Change request Files tab with inline finding on the diff',
  },
  {
    file: 'desktop-issues.png',
    viewport: { width: 1440, height: 1000 },
    path: `/${fixture.repo}/issues`,
    ready: '.issue-list, #issue-list, h1',
    description: 'Issue list',
  },
  {
    file: 'mobile-request-conversation.png',
    viewport: { width: 390, height: 844 },
    path: `/${fixture.repo}/changes/${fixture.requestID}`,
    ready: '#request-discussion',
    description: 'Change request conversation at mobile width',
  },
];

test.use({ colorScheme: 'dark' });

test('capture review screenshots', async ({ page }) => {
  fs.mkdirSync(outDir, { recursive: true });
  const manifest = ['# UI screenshots', '', `Head: \`${fixture.head}\``, `Change request: \`${fixture.requestID}\``, ''];
  for (const shot of shots) {
    await page.setViewportSize(shot.viewport);
    await page.goto(shot.path);
    await expect(page.locator(shot.ready).first()).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    const out = path.join(outDir, shot.file);
    await page.screenshot({ path: out, fullPage: true, animations: 'disabled', caret: 'hide' });
    manifest.push(`- \`${shot.file}\` — ${shot.description} (${shot.viewport.width}x${shot.viewport.height})`);
  }
  manifest.push('');
  fs.writeFileSync(path.join(outDir, 'manifest.md'), manifest.join('\n'));
});
