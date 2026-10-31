/* Highlights one blob, off the main thread.
 *
 * Prism is string-only: given text and a grammar it returns HTML, so the whole
 * job — tokenise, split into lines, send the lines back — runs here and a large
 * file never blocks the page. The page keeps its server-rendered line table and
 * swaps in the contents of each line cell, so line numbers and anchors are
 * present before this file runs and stay put afterwards.
 *
 * The worker starts with Prism's core — markup, css, clike, javascript — and a
 * manifest of every other language, not with every grammar Prism ships. A job
 * that names a language this worker has not loaded imports that language's files
 * from static/prism-languages/ first, once: a page pays for the grammars it
 * shows, and the code browser rarely shows more than a few. The manifest entry
 * also carries the components that only tweak another grammar (js-extras,
 * php-extras, xml-doc), which is why a language already present can still have
 * files to import.
 *
 * Prism's core detects a WorkerGlobalScope, but `manual` keeps it from trying to
 * walk a document that does not exist and `disableWorkerMessageHandler` keeps it
 * from installing its own JSON-string listener on top of ours. */

self.Prism = { manual: true, disableWorkerMessageHandler: true };
importScripts('prism.min.js', 'prism-manifest.js');

const has = (object, key) => Object.prototype.hasOwnProperty.call(object, key);

// imported is what this worker has already run. importScripts re-executes a
// script it is given twice, and an extras component run twice would insert its
// grammar into the same language again, so each file is imported at most once.
const imported = new Set();

// load imports a language's files in manifest order, dependencies first. A file
// that will not load is not fatal and not remembered, so a later job tries it
// again rather than inheriting this job's failure.
function load(files) {
  const missing = files.filter((name) => !imported.has(name));
  if (!missing.length) return true;
  try {
    // importScripts takes URLs as arguments; an array would stringify to one
    // comma-joined URL and fetch nothing.
    importScripts(...missing.map((name) => 'prism-languages/' + name + '.js'));
  } catch (err) {
    return false;
  }
  missing.forEach((name) => imported.add(name));
  return true;
}

// grammarFor returns the grammar for a language, loading it first if needed. An
// unknown name and a grammar that will not load both answer nothing, which the
// caller turns into the plain text the page was served with.
function grammarFor(lang) {
  const files = has(self.PRISM_LANGUAGES, lang) ? self.PRISM_LANGUAGES[lang] : null;
  if (files && !load(files)) return null;
  return has(self.Prism.languages, lang) ? self.Prism.languages[lang] : null;
}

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
  const grammar = typeof job.lang === 'string' ? grammarFor(job.lang) : null;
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
