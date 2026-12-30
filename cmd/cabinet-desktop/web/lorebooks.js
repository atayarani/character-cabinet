import { ApplyLorebookEdits, GetCard, ListLorebooks, PatchCard, ReadLorebookDraft, SaveLorebookDraft } from './bindings/github.com/atayarani/character-cabinet/internal/desktop/library.js';
import { ImportFiles } from './bindings/github.com/atayarani/character-cabinet/cmd/cabinet-desktop/fileimporter.js';

const $ = id => document.getElementById(`book-${id}`);
const workspace = $('workspace');
const advanced = $('advanced');
const json = $('json');
const title = $('name');
const linkDialog = $('link-dialog');
const freshBook = '{"name":"","entries":[]}';
const revisionPage = 20;
let books = [], book, text, original, entries = [], current;
let bookTitle, draftBase = 0, busy = false, restoring = false, historyLimit, returnFromWorkspace, openOriginCard;
let linkCard, linkBooks, linkCallback, linkChoice, linkLimit, linkBusy = false;

const str = value => typeof value === 'string' ? value : '';
const entryKeys = value => Array.isArray(value) ? value.filter(key => typeof key === 'string') : [];
const object = value => value && typeof value === 'object' && !Array.isArray(value);
const errText = error => error?.message ?? String(error);
const matches = (query, ...fields) => query.toLocaleLowerCase().trim().split(/\s+/).every(term =>
  fields.some(field => field.toLocaleLowerCase().includes(term)));

function button(label, detail, selected, click) {
  const node = document.createElement('button');
  node.type = 'button';
  node.className = 'book-row';
  node.textContent = label;
  if (selected) node.setAttribute('aria-current', 'true');
  if (detail) {
    const meta = document.createElement('span');
    meta.textContent = detail;
    node.append(meta);
  }
  node.addEventListener('click', click);
  return node;
}

function status(id, value = '', error = false) {
  const node = $(id);
  node.textContent = value;
  node.hidden = !value;
  node.classList.toggle('is-error', error);
}

async function allBooks() {
  const result = new Map();
  for (let offset = 0; ; offset += 200) {
    const page = await ListLorebooks(200, offset);
    for (const row of page) result.set(row.id, row);
    if (page.length < 200) return [...result.values()];
  }
}

function latest() {
  return books.find(row => row.id === book?.id)?.revision ?? book?.revision ?? 0;
}

function readOnly() {
  return Boolean(book?.id && book.revision < latest() && !restoring);
}

export function hasLorebookDraft() {
  return !workspace.hidden && Boolean(book) && (restoring || json.value !== original ||
    title.value !== bookTitle || entries.some(row => row.add || Object.keys(row.edit).length));
}

function controls() {
  const desktopReadOnly = Boolean(document.body?.classList.contains('read-only'));
  const locked = busy || readOnly() || desktopReadOnly;
  const draft = hasLorebookDraft();
  $('back').disabled = $('new').disabled = $('import').disabled = busy;
  $('selected').setAttribute('aria-busy', String(busy));
  $('entry-editor').disabled = busy || advanced.open;
  $('add-entry').disabled = $('entry-enabled').disabled = locked || advanced.open;
  for (const input of [title, $('entry-name'), $('entry-keys'), $('entry-content')]) {
    input.readOnly = locked || advanced.open;
  }
  json.readOnly = locked;
  $('save-bar').hidden = readOnly();
  $('use-draft').disabled = busy;
  $('save').disabled = locked || !draft || (!book?.id && !advanced.open && !title.value.trim());
  $('discard').disabled = locked || !draft;
  $('draft-status').textContent = draft ? 'Unsaved changes' : 'No unsaved changes';
  $('draft-status').classList.toggle('is-dirty', draft);
  $('save').textContent = book?.id ? 'Save new revision' : 'Create lorebook';
  $('save-hint').hidden = !book?.id;
}

async function task(action, message = 'Working…') {
  if (busy) return;
  busy = true;
  controls();
  status('status', message);
  try {
    status('status', await action() || '');
    return true;
  } catch (error) {
    status('status', errText(error), true);
    return false;
  } finally {
    busy = false;
    controls();
  }
}

async function confirmDiscard() {
  if (!hasLorebookDraft()) return true;
  const dialog = document.getElementById('discard-dialog');
  if (dialog.open) return false;
  dialog.returnValue = '';
  return new Promise(resolve => {
    dialog.addEventListener('close', () => resolve(dialog.returnValue === 'discard'), { once: true });
    dialog.showModal();
  });
}

function parseDraft(value) {
  const doc = JSON.parse(value);
  if (!object(doc) || (!Array.isArray(doc.entries) && !object(doc.entries))) {
    throw new Error('Lorebook entries must be an array or an object.');
  }
  return doc;
}

function entryField(row, indexed, primary, alternate) {
  return (indexed && Object.hasOwn(row, alternate)) ||
    (!Object.hasOwn(row, primary) && (indexed || Object.hasOwn(row, alternate))) ? alternate : primary;
}

function showDraft(value) {
  const doc = parseDraft(value);
  const indexed = !Array.isArray(doc.entries);
  const previous = current?.key;
  entries = Object.entries(doc.entries).filter(([, row]) => object(row)).map(([key, row]) => ({
    key, edit: {}, values: {
      name: str(row[entryField(row, indexed, 'name', 'comment')]),
      keys: entryKeys(row[entryField(row, indexed, 'keys', 'key')]).join('\n'),
      content: str(row.content),
      enabled: entryField(row, indexed, 'enabled', 'disable') === 'disable' ? row.disable !== true : row.enabled !== false,
    }
  }));
  text = json.value = value;
  title.value = bookTitle = str(doc.name).trim() ? doc.name : str(doc.title);
  current = entries.find(row => row.key === previous) ?? entries[0];
  renderEntries();
  showEntry();
  renderHeader();
}

function showBook(value) {
  const raw = value?.text ?? freshBook;
  parseDraft(raw);
  book = value ?? { id: '', revision: 0 };
  original = raw;
  draftBase = book.revision;
  current = undefined;
  restoring = false;
  historyLimit = revisionPage;
  $('history').open = advanced.open = false;
  $('entry-search').value = '';
  $('selected').hidden = false;
  $('empty').hidden = true;
  showDraft(raw);
  renderShelf();
  controls();
}

function renderShelf() {
  const rows = books.filter(row => matches($('search').value, row.title));
  $('list').replaceChildren(...rows.map(row => button(row.title, `Revision ${row.revision}`, row.id === book?.id,
    () => void openBook(row.id))));
  if (!rows.length) $('list').textContent = books.length ? 'No matching lorebooks.' : 'No lorebooks yet.';
}

function renderHeader() {
  if (!book) return;
  $('title').textContent = title.value.trim() || (book.id ? book.title : 'New lorebook');
  $('version').textContent = !book.id ? 'New draft' : restoring ? `Draft from revision ${book.revision}` :
    `${readOnly() ? '' : 'Latest · '}Revision ${book.revision}`;
  $('historical').hidden = !readOnly();
  $('history').hidden = !book.id;
  $('entry-count').textContent = `${entries.length} ${entries.length === 1 ? 'entry' : 'entries'}`;
  $('origin').hidden = !book.id;
  const origin = book.origin;
  const label = { imported: 'Imported with', included: 'Included with', inferred: 'Likely from' }[origin?.kind];
  const cardButton = $('origin-card');
  cardButton.hidden = !label || !origin?.card_id || !openOriginCard;
  cardButton.textContent = cardButton.hidden ? '' : origin.card_title;
  $('origin-label').textContent = !label ? 'Origin unknown' : cardButton.hidden ? `${label} ${origin.card_title}` : label;
  $('origin').title = origin?.kind === 'inferred' ? 'Inferred from one linked card during the library update. This is not an import record.' : '';
  if (!book.id) return;
  const start = latest();
  $('history-list').replaceChildren(...Array.from({ length: Math.min(start, historyLimit) }, (_, i) => {
    const revision = start - i;
    return button(`Revision ${revision}`, !i ? 'Latest' : '', revision === book.revision,
      () => void openBook(book.id, revision));
  }));
  $('history-more').hidden = historyLimit >= start;
}

const valueOf = (row, field) => row.edit[field] ?? row.values[field];
function renderEntries() {
  const query = $('entry-search').value;
  const rows = entries.filter(row => matches(query, valueOf(row, 'name'), valueOf(row, 'keys'), valueOf(row, 'content')));
  $('entries').replaceChildren(...rows.map(row => {
    const name = valueOf(row, 'name').trim() || 'Untitled entry';
    const keys = valueOf(row, 'keys').split('\n').filter(Boolean).join(' · ');
    return button(name, [valueOf(row, 'enabled') ? '' : 'Disabled', keys].filter(Boolean).join(' · '), row === current,
      () => {
        if (busy || advanced.open) return;
        current = row;
        showEntry();
        renderEntries();
        (readOnly() ? $('entry-search') : $('entry-name')).focus();
      });
  }));
  if (!rows.length) $('entries').textContent = entries.length ? 'No matching entries.' : 'No entries yet.';
}

function showEntry() {
  $('no-entry').hidden = Boolean(current);
  $('no-entry').textContent = readOnly() ? 'There are no entries in this revision.' : 'Add an entry to start.';
  $('entry-editor').hidden = !current;
  if (!current) return;
  for (const field of ['name', 'keys', 'content']) $(`entry-${field}`).value = valueOf(current, field);
  $('entry-enabled').checked = valueOf(current, 'enabled');
}

async function openBook(id, revision) {
  if (busy) return;
  if (book?.id === id && (revision ?? latest()) === book.revision) {
    $('history').open = false;
    return;
  }
  if (!(await confirmDiscard())) return;
  await task(async () => {
    const selected = await ReadLorebookDraft(id, revision ?? null);
    if (revision == null && selected.revision > (books.find(row => row.id === id)?.revision ?? 0)) {
      books = [selected, ...books.filter(row => row.id !== id)];
    }
    showBook(selected);
    $('entry-search').focus();
  });
}

export function openLorebooks(options = {}) {
  if (!workspace.hidden) return;
  returnFromWorkspace = options.onClose;
  openOriginCard = options.onOpenOrigin;
  $('back').textContent = options.id ? '← Card' : '← Cards';
  book = undefined;
  books = [];
  $('search').value = '';
  $('selected').hidden = true;
  $('empty').hidden = false;
  $('list').replaceChildren();
  workspace.hidden = false;
  $('search').focus();
  void task(async () => {
    books = await allBooks();
    renderShelf();
    if (options.id) {
      const linked = await ReadLorebookDraft(options.id, options.revision ?? null);
      showBook(linked);
    }
  }, 'Loading lorebooks…');
}

async function materialize() {
  if (advanced.open) {
    parseDraft(json.value);
    return json.value;
  }
  const edits = entries.filter(row => row.add || Object.keys(row.edit).length).map(row => {
    const edit = { key: row.key, add: Boolean(row.add), ...(row.add ? row.values : {}), ...row.edit };
    if (edit.keys !== undefined) edit.keys = edit.keys.split('\n').map(key => key.trim()).filter(Boolean);
    return edit;
  });
  const newTitle = title.value === bookTitle ? null : title.value;
  return edits.length || newTitle !== null ? ApplyLorebookEdits(text, newTitle, edits) : text;
}

$('back').addEventListener('click', async () => {
  if (busy || !(await confirmDiscard())) return;
  workspace.hidden = true;
  returnFromWorkspace?.();
});
$('origin-card').addEventListener('click', async () => {
  const origin = book?.origin;
  if (busy || !origin?.card_id || !openOriginCard || !(await confirmDiscard())) return;
  workspace.hidden = true;
  openOriginCard(origin);
});
$('search').addEventListener('input', renderShelf);
$('entry-search').addEventListener('input', renderEntries);
$('history-more').addEventListener('click', () => {
  historyLimit += revisionPage;
  renderHeader();
  if ($('history-more').hidden) $('history-list').querySelector('button:last-child')?.focus();
});
$('new').addEventListener('click', async () => {
  if (!busy && await confirmDiscard()) {
    showBook(null);
    status('status');
    title.focus();
  }
});
$('import').addEventListener('click', () => void task(async () => {
  const results = await ImportFiles('lorebook');
  if (!results.length) return;
  books = await allBooks();
  renderShelf();
  const failed = results.filter(item => item.error);
  const summary = `Imported ${results.length - failed.length} lorebook${results.length - failed.length === 1 ? '' : 's'}.`;
  if (failed.length) throw new Error(`${summary}\n${failed.map(item => `${item.filename}: ${item.error}`).join('\n')}`);
  return summary;
}));
$('use-draft').addEventListener('click', () => {
  restoring = true;
  draftBase = latest();
  renderHeader();
  showEntry();
  controls();
  title.focus();
});
$('add-entry').addEventListener('click', () => {
  if (!book || busy || readOnly() || advanced.open) return;
  current = { key: '', add: true, edit: {}, values: { name: '', keys: '', content: '', enabled: true } };
  entries.push(current);
  $('entry-search').value = '';
  renderHeader();
  showEntry();
  renderEntries();
  controls();
  $('entry-name').focus();
});
for (const field of ['name', 'keys', 'content', 'enabled']) {
  const input = $(`entry-${field}`);
  input.addEventListener('input', () => {
    if (!current || busy || readOnly() || advanced.open) return;
    const value = field === 'enabled' ? input.checked : input.value;
    if (value === current.values[field]) delete current.edit[field];
    else current.edit[field] = value;
    if (field !== 'content' || $('entry-search').value) renderEntries();
    controls();
  });
}
title.addEventListener('input', () => { renderHeader(); controls(); });
json.addEventListener('input', controls);
advanced.querySelector('summary').addEventListener('click', event => {
  event.preventDefault();
  void task(async () => {
    if (advanced.open) {
      showDraft(json.value);
      advanced.open = false;
      advanced.querySelector('summary').focus();
    } else {
      const raw = await materialize();
      showDraft(raw);
      advanced.open = true;
    }
  }, 'Preparing the draft…').then(() => { if (advanced.open) json.focus(); });
});
$('discard').addEventListener('click', async () => {
  if (busy || !(await confirmDiscard())) return;
  showBook(book.id ? book : null);
  title.focus();
  status('status', 'Draft discarded.');
});
document.addEventListener('librarymode', () => { if (!workspace.hidden) controls(); });
$('save').addEventListener('click', () => void task(async () => {
  const raw = await materialize();
  let saved;
  try {
    saved = await SaveLorebookDraft(book.id, raw, draftBase);
  } catch (error) {
    // Reload the shelf. Then a click on this lorebook opens the newer revision.
    books = await allBooks().catch(() => books);
    renderShelf();
    renderHeader();
    throw error;
  }
  books = [saved, ...books.filter(row => row.id !== saved.id)];
  const previous = current?.key;
  showBook(saved);
  current = entries.find(row => row.key === previous) ?? current;
  showEntry();
  renderEntries();
  return `Saved ${saved.title} · Revision ${saved.revision}.`;
}, 'Saving the lorebook…').then(saved => {
  if (saved) (current ? $('entry-name') : title).focus();
  else (advanced.open ? json : $('save')).focus();
}));

function renderLinkBooks() {
  const matchesSearch = row => row.id === linkChoice || matches($('link-search').value, row.title);
  const choices = linkBooks.filter(matchesSearch).map(row => new Option(`${row.title} · Revision ${row.revision}`, row.id));
  $('link-choice').replaceChildren(new Option('Choose a lorebook', ''), ...choices);
  $('link-choice').value = linkChoice;
}

function renderLinkMode() {
  const row = linkBooks.find(item => item.id === linkChoice);
  const follow = $('link-mode').value === 'follow';
  const revisions = $('link-revision');
  $('link-revision-group').hidden = follow;
  $('link-more').hidden = follow || !row || row.revision <= linkLimit;
  const saved = linkCard.lorebook?.id === row?.id ? linkCard.lorebook?.pinned_revision : null;
  const selected = Number(revisions.value) || saved || row?.revision;
  const options = row ? Array.from({ length: Math.min(row.revision, linkLimit) }, (_, i) => row.revision - i) : [];
  if (row && selected && !options.includes(selected)) options.push(selected);
  revisions.replaceChildren(...options.map(n => new Option(`Revision ${n}${n === row.revision ? ' (latest)' : ''}`, String(n))));
  if (selected) revisions.value = String(selected);
  $('link-hint').textContent = follow ? 'This card uses each new saved revision.' : 'This card keeps the selected revision.';
  $('link-save').disabled = linkBusy || !row || (!follow && !revisions.value);
}

async function linkTask(action) {
  if (linkBusy) return;
  linkBusy = true;
  $('link-controls').disabled = $('link-cancel').disabled = $('link-detach').disabled = true;
  renderLinkMode();
  status('link-status', 'Working…');
  try { await action(); status('link-status'); }
  catch (error) { status('link-status', errText(error), true); }
  finally {
    linkBusy = false;
    $('link-controls').disabled = $('link-cancel').disabled = false;
    $('link-detach').disabled = !linkCard.lorebook;
    renderLinkMode();
  }
}

function linkText(link) {
  if (!link) return 'No lorebook linked.';
  return link.pinned_revision ? `Pinned to revision ${link.pinned_revision}.` : `Follows latest · Revision ${link.revision}.`;
}

export function openLorebookLink(card, onSaved) {
  if (linkDialog.open || linkBusy) return;
  linkCard = card;
  linkCallback = onSaved;
  linkBooks = [];
  linkChoice = card.lorebook?.id ?? '';
  linkLimit = revisionPage;
  $('link-search').value = '';
  $('link-mode').value = card.lorebook && !card.lorebook.pinned_revision ? 'follow' : 'pin';
  $('link-revision').replaceChildren();
  $('link-detach').hidden = !card.lorebook;
  $('link-current').textContent = linkText(card.lorebook);
  renderLinkBooks();
  linkDialog.showModal();
  void linkTask(async () => {
    linkBooks = await allBooks();
    renderLinkBooks();
  }).then(() => { if (linkDialog.open) $('link-search').focus(); });
}

async function changeLink(detach) {
  await linkTask(async () => {
    const row = linkBooks.find(item => item.id === linkChoice);
    const follow = $('link-mode').value === 'follow';
    const pin = Number($('link-revision').value);
    if (!detach && (!row || (!follow && (!Number.isSafeInteger(pin) || pin < 1 || pin > row.revision)))) return;
    const lorebook = detach ? null : follow ? { id: row.id } : { id: row.id, pinned_revision: pin };
    const seen = linkCard.lorebook;
    let saved;
    try {
      saved = await PatchCard(linkCard.id, {
        lorebook, touch_updated_at: false,
        if_lorebook: seen ? { id: seen.id, pinned_revision: seen.pinned_revision ?? null } : null,
      });
    } catch (error) {
      // Another client can have changed the link. Show the saved one before a retry.
      const fresh = await GetCard(linkCard.id).catch(() => null);
      if (fresh) {
        linkCard = fresh;
        linkCallback(fresh);
        $('link-current').textContent = linkText(fresh.lorebook);
        $('link-detach').hidden = !fresh.lorebook;
      }
      throw error;
    }
    linkDialog.close();
    linkCallback(saved);
  });
}
$('link-search').addEventListener('input', renderLinkBooks);
$('link-choice').addEventListener('change', () => {
  linkChoice = $('link-choice').value;
  linkLimit = revisionPage;
  $('link-revision').replaceChildren();
  renderLinkMode();
});
$('link-mode').addEventListener('change', renderLinkMode);
$('link-more').addEventListener('click', () => {
  linkLimit += revisionPage;
  renderLinkMode();
  $('link-revision').focus();
});
$('link-save').addEventListener('click', () => void changeLink(false));
$('link-detach').addEventListener('click', () => void changeLink(true));
$('link-cancel').addEventListener('click', () => linkDialog.close());
linkDialog.addEventListener('cancel', event => { if (linkBusy) event.preventDefault(); });
