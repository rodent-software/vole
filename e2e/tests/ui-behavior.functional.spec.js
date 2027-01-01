import { expect, fixtureInfo, test } from './fixture.js';

const fixture = fixtureInfo();

test.describe('browser behaviour', () => {
  test('markdown editor formats text and renders preview', async ({ page }) => {
    await page.goto(`/${fixture.repo}/changes/${fixture.requestID}`);
    const editor = page.locator('.discussion-composer [data-md-editor]');
    const input = editor.locator('[data-md-input]');
    await expect(input).toBeVisible();

    await input.fill('hello world');
    await input.evaluate((el) => {
      el.focus();
      el.setSelectionRange(0, 5);
    });
    await editor.getByRole('button', { name: 'Bold' }).click();
    await expect(input).toHaveValue('**hello** world');

    await input.fill('## Preview heading\n\n**Bold** text and a @mira mention.');
    await editor.getByRole('button', { name: 'Preview', exact: true }).click();
    const preview = editor.locator('[data-md-preview]');
    await expect(preview).toBeVisible();
    await expect(preview.locator('h2')).toHaveText('Preview heading');
    await expect(preview.locator('strong')).toHaveText('Bold');
    await expect(preview.locator('a')).toContainText('@mira');
  });

  test('command palette searches and opens an issue result', async ({ page }) => {
    await page.goto(`/${fixture.repo}`);
    await page.locator('[data-palette-open]').click();
    const dialog = page.locator('#search-palette');
    await expect(dialog).toBeVisible();
    await page.locator('#search-palette-input').fill('reply rail');
    const result = page.locator('[data-palette-row]').filter({ hasText: 'Review reply rail feels cramped on mobile' }).first();
    await expect(result).toBeVisible();
    await result.click();
    await expect(page).toHaveURL(new RegExp(`/${fixture.repo}/issues/${fixture.issueID}(#.*)?$`));
    await expect(page.locator('h1')).toContainText('Review reply rail feels cramped on mobile');
    await expect(page.locator(`#c-${fixture.issueCommentID}`)).toContainText('Reproduced at 390px');
  });

  test('mobile files tree starts collapsed and toggles open', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(`/${fixture.repo}/changes/${fixture.requestID}/files${fixture.openFindingPath}`);
    const tree = page.locator('#review-tree');
    const toggle = tree.locator('[data-tree-toggle]');
    await expect(tree).toHaveClass(/is-collapsed/);
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    await expect(tree.locator('.tree-scroll')).toBeHidden();

    await toggle.click();
    await expect(tree).not.toHaveClass(/is-collapsed/);
    await expect(toggle).toHaveAttribute('aria-expanded', 'true');
    await expect(tree.locator('.tree-scroll')).toBeVisible();
  });
});
