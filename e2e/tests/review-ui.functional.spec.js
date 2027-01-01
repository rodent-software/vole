import { expect, fixtureInfo, test } from './fixture.js';

const fixture = fixtureInfo();

async function openConversation(page) {
  await page.goto(`/${fixture.repo}/changes/${fixture.requestID}`);
  await expect(page.locator('#request-discussion')).toBeVisible();
}

test.describe('change-request review UI', () => {
  test('renders review cards, findings, replies, and discussion', async ({ page }) => {
    await openConversation(page);

    const review = page.locator(`#review-${fixture.reviewID}`);
    await expect(review).toContainText('The new review card hierarchy reads much better.');
    await expect(review.locator('.review-target')).toHaveText('Current');
    await expect(review.locator('.review-count-open')).toContainText('1');
    await expect(review.locator('.review-count-resolved')).toContainText('1');

    const openFinding = page.locator(`#c-${fixture.openFindingID}`);
    await expect(openFinding).toContainText('The reply rail margin collapses below 420px');
    await expect(openFinding.locator('.chip-unresolved')).toContainText('Open');
    await expect(openFinding.locator('.finding-anchor')).toContainText('README.md:5');
    await expect(openFinding.locator('.finding-anchor')).toHaveAttribute('title', 'View in Files');
    await expect(openFinding.locator('.comment-reply')).toBeHidden();

    const resolvedFinding = page.locator(`#c-${fixture.resolvedFindingID}`);
    await expect(resolvedFinding).toContainText('server/web/static/vole.css:4');

    // Resolved findings are still visible, with the resolved state.
    const resolution = resolvedFinding.locator('.chip-resolved');
    await expect(resolution).toContainText('Resolved');

    // The reply is its own card on the reply rail, not nested inside the finding.
    const reply = page.locator(`#c-${fixture.replyID}`);
    await expect(reply).toContainText('Adjusted the margin and checked 390px again.');
    const nested = await reply.evaluate((el) => Boolean(el.closest('.review-finding')));
    expect(nested).toBe(false);

    await expect(page.locator(`#c-${fixture.discussionCommentID}`)).toContainText('The desktop hierarchy is much clearer now.');
  });

  test('resolves and reopens an open finding through the conversation HTMX swap', async ({ page }) => {
    await openConversation(page);

    const openFinding = page.locator(`#c-${fixture.openFindingID}`);
    await expect(openFinding.getByRole('button', { name: 'Resolve' })).toBeVisible();
    await openFinding.getByRole('button', { name: 'Resolve' }).click();

    // The conversation fragment swaps in place.
    await expect(page.locator(`#c-${fixture.openFindingID} .chip-resolved`)).toContainText('Resolved');
    await expect(page.locator(`#c-${fixture.openFindingID} .chip-resolved`)).toHaveAttribute('title', /Resolved by dev/);
    await expect(page.locator(`#review-${fixture.reviewID} .review-count-open`)).toHaveCount(0);
    await expect(page.locator(`#review-${fixture.reviewID} .review-count-resolved`)).toContainText('2');

    await page.locator(`#c-${fixture.openFindingID}`).getByRole('button', { name: 'Reopen' }).click();
    await expect(page.locator(`#c-${fixture.openFindingID} .chip-unresolved`)).toContainText('Open');
    await expect(page.locator(`#review-${fixture.reviewID} .review-count-open`)).toContainText('1');
    await expect(page.locator(`#review-${fixture.reviewID} .review-count-resolved`)).toContainText('1');
  });

  test('replies to an inline finding from the Files tab', async ({ page }) => {
    await page.goto(`/${fixture.repo}/changes/${fixture.requestID}/files${fixture.openFindingPath}`);
    const thread = page.locator(`#inline-c-${fixture.openFindingID}`);
    await expect(thread).toBeVisible();
    await expect(thread).toContainText('The reply rail margin collapses below 420px');

    await thread.getByRole('button', { name: /Reply to mira/ }).click();
    const box = thread.locator(`[data-reply-for="${fixture.openFindingID}"]`);
    await expect(box).toBeVisible();
    const textarea = box.locator('[data-md-input]');
    await textarea.fill('Checked the narrow viewport reply rail again.');
    await box.getByRole('button', { name: /Post reply/ }).click();

    await expect(thread).toContainText('Checked the narrow viewport reply rail again.');
    await expect(page.locator('#inline-c-' + fixture.openFindingID)).toBeVisible();
  });

  test('mobile conversation and files tabs do not overflow horizontally', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await openConversation(page);
    const conversationOverflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(conversationOverflow, 'conversation horizontal overflow').toBeLessThanOrEqual(1);

    await page.goto(`/${fixture.repo}/changes/${fixture.requestID}/files${fixture.openFindingPath}`);
    await expect(page.locator(`#inline-c-${fixture.openFindingID}`)).toBeVisible();
    const filesOverflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(filesOverflow, 'files horizontal overflow').toBeLessThanOrEqual(1);
  });
});
