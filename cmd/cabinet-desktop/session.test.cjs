const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { test } = require('node:test');
const vm = require('node:vm');

// Run with node --test cmd/cabinet-desktop/session.test.cjs.
test('the setup screen follows the session phase and marks read-only mode', async () => {
  const nodes = new Map();
  const node = id => {
    if (!nodes.has(id)) {
      nodes.set(id, {
        hidden: true, textContent: '', classes: new Set(), handlers: {},
        classList: { toggle: (name, on) => nodes.get(id).classes[on ? 'add' : 'delete'](name) },
        addEventListener(name, handler) { this.handlers[name] = handler; },
        open: false,
        showModal() { this.open = true; },
        close() { this.open = false; },
      });
    }
    return nodes.get(id);
  };
  const base = { message: '', readOnly: false, reason: '', canAllowEditing: false, libraryID: '', expectedID: '', location: '', companion: '' };
  let next = { ...base, phase: 'start', message: 'No companion is running.' };
  const calls = [];
  let imports = 0;
  let reloads = 0;
  const context = vm.createContext({
    document: {
      body: node('body'), getElementById: node, querySelector: node,
      querySelectorAll: () => [], dispatchEvent() {},
    },
    Event: class {},
    location: { reload() { reloads++; } },
    UpgradeLibrary: async () => '/backups/before-upgrade',
    loadManager: async () => { imports++; },
    Connect: async () => next,
    StartCompanion: async () => { calls.push('start'); return next; },
    SetReadOnly: async value => { calls.push(`readOnly ${value}`); return next; },
    Backup: async () => '/backups/one',
  });
  const source = readFileSync(`${__dirname}/web/session.js`, 'utf8')
    .replace(/^import .*;$/gm, '').replace("import('./manager.js')", 'loadManager()');
  vm.runInContext(source, context);
  const settle = () => new Promise(resolve => setImmediate(resolve));
  await settle();
  assert.equal(node('setup').hidden, false);
  assert.equal(node('setup-start').hidden, false);
  assert.equal(node('setup-start-read-only').hidden, false);
  assert.equal(node('setup-upgrade').hidden, true);
  assert.equal(node('mode-badge').hidden, true);
  assert.equal(imports, 0);

  next = { ...base, phase: 'ready', readOnly: true, reason: 'You chose read-only.', canAllowEditing: true };
  node('setup-start-read-only').handlers.click();
  await settle();
  assert.deepEqual(calls, ['readOnly true', 'start']);
  assert.equal(imports, 1);
  assert.equal(node('setup').hidden, true);
  assert.equal(node('library').hidden, false);
  assert.equal(node('body').classes.has('read-only'), true);
  assert.equal(node('.rating-actions').inert, true);
  assert.equal(node('mode-badge').textContent, 'Read-only · You chose read-only.');
  assert.equal(node('library-toggle').textContent, 'Allow editing');

  next = { ...base, phase: 'ready' };
  node('library-toggle').handlers.click();
  await settle();
  assert.equal(calls.at(-1), 'readOnly false');
  assert.equal(node('mode-badge').textContent, 'Read-write');
  assert.equal(node('body').classes.has('read-only'), false);
  assert.equal(imports, 1);

  node('library-backup').handlers.click();
  await settle();
  assert.equal(node('library-status-line').textContent, 'Backup verified: /backups/one');
  node('mode-badge').handlers.click();
  assert.equal(node('library-status-line').textContent, 'Backup verified: /backups/one');

  // A failed reconnect hides the library views and the dialog, then reloads them.
  next = { ...base, phase: 'recovery', message: 'The bundled companion did not start.' };
  node('library-toggle').handlers.click();
  await settle();
  assert.equal(node('body').classes.has('disconnected'), true);
  assert.equal(node('library-dialog').open, false);
  assert.equal(node('setup').hidden, false);
  assert.equal(reloads, 0);
  next = { ...base, phase: 'ready' };
  node('setup-retry').handlers.click();
  await settle();
  assert.equal(node('body').classes.has('disconnected'), false);
  assert.equal(reloads, 1);

  // The upgrade backup path is on screen afterwards.
  node('setup-upgrade').handlers.click();
  await settle();
  assert.equal(node('library-dialog').open, true);
  assert.equal(node('library-status-line').textContent, 'Library upgraded. Backup: /backups/before-upgrade');
});

test('the setup style rules are not disabled by a stray line', () => {
  const css = readFileSync(`${__dirname}/web/manager.css`, 'utf8');
  assert.doesNotMatch(css, /^EOF$/m);
  assert.match(css, /^\.setup \{/m);
  assert.match(css, /body\.disconnected main:not\(#setup\)/);
});
