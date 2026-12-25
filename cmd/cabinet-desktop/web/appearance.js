const preferenceKey = 'ccm-appearance';
const modes = ['system', 'light', 'dark', 'ghostty'];
const colorKeys = ['background', 'foreground', 'accent', 'accent-text', 'selection-bg', 'selection-fg', 'danger', 'success', 'warning'];
const hex = value => typeof value === 'string' && /^#?[0-9a-f]{6}$/i.test(value) ? '#' + value.replace(/^#/, '').toLowerCase() : null;

function luminance(color) {
  return [0.2126, 0.7152, 0.0722].reduce((sum, weight, i) => {
    const value = Number.parseInt(color.slice(1 + i * 2, 3 + i * 2), 16) / 255;
    return sum + weight * (value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4);
  }, 0);
}

function contrast(first, second) {
  const a = luminance(first) + 0.05;
  const b = luminance(second) + 0.05;
  return Math.max(a, b) / Math.min(a, b);
}

export function parseGhosttyTheme(text) {
  const options = new Map();
  const palette = new Map();
  for (const line of text.split(/\r?\n/)) {
    const match = /^\s*([a-z][a-z-]*)\s*=\s*(.*?)\s*$/i.exec(line);
    if (!match) continue;
    const [, key, value] = match;
    if (key === 'palette') {
      const entry = /^(\d+|0[xob][0-9a-f]+)\s*=\s*(.*)$/i.exec(value);
      const color = hex(entry?.[2]);
      if (color) palette.set(Number(entry[1]), color);
    } else {
      options.set(key, value);
    }
  }
  const background = hex(options.get('background'));
  const foreground = hex(options.get('foreground'));
  if (!background || !foreground) throw new Error('Use a Ghostty theme with hexadecimal background and foreground colors.');
  const dark = luminance(background) < 0.179;
  const readable = (...colors) => colors.find(color => color && contrast(color, background) >= 4.5) ?? (dark ? '#ffffff' : '#000000');
  const accent = readable(hex(options.get('cursor-color')), palette.get(4), palette.get(12), palette.get(6), foreground);
  const selection = (key, fallback) => {
    const value = options.get(key);
    if (value === 'cell-foreground') return foreground;
    if (value === 'cell-background') return background;
    return hex(value) ?? fallback;
  };
  return {
    background,
    foreground,
    accent,
    'accent-text': luminance(accent) < 0.179 ? '#ffffff' : '#000000',
    'selection-bg': selection('selection-background', foreground),
    'selection-fg': selection('selection-foreground', background),
    danger: readable(palette.get(1), palette.get(9), dark ? '#f87171' : '#b91c1c', foreground),
    success: readable(palette.get(2), palette.get(10), dark ? '#4ade80' : '#166534', foreground),
    warning: readable(palette.get(3), palette.get(11), dark ? '#fbbf24' : '#92400e', foreground),
  };
}

function setupAppearance() {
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
    const saved = JSON.parse(localStorage.getItem(preferenceKey));
    if (typeof saved?.theme?.name === 'string' && colorKeys.every(key => hex(saved.theme.colors?.[key]))) theme = saved.theme;
    if (modes.includes(saved?.mode) && (saved.mode !== 'ghostty' || theme)) mode = saved.mode;
  } catch { /* Keep the system theme if the preference is unavailable. */ }

  function apply() {
    const useGhostty = mode === 'ghostty';
    for (const key of colorKeys) {
      if (useGhostty) root.style.setProperty('--ghostty-' + key, hex(theme.colors[key]));
      else root.style.removeProperty('--ghostty-' + key);
    }
    root.toggleAttribute('data-ghostty', useGhostty);
    root.dataset.theme = useGhostty ? (luminance(hex(theme.colors.background)) < 0.179 ? 'dark' : 'light') : mode;
    custom.hidden = custom.disabled = !theme;
    custom.textContent = theme?.name ?? 'Ghostty theme';
    select.value = mode;
  }

  function save() {
    apply();
    status.textContent = '';
    try {
      localStorage.setItem(preferenceKey, JSON.stringify({ mode, theme }));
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

if (typeof document !== 'undefined') setupAppearance();
