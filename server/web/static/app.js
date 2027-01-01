// Page behaviour the server does not render: clipboard copy, select-to-submit,
// and a confirmation on destructive forms. The pages need this file.

// A tab strip scrolls horizontally on a narrow screen. Center the active tab the
// first time the page paints, and after a swap or resize, so the reader can see
// the section they are on without scrolling the strip first. Reading scrollLeft
// through rectangles survives positioned ancestors and swapped DOM fragments.
(() => {
  const reveal = (scope = document) => {
    if (!scope || typeof scope.querySelectorAll !== 'function') return;
    const strips = scope.matches && scope.matches('.tabs')
      ? [scope]
      : scope.querySelectorAll('.tabs');
    strips.forEach((strip) => {
      if (!strip.dataset.tabScrollBound) {
        strip.dataset.tabScrollBound = '1';
        strip.addEventListener('scroll', () => {
          strip.classList.toggle('has-back', strip.scrollLeft > 1);
        }, { passive: true });
      }
      const active = strip.querySelector('a.active');
      if (!active || !strip.clientWidth || strip.scrollWidth <= strip.clientWidth) return;
      const stripLeft = strip.getBoundingClientRect().left;
      const activeRect = active.getBoundingClientRect();
      const delta = (activeRect.left - stripLeft) - (strip.clientWidth - activeRect.width) / 2;
      strip.scrollLeft = Math.max(0, Math.min(strip.scrollLeft + delta, strip.scrollWidth - strip.clientWidth));
      strip.classList.toggle('has-back', strip.scrollLeft > 1);
    });
  };
  const ready = () => reveal(document);
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', ready);
  else ready();
  window.addEventListener('load', ready);
  window.addEventListener('resize', ready);
  document.body.addEventListener('htmx:afterSwap', (event) => reveal(event.target));
  document.body.addEventListener('htmx:afterSettle', (event) => reveal(event.target));
})();

// A return to a page refreshes once even when the browser reports the window as
// unfocused for the first frame. The normal unfocused pause resumes after the
// refresh has started; the window is only a few seconds wide.
let returningUntil = 0;
const returning = () => Date.now() <= returningUntil;
const noteReturn = () => {
  returningUntil = Date.now() + 2000;
};

// copyText puts a string on the clipboard, falling back to a hidden textarea
// where the clipboard API is unavailable (an insecure origin, an older browser).
// The callback runs when the copy is believed to have happened.
const copyText = (value, done) => {
  const finish = done || (() => {});
  if (navigator.clipboard) {
    navigator.clipboard.writeText(value).then(finish, () => {});
    return;
  }
  const area = document.createElement('textarea');
  area.value = value;
  document.body.appendChild(area);
  area.select();
  document.execCommand('copy');
  area.remove();
  finish();
};

// fitTextarea gives a prefilled edit field the height of its content. The field
// stays resizable: this only picks the starting height, and typing grows it again.
// Size through the rows attribute rather than an inline style: the page CSP
// allows style-src 'self' only, so assigning style.height is blocked.
const fitTextarea = (area) => {
  if (!area || area.hidden || area.offsetParent === null) return;
  const style = window.getComputedStyle(area);
  const lineHeight = parseFloat(style.lineHeight);
  if (!(lineHeight > 0)) return;
  const padding = (parseFloat(style.paddingTop) || 0) + (parseFloat(style.paddingBottom) || 0);
  const previous = area.rows;
  area.rows = 1;
  const content = Math.max(0, area.scrollHeight - padding);
  area.rows = Math.max(1, Math.ceil(content / lineHeight));
  if (!area.rows) area.rows = previous;
};

// Older review findings collapse with a header button instead of <details> so
// the Resolve, Reply and menu controls stay outside the disclosure summary.
const FOLD_SELECTOR = 'details.review-card, details.review-finding, details.thread-replies-more, [data-finding-fold]';
const foldIsOpen = (fold) => {
  if (!fold) return false;
  if (fold.matches('details')) return fold.open;
  return fold.getAttribute('data-open') === 'true';
};
const setFoldOpen = (fold, open) => {
  if (!fold) return;
  if (fold.matches('details')) {
    fold.open = open;
    return;
  }
  if (!fold.matches('[data-finding-fold]')) return;
  fold.setAttribute('data-open', open ? 'true' : 'false');
  const toggle = fold.querySelector('[data-finding-toggle]');
  if (toggle) {
    toggle.setAttribute('aria-expanded', open ? 'true' : 'false');
    toggle.setAttribute('aria-label', open ? 'Hide finding details' : 'Show finding details');
  }
};
const expandFolds = (element) => {
  if (!element || !element.closest) return;
  let fold = element.closest(FOLD_SELECTOR);
  while (fold) {
    setFoldOpen(fold, true);
    const parent = fold.parentElement;
    fold = parent && parent.closest ? parent.closest(FOLD_SELECTOR) : null;
  }
};

(() => {
  const init = (scope = document) => {
    if (scope instanceof Element && scope.matches('[data-autosize]')) fitTextarea(scope);
    if (scope && typeof scope.querySelectorAll === 'function') {
      scope.querySelectorAll('[data-autosize]').forEach(fitTextarea);
    }
  };
  document.addEventListener('input', (event) => {
    const area = event.target.closest && event.target.closest('[data-autosize]');
    if (area) fitTextarea(area);
  });
  init();
  document.body.addEventListener('htmx:afterSwap', (event) => init(event.target));
})();

// Markdown editors. The server renders the textarea and a no-script file input;
// this adds the Write/Preview switch, the formatting toolbar, and the attachment
// chips. Preview is fetched from the same markdown renderer the page uses, so the
// sanitised result is exactly what will be stored and shown. The textarea stays
// the form field in both modes.
(() => {
  const formatFileSize = (n) => {
    if (!(n > 0)) return '0 B';
    const unit = 1024;
    if (n < unit) return `${Math.round(n)} B`;
    let value = n;
    let exp = 0;
    while (value >= unit && exp < 5) {
      value /= unit;
      exp += 1;
    }
    return `${value.toFixed(1)} ${'KMGTPE'[exp - 1]}iB`;
  };

  const dispatchInput = (area) => {
    area.dispatchEvent(new Event('input', { bubbles: true }));
  };

  const wrapSelection = (area, before, after, placeholder) => {
    const start = area.selectionStart;
    const end = area.selectionEnd;
    const value = area.value;
    const selected = value.slice(start, end);
    const text = selected || placeholder;
    area.value = value.slice(0, start) + before + text + after + value.slice(end);
    const selStart = start + before.length;
    area.focus();
    area.setSelectionRange(selStart, selStart + text.length);
    dispatchInput(area);
  };

  const prefixLines = (area, prefixFor) => {
    const start = area.selectionStart;
    const end = area.selectionEnd;
    const value = area.value;
    const lineStart = value.lastIndexOf('\n', Math.max(0, start - 1)) + 1;
    let lineEnd = value.indexOf('\n', end);
    if (lineEnd === -1) lineEnd = value.length;
    const lines = value.slice(lineStart, lineEnd).split('\n');
    const replaced = lines.map((line, index) => prefixFor(line, index)).join('\n');
    area.value = value.slice(0, lineStart) + replaced + value.slice(lineEnd);
    const newStart = lineStart;
    const newEnd = lineStart + replaced.length;
    area.focus();
    if (start === end) area.setSelectionRange(newEnd, newEnd);
    else area.setSelectionRange(newStart, newEnd);
    dispatchInput(area);
  };

  const insertLink = (area) => {
    const start = area.selectionStart;
    const end = area.selectionEnd;
    const selected = area.value.slice(start, end);
    if (selected && /^https?:\/\/\S+$/.test(selected)) {
      const text = `[](${selected})`;
      area.value = area.value.slice(0, start) + text + area.value.slice(end);
      area.focus();
      area.setSelectionRange(start + 1, start + 1);
      dispatchInput(area);
      return;
    }
    const text = selected || 'link text';
    const inserted = `[${text}](url)`;
    area.value = area.value.slice(0, start) + inserted + area.value.slice(end);
    area.focus();
    if (selected) {
      const urlStart = start + text.length + 3;
      area.setSelectionRange(urlStart, urlStart + 3);
    } else {
      area.setSelectionRange(start + 1, start + 1 + text.length);
    }
    dispatchInput(area);
  };

  const insertCode = (area) => {
    const start = area.selectionStart;
    const end = area.selectionEnd;
    const value = area.value;
    const selected = value.slice(start, end);
    if (!selected.includes('\n')) {
      wrapSelection(area, '`', '`', 'code');
      return;
    }
    const lead = start > 0 && value[start - 1] !== '\n' ? '\n' : '';
    const trail = end < value.length && value[end] !== '\n' ? '\n' : '';
    const before = `${lead}\`\`\`\n`;
    const after = `\n\`\`\`${trail}`;
    area.value = value.slice(0, start) + before + selected + after + value.slice(end);
    const selStart = start + before.length;
    area.focus();
    area.setSelectionRange(selStart, selStart + selected.length);
    dispatchInput(area);
  };

  const applyFormat = (area, kind) => {
    switch (kind) {
      case 'bold':
        wrapSelection(area, '**', '**', 'bold text');
        break;
      case 'italic':
        wrapSelection(area, '*', '*', 'italic text');
        break;
      case 'heading-1':
      case 'heading-2':
      case 'heading-3': {
        const level = Number(kind.slice(-1));
        prefixLines(area, (line) => {
          const existing = line.match(/^#{1,6}\s+/);
          if (existing && existing[0].trim().length === level) return line.slice(existing[0].length);
          return `${'#'.repeat(level)} ${line.replace(/^#{1,6}\s+/, '')}`;
        });
        break;
      }
      case 'link':
        insertLink(area);
        break;
      case 'quote':
        prefixLines(area, (line) => (line.startsWith('> ') ? line.slice(2) : `> ${line}`));
        break;
      case 'code':
        insertCode(area);
        break;
      case 'list':
        prefixLines(area, (line) => (line.startsWith('- ') ? line.slice(2) : `- ${line}`));
        break;
      case 'ordered': {
        const start = area.selectionStart;
        const end = area.selectionEnd;
        const value = area.value;
        const lineStart = value.lastIndexOf('\n', Math.max(0, start - 1)) + 1;
        let lineEnd = value.indexOf('\n', end);
        if (lineEnd === -1) lineEnd = value.length;
        const lines = value.slice(lineStart, lineEnd).split('\n');
        const numbered = lines.every((line) => /^\d+\.\s/.test(line));
        prefixLines(area, (line, index) => {
          const body = line.replace(/^\d+\.\s/, '').replace(/^- /, '');
          return numbered ? body : `${index + 1}. ${body}`;
        });
        break;
      }
      default:
        break;
    }
  };

  const setup = (root) => {
    if (!root || root.dataset.mdReady) return;
    root.dataset.mdReady = '1';
    root.classList.add('is-ready');
    const area = root.querySelector('[data-md-input]');
    const preview = root.querySelector('[data-md-preview]');
    if (!area || !preview) return;
    const tabs = Array.from(root.querySelectorAll('[data-md-tab]'));
    const helpDialog = root.querySelector('[data-md-help-dialog]');
    const fileInput = root.querySelector('[data-md-file]');
    const attach = root.querySelector('[data-md-attach]');
    const filesList = root.querySelector('[data-md-files]');
    const hint = root.querySelector('[data-md-hint]');
    let selectedFiles = [];
    let mode = 'write';
    let loaded = false;
    let stale = true;
    let lastSource = '';
    let requestSeq = 0;
    let objectURLs = [];
    const thumbURLs = new Map();

    const releaseObjectURLs = () => {
      objectURLs.forEach((url) => URL.revokeObjectURL(url));
      objectURLs = [];
    };

    const releaseThumbURLs = () => {
      thumbURLs.forEach((url) => URL.revokeObjectURL(url));
      thumbURLs.clear();
    };

    const refreshPreviewIfOpen = () => {
      if (mode !== 'preview') return;
      stale = true;
      renderPreview();
    };

    const renderFiles = () => {
      if (!filesList || !fileInput) return;
      // Reuse each selected file's thumbnail URL and revoke any whose file was
      // removed or replaced, so repeated renders do not leak blob URLs.
      thumbURLs.forEach((url, file) => {
        if (!selectedFiles.includes(file)) {
          URL.revokeObjectURL(url);
          thumbURLs.delete(file);
        }
      });
      filesList.textContent = '';
      selectedFiles.forEach((file, index) => {
        const item = document.createElement('li');
        item.className = 'md-editor-file';
        const name = document.createElement('span');
        name.className = 'md-editor-file-name';
        name.textContent = file.name;
        name.title = file.name;
        const size = document.createElement('span');
        size.className = 'md-editor-file-size';
        size.textContent = formatFileSize(file.size);
        const remove = document.createElement('button');
        remove.type = 'button';
        remove.className = 'md-file-remove';
        remove.dataset.mdRemove = String(index);
        remove.setAttribute('aria-label', `Remove ${file.name}`);
        remove.title = `Remove ${file.name}`;
        remove.textContent = '×';
        if (file.type && file.type.startsWith('image/')) {
          let src = thumbURLs.get(file);
          if (!src) {
            src = URL.createObjectURL(file);
            thumbURLs.set(file, src);
          }
          const thumb = document.createElement('img');
          thumb.className = 'md-editor-file-thumb';
          thumb.alt = '';
          thumb.src = src;
          item.append(thumb);
        }
        item.append(name, size, remove);
        filesList.append(item);
      });
      filesList.hidden = selectedFiles.length === 0;
      if (hint) hint.hidden = selectedFiles.length > 0;
      if (attach) attach.hidden = false;
    };

    const syncFiles = () => {
      if (!fileInput) return;
      try {
        if (typeof DataTransfer === 'function') {
          const transfer = new DataTransfer();
          selectedFiles.forEach((file) => transfer.items.add(file));
          fileInput.files = transfer.files;
        }
      } catch (_) {}
      renderFiles();
    };

    const addFiles = (incoming) => {
      if (!fileInput || !incoming.length) return;
      for (const file of incoming) {
        if (!file) continue;
        const index = selectedFiles.findIndex((existing) => existing.name === file.name);
        if (index >= 0) selectedFiles[index] = file;
        else selectedFiles.push(file);
      }
      syncFiles();
      dispatchInput(area);
      refreshPreviewIfOpen();
    };

    const renderPreview = () => {
      if (mode !== 'preview') return;
      const source = area.value;
      if (!source.trim()) {
        loaded = true;
        stale = false;
        lastSource = source;
        releaseObjectURLs();
        preview.innerHTML = '<p class="muted">Nothing to preview yet.</p>';
        return;
      }
      if (loaded && !stale && source === lastSource) return;
      const seq = ++requestSeq;
      stale = true;
      preview.setAttribute('aria-busy', 'true');
      if (!loaded) preview.innerHTML = '<p class="muted">Rendering preview…</p>';
      const params = new URLSearchParams();
      const csrf = document.querySelector('meta[name="csrf"]');
      params.set('csrf', csrf ? csrf.content : '');
      params.set('body', source);
      if (root.dataset.mdPreviewBase) params.set('base', root.dataset.mdPreviewBase);
      const url = root.dataset.mdPreviewUrl;
      fetch(url, {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8' },
        body: params.toString(),
      }).then((res) => {
        if (!res.ok) throw new Error(String(res.status));
        return res.text();
      }).then((html) => {
        if (seq !== requestSeq) return;
        loaded = true;
        stale = false;
        lastSource = source;
        releaseObjectURLs();
        preview.innerHTML = html.trim() ? html : '<p class="muted">Nothing to preview yet.</p>';
        if (selectedFiles.length) {
          const blobs = new Map();
          selectedFiles.forEach((file) => {
            const url = URL.createObjectURL(file);
            objectURLs.push(url);
            blobs.set(file.name, url);
          });
          preview.querySelectorAll('img[src], a[href]').forEach((node) => {
            const attr = node.tagName === 'IMG' ? 'src' : 'href';
            const raw = node.getAttribute(attr) || '';
            let rest = '';
            if (raw.startsWith('attachments/')) {
              rest = raw.slice('attachments/'.length);
            } else {
              const marker = '/attachments/';
              const index = raw.lastIndexOf(marker);
              if (index >= 0) rest = raw.slice(index + marker.length);
            }
            if (!rest) return;
            rest = rest.split(/[?#]/)[0];
            try { rest = decodeURIComponent(rest); } catch (_) {}
            if (blobs.has(rest)) node.setAttribute(attr, blobs.get(rest));
          });
        }
      }).catch(() => {
        if (seq !== requestSeq) return;
        releaseObjectURLs();
        preview.innerHTML = '<p class="error">Could not render the preview.</p>';
      }).finally(() => {
        if (seq === requestSeq) preview.removeAttribute('aria-busy');
      });
    };

    const setMode = (next) => {
      if (next !== 'write' && next !== 'preview') return;
      mode = next;
      root.dataset.mdMode = mode;
      tabs.forEach((tab) => {
        const active = tab.dataset.mdTab === mode;
        tab.classList.toggle('active', active);
        tab.setAttribute('aria-pressed', active ? 'true' : 'false');
      });
      if (mode === 'preview') {
        preview.hidden = false;
        renderPreview();
      } else {
        preview.hidden = true;
        fitTextarea(area);
        area.focus();
      }
    };

    root.addEventListener('click', (event) => {
      if (helpDialog) {
        if (event.target.closest('[data-md-help-open]')) {
          event.preventDefault();
          if (typeof helpDialog.showModal === 'function') helpDialog.showModal();
          else helpDialog.setAttribute('open', '');
          return;
        }
        if (event.target.closest('[data-md-help-close]') || event.target === helpDialog) {
          event.preventDefault();
          if (typeof helpDialog.close === 'function') helpDialog.close();
          else helpDialog.removeAttribute('open');
          return;
        }
      }
      const tab = event.target.closest('[data-md-tab]');
      if (tab) {
        event.preventDefault();
        setMode(tab.dataset.mdTab);
        return;
      }
      const tool = event.target.closest('[data-md-format]');
      if (tool) {
        event.preventDefault();
        applyFormat(area, tool.dataset.mdFormat);
        return;
      }
      if (event.target.closest('[data-md-attach]')) {
        event.preventDefault();
        if (fileInput) fileInput.click();
        return;
      }
      const remove = event.target.closest('[data-md-remove]');
      if (remove) {
        event.preventDefault();
        const index = Number(remove.dataset.mdRemove);
        if (Number.isInteger(index) && index >= 0 && index < selectedFiles.length) {
          selectedFiles.splice(index, 1);
          syncFiles();
          dispatchInput(area);
          refreshPreviewIfOpen();
        }
      }
    });

    area.addEventListener('input', () => {
      stale = true;
    });
    area.addEventListener('keydown', (event) => {
      if (!(event.metaKey || event.ctrlKey) || event.altKey) return;
      const key = event.key.toLowerCase();
      if (key === 'b') {
        event.preventDefault();
        applyFormat(area, 'bold');
      } else if (key === 'i') {
        event.preventDefault();
        applyFormat(area, 'italic');
      } else if (key === 'k') {
        event.preventDefault();
        applyFormat(area, 'link');
      }
    });

    const form = root.closest('form');
    if (form) {
      const backToWrite = () => {
        if (mode === 'preview') setMode('write');
      };
      form.addEventListener('submit', backToWrite, true);
      form.addEventListener('reset', () => {
        selectedFiles = [];
        releaseObjectURLs();
        releaseThumbURLs();
        syncFiles();
        // The reset event fires before the browser restores the controls, so
        // return to Write mode instead of rendering a preview from the old text.
        if (mode === 'preview') setMode('write');
      });
      form.addEventListener('click', (event) => {
        const submit = event.target.closest('button[type="submit"], button:not([type])');
        if (submit && submit.form === form) backToWrite();
      }, true);
    }

    if (fileInput) {
      if (attach) attach.hidden = false;
      // With script running the labelled Attach button is the visible control.
      // The input still submits; without script it stays the native fallback.
      fileInput.hidden = true;
      fileInput.addEventListener('change', () => {
        const chosen = Array.from(fileInput.files || []);
        if (chosen.length) addFiles(chosen);
      });
      const hasFiles = (event) => {
        const transfer = event.dataTransfer;
        if (!transfer) return false;
        const types = Array.from(transfer.types || []);
        return types.includes('Files') || (transfer.files && transfer.files.length > 0);
      };
      root.addEventListener('dragover', (event) => {
        if (!hasFiles(event)) return;
        event.preventDefault();
        if (event.dataTransfer) event.dataTransfer.dropEffect = 'copy';
        root.classList.add('is-dragging');
      });
      root.addEventListener('dragleave', (event) => {
        if (!root.contains(event.relatedTarget)) root.classList.remove('is-dragging');
      });
      root.addEventListener('drop', (event) => {
        if (!hasFiles(event)) return;
        event.preventDefault();
        root.classList.remove('is-dragging');
        const dropped = Array.from(event.dataTransfer.files || []);
        if (dropped.length) addFiles(dropped);
      });
      area.addEventListener('paste', (event) => {
        const data = event.clipboardData;
        if (!data) return;
        let pasted = Array.from(data.files || []);
        if (!pasted.length && data.items) {
          pasted = Array.from(data.items)
            .filter((item) => item.kind === 'file')
            .map((item) => item.getAsFile())
            .filter(Boolean);
        }
        if (!pasted.length) return;
        event.preventDefault();
        addFiles(pasted);
      });
    }
    renderFiles();
    fitTextarea(area);
  };

  const init = (scope = document) => {
    if (scope instanceof Element && scope.matches('[data-md-editor]')) setup(scope);
    if (scope && typeof scope.querySelectorAll === 'function') {
      scope.querySelectorAll('[data-md-editor]').forEach(setup);
    }
  };
  init();
  // Inline review comments are swapped in after a diff row, so the new editor
  // is a sibling of the event target rather than a descendant; rescan the body.
  document.body.addEventListener('htmx:afterSwap', () => init(document));
})();

(() => {
  document.addEventListener('click', (event) => {
    const button = event.target.closest('[data-copy], [data-copy-query]');
    if (!button) return;
    let value = button.getAttribute('data-copy');
    const query = button.getAttribute('data-copy-query');
    if (query !== null) {
      // Prose is query-escaped on the way into the attribute, so a script URL in
      // an issue or comment cannot appear verbatim in the page.
      try {
        value = decodeURIComponent(query.replace(/\+/g, ' '));
      } catch (_) {
        value = query;
      }
    }
    if (!value) return;
    event.preventDefault();
    copyText(value, () => {
      // innerHTML, not textContent: a copy button may carry an icon, and
      // restoring textContent would drop it. The original markup is kept on the
      // element so a second copy before the label resets cannot capture
      // "Copied" as the label to restore.
      let original = button.dataset.copyLabel;
      if (original === undefined) {
        original = button.innerHTML;
        button.dataset.copyLabel = original;
      }
      button.textContent = 'Copied';
      setTimeout(() => { button.innerHTML = original; }, 1200);
    });
  });

  document.addEventListener('change', (event) => {
    const select = event.target.closest('[data-autosubmit]');
    // requestSubmit, not submit: it fires the submit event, so htmx can swap the
    // filtered pane instead of the page navigating. A plain form.submit() skips
    // that event and every auto-applied filter would be a full page load.
    if (select && select.form) select.form.requestSubmit();
  });

  const confirmDialog = document.querySelector('[data-confirm-dialog]');
  const confirmed = new WeakSet();
  let pendingConfirm = null;
  document.addEventListener('submit', (event) => {
    const form = event.target;
    if (!(form instanceof HTMLFormElement)) return;
    if (confirmed.has(form)) {
      confirmed.delete(form);
      return;
    }
    const message = form.getAttribute('data-confirm');
    if (!message) return;
    if (!confirmDialog || typeof confirmDialog.showModal !== 'function') {
      if (!window.confirm(message)) event.preventDefault();
      return;
    }
    event.preventDefault();
    pendingConfirm = { form, submitter: event.submitter || null, focus: document.activeElement };
    const text = confirmDialog.querySelector('[data-confirm-message]');
    if (text) text.textContent = message;
    const accept = confirmDialog.querySelector('[data-confirm-accept]');
    if (accept) {
      let label = (form.dataset.confirmAction || '').trim();
      if (!label && event.submitter) label = event.submitter.textContent.trim();
      accept.textContent = label || 'Confirm';
    }
    confirmDialog.returnValue = '';
    confirmDialog.showModal();
    const cancel = confirmDialog.querySelector('[data-confirm-cancel]');
    if (cancel) cancel.focus();
  });
  if (confirmDialog) {
    confirmDialog.addEventListener('close', () => {
      const pending = pendingConfirm;
      pendingConfirm = null;
      if (!pending) return;
      if (confirmDialog.returnValue === 'confirm') {
        confirmed.add(pending.form);
        if (typeof pending.form.requestSubmit === 'function') {
          pending.form.requestSubmit(pending.submitter || undefined);
        } else {
          pending.form.submit();
        }
        return;
      }
      if (pending.focus && typeof pending.focus.focus === 'function') {
        pending.focus.focus();
      }
    });
  }
})();

// Fragment requests can fail on the network or answer an error status. Show one
// accessible banner with a retry action instead of leaving stale content on the
// page, restore submit buttons disabled by the failed request, and keep focus
// and announcements useful after a successful swap.
(() => {
  const banner = document.querySelector('[data-htmx-error]');
  const message = banner && banner.querySelector('[data-htmx-error-text]');
  const retry = banner && banner.querySelector('[data-htmx-retry]');
  const dismiss = banner && banner.querySelector('[data-htmx-dismiss]');
  const status = document.querySelector('[data-htmx-status]');
  const enabledBefore = new WeakMap();
  let lastTrigger = null;

  const hide = () => { if (banner) banner.hidden = true; };
  const announce = (text) => { if (status) status.textContent = text; };
  const show = (text, elt) => {
    if (!banner) return;
    if (message) message.textContent = text;
    if (elt) lastTrigger = elt;
    if (retry) retry.hidden = !(lastTrigger && lastTrigger.isConnected);
    banner.hidden = false;
    announce(text);
  };
  const retryRequest = () => {
    const elt = lastTrigger;
    if (!elt || !elt.isConnected) return;
    hide();
    if (elt.tagName === 'FORM' && typeof elt.requestSubmit === 'function') {
      elt.requestSubmit();
    } else if (['INPUT', 'SELECT', 'TEXTAREA'].includes(elt.tagName)) {
      elt.dispatchEvent(new Event('change', { bubbles: true }));
      elt.dispatchEvent(new Event('input', { bubbles: true }));
    } else if (typeof elt.click === 'function') {
      elt.click();
    }
  };
  if (retry) retry.addEventListener('click', retryRequest);
  if (dismiss) {
    dismiss.addEventListener('click', () => {
      hide();
      if (lastTrigger && lastTrigger.isConnected && typeof lastTrigger.focus === 'function') {
        lastTrigger.focus();
      }
    });
  }

  document.body.addEventListener('htmx:beforeRequest', (event) => {
    const elt = event.detail && event.detail.elt;
    const form = elt && elt.closest && elt.closest('form');
    if (!form) return;
    enabledBefore.set(form, Array.from(form.querySelectorAll('button')).filter((button) => !button.disabled));
  });
  document.body.addEventListener('htmx:afterRequest', (event) => {
    const elt = event.detail && event.detail.elt;
    const form = elt && elt.closest && elt.closest('form');
    const successful = !event.detail || event.detail.successful;
    if (successful) hide();
    if (!form) return;
    const buttons = enabledBefore.get(form);
    enabledBefore.delete(form);
    if (successful || !buttons) return;
    buttons.forEach((button) => {
      if (button.disabled) button.disabled = false;
      button.removeAttribute('aria-busy');
    });
  });
  document.body.addEventListener('htmx:responseError', (event) => {
    const code = event.detail && event.detail.xhr ? event.detail.xhr.status : 0;
    show(`Could not load the updated content${code ? ` (HTTP ${code})` : ''}. Try again.`, event.detail && event.detail.elt);
  });
  document.body.addEventListener('htmx:sendError', (event) => {
    show('Could not reach the server. Check your connection and try again.', event.detail && event.detail.elt);
  });
  document.body.addEventListener('htmx:timeout', (event) => {
    show('The request took too long. Try again.', event.detail && event.detail.elt);
  });
  document.body.addEventListener('htmx:targetError', (event) => {
    show('The page changed before the request completed. Reload and try again.', event.detail && event.detail.elt);
  });
  document.body.addEventListener('htmx:afterSwap', (event) => {
    const target = event.detail && event.detail.target ? event.detail.target : event.target;
    if (!(target instanceof Element)) return;
    const focusable = target.matches('[autofocus]') ? target : target.querySelector('[autofocus], [data-swap-focus]');
    if (focusable) focusable.focus({ preventScroll: true });
    const label = target.getAttribute('aria-label') || target.id || 'Content';
    announce(`Updated ${label}.`);
  });
})();

// Long-form prose and settings forms can be lost by closing the tab or
// navigating away. Track post forms with editable controls and warn only while
// they contain unsaved input. A successful submit clears the warning; cancelling
// an inline edit resets the form and its dirty state.
(() => {
  const dirtyForms = new Set();
  const editable = 'input:not([type="hidden"]):not([type="submit"]):not([type="button"]):not([type="reset"]), textarea, select';
  const clearDirty = (form) => {
    dirtyForms.delete(form);
    form.removeAttribute('data-dirty');
  };
  const track = (target) => {
    const field = target && target.closest ? target.closest(editable) : null;
    if (!field || field.disabled || field.readOnly) return;
    const form = field.form;
    if (!form || form.hasAttribute('data-no-dirty') || form.method.toLowerCase() !== 'post') return;
    dirtyForms.add(form);
    form.setAttribute('data-dirty', '1');
  };
  document.addEventListener('input', (event) => track(event.target));
  document.addEventListener('change', (event) => track(event.target));
  document.addEventListener('reset', (event) => {
    if (event.target instanceof HTMLFormElement) clearDirty(event.target);
  });
  document.addEventListener('submit', (event) => {
    const form = event.target;
    if (!(form instanceof HTMLFormElement)) return;
    if (form.hasAttribute('hx-post') || form.hasAttribute('hx-put') ||
        form.hasAttribute('hx-patch') || form.hasAttribute('hx-delete')) return;
    // The browser is leaving this page; a native validation failure never fires
    // submit, so reaching here means the form is actually being submitted.
    clearDirty(form);
  });
  document.addEventListener('htmx:afterRequest', (event) => {
    if (!event.detail || !event.detail.successful) return;
    const elt = event.detail.elt;
    const form = elt && elt.closest && elt.closest('form');
    if (form) clearDirty(form);
  });
  window.addEventListener('beforeunload', (event) => {
    for (const form of Array.from(dirtyForms)) {
      if (!form.isConnected) dirtyForms.delete(form);
    }
    if (!dirtyForms.size) return;
    event.preventDefault();
    event.returnValue = '';
  });
})();

// Standalone upload fields use the same drop target and file chips as the
// markdown editor. The native input stays functional when scripts are off.
(() => {
  const formatSize = (n) => {
    if (!(n > 0)) return '0 B';
    if (n < 1024) return `${Math.round(n)} B`;
    let value = n;
    let exp = 0;
    while (value >= 1024 && exp < 5) {
      value /= 1024;
      exp += 1;
    }
    return `${value.toFixed(1)} ${'KMGTPE'[exp - 1]}iB`;
  };
  const setup = (root) => {
    if (!root || root.dataset.uploadReady) return;
    root.dataset.uploadReady = '1';
    const input = root.querySelector('[data-upload-input]');
    const filesList = root.querySelector('[data-upload-files]');
    const hint = root.querySelector('[data-upload-hint]');
    if (!input || !filesList) return;
    let files = Array.from(input.files || []);
    const render = () => {
      filesList.textContent = '';
      files.forEach((file, index) => {
        const item = document.createElement('li');
        item.className = 'md-editor-file';
        const name = document.createElement('span');
        name.className = 'md-editor-file-name';
        name.textContent = file.name;
        name.title = file.name;
        const size = document.createElement('span');
        size.className = 'md-editor-file-size';
        size.textContent = formatSize(file.size);
        const remove = document.createElement('button');
        remove.type = 'button';
        remove.className = 'md-file-remove';
        remove.dataset.uploadRemove = String(index);
        remove.setAttribute('aria-label', `Remove ${file.name}`);
        remove.title = `Remove ${file.name}`;
        remove.textContent = '×';
        item.append(name, size, remove);
        filesList.append(item);
      });
      filesList.hidden = files.length === 0;
      if (hint) hint.hidden = files.length > 0;
    };
    const sync = () => {
      try {
        if (typeof DataTransfer === 'function') {
          const transfer = new DataTransfer();
          files.forEach((file) => transfer.items.add(file));
          input.files = transfer.files;
        }
      } catch (_) {}
      render();
      input.dispatchEvent(new Event('change', { bubbles: true }));
    };
    input.addEventListener('change', () => {
      files = Array.from(input.files || []);
      render();
    });
    root.addEventListener('click', (event) => {
      const remove = event.target.closest('[data-upload-remove]');
      if (!remove) return;
      event.preventDefault();
      const index = Number(remove.dataset.uploadRemove);
      if (!Number.isInteger(index) || index < 0 || index >= files.length) return;
      files.splice(index, 1);
      sync();
    });
    const hasFiles = (event) => {
      const transfer = event.dataTransfer;
      if (!transfer) return false;
      const types = Array.from(transfer.types || []);
      return types.includes('Files') || (transfer.files && transfer.files.length > 0);
    };
    root.addEventListener('dragover', (event) => {
      if (!hasFiles(event)) return;
      event.preventDefault();
      if (event.dataTransfer) event.dataTransfer.dropEffect = 'copy';
      root.classList.add('is-dragging');
    });
    root.addEventListener('dragleave', (event) => {
      if (!root.contains(event.relatedTarget)) root.classList.remove('is-dragging');
    });
    root.addEventListener('drop', (event) => {
      if (!hasFiles(event)) return;
      event.preventDefault();
      root.classList.remove('is-dragging');
      Array.from(event.dataTransfer.files || []).forEach((file) => {
        if (!file) return;
        const existing = files.findIndex((item) => item.name === file.name);
        if (existing >= 0) files[existing] = file;
        else files.push(file);
      });
      sync();
    });
    render();
  };
  const init = (scope = document) => {
    if (scope instanceof Element && scope.matches('[data-upload-drop]')) setup(scope);
    if (scope && typeof scope.querySelectorAll === 'function') {
      scope.querySelectorAll('[data-upload-drop]').forEach(setup);
    }
  };
  init();
  document.body.addEventListener('htmx:afterSwap', () => init(document));
})();

// Multipart forms with files upload through XMLHttpRequest so the browser can
// report upload progress. Successful writes navigate to the response page; a
// failure leaves the form in place with a message and re-enabled controls.
(() => {
  const progressFor = (form) => {
    let box = form.querySelector('[data-upload-progress]');
    if (box) return box;
    box = document.createElement('div');
    box.className = 'upload-progress';
    box.dataset.uploadProgress = '';
    box.setAttribute('role', 'status');
    box.setAttribute('aria-live', 'polite');
    const bar = document.createElement('progress');
    bar.max = 100;
    bar.value = 0;
    bar.dataset.uploadBar = '';
    const label = document.createElement('span');
    label.dataset.uploadLabel = '';
    label.textContent = 'Uploading…';
    box.append(bar, label);
    const actions = form.querySelector('.form-actions');
    if (actions && actions.parentNode === form) form.insertBefore(box, actions);
    else form.prepend(box);
    return box;
  };
  document.addEventListener('submit', (event) => {
    const form = event.target;
    if (!(form instanceof HTMLFormElement)) return;
    if (event.defaultPrevented) return;
    if (form.method.toLowerCase() !== 'post' || form.hasAttribute('data-no-upload-progress')) return;
    if (form.hasAttribute('hx-post') || form.hasAttribute('hx-put') ||
        form.hasAttribute('hx-patch') || form.hasAttribute('hx-delete')) return;
    const inputs = Array.from(form.querySelectorAll('input[type="file"]'));
    const files = inputs.flatMap((input) => Array.from(input.files || []));
    if (!files.length) return;
    event.preventDefault();
    const buttons = Array.from(form.querySelectorAll('button[type="submit"], button:not([type])'))
      .filter((button) => !button.disabled);
    buttons.forEach((button) => {
      button.disabled = true;
      button.setAttribute('aria-busy', 'true');
    });
    const box = progressFor(form);
    const bar = box.querySelector('[data-upload-bar]');
    const label = box.querySelector('[data-upload-label]');
    box.hidden = false;
    box.setAttribute('role', 'status');
    if (label) label.textContent = `Uploading ${files.length} ${files.length === 1 ? 'file' : 'files'}…`;
    const fail = (message) => {
      box.setAttribute('role', 'alert');
      if (label) label.textContent = message;
      if (bar) bar.hidden = true;
      buttons.forEach((button) => {
        button.disabled = false;
        button.removeAttribute('aria-busy');
      });
    };
    const xhr = new XMLHttpRequest();
    xhr.open('POST', form.action || window.location.href, true);
    xhr.upload.addEventListener('progress', (event) => {
      if (!event.lengthComputable || !bar || !label) return;
      const percent = Math.max(0, Math.min(100, Math.round((event.loaded / event.total) * 100)));
      bar.hidden = false;
      bar.value = percent;
      label.textContent = `Uploading ${files.length} ${files.length === 1 ? 'file' : 'files'}… ${percent}%`;
    });
    xhr.addEventListener('load', () => {
      if (xhr.status >= 200 && xhr.status < 400) {
        window.location.assign(xhr.responseURL || form.action || window.location.href);
        return;
      }
      fail(`Upload failed (HTTP ${xhr.status}). Try again.`);
    });
    xhr.addEventListener('error', () => fail('Upload failed: could not reach the server. Try again.'));
    xhr.addEventListener('abort', () => fail('Upload cancelled.'));
    xhr.send(new FormData(form));
  });
})();

// A form post is a server round trip that can take a while: landing a change
// request writes the merge, a repository rename moves the store. The submit
// button doubles as the progress indicator. It is disabled before the request
// leaves, so a second click cannot run the same mutation twice, and after a short
// delay its icon gives way to a spinner. The delay keeps a fast save from
// flashing a loader. A successful write answers with a redirect or a new page,
// so the next page is the reset; pageshow puts the buttons back when a back
// navigation restores this page from the back/forward cache. GET forms are left
// alone: they search and filter, and do not need a wait state. A form with
// hx-post runs through HTMX, which has its own disabled-element handling, and a
// form with data-no-busy opts out.
(() => {
  const DELAY = 150;

  const reset = (root = document) => {
    if (!root || typeof root.querySelectorAll !== 'function') return;
    root.querySelectorAll('button[data-loading]').forEach((button) => {
      if (button.loadingTimer) {
        clearTimeout(button.loadingTimer);
        button.loadingTimer = 0;
      }
      button.removeAttribute('data-loading');
      button.removeAttribute('aria-busy');
      button.classList.remove('spinning');
      button.disabled = false;
      const mark = button.firstElementChild;
      if (mark && mark.classList.contains('spinner')) mark.remove();
    });
  };

  const begin = (button) => {
    button.disabled = true;
    button.setAttribute('aria-busy', 'true');
    // Set the marker now so a cancel that arrives before the spinner is due can
    // still find and restore the button. Only the spinner waits for DELAY.
    button.setAttribute('data-loading', '');
    button.loadingTimer = setTimeout(() => {
      button.loadingTimer = 0;
      const mark = document.createElement('span');
      mark.className = 'spinner';
      mark.setAttribute('aria-hidden', 'true');
      button.classList.add('spinning');
      button.insertBefore(mark, button.firstChild);
    }, DELAY);
  };

  document.addEventListener('submit', (event) => {
    const form = event.target;
    if (!(form instanceof HTMLFormElement)) return;
    if (form.method.toLowerCase() !== 'post') return;
    if (form.hasAttribute('data-no-busy')) return;
    if (form.hasAttribute('hx-post') || form.hasAttribute('hx-put') ||
        form.hasAttribute('hx-patch') || form.hasAttribute('hx-delete')) return;
    // The confirmation handler above has already had its say. Checking here also
    // covers any other listener that runs before this one and takes over.
    if (event.defaultPrevented) return;
    const buttons = Array.from(form.querySelectorAll('button[type="submit"], button:not([type])'))
      .filter((button) => !button.disabled);
    if (!buttons.length) return;
    buttons.forEach(begin);
    // A listener registered after this one may still cancel the submission.
    // If it does, put the buttons back rather than leaving them disabled.
    setTimeout(() => {
      if (event.defaultPrevented) reset(form);
    }, 0);
  });

  window.addEventListener('pageshow', () => reset());
})();

// Syntax highlighting. The server sends each blob and each diff side as plain
// lines, so the page is complete and scrollable before this runs; the tokens come
// from a worker (static/prism-worker.js) so a large file never blocks the main
// thread. A file whose language has no grammar keeps the text it was served with.
(() => {
  let worker = null;
  let nextId = 0;
  const pending = new Map();

  // start creates the worker on first use: a page without a blob never pays for it.
  const start = () => {
    if (worker) return worker;
    if (typeof Worker === 'undefined') return null;
    try {
      worker = new Worker('/-/static/prism-worker.js');
    } catch (err) {
      return null;
    }
    worker.addEventListener('message', (event) => {
      const job = pending.get(event.data.id);
      if (!job) return;
      pending.delete(event.data.id);
      const lines = event.data.lines;
      // A grammar that answered nothing, or a line count that does not match the
      // table, leaves the server's text alone rather than mangling it.
      if (lines && lines.length === job.cells.length) {
        for (let i = 0; i < lines.length; i++) job.cells[i].innerHTML = lines[i];
      }
      // A diff file is queued once per side, so the block is finished only when
      // the last side has answered (or declined).
      if (job.state) {
        job.state.pending -= 1;
        if (job.state.pending > 0) return;
      }
      job.block.dataset.highlighted = 'applied';
    });
    worker.addEventListener('error', () => {
      worker.terminate();
      worker = null;
      // Let a later init try again with a fresh worker rather than leaving these
      // blocks marked as queued forever.
      for (const job of pending.values()) delete job.block.dataset.highlighted;
      pending.clear();
    });
    return worker;
  };

  const queue = (block) => {
    if (block.dataset.highlighted) return;
    const lang = block.getAttribute('data-highlight');
    const cells = Array.from(block.querySelectorAll('td.code'));
    if (!lang || !cells.length) return;
    // A diff interleaves the old and new sides. Highlighting them as one stream
    // lets a multiline comment or string started on one side colour lines from
    // the other, so each side is its own job. A blob has no side and is one job.
    const groups = new Map();
    for (const cell of cells) {
      const side = cell.getAttribute('data-highlight-side') || '';
      if (!groups.has(side)) groups.set(side, []);
      groups.get(side).push(cell);
    }
    const w = start();
    if (!w) return;
    block.dataset.highlighted = 'queued';
    const state = { pending: groups.size };
    for (const group of groups.values()) {
      const id = ++nextId;
      pending.set(id, { block, cells: group, state });
      w.postMessage({ id, lang, code: group.map((cell) => cell.textContent).join('\n') });
    }
  };

  const init = (scope = document) => {
    if (scope instanceof Element && scope.matches('[data-highlight]')) queue(scope);
    if (scope && typeof scope.querySelectorAll === 'function') {
      scope.querySelectorAll('[data-highlight]').forEach(queue);
    }
  };

  init();
  // The code browser swaps the open file into the pane; a new blob is a new job.
  document.body.addEventListener('htmx:afterSwap', (event) => init(event.target));
})();

// Comment threads: reply buttons open the composer directly under the comment,
// drafts survive validation failures and unrelated thread swaps, and the common
// keyboard paths (Ctrl/Cmd+Enter, Escape) stay close to the form.
(() => {
  const draftStore = new Map();
  let pendingThreadSwap = false;
  let submitting = null;
  let replyThreads = new Map();
  let openFolds = new Map();

  const threadRootOf = (el) => (el && el.closest ? el.closest('[data-comment-thread]') : null);
  const revealInReplies = expandFolds;
  const captureOpenReplies = () => {
    replyThreads = new Map(Array.from(document.querySelectorAll('details.thread-replies-more[data-replies-for]'))
      .map((details) => [details.getAttribute('data-replies-for'), details.open])
      .filter(([id]) => id));
    openFolds = new Map(Array.from(document.querySelectorAll('details.review-card[id], details.review-finding[id], [data-finding-fold][id]'))
      .map((fold) => [fold.id, foldIsOpen(fold)]));
  };
  const restoreOpenReplies = (root) => {
    root.querySelectorAll('details.thread-replies-more[data-replies-for]').forEach((details) => {
      const id = details.getAttribute('data-replies-for');
      if (replyThreads.has(id)) details.open = replyThreads.get(id);
    });
    root.querySelectorAll('details.review-card[id], details.review-finding[id], [data-finding-fold][id]').forEach((fold) => {
      if (openFolds.has(fold.id)) setFoldOpen(fold, openFolds.get(fold.id));
    });
  };
  const revealHashTarget = () => {
    const id = decodeURIComponent(window.location.hash.slice(1));
    if (!id) return;
    const target = document.getElementById(id);
    if (!target) return;
    revealInReplies(target);
  };
  const formTextarea = (form) => form.querySelector('textarea[name="body"]');
  const rootKey = (root) => root.dataset.section || root.id;
  const formKey = (form, root) => {
    const reply = form.querySelector('input[name="reply_to"]');
    const replyTo = reply ? reply.value || 'new' : 'new';
    return `${rootKey(root)}:${replyTo}`;
  };
  const formOpen = (form) => {
    const box = form.closest('[data-comment-reply]');
    return !box || !box.hidden;
  };
  const fitForm = (form) => {
    const area = formTextarea(form);
    if (area) fitTextarea(area);
  };
  const captureDrafts = () => {
    document.querySelectorAll('[data-comment-thread]').forEach((root) => {
      root.querySelectorAll('[data-comment-form]').forEach((form) => {
        const area = formTextarea(form);
        const open = formOpen(form);
        const body = area ? area.value : '';
        const key = formKey(form, root);
        if (!open && !body.trim()) {
          draftStore.delete(key);
          return;
        }
        draftStore.set(key, { body, open });
      });
    });
  };
  const applyDraft = (form, draft) => {
    const area = formTextarea(form);
    if (area && area.value !== draft.body) {
      area.value = draft.body;
      area.dispatchEvent(new Event('input', { bubbles: true }));
      fitTextarea(area);
    }
  };
  const restoreDrafts = (root, skipKey) => {
    root.querySelectorAll('[data-comment-form]').forEach((form) => {
      const key = formKey(form, root);
      if (skipKey && key === skipKey) return;
      const draft = draftStore.get(key);
      if (!draft) return;
      if (draft.open) {
        const box = form.closest('[data-comment-reply]');
        if (box) {
          box.hidden = false;
          revealInReplies(box);
        }
      }
      applyDraft(form, draft);
    });
  };
  const focusPosted = (root) => {
    const id = root.getAttribute('data-posted');
    if (!id) return;
    root.removeAttribute('data-posted');
    const comment = document.getElementById('c-' + id);
    if (!comment) return;
    revealInReplies(comment);
    if (!comment.hasAttribute('tabindex')) comment.setAttribute('tabindex', '-1');
    comment.scrollIntoView({ block: 'nearest' });
    comment.focus({ preventScroll: true });
  };
  const focusError = (root) => {
    const alert = root.querySelector('[data-form-error]');
    if (!alert) return false;
    revealInReplies(alert);
    alert.focus({ preventScroll: true });
    alert.scrollIntoView({ block: 'nearest' });
    return true;
  };

  const replyBoxFor = (pick) => {
    const article = pick && pick.closest ? pick.closest('.comment') : null;
    if (!article) return null;
    const id = pick.getAttribute('data-reply-to');
    return Array.from(article.querySelectorAll('[data-comment-reply]'))
      .find((box) => box.getAttribute('data-reply-for') === id) || null;
  };
  const replyButtonFor = (box) => {
    const article = box && box.closest ? box.closest('.comment') : null;
    if (!article) return null;
    const id = box.getAttribute('data-reply-for');
    return Array.from(article.querySelectorAll('[data-reply-to]'))
      .find((button) => button.getAttribute('data-reply-to') === id) || null;
  };

  document.addEventListener('click', (event) => {
    const toggle = event.target.closest('[data-finding-toggle]');
    if (toggle) {
      event.preventDefault();
      const fold = toggle.closest('[data-finding-fold]');
      if (fold) setFoldOpen(fold, !foldIsOpen(fold));
      return;
    }
    if (!event.target.closest('.comment-tools, a, button, form, input, select, textarea, label')) {
      const summary = event.target.closest('[data-finding-fold] > .review-finding-summary');
      if (summary) {
        const fold = summary.parentElement;
        if (fold) setFoldOpen(fold, !foldIsOpen(fold));
        return;
      }
    }
    const pick = event.target.closest('[data-reply-to]');
    if (pick) {
      event.preventDefault();
      const box = replyBoxFor(pick);
      if (!box) return;
      revealInReplies(box);
      document.querySelectorAll('[data-comment-reply]').forEach((other) => {
        if (other !== box) other.hidden = true;
      });
      box.hidden = false;
      box.scrollIntoView({ block: 'nearest' });
      const area = box.querySelector('textarea[name="body"]');
      if (area) area.focus({ preventScroll: true });
      return;
    }
    const cancel = event.target.closest('[data-reply-cancel]');
    if (!cancel) return;
    event.preventDefault();
    const box = cancel.closest('[data-comment-reply]');
    const form = box && box.querySelector('[data-comment-form]');
    if (!box) return;
    if (form) {
      form.reset();
      const area = formTextarea(form);
      if (area) {
        area.value = '';
        area.dispatchEvent(new Event('input', { bubbles: true }));
      }
      const root = threadRootOf(form);
      if (root) draftStore.delete(formKey(form, root));
    }
    box.hidden = true;
    const button = replyButtonFor(box);
    if (button) button.focus({ preventScroll: true });
  });

  document.addEventListener('keydown', (event) => {
    if (event.key === 'Escape' && event.target.closest && event.target.closest('dialog[open], [data-md-help-dialog][open]')) return;
    if (event.key === 'Escape') {
      const box = event.target.closest && event.target.closest('[data-comment-reply]');
      if (box && !box.hidden) {
        const button = replyButtonFor(box);
        const cancel = box.querySelector('[data-reply-cancel]');
        if (cancel) cancel.click();
        else box.hidden = true;
        if (button) button.focus({ preventScroll: true });
        return;
      }
    }
    if (event.key !== 'Enter' || !(event.metaKey || event.ctrlKey) || event.altKey) return;
    const area = event.target.closest && event.target.closest('textarea');
    if (!area) return;
    const form = area.closest('form.discussion-composer, form.comment-reply-form, form.inline-comment-form, form.comment-edit-form');
    if (!form) return;
    event.preventDefault();
    if (typeof form.requestSubmit === 'function') form.requestSubmit();
    else form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
  });

  document.body.addEventListener('htmx:beforeRequest', (event) => {
    const elt = event.detail && event.detail.elt;
    const form = elt && elt.closest && elt.closest('form');
    const root = form ? threadRootOf(form) : threadRootOf(elt);
    if (!root) return;
    captureDrafts();
    captureOpenReplies();
    pendingThreadSwap = true;
    if (form && form.matches('[data-comment-form]')) {
      submitting = { section: rootKey(root), key: formKey(form, root) };
    } else {
      submitting = null;
    }
  });

  document.body.addEventListener('htmx:afterSwap', () => {
    if (!pendingThreadSwap) return;
    pendingThreadSwap = false;
    const roots = Array.from(document.querySelectorAll('[data-comment-thread]'));
    roots.forEach((root) => {
      restoreOpenReplies(root);
      const failed = focusError(root);
      const posted = root.hasAttribute('data-posted');
      let skip = null;
      if (failed) {
        restoreDrafts(root, null);
      } else if (posted && submitting && submitting.section === rootKey(root)) {
        draftStore.delete(submitting.key);
        skip = submitting.key;
        restoreDrafts(root, skip);
        focusPosted(root);
      } else {
        restoreDrafts(root, null);
        if (posted) focusPosted(root);
      }
    });
    submitting = null;
    replyThreads = new Map();
    openFolds = new Map();
    revealHashTarget();
  });
  window.addEventListener('hashchange', revealHashTarget);
  revealHashTarget();
})();

// Review composers post either a comment or a request for changes. htmx
// serializes form fields without the clicked submit button, so mirror the active
// action into the hidden field before the request is built.
(() => {
  document.addEventListener('click', (event) => {
    const button = event.target.closest && event.target.closest('button[data-comment-kind-value]');
    if (!button) return;
    const form = button.closest('form');
    if (!form) return;
    const input = form.querySelector('input[data-comment-kind-input]');
    if (input) input.value = button.getAttribute('data-comment-kind-value');
  });
})();

// Inline review comments: the composer is inserted beneath a diff line. Cancel
// removes it, Escape closes it, and opening another line keeps one composer.
(() => {
  const close = (row) => { if (row) row.remove(); };
  document.addEventListener('click', (event) => {
    if (event.target.closest('[data-inline-comment-cancel]')) {
      close(event.target.closest('tr.inline-comment'));
    } else if (event.target.closest('[data-inline-comment-add]')) {
      document.querySelectorAll('tr.inline-comment').forEach(close);
    }
  });
  document.addEventListener('keydown', (event) => {
    if (event.key !== 'Escape') return;
    if (event.target.closest && event.target.closest('dialog[open], [data-md-help-dialog][open]')) return;
    const form = event.target.closest('.inline-comment-form');
    if (form) close(form.closest('tr.inline-comment'));
  });
})();

// Label token input: labels become removable chips and existing labels are
// offered as suggestions. The chips are hidden inputs, so this is what submits
// the set.
(() => {
  const setup = (root) => {
    const tokens = root.querySelector('[data-label-tokens]');
    const entry = root.querySelector('[data-label-entry]');
    const suggest = root.querySelector('[data-label-suggest]');
    if (!tokens || !entry || !suggest) return;
    const options = Array.from(root.querySelectorAll('[data-label-option]'));
    const itemName = root.dataset.labelItem || 'label';

    const selected = () => new Set(
      Array.from(tokens.querySelectorAll(`input[type="hidden"][name="${itemName}"]`)).map((i) => i.value),
    );

    const notify = () => {
      const form = root.closest('form');
      if (form) form.dispatchEvent(new Event('token-change', { bubbles: true }));
    };

    const filter = () => {
      const query = entry.value.trim().toLowerCase();
      const have = selected();
      let visible = false;
      for (const option of options) {
        const label = option.dataset.labelOption || '';
        const show = !have.has(label) && (!query || label.toLowerCase().includes(query));
        option.hidden = !show;
        if (show) visible = true;
      }
      suggest.hidden = !visible || document.activeElement !== entry;
    };

    const add = (value, focus = true, announce = true) => {
      let changed = false;
      for (const part of String(value).split(',')) {
        const label = part.trim();
        if (!label || selected().has(label)) continue;
        changed = true;
        const token = document.createElement('span');
        token.className = 'label-token';
        token.dataset.labelToken = label;
        token.append(document.createTextNode(label));
        const remove = document.createElement('button');
        remove.type = 'button';
        remove.className = 'label-remove';
        remove.setAttribute('aria-label', `Remove ${label}`);
        remove.textContent = '×';
        remove.addEventListener('click', () => { token.remove(); filter(); notify(); });
        const hidden = document.createElement('input');
        hidden.type = 'hidden';
        hidden.name = itemName;
        hidden.value = label;
        token.append(remove, hidden);
        tokens.insertBefore(token, entry);
      }
      entry.value = '';
      filter();
      if (announce && changed) notify();
      if (focus) entry.focus();
    };

    const initial = entry.value;
    entry.value = '';
    if (initial.trim()) add(initial, false, false);

    tokens.addEventListener('click', (event) => {
      if (event.target === tokens) entry.focus();
    });
    entry.addEventListener('input', filter);
    entry.addEventListener('focus', filter);
    entry.addEventListener('keydown', (event) => {
      if (event.key === 'Enter' || event.key === ',') {
        event.preventDefault();
        add(entry.value);
      } else if (event.key === 'Backspace' && entry.value === '') {
        const last = tokens.querySelector('.label-token:last-of-type');
        if (last) {
          last.remove();
          filter();
          notify();
        }
      } else if (event.key === 'Escape') {
        suggest.hidden = true;
      }
    });
    entry.addEventListener('blur', () => {
      if (entry.value.trim() !== '') add(entry.value, false);
      window.setTimeout(() => { suggest.hidden = true; }, 120);
    });
    for (const option of options) {
      option.addEventListener('mousedown', (event) => event.preventDefault());
      option.addEventListener('click', () => { add(option.dataset.labelOption); entry.focus(); });
    }
    filter();
  };

  const init = (scope = document) => {
    if (scope instanceof Element && scope.matches('[data-label-input]')) setup(scope);
    if (scope && typeof scope.querySelectorAll === 'function') {
      scope.querySelectorAll('[data-label-input]').forEach(setup);
    }
  };
  init();
  // HTMX replaces a sidebar section with a fresh token input; wire it up again.
  document.body.addEventListener('htmx:afterSwap', (event) => init(event.target));
})();

// Comment card menus: one small menu holds Copy, Edit and Delete. The visible
// Reply button sits beside it. Menus open on the first item, move with arrows,
// and return focus to the toggle on Escape; focus leaving the list closes it.
(() => {
  const menuItems = (list) => Array.from(list.querySelectorAll('button:not(:disabled), a[href]')).filter((item) => !item.hidden && !item.closest('form[hidden]'));
  const closeMenus = (except) => {
    document.querySelectorAll('[data-comment-menu]').forEach((menu) => {
      const list = menu.querySelector('[data-comment-menu-list]');
      const toggle = menu.querySelector('[data-comment-menu-toggle]');
      if (!list || list === except) return;
      list.hidden = true;
      if (toggle) toggle.setAttribute('aria-expanded', 'false');
    });
  };
  const closeEdit = (article, form, restoreFocus) => {
    if (!article || !form) return;
    article.classList.remove('editing');
    form.hidden = true;
    const textarea = form.querySelector('textarea');
    const previous = textarea ? textarea.dataset.originalValue : undefined;
    form.reset();
    if (textarea && previous !== undefined) {
      textarea.value = previous;
      textarea.dispatchEvent(new Event('input', { bubbles: true }));
    }
    if (restoreFocus) {
      const toggle = article.querySelector('[data-comment-menu-toggle]');
      if (toggle) toggle.focus({ preventScroll: true });
    }
  };
  document.addEventListener('click', (event) => {
    const toggle = event.target.closest('[data-comment-menu-toggle]');
    if (toggle) {
      event.preventDefault();
      const menu = toggle.closest('[data-comment-menu]');
      const list = menu && menu.querySelector('[data-comment-menu-list]');
      if (!list) return;
      const open = list.hidden;
      closeMenus(list);
      list.hidden = !open;
      toggle.setAttribute('aria-expanded', open ? 'true' : 'false');
      if (open) {
        const items = menuItems(list);
        if (items.length) items[0].focus();
      }
      return;
    }

    const item = event.target.closest('[data-comment-menu-list] button, [data-comment-menu-list] a');
    if (item) {
      if (item.type !== 'submit') event.preventDefault();
      if (item.hasAttribute('data-comment-edit')) {
        const article = item.closest('.comment');
        const form = article && article.querySelector('[data-comment-edit-form]');
        if (article && form) {
          article.classList.add('editing');
          form.hidden = false;
          expandFolds(article);
          const textarea = form.querySelector('textarea');
          if (textarea) {
            textarea.dataset.originalValue = textarea.value;
            fitTextarea(textarea);
            textarea.focus();
          }
        }
      } else if (item.hasAttribute('data-copy-link')) {
        const id = item.getAttribute('data-copy-link');
        copyText(window.location.href.split('#')[0] + '#c-' + id);
      }
      if (item.type !== 'submit') closeMenus();
      return;
    }

    if (!event.target.closest('[data-comment-menu]')) closeMenus();
    const cancel = event.target.closest('[data-comment-edit-cancel]');
    if (cancel) {
      const article = cancel.closest('.comment');
      const form = article && article.querySelector('[data-comment-edit-form]');
      closeEdit(article, form, true);
    }
  });
  document.addEventListener('focusout', (event) => {
    const menu = event.target.closest && event.target.closest('[data-comment-menu]');
    if (!menu) return;
    const next = event.relatedTarget;
    // Moving focus to the toggle is still inside the menu; closing here would
    // make the toggle's click handler reopen the list instead of closing it.
    if (next && menu.contains(next)) return;
    closeMenus();
  });
  document.addEventListener('submit', (event) => {
    if (event.target.closest('[data-comment-menu]')) closeMenus();
  });
  document.addEventListener('keydown', (event) => {
    if (event.key === 'Escape' && event.target.closest && event.target.closest('dialog[open], [data-md-help-dialog][open]')) return;
    const list = event.target.closest && event.target.closest('[data-comment-menu-list]');
    if (list) {
      const items = menuItems(list);
      const index = items.indexOf(document.activeElement);
      if (event.key === 'ArrowDown') {
        event.preventDefault();
        if (items.length) items[(index + 1 + items.length) % items.length].focus();
      } else if (event.key === 'ArrowUp') {
        event.preventDefault();
        if (items.length) items[(index - 1 + items.length) % items.length].focus();
      } else if (event.key === 'Home') {
        event.preventDefault();
        if (items.length) items[0].focus();
      } else if (event.key === 'End') {
        event.preventDefault();
        if (items.length) items[items.length - 1].focus();
      } else if (event.key === 'Escape') {
        event.preventDefault();
        const menu = list.closest('[data-comment-menu]');
        const toggle = menu && menu.querySelector('[data-comment-menu-toggle]');
        closeMenus();
        if (toggle) toggle.focus({ preventScroll: true });
      }
      return;
    }
    if (event.key !== 'Escape') return;
    const form = event.target.closest && event.target.closest('[data-comment-edit-form]');
    if (form && !form.hidden) {
      event.preventDefault();
      const article = form.closest('.comment');
      closeEdit(article, form, true);
      return;
    }
    closeMenus();
  });
})();

// Inline row editors (a passkey label): the summary opens a compact form, and
// Cancel or Escape closes it and restores the value that was rendered, so an
// abandoned edit cannot leak into a later submit.
(() => {
  const close = (details) => {
    if (!details) return;
    details.open = false;
    const input = details.querySelector('input[type="text"]');
    if (!input) return;
    input.value = input.defaultValue;
    if (input.form) input.form.dispatchEvent(new Event('reset', { bubbles: true }));
  };
  document.addEventListener('click', (event) => {
    const cancel = event.target.closest('[data-inline-edit-close]');
    if (!cancel) return;
    event.preventDefault();
    close(cancel.closest('details.inline-edit'));
  });
  document.addEventListener('keydown', (event) => {
    if (event.key !== 'Escape') return;
    const details = event.target.closest && event.target.closest('details.inline-edit[open]');
    if (!details) return;
    event.preventDefault();
    close(details);
  });
  document.addEventListener('toggle', (event) => {
    const details = event.target;
    if (!details.matches || !details.matches('details.inline-edit') || !details.open) return;
    const input = details.querySelector('input[type="text"]');
    if (input) input.focus();
  }, true);
})();

// The Add credential dialog: one button opens the modal, then the person picks
// the kind of credential and gets that form without leaving the dialog. The
// header carries the step title and back control, and a generated device link is
// cleared when the dialog closes so it cannot linger on screen.
(() => {
  const dialog = document.querySelector('[data-credential-dialog]');
  if (!dialog) return;
  const choices = dialog.querySelector('[data-credential-choices]');
  const panels = Array.from(dialog.querySelectorAll('[data-credential-panel]'));
  const title = dialog.querySelector('[data-credential-dialog-title]');
  const back = dialog.querySelector('[data-credential-back]');
  const deviceForm = dialog.querySelector('form[data-auth="device-link"]');
  let lastChoice = null;

  const resetDeviceLink = () => {
    if (!deviceForm) return;
    const result = deviceForm.querySelector('[data-device-link-result]');
    const input = deviceForm.querySelector('[data-device-link]');
    const copy = deviceForm.querySelector('[data-copy-device-link]');
    const qr = deviceForm.querySelector('[data-device-link-qr]');
    const expires = deviceForm.querySelector('[data-device-link-expires]');
    const create = deviceForm.querySelector('[data-device-link-create]');
    const cancel = deviceForm.querySelector('[data-device-link-cancel]');
    const done = deviceForm.querySelector('[data-device-link-done]');
    if (result) result.hidden = true;
    if (input) {
      input.value = '';
      input.removeAttribute('title');
    }
    if (copy) copy.setAttribute('data-copy', '');
    if (qr) {
      qr.hidden = true;
      qr.removeAttribute('src');
    }
    if (expires) expires.textContent = '';
    if (create) create.hidden = false;
    if (cancel) cancel.hidden = false;
    if (done) done.hidden = true;
  };

  const focusChoice = (name) => {
    const choice = name
      ? dialog.querySelector(`[data-credential-choice="${name}"]`)
      : dialog.querySelector('[data-credential-choice]');
    if (choice && !choice.disabled) choice.focus();
  };

  const focusPanel = (panel) => {
    if (!panel) return;
    const target = panel.querySelector('textarea, input[type="text"], button[type="submit"]');
    if (target) target.focus();
  };

  const show = (name, focus = true) => {
    const panel = name ? panels.find((item) => item.dataset.credentialPanel === name) : null;
    dialog.querySelectorAll('[data-auth-error]').forEach((node) => { node.textContent = ''; });
    if (choices) choices.hidden = Boolean(panel);
    panels.forEach((item) => { item.hidden = item !== panel; });
    if (title) title.textContent = panel ? (panel.dataset.credentialTitle || 'Add credential') : 'Add credential';
    if (back) back.hidden = !panel;
    if (!focus) return;
    if (panel) focusPanel(panel);
    else focusChoice(lastChoice);
  };

  const open = (name) => {
    if (name) lastChoice = name;
    if (!dialog.open) dialog.showModal();
    show(name || '', true);
  };

  const close = () => {
    if (dialog.open) dialog.close();
  };

  document.addEventListener('click', (event) => {
    if (event.target.closest('[data-credential-dialog-open]')) {
      event.preventDefault();
      resetDeviceLink();
      open(dialog.dataset.openCredential || '');
      return;
    }
    if (!dialog.contains(event.target)) return;
    if (event.target.closest('[data-credential-dialog-close]')) {
      event.preventDefault();
      close();
      return;
    }
    const choice = event.target.closest('[data-credential-choice]');
    if (choice) {
      event.preventDefault();
      if (choice.disabled) return;
      lastChoice = choice.dataset.credentialChoice;
      show(lastChoice);
      return;
    }
    if (event.target.closest('[data-credential-back]')) {
      event.preventDefault();
      show('');
    }
  });

  dialog.addEventListener('click', (event) => {
    if (event.target === dialog) close();
  });
  dialog.addEventListener('close', resetDeviceLink);

  if (dialog.dataset.openCredential) {
    const first = dialog.dataset.openCredential;
    dialog.dataset.openCredential = '';
    lastChoice = first;
    open(first);
  }
})();

// The issue or change title: the pencil beside the heading swaps it for a
// title-only form. The description has its own comment-style menu and form, so
// this is deliberately only the heading.
(() => {
  const parts = () => ({
    view: document.querySelector('[data-details-title-view]'),
    toggle: document.querySelector('[data-title-edit]'),
    form: document.querySelector('[data-title-edit-form]'),
    input: document.querySelector('[data-title-edit-input]'),
  });
  const set = (open) => {
    const p = parts();
    if (!p.form) return;
    if (p.view) p.view.hidden = open;
    if (p.toggle) p.toggle.hidden = open;
    p.form.hidden = !open;
    if (open && p.input) p.input.focus();
  };
  document.addEventListener('click', (event) => {
    if (event.target.closest('[data-title-edit]')) {
      event.preventDefault();
      set(true);
      return;
    }
    if (event.target.closest('[data-title-edit-cancel]')) {
      event.preventDefault();
      const p = parts();
      if (p.form) p.form.reset();
      set(false);
    }
  });
  document.addEventListener('keydown', (event) => {
    if (event.key !== 'Escape') return;
    const p = parts();
    if (p.form && !p.form.hidden) {
      p.form.reset();
      set(false);
    }
  });
})();

// A hash can point at a reply inside a collapsed thread. Open its ancestors
// before the browser tries to scroll, and repeat on click so a second click on
// the same permalink still finds the comment.
(() => {
  const reveal = (id) => {
    if (!id) return;
    const node = document.getElementById(id);
    if (!node) return;
    let details = node.closest('details');
    while (details) {
      details.open = true;
      details = details.parentElement && details.parentElement.closest('details');
    }
    if (node.matches('details')) node.open = true;
    expandFolds(node);
    requestAnimationFrame(() => node.scrollIntoView({ block: 'center' }));
  };
  const fromHash = () => {
    let id = window.location.hash.slice(1);
    if (!id) return;
    try { id = decodeURIComponent(id); } catch (_) {}
    reveal(id);
  };
  window.addEventListener('hashchange', fromHash);
  window.addEventListener('load', fromHash);
  // A swapped diff pane may contain the deep-linked inline comment. Wait until
  // the URL push has settled, then open every collapsed ancestor before scroll.
  document.body.addEventListener('htmx:afterSettle', fromHash);
  document.addEventListener('click', (event) => {
    const link = event.target.closest('a[href^="#"]');
    if (!link) return;
    let id = link.getAttribute('href').slice(1);
    if (!id) return;
    try { id = decodeURIComponent(id); } catch (_) {}
    reveal(id);
  });
  fromHash();
})();

// The file tree starts collapsed on narrow screens so the open file or diff is
// visible immediately, while the header stays at the top to open it. On a wide
// screen the tree starts open and the same header can still fold it away.
(() => {
  const narrow = () => window.matchMedia('(max-width: 760px)').matches;
  const set = (tree, collapsed) => {
    const button = tree.querySelector('[data-tree-toggle]');
    tree.classList.toggle('is-collapsed', collapsed);
    if (button) button.setAttribute('aria-expanded', String(!collapsed));
  };
  const init = (scope) => {
    const trees = [];
    if (scope instanceof Element && scope.matches('.file-tree')) trees.push(scope);
    if (scope && typeof scope.querySelectorAll === 'function') {
      scope.querySelectorAll('.file-tree').forEach((tree) => trees.push(tree));
    }
    trees.forEach((tree) => {
      if (narrow()) set(tree, true);
    });
  };
  init(document);
  document.body.addEventListener('click', (event) => {
    const button = event.target.closest('[data-tree-toggle]');
    if (!button) return;
    const tree = button.closest('.file-tree');
    if (tree) set(tree, !tree.classList.contains('is-collapsed'));
  });
  document.body.addEventListener('htmx:afterSwap', (event) => init(event.target));
})();

// Code browser: keep the file tree's active row and expanded ancestors in sync
// when HTMX replaces the main pane. The full-page render already resolves this
// server-side; this only closes the gap for fragment navigation.
(() => {
  const sync = (treeID, main) => {
    const tree = document.getElementById(treeID);
    if (!tree || !main) return;
    const path = main.dataset.path || '';
    tree.querySelectorAll('.active').forEach((el) => el.classList.remove('active'));
    if (!path) return;
    const node = Array.from(tree.querySelectorAll('[data-path]')).find((el) => el.dataset.path === path);
    if (!node) return;
    node.classList.add('active');
    let details = node.matches('details') ? node : node.closest('details');
    while (details) {
      details.open = true;
      details = details.parentElement.closest('details');
    }
    if (!node.matches('details')) node.scrollIntoView({ block: 'nearest' });
  };
  document.body.addEventListener('htmx:afterSwap', (event) => {
    const main = event.target;
    if (!main) return;
    const treeID = main.id === 'code-main' ? 'file-tree' : main.id === 'review-main' ? 'review-tree' : '';
    if (!treeID) return;
    sync(treeID, main);
    // If the old file had scrolled the page down, the next file should start at
    // its own top rather than midway through.
    if (main.getBoundingClientRect().top < 60) {
      main.scrollIntoView({ block: 'start' });
    }
  });
})();

// Review Files tab: viewed progress is browser-local, scoped by repository,
// request, account and head so a moved revision starts unreviewed. The tree and
// previous/next controls share this key; Reset clears it explicitly.
(() => {
  const fallback = new Map();
  const read = (key) => {
    if (!key) return new Set();
    try {
      const stored = localStorage.getItem(key);
      if (stored !== null) {
        const raw = JSON.parse(stored);
        if (Array.isArray(raw)) return new Set(raw.filter((value) => typeof value === 'string'));
      }
    } catch (_) {}
    const raw = fallback.get(key);
    return raw ? new Set(raw) : new Set();
  };
  const write = (key, set) => {
    if (!key) return;
    const values = Array.from(set).sort();
    try {
      if (values.length === 0) localStorage.removeItem(key);
      else localStorage.setItem(key, JSON.stringify(values));
      fallback.delete(key);
    } catch (_) {
      fallback.set(key, values);
    }
  };
  const host = () => document.querySelector('[data-review-viewed-key]');
  const key = () => {
    const el = host();
    return el ? el.dataset.reviewViewedKey || '' : '';
  };
  const main = () => document.getElementById('review-main');
  const currentPath = () => {
    const el = main();
    return el ? el.dataset.path || '' : '';
  };
  const fileRows = () => Array.from(document.querySelectorAll('#review-tree .tree-file[data-path]'));
  const setMarker = (row, viewed) => {
    row.classList.toggle('is-viewed', viewed);
    const mark = row.querySelector('[data-viewed-mark]');
    if (!mark) return;
    mark.classList.toggle('is-viewed', viewed);
    const label = viewed ? 'Viewed' : 'Not viewed';
    mark.setAttribute('aria-label', label);
    mark.setAttribute('title', label);
  };
  const apply = () => {
    const nav = host();
    if (!nav) return;
    const viewed = read(key());
    const rows = fileRows();
    let count = 0;
    rows.forEach((row) => {
      const on = viewed.has(row.dataset.path || '');
      setMarker(row, on);
      if (on) count += 1;
    });
    const progress = nav.querySelector('[data-review-progress]');
    const total = parseInt(progress && progress.dataset.reviewedTotal || '', 10) || rows.length;
    const reviewed = Math.min(count, total);
    const remaining = Math.max(0, total - reviewed);
    if (progress) {
      progress.dataset.reviewedCount = String(reviewed);
      progress.textContent = `${reviewed} of ${total} file${total === 1 ? '' : 's'} reviewed · ${remaining} remaining`;
    }
    const toggle = nav.querySelector('[data-review-viewed-toggle]');
    if (toggle) {
      const path = currentPath();
      toggle.checked = !!path && viewed.has(path);
      toggle.disabled = !path;
      const label = toggle.closest('.review-viewed-toggle');
      if (label) {
        label.title = (toggle.checked
          ? 'Mark this file as not reviewed. '
          : 'Mark this file as reviewed. ') + 'Viewed state is saved in this browser for this revision.';
      }
    }
    const reset = nav.querySelector('[data-review-viewed-reset]');
    if (reset) reset.disabled = viewed.size === 0;
  };
  const setViewed = (checked) => {
    const storeKey = key();
    const path = currentPath();
    if (!storeKey || !path) return;
    const viewed = read(storeKey);
    if (checked) viewed.add(path);
    else viewed.delete(path);
    write(storeKey, viewed);
    apply();
  };
  document.addEventListener('change', (event) => {
    const toggle = event.target.closest && event.target.closest('[data-review-viewed-toggle]');
    if (toggle) setViewed(toggle.checked);
  });
  document.addEventListener('click', (event) => {
    const reset = event.target.closest && event.target.closest('[data-review-viewed-reset]');
    if (!reset) return;
    event.preventDefault();
    write(key(), new Set());
    apply();
    const status = document.querySelector('[data-review-status]');
    if (status) status.textContent = 'Viewed marks reset for this revision.';
  });
  document.addEventListener('keydown', (event) => {
    if (!event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
    if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return;
    const target = event.target;
    if (target && target.closest && target.closest('input, textarea, select, [contenteditable="true"], dialog[open]')) return;
    if (!host()) return;
    const control = document.querySelector(event.key === 'ArrowLeft' ? '[data-review-prev]' : '[data-review-next]');
    if (!control || control.tagName !== 'A') return;
    event.preventDefault();
    control.click();
  });
  const init = (scope) => {
    if (!host()) return;
    if (scope instanceof Element) {
      if (scope.matches('#review-main') || scope.querySelector('#review-main')) apply();
      return;
    }
    apply();
  };
  init(document);
  document.body.addEventListener('htmx:afterSwap', (event) => init(event.target));
  window.addEventListener('storage', () => apply());
})();

// Live step output. A running attempt reports each step's byte range, so the
// step that is running can be tailed in its own accordion entry instead of
// repeating every step in a separate job-output pane. The head and summary are
// refreshed in place by htmx, and so are the step rows: a live answer patches the
// state of the rows the page already has and gives a newly running step its pane,
// so an open step keeps the output it has already loaded. This only follows the
// running step's bytes. The tail starts at the step's own offset, and a step
// whose range is final asks the live poll for the next structure instead of
// reloading the document.
//
// A reader's open and closed steps are simply the ones on the page, because no
// patch rebuilds a row. The live summary is rebuilt on every poll and a new
// attempt replaces the log section, so the open-state record below preserves an
// open step or provenance disclosure across either swap. Anything that did not
// exist before keeps whatever the server rendered.
(() => {
  const card = document.querySelector('[data-live-run]');
  if (!card) return;

  const focused = () => document.hasFocus();
  const paused = () => document.visibilityState === 'hidden' || (!focused() && !returning());
  const stale = () => card.dispatchEvent(new CustomEvent('vole-stale', { bubbles: true }));
  const fresh = () => card.dispatchEvent(new CustomEvent('vole-fresh', { bubbles: true }));

  let active = null;
  let openDetails = null;

  // Steps run in order, so the last live pane is the running one. A pane drops
  // the marker as soon as its own tail sees the final range; a tab that was
  // paused when that happened can leave one behind, and that one is always
  // earlier in the list than the step now running.
  const runningPane = () => {
    const panes = document.querySelectorAll('pre[data-live-step-log]');
    return panes.length ? panes[panes.length - 1] : null;
  };

  // The head and summary swap on every live poll, and a new attempt replaces
  // the log rows. Remember which disclosures a reader opened before the swap so
  // an expanded step, Source, or Execution section stays open.
  document.body.addEventListener('htmx:beforeSwap', () => {
    if (!document.getElementById('run-live')) return;
    openDetails = new Map();
    document.querySelectorAll('details.run-log[id], details.run-detail-section[id]').forEach((details) => {
      openDetails.set(details.id, details.open);
    });
  });
  // Every swap is the head and summary, a patched row, or a replaced section.
  // Whichever it was, the running step's pane is the one to follow.
  document.body.addEventListener('htmx:afterSwap', () => {
    startTail(runningPane());
  });
  // The settle event is after htmx has processed the new rows and bound their
  // toggle handlers, so reopening a step here loads its range instead of
  // opening an empty pane.
  document.body.addEventListener('htmx:afterSettle', () => {
    if (!openDetails) return;
    openDetails.forEach((open, id) => {
      const details = document.getElementById(id);
      if (details && details.open !== open) details.open = open;
    });
    openDetails = null;
  });

  function startTail(pane) {
    // The same pane is still in place: a summary or another row's state moved,
    // or the reader returned to a tail that was already following this step.
    if (active && active.pane === pane) return;
    if (active) active.stop();
    if (!pane) return;

    const url = pane.dataset.logUrl;
    if (!url) return;
    const decoder = new TextDecoder();
    let offset = Number(pane.dataset.logOffset || 0);
    let timer = 0;

    const state = {
      pane,
      stopped: false,
      inflight: false,
      stop() {
        this.stopped = true;
        // The pane holds the whole range a reader can get, so it is no longer
        // live: the next patch that adds a running step must not be mistaken
        // for this one.
        pane.removeAttribute('data-live-step-log');
        if (active === this) active = null;
      },
      wake() {
        if (this.stopped) return;
        if (paused()) {
          stale();
          return;
        }
        if (this.inflight) return;
        clearTimeout(timer);
        tick();
      },
    };
    active = state;

    const schedule = () => {
      if (state.stopped) return;
      if (paused()) {
        stale();
        return;
      }
      clearTimeout(timer);
      timer = setTimeout(tick, 1000);
    };

    async function tick() {
      if (state.stopped || state.inflight) return;
      if (!pane.isConnected) {
        state.stop();
        return;
      }
      state.inflight = true;
      try {
        let res;
        try {
          res = await fetch(url + '&after=' + offset, {
            cache: 'no-store',
            credentials: 'same-origin',
          });
        } catch (_) {
          schedule();
          return;
        }
        if (state.stopped) return;
        if (res.status === 404) {
          fresh();
          schedule();
          return;
        }
        if (!res.ok) {
          schedule();
          return;
        }
        fresh();
        let buf;
        try {
          buf = await res.arrayBuffer();
        } catch (_) {
          schedule();
          return;
        }
        if (buf.byteLength) {
          const stick = pane.scrollTop + pane.clientHeight >= pane.scrollHeight - 12;
          pane.appendChild(document.createTextNode(decoder.decode(buf, { stream: true })));
          offset += buf.byteLength;
          if (stick) pane.scrollTop = pane.scrollHeight;
        }
        if (res.headers.get('X-Step-Final') === '1') {
          pane.appendChild(document.createTextNode(decoder.decode()));
          // The range is complete: stop, and let the next poll's patch say what
          // runs now. Starting this step again would replay its output.
          state.stop();
          document.body.dispatchEvent(new CustomEvent('vole-refresh'));
          return;
        }
        schedule();
      } finally {
        state.inflight = false;
      }
    }

    if (paused()) stale();
    else tick();
  }

  startTail(runningPane());
  document.body.addEventListener('vole-refresh', () => {
    if (active && !active.stopped) active.wake();
    else startTail(runningPane());
  });
})();

// The words for a duration and for an age. The server renders the same ones, so
// a page without scripts still reads; this keeps the values moving between the
// polls that refresh the surrounding row. The formatting matches
// internal/format.Duration and humanSince in server/web/ui.go.
const duration = (ms) => {
  if (!(ms > 0)) return '0s';
  if (ms < 1000) return `${Math.floor(ms)}ms`;
  let seconds = Math.round(ms / 1000);
  const hours = Math.floor(seconds / 3600);
  seconds -= hours * 3600;
  const minutes = Math.floor(seconds / 60);
  seconds -= minutes * 60;
  if (hours > 0 && minutes === 0 && seconds === 0) return `${hours}h`;
  if (hours > 0 && seconds === 0) return `${hours}h ${minutes}m`;
  if (hours > 0) return `${hours}h ${minutes}m ${seconds}s`;
  if (minutes > 0 && seconds === 0) return `${minutes}m`;
  if (minutes > 0) return `${minutes}m ${seconds}s`;
  return `${seconds}s`;
};

const since = (unix, now) => {
  if (!unix) return '';
  const age = now - unix * 1000;
  if (age < 60000) return 'just now';
  if (age < 3600000) return `${Math.floor(age / 60000)}m ago`;
  if (age < 86400000) return `${Math.floor(age / 3600000)}h ago`;
  return `${Math.floor(age / 86400000)}d ago`;
};

// Relative times and live durations. A run that is waiting or running would
// otherwise show a frozen duration until the next page load, and asking the
// server every second for a clock would be wasteful.
(() => {
  const set = (element, value) => {
    if (element.textContent !== value) element.textContent = value;
  };

  const tick = () => {
    const now = Date.now();
    document.querySelectorAll('[data-clock-from]').forEach((element) => {
      const from = Number(element.getAttribute('data-clock-from')) * 1000;
      if (!Number.isFinite(from) || from <= 0) return;
      set(element, duration(now - from));
    });
    document.querySelectorAll('[data-since]').forEach((element) => {
      const unix = Number(element.getAttribute('data-since'));
      if (!Number.isFinite(unix) || unix <= 0) return;
      set(element, since(unix, now));
    });
  };

  tick();
  setInterval(() => {
    if (document.visibilityState === 'visible') tick();
  }, 1000);
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') tick();
  });
  // HTMX replaces whole sections of a change's sidebar. The next tick adopts
  // whatever times arrived with the new markup.
  document.body.addEventListener('htmx:afterSwap', tick);
})();

// The palette's shortcut hint names the reader's own modifier key. The markup
// carries Ctrl K, which is also what a browser that blocks scripts shows.
(() => {
  const platform = navigator.userAgentData?.platform || navigator.platform || navigator.userAgent || '';
  const mac = /Mac|iPhone|iPad|iPod/i.test(platform);
  document.querySelectorAll('[data-palette-key]').forEach((hint) => {
    hint.textContent = mac ? '⌘K' : 'Ctrl K';
  });
})();

// The global search opens a command palette over issues, changes and comments.
// The top bar's launcher is a button shaped like the input it replaces; the
// dialog has a field because the results must stay open while the reader types.
// HTMX fetches the rows, so this only opens and closes the dialog and moves the
// selection between links. Every row is a link, so Enter and a click navigate
// to the same place.
(() => {
  const dialog = document.querySelector('#search-palette');
  if (!dialog || typeof dialog.showModal !== 'function') return;
  const form = dialog.querySelector('.palette-search');
  const input = dialog.querySelector('#search-palette-input');
  const results = dialog.querySelector('#palette-results');
  const launcher = document.querySelector('[data-palette-open]');
  if (!form || !input || !results) return;

  let selected = -1;
  const rows = () => Array.from(results.querySelectorAll('[data-palette-row]'));

  const select = (index) => {
    const list = rows();
    if (!list.length) {
      selected = -1;
      input.removeAttribute('aria-activedescendant');
      return;
    }
    selected = Math.max(0, Math.min(index, list.length - 1));
    list.forEach((row, i) => {
      const active = i === selected;
      if (active) row.id = row.id || 'palette-row-' + i;
      row.classList.toggle('is-selected', active);
      row.setAttribute('aria-selected', active ? 'true' : 'false');
      if (active) {
        input.setAttribute('aria-activedescendant', row.id);
        row.scrollIntoView({ block: 'nearest' });
      }
    });
  };

  const open = () => {
    if (!dialog.open) dialog.showModal();
    input.focus();
    input.select();
    // Reopening should show the rows for the query already in the field. htmx
    // drops the event if the value has not changed since the last request.
    if (window.htmx) htmx.trigger(input, 'input');
  };

  if (launcher) {
    launcher.addEventListener('click', (event) => {
      event.preventDefault();
      open();
    });
  }

  document.addEventListener('keydown', (event) => {
    if (!(event.ctrlKey || event.metaKey) || event.altKey || event.key.toLowerCase() !== 'k') return;
    event.preventDefault();
    open();
  });

  dialog.querySelector('[data-palette-close]')?.addEventListener('click', () => dialog.close());
  // A click on the backdrop is aimed at the dialog itself; its content fills the
  // rest of the box.
  dialog.addEventListener('click', (event) => {
    if (event.target === dialog) dialog.close();
  });
  dialog.addEventListener('close', () => {
    selected = -1;
    input.removeAttribute('aria-activedescendant');
    rows().forEach((row) => {
      row.classList.remove('is-selected');
      row.setAttribute('aria-selected', 'false');
    });
  });

  input.addEventListener('keydown', (event) => {
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      select(selected + 1);
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      select(selected - 1);
    }
  });

  form.addEventListener('submit', (event) => {
    // The palette is the whole search surface, so Enter must never navigate to
    // a page behind it. With no selected row there is nothing to open yet.
    event.preventDefault();
    const list = rows();
    if (selected < 0 || !list[selected]) return;
    window.location.assign(list[selected].href);
  });

  // A new result set invalidates the old selection. Start on the best match so
  // Enter after a pause opens it.
  document.body.addEventListener('htmx:afterSwap', (event) => {
    if (event.target !== results) return;
    selected = -1;
    select(rows().length ? 0 : -1);
  });
})();

// Live regions. A page in an unfocused window is not being watched, so its polls
// stop asking the server for an answer nobody reads. Returning to the window
// refreshes at once instead of waiting out the interval, even if the browser
// reports no focus for the first frame: htmx polls listen for vole-refresh, and
// the run page's step tail resumes on the same event. Only queued and running
// rows are marked; a finished run cannot change its word.
//
// HTMX compiles an hx-trigger filter with Function(), which the CSP forbids
// (script-src 'self'), so the skip is here, on htmx:beforeRequest, and not in the
// trigger. An hx-trigger that grows a filter is the CSP error again.
(() => {
  const regions = new Set();

  const regionOf = (element) => (element && element.closest ? element.closest('[data-live]') : null);

  const sync = () => {
    document.body.classList.toggle('is-stale', regions.size > 0);
  };

  const mark = (region) => {
    if (!region || region.classList.contains('is-stale')) return;
    region.classList.add('is-stale');
    regions.add(region);
    sync();
  };

  const fresh = (region) => {
    if (!region) return;
    if (!region.classList.contains('is-stale')) return;
    region.classList.remove('is-stale');
    regions.delete(region);
    sync();
  };

  document.addEventListener('vole-stale', (event) => mark(regionOf(event.target)));
  document.addEventListener('vole-fresh', (event) => fresh(regionOf(event.target)));

  // A poll that comes due while the window is unfocused or hidden is skipped,
  // and that is the moment its answer stops being current. The return refresh
  // is let through for its short window, then the pause resumes.
  document.body.addEventListener('htmx:beforeRequest', (event) => {
    if (document.hasFocus() || returning()) return;
    const element = event.detail.elt;
    const trigger = element && element.getAttribute ? element.getAttribute('hx-trigger') : '';
    if (!trigger || !/(^|,)\s*every\s/.test(trigger)) return;
    event.preventDefault();
    mark(regionOf(element));
  });
  document.body.addEventListener('htmx:afterRequest', (event) => {
    if (event.detail.successful) fresh(regionOf(event.detail.elt));
  });

  const refresh = () => {
    if (document.visibilityState === 'hidden') return;
    noteReturn();
    document.body.dispatchEvent(new CustomEvent('vole-refresh'));
  };
  window.addEventListener('focus', refresh);
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') refresh();
  });
})();

// 3D previews. three.js and its loaders are a large module, so the viewer is
// imported only when the page contains a model; the server renders a download
// link inside every [data-model] host, which is what stays if this never loads.
(() => {
  const SELECTOR = '[data-model]';
  let viewer = null;
  const live = new Set();

  const load = () => {
    if (!viewer) viewer = import('/-/static/models/model-viewer.js');
    return viewer;
  };

  const hostsIn = (scope) => {
    const hosts = [];
    if (scope instanceof Element && scope.matches(SELECTOR)) hosts.push(scope);
    if (scope && typeof scope.querySelectorAll === 'function') {
      scope.querySelectorAll(SELECTOR).forEach((host) => hosts.push(host));
    }
    return hosts;
  };

  const upgrade = (scope) => {
    const hosts = hostsIn(scope);
    if (!hosts.length) return;
    load().then((module) => hosts.forEach((host) => {
      module.upgrade(host);
      if (host.isConnected) live.add(host);
    }), () => {
      // A failed import leaves the server's fallback in place; a later swap may
      // try again rather than keeping the rejected promise forever.
      viewer = null;
    });
  };

  upgrade(document);
  // The code browser swaps the open file into the pane, and a diff swaps the
  // whole review pane: a new host is a new viewer. A host that is no longer in
  // the document lost the swap, so its WebGL context and buffers are released
  // now instead of waiting for the garbage collector.
  document.body.addEventListener('htmx:afterSwap', (event) => {
    for (const host of live) {
      if (host.isConnected) continue;
      host.dispatchEvent(new CustomEvent('vole:dispose'));
      live.delete(host);
    }
    upgrade(event.target);
  });
})();

// Review drafts live on the server. This opens the review form as a modal,
// adds a debounced summary/decision autosave, and stages inline comments in
// place; without JavaScript the form renders inline and the same forms work as
// ordinary posts (see static/noscript.css).
(() => {
  const announce = (message) => {
    document.querySelectorAll('[data-review-status]').forEach((status) => {
      status.textContent = message;
    });
  };

  const refreshPanel = async () => {
    const panel = document.querySelector('[data-review-draft]');
    if (!panel || !panel.dataset.reviewPanelUrl) return;
    const oldForm = panel.querySelector('form[data-review-form]');
    // Flush pending summary/decision edits and wait for their autosaves before
    // asking the server for the refreshed panel.
    await settleReviewSaves(oldForm);
    const url = new URL(panel.dataset.reviewPanelUrl, window.location.origin);
    url.searchParams.set('next', window.location.pathname + window.location.search);
    try {
      const res = await fetch(url.toString(), { credentials: 'same-origin' });
      if (!res.ok) return;
      const html = (await res.text()).trim();
      if (!html) return;
      const holder = document.createElement('div');
      holder.innerHTML = html;
      const next = holder.firstElementChild;
      if (!next) return;
      if (!panel.isConnected) return;
      // Finish any edits made while the request was in flight; the timers and
      // save maps are keyed by the old form element that is about to go away.
      await settleReviewSaves(oldForm);
      if (!panel.isConnected) return;
      const summary = oldForm && oldForm.querySelector('[name="summary"]');
      const state = oldForm && oldForm.querySelector('[name="state"]');
      const summaryValue = summary ? summary.value : null;
      const stateValue = state ? state.value : null;
      // Read the dialog's open state immediately before replacing it: the user
      // may have opened or closed it while the save and fetch were in flight.
      const wasOpen = Boolean(panel.open);
      panel.replaceWith(next);
      // The dialog is a native modal: replacing its node closes it, so restore
      // the open state when a swap happens while the composer is on screen.
      if (wasOpen && next.matches && next.matches('dialog')) {
        if (typeof next.showModal === 'function') next.showModal();
        else next.setAttribute('open', '');
      }
      // Preserve the form's current values across the swap in case a save
      // failed or the user typed while the refresh was in flight.
      const newForm = next.querySelector('form[data-review-form]');
      if (newForm) {
        const newSummary = newForm.querySelector('[name="summary"]');
        const newState = newForm.querySelector('[name="state"]');
        if (newSummary && summaryValue !== null) newSummary.value = summaryValue;
        if (newState && stateValue !== null) newState.value = stateValue;
      }
      // The header action's staged count lives outside the swapped panel.
      const countEl = next.querySelector('[data-review-count]');
      if (countEl) {
        const count = parseInt(countEl.textContent.trim(), 10) || 0;
        document.querySelectorAll('[data-review-count]').forEach((badge) => {
          if (next.contains(badge)) return;
          badge.textContent = String(count);
          badge.hidden = count === 0;
        });
      }
      if (oldForm) {
        timers.delete(oldForm);
        runningSaves.delete(oldForm);
      }
      document.body.dispatchEvent(new Event('htmx:afterSwap', { bubbles: true }));
    } catch (_) {}
  };

  const draftBody = (form) => {
    const data = new FormData();
    for (const name of ['csrf', 'draft', 'base', 'head', 'next', 'state']) {
      const field = form.querySelector(`[name="${name}"]`);
      if (field) data.set(name, field.value);
    }
    const summary = form.querySelector('[name="summary"]');
    data.set('summary', summary ? summary.value : '');
    return data;
  };

  const saveDraft = async (form) => {
    const panel = form.closest('[data-review-draft]');
    const saved = panel && panel.querySelector('[data-review-saved]');
    if (saved) saved.textContent = 'Saving draft…';
    try {
      const res = await fetch(form.getAttribute('action'), {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'X-Vole-Draft': 'autosave' },
        body: draftBody(form),
      });
      if (!res.ok) {
        const message = (await res.text()).trim() || `HTTP ${res.status}`;
        throw new Error(message);
      }
      if (saved) saved.textContent = 'Draft saved';
    } catch (error) {
      if (saved) saved.textContent = 'Could not save draft: ' + error.message;
    }
  };

  const timers = new Map();
  const runningSaves = new Map();
  const rememberSave = (form, promise) => {
    let set = runningSaves.get(form);
    if (!set) {
      set = new Set();
      runningSaves.set(form, set);
    }
    set.add(promise);
    const done = () => {
      set.delete(promise);
      if (!set.size && runningSaves.get(form) === set) runningSaves.delete(form);
    };
    promise.then(done, done);
    return promise;
  };

  const settleReviewSaves = async (form) => {
    if (!form) return;
    for (;;) {
      const pending = timers.get(form);
      if (pending) {
        clearTimeout(pending);
        timers.delete(form);
        if (form.dataset.reviewSubmitting !== '1') {
          rememberSave(form, saveDraft(form));
        }
      }
      const saves = runningSaves.get(form);
      if (!saves || !saves.size) return;
      await Promise.allSettled(Array.from(saves));
    }
  };

  const scheduleSave = (form, immediate = false) => {
    if (!form || form.dataset.reviewSubmitting === '1') return;
    const pending = timers.get(form);
    if (pending) clearTimeout(pending);
    if (immediate) {
      timers.delete(form);
      rememberSave(form, saveDraft(form));
      return;
    }
    timers.set(form, window.setTimeout(() => {
      timers.delete(form);
      if (form.dataset.reviewSubmitting === '1') return;
      rememberSave(form, saveDraft(form));
    }, 450));
  };

  document.addEventListener('input', (event) => {
    const form = event.target.closest && event.target.closest('form[data-review-form]');
    if (!form || event.target.name !== 'summary') return;
    scheduleSave(form);
  });

  document.addEventListener('change', (event) => {
    const form = event.target.closest && event.target.closest('form[data-review-form]');
    if (!form || event.target.name !== 'state') return;
    scheduleSave(form, true);
  });

  document.addEventListener('focusout', (event) => {
    const form = event.target.closest && event.target.closest('form[data-review-form]');
    if (!form || event.target.name !== 'summary') return;
    // Moving focus to any control in the review panel (Save/Submit/Discard, the
    // stale-head actions, or a staged comment control) is an explicit action;
    // the submit handler cancels pending timers and awaits in-flight saves, so
    // do not flush one just before the click.
    const next = event.relatedTarget;
    const panel = form.closest('[data-review-draft]');
    if (next && panel && panel.contains(next)) return;
    if (timers.has(form)) scheduleSave(form, true);
  });

  window.addEventListener('pagehide', () => {
    document.querySelectorAll('form[data-review-form]').forEach((form) => {
      if (form.dataset.reviewSubmitting === '1') return;
      if (!timers.has(form)) return;
      clearTimeout(timers.get(form));
      timers.delete(form);
      try {
        fetch(form.getAttribute('action'), {
          method: 'POST',
          credentials: 'same-origin',
          keepalive: true,
          headers: { 'X-Vole-Draft': 'autosave' },
          body: draftBody(form),
        });
      } catch (_) {}
    });
  });

  document.addEventListener('click', (event) => {
    const target = event.target instanceof Element ? event.target : null;
    if (!target) return;
    const opener = target.closest('[data-review-dialog-open]');
    if (opener) {
      event.preventDefault();
      const dialog = document.querySelector('[data-review-dialog]');
      if (!dialog || dialog.open) return;
      if (typeof dialog.showModal === 'function') dialog.showModal();
      else dialog.setAttribute('open', '');
      const first = dialog.querySelector('select[name="state"], [name="summary"]');
      if (first) first.focus();
      return;
    }
    const close = target.closest('[data-review-dialog-close]');
    if (close) {
      event.preventDefault();
      const dialog = close.closest('dialog');
      if (dialog && dialog.open) dialog.close();
      return;
    }
    const dialog = target.closest('dialog[data-review-dialog]');
    if (dialog && target === dialog && dialog.open) dialog.close();
  });

  document.addEventListener('submit', async (event) => {
    // A confirmation dialog prevents the first submit and re-dispatches after
    // acceptance; let that pass through to the dialog's own replay.
    if (event.defaultPrevented) return;
    const form = event.target;
    if (!(form instanceof HTMLFormElement)) return;
    const reviewForm = form.matches('form[data-review-form]') ? form : null;
    const panel = form.closest('[data-review-draft]');
    // Any form inside the review panel can delete or change the draft (the
    // review form itself, the stale-head retarget/discard forms, staged comment
    // edits/removals). Guard all of them against an in-flight autosave from the
    // panel's review form, not just the primary review form.
    const owner = reviewForm || (panel && panel.querySelector('form[data-review-form]'));
    if (owner) {
      // Only the one-shot replay after waiting for an autosave may proceed
      // while submitting. Any other submit of the same form (double-clicking
      // Submit review, confirming discard again while the first submit is
      // awaiting) must not race the in-flight autosave.
      if (form.dataset.reviewSubmitting === '1') {
        if (form.dataset.reviewReplay === '1') {
          delete form.dataset.reviewReplay;
          return;
        }
        event.preventDefault();
        return;
      }
      const pending = timers.get(owner);
      if (pending) {
        clearTimeout(pending);
        timers.delete(owner);
      }
      // Mark the review form as submitting too, so scheduleSave/pagehide stop
      // generating fresh autosaves while any guarded action proceeds.
      owner.dataset.reviewSubmitting = '1';
      const saves = runningSaves.get(owner);
      if (saves && saves.size) {
        // Do not let an autosave land after submit/discard deletes the draft.
        // Finish in-flight saves first, then resubmit the user's action.
        event.preventDefault();
        form.dataset.reviewSubmitting = '1';
        const submitter = event.submitter;
        await Promise.allSettled(Array.from(saves));
        // The confirmation dialog was already accepted for this action; do not
        // prompt again when replaying it after the autosave settled.
        const confirmMessage = form.getAttribute('data-confirm');
        if (confirmMessage !== null) form.removeAttribute('data-confirm');
        form.dataset.reviewReplay = '1';
        try {
          if (submitter) form.requestSubmit(submitter);
          else form.requestSubmit();
        } finally {
          delete form.dataset.reviewReplay;
          if (confirmMessage !== null) form.setAttribute('data-confirm', confirmMessage);
        }
        return;
      }
      form.dataset.reviewSubmitting = '1';
      return;
    }
    const inline = form.closest('form[data-review-inline]');
    if (!inline) return;
    event.preventDefault();
    const errorBox = inline.querySelector('[data-inline-error]');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    try {
      const res = await fetch(inline.getAttribute('action'), {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'X-Vole-Draft': 'fetch' },
        body: new FormData(inline),
      });
      if (!res.ok) {
        const message = (await res.text()).trim() || `HTTP ${res.status}`;
        if (errorBox) {
          errorBox.textContent = message;
          errorBox.hidden = false;
        }
        return;
      }
      const row = inline.closest('tr.inline-comment');
      if (row) row.remove();
      await refreshPanel();
      announce('Inline review comment staged in your draft.');
    } catch (error) {
      if (errorBox) {
        errorBox.textContent = 'Could not stage the review comment: ' + error.message;
        errorBox.hidden = false;
      }
    }
  });
})();
