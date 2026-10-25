// Small progressive enhancements. The pages work without this file: it adds
// clipboard copy, select-to-submit, and a confirmation on destructive forms.
(() => {
  document.addEventListener('click', (event) => {
    const button = event.target.closest('[data-copy]');
    if (!button) return;
    const value = button.getAttribute('data-copy');
    if (!value) return;
    event.preventDefault();
    const done = () => {
      const original = button.textContent;
      button.textContent = 'Copied';
      setTimeout(() => { button.textContent = original; }, 1200);
    };
    if (navigator.clipboard) {
      navigator.clipboard.writeText(value).then(done, () => {});
    } else {
      const area = document.createElement('textarea');
      area.value = value;
      document.body.appendChild(area);
      area.select();
      document.execCommand('copy');
      area.remove();
      done();
    }
  });

  document.addEventListener('change', (event) => {
    const select = event.target.closest('[data-autosubmit]');
    if (select && select.form) select.form.submit();
  });

  document.addEventListener('submit', (event) => {
    const message = event.target.getAttribute('data-confirm');
    if (message && !window.confirm(message)) event.preventDefault();
  });
})();

// Label token input. Without JavaScript the text field still submits labels as a
// comma-separated value; with it, labels become removable chips and existing
// labels are offered as suggestions.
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
