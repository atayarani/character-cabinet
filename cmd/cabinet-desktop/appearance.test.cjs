const assert = require('node:assert/strict');
const test = require('node:test');
const { setupAppearance } = require('./web/appearance.js');

const fixture = `background = 1A1B26
foreground = #c0caf5
palette = 0x4 = #7aa2f7
selection-background = #33467c
selection-foreground = cell-foreground
config-file = /ignored
`;

function load(preferences = new Map(), storage) {
  const elements = new Map();
  const element = () => ({
    children: [],
    addEventListener(name, handler) { this[name] = handler; },
    append(child) { this.children.push(child); },
    replaceChildren() { this.children = []; },
  });
  const get = id => {
    if (!elements.has(id)) elements.set(id, element());
    return elements.get(id);
  };
  const colors = new Map();
  const root = { dataset: {}, style: { setProperty: colors.set.bind(colors), removeProperty: colors.delete.bind(colors) } };
  const controller = setupAppearance({
    document: { documentElement: root, getElementById: get, createElement: element },
    localStorage: storage ?? {
      getItem: key => preferences.has(key) ? preferences.get(key) : null,
      setItem: preferences.set.bind(preferences),
    },
  });
  return { get, root, colors, controller, preferences };
}

const file = (name, text = fixture) => ({ name, size: text.length, text: async () => text });

test('imports, updates, selects and removes themes across reloads', async () => {
  const first = load();
  const picker = first.get('appearance-file');
  picker.files = [file('dark'), file('Other'), file('invalid', 'background = url(https://example.org)')];
  await picker.change();
  assert.equal(first.root.dataset.theme, 'dark');
  assert.equal(first.root.dataset.ghostty, 'dark');
  assert.equal(first.colors.get('--ghostty-background'), '#1a1b26');
  assert.equal(first.colors.get('--ghostty-warning'), '#fbbf24');
  assert.match(first.get('appearance-status').textContent, /2 themes \(1 skipped\)/);
  assert.equal(first.get('appearance-mode').value, 'ghostty:dark');
  assert.ok(!first.preferences.get('ccm-appearance').includes('/ignored'));

  picker.files = [file('DARK')];
  await picker.change();
  assert.equal(first.controller.state().themes.length, 2);
  picker.files = [file('invalid', 'background = nope')];
  await picker.change();
  assert.match(first.get('appearance-status').textContent, /hexadecimal/);
  assert.equal(first.get('appearance-mode').value, 'ghostty:dark');

  await first.get('appearance-remove').click();
  assert.equal(first.root.dataset.theme, 'system');
  assert.equal(first.root.dataset.ghostty, undefined);
  assert.equal(first.colors.size, 0);
  assert.equal(first.get('appearance-remove').disabled, true);
  const reopened = load(first.preferences);
  assert.equal(reopened.get('appearance-mode').value, 'mode:system');
  assert.deepEqual(reopened.controller.state().themes.map(theme => theme.name), ['Other']);
  reopened.get('appearance-mode').value = 'ghostty:other';
  await reopened.get('appearance-mode').change();
  assert.equal(reopened.root.dataset.theme, 'dark');
});

test('legacy desktop preferences apply synchronously and keep the saved theme', async () => {
  const seed = load();
  seed.get('appearance-file').files = [file('Legacy')];
  await seed.get('appearance-file').change();
  const theme = seed.controller.state().themes[0];
  const preferences = new Map([['ccm-appearance', JSON.stringify({ mode: 'light', theme })]]);
  const reopened = load(preferences);
  assert.equal(reopened.root.dataset.theme, 'light');
  assert.equal(reopened.get('appearance-mode').value, 'mode:light');
  assert.equal(reopened.get('appearance-remove').disabled, true);
  assert.equal(reopened.controller.state().themes[0].name, 'Legacy');
  const active = load(new Map([['ccm-appearance', JSON.stringify({ mode: 'ghostty', theme })]]));
  assert.equal(active.root.dataset.theme, 'dark');
  assert.equal(active.colors.get('--ghostty-background'), '#1a1b26');
  reopened.get('appearance-mode').value = 'ghostty:legacy';
  await reopened.get('appearance-mode').change();
  assert.equal(reopened.colors.get('--ghostty-selection-bg'), '#33467c');
});

test('storage read failures block edits until a successful reload', async () => {
  let fail = true;
  const storage = {
    getItem() { if (fail) throw new Error('storage unavailable'); return null; },
    setItem() { throw new Error('unexpected save'); },
  };
  const app = load(new Map(), storage);
  assert.equal(app.get('appearance-mode').disabled, true);
  assert.equal(app.get('appearance-import').disabled, true);
  assert.match(app.get('appearance-status').textContent, /Could not read saved appearance/);
  fail = false;
  app.controller.reload();
  assert.equal(app.root.dataset.theme, 'system');
  assert.equal(app.get('appearance-mode').disabled, false);
  assert.equal(app.get('appearance-status').textContent, '');
});

test('storage save failures keep the active appearance and report the error', async () => {
  const storage = {
    getItem: () => null,
    setItem() { throw new Error('storage unavailable'); },
  };
  const app = load(new Map(), storage);
  app.get('appearance-file').files = [file('Unsaved')];
  await app.get('appearance-file').change();
  assert.equal(app.root.dataset.theme, 'dark');
  assert.equal(app.get('appearance-mode').value, 'ghostty:unsaved');
  assert.equal(app.get('appearance-import').disabled, false);
  assert.match(app.get('appearance-status').textContent, /could not save your preference/);
});
