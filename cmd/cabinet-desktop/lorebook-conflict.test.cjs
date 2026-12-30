const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { test } = require('node:test');
const vm = require('node:vm');

// Run with node --test cmd/cabinet-desktop/lorebook-conflict.test.cjs.
function workspace(bindings) {
  const node = () => {
    const self = {
      value: '', textContent: '', hidden: false, disabled: false, open: false, children: [], handlers: {},
      classList: { add() {}, remove() {}, toggle() {}, contains: () => false },
      addEventListener(name, handler) { this.handlers[name] = handler; },
      append(...children) { this.children.push(...children); },
      replaceChildren(...children) { this.children = children; },
      setAttribute() {}, focus() {},
      showModal() { this.open = true; },
      close() { this.open = false; },
      querySelector: () => self.summary ??= node(),
    };
    return self;
  };
  const elements = new Map();
  const element = id => {
    if (!elements.has(id)) elements.set(id, node());
    return elements.get(id);
  };
  element('book-workspace').hidden = true;
  const context = vm.createContext({
    document: { getElementById: element, createElement: node, addEventListener() {}, body: node() },
    Option: class { constructor(label, value) { Object.assign(this, { label, value }); } },
    ...bindings,
  });
  const source = readFileSync(`${__dirname}/web/lorebooks.js`, 'utf8');
  vm.runInContext(source.replace(/^import .*;$/gm, '').replace(/^export /gm, ''), context);
  return { context, element };
}
const settle = () => new Promise(resolve => setImmediate(resolve));

test('a rejected draft keeps its base, reloads the shelf, and reopens the newer revision', async () => {
  let latest = 1;
  const bases = [];
  const reads = [];
  const draft = () => ({ id: 'b', title: 'Book', revision: latest, text: '{"name":"Book","entries":[]}' });
  const { context, element } = workspace({
    ListLorebooks: async () => [{ id: 'b', title: 'Book', revision: latest }],
    ReadLorebookDraft: async () => { reads.push(latest); return draft(); },
    ApplyLorebookEdits: async text => text,
    SaveLorebookDraft: async (id, text, base) => {
      bases.push(base);
      throw new Error('the lorebook changed');
    },
  });
  vm.runInContext('openLorebooks({ id: "b" })', context);
  await settle();
  latest = 2; // Another client saves a revision.
  element('book-name').value = 'My edit';
  element('book-save').handlers.click();
  await settle();
  assert.match(element('book-status').textContent, /lorebook changed/);
  assert.equal(element('book-list').children[0].children[0].textContent, 'Revision 2');
  // A second save still expects the old revision.
  element('book-save').handlers.click();
  await settle();
  assert.deepEqual(bases, [1, 1]);

  element('book-list').children[0].handlers.click();
  await settle();
  const discard = element('discard-dialog');
  discard.returnValue = 'discard';
  discard.handlers.close();
  await settle();
  assert.deepEqual(reads, [1, 2]);
  assert.equal(element('book-version').textContent, 'Latest · Revision 2');
});

test('a link change sends the link on screen and refreshes it after a conflict', async () => {
  const stale = { id: 'card', lorebook: { id: 'old', revision: 1, pinned_revision: 1 } };
  const fresh = { id: 'card', lorebook: { id: 'other', revision: 3, pinned_revision: null } };
  const patches = [];
  const saved = [];
  const { context, element } = workspace({
    ListLorebooks: async () => [{ id: 'old', title: 'Old', revision: 1 }],
    PatchCard: async (id, patch) => {
      patches.push(JSON.parse(JSON.stringify(patch.if_lorebook)));
      throw new Error('the lorebook link changed');
    },
    GetCard: async () => fresh,
    stale,
    onSaved: card => saved.push(card),
  });
  vm.runInContext('openLorebookLink(stale, onSaved)', context);
  await settle();
  element('book-link-detach').handlers.click();
  await settle();
  assert.deepEqual(saved, [fresh]);
  assert.equal(element('book-link-current').textContent, 'Follows latest · Revision 3.');
  element('book-link-detach').handlers.click();
  await settle();
  assert.deepEqual(patches, [{ id: 'old', pinned_revision: 1 }, { id: 'other', pinned_revision: null }]);
});
