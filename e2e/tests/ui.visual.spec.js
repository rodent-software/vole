import { expect, fixtureInfo, test } from './fixture.js';
import { captureShots } from './shots.js';
import { stabilize } from './stabilize.js';

const fixture = fixtureInfo();
const shots = captureShots(fixture);

test.describe('visual baselines', () => {
  for (const shot of shots) {
    test(`matches ${shot.file}`, async ({ page }) => {
      await page.setViewportSize(shot.viewport);
      await page.goto(shot.path);
      await expect(page.locator(shot.ready).first()).toBeVisible();
      await stabilize(page, fixture.head);
      await expect(page).toHaveScreenshot(shot.file, {
        fullPage: true,
        animations: 'disabled',
        caret: 'hide',
        maxDiffPixels: 200,
      });
    });
  }
});
