// Page behaviour the server does not render: clipboard copy, select-to-submit,
// and a confirmation on destructive forms. The pages need this file.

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

(() => {
  document.addEventListener('click', (event) => {
    const button = event.target.closest('[data-copy]');
    if (!button) return;
    const value = button.getAttribute('data-copy');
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

  document.addEventListener('submit', (event) => {
    const message = event.target.getAttribute('data-confirm');
    if (message && !window.confirm(message)) event.preventDefault();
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
      worker = new Worker('/static/prism-worker.js');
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

// One discussion composer per page. Reply buttons only select their target; the
// visible "Replying to ..." chip can be cleared without losing the draft.
(() => {
  document.addEventListener('click', (event) => {
    const pick = event.target.closest('[data-reply-to]');
    if (pick) {
      event.preventDefault();
      const form = document.querySelector('.discussion-composer');
      if (!form) return;
      const input = form.querySelector('[data-reply-input]');
      const box = form.querySelector('[data-reply-target]');
      const name = form.querySelector('[data-reply-name]');
      if (!input || !box || !name) return;
      input.value = pick.dataset.replyTo || '';
      name.textContent = pick.dataset.replyAuthor || '';
      box.hidden = false;
      const textarea = form.querySelector('textarea[name="body"]');
      form.scrollIntoView({ behavior: 'smooth', block: 'end' });
      if (textarea) textarea.focus({ preventScroll: true });
      return;
    }
    const clear = event.target.closest('[data-reply-clear]');
    if (!clear) return;
    const form = clear.closest('.discussion-composer');
    if (!form) return;
    const input = form.querySelector('[data-reply-input]');
    const box = form.querySelector('[data-reply-target]');
    const name = form.querySelector('[data-reply-name]');
    if (input) input.value = '';
    if (name) name.textContent = '';
    if (box) box.hidden = true;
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

// Comment card menus: one small menu holds Reply, Copy, Edit and Delete. The
// edit form is part of the card, so opening it does not navigate away.
(() => {
  const closeMenus = (except) => {
    document.querySelectorAll('[data-comment-menu]').forEach((menu) => {
      const list = menu.querySelector('[data-comment-menu-list]');
      const toggle = menu.querySelector('[data-comment-menu-toggle]');
      if (!list || list === except) return;
      list.hidden = true;
      if (toggle) toggle.setAttribute('aria-expanded', 'false');
    });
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
      return;
    }

    const item = event.target.closest('[data-comment-menu-list] button, [data-comment-menu-list] a');
    if (item) {
      if (item.hasAttribute('data-comment-edit')) {
        const article = item.closest('.comment');
        const form = article && article.querySelector('[data-comment-edit-form]');
        if (article && form) {
          article.classList.add('editing');
          form.hidden = false;
          const textarea = form.querySelector('textarea');
          if (textarea) textarea.focus();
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
      if (article && form) {
        article.classList.remove('editing');
        form.hidden = true;
      }
    }
  });
  document.addEventListener('submit', (event) => {
    if (event.target.closest('[data-comment-menu]')) closeMenus();
  });
  document.addEventListener('keydown', (event) => {
    if (event.key === 'Escape') closeMenus();
  });
})();

// A hash can point at a reply inside a collapsed thread. Open its ancestors
// before the browser tries to scroll, and repeat on click so a second click on
// the same "replying to" link still finds the comment.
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

// Landing a change request is the end of the review loop, so the page it lands on
// gets one burst of confetti. The library is a separate 25 KB asset and is fetched
// only on the redirect that carries ?merged=1: no other page pays for it, and a
// reload, bookmark or shared link is an ordinary visit because the flag is dropped
// from the address as soon as it has been read.
//
// The burst is drawn by an instance created with useWorker:false, not by the
// library's default export. The default export opts into a Web Worker built from
// a blob: URL, and this page's CSP (default-src 'self', no worker-src) blocks that
// worker — but the library hands its canvas to the worker anyway, transferring it
// with transferControlToOffscreen, and then draws nothing: the canvas is present
// and permanently empty, with no error to see. An instance that draws on the main
// thread costs a few hundred particles for a few seconds, which is nothing, and
// needs no CSP change.
//
// The volley is the library's "fireworks" preset, cut from fifteen seconds to just
// over one, because the page this lands on is one you are about to read. Every
// particle is thrown in from the left or right edge of the viewport: nothing opens
// in the middle of the page, so the celebration frames the content instead of
// covering it. The count steps down with the clock, which keeps it to roughly five
// hundred particles in total.
(() => {
  const params = new URLSearchParams(window.location.search);
  if (!params.has('merged')) return;
  params.delete('merged');
  const rest = params.toString();
  window.history.replaceState(null, '',
    window.location.pathname + (rest ? '?' + rest : '') + window.location.hash);

  const script = document.createElement('script');
  script.src = '/static/confetti.browser.js';
  script.onload = () => {
    if (typeof window.confetti !== 'function') return;
    const burst = window.confetti.create(null, { resize: true, useWorker: false });
    const look = {
      startVelocity: 30,
      spread: 180,
      ticks: 400,
      gravity: 0.5,
      decay: 0.92,
      scalar: 1.2,
      disableForReducedMotion: true,
    };

    // The "fireworks" volley, from the two side edges only, tapering as the clock
    // runs out.
    const volleyMs = 1200;
    const end = Date.now() + volleyMs;
    (function frame() {
      const left = end - Date.now();
      if (left <= 0) return;
      const particleCount = 60 * (left / volleyMs);
      burst({ ...look, particleCount, angle: 60, spread: 55, origin: { x: 0 } });
      burst({ ...look, particleCount, angle: 120, spread: 55, origin: { x: 1 } });
      setTimeout(frame, 250);
    })();
  };
  document.head.appendChild(script);
})();

// Live CI job output. The server serves the attempt's file from a byte offset and
// says when the log is final; the page asks again only while the job is running.
// Chunks are decoded with a streaming TextDecoder because a multi-byte character
// can straddle two byte offsets.
(() => {
  const follow = (pre) => {
    if (pre.dataset.logStreaming) return;
    pre.dataset.logStreaming = '1';
    const url = pre.dataset.logUrl;
    if (!url) return;
    const decoder = new TextDecoder();
    let offset = 0;
    let stopped = false;
    const finalOn404 = pre.dataset.logFinal === '1';
    const schedule = () => {
      if (!stopped) setTimeout(tick, 1000);
    };
    const tick = async () => {
      let res;
      try {
        res = await fetch(url + (url.includes('?') ? '&' : '?') + 'after=' + offset, {
          cache: 'no-store',
          credentials: 'same-origin',
        });
      } catch (_) {
        schedule();
        return;
      }
      if (res.status === 404) {
        if (finalOn404 || res.headers.get('X-Log-Final') === '1') return;
        schedule();
        return;
      }
      if (!res.ok) {
        schedule();
        return;
      }
      let buf;
      try {
        buf = await res.arrayBuffer();
      } catch (_) {
        schedule();
        return;
      }
      if (buf.byteLength) {
        const stick = pre.scrollTop + pre.clientHeight >= pre.scrollHeight - 12;
        pre.appendChild(document.createTextNode(decoder.decode(buf, { stream: true })));
        offset += buf.byteLength;
        if (stick) pre.scrollTop = pre.scrollHeight;
      }
      if (res.headers.get('X-Log-Final') === '1') {
        pre.appendChild(document.createTextNode(decoder.decode()));
        pre.dataset.logStreaming = 'done';
        const state = pre.closest('details')?.querySelector('.run-log-state');
        if (state) state.textContent = 'complete';
        return;
      }
      schedule();
    };
    tick();
  };

  document.querySelectorAll('details').forEach((details) => {
    const pre = details.querySelector('pre[data-log-stream]');
    if (!pre) return;
    if (details.open) follow(pre);
    details.addEventListener('toggle', () => {
      if (details.open) follow(pre);
    });
  });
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

// The repository tabs poll their open counts, and a number changing while the
// reader is looking somewhere else is easy to miss. A badge that moved keeps one
// short ring; the page's first counts are the baseline, so only a later poll that
// changes a number marks the tab. An out-of-band response replaces one badge at a
// time, so every swap reads all of them: the badge that has not been replaced yet
// is still the value already recorded and is left alone.
(() => {
  const seen = new Map();
  const read = () => {
    document.querySelectorAll('.tabs .chip-count[id]').forEach((badge) => {
      const value = badge.textContent.trim();
      if (seen.get(badge.id) === value) return;
      const first = !seen.has(badge.id);
      seen.set(badge.id, value);
      if (first) return;
      // The class is removed and the layout read in between so a second change
      // restarts the animation instead of finding the class already applied.
      badge.classList.remove('count-changed');
      void badge.offsetWidth;
      badge.classList.add('count-changed');
      badge.addEventListener('animationend', () => badge.classList.remove('count-changed'), { once: true });
    });
  };
  read();
  document.body.addEventListener('htmx:oobAfterSwap', read);
})();

// Avatars are drawn in the browser by DiceBear (static/dicebear-avatars.min.js).
// The server renders each account's initial on its ground colour, and this swaps
// the mark in once the page has the script: no script, no missing avatar, just
// the letter the page has always shown. HTMX swaps bring new names with them, so
// a replaced fragment is drawn too. The seed is the name in the attribute; the
// ground is read from the element, which keeps vole.css the only palette.
(() => {
  const draw = (root) => {
    if (window.VoleAvatars) window.VoleAvatars.renderAll(root);
  };
  draw(document);
  document.body.addEventListener('htmx:afterSwap', (event) => draw(event.target));

  // The disc in the sky is the moon on a dark theme and the sun on a light one,
  // so a theme switch redraws the avatars in place. theme.js writes data-theme on
  // <html>; watching it covers the account page's picker and the system following
  // the operating system.
  let theme = document.documentElement.getAttribute('data-theme');
  new MutationObserver(() => {
    const next = document.documentElement.getAttribute('data-theme');
    if (next === theme) return;
    theme = next;
    document.querySelectorAll('[data-avatar]').forEach((el) => { el.innerHTML = ''; });
    draw(document);
  }).observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
})();
