'use strict';

(() => {
  const key = 'ytu.theme';
  const root = document.documentElement;
  let mode = 'light';

  function apply(value) {
    mode = value === 'light' || value === 'dark' ? value : 'system';
    if (mode === 'system') delete root.dataset.theme;
    else root.dataset.theme = mode;
  }

  root.dataset.theme = 'light';
  try { apply(localStorage.getItem(key) || 'light'); } catch {}

  document.addEventListener('DOMContentLoaded', () => {
    const preferences = document.querySelectorAll('[data-theme-option]');
    const toggle = document.getElementById('theme-switch');
    const system = matchMedia('(prefers-color-scheme: dark)');
    const phone = matchMedia('(max-width: 899px)');
    const fit = () => {
      document.body.classList.toggle('m', phone.matches);
      document.dispatchEvent(new Event('ytu:layout'));
    };
    phone.addEventListener('change', fit);
    fit();
    const isDark = () => mode === 'dark' || (mode === 'system' && system.matches);

    function render() {
      document.body.classList.toggle('light', !isDark());
      preferences.forEach(button => button.setAttribute('aria-pressed', String(button.dataset.themeOption === mode)));
      toggle.setAttribute('aria-checked', String(isDark()));
    }

    function save(value) {
      apply(value);
      try { localStorage.setItem(key, mode); } catch {}
      render();
    }

    toggle.addEventListener('click', () => {
      if (document.startViewTransition && !matchMedia('(prefers-reduced-motion: reduce)').matches) {
        const point = toggle.getBoundingClientRect();
        root.style.setProperty('--theme-x', point.x + point.width / 2 + 'px');
        root.style.setProperty('--theme-y', point.y + point.height / 2 + 'px');
        document.startViewTransition(() => save(isDark() ? 'light' : 'dark'));
      } else save(isDark() ? 'light' : 'dark');
    });
    preferences.forEach(button => button.addEventListener('click', () => save(button.dataset.themeOption)));
    system.addEventListener('change', render);
    window.addEventListener('storage', event => {
      if (event.key !== key && event.key !== null) return;
      apply(event.newValue);
      render();
    });
    render();
  });
})();
