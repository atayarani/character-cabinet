const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { test } = require('node:test');
const vm = require('node:vm');

// Run with node --test cmd/cabinet-desktop/ratings.test.cjs.
test('desktop ratings toggle, filter cards, and show grid badges', async () => {
  const node = (tag = 'div', className = '', text) => ({
    tag,
    className,
    textContent: text ?? '',
    value: tag === 'select' ? 'all' : '',
    hidden: false,
    disabled: false,
    dataset: {},
    handlers: {},
    attributes: {},
    classList: { add() {}, remove() {}, toggle() {} },
    addEventListener(name, handler) { this.handlers[name] = handler; },
    append(...children) { this.children = [...(this.children ?? []), ...children]; },
    replaceChildren(...children) { this.children = children; },
    setAttribute(name, value) { this.attributes[name] = value; },
    focus() {},
  });
  const elements = new Map();
  const element = id => {
    if (!elements.has(id)) elements.set(id, node(id === 'rating-filter' || id === 'sort' ? 'select' : 'div'));
    return elements.get(id);
  };
  const calls = [];
  const previousRatings = [];
  let failNext = false;
  const fixtureCards = [
    { id: 'c1', title: 'Alpha', rating: 'like', updated_at: 300, created_at: 300, document: { name: 'Alpha' } },
    { id: 'c2', title: 'Beta', rating: 'dislike', updated_at: 200, created_at: 200, document: { name: 'Beta' } },
    { id: 'c3', title: 'Gamma', updated_at: 100, created_at: 100, document: { name: 'Gamma' } },
  ];
  const context = vm.createContext({
    document: { getElementById: element, createElement: node, addEventListener() {} },
    window: { addEventListener() {} },
    mountCardVersions: () => ({ load() {}, clear() {} }), mountCardConversations: () => ({ load() {}, clear() {} }), conversationsSupported: async () => false, mountTagSearch: () => ({ match: () => fixtureCards, active: false, setCards() {}, setLoading() {} }),
    mountSimilarCards: () => ({ show() {} }),
    setTimeout() {},
    estimateCardDataTokens: () => 0,
    GetCard: async id => ({ ...fixtureCards.find(card => card.id === id) }),
    SetCardRating: async (id, rating, previous) => {
      calls.push([id, rating]);
      previousRatings.push(previous);
      if (failNext) {
        failNext = false;
        throw new Error('network error');
      }
      const card = fixtureCards.find(item => item.id === id);
      return { ...card, rating };
    },
  });
  const source = readFileSync(`${__dirname}/web/manager.js`, 'utf8');
  vm.runInContext(source.replace(/^import .*;$/gm, '').replace(/void refresh\(\);\s*$/, `
    cards = ${JSON.stringify(fixtureCards)};
    renderGrid();
  `), context);

  const gridTitles = () => element('card-grid').children.map(item => item.children[0].dataset.cardId);
  const badgeFor = id => {
    const item = element('card-grid').children.find(entry => entry.children[0].dataset.cardId === id);
    const info = item.children[0].children[1];
    return info.children.find(child => child.className.includes('card-rating'))?.textContent ?? null;
  };
  assert.deepEqual(gridTitles(), ['c1', 'c2', 'c3']);
  assert.equal(badgeFor('c1'), 'Liked');
  assert.equal(badgeFor('c2'), 'Disliked');
  assert.equal(badgeFor('c3'), null);

  fixtureCards.push({ id: 'c4', title: 'Delta', updated_at: 400, created_at: 50 });
  fixtureCards[1].update_available = true;
  fixtureCards[2].update_available = true;
  element('sort').value = 'updated_at';
  element('sort').handlers.change();
  assert.deepEqual(gridTitles(), ['c2', 'c3', 'c4', 'c1']);
  fixtureCards[2].created_at = 400;
  element('sort').value = 'created_at';
  element('sort').handlers.change();
  assert.deepEqual(gridTitles(), ['c3', 'c2', 'c1', 'c4']);
  element('sort').value = 'title';
  element('sort').handlers.change();
  assert.deepEqual(gridTitles(), ['c2', 'c3', 'c1', 'c4']);
  fixtureCards.pop();
  fixtureCards[1].update_available = false;
  element('sort').handlers.change();
  assert.deepEqual(gridTitles(), ['c3', 'c1', 'c2']);
  fixtureCards[2].update_available = false;
  element('sort').handlers.change();
  assert.deepEqual(gridTitles(), ['c1', 'c2', 'c3']);

  element('rating-filter').value = 'like';
  element('rating-filter').handlers.change();
  assert.deepEqual(gridTitles(), ['c1']);
  assert.equal(element('stats').textContent, '1 of 3 cards');

  element('rating-filter').value = 'dislike';
  element('rating-filter').handlers.change();
  assert.deepEqual(gridTitles(), ['c2']);

  element('rating-filter').value = 'unrated';
  element('rating-filter').handlers.change();
  assert.deepEqual(gridTitles(), ['c3']);

  element('rating-filter').value = 'all';
  element('rating-filter').handlers.change();
  assert.deepEqual(gridTitles(), ['c1', 'c2', 'c3']);

  element('card-editor').hidden = true;
  await vm.runInContext('openCard({ id: "c3", title: "Gamma" })', context);
  assert.equal(element('rate-like').attributes['aria-pressed'], 'false');
  assert.equal(element('rate-dislike').attributes['aria-pressed'], 'false');

  failNext = true;
  element('rate-like').handlers.click();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(element('rate-like').attributes['aria-pressed'], 'false');
  assert.match(element('save-notice').textContent, /network error/);

  element('rate-like').handlers.click();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(element('rate-like').attributes['aria-pressed'], 'true');
  assert.equal(element('rate-dislike').attributes['aria-pressed'], 'false');

  element('rate-like').handlers.click();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(element('rate-like').attributes['aria-pressed'], 'false');

  element('rate-dislike').handlers.click();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(element('rate-dislike').attributes['aria-pressed'], 'true');
  assert.deepEqual(calls, [['c3', 'like'], ['c3', 'like'], ['c3', ''], ['c3', 'dislike']]);
  assert.deepEqual(previousRatings, ['', '', 'like', '']);

  // Another client rated the card. The failure shows that rating, and a retry expects it.
  fixtureCards[2].rating = 'like';
  failNext = true;
  element('rate-dislike').handlers.click();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(element('rate-like').attributes['aria-pressed'], 'true');
  element('rate-dislike').handlers.click();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(previousRatings.at(-1), 'like');
});
