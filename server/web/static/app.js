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

// fitTextarea gives a prefilled edit field the height of its content. The field
// stays resizable: this only picks the starting height, and typing grows it again.
const fitTextarea = (area) => {
  if (!area || area.hidden || area.offsetParent === null) return;
  area.style.height = 'auto';
  area.style.height = `${area.scrollHeight}px`;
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
          if (textarea) {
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
      set(false);
    }
  });
  document.addEventListener('keydown', (event) => {
    if (event.key !== 'Escape') return;
    const p = parts();
    if (p.form && !p.form.hidden) set(false);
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

// Live step output. A running attempt reports each step's log range as a
// structured event, so the step tabs can change while the job is still going.
// The selected step is fetched from its own byte range; the running step is
// tailed, and a completed step stops at X-Step-Final. The step tab bar itself is
// refreshed by htmx, which is also how this learns that the next step started.
(() => {
  const pane = document.querySelector('pre[data-live-step-log]');
  if (!pane) return;

  let current = '';
  let follow = true;
  let generation = 0;

  const list = () => document.getElementById('run-live-steps');
  const buttons = () => Array.from(document.querySelectorAll('#run-live-steps [data-step-number]'));
  const streamed = () => buttons().filter((button) => button.dataset.logUrl);
  const running = () => buttons().find((button) => button.dataset.stepStatus === 'running');
  const byNumber = (number) => buttons().find((button) => button.dataset.stepNumber === number);

  const mark = (number) => {
    buttons().forEach((button) => {
      const active = button.dataset.stepNumber === number;
      button.classList.toggle('active', active);
      button.setAttribute('aria-selected', active ? 'true' : 'false');
    });
  };

  const select = (button) => {
    if (!button || !button.dataset.logUrl) return;
    const number = button.dataset.stepNumber || '';
    const changed = number !== current;
    current = number;
    mark(number);
    if (changed) stream(button);
  };

  const stream = (button) => {
    const url = button.dataset.logUrl;
    let offset = Number(button.dataset.logOffset || 0);
    const id = ++generation;
    const decoder = new TextDecoder();
    pane.textContent = '';

    const schedule = () => {
      if (id === generation) setTimeout(tick, 1000);
    };

    const tick = async () => {
      if (id !== generation) return;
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
      if (id !== generation) return;
      if (res.status === 404) {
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
      if (id !== generation) return;
      if (buf.byteLength) {
        const stick = pane.scrollTop + pane.clientHeight >= pane.scrollHeight - 12;
        pane.appendChild(document.createTextNode(decoder.decode(buf, { stream: true })));
        offset += buf.byteLength;
        if (stick) pane.scrollTop = pane.scrollHeight;
      }
      if (res.headers.get('X-Step-Final') === '1') {
        pane.appendChild(document.createTextNode(decoder.decode()));
        return;
      }
      schedule();
    };

    tick();
  };

  // A poll that brings a new running step should move the pane with it, unless
  // the reader deliberately opened an earlier step.
  const sync = () => {
    if (!list()) return;
    const active = running();
    if (follow) {
      if (active) {
        if (active.dataset.stepNumber !== current) select(active);
        else mark(current);
      } else if (current) {
        mark(current);
      } else {
        const started = streamed();
        if (started.length) select(started[started.length - 1]);
      }
      return;
    }
    if (current) mark(current);
  };

  document.addEventListener('click', (event) => {
    const button = event.target.closest('#run-live-steps [data-log-url]');
    if (!button) return;
    follow = button.dataset.stepStatus === 'running';
    select(button);
  });

  document.body.addEventListener('htmx:afterSwap', () => {
    if (list()) sync();
  });

  sync();
})();

// A finished run's output is one pane with the steps as tabs. HTMX replaces the
// pane's text; this only moves the selected marker so the reader can see which
// step is on screen.
(() => {
  document.addEventListener('click', (event) => {
    const step = event.target.closest('[data-log-step]');
    if (!step) return;
    const list = step.closest('.run-log-steps');
    if (!list) return;
    list.querySelectorAll('[data-log-step]').forEach((button) => {
      const active = button === step;
      button.classList.toggle('active', active);
      button.setAttribute('aria-selected', active ? 'true' : 'false');
    });
  });
})();

// Relative times and live durations. The server renders the same words, so a page
// without scripts still reads; this keeps the values moving between the polls
// that refresh the surrounding row. A run that is waiting or running would
// otherwise show a frozen duration until the next page load, and asking the
// server every second for a clock would be wasteful. The formatting matches
// internal/format.Duration and humanSince in server/web/ui.go.
(() => {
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

// HTMX compiles an hx-trigger filter with Function(), which the CSP forbids
// (script-src 'self'). The polling elements therefore say a plain "every Ns" and
// this guard skips a tick while the tab is hidden, which is the one thing their
// old [document.visibilityState === 'visible'] filters did. A later filter would
// be the CSP error again, so pages keep their triggers filter-free.
(() => {
  const polls = (elt) => {
    const trigger = elt && elt.getAttribute && elt.getAttribute('hx-trigger');
    return trigger != null && /(^|,)\s*every\s/.test(trigger);
  };
  document.body.addEventListener('htmx:beforeRequest', (event) => {
    if (document.visibilityState === 'visible') return;
    if (polls(event.detail.elt)) event.preventDefault();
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

