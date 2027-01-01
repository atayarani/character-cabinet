import { ApplyCardVersion, GetCardVersion, GetLorebook, ListCardVersions, SupportsCardVersions } from './bindings/github.com/atayarani/character-cabinet/internal/desktop/library.js';

const fieldLabels = {
  name: 'Name',
  char_name: 'Name',
  description: 'Description',
  char_persona: 'Description',
  personality: 'Personality',
  scenario: 'Scenario',
  world_scenario: 'Scenario',
  first_mes: 'First message',
  char_greeting: 'First message',
  alternate_greetings: 'Alternate greetings',
  mes_example: 'Example messages',
  example_dialogue: 'Example messages',
  tags: 'Tags',
  creator_notes: 'Creator notes',
  creator: 'Creator',
  character_version: 'Card version',
  system_prompt: 'System prompt',
  post_history_instructions: 'Post-history instructions',
  extensions: 'Extensions',
};
const fieldOrder = [
  'name', 'description', 'personality', 'scenario', 'first_mes', 'alternate_greetings',
  'mes_example', 'tags', 'creator_notes', 'creator', 'character_version',
  'system_prompt', 'post_history_instructions', 'extensions',
];
const fieldAliases = {
  name: 'char_name', description: 'char_persona', scenario: 'world_scenario',
  first_mes: 'char_greeting', mes_example: 'example_dialogue',
};

const cardData = doc => doc && typeof doc === 'object' ? (doc.data && typeof doc.data === 'object' ? doc.data : doc) : {};
const element = (tag, className, text) => {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
};
const errorText = error => error?.message || String(error);

export function canonicalValue(value) {
  if (value === undefined) return 'null';
  if (Array.isArray(value)) return `[${value.map(canonicalValue).join(',')}]`;
  if (value && typeof value === 'object') {
    return `{${Object.keys(value).sort().map(key => `${JSON.stringify(key)}:${canonicalValue(value[key])}`).join(',')}}`;
  }
  return JSON.stringify(value);
}

function readField(data, key) {
  if (key in data) return data[key];
  const alias = fieldAliases[key];
  if (alias && alias in data) return data[alias];
  return undefined;
}

export function diffCardFields(versionDoc, workingDoc, baselineDoc = null) {
  const versionData = cardData(versionDoc);
  const workingData = cardData(workingDoc);
  const baselineData = baselineDoc ? cardData(baselineDoc) : null;
  const aliasSet = new Set(Object.values(fieldAliases));
  const keys = [...fieldOrder];
  const seen = new Set([...fieldOrder, ...aliasSet, 'character_book']);
  for (const source of [versionData, workingData, baselineData]) {
    if (!source) continue;
    for (const key of Object.keys(source)) {
      if (!seen.has(key)) {
        seen.add(key);
        keys.push(key);
      }
    }
  }
  const diffs = [];
  for (const key of keys) {
    const vVal = readField(versionData, key);
    const wVal = readField(workingData, key);
    const bVal = baselineData ? readField(baselineData, key) : undefined;
    const vCanon = canonicalValue(vVal);
    const wCanon = canonicalValue(wVal);
    const localEdit = Boolean(baselineData && canonicalValue(bVal) !== wCanon);
    const upstreamChange = Boolean(baselineData && canonicalValue(bVal) !== vCanon);
    if (vCanon === wCanon && !localEdit) continue;
    diffs.push({
      key,
      label: fieldLabels[key] || key,
      versionValue: formatFieldValue(vVal),
      workingValue: formatFieldValue(wVal),
      changedBetweenVersionAndWorking: vCanon !== wCanon,
      localEdit,
      upstreamChange,
    });
  }
  return diffs;
}

function formatFieldValue(value) {
  if (value === undefined || value === null || value === '') return '(empty)';
  if (typeof value === 'string') return value;
  if (Array.isArray(value) && value.every(item => typeof item === 'string')) {
    return value.map((item, i) => `${i + 1}. ${item}`).join('\n') || '(empty)';
  }
  return JSON.stringify(value, null, 2);
}

// Limit the comparison matrix; large changes use a single highlighted region instead.
export function diffText(version, working) {
  const tokenize = text => text.match(/[\p{L}\p{N}_]+|\s+|[^\p{L}\p{N}_\s]/gu) || [];
  const a = tokenize(version), b = tokenize(working);
  let start = 0, endA = a.length, endB = b.length;
  while (start < endA && start < endB && a[start] === b[start]) start++;
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) { endA--; endB--; }
  const left = [], right = [];
  const add = (list, text, changed) => {
    if (!text) return;
    const last = list[list.length - 1];
    if (last && last.changed === changed) last.text += text;
    else list.push({ text, changed });
  };
  add(left, a.slice(0, start).join(''), false);
  add(right, b.slice(0, start).join(''), false);
  const rows = endA - start, cols = endB - start;
  const limited = (rows + 1) * (cols + 1) > 1000000;
  if (limited) {
    add(left, a.slice(start, endA).join(''), true);
    add(right, b.slice(start, endB).join(''), true);
  } else {
    const width = cols + 1;
    const matrix = new Uint32Array((rows + 1) * width);
    for (let i = rows - 1; i >= 0; i--) {
      for (let j = cols - 1; j >= 0; j--) {
        matrix[i * width + j] = a[start + i] === b[start + j]
          ? matrix[(i + 1) * width + j + 1] + 1
          : Math.max(matrix[(i + 1) * width + j], matrix[i * width + j + 1]);
      }
    }
    let i = 0, j = 0;
    while (i < rows || j < cols) {
      if (i < rows && j < cols && a[start + i] === b[start + j]) {
        add(left, a[start + i++], false); add(right, b[start + j++], false);
      } else if (j === cols || (i < rows && matrix[(i + 1) * width + j] >= matrix[i * width + j + 1])) {
        add(left, a[start + i++], true);
      } else {
        add(right, b[start + j++], true);
      }
    }
  }
  add(left, a.slice(endA).join(''), false);
  add(right, b.slice(endB).join(''), false);
  return { left, right, limited };
}

function comparisonTexts(version, working) {
  const diff = diffText(version, working);
  const render = (parts, side) => {
    const pre = element('pre', 'version-diff-text');
    for (const part of parts) {
      pre.append(element('span', part.changed ? `version-diff-highlight version-diff-highlight--${side}` : '', part.text));
    }
    return pre;
  };
  return { left: render(diff.left, 'version'), right: render(diff.right, 'working'), limited: diff.limited };
}

function lorebookEntries(book) {
  if (!book || typeof book !== 'object') return [];
  const raw = book.entries;
  if (Array.isArray(raw)) return raw.map((entry, index) => ({ entry, fallbackKey: `idx:${index}` }));
  if (raw && typeof raw === 'object') return Object.entries(raw).map(([key, entry]) => ({ entry, fallbackKey: `key:${key}` }));
  return [];
}

function entryIdentity(item, used) {
  const { entry, fallbackKey } = item;
  let base = fallbackKey;
  if (entry && typeof entry === 'object') {
    if (entry.id !== undefined && entry.id !== null && String(entry.id) !== '') base = `id:${entry.id}`;
    else if (entry.uid !== undefined && entry.uid !== null && String(entry.uid) !== '') base = `uid:${entry.uid}`;
    else {
      const keys = entry.keys ?? entry.key;
      const name = typeof entry.name === 'string' ? entry.name.trim() : (typeof entry.comment === 'string' ? entry.comment.trim() : '');
      if (name || Array.isArray(keys)) base = `sig:${name}:${canonicalValue(Array.isArray(keys) ? [...keys].sort() : keys)}`;
    }
  }
  const count = (used.get(base) || 0) + 1;
  used.set(base, count);
  return count === 1 ? base : `${base}#${count}`;
}

function entryLabel(entry, id) {
  if (entry && typeof entry === 'object') {
    if (typeof entry.name === 'string' && entry.name.trim()) return entry.name.trim();
    if (typeof entry.comment === 'string' && entry.comment.trim()) return entry.comment.trim();
    const keys = Array.isArray(entry.keys) ? entry.keys : (Array.isArray(entry.key) ? entry.key : []);
    if (keys.length) return keys.slice(0, 3).join(', ');
  }
  return id;
}

export function diffLorebook(versionBook, workingBook) {
  const vMap = new Map();
  const wMap = new Map();
  const vUsed = new Map();
  const wUsed = new Map();
  for (const item of lorebookEntries(versionBook)) {
    const id = entryIdentity(item, vUsed);
    vMap.set(id, item.entry);
  }
  for (const item of lorebookEntries(workingBook)) {
    const id = entryIdentity(item, wUsed);
    wMap.set(id, item.entry);
  }
  const added = [];
  const removed = [];
  const changed = [];
  for (const [id, vEntry] of vMap) {
    if (!wMap.has(id)) {
      added.push({ label: entryLabel(vEntry, id), versionText: formatFieldValue(vEntry) });
    } else {
      const wEntry = wMap.get(id);
      if (canonicalValue(vEntry) !== canonicalValue(wEntry)) {
        changed.push({ label: entryLabel(vEntry, id), versionText: formatFieldValue(vEntry), workingText: formatFieldValue(wEntry) });
      }
    }
  }
  for (const [id, wEntry] of wMap) {
    if (!vMap.has(id)) {
      removed.push({ label: entryLabel(wEntry, id), workingText: formatFieldValue(wEntry) });
    }
  }
  return { added, removed, changed, hasChanges: added.length > 0 || removed.length > 0 || changed.length > 0 };
}

export function formatChangedFields(fields) {
  if (!Array.isArray(fields) || !fields.length) return '';
  const text = `${fields.join(', ')} changed`;
  return text[0].toUpperCase() + text.slice(1);
}

function isStaleError(error) {
  return /\b409\b/.test(errorText(error));
}

export function mountCardVersions({ onApplied, date, artwork }) {
  const section = document.getElementById('card-versions');
  const summaryNode = document.getElementById('card-versions-summary');
  const statusNode = document.getElementById('card-versions-status');
  const listNode = document.getElementById('card-versions-list');
  const compareDialog = document.getElementById('version-compare-dialog');
  const compareTitle = document.getElementById('version-compare-title');
  const compareStatus = document.getElementById('version-compare-status');
  const compareBody = document.getElementById('version-compare-body');
  const compareApply = document.getElementById('version-compare-apply');
  const applyDialog = document.getElementById('version-apply-dialog');
  const applyForm = document.getElementById('version-apply-form');
  const applyTitle = document.getElementById('version-apply-title');
  const applyStatus = document.getElementById('version-apply-status');
  const applyContent = document.getElementById('version-apply-content');
  const applyCover = document.getElementById('version-apply-cover');
  const applyLorebook = document.getElementById('version-apply-lorebook');
  const applyContentNote = document.getElementById('version-apply-content-note');
  const applyCoverNote = document.getElementById('version-apply-cover-note');
  const applyLorebookNote = document.getElementById('version-apply-lorebook-note');
  const applySubmit = document.getElementById('version-apply-submit');

  let loadSeq = 0;
  let compareSeq = 0;
  let activeCard = null;
  let activeList = null;
  let applyTarget = null;
  let applying = false;

  function clear() {
    ++loadSeq;
    ++compareSeq;
    activeCard = null;
    activeList = null;
    applyTarget = null;
    section.open = false;
    section.hidden = true;
    statusNode.hidden = true;
    listNode.replaceChildren();
    if (compareDialog?.open) compareDialog.close();
    if (applyDialog?.open) applyDialog.close();
  }

  function actionLabel(entry, list) {
    if (entry.kind === 'checkpoint') return 'Restore';
    if (list.applied_version == null || entry.version > list.applied_version) return 'Apply update';
    return 'Restore';
  }

  function versionBadge(entry, list, firstUpstream) {
    if (entry.kind === 'checkpoint') return 'Local checkpoint';
    const tags = [];
    if (entry.version === list.latest_upstream_version) tags.push('Latest upstream');
    if (entry.version === list.applied_version) tags.push('Applied');
    if (!tags.length && entry.version === firstUpstream) tags.push('Original import');
    if (!tags.length) tags.push('Saved upstream');
    return tags.join(' · ');
  }

  async function workingLorebook(card) {
    if (!card?.lorebook?.id || !card?.lorebook?.revision) return null;
    const book = await GetLorebook(card.lorebook.id, card.lorebook.revision);
    return book.document ?? null;
  }

  function syncApplySubmit() {
    applySubmit.disabled = applying || (!applyContent.checked && !applyCover.checked && !applyLorebook.checked);
  }

  for (const checkbox of [applyContent, applyCover, applyLorebook]) {
    checkbox.addEventListener('change', syncApplySubmit);
  }

  async function openCompare(entry) {
    if (!activeCard || !activeList) return;
    const card = activeCard;
    const list = activeList;
    const seq = ++compareSeq;
    const label = actionLabel(entry, list);
    compareTitle.textContent = `Compare v${entry.version} with working copy`;
    compareStatus.classList.remove('is-error');
    compareStatus.textContent = 'Loading version snapshot…';
    compareStatus.hidden = false;
    compareBody.replaceChildren();
    compareApply.hidden = entry.version === list.applied_version;
    compareApply.textContent = label;
    compareApply.onclick = () => {
      void openApply(entry);
    };
    if (!compareDialog.open) compareDialog.showModal();
    try {
      const needsBaseline = list.applied_version != null && list.applied_version !== entry.version;
      const [snapshot, workingBook, baseline] = await Promise.all([
        GetCardVersion(card.id, entry.version),
        workingLorebook(card),
        needsBaseline ? GetCardVersion(card.id, list.applied_version) : null,
      ]);
      if (seq !== compareSeq || card !== activeCard) return;
      compareStatus.hidden = true;
      renderComparison(card, snapshot, workingBook, baseline);
      compareApply.onclick = () => {
        void openApply(entry, snapshot);
      };
    } catch (error) {
      if (seq !== compareSeq) return;
      compareStatus.classList.add('is-error');
      compareStatus.textContent = `Could not load v${entry.version}. ${errorText(error)}`;
      compareStatus.hidden = false;
    }
  }

  function artCard(label, asset, title) {
    const box = element('div', 'version-art-card');
    box.append(element('h4', '', label), artwork(asset, title, false));
    box.append(element('span', 'version-date', asset ? `SHA-256 ${asset.slice(0, 12)}…` : 'No cover artwork'));
    return box;
  }

  function renderComparison(card, snapshot, workingBook, baseline) {
    const nodes = [];
    const coverChanged = snapshot.differences.cover;
    const localCoverEdit = Boolean(baseline?.differences.cover);
    if (coverChanged || localCoverEdit) {
      const artSection = element('section', 'version-compare-section');
      const head = element('div', 'version-compare-head');
      head.append(element('h3', '', 'Cover artwork'));
      if (localCoverEdit) head.append(element('span', 'version-tag version-tag--local', 'Local edit'));
      if (coverChanged) head.append(element('span', 'version-tag', 'Changed'));
      const grid = element('div', 'version-compare-grid');
      grid.append(
        artCard(`Version ${snapshot.version}`, snapshot.cover_asset, card.title),
        artCard('Working copy', card.cover_asset, card.title),
      );
      artSection.append(head, grid);
      nodes.push(artSection);
    }

    const fieldDiffs = diffCardFields(snapshot.document, card.document, baseline?.document || null);
    const fieldsSection = element('section', 'version-compare-section');
    fieldsSection.append(element('h3', '', 'Character fields'));
    if (!fieldDiffs.length) {
      fieldsSection.append(element('p', 'editor-hint', 'All character fields match the working copy.'));
    } else {
      for (const diff of fieldDiffs) {
        const block = element('div', 'version-diff-card');
        const head = element('div', 'version-compare-head');
        head.append(element('h4', '', diff.label));
        if (diff.localEdit) head.append(element('span', 'version-tag version-tag--local', 'Local edit'));
        if (diff.upstreamChange) head.append(element('span', 'version-tag', 'Upstream change'));
        const grid = element('div', 'version-compare-grid');
        const texts = comparisonTexts(diff.versionValue, diff.workingValue);
        const left = element('div', 'version-diff-pane');
        left.append(element('span', 'version-diff-label', `Version ${snapshot.version}`), texts.left);
        const right = element('div', 'version-diff-pane');
        right.append(element('span', 'version-diff-label', 'Working copy'), texts.right);
        grid.append(left, right);
        block.append(head, grid);
        if (texts.limited) block.append(element('p', 'editor-hint', 'This large change is highlighted as one region.'));
        fieldsSection.append(block);
      }
    }
    nodes.push(fieldsSection);

    const bookDiff = diffLorebook(snapshot.lorebook || null, workingBook);
    const localBookEdit = Boolean(baseline?.differences.lorebook);
    const bookSection = element('section', 'version-compare-section');
    const bookHead = element('div', 'version-compare-head');
    bookHead.append(element('h3', '', 'Lorebook entries'));
    if (localBookEdit) bookHead.append(element('span', 'version-tag version-tag--local', 'Local edit'));
    bookSection.append(bookHead);
    if (!bookDiff.hasChanges) {
      bookSection.append(element('p', 'editor-hint', 'Lorebook entries match the working copy.'));
    } else {
      for (const item of bookDiff.added) {
        const block = element('div', 'version-diff-card');
        block.append(element('h4', '', `Added in v${snapshot.version}: ${item.label}`), element('pre', 'version-diff-text', item.versionText));
        bookSection.append(block);
      }
      for (const item of bookDiff.removed) {
        const block = element('div', 'version-diff-card');
        block.append(element('h4', '', `Only in working copy: ${item.label}`), element('pre', 'version-diff-text', item.workingText));
        bookSection.append(block);
      }
      for (const item of bookDiff.changed) {
        const block = element('div', 'version-diff-card');
        block.append(element('h4', '', `Changed: ${item.label}`));
        const grid = element('div', 'version-compare-grid');
        const texts = comparisonTexts(item.versionText, item.workingText);
        const left = element('div', 'version-diff-pane');
        left.append(element('span', 'version-diff-label', `Version ${snapshot.version}`), texts.left);
        const right = element('div', 'version-diff-pane');
        right.append(element('span', 'version-diff-label', 'Working copy'), texts.right);
        grid.append(left, right);
        block.append(grid);
        if (texts.limited) block.append(element('p', 'editor-hint', 'This large change is highlighted as one region.'));
        bookSection.append(block);
      }
    }
    nodes.push(bookSection);
    compareBody.replaceChildren(...nodes);
  }

  async function openApply(entry, cachedSnapshot = null) {
    if (!activeCard || !activeList || applying) return;
    const card = activeCard;
    const list = activeList;
    const label = actionLabel(entry, list);
    applyTitle.textContent = `${label === 'Restore' ? 'Restore' : 'Apply'} version ${entry.version}`;
    applySubmit.textContent = label;
    applyStatus.classList.remove('is-error');
    applyStatus.textContent = 'Checking changes…';
    applyStatus.hidden = false;
    applyContent.checked = applyCover.checked = applyLorebook.checked = true;
    applyContentNote.textContent = applyCoverNote.textContent = applyLorebookNote.textContent = '';
    applySubmit.disabled = true;
    applyTarget = null;
    if (!applyDialog.open) applyDialog.showModal();
    try {
      const snapshot = cachedSnapshot || await GetCardVersion(card.id, entry.version);
      if (card !== activeCard) return;
      // Go compares the saved JSON. JavaScript would round large numbers.
      const { content: contentDiffers, cover: coverDiffers, lorebook: bookDiffers } = snapshot.differences;
      applyContent.checked = contentDiffers;
      applyCover.checked = coverDiffers;
      applyLorebook.checked = bookDiffers;
      if (!contentDiffers && !coverDiffers && !bookDiffers) {
        applyContent.checked = true;
        applyStatus.textContent = 'This version matches the working copy.';
      } else {
        applyStatus.hidden = true;
      }
      applyContentNote.textContent = contentDiffers ? '' : '(unchanged)';
      applyCoverNote.textContent = coverDiffers ? '' : '(unchanged)';
      applyLorebookNote.textContent = bookDiffers ? '' : '(unchanged)';
      applyTarget = { card, entry, stateToken: snapshot.state_token };
      syncApplySubmit();
    } catch (error) {
      applyStatus.classList.add('is-error');
      applyStatus.textContent = `Could not prepare version ${entry.version}. ${errorText(error)}`;
      applyStatus.hidden = false;
    }
  }

  applyForm.addEventListener('submit', async event => {
    event.preventDefault();
    if (applying) return;
    if (event.submitter?.value === 'cancel') {
      applyDialog.close();
      return;
    }
    if (!applyTarget) return;
    const { card, entry, stateToken } = applyTarget;
    applying = true;
    syncApplySubmit();
    applyStatus.classList.remove('is-error');
    applyStatus.textContent = 'Applying version…';
    applyStatus.hidden = false;
    try {
      const result = await ApplyCardVersion(card.id, entry.version, {
        state_token: stateToken,
        content: applyContent.checked,
        cover: applyCover.checked,
        lorebook: applyLorebook.checked,
      });
      applyDialog.close();
      if (compareDialog.open) compareDialog.close();
      await onApplied(result.card, result.checkpoint_version || 0, entry.version);
    } catch (error) {
      applyStatus.classList.add('is-error');
      applyStatus.textContent = isStaleError(error)
        ? 'The card or version history changed. Close this dialog and reopen the card to try again.'
        : `Could not apply version ${entry.version}. ${errorText(error)}`;
      applyStatus.hidden = false;
    } finally {
      applying = false;
      syncApplySubmit();
    }
  });

  async function load(card, requestActive = () => true) {
    const seq = ++loadSeq;
    activeCard = card;
    activeList = null;
    section.hidden = true;
    statusNode.hidden = true;
    listNode.replaceChildren();
    try {
      if (!await SupportsCardVersions()) return;
      if (seq !== loadSeq || !requestActive()) return;
      const list = await ListCardVersions(card.id);
      if (seq !== loadSeq || !requestActive()) return;
      const versions = Array.isArray(list?.versions) ? list.versions : [];
      if (!versions.length) return;
      activeList = list;
      const count = versions.length;
      summaryNode.textContent = `Version history · ${count} version${count === 1 ? '' : 's'}${list.update_available ? ' · Update available' : ''}`;
      if (list.update_available) section.open = true;
      const upstreamVersions = versions.filter(v => v.kind === 'upstream').map(v => v.version);
      const firstUpstream = upstreamVersions.length ? Math.min(...upstreamVersions) : 0;
      listNode.replaceChildren(...versions.map(entry => {
        const row = element('li', 'version-row');
        const info = element('div', 'version-row-info');
        const head = element('div', 'version-row-head');
        head.append(
          element('strong', '', `v${entry.version}`),
          element('span', 'version-date', date(entry.created_at)),
          element('span', `version-tag${entry.version === list.applied_version ? ' version-tag--applied' : ''}`, versionBadge(entry, list, firstUpstream)),
        );
        info.append(head);
        const changes = formatChangedFields(entry.changed_fields);
        if (changes) info.append(element('p', 'version-changes', changes));
        const actions = element('div', 'book-actions');
        const compareButton = element('button', 'ccm-btn ccm-btn--secondary', 'Compare');
        compareButton.type = 'button';
        compareButton.addEventListener('click', () => void openCompare(entry));
        actions.append(compareButton);
        if (entry.version !== list.applied_version) {
          const applyButton = element('button', 'ccm-btn ccm-btn--secondary version-apply-btn', actionLabel(entry, list));
          applyButton.type = 'button';
          applyButton.addEventListener('click', () => void openApply(entry));
          actions.append(applyButton);
        }
        row.append(info, actions);
        return row;
      }));
      section.hidden = false;
    } catch (error) {
      if (seq !== loadSeq || !requestActive()) return;
      summaryNode.textContent = 'Version history';
      statusNode.classList.add('is-error');
      statusNode.textContent = `Could not load version history. ${errorText(error)}`;
      statusNode.hidden = false;
      section.hidden = false;
    }
  }

  return { load, clear };
}
