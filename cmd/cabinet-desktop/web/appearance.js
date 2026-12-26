// Desktop Kit d74cd553a5f8b7452e52110d5d96bfc060a5975e · web/appearance/ghostty.mjs
import { colorScheme, parseGhosttyTheme as parse, restoreGhosttyColors } from './ghostty.mjs';

const preferenceKey = 'ccm-appearance';
const modes = ['system', 'light', 'dark', 'ghostty'];
const colorKeys = ['background', 'foreground', 'accent', 'accent-text', 'selection-bg', 'selection-fg', 'danger', 'success', 'warning'];

export function parseGhosttyTheme(text) {
  return parse(text, {
    dark: { danger: '#f87171', success: '#4ade80', warning: '#fbbf24' },
    light: { danger: '#b91c1c', success: '#166534', warning: '#92400e' },
  });
}

export function setupAppearance(window) {
  const { document } = window;
  const get = id => document.getElementById(id);
  const root = document.documentElement;
  const dialog = get('appearance-dialog');
  const select = get('appearance-mode');
  const custom = get('appearance-ghostty');
  const picker = get('appearance-file');
  const importButton = get('appearance-import');
  const status = get('appearance-status');
  let mode = 'system';
  let theme;
  try {
    const saved = JSON.parse(window.localStorage.getItem(preferenceKey));
    const colors = restoreGhosttyColors(saved?.theme?.colors, colorKeys);
    if (colors && typeof saved.theme.name === 'string') theme = { name: saved.theme.name, colors };
    if (modes.includes(saved?.mode) && (saved.mode !== 'ghostty' || theme)) mode = saved.mode;
  } catch { /* Keep the system theme if the preference is unavailable. */ }

  function apply() {
    const useGhostty = mode === 'ghostty';
    for (const key of colorKeys) {
      if (useGhostty) root.style.setProperty('--ghostty-' + key, theme.colors[key]);
      else root.style.removeProperty('--ghostty-' + key);
    }
    root.toggleAttribute('data-ghostty', useGhostty);
    root.dataset.theme = useGhostty ? colorScheme(theme.colors.background) : mode;
    custom.hidden = custom.disabled = !theme;
    custom.textContent = theme?.name ?? 'Ghostty theme';
    select.value = mode;
  }

  function save() {
    apply();
    status.textContent = '';
    try {
      window.localStorage.setItem(preferenceKey, JSON.stringify({ mode, theme }));
    } catch {
      status.textContent = 'The theme is active, but the app could not save your preference.';
    }
  }

  get('appearance').addEventListener('click', () => dialog.showModal());
  select.addEventListener('change', () => {
    mode = select.value;
    save();
  });
  importButton.addEventListener('click', () => picker.click());
  picker.addEventListener('change', async () => {
    const file = picker.files[0];
    picker.value = '';
    if (!file) return;
    importButton.disabled = true;
    select.disabled = true;
    try {
      if (file.size > 128 * 1024) throw new Error('Choose a Ghostty theme file under 128 KiB.');
      theme = { name: file.name.slice(0, 120), colors: parseGhosttyTheme(await file.text()) };
      mode = 'ghostty';
      save();
    } catch (error) {
      status.textContent = error.message || 'Could not read the theme file.';
    } finally {
      importButton.disabled = false;
      select.disabled = false;
    }
  });
  apply();
}

if (typeof window !== 'undefined') setupAppearance(window);
