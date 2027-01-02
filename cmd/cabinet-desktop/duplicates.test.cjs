const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { test } = require('node:test');
const vm = require('node:vm');

const read = name => readFileSync(`${__dirname}/web/${name}`, 'utf8');

function makeDOM() {
  const nodes = new Map();
  const docHandlers = {};
  const createNode = tag => {
    const node = {
      tag: String(tag).toUpperCase(),
      children: [],
      dataset: {},
      attributes: {},
      handlers: {},
      hidden: false,
      disabled: false,
      value: '',
      title: '',
      textContent: '',
      scrollTop: 0,
      classList: {
        classes: new Set(),
        add(...items) { items.forEach(item => this.classes.add(item)); },
        remove(...items) { items.forEach(item => this.classes.delete(item)); },
        toggle(item, force) {
          if (force === undefined) force = !this.classes.has(item);
          if (force) this.classes.add(item);
          else this.classes.delete(item);
        },
        contains(item) { return this.classes.has(item); },
      },
      get childElementCount() { return this.children.length; },
      get firstElementChild() { return this.children[0] ?? null; },
      get innerHTML() { throw new Error('innerHTML is forbidden in duplicates.js'); },
      set innerHTML(_) { throw new Error('innerHTML is forbidden in duplicates.js'); },
      append(...items) {
        for (const item of items) this.children.push(typeof item === 'string' ? { textContent: item, children: [] } : item);
      },
      replaceChildren(...items) {
        this.children = items.map(item => typeof item === 'string' ? { textContent: item, children: [] } : item);
      },
      setAttribute(k, v) { this.attributes[k] = String(v); },
      addEventListener(k, fn) { (this.handlers[k] ??= []).push(fn); },
      dispatch(k, event = {}) { for (const fn of this.handlers[k] ?? []) fn({ target: this, preventDefault() {}, ...event }); },
      focus() { this.focused = true; },
      querySelector(selector) {
        const match = /^\[data-group-key="(.+)"\]$/.exec(selector);
        if (!match) return null;
        const target = match[1].replace(/\\(.)/g, '$1');
        return this.children.find(child => child.dataset?.groupKey === target) ?? null;
      },
      querySelectorAll(selector) {
        if (selector === 'button') return this.children.filter(child => child.tag === 'BUTTON');
        return [];
      },
    };
    return node;
  };
  const document = {
    createElement: createNode,
    getElementById(id) {
      if (!nodes.has(id)) nodes.set(id, createNode(id));
      return nodes.get(id);
    },
    addEventListener(k, fn) { (docHandlers[k] ??= []).push(fn); },
    querySelector() { return null; },
    dispatch(k, event = {}) { for (const fn of docHandlers[k] ?? []) fn({ preventDefault() {}, ...event }); },
  };
  return { document, $: id => document.getElementById(id) };
}

function collectText(node) {
  if (!node) return '';
  if (typeof node === 'string') return node;
  return (node.textContent || '') + (node.children || []).map(collectText).join(' ');
}

function loadDuplicatesModule(overrides = {}) {
  const { document, $ } = makeDOM();
  const context = vm.createContext({
    document,
    Desktop: {},
    Intl,
    Map,
    Set,
    CSS: { escape: value => String(value).replace(/["\\]/g, '\\$&') },
    ...overrides,
  });
  const source = read('duplicates.js')
    .replace(/^import .*;$/gm, '')
    .replace(/^export /gm, '');
  vm.runInContext(source, context);
  return { document, $, context, run: code => vm.runInContext(code, context) };
}

const flush = () => new Promise(resolve => setImmediate(resolve));

test('summarizeDuplicates and diffTags handle Tammy Weller and mixed groups', async () => {
  const { context } = loadDuplicatesModule();
  const { summarizeDuplicates, diffTags } = context;
  const summary = summarizeDuplicates([
    { card_ids: ['a', 'b'], pairs: [{ card_ids: ['a', 'b'], classification: 'exact', metadata_conflict: false, lorebook_conflict: false }] },
    {
      card_ids: ['c', 'd', 'e'],
      pairs: [
        { card_ids: ['c', 'd'], classification: 'exact', metadata_conflict: true, lorebook_conflict: false },
        { card_ids: ['c', 'e'], classification: 'near', metadata_conflict: false, lorebook_conflict: true },
        { card_ids: ['d', 'e'], classification: 'near', metadata_conflict: true, lorebook_conflict: true },
      ],
    },
  ]);
  assert.deepEqual({ ...summary }, { groups: 2, cards: 5, redundant: 3, exactPairs: 2, nearPairs: 2, conflictGroups: 1 });
  assert.deepEqual({ ...summarizeDuplicates([]) }, { groups: 0, cards: 0, redundant: 0, exactPairs: 0, nearPairs: 0, conflictGroups: 0 });

  const tags23 = Array.from({ length: 23 }, (_, i) => `Tag ${i + 1}`);
  const tags24 = [...tags23, 'Extra'];
  const diff = diffTags(tags23, tags24);
  assert.equal(diff.countA, 23);
  assert.equal(diff.countB, 24);
  assert.equal(diff.shared, 23);
  assert.deepEqual([...diff.onlyA], []);
  assert.deepEqual([...diff.onlyB], ['Extra']);
  assert.equal(diff.rawEqual, false);
  assert.equal(diff.normalizedEqual, false);

  const normSame = diffTags(['Fantasy'], ['fantasy']);
  assert.equal(normSame.normalizedEqual, true);
  assert.equal(normSame.rawEqual, false);
});

test('review workspace handles comparison, 3-card switching, skip, escape, stale responses, and XSS safety', async () => {
  const coverA = 'a'.repeat(64);
  const coverB = 'b'.repeat(64);
  const scanQueue = [];
  const compareQueue = [];
  let closed = 0;
  const { document, $, context } = loadDuplicatesModule({
    ScanDuplicates: () => new Promise((resolve, reject) => scanQueue.push({ resolve, reject })),
    CompareDuplicateCards: (a, b) => new Promise((resolve, reject) => compareQueue.push({ a, b, resolve, reject })),
  });
  context.openDuplicates({
    getCards: () => [
      { id: 't1', title: 'Tammy <img src=x onerror=alert(1)>' },
      { id: 't2', title: 'Tammy <img src=x onerror=alert(1)>' },
      { id: 'm1', title: 'Mixed Trio' },
      { id: 'm2', title: 'Mixed Trio' },
      { id: 'm3', title: 'Mixed Trio' },
    ],
    onClose: () => { closed++; },
  });

  // Loading state.
  assert.equal($('dup-workspace').hidden, false);
  assert.match($('dup-status').textContent, /Scanning/);
  assert.equal($('dup-rescan').disabled, true);

  // Trigger a rescan so scanQueue[0] becomes stale.
  $('dup-rescan').dispatch('click');
  assert.equal(scanQueue.length, 2);
  scanQueue[0].resolve({ groups: [], duplicate_review_supported: true });
  await flush();
  assert.equal($('dup-rescan').disabled, true);

  scanQueue[1].resolve({
    duplicate_review_supported: false,
    groups: [
      { card_ids: ['t1', 't2'], pairs: [{ card_ids: ['t1', 't2'], classification: 'near', metadata_conflict: false, lorebook_conflict: false }] },
      {
        card_ids: ['m1', 'm2', 'm3'],
        pairs: [
          { card_ids: ['m1', 'm2'], classification: 'exact', metadata_conflict: false, lorebook_conflict: false },
          { card_ids: ['m1', 'm3'], classification: 'near', metadata_conflict: true, lorebook_conflict: false },
          { card_ids: ['m2', 'm3'], classification: 'near', metadata_conflict: true, lorebook_conflict: false },
        ],
      },
    ],
  });
  await flush();
  assert.match($('dup-notice').textContent, /duplicate_review/);
  assert.match(collectText($('dup-summary')), /2 Duplicate groups/);
  assert.match(collectText($('dup-summary')), /5 Cards involved/);
  assert.match(collectText($('dup-summary')), /3 Redundant cards/);
  assert.match(collectText($('dup-summary')), /1 Exact pairs/);
  assert.match(collectText($('dup-summary')), /3 Near-duplicate pairs/);
  assert.match(collectText($('dup-summary')), /1 Groups with conflicts/);

  // Conflict group sorts first (m1, m2, m3).
  assert.equal(compareQueue[0].a, 'm1');
  assert.equal(compareQueue[0].b, 'm2');

  // Switch Card B to m3 before m1/m2 resolves (stale response test).
  $('dup-select-b').value = 'm3';
  $('dup-select-b').dispatch('change', { target: { value: 'm3' } });
  assert.equal(compareQueue[1].a, 'm1');
  assert.equal(compareQueue[1].b, 'm3');
  compareQueue[0].resolve({
    card_a: { id: 'm1', title: 'Stale', tags: [], gallery_assets: [], imports: [] },
    card_b: { id: 'm2', title: 'Stale', tags: [], gallery_assets: [], imports: [] },
    classification: 'exact', match_reason: 'Stale match', cover_equal: true, document_equal: true,
    identical_fields: [], document_diffs: [], metadata_diffs: [], gallery_shared: [], gallery_only_a: [], gallery_only_b: [],
    shared_originals: [], provenance_note: 'Missing', ardia_checked: false,
  });
  await flush();
  assert.equal($('dup-comparison').hidden, true);

  // Resolve current pair with changed-since-scan classification and XSS payload.
  compareQueue[1].resolve({
    card_a: { id: 'm1', title: 'Mixed <script>', cover_asset: coverA, created_at: 1700000000000, updated_at: 1700000000000, tags: ['a', 'b'], private_note: 'Note A', has_private_note: true, gallery_assets: [], imports: [] },
    card_b: { id: 'm3', title: 'Mixed <script>', cover_asset: coverB, created_at: 1700000000000, updated_at: 1700000000000, tags: ['a', 'b', 'Extra'], private_note: 'Note B', has_private_note: true, gallery_assets: [], imports: [] },
    classification: 'different', match_reason: 'Changed outside tags.', cover_equal: false, document_equal: false,
    identical_fields: ['Description', 'Personality'], document_diffs: [],
    metadata_conflict: true, private_note_conflict: true, metadata_diffs: [],
    lorebook_conflict: false, ardia_checked: false, ardia_note: 'Not checked',
    gallery_shared: [], gallery_only_a: [], gallery_only_b: [], shared_originals: [],
    provenance_note: 'Neither card has a card import receipt.',
  });
  await flush();
  const rendered = collectText($('dup-comparison'));
  assert.match(rendered, /No longer matching/);
  assert.match(rendered, /changed since the last scan/);
  assert.match(rendered, /Extra/);
  assert.match(rendered, /Identical fields \(not repeated\): Description, Personality/);
  assert.match(rendered, /Matching cards can still differ/);
  assert.doesNotMatch(rendered, /safe to merge/i);
  assert.equal($('dup-preview-merge').disabled, true);

  // Keyboard ArrowDown moves to Tammy group.
  $('dup-groups').dispatch('keydown', { key: 'ArrowDown' });
  assert.equal(compareQueue[2].a, 't1');
  assert.equal(compareQueue[2].b, 't2');

  // Swap button flips Card A and Card B.
  $('dup-swap').dispatch('click');
  assert.equal(compareQueue[3].a, 't2');
  assert.equal(compareQueue[3].b, 't1');

  // Skip both groups; Show skipped stays visible and recovers them.
  $('dup-skip').dispatch('click');
  assert.match(collectText($('dup-summary')), /1 Skipped this session/);
  $('dup-skip').dispatch('click');
  assert.equal($('dup-layout').hidden, true);
  assert.equal($('dup-show-skipped').hidden, false);
  assert.equal($('dup-show-skipped').focused, true);
  assert.match($('dup-status').textContent, /All 2 duplicate groups are skipped/);
  $('dup-show-skipped').dispatch('click');
  assert.equal($('dup-layout').hidden, false);

  // Escape closes review and calls onClose.
  document.dispatch('keydown', { key: 'Escape' });
  assert.equal($('dup-workspace').hidden, true);
  assert.equal(closed, 1);
});

test('review workspace shows empty and error states and manager preserves library scroll and state', async () => {
  const { $, context } = loadDuplicatesModule({
    ScanDuplicates: async () => ({ groups: [], duplicate_review_supported: true }),
    CompareDuplicateCards: async () => { throw new Error('unused'); },
  });
  context.openDuplicates({ getCards: () => [] });
  await flush();
  assert.match($('dup-status').textContent, /No duplicate cards found/);
  assert.equal($('dup-summary').hidden, true);
  assert.equal($('dup-layout').hidden, true);

  const errEnv = loadDuplicatesModule({
    ScanDuplicates: async () => { throw new Error('Restart the companion with the current build.'); },
    CompareDuplicateCards: async () => { throw new Error('unused'); },
  });
  errEnv.context.openDuplicates({ getCards: () => [] });
  await flush();
  assert.equal(errEnv.$('dup-status').classList.contains('is-error'), true);
  assert.match(errEnv.$('dup-status').textContent, /Restart the companion/);

  // manager.js wiring preserves scroll position, search, sort, page, and focus.
  const dom = makeDOM();
  dom.$('content-scroll').scrollTop = 240;
  dom.$('search').value = 'harbor';
  dom.$('sort').value = 'title';
  let onClose;
  const managerCtx = vm.createContext({
    document: dom.document,
    window: { addEventListener() {} },
    mountCardVersions: () => ({ load() {}, clear() {} }), mountCardConversations: () => ({ load() {}, clear() {} }), conversationsSupported: async () => false, mountTagSearch: () => ({ setLoading() {}, setCards() {}, match: () => [] }),
    mountSimilarCards: () => ({ show() {} }),
    openDuplicates: opts => { onClose = opts.onClose; },
    openLorebooks: () => {},
    openLorebookLink: () => {},
    hasLorebookDraft: () => false,
    renderCardPreviewMarkdown: v => v,
    estimateCardDataTokens: () => 0,
  });
  vm.runInContext(read('manager.js').replace(/^import .*;$/gm, '').replace(/void refresh\(\);\s*$/, 'page = 2;'), managerCtx);
  dom.$('review-duplicates').dispatch('click');
  assert.equal(dom.$('library').hidden, true);
  onClose();
  assert.equal(dom.$('library').hidden, false);
  assert.equal(dom.$('content-scroll').scrollTop, 240);
  assert.equal(dom.$('search').value, 'harbor');
  assert.equal(dom.$('sort').value, 'title');
  assert.equal(vm.runInContext('page', managerCtx), 2);
  assert.equal(dom.$('review-duplicates').focused, true);
});


test('merge preview requires confirmation and invalidates stale choices', async () => {
  const previews = [];
  const merges = [];
  let scans = 0;
  let refreshed = 0;
  const comparison = {
    state_token: 'fresh',
    card_a: { id: 'a', title: 'A', cover_asset: 'a'.repeat(64), tags: [], imports: [] },
    card_b: { id: 'b', title: 'B', cover_asset: 'b'.repeat(64), tags: [], imports: [] },
    classification: 'exact', match_reason: 'Match', cover_equal: false,
    document_diffs: [], metadata_diffs: [], gallery_shared: [], gallery_only_a: [], gallery_only_b: [], shared_originals: [],
  };
  const { $, context } = loadDuplicatesModule({
    ScanDuplicates: async () => { scans++; return { duplicate_merge_supported: true, groups: scans === 1 ? [{ card_ids: ['a', 'b'], pairs: [] }] : [] }; },
    CompareDuplicateCards: async () => comparison,
    Desktop: {
      PreviewDuplicateMerge: (...args) => new Promise(resolve => previews.push({ args, resolve })),
      MergeDuplicateCards: async (...args) => { merges.push(args); },
    },
  });
  context.openDuplicates({ refreshLibrary: async () => { refreshed++; } });
  await flush();
  await flush();
  $('dup-preview-merge').dispatch('click');
  assert.deepEqual(previews[0].args, ['a', 'b', 'a'.repeat(64)]);
  $('dup-survivor').value = 'b';
  $('dup-survivor').dispatch('change');
  previews[0].resolve({ state_token: 'stale', blocked_reasons: [] });
  await flush();
  assert.equal($('dup-confirm-merge').disabled, true);
  $('dup-preview-merge').dispatch('click');
  previews[1].resolve({ state_token: 'choice-blocked', pair_state_token: 'fresh', blocked_reasons: ['Conflict'], tags: [], gallery_assets: [], import_count: 2, cover_asset: '' });
  await flush();
  assert.match(collectText($('dup-merge-preview')), /Conflict/);
  assert.equal($('dup-confirm-merge').disabled, true);
  $('dup-preview-merge').dispatch('click');
  previews[2].resolve({ state_token: 'choice-fresh', pair_state_token: 'fresh', blocked_reasons: [], tags: ['tag'], gallery_assets: ['asset'], import_count: 2, cover_asset: 'a'.repeat(64) });
  await flush();
  assert.match(collectText($('dup-merge-preview')), /tag/);
  assert.equal($('dup-merge').disabled, true);
  $('dup-confirm-merge').checked = true;
  $('dup-confirm-merge').dispatch('change');
  assert.equal($('dup-merge').disabled, false);
  $('dup-merge').dispatch('click');
  await flush();
  assert.deepEqual(merges[0], ['b', 'a', 'a'.repeat(64), 'choice-fresh']);
  assert.equal(refreshed, 1);
  assert.equal(scans, 2);
});


test('old companions cannot preview a merge even when desktop methods exist', async () => {
  let previews = 0;
  const { $, context } = loadDuplicatesModule({
    ScanDuplicates: async () => ({ duplicate_merge_supported: false, groups: [{ card_ids: ['a', 'b'], pairs: [] }] }),
    CompareDuplicateCards: async () => ({
      card_a: { id: 'a', title: 'A', tags: [], imports: [] },
      card_b: { id: 'b', title: 'B', tags: [], imports: [] },
      classification: 'exact', match_reason: 'Match', cover_equal: true,
      document_diffs: [], metadata_diffs: [], gallery_shared: [], gallery_only_a: [], gallery_only_b: [], shared_originals: [],
    }),
    Desktop: {
      PreviewDuplicateMerge: async () => { previews++; },
      MergeDuplicateCards: async () => {},
    },
  });
  context.openDuplicates();
  await flush();
  await flush();
  assert.equal($('dup-preview-merge').disabled, true);
  assert.equal($('dup-merge').disabled, true);
  assert.match($('dup-merge-status').textContent, /companion does not support duplicate merge/);
  $('dup-preview-merge').dispatch('click');
  assert.equal(previews, 0);
});


test('merge offers only valid covers and shows authoritative lorebook preview', async () => {
  const coverA = 'a'.repeat(64);
  const coverB = 'b'.repeat(64);
  const comparison = {
    state_token: 'token',
    card_a: { id: 'a', title: 'A', cover_asset: coverA, tags: [], imports: [], lorebook: { id: 'old', pinned_revision: 1, revision: 1 } },
    card_b: { id: 'b', title: 'B', cover_asset: coverB, tags: [], imports: [] },
    classification: 'exact', match_reason: 'Match', cover_equal: false,
    document_diffs: [], metadata_diffs: [], gallery_shared: [], gallery_only_a: [], gallery_only_b: [], shared_originals: [],
  };
  let preview = { state_token: 'choice-token', pair_state_token: 'token', blocked_reasons: [], tags: [], gallery_assets: [], import_count: 0, lorebook: { id: 'authoritative', pinned_revision: 3, revision: 3 } };
  const requests = [];
  const { $, context } = loadDuplicatesModule({
    ScanDuplicates: async () => ({ duplicate_merge_supported: true, groups: [{ card_ids: ['a', 'b'], pairs: [] }] }),
    CompareDuplicateCards: async () => comparison,
    Desktop: {
      PreviewDuplicateMerge: async (...args) => { requests.push(args); return preview; },
      MergeDuplicateCards: async () => {},
    },
  });
  context.openDuplicates();
  await flush();
  await flush();
  assert.deepEqual($('dup-cover').children.map(option => option.value), [coverA, coverB]);
  $('dup-preview-merge').dispatch('click');
  await flush();
  assert.match(collectText($('dup-merge-preview')), /authoritative/);
  assert.match(collectText($('dup-merge-preview')), /Pinned to revision 3 · Resolved revision 3/);
  assert.doesNotMatch(collectText($('dup-merge-preview')), /old/);

  comparison.card_a.cover_asset = '';
  $('dup-swap').dispatch('click');
  await flush();
  assert.deepEqual($('dup-cover').children.map(option => option.value), [coverB]);
  assert.equal($('dup-cover').value, coverB);
  preview = { ...preview, lorebook: { id: 'latest', revision: 7 } };
  $('dup-preview-merge').dispatch('click');
  await flush();
  assert.equal(requests.at(-1)[2], coverB);
  assert.match(collectText($('dup-merge-preview')), /Follows latest · Resolved revision 7/);

  comparison.card_b.cover_asset = '';
  $('dup-swap').dispatch('click');
  await flush();
  assert.deepEqual($('dup-cover').children.map(option => option.value), ['']);
  preview = { ...preview, lorebook: null };
  $('dup-preview-merge').dispatch('click');
  await flush();
  assert.match(collectText($('dup-merge-preview')), /Resulting lorebook\s+None/);
});


test('merge requires a matching pair token and a separate choice token', async () => {
  let comparisonToken = 'before';
  let previewToken = 'after';
  let mergeCalls = 0;
  let choiceToken = 'choice-token';
  const { $, context } = loadDuplicatesModule({
    ScanDuplicates: async () => ({ duplicate_merge_supported: true, groups: [{ card_ids: ['a', 'b'], pairs: [] }] }),
    CompareDuplicateCards: async () => ({
      state_token: comparisonToken,
      card_a: { id: 'a', title: 'A', tags: [], imports: [] },
      card_b: { id: 'b', title: 'B', tags: [], imports: [] },
      classification: 'exact', match_reason: 'Match', cover_equal: true,
      document_diffs: [], metadata_diffs: [], gallery_shared: [], gallery_only_a: [], gallery_only_b: [], shared_originals: [],
    }),
    Desktop: {
      PreviewDuplicateMerge: async () => ({ state_token: choiceToken, pair_state_token: previewToken, blocked_reasons: [], tags: [], gallery_assets: [], import_count: 0 }),
      MergeDuplicateCards: async () => { mergeCalls++; },
    },
  });
  context.openDuplicates();
  await flush();
  await flush();
  $('dup-preview-merge').dispatch('click');
  await flush();
  assert.match($('dup-merge-status').textContent, /Rescan or compare/);
  assert.equal($('dup-confirm-merge').disabled, true);
  assert.equal($('dup-merge').disabled, true);
  $('dup-confirm-merge').checked = true;
  $('dup-merge').dispatch('click');
  assert.equal(mergeCalls, 0);

  comparisonToken = 'after';
  $('dup-swap').dispatch('click');
  await flush();
  $('dup-preview-merge').dispatch('click');
  await flush();
  assert.equal($('dup-confirm-merge').disabled, false);

  choiceToken = '';
  $('dup-preview-merge').dispatch('click');
  await flush();
  assert.equal($('dup-confirm-merge').disabled, true);
  assert.match($('dup-merge-status').textContent, /blocked/);

  choiceToken = 'choice-token';
  previewToken = '';
  $('dup-preview-merge').dispatch('click');
  await flush();
  assert.equal($('dup-confirm-merge').disabled, true);
  assert.match($('dup-merge-status').textContent, /no state token/);

  comparisonToken = '';
  previewToken = '';
  $('dup-swap').dispatch('click');
  await flush();
  $('dup-preview-merge').dispatch('click');
  await flush();
  assert.equal($('dup-confirm-merge').disabled, true);
  assert.match($('dup-merge-status').textContent, /no state token/);
});


test('merge preview shows resulting tag count and unique additions for the selected survivor', async () => {
  let previewToken = 'stale';
  let tags = ['Ｆａｎｔａｓｙ', ' Shared ', 'NEW', 'new', '  ', 'Gamma'];
  const { $, context } = loadDuplicatesModule({
    ScanDuplicates: async () => ({ duplicate_merge_supported: true, groups: [{ card_ids: ['a', 'b'], pairs: [] }] }),
    CompareDuplicateCards: async () => ({
      state_token: 'current',
      card_a: { id: 'a', title: 'A', tags: ['fantasy', 'shared'], imports: [] },
      card_b: { id: 'b', title: 'B', tags: ['new', 'Gamma'], imports: [] },
      classification: 'near', match_reason: 'Match', cover_equal: true,
      document_diffs: [], metadata_diffs: [], gallery_shared: [], gallery_only_a: [], gallery_only_b: [], shared_originals: [],
    }),
    Desktop: {
      PreviewDuplicateMerge: async () => ({ state_token: 'choice-token', pair_state_token: previewToken, blocked_reasons: [], tags, gallery_assets: [], import_count: 0 }),
      MergeDuplicateCards: async () => {},
    },
  });
  context.openDuplicates();
  await flush();
  await flush();
  $('dup-preview-merge').dispatch('click');
  await flush();
  assert.match(collectText($('dup-merge-preview')), /Resulting tags \(6\)/);
  assert.doesNotMatch(collectText($('dup-merge-preview')), /Tags added to survivor/);
  previewToken = 'current';
  $('dup-preview-merge').dispatch('click');
  await flush();
  assert.match(collectText($('dup-merge-preview')), /Tags added to survivor \(2\): Gamma, NEW/);
  $('dup-survivor').value = 'b';
  $('dup-survivor').dispatch('change');
  assert.equal($('dup-merge-preview').hidden, true);
  $('dup-preview-merge').dispatch('click');
  await flush();
  assert.match(collectText($('dup-merge-preview')), /Tags added to survivor \(2\): Ｆａｎｔａｓｙ, Shared/);
  tags = [];
  $('dup-preview-merge').dispatch('click');
  await flush();
  assert.match(collectText($('dup-merge-preview')), /Resulting tags \(0\): None/);
  assert.match(collectText($('dup-merge-preview')), /Tags added to survivor \(0\): None/);
});

test('comparison and merge preview link to each card and preserve duplicate state on return', async () => {
  const collectButtons = node => {
    if (!node) return [];
    const own = node.tag === 'BUTTON' ? [node] : [];
    return own.concat(...(node.children || []).map(collectButtons));
  };
  let scans = 0;
  let closed = 0;
  const opened = [];
  const { document, $, context } = loadDuplicatesModule({
    ScanDuplicates: async () => {
      scans++;
      return { duplicate_merge_supported: true, groups: [{ card_ids: ['card-a-123456', 'card-b-789012'], pairs: [] }] };
    },
    CompareDuplicateCards: async () => ({
      state_token: 'tok',
      card_a: { id: 'card-a-123456', title: 'Tammy Weller', cover_asset: '', tags: [], imports: [] },
      card_b: { id: 'card-b-789012', title: 'Tammy Weller', cover_asset: '', tags: [], imports: [] },
      classification: 'near', match_reason: 'Match', cover_equal: true,
      document_diffs: [], metadata_diffs: [], gallery_shared: [], gallery_only_a: [], gallery_only_b: [], shared_originals: [],
    }),
    Desktop: {
      PreviewDuplicateMerge: async () => ({
        state_token: 'choice', pair_state_token: 'tok', blocked_reasons: [],
        tags: [], gallery_assets: [], import_count: 2, cover_asset: '',
      }),
      MergeDuplicateCards: async () => {},
    },
  });

  // Without onOpenCard, titles render as plain spans.
  context.openDuplicates({ getCards: () => [] });
  await flush();
  await flush();
  assert.equal(collectButtons($('dup-comparison')).filter(btn => btn.className === 'dup-card-link').length, 0);
  context.closeDuplicates();

  // With onOpenCard, both overview titles and merge preview IDs are clickable links.
  context.openDuplicates({
    getCards: () => [],
    onClose: () => { closed++; },
    onOpenCard: (card, handle) => opened.push({ card, handle }),
  });
  await flush();
  await flush();
  const sideLinks = collectButtons($('dup-comparison')).filter(btn => btn.className === 'dup-card-link');
  assert.equal(sideLinks.length, 2);
  assert.equal(sideLinks[0].attributes['aria-label'], 'Open card Tammy Weller (card-a-1…)');
  assert.equal(sideLinks[1].attributes['aria-label'], 'Open card Tammy Weller (card-b-7…)');

  $('dup-compare').scrollTop = 180;
  $('dup-layout').scrollTop = 45;
  sideLinks[1].isConnected = true;
  sideLinks[1].dispatch('click');
  assert.equal(opened.length, 1);
  assert.deepEqual({ ...opened[0].card }, { id: 'card-b-789012', title: 'Tammy Weller' });
  assert.equal($('dup-workspace').hidden, true);

  // Escape while viewing the opened card must not close the hidden duplicate workspace.
  document.dispatch('keydown', { key: 'Escape' });
  assert.equal(closed, 0);

  // Returning without edits restores workspace, scroll positions, and link focus without rescanning.
  const scansBefore = scans;
  $('dup-compare').scrollTop = 0;
  $('dup-layout').scrollTop = 0;
  opened[0].handle.returnToDuplicates(false);
  assert.equal($('dup-workspace').hidden, false);
  assert.equal($('dup-compare').scrollTop, 180);
  assert.equal($('dup-layout').scrollTop, 45);
  assert.equal(sideLinks[1].focused, true);
  assert.equal(scans, scansBefore);

  // Merge preview Keep/Remove IDs link to the cards too, and changed return rescans.
  $('dup-preview-merge').dispatch('click');
  await flush();
  const previewLinks = collectButtons($('dup-merge-preview')).filter(btn => btn.className === 'dup-card-link');
  assert.deepEqual(previewLinks.map(btn => btn.textContent), ['card-a-123456', 'card-b-789012']);
  previewLinks[0].dispatch('click');
  opened[1].handle.returnToDuplicates(true);
  await flush();
  await flush();
  assert.equal($('dup-workspace').hidden, false);
  assert.equal(scans, scansBefore + 1);

  // Closing the handle from manager (for example, clicking a tag chip) discards duplicates silently.
  const sideLinksAfter = collectButtons($('dup-comparison')).filter(btn => btn.className === 'dup-card-link');
  sideLinksAfter[0].dispatch('click');
  opened[2].handle.closeDuplicates();
  assert.equal($('dup-workspace').hidden, true);
  assert.equal(closed, 0);

  // Verify manager.js wiring: Back reads "← Duplicates", Escape prevents bubbling to duplicates, and returns cleanly.
  const dom = makeDOM();
  dom.$('card-editor').hidden = true;
  let dupOpts;
  let returned = [];
  let dupClosed = 0;
  const managerCtx = vm.createContext({
    document: dom.document,
    window: { addEventListener() {} },
    CSS: { escape: value => String(value) },
    Intl,
    GetCard: async id => ({ id, title: 'Tammy Weller', document: { spec: 'chara_card_v3', data: { name: 'Tammy Weller', tags: [] } }, gallery_assets: [], edit_version: 'v1' }),
    GetSimilarConcepts: async () => [],
    mountCardVersions: () => ({ load() {}, clear() {} }), mountCardConversations: () => ({ load() {}, clear() {} }), conversationsSupported: async () => false, mountTagSearch: () => ({ setLoading() {}, setCards() {}, match: () => [] }),
    mountSimilarCards: () => ({ show() {} }),
    openDuplicates: opts => { dupOpts = opts; },
    openLorebooks: () => {},
    openLorebookLink: () => {},
    hasLorebookDraft: () => false,
    renderCardPreviewMarkdown: v => v,
    estimateCardDataTokens: () => 0,
  });
  vm.runInContext(read('manager.js').replace(/^import .*;$/gm, '').replace(/void refresh\(\);\s*$/, ''), managerCtx);
  dom.$('review-duplicates').dispatch('click');
  dupOpts.onOpenCard({ id: 'card-a-123456', title: 'Tammy Weller' }, {
    returnToDuplicates: changed => { returned.push(changed); dom.$('dup-workspace').hidden = false; },
    closeDuplicates: () => { dupClosed++; },
  });
  await flush();
  assert.equal(dom.$('detail').hidden, false);
  assert.equal(dom.$('back').textContent, '← Duplicates');
  let prevented = false;
  dom.document.dispatch('keydown', { key: 'Escape', preventDefault() { prevented = true; } });
  assert.equal(prevented, true);
  assert.equal(dom.$('detail').hidden, true);
  assert.deepEqual(returned, [false]);
  assert.equal(dupClosed, 0);
});
