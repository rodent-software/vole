// Vole's only browser appearance preference is the text-size preset. It is
// stored in the browser, not on the account. This runs before the stylesheet
// links in the document head so a saved size does not flash.
(() => {
  const root = document.documentElement;
  const scaleKey = 'vole-font-scale';
  const scales = new Set(['small', 'medium', 'large']);

  const read = (key) => {
    try {
      return localStorage.getItem(key);
    } catch (err) {
      return null;
    }
  };
  const save = (key, value) => {
    try {
      localStorage.setItem(key, value);
    } catch (err) {
      // The page still switches; only the remembered choice is lost.
    }
  };
  const clear = (key) => {
    try {
      localStorage.removeItem(key);
    } catch (err) {
      // Nothing to clear when storage is unavailable.
    }
  };

  const savedScale = read(scaleKey);
  if (scales.has(savedScale)) {
    root.dataset.fontScale = savedScale;
  } else {
    if (savedScale) clear(scaleKey);
    root.dataset.fontScale = 'medium';
  }

  const sync = () => {
    const currentScale = root.dataset.fontScale || 'medium';
    document.querySelectorAll('[data-font-scale-select]').forEach((select) => {
      select.value = currentScale;
    });
  };

  document.addEventListener('change', (event) => {
    const target = event.target instanceof Element ? event.target : null;
    const scaleSelect = target && target.closest('[data-font-scale-select]');
    if (!scaleSelect) return;
    const value = scaleSelect.value;
    if (!scales.has(value)) return;
    root.dataset.fontScale = value;
    save(scaleKey, value);
    sync();
  });

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', sync, { once: true });
  } else {
    sync();
  }
})();
