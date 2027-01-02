// Replace fixture clock-relative text and the head hash so screenshots and
// baselines only change when the rendered UI changes.
export async function stabilize(page, head) {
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
  }, head);
  await page.evaluate(() => document.fonts.ready);
}
