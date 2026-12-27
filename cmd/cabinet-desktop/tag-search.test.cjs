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
