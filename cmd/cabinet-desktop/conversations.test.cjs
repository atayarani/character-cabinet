const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { test } = require('node:test');
const vm = require('node:vm');

const source = readFileSync(`${__dirname}/web/conversations.js`, 'utf8');
assert.doesNotMatch(source, /\.innerHTML\b/);
assert.doesNotMatch(source, /\bwindow\.confirm\b/);

function loadModule(bindings) {
  const transformed = source
    .replace(/^import\s+\{[^}]+\}\s+from\s+'[^']+';\s*$/gm, '')
    .replace(/\bexport (async )?function\b/g, '$1function');
  const nodes = new Map();
  const listeners = new Map();
  const makeNode = tag => ({
    tag: String(tag).toUpperCase(),
    children: [],
    handlers: {},
    className: '',
    textContent: '',
    value: '',
    hidden: false,
    disabled: false,
    open: false,
    returnValue: '',
    onclick: null,
    onchange: null,
    onclose: null,
    append(...items) {
      this.children.push(...items.map(i => typeof i === 'string' ? { textContent: i, children: [] } : i));
    },
    replaceChildren(...items) {
      this.children = items.map(i => typeof i === 'string' ? { textContent: i, children: [] } : i);
    },
    addEventListener(name, fn) { this.handlers[name] = fn; },
    showModal() { this.open = true; },
    close() {
      this.open = false;
      this.onclose?.();
    },
  });
  const get = id => {
    if (!nodes.has(id)) nodes.set(id, makeNode('div'));
    return nodes.get(id);
  };
  const body = { classList: { contains: () => false } };
  const ctx = {
    ...bindings,
    document: {
      body,
      createElement: makeNode,
      getElementById: get,
      addEventListener(name, fn) { listeners.set(name, fn); },
      removeEventListener(name) { listeners.delete(name); },
    },
    Promise, Map, Set, Array, Object, JSON, String, Boolean,
  };
  vm.runInNewContext(`${transformed}\nthis.__exports = { conversationsSupported, findCardMatches, mountCardConversations, openConversations };`, ctx);
  return { ...ctx.__exports, get, body, listeners };
}

const flush = () => new Promise(r => setImmediate(r));

test('findCardMatches uses header or non-user speakers and surfaces ambiguity', () => {
  const { findCardMatches } = loadModule({});
  const cards = [
    { id: 'c1', title: 'Mara', tags: ['fantasy'] },
    { id: 'c2', title: 'Mara', tags: ['modern'] },
    { id: 'c3', title: 'Rowan', tags: [] },
  ];
  const dup = findCardMatches({
    metadata: { character_name: 'mara' },
    messages: [{ speaker: 'Alex', metadata: { is_user: true } }],
  }, cards);
  assert.deepEqual(Array.from(dup.matches, c => c.id), ['c1', 'c2']);

  const speaker = findCardMatches({
    messages: [
      { speaker: 'Alex', metadata: { is_user: true } },
      { speaker: 'Narrator', metadata: { is_system: true } },
      { speaker: 'Rowan', metadata: { is_user: false } },
    ],
  }, cards);
  assert.deepEqual(Array.from(speaker.matches, c => c.id), ['c3']);

  const none = findCardMatches({ source: 'text', messages: [{ speaker: '', revisions: [{ text: 'hi' }] }] }, cards);
  assert.equal(none.matches.length, 0);
});

test('openConversations handles cancel, invalid preview, unlinked null, duplicate choice, relink, and dialog delete', async () => {
  const archive = new Map();
  let nextId = 1;
  const savedPayloads = [];
  const relinkCalls = [];
  let deleteCalls = 0;
  const cards = [
    { id: 'c1', title: 'Mara', tags: ['fantasy'] },
    { id: 'c2', title: 'Mara', tags: ['modern'] },
  ];
  const sampleDraft = {
    source: 'sillytavern',
    title: 'Harbor Chat',
    metadata: { character_name: 'Mara', chat_metadata: {} },
    messages: [{
      speaker: 'Mara',
      timestamp: '2026-11-01',
      selected: 1,
      metadata: { is_user: false, extra: { model: 'demo-model' } },
      revisions: [
        { text: 'First option', timestamp: 't1' },
        { text: 'Second option', timestamp: 't2', metadata: { extra: { api: 'openai' } } },
      ],
    }],
  };
  let previewFileResult = sampleDraft;
  let previewTextError = null;
  const bindings = {
    SupportsConversations: async () => true,
    PreviewConversationFile: async () => previewFileResult,
    PreviewConversationText: async () => {
      if (previewTextError) throw previewTextError;
      return { source: 'text', title: '', messages: [{ speaker: '', revisions: [{ text: 'plain' }] }] };
    },
    SaveConversation: async payload => {
      savedPayloads.push(payload);
      const id = `conv-${nextId++}`;
      const record = { ...payload, id };
      archive.set(id, record);
      return record;
    },
    ListConversations: async () => Array.from(archive.values(), c => ({
      id: c.id,
      title: c.title,
      card_id: c.card_id,
      source: c.source,
      message_count: c.messages.length,
      last_activity: c.messages[0]?.timestamp || '',
      models: ['demo-model'],
    })),
    GetConversation: async id => archive.get(id),
    RelinkConversation: async (id, cardId) => {
      relinkCalls.push([id, cardId]);
      const existing = archive.get(id);
      archive.set(id, { ...existing, card_id: cardId || null });
    },
    DeleteConversation: async id => {
      deleteCalls++;
      archive.delete(id);
    },
  };

  const { openConversations, get, body, listeners } = loadModule(bindings);
  get('conversation-workspace').hidden = true;
  let closed = false;
  openConversations({ getCards: () => cards, onClose: () => { closed = true; } });
  await flush();

  // Preview file shows duplicate-name choices and defaults to Unlinked.
  get('conversation-file').onclick();
  await flush();
  assert.equal(get('conversation-preview').hidden, false);
  assert.equal(get('conversation-preview-card').value, '');
  assert.match(get('conversation-match-status').textContent, /Multiple cards match/);
  assert.equal(get('conversation-match-choices').children.length, 2);

  // Cancel saves nothing.
  get('conversation-cancel').onclick();
  assert.equal(get('conversation-preview').hidden, true);
  assert.equal(archive.size, 0);
  assert.match(get('conversation-status').textContent, /canceled/);

  // Invalid text leaves archive intact and clears any prior draft.
  get('conversation-file').onclick();
  await flush();
  previewTextError = new Error('invalid');
  get('conversation-preview-text').onclick();
  await flush();
  assert.equal(get('conversation-preview').hidden, true);
  assert.equal(get('conversation-save').disabled, true);
  assert.equal(archive.size, 0);
  previewTextError = null;

  // Unlinked save sends card_id: null (not "").
  get('conversation-preview-text').onclick();
  await flush();
  get('conversation-preview-title-input').value = 'Standalone note';
  get('conversation-save').onclick();
  await flush();
  assert.equal(savedPayloads[0].card_id, null);
  assert.equal(savedPayloads[0].title, 'Standalone note');

  // Duplicate-name choice links the exact selected card.
  get('conversation-file').onclick();
  await flush();
  get('conversation-match-choices').children[1].handlers.click();
  assert.equal(get('conversation-preview-card').value, 'c2');
  get('conversation-save').onclick();
  await flush();
  assert.equal(savedPayloads[1].card_id, 'c2');

  // Open from saved list, relink to c1, and verify delete dialog cancel/confirm.
  get('conversation-list').children[1].children[0].handlers.click();
  await flush();
  assert.equal(get('conversation-view').hidden, false);
  assert.equal(get('conversation-view-card').value, 'c2');
  get('conversation-view-card').value = 'c1';
  get('conversation-relink').onclick();
  await flush();
  assert.deepEqual(relinkCalls, [['conv-2', 'c1']]);

  // Read-only mode disables mutating actions.
  body.classList.contains = cls => cls === 'read-only';
  listeners.get('librarymode')();
  assert.equal(get('conversation-save').disabled, true);
  assert.equal(get('conversation-relink').disabled, true);
  assert.equal(get('conversation-delete').disabled, true);
  body.classList.contains = () => false;
  listeners.get('librarymode')();

  // Delete dialog cancel keeps conversation.
  get('conversation-delete').onclick();
  assert.equal(get('conversation-delete-dialog').open, true);
  get('conversation-delete-dialog').returnValue = 'cancel';
  get('conversation-delete-dialog').close();
  await flush();
  assert.equal(deleteCalls, 0);
  assert.equal(archive.size, 2);

  // Delete dialog confirm deletes conversation.
  get('conversation-delete').onclick();
  get('conversation-delete-dialog').returnValue = 'delete';
  get('conversation-delete-dialog').close();
  await flush();
  assert.equal(deleteCalls, 1);
  assert.equal(archive.size, 1);
  assert.equal(get('conversation-view').hidden, true);

  get('conversation-back').onclick();
  assert.equal(closed, true);
});

test('mountCardConversations hides when unsupported and lists only matching card chats', async () => {
  let supported = false;
  let opened;
  const bindings = {
    SupportsConversations: async () => supported,
    ListConversations: async () => [
      { id: 'v1', title: 'Chat A', card_id: 'c1', message_count: 3, last_activity: '2026-11-01', models: ['m1'] },
      { id: 'v2', title: 'Chat B', card_id: 'c2', message_count: 1 },
    ],
  };
  const { mountCardConversations, get } = loadModule(bindings);
  const ui = mountCardConversations({
    onOpenConversation: (card, id) => { opened = [card.id, id]; },
    onOpenWorkspace: () => {},
  });
  await ui.load({ id: 'c1' });
  assert.equal(get('card-conversations').hidden, true);

  supported = true;
  await ui.load({ id: 'c1' });
  assert.equal(get('card-conversations').hidden, false);
  assert.equal(get('card-conversations-summary').textContent, 'Conversations (1)');
  assert.equal(get('card-conversations-list').children.length, 1);
  const row = get('card-conversations-list').children[0];
  assert.match(row.children[0].children[1].textContent, /3 messages.*2026-11-01.*m1/);
  row.children[1].handlers.click();
  assert.deepEqual(opened, ['c1', 'v1']);
});
