const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { test } = require('node:test');
const vm = require('node:vm');

// Run with node --test cmd/cabinet-desktop/delete-card.test.cjs.
test('card deletion requires confirmation and keeps the preview on failure', async () => {
  const elements = new Map();
  const element = id => {
    if (!elements.has(id)) {
      elements.set(id, {
        value: '', hidden: id === 'card-editor', open: false,
        classList: { remove() {}, toggle() {} },
        replaceChildren() {},
        focus() { this.focused = !this.disabled; },
        showModal() { this.open = true; },
        addEventListener(name, handler) { this[name] = handler; },
      });
    }
    return elements.get(id);
  };
  const calls = [];
  let fail = true;
  const context = vm.createContext({
    document: { getElementById: element, addEventListener() {} },
    window: { addEventListener() {} },
    mountCardVersions: () => ({ load() {}, clear() {} }), mountCardConversations: () => ({ load() {}, clear() {} }), conversationsSupported: async () => false, mountTagSearch: () => ({setCards() {}, match: () => []}),
    mountSimilarCards: () => ({show() {}}),
    async DeleteCard(id) {
      calls.push(id);
      if (fail) throw new Error('companion unavailable');
    },
  });
  const source = readFileSync(`${__dirname}/web/manager.js`, 'utf8');
  vm.runInContext(source.replace(/^import .*;$/gm, '').replace(/void refresh\(\);\s*$/, `
    currentCard = { id: 'card-1', title: 'Test card' };
    cards = [currentCard];
  `), context);

  const button = element('delete-card');
  const dialog = element('delete-dialog');
  const close = async value => {
    dialog.open = false;
    dialog.returnValue = value;
    dialog.close();
    await new Promise(resolve => setImmediate(resolve));
  };

  button.click();
  assert.equal(dialog.open, true);
  assert.equal(element('delete-title').textContent, 'Delete “Test card”?');
  assert.deepEqual(calls, []);
  await close('cancel');
  assert.deepEqual(calls, []);

  button.click();
  await close('delete');
  assert.deepEqual(calls, ['card-1']);
  assert.equal(element('detail').hidden, false);
  assert.match(element('save-notice').textContent, /companion unavailable/);
  assert.equal(button.focused, true);

  fail = false;
  button.click();
  assert.equal(dialog.returnValue, '');
  await close('delete');
  assert.deepEqual(calls, ['card-1', 'card-1']);
  assert.equal(element('detail').hidden, true);
  assert.equal(element('stats').textContent, '0 cards');
});

test('the gallery starts collapsed and its viewer supports zoom and arrow navigation', async () => {
  const node = tag => ({
    tag,
    dataset: {},
    handlers: {},
    attributes: {},
    showModal() { this.open = true; },
    classList: { add() {}, remove() {}, toggle() {} },
    addEventListener(name, handler) { this.handlers[name] = handler; },
    append(...children) { this.children = [...(this.children ?? []), ...children]; },
    replaceChildren(...children) { this.children = children; },
    setAttribute(name, value) { this.attributes[name] = value; },
    querySelectorAll(selector) {
      assert.equal(selector, 'input:checked');
      return (this.children ?? []).map(item => item.children[1].children[0]).filter(input => input.checked);
    },
    scrollIntoView() { this.scrolled = true; },
    focus() { this.focused = true; },
  });
  const elements = new Map();
  const element = id => {
    if (!elements.has(id)) elements.set(id, node());
    return elements.get(id);
  };
  const asset = 'a'.repeat(64);
  const secondAsset = 'b'.repeat(64);
  const card = { id: 'sample', title: 'Sample', document: { tags: ['one'] }, gallery_assets: [asset, 'invalid', secondAsset] };
  const removals = [];
  const context = vm.createContext({
    document: { getElementById: element, createElement: node, addEventListener() {} },
    window: { addEventListener() {} },
    mountCardVersions: () => ({ load() {}, clear() {} }), mountCardConversations: () => ({ load() {}, clear() {} }), conversationsSupported: async () => false, mountTagSearch: () => ({}),
    mountSimilarCards: () => ({show() {}}),
    setTimeout() {},
    estimateCardDataTokens: () => 0,
    GetCard: async () => card,
    RemoveGalleryImages: async (id, assets) => {
      removals.push([id, [...assets]]);
      return [];
    },
  });
  const source = readFileSync(`${__dirname}/web/manager.js`, 'utf8');
  vm.runInContext(source.replace(/^import .*;$/gm, '').replace(/void refresh\(\);\s*$/, ''), context);
  element('card-gallery').open = true;
  await vm.runInContext('openCard({ id: "sample", title: "Sample" })', context);
  for (const id of ['card-info-details', 'private-note-preview', 'card-lorebook']) {
    assert.equal(element(id).open, true);
  }
  const [tags] = element('fields').children;
  assert.equal(tags.tag, 'details');
  assert.equal(tags.open, true);
  assert.equal(tags.children[0].tag, 'summary');
  assert.equal(element('card-gallery').open, false);
  assert.equal(element('show-gallery').hidden, false);
  assert.equal(element('show-gallery').textContent, 'Gallery (2)');
  assert.equal(element('export-png').textContent, 'Export');
  const tile = element('gallery-images').children[0].children[0];
  assert.equal(tile.tag, 'button');
  assert.equal(tile.children[0].src, `/library-assets/${asset}`);
  element('show-gallery').handlers.click();
  assert.equal(element('card-gallery').open, true);
  assert.equal(element('gallery-title').scrolled, true);
  assert.equal(element('gallery-title').focused, true);
  tile.handlers.click();
  assert.equal(element('gallery-viewer').open, true);
  assert.equal(element('gallery-full-image').src, `/library-assets/${asset}`);
  assert.equal(element('gallery-viewer-title').textContent, 'Image 1 of 2 · Sample');
  assert.equal(element('gallery-viewport').dataset.zoom, 'fit');
  assert.equal(element('gallery-prev').attributes['aria-disabled'], 'true');
  element('gallery-prev').handlers.click();
  assert.equal(element('gallery-full-image').src, `/library-assets/${asset}`);
  element('gallery-zoom').handlers.click();
  assert.equal(element('gallery-viewport').dataset.zoom, 'actual');
  assert.equal(element('gallery-zoom').textContent, 'Fit to window');
  element('gallery-next').handlers.click();
  assert.equal(element('gallery-full-image').src, `/library-assets/${secondAsset}`);
  assert.equal(element('gallery-viewer-title').textContent, 'Image 2 of 2 · Sample');
  assert.equal(element('gallery-next').attributes['aria-disabled'], 'true');
  assert.equal(element('gallery-viewport').dataset.zoom, 'fit');
  assert.equal(element('gallery-zoom').textContent, 'Actual size');
  const pressArrow = key => {
    let prevented = false;
    element('gallery-viewer').handlers.keydown({ key, preventDefault() { prevented = true; } });
    assert.equal(prevented, true);
  };
  pressArrow('ArrowRight');
  assert.equal(element('gallery-full-image').src, `/library-assets/${secondAsset}`);
  pressArrow('ArrowLeft');
  assert.equal(element('gallery-full-image').src, `/library-assets/${asset}`);
  pressArrow('ArrowRight');
  assert.equal(element('gallery-full-image').src, `/library-assets/${secondAsset}`);

  const gallery = element('gallery-images');
  const selections = gallery.children.map(item => item.children[1].children[0]);
  const dialog = element('gallery-remove-dialog');
  selections[0].checked = true;
  gallery.handlers.change();
  assert.equal(element('gallery-remove').disabled, false);
  element('gallery-remove').handlers.click();
  assert.equal(dialog.open, true);
  assert.equal(element('gallery-remove-title').textContent, 'Remove 1 image from the gallery?');
  dialog.open = false;
  dialog.returnValue = 'cancel';
  await dialog.handlers.close();
  assert.deepEqual(removals, []);
  selections[1].checked = true;
  element('gallery-remove').handlers.click();
  assert.equal(element('gallery-remove-title').textContent, 'Remove 2 images from the gallery?');
  dialog.open = false;
  dialog.returnValue = 'remove';
  await dialog.handlers.close();
  assert.deepEqual(removals, [['sample', [asset, secondAsset]]]);
  assert.equal(element('card-gallery').hidden, true);
  assert.equal(element('show-gallery').hidden, true);
  assert.equal(element('export-png').textContent, 'Export PNG');
  assert.equal(gallery.children.length, 0);
});
