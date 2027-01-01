import { expect, fixtureInfo, test } from './fixture.js';

const fixture = fixtureInfo();

const shots = [
  {
    name: 'desktop-request-conversation.png',
    viewport: { width: 1440, height: 1000 },
    path: `/${fixture.repo}/changes/${fixture.requestID}`,
    ready: '#request-discussion',
  },
  {
    name: 'desktop-request-files.png',
    viewport: { width: 1440, height: 1000 },
    path: `/${fixture.repo}/changes/${fixture.requestID}/files${fixture.openFindingPath}`,
    ready: `#inline-c-${fixture.openFindingID}`,
  },
  {
    name: 'desktop-issues.png',
    viewport: { width: 1440, height: 1000 },
    path: `/${fixture.repo}/issues`,
    ready: '.issue-list, #issue-list, h1',
  },
  {
    name: 'mobile-request-conversation.png',
    viewport: { width: 390, height: 844 },
    path: `/${fixture.repo}/changes/${fixture.requestID}`,
    ready: '#request-discussion',
  },
];

// Replace the fixture's clock-relative text and branch hashes after load so a
// screenshot baseline only changes when the rendered UI changes.
async function stabilize(page) {
  await page.evaluate((head) => {
    const timePattern = /\b(?:just now|\d+[smhd] ago)\b/g;
    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    const nodes = [];
    while (walker.nextNode()) {
      if (timePattern.test(walker.currentNode.nodeValue)) nodes.push(walker.currentNode);
    }
    for (const node of nodes) node.nodeValue = node.nodeValue.replace(timePattern, 'time');
    for (const el of document.querySelectorAll('time')) el.textContent = 'time';
    for (const el of document.querySelectorAll('.sha')) {
      const text = (el.textContent || '').trim();
      if (text && (head.startsWith(text) || text.startsWith(head.slice(0, 7)))) el.textContent = 'head';
    }
  }, fixture.head);
  await page.evaluate(() => document.fonts.ready);
}

test.describe('visual baselines', () => {
  for (const shot of shots) {
    test(`matches ${shot.name}`, async ({ page }) => {
      await page.setViewportSize(shot.viewport);
      await page.goto(shot.path);
      await expect(page.locator(shot.ready).first()).toBeVisible();
      await stabilize(page);
      await expect(page).toHaveScreenshot(shot.name, {
        fullPage: true,
        animations: 'disabled',
        caret: 'hide',
        maxDiffPixels: 200,
      });
    });
  }
});
