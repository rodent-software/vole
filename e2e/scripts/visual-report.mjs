// Compare the captured screenshots with the committed baselines and write a
// small Markdown report into the ui-screenshots artifact. The visual job still
// fails on real baseline mismatches; this script always succeeds so the report
// is available to the UI reviewer even when the visual check fails.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import pixelmatch from 'pixelmatch';
import { PNG } from 'pngjs';

const e2eDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const fixturePath = process.env.VOLE_E2E_FIXTURE || path.join(e2eDir, '.tmp', 'fixture.json');
const outDir = process.env.VOLE_E2E_SCREENSHOTS || path.join(e2eDir, 'artifacts', 'ui-screenshots');
const baselineDir = path.join(e2eDir, 'baselines');
const maxDiffPixels = 200;
const threshold = 0.2;

const fixture = JSON.parse(fs.readFileSync(fixturePath, 'utf8'));
const { captureShots } = await import('../tests/shots.js');
const shots = captureShots(fixture);

function readPng(file) {
  return PNG.sync.read(fs.readFileSync(file));
}

function compareShot(shot) {
  const actualPath = path.join(outDir, shot.file);
  const baselinePath = path.join(baselineDir, shot.file);
  if (!fs.existsSync(actualPath)) return { status: 'missing capture', detail: 'captured screenshot is missing' };
  if (!fs.existsSync(baselinePath)) return { status: 'missing baseline', detail: 'committed baseline is missing' };
  let actual, baseline;
  try {
    actual = readPng(actualPath);
    baseline = readPng(baselinePath);
  } catch (err) {
    return { status: 'unreadable', detail: String(err.message || err) };
  }
  if (actual.width !== baseline.width || actual.height !== baseline.height) {
    return {
      status: 'mismatch',
      detail: `dimensions differ: capture ${actual.width}x${actual.height}, baseline ${baseline.width}x${baseline.height}`,
    };
  }
  const diff = new PNG({ width: actual.width, height: actual.height });
  const diffPixels = pixelmatch(actual.data, baseline.data, diff.data, actual.width, actual.height, { threshold, includeAA: false });
  const totalPixels = actual.width * actual.height;
  const ratio = totalPixels === 0 ? 0 : (diffPixels / totalPixels) * 100;
  if (diffPixels <= maxDiffPixels) {
    return {
      status: diffPixels === 0 ? 'match' : 'match (within tolerance)',
      detail: `${diffPixels} differing pixel(s), ${ratio.toFixed(4)}%`,
      diffPixels,
    };
  }
  const diffFile = `diff-${shot.file}`;
  fs.writeFileSync(path.join(outDir, diffFile), PNG.sync.write(diff));
  return {
    status: 'mismatch',
    detail: `${diffPixels} differing pixel(s), ${ratio.toFixed(4)}%`,
    diffPixels,
    diffFile,
  };
}

const rows = [];
for (const shot of shots) {
  const result = compareShot(shot);
  rows.push({ shot, result });
}

const lines = [
  '# Visual baseline comparison',
  '',
  `Head: \`${fixture.head}\``,
  `Change request: \`${fixture.requestID}\``,
  '',
  `Tolerance: at most ${maxDiffPixels} differing pixel(s) per screenshot (pixelmatch threshold ${threshold}).`,
  '',
  '| Screenshot | Viewport | Baseline | Result | Difference | Diff image |',
  '|---|---|---|---|---|---|',
];
for (const { shot, result } of rows) {
  const viewport = `${shot.viewport.width}x${shot.viewport.height}`;
  const baseline = `e2e/baselines/${shot.file}`;
  const diffImage = result.diffFile ? `\`${result.diffFile}\`` : '—';
  const detail = result.detail ? result.detail.replaceAll('|', '\\|') : '—';
  lines.push(`| \`${shot.file}\` | ${viewport} | \`${baseline}\` | ${result.status} | ${detail} | ${diffImage} |`);
}
const mismatches = rows.filter(({ result }) => result.status === 'mismatch').length;
lines.push('', mismatches === 0
  ? 'All captured screenshots match their committed baselines within tolerance.'
  : `${mismatches} screenshot(s) differ from their committed baseline beyond tolerance.`, '');

fs.mkdirSync(outDir, { recursive: true });
fs.writeFileSync(path.join(outDir, 'visual-report.md'), lines.join('\n'));
console.log(`visual report written to ${path.join(outDir, 'visual-report.md')}: ${mismatches} mismatch(es)`);
