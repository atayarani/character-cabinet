import { DeleteCard, GetCard, GetLorebook, GetSimilarConcepts, LibraryID, ListCards, RemoveGalleryImages, SaveCardEdits, SetCardRating } from './bindings/github.com/atayarani/character-cabinet/internal/desktop/library.js';
import { ExportCharX, ExportPNG, ImportFiles } from './bindings/github.com/atayarani/character-cabinet/cmd/cabinet-desktop/fileimporter.js';
import { hasLorebookDraft, openLorebookLink, openLorebooks } from './lorebooks.js';
import { openDuplicates } from './duplicates.js';
import { renderCardPreviewMarkdown } from './preview-md.js';
import { estimateCardDataTokens } from './estimate-tokens.js';
import { mountSimilarCards, mountTagSearch } from './tagsearch.js';
import { mountCardVersions } from './versions.js';
import { conversationsSupported, mountCardConversations, openConversations } from './conversations.js';

const $ = id => document.getElementById(id);
const list = $('card-grid');
const search = $('search');
const sort = $('sort');
const ratingFilter = $('rating-filter');
const tagSearch = mountTagSearch($('tag-filters'), search, resetPage, key => ({
  tagFilters: 'Tag filters', searchTags: 'Search tags', tagAction: 'Tag action',
  includeTag: 'Include', excludeTag: 'Exclude', tagSuggestions: 'Tag suggestions',
  noTagsMatch: 'No available tags match.', moreTags: 'Type to narrow the suggestions.',
  removeTag: 'Remove filter', clearTags: 'Clear tags',
  back: 'Back', close: 'Close', exploreTags: 'Explore tags', sortTags: 'Sort tags',
  popularTags: 'Most popular', nameTags: 'A–Z', oftenTogether: 'Often together',
  singleTags: '{count} tags on only one card are hidden. Search to find them.',
})[key], { open: browseTag, back: leaveTag, canGoBack: () => tagTrail.length > 0 },
{input: 'ccm-input', select: 'ccm-select', button: 'ccm-btn ccm-btn--secondary', dialog: 'editor-dialog tag-explorer'});
const tagTrail = [];
// IDs of the cards behind the open card, oldest first.
let cardTrail = [];
const similarText = key => ({
  similarCards: 'Similar cards', similarConcepts: 'Similar concepts', showMore: 'Show more',
  sharedTags: 'Shared tags', untitled: 'Untitled',
})[key];
const similarClasses = { summary: 'cc-preview-label', button: 'ccm-btn ccm-btn--secondary' };
const similarCards = mountSimilarCards($('similar-cards'), similarText, similarCardTile, similarClasses);
const similarConcepts = mountSimilarCards($('similar-concepts'), similarText, similarCardTile,
  { ...similarClasses, heading: 'similarConcepts' });

function similarCardTile(parent, card) {
  const button = element('button', 'similar-card');
  button.type = 'button';
  button.append(artwork(card.cover_asset, card.title || '', true));
  button.addEventListener('click', () => leaveEditor(() => {
    cardTrail.push(currentCard.id);
    void openCard(card, opener);
  }));
  parent.append(button);
  return button;
}
const status = $('library-status');
const stats = $('stats');
const pageSize = 24;
const batchSize = 200;
const compareNames = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' }).compare;
const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' });
let cards = [];
let page = 0;
let detailRequest = 0;
let conceptRequest = 0;
let detailReturn = null;
let detailChanged = false;
let currentCard;
let opener;
let gridChanged = false;
let importing = false;
let exporting = false;
let deleting = false;
let ratingSaving = false;
const likeButton = $('rate-like');
const dislikeButton = $('rate-dislike');
const exportButton = $('export-png');
const deleteButton = $('delete-card');
const importCardsButton = $('import-cards');
const importLorebooksButton = $('import-lorebooks');

const editor = $('card-editor');
const editorStatus = $('editor-status');
const greetings = $('alternate-greetings');
const discardDialog = $('discard-dialog');
const deleteDialog = $('delete-dialog');
const exportDialog = $('export-dialog');
const legacyKeys = {
  name: 'char_name', description: 'char_persona', scenario: 'world_scenario',
  first_mes: 'char_greeting', mes_example: 'example_dialogue',
};
let editBase;
let saving = false;
let discardAction;

const element = (tag, className, text) => {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
};
const errorText = error => error?.message || String(error);
const date = ms => Number.isFinite(ms) && Math.abs(ms) <= 8.64e15 ? dateFormat.format(ms) : 'Unknown';
const cardVersions = mountCardVersions({
  date,
  artwork,
  async onApplied(saved, checkpointVersion, appliedVersion) {
    currentCard = saved;
    detailChanged = true;
    const summary = cards.find(card => card.id === saved.id);
    if (summary) {
      const { title, updated_at, cover_asset, tags, update_available } = saved;
      Object.assign(summary, { title, updated_at, cover_asset, tags, update_available: Boolean(update_available) });
      tagSearch.setCards(cards);
      gridChanged = true;
    }
    showCard(saved);
    notice(checkpointVersion
      ? `Applied version ${appliedVersion}. Previous working copy saved as v${checkpointVersion}.`
      : `Applied version ${appliedVersion}.`);
    const request = ++detailRequest;
    void loadLorebook(saved, request);
    void loadConcepts(saved.id);
    void cardVersions.load(saved, () => request === detailRequest && currentCard === saved);
    void cardConversations.load(saved, () => request === detailRequest && currentCard === saved);
  },
});
const cardConversations = mountCardConversations({
  onOpenConversation: (card, id) => openCardConversations(card, id),
  onOpenWorkspace: card => openCardConversations(card, ''),
});
const textList = value => Array.isArray(value) ? value.filter(item => typeof item === 'string' && item.trim()) : [];
const cardData = card => card.document.data ?? card.document;
function fieldKey(data, key) {
  const alias = legacyKeys[key];
  return alias && typeof data[key] !== 'string' && typeof data[alias] === 'string' ? alias : key;
}

function artwork(asset, title, thumbnail) {
  const frame = element('div', thumbnail ? 'card-thumb' : 'portrait-frame');
  const initial = /^./u.exec(title.trim())?.[0] || '?';
  const placeholder = element('span', 'art-placeholder', initial.toUpperCase());
  placeholder.setAttribute('aria-hidden', 'true');
  frame.append(placeholder);
  if (typeof asset !== 'string' || !/^[a-f0-9]{64}$/.test(asset)) {
    if (!thumbnail) {
      frame.setAttribute('role', 'img');
      frame.setAttribute('aria-label', 'No cover artwork');
    }
    return frame;
  }
  const image = element('img', thumbnail ? 'card-avatar' : 'cc-preview-avatar');
  image.alt = thumbnail ? '' : `Cover for ${title}`;
  image.loading = thumbnail ? 'lazy' : 'eager';
  image.decoding = 'async';
  image.draggable = false;
  image.addEventListener('load', () => {
    image.classList.add('is-loaded');
    placeholder.hidden = true;
  }, { once: true });
  image.addEventListener('error', () => {
    image.remove();
    if (!thumbnail) {
      frame.setAttribute('role', 'img');
      frame.setAttribute('aria-label', 'Cover artwork unavailable');
    }
  }, { once: true });
  frame.append(image);
  image.src = '/library-assets/' + (thumbnail ? 'thumb/' : '') + asset;
  return frame;
}

function renderGrid() {
  const order = sort.value;
  const rating = ratingFilter.value;
  const matches = tagSearch.match().filter(card => {
    if (rating === 'like') return card.rating === 'like';
    if (rating === 'dislike') return card.rating === 'dislike';
    if (rating === 'unrated') return !card.rating;
    return true;
  });
  matches.sort((a, b) => Number(Boolean(b.update_available)) - Number(Boolean(a.update_available)) ||
    (order === 'title' ? 0 : b[order] - a[order]) || compareNames(a.title, b.title));
  const pages = Math.max(1, Math.ceil(matches.length / pageSize));
  page = Math.min(page, pages - 1);

  const filtered = Boolean(search.value.trim() || tagSearch.active || (rating && rating !== 'all'));
  stats.textContent = filtered ? `${matches.length} of ${cards.length} cards` : `${cards.length} cards`;
  status.hidden = matches.length !== 0;
  status.classList.remove('is-error');
  status.textContent = cards.length ? 'No cards match this filter.' : 'Your library has no cards yet.';
  $('pager').hidden = pages === 1;
  $('page-count').textContent = `Page ${page + 1} of ${pages}`;
  $('previous').disabled = page === 0;
  $('next').disabled = page + 1 === pages;

  list.replaceChildren(...matches.slice(page * pageSize, (page + 1) * pageSize).map(card => {
    const item = element('li');
    const button = element('button', 'card-item');
    button.type = 'button';
    button.dataset.cardId = card.id;
    button.setAttribute('aria-label', card.update_available ? `${card.title}, update available` : card.title);
    const info = element('div', 'card-info');
    info.append(
      element('span', 'card-name', card.title),
      element('span', 'card-date', order === 'created_at' ? `Imported ${date(card.created_at)}` : `Edited ${date(card.updated_at)}`),
    );
    if (card.update_available) {
      info.append(element('span', 'card-badge--update', 'Update available'));
    }
    if (card.rating === 'like' || card.rating === 'dislike') {
      info.append(element('span', `card-rating card-rating--${card.rating}`, card.rating === 'like' ? 'Liked' : 'Disliked'));
    }
    button.append(artwork(card.cover_asset, card.title, true), info);
    button.addEventListener('click', () => void openCard(card, button));
    item.append(button);
    return item;
  }));
  $('content-scroll').scrollTop = 0;
}

function disableLibraryActions(disabled) {
  importCardsButton.disabled = importLorebooksButton.disabled = $('refresh').disabled = $('browse-lorebooks').disabled = $('browse-conversations').disabled = $('review-duplicates').disabled = disabled;
}

async function refresh() {
  disableLibraryActions(true);
  search.disabled = sort.disabled = ratingFilter.disabled = true;
  tagSearch.setLoading(true);
  $('pager').hidden = stats.hidden = true;
  list.replaceChildren();
  status.classList.remove('is-error');
  status.hidden = false;
  status.textContent = 'Loading cards…';
  try {
    const id = await LibraryID();
    const summary = new Map();
    for (let offset = 0; ; offset += batchSize) {
      const batch = await ListCards(batchSize, offset);
      for (const card of batch) summary.set(card.id, card);
      if (batch.length < batchSize) break;
    }
    cards = [...summary.values()];
    tagSearch.setCards(cards);
    page = 0;
    stats.title = `Library ID: ${id}`;
    stats.hidden = false;
    search.disabled = sort.disabled = ratingFilter.disabled = false;
    renderGrid();
    void updateConversationsButton();
    if (currentCard && !$('card-preview').hidden) void loadConcepts(currentCard.id);
  } catch (error) {
    cards = [];
    tagSearch.setCards(cards);
    status.classList.add('is-error');
    status.textContent = `Could not load the library. ${errorText(error)}`;
  } finally {
    disableLibraryActions(importing);
  }
}

async function importFiles(kind, button) {
  if (button.disabled) return;
  importing = true;
  disableLibraryActions(true);
  list.inert = true;
  const report = $('import-report');
  const status = $('import-status');
  const errors = $('import-errors');
  status.classList.remove('is-error');
  status.textContent = `Waiting for the ${kind} import…`;
  errors.replaceChildren();
  errors.hidden = true;
  report.hidden = false;
  try {
    const results = await ImportFiles(kind);
    if (!results.length) {
      report.hidden = true;
      return;
    }
    const imported = results.filter(result => result.id).length;
    const failed = results.filter(result => result.error);
    if (kind === 'card') await refresh();
    $('content-scroll').scrollTop = 0;
    status.textContent = `Imported ${imported} ${kind}${imported === 1 ? '' : 's'}.` +
      (failed.length ? ` Could not import ${failed.length} ${failed.length === 1 ? 'file' : 'files'}.` : '');
    status.classList.toggle('is-error', failed.length > 0);
    errors.replaceChildren(...failed.map(result => element('li', '', `${result.filename}: ${result.error}`)));
    errors.hidden = failed.length === 0;
  } catch (error) {
    status.classList.add('is-error');
    status.textContent = `Could not import ${kind}s. ${errorText(error)}`;
    $('content-scroll').scrollTop = 0;
  } finally {
    importing = false;
    disableLibraryActions(false);
    list.inert = false;
    if (document.activeElement === document.body) button.focus();
  }
}

function markdown(text) {
  const node = element('div', 'cc-preview-md');
  node.innerHTML = renderCardPreviewMarkdown(text);
  return node;
}

function fieldBlock(label, content) {
  const section = element('details', 'cc-preview-block');
  section.open = true;
  const surface = element('div', 'cc-preview-value-surface');
  surface.append(content);
  section.append(element('summary', 'cc-preview-label', label), surface);
  $('fields').append(section);
}

function field(label, value, rich = true) {
  if (typeof value !== 'string' || !value.trim()) return;
  fieldBlock(label, rich ? markdown(value) : element('div', 'cc-preview-text', value));
}

function tagField(tags) {
  if (!tags.length) return;
  const links = element('ul', 'card-tags');
  links.append(...tags.map(tag => {
    const item = element('li');
    const button = element('button', 'ccm-btn ccm-btn--secondary', tag);
    button.type = 'button';
    button.addEventListener('click', () => leaveEditor(() => {
      const { id } = currentCard;
      const trail = cardTrail;
      discardDetailReturn();
      closeCard();
      browseTag(tag, id, trail);
      $('tag-filters').querySelector('button').focus();
    }));
    item.append(button);
    return item;
  }));
  fieldBlock('Tags', links);
}

function setGalleryZoom(actualSize) {
  const viewport = $('gallery-viewport');
  viewport.dataset.zoom = actualSize ? 'actual' : 'fit';
  viewport.scrollLeft = viewport.scrollTop = 0;
  $('gallery-zoom').textContent = actualSize ? 'Fit to window' : 'Actual size';
}

const galleryViewer = $('gallery-viewer');
let gallerySelection;

function showGalleryImage(index) {
  const { images, title } = gallerySelection;
  if (index < 0 || index >= images.length) return;
  gallerySelection.index = index;
  const fullImage = $('gallery-full-image');
  fullImage.src = '/library-assets/' + images[index];
  fullImage.alt = `Gallery image ${index + 1} for ${title}`;
  $('gallery-viewer-title').textContent = `Image ${index + 1} of ${images.length} · ${title}`;
  $('gallery-prev').setAttribute('aria-disabled', String(index === 0));
  $('gallery-next').setAttribute('aria-disabled', String(index === images.length - 1));
  setGalleryZoom(false);
}

$('gallery-zoom').addEventListener('click', () => {
  setGalleryZoom($('gallery-viewport').dataset.zoom !== 'actual');
});
$('gallery-prev').addEventListener('click', () => showGalleryImage(gallerySelection.index - 1));
$('gallery-next').addEventListener('click', () => showGalleryImage(gallerySelection.index + 1));
galleryViewer.addEventListener('keydown', event => {
  if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
  if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return;
  event.preventDefault();
  showGalleryImage(gallerySelection.index + (event.key === 'ArrowLeft' ? -1 : 1));
});

const galleryTools = $('gallery-tools');
const galleryRemove = $('gallery-remove');
const galleryRemoveDialog = $('gallery-remove-dialog');

function selectedGalleryImages() {
  return Array.from($('gallery-images').querySelectorAll('input:checked'), input => input.value);
}

$('gallery-images').addEventListener('change', () => {
  galleryRemove.disabled = selectedGalleryImages().length === 0;
});
galleryRemove.addEventListener('click', () => {
  const count = selectedGalleryImages().length;
  if (!currentCard || !count || galleryTools.disabled || galleryRemoveDialog.open) return;
  $('gallery-remove-title').textContent = count === 1 ? 'Remove 1 image from the gallery?' : `Remove ${count} images from the gallery?`;
  galleryRemoveDialog.returnValue = '';
  galleryRemoveDialog.showModal();
});
galleryRemoveDialog.addEventListener('close', async () => {
  if (galleryRemoveDialog.returnValue !== 'remove' || !currentCard || galleryTools.disabled) return;
  const assets = selectedGalleryImages();
  if (!assets.length) return;
  const card = currentCard;
  const status = $('gallery-status');
  galleryTools.disabled = true;
  exportButton.disabled = true;
  status.hidden = true;
  try {
    const remaining = await RemoveGalleryImages(card.id, assets);
    if (card !== currentCard) return;
    card.gallery_assets = remaining;
    detailChanged = true;
    showGallery(card);
    if ($('card-gallery').hidden) {
      notice('Gallery images removed.');
      $('card-title').focus();
    } else {
      $('gallery-title').focus();
    }
  } catch (error) {
    if (card !== currentCard) return;
    status.textContent = `Could not remove the gallery images. ${errorText(error)}`;
    status.classList.add('is-error');
    status.hidden = false;
  } finally {
    galleryTools.disabled = exporting;
    exportButton.disabled = exporting || deleting || ratingSaving;
    if (card === currentCard && !status.hidden) galleryRemove.focus();
  }
});

function showGallery(card) {
  galleryRemove.disabled = true;
  $('gallery-status').hidden = true;
  const images = (card.gallery_assets ?? []).filter(asset => typeof asset === 'string' && /^[a-f0-9]{64}$/.test(asset));
  $('show-gallery').hidden = $('card-gallery').hidden = images.length === 0;
  $('show-gallery').textContent = `Gallery (${images.length})`;
  exportButton.textContent = (card.gallery_assets ?? []).length ? 'Export' : 'Export PNG';
  $('gallery-images').replaceChildren(...images.map((asset, i) => {
    const item = element('li');
    const image = element('img');
    image.alt = `Gallery image ${i + 1} for ${card.title}`;
    image.loading = 'lazy';
    image.decoding = 'async';
    image.src = '/library-assets/' + asset;
    const tile = element('button', 'gallery-tile');
    tile.type = 'button';
    tile.setAttribute('aria-label', `Open gallery image ${i + 1} for ${card.title}`);
    tile.setAttribute('aria-haspopup', 'dialog');
    tile.addEventListener('click', () => {
      gallerySelection = { images, title: card.title };
      showGalleryImage(i);
      tile.focus();
      galleryViewer.showModal();
    });
    const selection = element('label', 'gallery-selection');
    const checkbox = element('input');
    checkbox.type = 'checkbox';
    checkbox.value = asset;
    checkbox.setAttribute('aria-label', `Select gallery image ${i + 1}`);
    selection.append(checkbox);
    tile.append(image);
    item.append(tile, selection);
    return item;
  }));
}

function showRating(rating = '') {
  likeButton.setAttribute('aria-pressed', String(rating === 'like'));
  dislikeButton.setAttribute('aria-pressed', String(rating === 'dislike'));
}

function showCard(card) {
  const d = cardData(card);
  $('card-title').textContent = card.title;
  showRating(card.rating);
  const note = card.metadata?.privateNote;
  $('private-note-preview').hidden = typeof note !== 'string' || !note.trim();
  $('private-note-text').textContent = $('private-note-preview').hidden ? '' : note;
  $('portrait').replaceChildren(artwork(card.cover_asset, card.title, false));
  showGallery(card);
  const tokens = estimateCardDataTokens({ data: d });
  $('card-meta').replaceChildren(...[
    ['Imported', date(card.created_at)],
    ['Last edited', date(card.updated_at)],
    ['Card text tokens', `≈ ${tokens.toLocaleString()}`],
    ['Card version', d.character_version],
  ].filter(([, value]) => typeof value === 'string' && value.trim()).map(([label, value]) => {
    const row = element('div', 'cc-preview-meta__row');
    row.append(element('dt', '', label), element('dd', '', value));
    return row;
  }));
  $('fields').replaceChildren();
  tagField(textList(d.tags));
  field('Creator', d.creator, false);
  field('Description', d[fieldKey(d, 'description')]);
  field('Personality', d.personality);
  field('Scenario', d[fieldKey(d, 'scenario')]);
  field('Creator notes', d.creator_notes);
  field('System prompt', d.system_prompt);
  field('First message', d[fieldKey(d, 'first_mes')]);
  textList(d.alternate_greetings).forEach((value, i) => field(`Alternate greeting ${i + 1}`, value));
  field('Example messages', d[fieldKey(d, 'mes_example')]);
  field('Post-history instructions', d.post_history_instructions);
  // Rank after the preview is on screen.
  similarCards.show([]);
  setTimeout(() => {
    if (currentCard?.id === card.id) similarCards.show(tagSearch.similar(card.id));
  });
}

async function loadConcepts(id) {
  const request = ++conceptRequest;
  similarConcepts.show([]);
  try {
    const cards = await GetSimilarConcepts(id);
    if (request === conceptRequest && currentCard?.id === id) {
      similarConcepts.show((cards ?? []).map(card => ({card})));
    }
  } catch {
    // Concepts are optional. Keep the preview and the tag matches available.
  }
}

async function loadLorebook(card, request) {
  const lore = $('lorebook-status');
  $('open-linked-book').hidden = !card.lorebook;
  lore.classList.remove('is-error');
  if (!card.lorebook) {
    lore.textContent = 'No lorebook linked.';
    return;
  }
  const { id, revision, pinned_revision: pin } = card.lorebook;
  const link = pin ? `Pinned to revision ${pin}` : `Follows latest · Revision ${revision}`;
  lore.textContent = link;
  try {
    const book = await GetLorebook(id, revision);
    if (request === detailRequest) lore.textContent = `${book.title} · ${link}`;
  } catch (error) {
    if (request !== detailRequest) return;
    lore.classList.add('is-error');
    lore.textContent = `${link}. Could not read the lorebook title. ${errorText(error)}`;
  }
}

async function openCard(summary, button) {
  const request = ++detailRequest;
  currentCard = null;
  opener = button;
  $('library').hidden = true;
  $('detail').hidden = false;
  $('card-preview').hidden = true;
  $('save-notice').hidden = true;
  cardVersions.clear();
  cardConversations.clear();
  showRating();
  likeButton.disabled = dislikeButton.disabled = true;
  $('edit-card').hidden = exportButton.hidden = deleteButton.hidden = true;
  $('detail-status').hidden = false;
  $('detail-status').classList.remove('is-error');
  $('detail-status').textContent = `Loading ${summary.title}…`;
  $('detail-scroll').scrollTop = 0;
  $('back').textContent = cardTrail.length ? '← Back' : detailReturn ? '← Duplicates' : '← Library';
  $('back').focus();
  try {
    const card = await GetCard(summary.id);
    if (request !== detailRequest) return;
    $('card-gallery').open = $('similar-concepts').open = false;
    $('card-info-details').open = $('private-note-preview').open = $('card-lorebook').open = true;
    showCard(card);
    currentCard = card;
    likeButton.disabled = dislikeButton.disabled = ratingSaving;
    $('detail-status').hidden = true;
    $('card-preview').hidden = false;
    $('edit-card').hidden = exportButton.hidden = deleteButton.hidden = false;
    void loadLorebook(card, request);
    void loadConcepts(card.id);
    void cardVersions.load(card, () => request === detailRequest && currentCard === card);
    void cardConversations.load(card, () => request === detailRequest && currentCard === card);
  } catch (error) {
    if (request !== detailRequest) return;
    $('detail-status').classList.add('is-error');
    $('detail-status').textContent = `Could not load the card. ${errorText(error)}`;
  }
}

function numberGreetings() {
  for (const [i, row] of Array.from(greetings.children).entries()) {
    row.querySelector('label > span').textContent = `Alternate greeting ${i + 1}`;
    row.querySelector('button').setAttribute('aria-label', `Remove alternate greeting ${i + 1}`);
  }
}

function addGreeting(value = '') {
  const row = element('div', 'greeting-row');
  const label = element('label', 'form-group');
  const input = element('textarea', 'ccm-textarea');
  input.rows = 3;
  input.value = value;
  label.append(element('span'), input);
  const remove = element('button', 'ccm-btn ccm-btn--secondary', 'Remove greeting');
  remove.type = 'button';
  remove.addEventListener('click', () => {
    const focus = row.nextElementSibling?.querySelector('textarea') || $('add-greeting');
    row.remove();
    numberGreetings();
    focus.focus();
  });
  row.append(label, remove);
  greetings.append(row);
  return input;
}

function editorValues() {
  return {
    ...Object.fromEntries(new FormData(editor)),
    alternate_greetings: Array.from(greetings.querySelectorAll('textarea'), input => input.value),
  };
}

function startEdit() {
  if (!currentCard) return;
  if (!currentCard.edit_version) {
    $('detail-status').textContent = 'Restart the companion with the current build before editing cards.';
    $('detail-status').classList.add('is-error');
    $('detail-status').hidden = false;
    return;
  }
  const data = cardData(currentCard);
  for (const input of editor.querySelectorAll('[name]')) {
    const value = input.name === 'privateNote' ? currentCard.metadata?.privateNote : data[fieldKey(data, input.name)];
    input.value = input.name === 'tags' ? textList(value).join(', ') : (typeof value === 'string' ? value : '');
  }
  greetings.replaceChildren();
  for (const value of textList(data.alternate_greetings)) addGreeting(value);
  numberGreetings();
  editBase = editorValues();
  $('editor-title').textContent = `Edit ${currentCard.title}`;
  $('detail-mode').textContent = 'Edit card';
  $('card-preview').hidden = true;
  $('edit-card').hidden = exportButton.hidden = deleteButton.hidden = true;
  $('detail-status').hidden = true;
  $('save-notice').hidden = true;
  editorStatus.textContent = '';
  editor.hidden = false;
  $('detail-scroll').scrollTop = 0;
  $('edit-name').focus({ preventScroll: true });
}

function stopEdit() {
  editor.hidden = true;
  editor.reset();
  greetings.replaceChildren();
  editBase = undefined;
  $('detail-mode').textContent = 'Card preview';
  $('card-preview').hidden = false;
  $('edit-card').hidden = exportButton.hidden = deleteButton.hidden = false;
  $('detail-scroll').scrollTop = 0;
  $('edit-card').focus();
}

function hasDraft() {
  return editBase && JSON.stringify(editorValues()) !== JSON.stringify(editBase);
}

function leaveEditor(action) {
  if (saving || exporting || deleting || ratingSaving || discardDialog.open || deleteDialog.open) return;
  if (!editor.hidden && hasDraft()) {
    discardAction = action;
    discardDialog.returnValue = '';
    discardDialog.showModal();
    return;
  }
  action();
}

async function saveCard(event) {
  event.preventDefault();
  if (saving || !editBase || !currentCard) return;
  if (!hasDraft()) {
    stopEdit();
    return;
  }
  const changes = editorValues();
  const fields = {};
  const data = cardData(currentCard);
  let note = null;
  for (const [name, value] of Object.entries(changes)) {
    if (JSON.stringify(editBase[name]) === JSON.stringify(value)) continue;
    switch (name) {
      case 'privateNote': note = value; break;
      case 'tags': fields.tags = value.split(',').map(tag => tag.trim()).filter(Boolean); break;
      case 'alternate_greetings': fields.alternate_greetings = textList(value); break;
      default: fields[fieldKey(data, name)] = value;
    }
  }
  saving = true;
  $('editor-inputs').disabled = $('save-card').disabled = $('cancel-edit').disabled = $('back').disabled = true;
  editorStatus.classList.remove('is-error');
  editorStatus.textContent = 'Saving…';
  let saved;
  try {
    saved = await SaveCardEdits(currentCard.id, currentCard.edit_version, fields, note);
  } catch (error) {
    editorStatus.classList.add('is-error');
    editorStatus.textContent = `Your edits are still in the form. Could not save: ${errorText(error)}`;
  } finally {
    saving = false;
    $('editor-inputs').disabled = $('save-card').disabled = $('cancel-edit').disabled = $('back').disabled = false;
  }
  if (!saved) {
    $('save-card').focus({ preventScroll: true });
    return;
  }
  currentCard = saved;
  detailChanged = true;
  const summary = cards.find(card => card.id === saved.id);
  if (summary) {
    const { title, updated_at, cover_asset, tags } = saved;
    const changed = summary.title !== title || summary.updated_at !== updated_at || summary.cover_asset !== cover_asset ||
      JSON.stringify(summary.tags) !== JSON.stringify(tags);
    if (changed) {
      Object.assign(summary, { title, updated_at, cover_asset, tags });
      tagSearch.setCards(cards);
      gridChanged = true;
    }
  }
  stopEdit();
  showCard(saved);
  notice('Changes saved to the shared library.');
  const request = ++detailRequest;
  void loadLorebook(saved, request);
  void loadConcepts(saved.id);
  void cardVersions.load(saved, () => request === detailRequest && currentCard === saved);
  void cardConversations.load(saved, () => request === detailRequest && currentCard === saved);
}

function notice(text, error = false) {
  const node = $('save-notice');
  node.textContent = text;
  node.classList.toggle('is-error', error);
  node.hidden = false;
}

async function setRating(choice) {
  if (!currentCard || ratingSaving || exporting || deleting || !editor.hidden) return;
  const card = currentCard;
  const next = card.rating === choice ? '' : choice;
  ratingSaving = true;
  likeButton.disabled = dislikeButton.disabled = true;
  $('back').disabled = $('edit-card').disabled = exportButton.disabled = deleteButton.disabled = true;
  try {
    const saved = await SetCardRating(card.id, next, card.rating || '');
    if (card !== currentCard) return;
    card.rating = saved.rating || '';
    const summary = cards.find(item => item.id === saved.id);
    if (summary && (summary.rating || '') !== card.rating) {
      summary.rating = card.rating;
      gridChanged = true;
    }
    showRating(card.rating);
    notice(card.rating ? `Marked as ${card.rating === 'like' ? 'liked' : 'disliked'}.` : 'Rating cleared.');
  } catch (error) {
    // Another client can have changed the rating. Show the saved one before a retry.
    const fresh = await GetCard(card.id).catch(() => null);
    if (card === currentCard) {
      if (fresh) {
        card.rating = fresh.rating || '';
        const summary = cards.find(item => item.id === card.id);
        if (summary && (summary.rating || '') !== card.rating) {
          summary.rating = card.rating;
          gridChanged = true;
        }
        showRating(card.rating);
      }
      notice(`Could not save the rating. ${errorText(error)}`, true);
    }
  } finally {
    ratingSaving = false;
    if (!deleting && !exporting) {
      likeButton.disabled = dislikeButton.disabled = false;
      $('back').disabled = $('edit-card').disabled = exportButton.disabled = deleteButton.disabled = false;
    }
  }
}

async function deleteCurrentCard() {
  if (!currentCard || deleting || exporting || ratingSaving || !editor.hidden) return;
  const card = currentCard;

  deleting = true;
  deleteButton.disabled = $('back').disabled = $('edit-card').disabled = exportButton.disabled =
    $('open-linked-book').disabled = $('manage-linked-book').disabled =
    likeButton.disabled = dislikeButton.disabled = true;
  notice(`Deleting ${card.title}…`);
  try {
    await DeleteCard(card.id);
  } catch (error) {
    notice(`Could not delete the card. ${errorText(error)}`, true);
    return;
  } finally {
    deleting = false;
    deleteButton.disabled = $('back').disabled = $('edit-card').disabled = exportButton.disabled =
      $('open-linked-book').disabled = $('manage-linked-book').disabled = false;
    likeButton.disabled = dislikeButton.disabled = ratingSaving;
    deleteButton.focus();
  }
  cards = cards.filter(item => item.id !== card.id);
  tagSearch.setCards(cards);
  gridChanged = true;
  detailChanged = true;
  leaveCard();
}

async function exportCard(format) {
  if (!currentCard || !editor.hidden || exporting || ratingSaving || deleting || galleryTools.disabled) return;
  exporting = true;
  galleryTools.disabled = true;
  exportButton.disabled = deleteButton.disabled = $('edit-card').disabled = $('back').disabled =
    $('open-linked-book').disabled = $('manage-linked-book').disabled =
    likeButton.disabled = dislikeButton.disabled = true;
  const label = format === 'charx' ? 'CharX' : 'PNG';
  notice(`Exporting ${label}…`);
  try {
    const exported = await (format === 'charx' ? ExportCharX(currentCard.id) : ExportPNG(currentCard.id));
    notice(exported ? `${label} exported.` : 'Export cancelled.');
  } catch (error) {
    notice(`Could not export the ${label}. ${errorText(error)}`, true);
  } finally {
    exporting = false;
    galleryTools.disabled = false;
    exportButton.disabled = deleteButton.disabled = $('edit-card').disabled = $('back').disabled =
      $('open-linked-book').disabled = $('manage-linked-book').disabled = false;
    likeButton.disabled = dislikeButton.disabled = ratingSaving;
    exportButton.focus();
  }
}

function leaveCard() {
  while (cardTrail.length) {
    const id = cardTrail.pop();
    const previous = cards.find(card => card.id === id);
    if (!previous) continue;
    if (!editor.hidden) stopEdit();
    void openCard(previous, opener);
    return;
  }
  closeCard();
}

function discardDetailReturn() {
  const handle = detailReturn;
  detailReturn = null;
  detailChanged = false;
  handle?.closeDuplicates();
}

function closeCard() {
  if (!editor.hidden) stopEdit();
  ++detailRequest;
  const returnHandle = detailReturn;
  const changed = detailChanged;
  detailReturn = null;
  detailChanged = false;
  currentCard = null;
  cardTrail = [];
  similarCards.show([]);
  similarConcepts.show([]);
  cardVersions.clear();
  cardConversations.clear();
  $('detail').hidden = true;
  $('portrait').replaceChildren();
  $('gallery-images').replaceChildren();
  $('fields').replaceChildren();
  $('private-note-text').textContent = '';
  if (returnHandle) {
    returnHandle.returnToDuplicates(changed);
    return;
  }
  $('library').hidden = false;
  if (gridChanged) {
    const id = opener?.dataset.cardId;
    renderGrid();
    opener = id && list.querySelector(`[data-card-id="${CSS.escape(id)}"]`);
    gridChanged = false;
  }
  (opener?.isConnected ? opener : search).focus();
}

function resetPage() {
  page = 0;
  renderGrid();
}

function browseTag(tag, cardId, trail = []) {
  tagTrail.push({ ...tagSearch.state, order: sort.value, page, cardId, trail });
  tagSearch.select(tag);
  resetPage();
}

function leaveTag() {
  const previous = tagTrail.pop();
  tagSearch.restore(previous);
  sort.value = previous.order;
  page = previous.page;
  renderGrid();
  const card = cards.find(item => item.id === previous.cardId);
  if (!card) return;
  cardTrail = previous.trail;
  void openCard(card, list.querySelector(`[data-card-id="${CSS.escape(cardTrail[0] ?? card.id)}"]`));
}

search.addEventListener('input', resetPage);
sort.addEventListener('change', resetPage);
ratingFilter.addEventListener('change', resetPage);
likeButton.addEventListener('click', () => void setRating('like'));
dislikeButton.addEventListener('click', () => void setRating('dislike'));
$('previous').addEventListener('click', () => {
  --page;
  renderGrid();
  if ($('previous').disabled) $('next').focus();
});
$('next').addEventListener('click', () => {
  ++page;
  renderGrid();
  if ($('next').disabled) $('previous').focus();
});
$('refresh').addEventListener('click', () => void refresh());
importCardsButton.addEventListener('click', () => void importFiles('card', importCardsButton));
importLorebooksButton.addEventListener('click', () => void importFiles('lorebook', importLorebooksButton));
$('show-gallery').addEventListener('click', () => {
  $('card-gallery').open = true;
  const title = $('gallery-title');
  title.scrollIntoView({ block: 'start' });
  title.focus({ preventScroll: true });
});
$('edit-card').addEventListener('click', startEdit);
exportButton.addEventListener('click', () => {
  if (!currentCard || !editor.hidden || exporting || ratingSaving || deleting || galleryTools.disabled || exportDialog.open) return;
  const count = (currentCard.gallery_assets ?? []).length;
  if (!count) {
    void exportCard('png');
    return;
  }
  const images = `${count} gallery ${count === 1 ? 'image' : 'images'}`;
  $('export-description').textContent = `This character has ${count} additional gallery ${count === 1 ? 'image' : 'images'}.`;
  $('export-gallery-included').textContent = `✓ All ${images}`;
  $('export-gallery-omitted').textContent = `✕ Does not include ${images}`;
  $('export-charx-lorebook').hidden = $('export-png-lorebook').hidden = !currentCard.lorebook;
  $('export-charx').checked = true;
  exportDialog.returnValue = '';
  exportDialog.showModal();
  $('export-charx').focus();
});
exportDialog.addEventListener('close', () => {
  if (exportDialog.returnValue === 'export') {
    void exportCard($('export-charx').checked ? 'charx' : 'png');
  } else {
    exportButton.focus();
  }
});
deleteButton.addEventListener('click', () => {
  if (!currentCard || deleteDialog.open) return;
  $('delete-title').textContent = `Delete “${currentCard.title}”?`;
  deleteDialog.returnValue = '';
  deleteDialog.showModal();
});
deleteDialog.addEventListener('close', () => {
  if (deleteDialog.returnValue === 'delete') void deleteCurrentCard();
});
function showOriginCard(origin) {
  const { card_id: id, card_title: title } = origin;
  discardDetailReturn();
  cardTrail = [];
  void openCard({ id, title }, list.querySelector(`[data-card-id="${CSS.escape(id)}"]`));
}

async function updateConversationsButton() {
  $('browse-conversations').hidden = !(await conversationsSupported());
}

function openCardConversations(card, initialConversationId) {
  $('detail').hidden = true;
  openConversations({
    getCards: () => cards,
    initialConversationId,
    backLabel: '← Card',
    onClose: () => {
      $('detail').hidden = false;
      $('card-conversations-open').focus();
      if (currentCard?.id === card.id) {
        const request = detailRequest;
        void cardConversations.load(currentCard, () => request === detailRequest && currentCard?.id === card.id);
      }
    },
  });
}

$('browse-conversations').addEventListener('click', () => {
  $('library').hidden = true;
  openConversations({ getCards: () => cards, onClose: () => {
    $('library').hidden = false;
    $('browse-conversations').focus();
  } });
});

$('browse-lorebooks').addEventListener('click', () => {
  $('library').hidden = true;
  openLorebooks({ onOpenOrigin: showOriginCard, onClose: () => {
    $('library').hidden = false;
    $('browse-lorebooks').focus();
  } });
});
$('review-duplicates').addEventListener('click', () => {
  const scroll = $('content-scroll').scrollTop;
  $('library').hidden = true;
  openDuplicates({
    getCards: () => cards,
    refreshLibrary: async () => {
      await refresh();
      if (status.classList.contains('is-error')) throw new Error(status.textContent);
    },
    onOpenCard: (card, handle) => {
      cardTrail = [];
      detailReturn = handle;
      detailChanged = false;
      void openCard(card, null);
    },
    onClose: () => {
      $('library').hidden = false;
      if (gridChanged) {
        renderGrid();
        gridChanged = false;
      }
      $('content-scroll').scrollTop = scroll;
      $('review-duplicates').focus({ preventScroll: true });
    },
  });
});
$('manage-linked-book').addEventListener('click', () => {
  if (!currentCard) return;
  openLorebookLink(currentCard, saved => {
    currentCard = saved;
    detailChanged = true;
    void loadLorebook(saved, ++detailRequest);
    $('manage-linked-book').focus();
  });
});
$('open-linked-book').addEventListener('click', () => {
  const card = currentCard;
  if (!card?.lorebook) return;
  $('detail').hidden = true;
  openLorebooks({
    id: card.lorebook.id,
    revision: card.lorebook.revision,
    onOpenOrigin: showOriginCard,
    onClose: async () => {
      $('detail').hidden = false;
      $('open-linked-book').focus();
      if (card.lorebook.pinned_revision) return;
      const request = ++detailRequest;
      try {
        const saved = await GetCard(card.id);
        if (request === detailRequest) {
          currentCard = saved;
          void loadLorebook(saved, request);
          void loadConcepts(saved.id);
        }
      } catch (error) {
        if (request === detailRequest) notice(`Could not refresh the card. ${errorText(error)}`, true);
      }
    }
  });
});
$('back').addEventListener('click', () => leaveEditor(leaveCard));
$('cancel-edit').addEventListener('click', () => leaveEditor(stopEdit));
$('add-greeting').addEventListener('click', () => {
  const input = addGreeting();
  numberGreetings();
  input.focus();
});
editor.addEventListener('submit', saveCard);
discardDialog.addEventListener('close', () => {
  if (discardDialog.returnValue === 'discard') discardAction?.();
  discardAction = undefined;
});
document.addEventListener('keydown', event => {
  if (event.key !== 'Escape' || $('detail').hidden || deleteDialog.open || discardDialog.open || exportDialog.open || $('book-link-dialog').open || event.defaultPrevented) return;
  event.preventDefault();
  leaveEditor(editor.hidden ? leaveCard : stopEdit);
});
window.addEventListener('beforeunload', event => {
  if (saving || exporting || deleting || ratingSaving || hasDraft() || hasLorebookDraft()) {
    event.preventDefault();
    event.returnValue = true;
  }
});
void refresh();
