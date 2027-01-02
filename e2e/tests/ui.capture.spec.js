import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, fixtureInfo, test } from './fixture.js';
import { captureShots } from './shots.js';
import { stabilize } from './stabilize.js';

const fixture = fixtureInfo();
const e2eDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const outDir = process.env.VOLE_E2E_SCREENSHOTS || path.join(e2eDir, 'artifacts', 'ui-screenshots');
const shots = captureShots(fixture);

test.use({ colorScheme: 'dark' });

test('capture review screenshots', async ({ page }) => {
  fs.mkdirSync(outDir, { recursive: true });
  const manifest = ['# UI screenshots', '', `Head: \`${fixture.head}\``, `Change request: \`${fixture.requestID}\``, ''];
  for (const shot of shots) {
    await page.setViewportSize(shot.viewport);
    await page.goto(shot.path);
    await expect(page.locator(shot.ready).first()).toBeVisible();
    await stabilize(page, fixture.head);
    const out = path.join(outDir, shot.file);
    await page.screenshot({ path: out, fullPage: true, animations: 'disabled', caret: 'hide' });
    manifest.push(`- \`${shot.file}\` — ${shot.description} (${shot.viewport.width}x${shot.viewport.height})`);
    manifest.push(`  baseline: \`e2e/baselines/${shot.file}\``);
  }
  manifest.push('', 'The matching committed baselines live under `e2e/baselines/`.', 'The generated `visual-report.md` compares each capture with its baseline.', '');
  fs.writeFileSync(path.join(outDir, 'manifest.md'), manifest.join('\n'));
});
