// Curated UI states used by the screenshot capture, visual baselines, and the
// visual baseline report. Keep each state deterministic so the same fixture
// produces the same evidence for local runs, CI, and the UI reviewer.
export function captureShots(fixture) {
  return [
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
    {
      file: 'desktop-repository-overview.png',
      viewport: { width: 1440, height: 1000 },
      path: `/${fixture.repo}`,
      ready: '.overview .readme',
      description: 'Repository overview with README, recent commits, issues, changes, and contributors',
    },
    {
      file: 'desktop-issue-detail.png',
      viewport: { width: 1440, height: 1000 },
      path: `/${fixture.repo}/issues/${fixture.issueID}`,
      ready: '#issue-description',
      description: 'Issue detail with description, labels, assignees, and comment',
    },
    {
      file: 'mobile-issues.png',
      viewport: { width: 390, height: 844 },
      path: `/${fixture.repo}/issues`,
      ready: '.issue-list, #issue-list, h1',
      description: 'Issue list at mobile width',
    },
    {
      file: 'mobile-request-files.png',
      viewport: { width: 390, height: 844 },
      path: `/${fixture.repo}/changes/${fixture.requestID}/files${fixture.openFindingPath}`,
      ready: `#inline-c-${fixture.openFindingID}`,
      description: 'Change request Files tab with inline finding at mobile width',
    },
  ];
}
