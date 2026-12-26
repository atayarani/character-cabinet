const assert = require('node:assert/strict');
const test = require('node:test');
const { setupAppearance } = require('./web/appearance.js');

const fixture = `# Ghostty theme
background = 1A1B26
foreground = #c0caf5
palette = 0x4 = #7aa2f7
cursor-color = #222222
selection-background = #33467c
selection-foreground = cell-foreground
config-file = /ignored
`;

test('a Ghostty palette applies, persists, and survives an invalid import', async () => {
  const preferences = new Map();
  const load = () => {
    const elements = new Map();
    const get = id => {
      if (!elements.has(id)) elements.set(id, { addEventListener(name, handler) { this[name] = handler; } });
      return elements.get(id);
    };
    const colors = new Map();
    const root = {
      dataset: {},
      style: { setProperty: colors.set.bind(colors), removeProperty: colors.delete.bind(colors) },
      toggleAttribute(key, value) { this[key] = value; },
    };
    setupAppearance({
      document: { documentElement: root, getElementById: get },
      localStorage: { getItem: preferences.get.bind(preferences), setItem: preferences.set.bind(preferences) },
    });
    return { get, root, colors };
  };

  const first = load();
  assert.equal(first.root.dataset.theme, 'system');
  const picker = first.get('appearance-file');
  picker.files = [{ name: 'Theme Without Extension', size: fixture.length, text: async () => fixture }];
  await picker.change();
  assert.equal(first.root.dataset.theme, 'dark');
  assert.equal(first.colors.get('--ghostty-background'), '#1a1b26');
  assert.equal(first.colors.get('--ghostty-accent'), '#7aa2f7');
  assert.equal(first.colors.get('--ghostty-warning'), '#fbbf24');
  assert.equal(first.colors.get('--ghostty-selection-fg'), '#c0caf5');
  assert.ok(![...preferences.values()][0].includes('/ignored'));

  picker.files = [{ name: 'Invalid', size: 36, text: async () => 'background = url(https://example.org)' }];
  await picker.change();
  assert.match(first.get('appearance-status').textContent, /hexadecimal/);
  assert.equal(first.colors.get('--ghostty-background'), '#1a1b26');

  const saved = JSON.parse(preferences.get('ccm-appearance'));
  saved.theme.colors.foreground = '#222222';
  preferences.set('ccm-appearance', JSON.stringify(saved));
  const reopened = load();
  assert.equal(reopened.colors.get('--ghostty-foreground'), '#ffffff');
  assert.equal(reopened.get('appearance-mode').value, 'ghostty');
  assert.equal(reopened.get('appearance-ghostty').textContent, 'Theme Without Extension');
  assert.equal(reopened.colors.get('--ghostty-selection-bg'), '#33467c');
  reopened.get('appearance-mode').value = 'light';
  reopened.get('appearance-mode').change();
  assert.equal(reopened.root.dataset.theme, 'light');
  assert.equal(reopened.colors.size, 0);
  assert.equal(load().get('appearance-mode').value, 'light');
});
