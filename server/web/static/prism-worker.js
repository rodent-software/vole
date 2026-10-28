/* Highlights one blob, off the main thread.
 *
 * Prism is string-only: given text and a grammar it returns HTML, so the whole
 * job — tokenise, split into lines, send the lines back — runs here and a large
 * file never blocks the page. The page keeps its server-rendered line table and
 * swaps in the contents of each line cell, so line numbers and anchors are
 * present before this file runs and stay put afterwards.
 *
 * Prism's core detects a WorkerGlobalScope, but `manual` keeps it from trying to
 * walk a document that does not exist and `disableWorkerMessageHandler` keeps it
 * from installing its own JSON-string listener on top of ours. */

self.Prism = { manual: true, disableWorkerMessageHandler: true };
importScripts('prism.min.js', 'prism-languages.min.js');

// splitLines closes the spans that are open at a newline and reopens them on the
// next line, so a multi-line comment or string keeps its class across lines
// without one line's span swallowing the next. Prism escapes markup, so the only
// tags in its output are its own spans.
function splitLines(html) {
  const lines = [];
  const open = [];
  let line = '';
  const tag = /<span[^>]*>|<\/span>|[^<]+/g;
  let match;
  while ((match = tag.exec(html)) !== null) {
    const part = match[0];
    if (part.charAt(0) === '<') {
      if (part.charAt(1) === '/') open.pop();
      else open.push(part);
      line += part;
      continue;
    }
    const pieces = part.split('\n');
    for (let i = 0; i < pieces.length; i++) {
      if (i > 0) {
        line += '</span>'.repeat(open.length);
        lines.push(line);
        line = open.join('');
      }
      line += pieces[i];
    }
  }
  lines.push(line);
  return lines;
}

self.onmessage = (event) => {
  const job = event.data || {};
  const grammar = self.Prism.languages[job.lang];
  if (!grammar || typeof job.code !== 'string') {
    // An unknown language is not an error: the page keeps the plain text it was
    // served with.
    self.postMessage({ id: job.id, lines: null });
    return;
  }
  let lines = null;
  try {
    lines = splitLines(self.Prism.highlight(job.code, grammar, job.lang));
  } catch (err) {
    // A grammar that throws on this input must not take the page's highlighting
    // down with it: answer plain, as if the language were unknown.
    lines = null;
  }
  self.postMessage({ id: job.id, lines });
};
