const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { test } = require('node:test');
const vm = require('node:vm');

const read = name => readFileSync(`${__dirname}/web/${name}`, 'utf8');

test('the preview loads optional concepts separately from tags and ignores stale results', async () => {
  const { mountSimilarCards } = await import('./web/tagsearch.js');
  const nodes = new Map();
  const document = {
    addEventListener() {},
    getElementById(id) {
      if (!nodes.has(id)) nodes.set(id, this.createElement(id));
      return nodes.get(id);
    },
    createElement(tag) {
      return {
        tag, ownerDocument: this, children: [], attributes: {}, handlers: {},
        hidden: tag === 'card-editor', open: tag === 'similar-cards', value: '',
        classList: { remove() {}, toggle() {} },
        get childElementCount() { return this.children.length; },
        get firstElementChild() { return this.children[0]; },
        append(...items) { this.children.push(...items); },
        replaceChildren(...items) { this.children = items; },
        setAttribute(key, value) { this.attributes[key] = value; },
        addEventListener(key, handler) { this.handlers[key] = handler; },
        querySelectorAll() { return []; },
        reset() {},
        focus() { this.focused = true; },
      };
    },
  };
  const $ = id => document.getElementById(id);
  const cover = 'd'.repeat(64);
  const source = { id: 'source', title: 'Source', document: {} };
  const results = Array.from({ length: 26 }, (_, i) => ({ id: `c${i}`, title: `Card ${i}`, cover_asset: cover }));
  const requests = [];
  const context = vm.createContext({
    document, window: { addEventListener() {} }, mountSimilarCards,
    mountCardVersions: () => ({ load() {}, clear() {} }), mountCardConversations: () => ({ load() {}, clear() {} }), conversationsSupported: async () => false, mountTagSearch: () => ({
      setLoading() {}, setCards() {}, match: () => [],
      similar: () => [{ card: results[2], shared: ['Snow', 'Forest'] }],
    }),
    setTimeout: queueMicrotask,
    estimateCardDataTokens: () => 0,
    renderCardPreviewMarkdown: value => value,
    LibraryID: async () => 'library',
    ListCards: async () => [source],
    GetCard: async id => id === source.id ? source : { ...results.find(card => card.id === id), document: {} },
    GetSimilarConcepts: id => {
      assert.equal($('card-preview').hidden, false);
      return new Promise((resolve, reject) => requests.push({ id, resolve, reject }));
    },
  });
  vm.runInContext(read('manager.js').replace(/^import .*;$/gm, '').replace(/void refresh\(\);\s*$/, ''), context);
  assert.match(read('index.html'), /<details class="cc-preview-block" id="similar-concepts" hidden>/);
  const run = code => vm.runInContext(code, context);
  const flush = () => new Promise(resolve => setImmediate(resolve));
  const concepts = $('similar-concepts');
  const [summary, list, more] = concepts.children;

  await run('cards = [{ id: "source", title: "Source" }]; openCard(cards[0]);');
  assert.equal(concepts.hidden, true);
  const tagTile = $('similar-cards').children[1].firstElementChild.firstElementChild;
  assert.equal(tagTile.attributes['aria-label'], 'Card 2. Shared tags: Snow, Forest');
  await run('refresh()');
  requests[1].resolve(results);
  await flush();
  assert.equal(concepts.hidden, false);
  assert.equal(concepts.open, false);
  assert.equal(summary.textContent, 'Similar concepts');
  assert.equal(list.childElementCount, 8);
  const first = list.firstElementChild.firstElementChild;
  assert.equal(first.attributes['aria-label'], 'Card 0');
  assert.deepEqual(first.children[1].children.map(node => node.textContent), ['Card 0']);
  assert.equal(first.firstElementChild.children[1].src, `/library-assets/thumb/${cover}`);
  assert.equal(more.textContent, 'Show more');
  more.onclick();
  assert.equal(list.childElementCount, 24);
  assert.equal(list.children[8].firstElementChild.focused, true);
  assert.equal(more.hidden, true);
  requests[0].resolve([]);
  await flush();
  assert.equal(list.childElementCount, 24);

  concepts.open = true;
  first.handlers.click();
  await flush();
  assert.equal($('card-title').textContent, 'Card 0');
  assert.equal(requests[2].id, 'c0');
  $('back').handlers.click();
  await flush();
  assert.equal($('card-title').textContent, 'Source');
  assert.equal(concepts.open, false);
  requests[3].reject(new Error('Companion unavailable'));
  requests[2].resolve(results);
  await flush();
  assert.equal(concepts.hidden, true);
  assert.equal($('card-preview').hidden, false);
  assert.equal($('similar-cards').hidden, false);

  context.FormData = class { *[Symbol.iterator]() { yield ['description', 'New description']; } };
  context.SaveCardEdits = async (id, version, fields) => {
    assert.equal(id, 'source');
    assert.equal(fields.description, 'New description');
    return { ...source, document: fields };
  };
  await run('editBase = {description: ""}; saveCard({ preventDefault() {} });');
  assert.equal(requests[4].id, 'source');
  requests[4].resolve([results[1]]);
  await flush();
  assert.equal(concepts.hidden, false);
  assert.equal(list.firstElementChild.firstElementChild.attributes['aria-label'], 'Card 1');
});
