import { CompareDuplicateCards, ScanDuplicates } from './bindings/github.com/atayarani/character-cabinet/internal/desktop/library.js';
import * as Desktop from './bindings/github.com/atayarani/character-cabinet/internal/desktop/library.js';

const $ = id => document.getElementById(id);
const shaPattern = /^[a-f0-9]{64}$/;
const normalizeTag = text => text.normalize('NFKC').trim().toLowerCase();
const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' });
const compareText = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' }).compare;

const el = (tag, className, text) => {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
};
const formatDate = ms => Number.isFinite(ms) && Math.abs(ms) <= 8.64e15 ? dateFormat.format(ms) : 'Unknown';
const shortID = value => typeof value === 'string' && value.length > 12 ? `${value.slice(0, 8)}…` : (value || '—');
const errorText = error => error?.message || String(error);
const groupKey = group => [...(group.card_ids ?? [])].sort().join('|');

export function summarizeDuplicates(groups) {
  const cards = new Set();
  let exactPairs = 0;
  let nearPairs = 0;
  let conflictGroups = 0;
  for (const group of groups ?? []) {
    for (const id of group.card_ids ?? []) cards.add(id);
    let hasConflict = false;
    for (const pair of group.pairs ?? []) {
      if (pair.classification === 'exact') exactPairs++;
      else nearPairs++;
      if (pair.metadata_conflict || pair.lorebook_conflict) hasConflict = true;
    }
    if (hasConflict) conflictGroups++;
  }
  const groupCount = (groups ?? []).length;
  return {
    groups: groupCount,
    cards: cards.size,
    redundant: Math.max(0, cards.size - groupCount),
    exactPairs,
    nearPairs,
    conflictGroups,
  };
}

export function diffTags(tagsA, tagsB) {
  const toMap = list => {
    const map = new Map();
    for (const raw of Array.isArray(list) ? list : []) {
      if (typeof raw !== 'string') continue;
      const key = normalizeTag(raw);
      if (!key) continue;
      if (!map.has(key)) map.set(key, raw.trim());
    }
    return map;
  };
  const mapA = toMap(tagsA);
  const mapB = toMap(tagsB);
  const onlyA = [];
  const onlyB = [];
  let shared = 0;
  for (const [key, label] of mapA) {
    if (mapB.has(key)) shared++;
    else onlyA.push(label);
  }
  for (const [key, label] of mapB) {
    if (!mapA.has(key)) onlyB.push(label);
  }
  onlyA.sort(compareText);
  onlyB.sort(compareText);
  const rawA = Array.isArray(tagsA) ? tagsA : [];
  const rawB = Array.isArray(tagsB) ? tagsB : [];
  const rawEqual = rawA.length === rawB.length && rawA.every((value, i) => value === rawB[i]);
  return {
    countA: rawA.length,
    countB: rawB.length,
    uniqueCountA: mapA.size,
    uniqueCountB: mapB.size,
    shared,
    onlyA,
    onlyB,
    rawEqual,
    normalizedEqual: onlyA.length === 0 && onlyB.length === 0,
  };
}

function groupSummary(group, cardMap) {
  const ids = group.card_ids ?? [];
  const titles = [...new Set(ids.map(id => cardMap.get(id)?.title || shortID(id)))];
  let exact = 0;
  let near = 0;
  let metaConflict = false;
  let loreConflict = false;
  for (const pair of group.pairs ?? []) {
    if (pair.classification === 'exact') exact++;
    else near++;
    if (pair.metadata_conflict) metaConflict = true;
    if (pair.lorebook_conflict) loreConflict = true;
  }
  const kind = exact && near ? `Mixed (${exact} exact, ${near} near)` : exact ? 'Exact duplicate' : 'Near-duplicate';
  const conflicts = [];
  if (metaConflict) conflicts.push('metadata');
  if (loreConflict) conflicts.push('lorebook');
  return {
    title: titles.length === 1 ? titles[0] : `${titles[0]} + ${titles.length - 1} more`,
    kind,
    conflicts,
    hasConflict: conflicts.length > 0,
    redundant: Math.max(0, ids.length - 1),
  };
}

function findPair(group, idA, idB) {
  return (group?.pairs ?? []).find(pair => {
    const [x, y] = pair.card_ids ?? [];
    return (x === idA && y === idB) || (x === idB && y === idA);
  });
}

function thumbNode(asset, label, className = 'dup-thumb') {
  const frame = el('div', className);
  const placeholder = el('span', 'art-placeholder', /^./u.exec(label.trim())?.[0]?.toUpperCase() || '?');
  placeholder.setAttribute('aria-hidden', 'true');
  frame.append(placeholder);
  if (typeof asset === 'string' && shaPattern.test(asset)) {
    const img = el('img', 'card-avatar');
    img.alt = '';
    img.loading = 'lazy';
    img.decoding = 'async';
    img.draggable = false;
    img.addEventListener('load', () => {
      img.classList.add('is-loaded');
      placeholder.hidden = true;
    }, { once: true });
    img.addEventListener('error', () => img.remove(), { once: true });
    img.src = `/library-assets/thumb/${asset}`;
    frame.append(img);
  }
  return frame;
}

function hashBadge(asset) {
  if (!asset) return el('span', 'dup-muted', 'No cover asset');
  const code = el('code', 'dup-hash', shortID(asset));
  code.title = asset;
  return code;
}

function makeSection(title, noteText) {
  const section = el('section', 'dup-section');
  section.append(el('h3', '', title));
  if (noteText) section.append(el('p', 'dup-section-note', noteText));
  return section;
}

function sideBySide(label, nodeA, nodeB, changed = true) {
  const row = el('div', changed ? 'dup-diff-row is-diff' : 'dup-diff-row');
  if (label) row.append(el('div', 'dup-diff-label', label));
  const cols = el('div', 'dup-cols');
  const a = el('div', 'dup-col');
  a.append(el('span', 'dup-col-head', 'Card A'), nodeA);
  const b = el('div', 'dup-col');
  b.append(el('span', 'dup-col-head', 'Card B'), nodeB);
  cols.append(a, b);
  row.append(cols);
  return row;
}

function textValue(text, raw = false) {
  return el('div', raw ? 'dup-value dup-raw' : 'dup-value', text || '(empty)');
}

function lorebookNode(book, fullID = false) {
  if (!book) return el('div', 'dup-value dup-muted', 'None');
  const wrap = el('div', 'dup-value');
  const title = book.title ? `${book.title} ` : '';
  const mode = book.pinned_revision != null ? `Pinned to revision ${book.pinned_revision} · Resolved revision ${book.revision ?? 'Unknown'}` : `Follows latest · Resolved revision ${book.revision ?? 'Unknown'}`;
  wrap.append(el('div', '', `${title}(${fullID ? book.id : shortID(book.id)})`), el('div', 'dup-muted', mode));
  if (book.error) wrap.append(el('div', 'dup-inline-error', `Could not read title: ${book.error}`));
  return wrap;
}

function galleryList(assets, title, label) {
  if (!assets.length) return el('div', 'dup-muted', 'None');
  const list = el('ul', 'dup-gallery-list');
  for (const asset of assets) {
    const item = el('li');
    item.append(thumbNode(asset, title, 'dup-gallery-thumb'));
    const code = el('code', 'dup-hash', shortID(asset));
    code.title = asset;
    item.append(code);
    item.setAttribute('aria-label', `${label} ${shortID(asset)}`);
    list.append(item);
  }
  return list;
}

function importList(side, sharedSet) {
  const wrap = el('div', 'dup-value');
  if (side.imports_error) {
    wrap.append(el('p', 'dup-inline-error', `Could not load imports: ${side.imports_error}`));
    return wrap;
  }
  if (!side.imports?.length) {
    wrap.append(el('span', 'dup-muted', 'No import receipts recorded.'));
    return wrap;
  }
  const ul = el('ul', 'dup-import-list');
  for (const imp of side.imports) {
    const li = el('li', sharedSet.has(imp.asset) ? 'dup-import-item is-shared' : 'dup-import-item');
    const head = `${imp.kind} · ${formatDate(imp.imported_at)}`;
    li.append(el('div', 'dup-import-head', head));
    const assetRow = el('div', 'dup-import-meta');
    assetRow.append('Original asset: ');
    const code = el('code', 'dup-hash', shortID(imp.asset));
    code.title = imp.asset;
    assetRow.append(code);
    if (sharedSet.has(imp.asset)) assetRow.append(' (shared)');
    li.append(assetRow);
    const sourceParts = [imp.site, imp.remote_id ? `ID ${imp.remote_id}` : '', imp.filename].filter(Boolean);
    if (sourceParts.length) li.append(el('div', 'dup-import-meta', `Source: ${sourceParts.join(' · ')}`));
    if (imp.url) li.append(el('div', 'dup-import-meta dup-break', imp.url));
    if (imp.lorebook_id) {
      li.append(el('div', 'dup-import-meta', `Imported lorebook: ${shortID(imp.lorebook_id)} (rev ${imp.lorebook_revision ?? '?'})`));
    }
    ul.append(li);
  }
  wrap.append(ul);
  if (side.imports_truncated) {
    wrap.append(el('p', 'dup-muted', 'Showing the first 1,000 import receipts.'));
  }
  return wrap;
}

function ardiaNode(side, checked) {
  if (!checked) return el('div', 'dup-value dup-muted', 'Not checked on this companion.');
  if (side.ardia_error) return el('div', 'dup-value dup-inline-error', `Could not check receipt: ${side.ardia_error}`);
  if (!side.ardia_receipt) return el('div', 'dup-value dup-muted', 'None');
  const wrap = el('div', 'dup-value');
  wrap.append(el('div', '', `Source ID: ${side.ardia_receipt.source_id}`));
  wrap.append(el('div', 'dup-muted', `Copied: ${formatDate(side.ardia_receipt.copied_at)}`));
  wrap.append(el('div', side.ardia_receipt.metadata_changed ? 'dup-warn-text' : 'dup-muted',
    side.ardia_receipt.metadata_changed ? 'Private metadata changed after migration copy.' : 'Private metadata matches migration snapshot.'));
  return wrap;
}

function tagChips(tags, className) {
  if (!tags.length) return el('span', 'dup-muted', 'None');
  const ul = el('ul', 'dup-tag-list');
  for (const tag of tags) ul.append(el('li', className, tag));
  return ul;
}

function renderComparison(container, cmp, scannedPair) {
  const nodes = [];
  const banner = el('div', `dup-match-banner is-${cmp.classification}`);
  const classLabels = {
    exact: 'Exact duplicate',
    near: 'Near-duplicate',
    different: 'No longer matching',
  };
  banner.append(el('strong', '', classLabels[cmp.classification] || cmp.classification));
  banner.append(el('p', '', cmp.match_reason));
  if (scannedPair && (
    scannedPair.classification !== cmp.classification ||
    Boolean(scannedPair.metadata_conflict) !== cmp.metadata_conflict ||
    Boolean(scannedPair.lorebook_conflict) !== cmp.lorebook_conflict
  )) {
    banner.append(el('p', 'dup-warn-text', 'One or both cards changed since the last scan. Rescan to refresh group counts.'));
  }
  banner.append(el('p', 'dup-muted', 'Matching cards can still differ in covers, original files, notes, lorebooks, or migration receipts.'));
  nodes.push(banner);

  const conflicts = [];
  if (cmp.metadata_conflict) conflicts.push('Private metadata differs between these cards.');
  if (cmp.private_note_conflict) conflicts.push('Private notes differ between these cards.');
  if (cmp.lorebook_conflict && cmp.lorebook_note) conflicts.push(cmp.lorebook_note);
  if (cmp.ardia_conflict && cmp.ardia_note) conflicts.push(cmp.ardia_note);
  if (cmp.lossy_or_ambiguous) conflicts.push('One or both records contain repeated JSON keys or non-standard Unicode. Raw JSON is shown for affected sections.');
  if (conflicts.length) {
    const box = el('div', 'dup-conflict-banner');
    box.append(el('strong', '', 'Potential conflicts'));
    const ul = el('ul');
    for (const line of conflicts) ul.append(el('li', '', line));
    box.append(ul);
    nodes.push(box);
  }

  // 1. Overview & Covers
  const coverNote = cmp.cover_equal
    ? (cmp.card_a.cover_asset ? 'Cover asset bytes are identical.' : 'Neither card has a cover asset.')
    : 'Cover asset bytes differ. Different files can still look visually identical.';
  const coverSection = makeSection('Overview and covers', coverNote);
  const sideCard = side => {
    const box = el('div', 'dup-card-head');
    box.append(thumbNode(side.cover_asset, side.title || 'Card'));
    const meta = el('div', 'dup-card-head-meta');
    const titleRow = el('div', 'dup-card-title');
    titleRow.append(cardLink(side.id, side.title || 'Untitled card'));
    meta.append(titleRow);
    const idLine = el('div', 'dup-muted');
    idLine.append('Card ID: ');
    const idCode = el('code', 'dup-hash', shortID(side.id));
    idCode.title = side.id;
    idLine.append(idCode);
    meta.append(idLine);
    meta.append(el('div', 'dup-muted', `Created ${formatDate(side.created_at)} · Edited ${formatDate(side.updated_at)}`));
    const coverLine = el('div', 'dup-muted');
    coverLine.append('Cover asset: ', hashBadge(side.cover_asset));
    meta.append(coverLine);
    box.append(meta);
    return box;
  };
  coverSection.append(sideBySide('', sideCard(cmp.card_a), sideCard(cmp.card_b), !cmp.cover_equal));
  nodes.push(coverSection);

  // 2. Tags
  const td = diffTags(cmp.card_a.tags, cmp.card_b.tags);
  let tagNote = '';
  if (td.rawEqual) tagNote = `Identical tags (${td.countA}).`;
  else if (td.normalizedEqual) tagNote = `Same normalized tag set (${td.shared}), but raw tags differ in spelling, order, or duplicates (${td.countA} vs ${td.countB}).`;
  else tagNote = `${td.shared} shared normalized tag${td.shared === 1 ? '' : 's'} · Card A has ${td.countA} (${td.onlyA.length} unique) · Card B has ${td.countB} (${td.onlyB.length} unique).`;
  const tagSection = makeSection('Tags', tagNote);
  if (!td.rawEqual && !td.normalizedEqual) {
    tagSection.append(sideBySide('Unique tags', tagChips(td.onlyA, 'dup-tag is-only'), tagChips(td.onlyB, 'dup-tag is-only'), true));
  } else if (!td.rawEqual && td.normalizedEqual) {
    tagSection.append(sideBySide('Raw tags', tagChips(cmp.card_a.tags ?? [], 'dup-tag'), tagChips(cmp.card_b.tags ?? [], 'dup-tag'), true));
  }
  nodes.push(tagSection);

  // 3. Working document fields
  const docSection = makeSection('Working character text and fields');
  if (cmp.identical_fields?.length) {
    docSection.append(el('p', 'dup-identical-line', `Identical fields (not repeated): ${cmp.identical_fields.join(', ')}.`));
  }
  if (!cmp.document_diffs?.length) {
    docSection.append(el('p', 'dup-muted', cmp.tags_only_difference ? 'All non-tag working document fields are identical.' : 'Complete working documents are identical.'));
  } else {
    for (const diff of cmp.document_diffs) {
      docSection.append(sideBySide(diff.label, textValue(diff.value_a, diff.raw), textValue(diff.value_b, diff.raw), true));
    }
  }
  nodes.push(docSection);

  // 4. Private notes & metadata
  const metaSection = makeSection('Private notes and metadata', cmp.metadata_note || (cmp.metadata_conflict ? '' : 'Private metadata is identical.'));
  if (cmp.private_note_conflict) {
    metaSection.append(sideBySide('Private notes', textValue(cmp.card_a.private_note || '(none)'), textValue(cmp.card_b.private_note || '(none)'), true));
  } else if (cmp.card_a.has_private_note) {
    metaSection.append(el('p', 'dup-muted', 'Private notes are identical (not repeated).'));
  }
  for (const diff of cmp.metadata_diffs ?? []) {
    metaSection.append(sideBySide(diff.label, textValue(diff.value_a, diff.raw), textValue(diff.value_b, diff.raw), true));
  }
  nodes.push(metaSection);

  // 5. Linked lorebook
  const loreNote = cmp.lorebook_conflict ? cmp.lorebook_note : (cmp.card_a.lorebook ? 'Both cards share the same lorebook link and resolved revision.' : 'Neither card has a linked lorebook.');
  const loreSection = makeSection('Linked lorebook', loreNote);
  if (cmp.lorebook_conflict) {
    loreSection.append(sideBySide('', lorebookNode(cmp.card_a.lorebook), lorebookNode(cmp.card_b.lorebook), true));
  } else if (cmp.card_a.lorebook) {
    loreSection.append(lorebookNode(cmp.card_a.lorebook));
  }
  nodes.push(loreSection);

  // 6. Gallery images
  const gShared = cmp.gallery_shared?.length ?? 0;
  const gOnlyA = cmp.gallery_only_a ?? [];
  const gOnlyB = cmp.gallery_only_b ?? [];
  const galleryNote = !gShared && !gOnlyA.length && !gOnlyB.length
    ? 'Neither card has gallery images.'
    : `${gShared} shared image${gShared === 1 ? '' : 's'} · ${gOnlyA.length} only on Card A · ${gOnlyB.length} only on Card B.`;
  const gallerySection = makeSection('Gallery images', galleryNote);
  if (gOnlyA.length || gOnlyB.length) {
    gallerySection.append(sideBySide('Images unique to each card',
      galleryList(gOnlyA, cmp.card_a.title || 'Card A', 'Card A gallery image'),
      galleryList(gOnlyB, cmp.card_b.title || 'Card B', 'Card B gallery image'), true));
  }
  nodes.push(gallerySection);

  // 7. Original files & import history
  const sharedOriginals = new Set(cmp.shared_originals ?? []);
  const importSection = makeSection('Original files and import history', cmp.provenance_note);
  importSection.append(sideBySide('Import receipts', importList(cmp.card_a, sharedOriginals), importList(cmp.card_b, sharedOriginals), sharedOriginals.size === 0));
  nodes.push(importSection);

  // 8. Legacy Ardia migration receipt
  const ardiaSection = makeSection('Legacy Ardia migration receipt', cmp.ardia_note || 'Neither card has a legacy Ardia migration receipt.');
  if (cmp.ardia_checked && (cmp.card_a.ardia_receipt || cmp.card_b.ardia_receipt || cmp.card_a.ardia_error || cmp.card_b.ardia_error)) {
    ardiaSection.append(sideBySide('', ardiaNode(cmp.card_a, true), ardiaNode(cmp.card_b, true), true));
  }
  nodes.push(ardiaSection);

  container.replaceChildren(...nodes);
}

let active = false;
let groups = [];
let cardMap = new Map();
let skipped = new Set();
let showSkipped = false;
let selectedKey = '';
let selectedA = '';
let selectedB = '';
let scanToken = 0;
let compareToken = 0;
let closeCallback;
let openCardFn;
let getCardsFn = () => [];
let controlsWired = false;
let mergeToken = 0;
let mergePreview = null;
let comparisonStateToken = '';
let comparisonSides = [];
let merging = false;
let mergeSupported = false;
const desktopMergeAvailable = () => typeof Desktop.PreviewDuplicateMerge === 'function' && typeof Desktop.MergeDuplicateCards === 'function';
let refreshLibraryFn = async () => {};

function cardLink(id, text, cardTitle = text) {
  if (!openCardFn || !id) return el('span', '', text);
  const button = el('button', 'dup-card-link', text);
  button.type = 'button';
  button.title = `Open card ${cardTitle} (${id})`;
  button.setAttribute('aria-label', text === id ? `Open card ${id}` : `Open card ${text} (${shortID(id)})`);
  button.addEventListener('click', () => {
    if (merging || !openCardFn) return;
    const compareScroll = $('dup-compare').scrollTop;
    const layoutScroll = $('dup-layout').scrollTop;
    $('dup-workspace').hidden = true;
    openCardFn({ id, title: cardTitle }, {
      returnToDuplicates(changed = false) {
        if (!active) return;
        $('dup-workspace').hidden = false;
        if (changed) {
          void runScan();
          return;
        }
        $('dup-compare').scrollTop = compareScroll;
        $('dup-layout').scrollTop = layoutScroll;
        (button.isConnected ? button : $('dup-back')).focus({ preventScroll: true });
      },
      closeDuplicates: resetDuplicates,
    });
  });
  return button;
}

function invalidateMerge() {
  mergeToken++;
  mergePreview = null;
  $('dup-merge-preview').hidden = true;
  $('dup-merge-preview').replaceChildren();
  $('dup-confirm-merge').checked = false;
  $('dup-confirm-merge').disabled = true;
  $('dup-merge').disabled = true;
  $('dup-preview-merge').disabled = merging || !mergeSupported || !desktopMergeAvailable();
  setStatus('dup-merge-status', '');
}

function setupMerge(cmp) {
  invalidateMerge();
  comparisonStateToken = cmp.state_token || '';
  comparisonSides = [cmp.card_a, cmp.card_b];
  const desktopSupported = desktopMergeAvailable();
  $('dup-merge-controls').hidden = false;
  $('dup-survivor').disabled = $('dup-cover').disabled = !mergeSupported || !desktopSupported;
  $('dup-preview-merge').disabled = !mergeSupported || !desktopSupported;
  if (!mergeSupported) {
    setStatus('dup-merge-status', 'This companion does not support duplicate merge. Update the companion to merge cards.');
    return;
  }
  if (!desktopSupported) {
    setStatus('dup-merge-status', 'Merge is not available on this desktop version.');
    return;
  }
  const sides = [cmp.card_a, cmp.card_b];
  $('dup-survivor').replaceChildren(...sides.map((side, index) => {
    const option = el('option', '', `Card ${index ? 'B' : 'A'}: ${side.title || 'Untitled card'} (${shortID(side.id)})`);
    option.value = side.id;
    return option;
  }));
  $('dup-survivor').value = selectedA;
  const assets = [...new Set(sides.map(side => side.cover_asset).filter(Boolean))];
  if (!assets.length) assets.push('');
  $('dup-cover').replaceChildren(...assets.map(asset => {
    const option = el('option', '', asset ? `Cover ${shortID(asset)}` : 'No cover');
    option.value = asset;
    return option;
  }));
  $('dup-cover').value = cmp.card_a.cover_asset || assets[0];
}

async function previewMerge() {
  if (!mergeSupported || !desktopMergeAvailable() || merging) return;
  invalidateMerge();
  const token = mergeToken;
  const survivor = $('dup-survivor').value;
  const other = survivor === selectedA ? selectedB : selectedA;
  const cover = $('dup-cover').value;
  $('dup-preview-merge').disabled = true;
  setStatus('dup-merge-status', 'Loading merge preview…');
  try {
    const preview = await Desktop.PreviewDuplicateMerge(survivor, other, cover);
    if (!active || token !== mergeToken) return;
    const root = $('dup-merge-preview');
    const cardRow = (prefix, id) => {
      const row = el('p', 'dup-value');
      const title = comparisonSides.find(side => side.id === id)?.title || id;
      row.append(prefix, cardLink(id, id, title));
      return row;
    };
    const lines = [
      `Cover: ${preview.cover_asset || 'None'}`,
      `Resulting tags (${(preview.tags || []).length}): ${(preview.tags || []).join(', ') || 'None'}`,
      `Gallery assets: ${(preview.gallery_assets || []).join(', ') || 'None'}`,
      `Import receipts: ${preview.import_count}`,
    ];
    root.replaceChildren(cardRow('Keep: ', survivor), cardRow('Remove: ', other), ...lines.map(line => el('p', 'dup-value', line)));
    const lorebook = el('div', 'dup-value');
    lorebook.append(el('strong', '', 'Resulting lorebook'));
    lorebook.append(lorebookNode(preview.lorebook, true));
    root.append(lorebook);
    for (const reason of preview.blocked_reasons || []) root.append(el('p', 'dup-inline-error', reason));
    root.hidden = false;
    if (!comparisonStateToken || !preview.pair_state_token || preview.pair_state_token !== comparisonStateToken) {
      setStatus('dup-merge-status', 'The comparison is stale or has no state token. Rescan or compare the cards again before merging.', true);
      return;
    }
    const survivorSide = comparisonSides.find(side => side.id === survivor);
    if (!survivorSide) {
      setStatus('dup-merge-status', 'The comparison does not include the selected card. Compare the cards again before merging.', true);
      return;
    }
    const addedTags = diffTags(survivorSide.tags, preview.tags).onlyB;
    root.append(el('p', 'dup-value', `Tags added to survivor (${addedTags.length}): ${addedTags.join(', ') || 'None'}`));
    if (!preview.state_token || preview.blocked_reasons?.length) {
      setStatus('dup-merge-status', 'This merge is blocked.');
      return;
    }
    mergePreview = { survivor, other, cover, stateToken: preview.state_token };
    $('dup-confirm-merge').disabled = false;
    setStatus('dup-merge-status', 'Review the preview and confirm the removal.');
  } catch (error) {
    if (active && token === mergeToken) setStatus('dup-merge-status', `Could not preview merge. ${errorText(error)}`, true);
  } finally {
    if (active && token === mergeToken) $('dup-preview-merge').disabled = false;
  }
}

async function mergeCards() {
  if (!mergePreview || !$('dup-confirm-merge').checked || merging) return;
  const preview = mergePreview;
  merging = true;
  $('dup-workspace').setAttribute('aria-busy', 'true');
  for (const id of ['dup-back', 'dup-cancel', 'dup-rescan', 'dup-skip', 'dup-show-skipped', 'dup-select-a', 'dup-select-b', 'dup-swap', 'dup-survivor', 'dup-cover', 'dup-preview-merge', 'dup-confirm-merge', 'dup-merge']) $(id).disabled = true;
  setStatus('dup-merge-status', 'Merging cards…');
  let merged = false;
  try {
    await Desktop.MergeDuplicateCards(preview.survivor, preview.other, preview.cover, preview.stateToken);
    merged = true;
    invalidateMerge();
    await refreshLibraryFn();
    await runScan();
  } catch (error) {
    invalidateMerge();
    setStatus('dup-merge-status', merged ? `Cards merged, but the library refresh failed. ${errorText(error)} Close review and refresh the library.` : `Could not merge cards. ${errorText(error)} Preview again before trying.`, true);
    if (merged) { $('dup-merge-controls').hidden = true; $('dup-layout').hidden = true; setStatus('dup-status', `Cards merged, but the library refresh failed. ${errorText(error)} Close review and refresh the library.`, true); }
  } finally {
    merging = false;
    $('dup-workspace').setAttribute('aria-busy', 'false');
    for (const id of ['dup-back', 'dup-cancel', 'dup-rescan', 'dup-show-skipped', 'dup-select-a', 'dup-select-b', 'dup-swap', 'dup-survivor', 'dup-cover']) $(id).disabled = false;
    $('dup-skip').disabled = !selectedKey || skipped.has(selectedKey);
    $('dup-survivor').disabled = $('dup-cover').disabled = !mergeSupported || !desktopMergeAvailable();
    $('dup-preview-merge').disabled = !mergeSupported || !desktopMergeAvailable();
  }
}

function visibleGroups() {
  return showSkipped ? groups : groups.filter(group => !skipped.has(groupKey(group)));
}

function activeGroup() {
  return groups.find(group => groupKey(group) === selectedKey);
}

function setStatus(id, message, isError = false) {
  const node = $(id);
  node.textContent = message || '';
  node.hidden = !message;
  node.classList.toggle('is-error', isError);
}

function renderSummary() {
  const summary = summarizeDuplicates(groups);
  const root = $('dup-summary');
  if (!groups.length) {
    root.hidden = true;
    root.replaceChildren();
    return;
  }
  const items = [
    ['Duplicate groups', summary.groups],
    ['Cards involved', summary.cards],
    ['Redundant cards', summary.redundant],
    ['Exact pairs', summary.exactPairs],
    ['Near-duplicate pairs', summary.nearPairs],
    ['Groups with conflicts', summary.conflictGroups],
  ];
  if (skipped.size) items.push(['Skipped this session', skipped.size]);
  root.replaceChildren(...items.map(([label, value]) => {
    const chip = el('div', 'dup-stat');
    chip.append(el('span', 'dup-stat-value', String(value)), el('span', 'dup-stat-label', label));
    return chip;
  }));
  root.hidden = false;
}

function renderGroupList() {
  const list = $('dup-groups');
  const shown = visibleGroups();
  const skipToggle = $('dup-show-skipped');
  skipToggle.hidden = skipped.size === 0;
  skipToggle.textContent = showSkipped ? 'Hide skipped' : `Show skipped (${skipped.size})`;

  list.replaceChildren(...shown.map(group => {
    const key = groupKey(group);
    const info = groupSummary(group, cardMap);
    const button = el('button', 'dup-group-row');
    button.type = 'button';
    button.dataset.groupKey = key;
    const isCurrent = key === selectedKey;
    if (isCurrent) button.setAttribute('aria-current', 'true');
    if (skipped.has(key)) button.classList.add('is-skipped');
    button.append(el('span', 'dup-group-title', info.title));
    button.append(el('span', 'dup-group-meta', `${group.card_ids.length} cards · ${info.redundant} extra · ${info.kind}`));
    if (info.hasConflict) {
      button.append(el('span', 'dup-group-flag', `Conflict: ${info.conflicts.join(', ')}`));
    }
    if (skipped.has(key)) button.append(el('span', 'dup-group-meta', 'Skipped'));
    button.addEventListener('click', () => { if (!merging) selectGroup(key, false); });
    return button;
  }));
}

function populatePairSelectors(group) {
  const ids = group.card_ids ?? [];
  const labelFor = id => `${cardMap.get(id)?.title || 'Card'} (${shortID(id)})`;
  const selectA = $('dup-select-a');
  const selectB = $('dup-select-b');
  selectA.replaceChildren(...ids.map(id => {
    const opt = el('option', '', labelFor(id));
    opt.value = id;
    return opt;
  }));
  selectB.replaceChildren(...ids.map(id => {
    const opt = el('option', '', labelFor(id));
    opt.value = id;
    return opt;
  }));
  if (!ids.includes(selectedA)) selectedA = ids[0] || '';
  if (!ids.includes(selectedB) || selectedB === selectedA) selectedB = ids.find(id => id !== selectedA) || '';
  selectA.value = selectedA;
  selectB.value = selectedB;
  selectA.disabled = selectB.disabled = $('dup-swap').disabled = ids.length < 2;
}

async function loadComparison() {
  const token = ++compareToken;
  comparisonStateToken = '';
  comparisonSides = [];
  invalidateMerge();
  $('dup-merge-controls').hidden = true;
  const group = activeGroup();
  const container = $('dup-comparison');
  if (!group || !selectedA || !selectedB || selectedA === selectedB) {
    container.hidden = true;
    container.replaceChildren();
    setStatus('dup-compare-status', '');
    return;
  }
  const scannedPair = findPair(group, selectedA, selectedB);
  $('dup-compare').setAttribute('aria-busy', 'true');
  container.hidden = true;
  setStatus('dup-compare-status', 'Loading comparison…');
  try {
    const cmp = await CompareDuplicateCards(selectedA, selectedB);
    if (!active || token !== compareToken) return;
    setStatus('dup-compare-status', '');
    renderComparison(container, cmp, scannedPair);
    setupMerge(cmp);
    container.hidden = false;
  } catch (error) {
    if (!active || token !== compareToken) return;
    container.replaceChildren();
    setStatus('dup-compare-status', `Could not compare cards. ${errorText(error)}`, true);
  } finally {
    if (token === compareToken) $('dup-compare').setAttribute('aria-busy', 'false');
  }
}

function selectGroup(key, focusRow = true) {
  const group = groups.find(item => groupKey(item) === key);
  if (!group) {
    selectedKey = '';
    selectedA = selectedB = '';
    $('dup-comparison').hidden = true;
    $('dup-comparison').replaceChildren();
    $('dup-skip').disabled = true;
    renderGroupList();
    return;
  }
  selectedKey = key;
  selectedA = group.card_ids[0] || '';
  selectedB = group.card_ids[1] || '';
  $('dup-skip').disabled = skipped.has(key);
  renderGroupList();
  populatePairSelectors(group);
  if (focusRow) {
    const row = $('dup-groups').querySelector(`[data-group-key="${CSS.escape(key)}"]`);
    row?.focus();
  }
  void loadComparison();
}

function skipCurrentGroup() {
  if (!selectedKey) return;
  const shown = visibleGroups();
  const idx = shown.findIndex(group => groupKey(group) === selectedKey);
  skipped.add(selectedKey);
  renderSummary();
  const remaining = visibleGroups();
  if (!remaining.length) {
    selectedKey = '';
    $('dup-layout').hidden = true;
    setStatus('dup-status', `All ${groups.length} duplicate group${groups.length === 1 ? ' is' : 's are'} skipped for this session.`);
    renderGroupList();
    $('dup-show-skipped').hidden = false;
    $('dup-show-skipped').focus();
    return;
  }
  const next = remaining[Math.min(idx, remaining.length - 1)];
  selectGroup(groupKey(next), true);
}

async function runScan() {
  const token = ++scanToken;
  compareToken++;
  comparisonStateToken = '';
  comparisonSides = [];
  mergeSupported = false;
  invalidateMerge();
  $('dup-merge-controls').hidden = true;
  groups = [];
  skipped.clear();
  showSkipped = false;
  selectedKey = selectedA = selectedB = '';
  $('dup-workspace').setAttribute('aria-busy', 'true');
  $('dup-rescan').disabled = true;
  $('dup-show-skipped').hidden = true;
  $('dup-layout').hidden = true;
  $('dup-summary').hidden = true;
  $('dup-comparison').hidden = true;
  $('dup-comparison').replaceChildren();
  setStatus('dup-notice', '');
  setStatus('dup-compare-status', '');
  setStatus('dup-status', 'Scanning library for duplicates…');
  try {
    cardMap = new Map((getCardsFn() ?? []).map(card => [card.id, card]));
    const result = await ScanDuplicates();
    if (!active || token !== scanToken) return;
    mergeSupported = result?.duplicate_merge_supported === true;
    groups = [...(result?.groups ?? [])].sort((a, b) => {
      const infoA = groupSummary(a, cardMap);
      const infoB = groupSummary(b, cardMap);
      return Number(infoB.hasConflict) - Number(infoA.hasConflict) ||
        compareText(infoA.title, infoB.title) ||
        compareText(groupKey(a), groupKey(b));
    });
    if (result && result.duplicate_review_supported === false) {
      setStatus('dup-notice', 'This companion does not report duplicate_review capability. Legacy Ardia migration receipt checks are unavailable.');
    }
    renderSummary();
    if (!groups.length) {
      setStatus('dup-status', 'No duplicate cards found. Scans compare complete working documents (excluding tags for near-duplicates) and never treat different versions as duplicates.');
      return;
    }
    setStatus('dup-status', '');
    $('dup-layout').hidden = false;
    selectGroup(groupKey(groups[0]), false);
    $('dup-groups').firstElementChild?.focus();
  } catch (error) {
    if (!active || token !== scanToken) return;
    setStatus('dup-status', `Could not scan for duplicates. ${errorText(error)}`, true);
  } finally {
    if (token === scanToken) {
      $('dup-workspace').setAttribute('aria-busy', 'false');
      $('dup-rescan').disabled = false;
    }
  }
}

function resetDuplicates() {
  active = false;
  comparisonStateToken = '';
  comparisonSides = [];
  invalidateMerge();
  scanToken++;
  compareToken++;
  skipped.clear();
  showSkipped = false;
  openCardFn = undefined;
  closeCallback = undefined;
  $('dup-workspace').hidden = true;
  $('dup-comparison').replaceChildren();
  $('dup-groups').replaceChildren();
}

export function closeDuplicates() {
  if (!active || merging) return;
  const cb = closeCallback;
  resetDuplicates();
  cb?.();
}

function wireControls() {
  if (controlsWired) return;
  controlsWired = true;
  $('dup-survivor').addEventListener('change', invalidateMerge);
  $('dup-cover').addEventListener('change', invalidateMerge);
  $('dup-preview-merge').addEventListener('click', () => void previewMerge());
  $('dup-confirm-merge').addEventListener('change', () => { $('dup-merge').disabled = !mergePreview || !$('dup-confirm-merge').checked; });
  $('dup-merge').addEventListener('click', () => void mergeCards());
  $('dup-back').addEventListener('click', closeDuplicates);
  $('dup-cancel').addEventListener('click', closeDuplicates);
  $('dup-rescan').addEventListener('click', () => void runScan());
  $('dup-skip').addEventListener('click', skipCurrentGroup);
  $('dup-show-skipped').addEventListener('click', () => {
    showSkipped = !showSkipped;
    const shown = visibleGroups();
    if (shown.length) {
      $('dup-layout').hidden = false;
      setStatus('dup-status', '');
      if (!shown.some(group => groupKey(group) === selectedKey)) {
        selectGroup(groupKey(shown[0]), true);
      } else {
        renderGroupList();
      }
    } else if (groups.length) {
      $('dup-layout').hidden = true;
      setStatus('dup-status', `All ${groups.length} duplicate group${groups.length === 1 ? ' is' : 's are'} skipped for this session.`);
    }
  });
  $('dup-select-a').addEventListener('change', event => {
    const next = event.target.value;
    if (next === selectedB) selectedB = selectedA;
    selectedA = next;
    $('dup-select-b').value = selectedB;
    void loadComparison();
  });
  $('dup-select-b').addEventListener('change', event => {
    const next = event.target.value;
    if (next === selectedA) selectedA = selectedB;
    selectedB = next;
    $('dup-select-a').value = selectedA;
    void loadComparison();
  });
  $('dup-swap').addEventListener('click', () => {
    if (!selectedA || !selectedB) return;
    [selectedA, selectedB] = [selectedB, selectedA];
    $('dup-select-a').value = selectedA;
    $('dup-select-b').value = selectedB;
    void loadComparison();
  });
  $('dup-groups').addEventListener('keydown', event => {
    if (merging || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
    if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
    const rows = [...$('dup-groups').querySelectorAll('button')];
    const current = rows.findIndex(row => row.dataset.groupKey === selectedKey);
    if (current < 0 || !rows.length) return;
    event.preventDefault();
    const next = Math.max(0, Math.min(rows.length - 1, current + (event.key === 'ArrowDown' ? 1 : -1)));
    selectGroup(rows[next].dataset.groupKey, true);
  });
  document.addEventListener('keydown', event => {
    if (!active || $('dup-workspace').hidden || event.key !== 'Escape' || event.defaultPrevented || document.querySelector?.('dialog[open]')) return;
    closeDuplicates();
  });
}

export function openDuplicates({ getCards, onClose, refreshLibrary, onOpenCard } = {}) {
  wireControls();
  active = true;
  getCardsFn = getCards || (() => []);
  refreshLibraryFn = refreshLibrary || (async () => {});
  openCardFn = typeof onOpenCard === 'function' ? onOpenCard : undefined;
  closeCallback = onClose;
  $('dup-workspace').hidden = false;
  $('dup-back').focus();
  void runScan();
}
