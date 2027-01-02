import { DeleteConversation, GetConversation, ListConversations, PreviewConversationText, RelinkConversation, SaveConversation, SupportsConversations } from './bindings/github.com/atayarani/character-cabinet/internal/desktop/library.js';
import { PreviewConversationFile } from './bindings/github.com/atayarani/character-cabinet/cmd/cabinet-desktop/fileimporter.js';

const $ = id => document.getElementById(id);
const node = (tag, text, className) => {
  const result = document.createElement(tag);
  if (className) result.className = className;
  if (text !== undefined) result.textContent = text;
  return result;
};
const shortID = id => id && id.length > 12 ? `${id.slice(0, 8)}…` : id;
const cardLabel = card => {
  const tags = Array.isArray(card.tags) && card.tags.length ? ` · ${card.tags.slice(0, 3).join(', ')}` : '';
  return `${card.title || 'Untitled'} (${shortID(card.id)}${tags})`;
};
const messageCountText = count => `${count} ${count === 1 ? 'message' : 'messages'}`;
const textField = value => typeof value === 'string' ? value.trim() : '';

export async function conversationsSupported() {
  try {
    return Boolean(await SupportsConversations());
  } catch {
    return false;
  }
}

export function findCardMatches(conversation, cards) {
  const names = [];
  const headerName = textField(conversation?.metadata?.character_name);
  if (headerName) {
    names.push(headerName);
  } else {
    const seen = new Set();
    for (const msg of conversation?.messages || []) {
      const speaker = textField(msg?.speaker);
      if (!speaker || msg?.metadata?.is_user === true || msg?.metadata?.is_system === true) continue;
      const key = speaker.toLowerCase();
      if (!seen.has(key)) {
        seen.add(key);
        names.push(speaker);
      }
    }
  }
  const wanted = new Set(names.map(name => name.toLowerCase()));
  const matches = wanted.size
    ? (cards || []).filter(card => typeof card?.title === 'string' && wanted.has(card.title.trim().toLowerCase()))
    : [];
  return { names, matches };
}

function generationFacts(metadata) {
  if (!metadata || typeof metadata !== 'object') return [];
  const extra = metadata.extra && typeof metadata.extra === 'object' ? metadata.extra : {};
  const facts = [];
  const api = textField(extra.api) || textField(metadata.api);
  const model = textField(extra.model) || textField(metadata.model);
  const started = textField(metadata.gen_started);
  const finished = textField(metadata.gen_finished);
  if (api) facts.push(`API: ${api}`);
  if (model) facts.push(`Model: ${model}`);
  if (started) facts.push(`Started: ${started}`);
  if (finished) facts.push(`Finished: ${finished}`);
  return facts;
}

function summaryDetails(item, cards, includeCard) {
  const parts = [];
  if (includeCard) {
    if (item.card_id) {
      const match = (cards || []).find(card => card.id === item.card_id);
      parts.push(match ? `${match.title || 'Untitled'}` : `Unknown card (${shortID(item.card_id)})`);
    } else {
      parts.push('Unlinked');
    }
  }
  parts.push(messageCountText(item.message_count || 0));
  if (item.last_activity) parts.push(`Last activity: ${item.last_activity}`);
  if (Array.isArray(item.models) && item.models.length) parts.push(`Model: ${item.models.join(', ')}`);
  return parts.join(' · ');
}

function makeMetadata(label, metadata) {
  if (metadata == null) return null;
  const details = node('details', undefined, 'conversation-meta-details');
  details.append(node('summary', label), node('pre', JSON.stringify(metadata, null, 2)));
  return details;
}

function renderConversation(target, conversation) {
  const items = [node('h3', conversation.title || 'Untitled conversation')];
  const headerFacts = [];
  if (conversation.source) headerFacts.push(`Source: ${conversation.source}`);
  const characterName = textField(conversation.metadata?.character_name);
  const userName = textField(conversation.metadata?.user_name);
  const createDate = textField(conversation.metadata?.create_date);
  if (characterName) headerFacts.push(`Character: ${characterName}`);
  if (userName) headerFacts.push(`User: ${userName}`);
  if (createDate) headerFacts.push(`Created: ${createDate}`);
  if (headerFacts.length) items.push(node('p', headerFacts.join(' · '), 'conversation-meta'));
  const headerMeta = makeMetadata('Conversation metadata', conversation.metadata);
  if (headerMeta) items.push(headerMeta);
  for (const [index, msg] of (conversation.messages || []).entries()) {
    const section = node('section', undefined, 'conversation-message');
    const role = msg.metadata?.is_user === true ? ' (user)' : msg.metadata?.is_system === true ? ' (system)' : '';
    section.append(node('h4', `${index + 1}. ${msg.speaker || 'Unknown speaker'}${role}`));
    const metaParts = [];
    if (msg.timestamp != null && msg.timestamp !== '') metaParts.push(`Timestamp: ${msg.timestamp}`);
    metaParts.push(...generationFacts(msg.metadata));
    if (metaParts.length) section.append(node('p', metaParts.join(' · '), 'conversation-meta'));
    const revisions = msg.revisions || [];
    for (const [revisionIndex, revision] of revisions.entries()) {
      const selected = revisionIndex === msg.selected;
      if (revisions.length > 1 || selected) {
        section.append(node('h5', `Alternative ${revisionIndex + 1}${selected ? ' (selected)' : ''}`));
      }
      const revMeta = [];
      if (revision.timestamp != null && revision.timestamp !== '') revMeta.push(`Timestamp: ${revision.timestamp}`);
      revMeta.push(...generationFacts(revision.metadata));
      if (revMeta.length) section.append(node('p', revMeta.join(' · '), 'conversation-meta'));
      section.append(node('pre', revision.text || ''));
      const revDetails = makeMetadata(`Alternative ${revisionIndex + 1} metadata`, revision.metadata);
      if (revDetails) section.append(revDetails);
    }
    const msgDetails = makeMetadata('Message metadata', msg.metadata);
    if (msgDetails) section.append(msgDetails);
    items.push(section);
  }
  target.replaceChildren(...items);
}

export function mountCardConversations({ onOpenConversation, onOpenWorkspace }) {
  const section = $('card-conversations');
  const summary = $('card-conversations-summary');
  const status = $('card-conversations-status');
  const list = $('card-conversations-list');
  const openBtn = $('card-conversations-open');
  let generation = 0;

  function clear() {
    ++generation;
    section.hidden = true;
    status.hidden = true;
    status.textContent = '';
    summary.textContent = 'Conversations';
    list.replaceChildren();
    openBtn.onclick = null;
  }

  async function load(card, isCurrent = () => true) {
    const seq = ++generation;
    const stillCurrent = () => seq === generation && isCurrent();
    if (!card?.id || !(await conversationsSupported())) {
      if (stillCurrent()) clear();
      return;
    }
    if (!stillCurrent()) return;
    section.hidden = false;
    summary.textContent = 'Conversations';
    status.hidden = false;
    status.textContent = 'Loading conversations…';
    list.replaceChildren();
    openBtn.onclick = () => onOpenWorkspace(card);
    try {
      const all = await ListConversations();
      if (!stillCurrent()) return;
      const items = (all || []).filter(item => item.card_id === card.id);
      summary.textContent = items.length ? `Conversations (${items.length})` : 'Conversations';
      if (!items.length) {
        status.hidden = false;
        status.textContent = 'No linked conversations yet.';
        return;
      }
      status.hidden = true;
      status.textContent = '';
      list.replaceChildren(...items.map(item => {
        const li = node('li', undefined, 'version-item');
        const info = node('div', undefined, 'version-item-main');
        info.append(
          node('strong', item.title || 'Untitled conversation'),
          node('span', summaryDetails(item, [], false), 'conversation-meta'),
        );
        const button = node('button', 'Open', 'ccm-btn ccm-btn--secondary');
        button.type = 'button';
        button.addEventListener('click', () => onOpenConversation(card, item.id));
        li.append(info, button);
        return li;
      }));
    } catch {
      if (!stillCurrent()) return;
      status.hidden = false;
      status.textContent = 'Could not load conversations.';
    }
  }

  return { clear, load };
}

export function openConversations({ cards = [], getCards = () => cards, initialConversationId = '', backLabel = '← Cards', onClose }) {
  const workspace = $('conversation-workspace');
  if (!workspace.hidden) return;
  const currentCards = () => getCards() || [];
  const status = $('conversation-status');
  const preview = $('conversation-preview');
  const previewTitle = $('conversation-preview-title-input');
  const matchStatus = $('conversation-match-status');
  const matchChoices = $('conversation-match-choices');
  const view = $('conversation-view');
  const previewCard = $('conversation-preview-card');
  const viewCard = $('conversation-view-card');
  const save = $('conversation-save');
  const cancel = $('conversation-cancel');
  const relink = $('conversation-relink');
  const remove = $('conversation-delete');
  const deleteDialog = $('conversation-delete-dialog');
  const deleteTitle = $('conversation-delete-title');
  const back = $('conversation-back');
  let draft = null, current = null, busy = false, active = true;
  let previewSeq = 0, viewSeq = 0, listSeq = 0;
  const readOnly = () => document.body.classList.contains('read-only');
  const controls = () => {
    save.disabled = busy || readOnly() || !draft;
    cancel.disabled = busy || !draft;
    relink.disabled = remove.disabled = busy || readOnly() || !current;
  };
  const message = text => { status.textContent = text; };
  const populateCards = (select, selected) => {
    const items = currentCards();
    const entries = [node('option', 'Unlinked')];
    entries[0].value = '';
    for (const card of items) {
      const option = node('option', cardLabel(card));
      option.value = card.id;
      entries.push(option);
    }
    if (selected && !items.some(card => card.id === selected)) {
      const option = node('option', `Unknown card (${selected})`);
      option.value = selected;
      entries.push(option);
    }
    select.replaceChildren(...entries);
    select.value = selected || '';
  };
  const renderMatchGuidance = conversation => {
    const { names, matches } = findCardMatches(conversation, currentCards());
    const choices = [];
    if (!matches.length) {
      matchStatus.textContent = 'No matching card found. Choose a card or save unlinked.';
    } else if (matches.length === 1) {
      const card = matches[0];
      matchStatus.textContent = `Possible match by name: ${cardLabel(card)}. Confirm this link or save unlinked.`;
      const button = node('button', `Use ${card.title || 'Untitled'}`, 'ccm-btn ccm-btn--secondary');
      button.type = 'button';
      button.addEventListener('click', () => {
        previewCard.value = card.id;
        matchStatus.textContent = `Selected ${cardLabel(card)}. Save to link this conversation.`;
      });
      choices.push(button);
    } else {
      const label = names.length === 1 ? `“${names[0]}”` : 'this conversation';
      matchStatus.textContent = `Multiple cards match ${label}. Choose one below or save unlinked.`;
      for (const card of matches) {
        const button = node('button', `Use ${cardLabel(card)}`, 'ccm-btn ccm-btn--secondary');
        button.type = 'button';
        button.addEventListener('click', () => {
          previewCard.value = card.id;
          matchStatus.textContent = `Selected ${cardLabel(card)}. Save to link this conversation.`;
        });
        choices.push(button);
      }
    }
    matchChoices.replaceChildren(...choices);
  };
  const clearPreview = () => {
    draft = null;
    preview.hidden = true;
    previewTitle.value = '';
    matchStatus.textContent = '';
    matchChoices.replaceChildren();
    $('conversation-preview-body').replaceChildren();
  };
  async function loadList() {
    const seq = ++listSeq;
    try {
      const list = await ListConversations();
      if (!active || seq !== listSeq) return;
      const items = currentCards();
      $('conversation-list').replaceChildren(...(list || []).map(item => {
        const li = node('li');
        const button = node('button', `${item.title || 'Untitled conversation'} · ${summaryDetails(item, items, true)}`, 'ccm-btn ccm-btn--secondary');
        button.type = 'button';
        button.addEventListener('click', () => void open(item.id));
        li.append(button);
        return li;
      }));
    } catch {
      if (active && seq === listSeq) message('Could not load conversations.');
    }
  }
  async function open(id) {
    const seq = ++viewSeq;
    current = null;
    view.hidden = true;
    controls();
    message('Loading conversation…');
    try {
      const result = await GetConversation(id);
      if (!active || seq !== viewSeq) return;
      current = result;
      renderConversation($('conversation-view-body'), result);
      populateCards(viewCard, result.card_id);
      view.hidden = false;
      message('');
    } catch {
      if (active && seq === viewSeq) message('Could not load the conversation.');
    }
    controls();
  }
  async function makePreview(action) {
    const seq = ++previewSeq;
    message('Preparing preview…');
    try {
      const result = await action();
      if (!active || seq !== previewSeq) return;
      if (result == null) {
        clearPreview();
        message('Preview canceled. Nothing was saved.');
        controls();
        return;
      }
      draft = result;
      previewTitle.value = result.title || '';
      renderConversation($('conversation-preview-body'), result);
      populateCards(previewCard, result.card_id || '');
      renderMatchGuidance(result);
      preview.hidden = false;
      message('Preview ready. Save to add this conversation to the library.');
    } catch {
      if (active && seq === previewSeq) {
        clearPreview();
        message('Could not preview the conversation. Check that it is valid JSONL or plain text. Nothing changed.');
      }
    }
    controls();
  }
  async function write(action, success, failure) {
    if (busy || readOnly()) return;
    busy = true;
    controls();
    try {
      await action();
      if (!active) return;
      message(success);
      await loadList();
    } catch {
      if (active) message(failure);
    } finally {
      busy = false;
      if (active) controls();
    }
  }
  previewCard.onchange = () => {
    if (!draft) return;
    if (!previewCard.value) {
      renderMatchGuidance(draft);
      return;
    }
    const chosen = currentCards().find(card => card.id === previewCard.value);
    matchStatus.textContent = chosen
      ? `Selected ${cardLabel(chosen)}. Save to link this conversation.`
      : 'Selected a card. Save to link this conversation.';
  };
  $('conversation-file').onclick = () => void makePreview(() => PreviewConversationFile());
  $('conversation-preview-text').onclick = () => void makePreview(() => PreviewConversationText($('conversation-text').value));
  cancel.onclick = () => {
    ++previewSeq;
    clearPreview();
    message('Preview canceled. Nothing was saved.');
    controls();
  };
  save.onclick = () => {
    if (!draft) return;
    const savedDraft = draft;
    const cardID = previewCard.value || null;
    const title = previewTitle.value.trim();
    void write(async () => {
      await SaveConversation({ ...savedDraft, title, card_id: cardID });
      if (draft === savedDraft) {
        clearPreview();
        $('conversation-text').value = '';
      }
    }, 'Conversation saved.', 'Could not save the conversation.');
  };
  relink.onclick = () => {
    if (!current) return;
    const selected = current;
    const cardID = viewCard.value;
    void write(async () => {
      await RelinkConversation(selected.id, cardID);
      if (current === selected) current = { ...selected, card_id: cardID || null };
    }, 'Link saved.', 'Could not save the link.');
  };
  remove.onclick = () => {
    if (!current || busy || readOnly() || deleteDialog.open) return;
    deleteTitle.textContent = `Delete “${current.title || 'Untitled conversation'}”?`;
    deleteDialog.returnValue = '';
    deleteDialog.showModal();
  };
  deleteDialog.onclose = () => {
    if (deleteDialog.returnValue !== 'delete' || !current || busy || readOnly()) return;
    const selected = current;
    void write(async () => {
      await DeleteConversation(selected.id);
      if (current === selected) { ++viewSeq; current = null; view.hidden = true; }
    }, 'Conversation deleted.', 'Could not delete the conversation.');
  };
  const modeChanged = () => controls();
  document.addEventListener('librarymode', modeChanged);
  back.textContent = backLabel;
  back.onclick = () => {
    active = false;
    ++previewSeq; ++viewSeq; ++listSeq;
    document.removeEventListener('librarymode', modeChanged);
    deleteDialog.onclose = null;
    workspace.hidden = true;
    onClose();
  };
  clearPreview();
  view.hidden = true;
  $('conversation-list').replaceChildren();
  $('conversation-text').value = '';
  workspace.hidden = false;
  controls();
  message('');
  void loadList();
  if (initialConversationId) void open(initialConversationId);
}
