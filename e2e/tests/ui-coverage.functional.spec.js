import { expect, fixtureInfo, test } from './fixture.js';

const fixture = fixtureInfo();

test.describe('page coverage', () => {
  test('repository overview renders README and recent project context', async ({ page }) => {
    await page.goto(`/${fixture.repo}`);
    const readme = page.locator('.overview .readme');
    await expect(readme).toContainText('Vole Demo');
    await expect(readme).toContainText('Review cards');
    await expect(page.locator('.overview-side')).toContainText('Recent commits');
    await expect(page.locator('.overview-side')).toContainText('Recent issues');
    await expect(page.locator('.overview-side')).toContainText('Recent changes');
    await expect(page.locator('.overview-side')).toContainText('Contributors');
  });

  test('issue detail renders description, labels, assignees, and comment', async ({ page }) => {
    await page.goto(`/${fixture.repo}/issues/${fixture.issueID}`);
    await expect(page.locator('#issue-head')).toContainText('Review reply rail feels cramped on mobile');
    await expect(page.locator('#issue-description')).toContainText('The reply rail under inline findings squeezes the thread body');
    await expect(page.locator('#issue-labels')).toContainText('design');
    await expect(page.locator('#issue-labels')).toContainText('ui');
    await expect(page.locator('#issue-assignees')).toContainText('dev');
    await expect(page.locator(`#c-${fixture.issueCommentID}`)).toContainText('Reproduced at 390px');
  });

  test('mobile issue list and issue detail stay within the viewport', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(`/${fixture.repo}/issues`);
    await expect(page.locator('#issue-list')).toContainText('Review reply rail feels cramped on mobile');
    const listOverflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(listOverflow, 'issue list horizontal overflow').toBeLessThanOrEqual(1);

    await page.goto(`/${fixture.repo}/issues/${fixture.issueID}`);
    await expect(page.locator('#issue-description')).toContainText('The reply rail under inline findings');
    const detailOverflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(detailOverflow, 'issue detail horizontal overflow').toBeLessThanOrEqual(1);
  });
});
