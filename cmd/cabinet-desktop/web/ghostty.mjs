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
  colors['accent-text'] = readable(colors.accent, colors['accent-text']);
  colors['selection-fg'] = readable(colors['selection-bg'], colors['selection-fg'], bg);
  return colors;
}
