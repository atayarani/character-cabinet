/* Desktop Kit · web/appearance/ghostty.mjs
MIT License

Copyright (c) 2026 Ali Tayarani

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
*/

function hex(value) {
  return typeof value === 'string' && /^#?[0-9a-f]{6}$/i.test(value)
    ? '#' + value.slice(-6).toLowerCase() : null;
}

function luminance(color) {
  return [0.2126, 0.7152, 0.0722].reduce((sum, weight, i) => {
    const value = Number.parseInt(color.slice(1 + i * 2, 3 + i * 2), 16) / 255;
    return sum + weight * (value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4);
  }, 0);
}

export function colorScheme(background) {
  return luminance(background) < 0.179 ? 'dark' : 'light';
}

function readable(background, ...candidates) {
  const bg = luminance(background) + 0.05;
  for (const color of candidates) {
    if (!color) continue;
    const fg = luminance(color) + 0.05;
    if (Math.max(bg, fg) / Math.min(bg, fg) >= 4.5) return color;
  }
  return colorScheme(background) === 'dark' ? '#ffffff' : '#000000';
}

// Only read color settings. Never resolve config-file or other includes.
export function parseGhosttyTheme(text, defaults) {
  const options = new Map();
  const palette = new Map();
  for (const line of text.split(/\r?\n/)) {
    const setting = /^([a-z-]+)\s*=\s*(.*)$/.exec(line.trim());
    if (!setting) continue;
    const [, key, value] = setting;
    if (key === 'palette') {
      const entry = /^(\d+|0x[\da-f]+|0o[0-7]+|0b[01]+)\s*=\s*(.*)$/i.exec(value);
      const color = hex(entry?.[2]);
      if (color) palette.set(Number(entry[1]), color);
    } else {
      options.set(key, value);
    }
  }

  const background = hex(options.get('background'));
  const original = hex(options.get('foreground'));
  if (!background || !original) throw new Error('Invalid Ghostty theme colors. Use hexadecimal background and foreground colors.');
  const foreground = readable(background, original);
  const accent = readable(background, hex(options.get('cursor-color')), palette.get(4), palette.get(12), palette.get(6), foreground);
  const fallback = defaults?.[colorScheme(background)];
  function selection(key) {
    const value = options.get(key);
    if (value === 'cell-foreground') return original;
    if (value === 'cell-background') return background;
    return hex(value);
  }
  const selectionBG = selection('selection-background') ?? foreground;
  return {
    background, foreground, accent,
    'accent-text': readable(accent),
    'selection-bg': selectionBG,
    'selection-fg': readable(selectionBG, selection('selection-foreground'), background),
    danger: readable(background, palette.get(1), palette.get(9), hex(fallback?.danger), foreground),
    success: readable(background, palette.get(2), palette.get(10), hex(fallback?.success), foreground),
    warning: readable(background, palette.get(3), palette.get(11), hex(fallback?.warning), foreground),
  };
}

// Each app supplies its existing role list. Older saved themes can predate contrast checks.
export function restoreGhosttyColors(saved, roles) {
  const colors = {};
  for (const role of roles) {
    const color = hex(saved?.[role]);
    if (!color) return null;
    colors[role] = color;
  }
  const bg = colors.background;
  colors.foreground = readable(bg, colors.foreground);
  for (const role of ['accent', 'danger', 'success', 'warning']) {
    if (colors[role]) colors[role] = readable(bg, colors[role], colors.foreground);
  }
  if (colors['accent-text'] && colors.accent) colors['accent-text'] = readable(colors.accent, colors['accent-text']);
  if (colors['selection-fg'] && colors['selection-bg']) colors['selection-fg'] = readable(colors['selection-bg'], colors['selection-fg'], bg);
  return colors;
}

export function themeKey(name) {
  return String(name ?? '').normalize('NFKC').trim().toLowerCase();
}

export function restoreAppearanceState(raw, { roles, maxThemes = 64 }) {
  const themes = [];
  function add(entry) {
    if (typeof entry?.name !== 'string') return;
    const name = entry.name.trim().slice(0, 120);
    const key = themeKey(name);
    const colors = restoreGhosttyColors(entry.colors, roles);
    if (!key || !colors) return;
    const index = themes.findIndex(theme => themeKey(theme.name) === key);
    if (index !== -1) themes[index] = { name, colors };
    else if (themes.length < maxThemes) themes.push({ name, colors });
  }
  let mode = ['system', 'light', 'dark', 'ghostty'].includes(raw?.mode) ? raw.mode : 'system';
  let active = null;
  if (Array.isArray(raw?.themes)) {
    raw.themes.forEach(add);
    const activeName = raw.active;
    const key = typeof activeName === 'string' ? themeKey(activeName) : '';
    active = themes.some(theme => themeKey(theme.name) === key) ? key : null;
    if (mode === 'ghostty' && !active) mode = 'system';
  } else if (raw?.mode !== undefined || raw?.theme !== undefined) {
    add(raw.theme);
    active = themes.length ? themeKey(themes[0].name) : null;
  } else if (typeof raw?.name === 'string' && raw?.colors) {
    add(raw);
    if (themes.length) mode = 'ghostty';
    active = themes.length ? themeKey(themes[0].name) : null;
  }
  if (!active) active = themes.length ? themeKey(themes[0].name) : null;
  if (mode === 'ghostty' && !active) mode = 'system';
  return { mode, active, themes };
}

const defaultLabels = {
  system: 'System', light: 'Light', dark: 'Dark', group: 'Ghostty themes', remove: 'Remove theme',
  importedOne: name => `Imported theme: ${name}`,
  importedMany: count => `Imported ${count} themes.`,
  skipped: (imported, skipped) => `Imported ${imported} themes (${skipped} skipped).`,
  removed: name => `Removed theme: ${name}`,
  tooLarge: 'Choose Ghostty theme files of 128 KiB or less.',
  tooMany: max => `You can save up to ${max} Ghostty themes.`,
  invalid: 'Invalid Ghostty theme colors. Use hexadecimal background and foreground colors.',
  readError: 'Could not read the theme file.',
  storageReadError: 'Could not read saved appearance. Reload to try again.',
  saveError: 'The theme is active, but the app could not save your preference.',
};

// storage.get() returns a state or a Promise; storage.set(state) persists it.
export function mountAppearance({ doc = document, select, fileInput, importButton, removeButton, status,
  storage, roles, defaults, labels = {}, maxThemes = 64, maxBytes = 128 * 1024 }) {
  const root = doc.documentElement;
  const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });
  const locks = doc.defaultView?.navigator?.locks;
  let current = { mode: 'system', active: null, themes: [] };
  let baseline = structuredClone(current);
  let unsaved = false;
  let operation = null;
  let finishOperation;
  let pendingReloads = 0;
  let reloadVersion = 0;
  let readFailed = false;
  let restoreSelectFocus = null;
  function busy() { return readFailed || operation !== null || pendingReloads > 0; }
  function startOperation() {
    operation = new Promise(resolve => { finishOperation = resolve; });
    controls();
  }
  function endOperation(reload = true) {
    const finish = finishOperation;
    operation = null;
    finish(reload);
    controls();
  }
  function label(key, ...args) {
    const value = typeof labels === 'function' ? labels(key, ...args) : labels[key];
    const entry = value ?? defaultLabels[key];
    return typeof entry === 'function' ? entry(...args) : entry;
  }
  function selected() { return current.themes.find(theme => themeKey(theme.name) === current.active); }
  function controls() {
    const disabled = busy();
    if (disabled && !select.disabled && doc.activeElement === select) {
      let moved = false;
      const cancel = () => { moved = true; };
      doc.addEventListener('focusin', cancel, true);
      doc.addEventListener('pointerdown', cancel, true);
      doc.addEventListener('keydown', cancel, true);
      doc.defaultView?.addEventListener('blur', cancel);
      restoreSelectFocus = () => {
        doc.removeEventListener('focusin', cancel, true);
        doc.removeEventListener('pointerdown', cancel, true);
        doc.removeEventListener('keydown', cancel, true);
        doc.defaultView?.removeEventListener('blur', cancel);
        if (!moved && (doc.activeElement === doc.body || doc.activeElement === root) &&
            (!doc.hasFocus || doc.hasFocus())) select.focus();
      };
    }
    select.disabled = disabled;
    importButton.disabled = disabled;
    removeButton.disabled = disabled || current.mode !== 'ghostty' || !selected();
    if (!disabled && restoreSelectFocus) {
      const restore = restoreSelectFocus;
      restoreSelectFocus = null;
      restore();
    }
  }
  function render() {
    const theme = current.mode === 'ghostty' && selected();
    const scheme = theme ? colorScheme(theme.colors.background) : current.mode;
    root.dataset.theme = scheme;
    if (theme) root.dataset.ghostty = scheme;
    else delete root.dataset.ghostty;
    for (const role of roles) {
      if (theme) root.style.setProperty(`--ghostty-${role}`, theme.colors[role]);
      else root.style.removeProperty(`--ghostty-${role}`);
    }
    select.replaceChildren();
    for (const mode of ['system', 'light', 'dark']) {
      const option = doc.createElement('option');
      option.value = `mode:${mode}`;
      option.textContent = label(mode);
      select.append(option);
    }
    if (current.themes.length) {
      const group = doc.createElement('optgroup');
      group.label = label('group');
      for (const item of [...current.themes].sort((a, b) => collator.compare(a.name, b.name))) {
        const option = doc.createElement('option');
        option.value = `ghostty:${themeKey(item.name)}`;
        option.textContent = item.name;
        group.append(option);
      }
      select.append(group);
    }
    select.value = theme ? `ghostty:${current.active}` : `mode:${current.mode}`;
    removeButton.textContent = label('remove');
    controls();
  }
  function show(key, ...args) { if (status) status.textContent = label(key, ...args); }
  async function save() {
    if (current.themes.length > maxThemes) {
      unsaved = true;
      show('tooMany', maxThemes);
      return false;
    }
    try {
      await storage.set(current);
      baseline = structuredClone(current);
      if (unsaved && status && (status.textContent === label('saveError') || status.textContent === label('tooMany', maxThemes))) {
        status.textContent = '';
      }
      unsaved = false;
      return true;
    } catch {
      unsaved = true;
      show('saveError');
      return false;
    }
  }
  function accept(raw) {
    const latest = restoreAppearanceState(raw, { roles, maxThemes });
    if (unsaved) {
      const before = new Map(baseline.themes.map(theme => [themeKey(theme.name), theme]));
      const pending = new Map(current.themes.map(theme => [themeKey(theme.name), theme]));
      const themes = latest.themes.filter(theme => !before.has(themeKey(theme.name)) || pending.has(themeKey(theme.name)));
      for (const [key, theme] of pending) {
        const previous = before.get(key);
        if (previous && previous.name === theme.name && roles.every(role => previous.colors[role] === theme.colors[role])) continue;
        const index = themes.findIndex(item => themeKey(item.name) === key);
        if (index < 0) themes.push(theme);
        else themes[index] = theme;
      }
      current = restoreAppearanceState({ mode: current.mode, active: current.active, themes }, { roles, maxThemes: Infinity });
    } else {
      current = latest;
    }
    baseline = structuredClone(latest);
    if (readFailed && status) status.textContent = '';
    readFailed = false;
    render();
  }
  function failRead() {
    readFailed = true;
    show('storageReadError');
    controls();
  }
  function reload() {
    const version = ++reloadVersion;
    function read() {
      if (version !== reloadVersion) return;
      function acceptRead(raw) {
        if (version !== reloadVersion) return;
        try { accept(raw); } catch { failRead(); }
      }
      let value;
      try { value = storage.get(); } catch { if (version === reloadVersion) failRead(); return; }
      if (!value || typeof value.then !== 'function') {
        acceptRead(value);
        return;
      }
      return Promise.resolve(value).then(
        acceptRead,
        () => { if (version === reloadVersion) failRead(); },
      );
    }
    if (!operation) {
      const result = read();
      if (!result) return;
      pendingReloads++;
      controls();
      return result.finally(() => { pendingReloads--; controls(); });
    }
    pendingReloads++;
    controls();
    return operation.then(allowed => { if (allowed) return read(); })
      .finally(() => { pendingReloads--; controls(); });
  }
  async function change(action) {
    startOperation();
    let saved = false;
    try {
      if (locks) {
        saved = await locks.request('desktop-kit:appearance', async () => {
          let raw;
          try { raw = await storage.get(); } catch { failRead(); return false; }
          accept(raw);
          return action();
        });
      } else {
        saved = await action();
      }
    } catch {
      failRead();
    } finally {
      endOperation(saved);
    }
  }
  select.addEventListener('change', async () => {
    if (busy()) return;
    const value = select.value;
    if (!(value.startsWith('mode:') && ['system', 'light', 'dark'].includes(value.slice(5))) &&
        !(value.startsWith('ghostty:') && current.themes.some(theme => themeKey(theme.name) === value.slice(8)))) {
      render(); return;
    }
    await change(() => {
      if (value.startsWith('mode:')) current.mode = value.slice(5);
      else if (current.themes.some(theme => themeKey(theme.name) === value.slice(8))) {
        current.mode = 'ghostty';
        current.active = value.slice(8);
      } else { render(); return true; }
      render();
      return save();
    });
  });
  importButton.addEventListener('click', () => { if (!busy()) fileInput.click(); });
  fileInput.addEventListener('change', async () => {
    if (busy()) return;
    const files = Array.from(fileInput.files || []);
    fileInput.value = '';
    if (!files.length) return;
    await change(async () => {
      let imported = 0, skipped = 0, first = null, failure = 'invalid';
      for (const file of files) {
        const name = file.name.trim().slice(0, 120);
        const key = themeKey(name);
        if (!key) { skipped++; failure = 'invalid'; continue; }
        if (file.size > maxBytes) { skipped++; failure = 'tooLarge'; continue; }
        const index = current.themes.findIndex(theme => themeKey(theme.name) === key);
        if (index < 0 && current.themes.length >= maxThemes) { skipped++; failure = 'tooMany'; continue; }
        let text;
        try { text = await file.text(); } catch { skipped++; failure = 'readError'; continue; }
        let colors;
        try { colors = parseGhosttyTheme(text, defaults); } catch { skipped++; failure = 'invalid'; continue; }
        colors = Object.fromEntries(roles.map(role => [role, colors[role]]));
        if (index < 0) current.themes.push({ name, colors });
        else current.themes[index] = { name, colors };
        if (first === null) first = key;
        imported++;
      }
      if (!imported) { show(failure, maxThemes); return true; }
      current.mode = 'ghostty'; current.active = first;
      render();
      const saved = await save();
      if (saved) {
        if (skipped) show('skipped', imported, skipped);
        else if (imported === 1) show('importedOne', selected().name);
        else show('importedMany', imported);
      }
      return saved;
    });
  });
  removeButton.addEventListener('click', async () => {
    if (busy() || current.mode !== 'ghostty' || !selected()) return;
    const key = current.active;
    await change(async () => {
      const theme = current.themes.find(item => themeKey(item.name) === key);
      if (!theme) { render(); return true; }
      current.themes = current.themes.filter(item => themeKey(item.name) !== key);
      current.mode = 'system';
      current.active = current.themes.length ? themeKey(current.themes[0].name) : null;
      render();
      const saved = await save();
      if (saved) show('removed', theme.name);
      return saved;
    });
  });
  reload();
  return { reload, relabel: render, state: () => structuredClone(current) };
}
