// Everforest and a few named palettes are built in, and the instance repository
// may add theme packs of its own. The account page also carries a text-size
// preset. All of it is a browser preference: a saved choice wins; with no saved
// theme, the medium Everforest variant follows the operating system. This runs
// before the stylesheet links in the document head so neither choice flashes.
(() => {
  const root = document.documentElement;
  const themeKey = 'vole-theme';
  const scaleKey = 'vole-font-scale';
  const dark = window.matchMedia('(prefers-color-scheme: dark)');
  // The server writes the instance's theme ids to data-themes before this
  // script runs, so a saved custom choice is accepted on the first paint.
  const themes = new Set([
    'everforest-dark-hard',
    'everforest-dark-medium',
    'everforest-dark-soft',
    'everforest-light-hard',
    'everforest-light-medium',
    'everforest-light-soft',
    'catppuccin-mocha',
    'catppuccin-latte',
    'nord',
    'solarized-light',
    'rose-pine-moon',
    'rose-pine-dawn',
    'kanagawa-wave',
    'dracula',
    'tokyo-night',
    'ayu-light',
    ...(root.dataset.themes || '').split(',').filter(Boolean),
  ]);
  const scales = new Set(['small', 'medium', 'large']);

  const systemTheme = () => (dark.matches ? 'everforest-dark-medium' : 'everforest-light-medium');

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

  // A valid saved variant is an explicit choice. Anything else (including the
  // old letterpress key) is cleared so the system default can apply.
  let chosen = false;
  const savedTheme = read(themeKey);
  if (themes.has(savedTheme)) {
    chosen = true;
    root.dataset.theme = savedTheme;
  } else {
    if (savedTheme) clear(themeKey);
    root.dataset.theme = systemTheme();
  }

  const savedScale = read(scaleKey);
  if (scales.has(savedScale)) {
    root.dataset.fontScale = savedScale;
  } else {
    if (savedScale) clear(scaleKey);
    root.dataset.fontScale = 'medium';
  }

  const sync = () => {
    const currentTheme = chosen ? root.dataset.theme : 'system';
    document.querySelectorAll('[data-theme-select]').forEach((select) => {
      const system = select.querySelector('option[value="system"]');
      if (system) system.textContent = `System · ${dark.matches ? 'Dark' : 'Light'}`;
      select.value = currentTheme;
    });
    const currentScale = root.dataset.fontScale || 'medium';
    document.querySelectorAll('[data-font-scale-select]').forEach((select) => {
      select.value = currentScale;
    });
  };

  document.addEventListener('change', (event) => {
    const target = event.target instanceof Element ? event.target : null;

    const themeSelect = target && target.closest('[data-theme-select]');
    if (themeSelect) {
      const value = themeSelect.value;
      if (value === 'system') {
        chosen = false;
        clear(themeKey);
        root.dataset.theme = systemTheme();
      } else if (themes.has(value)) {
        chosen = true;
        root.dataset.theme = value;
        save(themeKey, value);
      }
      sync();
      return;
    }

    const scaleSelect = target && target.closest('[data-font-scale-select]');
    if (scaleSelect) {
      const value = scaleSelect.value;
      if (!scales.has(value)) return;
      root.dataset.fontScale = value;
      save(scaleKey, value);
      sync();
    }
  });

  const followSystem = () => {
    if (chosen) return;
    root.dataset.theme = systemTheme();
    sync();
  };
  if (dark.addEventListener) dark.addEventListener('change', followSystem);
  else if (dark.addListener) dark.addListener(followSystem);

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', sync, { once: true });
  } else {
    sync();
  }
})();
