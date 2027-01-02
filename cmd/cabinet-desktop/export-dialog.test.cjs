const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { test } = require('node:test');
const vm = require('node:vm');

test('export chooses a format for galleries and exports PNG directly otherwise', async () => {
  const elements = new Map();
  const element = id => {
    if (!elements.has(id)) elements.set(id, {
      hidden: id === 'card-editor', disabled: false, open: false,
      classList: { toggle() {}, remove() {} },
      addEventListener(name, handler) { this[name] = handler; },
      focus() { this.focused = true; },
      showModal() { this.open = true; },
    });
    return elements.get(id);
  };
  const calls = [];
  let keydown;
  let result = true;
  let pending;
  const context = vm.createContext({
    document: { getElementById: element, addEventListener(name, handler) { if (name === 'keydown') keydown = handler; } },
    window: { addEventListener() {} },
    mountCardVersions: () => ({ load() {}, clear() {} }), mountCardConversations: () => ({ load() {}, clear() {} }), conversationsSupported: async () => false, mountTagSearch: () => ({}), mountSimilarCards: () => ({}),
    ExportPNG: async id => { calls.push(['png', id]); return result; },
    ExportCharX: async id => { calls.push(['charx', id]); return pending ? pending : result; },
  });
  const source = readFileSync(`${__dirname}/web/manager.js`, 'utf8');
  vm.runInContext(source.replace(/^import .*;$/gm, '').replace(/void refresh\(\);\s*$/, ''), context);
  const setCard = card => { context.card = card; vm.runInContext('currentCard = card', context); };
  const click = () => element('export-png').click();
  const close = async value => {
    const dialog = element('export-dialog');
    dialog.open = false;
    dialog.returnValue = value;
    dialog.close();
    await new Promise(resolve => setImmediate(resolve));
  };

  setCard({ id: 'empty', gallery_assets: [], lorebook: {} });
  click();
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(calls, [['png', 'empty']]);
  assert.equal(element('export-dialog').open, false);
  assert.equal(element('save-notice').textContent, 'PNG exported.');

  setCard({ id: 'single', gallery_assets: ['one'], lorebook: {} });
  click();
  assert.equal(element('export-dialog').open, true);
  assert.match(element('export-description').textContent, /1 additional gallery image\./);
  assert.match(element('export-gallery-omitted').textContent, /1 gallery image$/);
  assert.equal(element('export-charx-lorebook').hidden, false);
  assert.equal(element('export-charx').checked, true);
  let prevented = false;
  keydown({ key: 'Escape', preventDefault() { prevented = true; } });
  assert.equal(prevented, false);
  assert.equal(element('detail').hidden, false);
  await close('');
  assert.equal(calls.length, 1);
  assert.equal(element('export-png').focused, true);

  setCard({ id: 'multiple', gallery_assets: ['one', 'two'] });
  click();
  assert.match(element('export-gallery-included').textContent, /2 gallery images$/);
  assert.equal(element('export-png-lorebook').hidden, true);
  element('export-charx').checked = false;
  result = false;
  await close('export');
  assert.deepEqual(calls.at(-1), ['png', 'multiple']);
  assert.equal(element('save-notice').textContent, 'Export cancelled.');
  click();
  assert.equal(element('export-charx').checked, true);
  result = true;
  await close('export');
  assert.deepEqual(calls.at(-1), ['charx', 'multiple']);
  assert.equal(element('save-notice').textContent, 'CharX exported.');

  let reject;
  pending = new Promise((resolve, rejectPromise) => { reject = rejectPromise; });
  click();
  const closing = close('export');
  assert.equal(element('gallery-tools').disabled, true);
  assert.equal(element('export-png').disabled, true);
  assert.equal(element('save-notice').textContent, 'Exporting CharX…');
  reject(new Error('missing image'));
  await closing;
  assert.match(element('save-notice').textContent, /missing image/);
  assert.equal(element('gallery-tools').disabled, false);
  assert.equal(element('export-png').disabled, false);
});

test('gallery removal keeps controls disabled if export is active when it finishes', async () => {
  const elements = new Map();
  const element = id => {
    if (!elements.has(id)) elements.set(id, {
      disabled: false, hidden: id === 'card-editor', open: false,
      classList: { add() {}, toggle() {}, remove() {} },
      addEventListener(name, handler) { this[name] = handler; },
      querySelectorAll() { return [{ value: 'image' }]; },
      focus() {},
    });
    return elements.get(id);
  };
  let reject;
  const pending = new Promise((resolve, rejectPromise) => { reject = rejectPromise; });
  const context = vm.createContext({
    document: { getElementById: element, addEventListener() {} },
    window: { addEventListener() {} },
    mountCardVersions: () => ({ load() {}, clear() {} }), mountCardConversations: () => ({ load() {}, clear() {} }), conversationsSupported: async () => false, mountTagSearch: () => ({}), mountSimilarCards: () => ({}),
    RemoveGalleryImages: () => pending,
  });
  const source = readFileSync(`${__dirname}/web/manager.js`, 'utf8');
  vm.runInContext(source.replace(/^import .*;$/gm, '').replace(/void refresh\(\);\s*$/, `
    currentCard = { id: 'card', gallery_assets: ['image'] };
  `), context);
  const dialog = element('gallery-remove-dialog');
  dialog.returnValue = 'remove';
  const removal = dialog.close();
  assert.equal(element('gallery-tools').disabled, true);
  vm.runInContext('exporting = true', context);
  reject(new Error('removal failed'));
  await removal;
  assert.equal(element('gallery-tools').disabled, true);
  assert.equal(element('export-png').disabled, true);
  assert.match(element('gallery-status').textContent, /removal failed/);
});
