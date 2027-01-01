const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { test } = require('node:test');
const vm = require('node:vm');

const source = readFileSync(`${__dirname}/web/versions.js`, 'utf8');
assert.doesNotMatch(source, /\.innerHTML\b/);

function loadModule(bindings) {
  const transformed = source
    .replace(/^import\s+\{[^}]+\}\s+from\s+'[^']+';\s*$/m, '')
    .replace(/\bexport function\b/g, 'function');
  const nodes = new Map();
  const makeNode = tag => {
    const node = {
      tag: String(tag).toUpperCase(),
      children: [],
      handlers: {},
      className: '',
      textContent: '',
      hidden: false,
      disabled: false,
      checked: false,
      open: false,
      classList: {
        set: new Set(),
        add(...items) { items.forEach(i => this.set.add(i)); },
        remove(...items) { items.forEach(i => this.set.delete(i)); },
        contains(i) { return this.set.has(i); },
      },
      append(...items) { this.children.push(...items.map(i => typeof i === 'string' ? { textContent: i, children: [] } : i)); },
      replaceChildren(...items) { this.children = items.map(i => typeof i === 'string' ? { textContent: i, children: [] } : i); },
      addEventListener(name, fn) { this.handlers[name] = fn; },
      showModal() { this.open = true; },
      close() { this.open = false; },
    };
    return node;
  };
  const get = id => {
    if (!nodes.has(id)) nodes.set(id, makeNode('div'));
    return nodes.get(id);
  };
  const ctx = {
    ...bindings,
    document: { createElement: makeNode, getElementById: get },
    Promise, Map, Set, Array, Object, JSON, Math, String, Boolean,
  };
  vm.runInNewContext(`${transformed}\nthis.__exports = { canonicalValue, diffCardFields, diffLorebook, diffText, formatChangedFields, mountCardVersions };`, ctx);
  return { ...ctx.__exports, get };
}

test('pure comparison helpers ignore key order and distinguish local edits', () => {
  const { canonicalValue, diffCardFields, diffLorebook, formatChangedFields } = loadModule({});
  assert.equal(canonicalValue({ b: 2, a: [1, { y: 1, x: 2 }] }), canonicalValue({ a: [1, { x: 2, y: 1 }], b: 2 }));
  assert.equal(formatChangedFields(['description', 'greetings', 'artwork']), 'Description, greetings, artwork changed');

  const diffs = diffCardFields(
    { spec: 'chara_card_v3', data: { name: 'Guide', description: 'Upstream v2', first_mes: 'Hello' } },
    { spec: 'chara_card_v3', data: { name: 'Guide', description: 'v1', first_mes: 'Local hello' } },
    { spec: 'chara_card_v3', data: { name: 'Guide', description: 'v1', first_mes: 'Hello' } },
  );
  const byKey = Object.fromEntries(diffs.map(d => [d.key, d]));
  assert.equal(byKey.description.upstreamChange, true);
  assert.equal(byKey.description.localEdit, false);
  assert.equal(byKey.first_mes.localEdit, true);
  assert.equal(byKey.first_mes.upstreamChange, false);

  const [list] = diffCardFields({ alternate_greetings: ['One\nline', 'Two'] }, { alternate_greetings: [] });
  assert.equal(list.versionValue, '1. One\nline\n2. Two');
  assert.equal(list.workingValue, '(empty)');

  const bookDiff = diffLorebook(
    { entries: [{ id: 1, content: 'changed' }, { id: 2, content: 'added' }] },
    { entries: [{ id: 1, content: 'original' }, { id: 3, content: 'local' }] },
  );
  assert.equal(bookDiff.added.length, 1);
  assert.equal(bookDiff.removed.length, 1);
  assert.equal(bookDiff.changed.length, 1);
});

test('text comparison highlights individual edits and preserves exact text', () => {
  const { diffText } = loadModule({});
  const check = (version, working) => {
    const result = diffText(version, working);
    assert.equal(result.left.map(p => p.text).join(''), version);
    assert.equal(result.right.map(p => p.text).join(''), working);
    return result;
  };
  const result = check('Red fox\nkeeps the old hat.', 'Blue fox\nkeeps a new hat!');
  assert.equal(result.left.filter(p => p.changed).map(p => p.text).join(''), 'Redtheold.');
  assert.equal(result.right.filter(p => p.changed).map(p => p.text).join(''), 'Blueanew!');
  assert.equal(check('same', 'same').left[0].changed, false);
  assert.equal(check('', '<script>').right[0].changed, true);
  assert.equal(check('deleted', '').left[0].changed, true);
  const large = check('a '.repeat(1100), 'b '.repeat(1100));
  assert.equal(large.limited, true);
});

test('mountCardVersions handles older companion, compare, selective apply, and stale conflict', async () => {
  let supported = false;
  let applyError = null;
  let readError = null;
  let appliedCalls = [];
  const bindings = {
    SupportsCardVersions: async () => supported,
    ListCardVersions: async () => ({
      card_id: 'c1',
      baseline_state: 'known',
      applied_version: 1,
      latest_upstream_version: 2,
      update_available: true,
      state_token: 'tok1',
      versions: [
        { id: 'v2', version: 2, kind: 'upstream', created_at: 2000, changed_fields: ['description', 'artwork'] },
        { id: 'v1', version: 1, kind: 'upstream', created_at: 1000 },
      ],
    }),
    GetCardVersion: async (_, version) => readError ? Promise.reject(readError) : ({
      id: `v${version}`,
      version,
      kind: 'upstream',
      cover_asset: version === 2 ? 'b'.repeat(64) : 'a'.repeat(64),
      document: { data: { name: 'Card', description: version === 2 ? 'new' : 'old' } },
      differences: { content: version === 2, cover: version === 2, lorebook: false },
      state_token: 'tok-fresh',
    }),
    GetLorebook: async () => ({ document: { entries: [] } }),
    ApplyCardVersion: async (id, version, req) => {
      if (applyError) throw applyError;
      appliedCalls.push({ id, version, req });
      return { card: { id, title: 'Card', update_available: false }, checkpoint_version: 3 };
    },
  };
  let appliedArgs;
  const { mountCardVersions, get } = loadModule(bindings);
  const ui = mountCardVersions({
    date: ms => `d${ms}`,
    artwork: asset => ({ textContent: asset || 'none', children: [] }),
    onApplied: async (...args) => { appliedArgs = args; },
  });
  const card = { id: 'c1', title: 'Card', cover_asset: 'a'.repeat(64), document: { data: { name: 'Card', description: 'old' } } };
  await ui.load(card);
  assert.equal(get('card-versions').hidden, true);

  supported = true;
  await ui.load(card);
  assert.equal(get('card-versions').hidden, false);
  assert.equal(get('card-versions').open, true);
  assert.match(get('card-versions-summary').textContent, /2 versions.*Update available/);

  const row = get('card-versions-list').children[0];
  const actions = row.children[1].children;
  await actions[0].handlers.click();
  await new Promise(r => setImmediate(r));
  assert.equal(get('version-compare-dialog').open, true);
  assert.equal(get('version-compare-apply').hidden, false);
  const fields = get('version-compare-body').children.find(node => node.children[0]?.textContent === 'Character fields');
  const panes = fields.children[1].children[1].children;
  assert.equal(panes[0].children[1].children[0].className, 'version-diff-highlight version-diff-highlight--version');
  assert.equal(panes[0].children[1].children[0].textContent, 'new');
  assert.equal(panes[1].children[1].children[0].textContent, 'old');

  // Cancel must close the dialog even if the version did not load.
  readError = new Error('offline');
  await actions[1].handlers.click();
  await new Promise(r => setImmediate(r));
  assert.match(get('version-apply-status').textContent, /offline/);
  assert.equal(get('version-apply-submit').disabled, true);
  await get('version-apply-form').handlers.submit({ preventDefault() {}, submitter: { value: 'cancel' } });
  assert.equal(get('version-apply-dialog').open, false);
  readError = null;

  await actions[1].handlers.click();
  await new Promise(r => setImmediate(r));
  assert.equal(get('version-apply-dialog').open, true);
  assert.equal(get('version-apply-content').checked, true);
  assert.equal(get('version-apply-cover').checked, true);
  assert.equal(get('version-apply-lorebook').checked, false);

  applyError = new Error('companion HTTP 409: conflict');
  await get('version-apply-form').handlers.submit({ preventDefault() {}, submitter: { value: 'apply' } });
  assert.match(get('version-apply-status').textContent, /reopen the card/);

  applyError = null;
  await get('version-apply-form').handlers.submit({ preventDefault() {}, submitter: { value: 'apply' } });
  assert.equal(get('version-apply-dialog').open, false);
  assert.equal(get('version-compare-dialog').open, false);
  assert.deepEqual(JSON.parse(JSON.stringify(appliedCalls)), [{ id: 'c1', version: 2, req: { state_token: 'tok-fresh', content: true, cover: true, lorebook: false } }]);
  assert.equal(appliedArgs[1], 3);
  assert.equal(appliedArgs[2], 2);
});
