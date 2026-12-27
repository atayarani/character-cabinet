const assert = require('node:assert/strict');
const { test } = require('node:test');

test('tag search counts distinct cards across pages and combines exact filters with title words', async () => {
  const { buildTagIndex } = await import('./web/tagsearch.js');
  const cards = [
    {id: 'one', title: 'Elara of the North', tags: ['Ｆantasy', ' fantasy ', 'Dark Fantasy', 'Élf']},
    {id: 'two', title: 'Elara of the South', tags: ['Fantasy', 'Horror', 'E\u0301lf']},
    {id: 'three', title: 'Elara of the West', tags: ['Fantasy', 'Elven', null, 7]},
    {id: 'legacy', title: 'Old Elara'},
    ...Array.from({length: 200}, (_, i) => ({id: String(i), title: 'Other card', tags: ['Fantasy']})),
  ];
  const index = buildTagIndex(cards);
  const filters = new Map();
  const match = (title = '') => index.match(title, filters).map(({card}) => card.id);
  const suggest = (query, title = '') => index.suggest(index.match(title, filters), query, filters)
    .map(({key, count}) => [key, count]);

  assert.equal(index.size, 5);
  assert.deepEqual(suggest('fantasy'), [['fantasy', 203], ['dark fantasy', 1]]);
  assert.deepEqual(suggest('E\u0301LF', 'elara'), [['élf', 2]]);
  assert.deepEqual(suggest('elve'), [['elven', 1]]);
  filters.set('fantasy', 'include');
  filters.set('élf', 'include');
  assert.deepEqual(match('Ｅｌａｒａ'), ['one', 'two']);
  assert.deepEqual(suggest('', 'elara'), [['dark fantasy', 1], ['horror', 1]]);
  filters.set('horror', 'exclude');
  assert.deepEqual(match(), ['one']);
  assert.deepEqual(match('elara south'), []);
  assert.deepEqual(suggest(''), [['dark fantasy', 1]]);
  filters.clear();
  assert.deepEqual(match('old elara'), ['legacy']);
  assert.deepEqual(buildTagIndex([]).match('', filters), []);
});

test('the tag explorer hides single-use tags until a search and sorts both ways', async () => {
  const { buildTagIndex } = await import('./web/tagsearch.js');
  const index = buildTagIndex([
    {id: '1', title: 'A', tags: ['Magic', 'Élan', 'zebra', 'Tag 10']},
    {id: '2', title: 'B', tags: ['Ｍagic', 'E\u0301lan', 'Tag 2', 'Tag 10']},
    {id: '3', title: 'C', tags: ['magic', ' MAGIC ', 'Tag 2', '魔法']},
    {id: '4', title: 'D'},
  ]);
  const list = (query, order) => {
    const { tags, hidden } = index.list(query, order);
    return [tags.map(({label, count}) => [label, count]), hidden];
  };
  assert.deepEqual(list('', 'count'), [[['Magic', 3], ['Élan', 2], ['Tag 2', 2], ['Tag 10', 2]], 2]);
  assert.deepEqual(list('', 'name'), [[['Élan', 2], ['Magic', 3], ['Tag 2', 2], ['Tag 10', 2]], 2]);
  assert.deepEqual(list('ZEB', 'count'), [[['zebra', 1]], 0]);
  assert.deepEqual(list('魔', 'name'), [[['魔法', 1]], 0]);
  assert.deepEqual(list('e\u0301l', 'count'), [[['Élan', 2]], 0]);
  assert.deepEqual(list('absent', 'count'), [[], 0]);
  assert.deepEqual(buildTagIndex([]).list('', 'count'), {tags: [], hidden: 0});
});

test('often together ranks distinctive tags and leaves out common, weak and rare ones', async () => {
  const { buildTagIndex } = await import('./web/tagsearch.js');
  // 100 cards. The first 20 match the filter.
  const index = buildTagIndex(Array.from({length: 100}, (_, i) => ({id: String(i), title: i < 5 ? 'First' : 'Card', tags: [
    i < 20 && 'Éclair', i < 95 && 'Common', i < 15 && 'Close', (i < 12 || i > 79) && 'Loose',
    i < 2 && 'Rare pair', i % 5 === 0 && 'Even spread', i >= 20 && 'Elsewhere',
  ].filter(Boolean)})));
  const related = (filters, title = '', limit) => {
    const active = new Map(filters);
    return index.related(index.match(title, active), active, limit).map(({label, count}) => [label, count]);
  };
  // Every matching card has "Common", but so does nearly every other card.
  assert.deepEqual(related([['éclair', 'include']]), [['Close', 15], ['Loose', 12]]);
  assert.deepEqual(related([['éclair', 'include']], '', 1), [['Close', 15]]);
  assert.deepEqual(related([['éclair', 'include'], ['close', 'include']]), [['Loose', 12]]);
  assert.deepEqual(related([['close', 'include']]), [['Éclair', 15], ['Loose', 12]]);
  assert.deepEqual(related([['éclair', 'include']], 'first'), [['Close', 5], ['Loose', 5]]);
  assert.deepEqual(related([['rare pair', 'include']]), []);
  assert.deepEqual(related([]), []);
});

test('similar cards rank by weighted tag overlap', async () => {
  const { buildTagIndex } = await import('./web/tagsearch.js');
  // 40 filler cards set the tag frequencies: "Broad" is on 30 or more cards, "Mid A" and "Mid B" on 12 or more.
  const filler = Array.from({length: 40}, (_, i) => ({id: `filler-${i}`, title: 'Filler', tags: [
    i < 30 && 'Broad', i < 12 && 'Mid A', i < 12 && 'Mid B',
  ].filter(Boolean)}));
  const similar = (id, cards, limit) => buildTagIndex([...cards, ...filler]).similar(id, limit)
    .filter(({card}) => !card.id.startsWith('filler')).map(({card, shared}) => [card.id, shared]);

  // Two rare shared tags beat two frequent ones when everything else is equal.
  assert.deepEqual(similar('me', [
    {id: 'me', title: 'Me', tags: ['Ｅ\u0301lan', 'Magie noire', 'Mid A', 'Mid B', 'Broad']},
    {id: 'frequent', title: 'A', tags: ['mid a', 'mid b', 'Broad']},
    {id: 'rare', title: 'B', tags: ['élan', ' MAGIE NOIRE ', 'Broad']},
  ]), [['rare', ['Ｅ\u0301lan', 'Magie noire', 'Broad']], ['frequent', ['Mid A', 'Mid B', 'Broad']]]);

  // One shared tag, or one plus a very common tag, is not a match. Untagged cards never match.
  assert.deepEqual(similar('me', [
    {id: 'me', title: 'Me', tags: ['One', 'Two', 'Broad']},
    {id: 'weak', title: 'A', tags: ['One', 'Broad']},
    {id: 'untagged', title: 'B'},
    {id: 'pair', title: 'C', tags: ['One', 'Two']},
  ]), [['pair', ['Two', 'One']]]);
  assert.deepEqual(similar('untagged', [{id: 'untagged', title: 'B'}, {id: 'also', title: 'C'}]), []);
  assert.deepEqual(similar('absent', []), []);

  // Single-use tags do not lower a score, so all four tie. Names, then IDs, break the tie.
  const tied = [
    {id: 'me', title: 'Me', tags: ['One', 'Two', 'Only me']},
    {id: 'z', title: 'Card 2', tags: ['Two', 'One']},
    {id: 'b', title: 'Card 10', tags: ['One', 'Two', 'Only b']},
    {id: 'a', title: 'card 10', tags: ['One', 'Two']},
    {id: 'c', title: 'Card 1', tags: ['One', 'Two', 'Only c', 'Also only c']},
  ];
  assert.deepEqual(similar('me', tied).map(([id]) => id), ['c', 'z', 'a', 'b']);
  assert.deepEqual(similar('me', tied, 2).map(([id]) => id), ['c', 'z']);

  // Leave out a copy with the same name and tags. Keep one that differs in either.
  assert.deepEqual(similar('me', [
    {id: 'me', title: 'Me', tags: ['One', 'Two', 'Three']},
    {id: 'copy', title: ' ＭＥ ', tags: ['three', 'two', 'one', 'One']},
    {id: 'renamed', title: 'Other', tags: ['One', 'Two', 'Three']},
    {id: 'retagged', title: 'Me', tags: ['One', 'Two']},
  ]).map(([id]) => id), ['renamed', 'retagged']);
});
