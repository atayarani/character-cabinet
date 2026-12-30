/* Desktop Kit · web/tags/tags.mjs
MIT License

Copyright (c) 2026 Ali Tayarani

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
*/

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });
const number = new Intl.NumberFormat();

const compareText = (a, b) => (a < b ? -1 : a > b ? 1 : 0);
const nameOf = tag => tag?.name ?? tag?.label ?? '';
const keyOf = tag => tag?.key ?? tagKey(nameOf(tag));
const byName = (a, b) => {
  const an = nameOf(a);
  const bn = nameOf(b);
  return collator.compare(an, bn) || compareText(keyOf(a), keyOf(b)) || compareText(an, bn);
};
const byCount = (a, b) => (b.count ?? 0) - (a.count ?? 0) || byName(a, b);
const normalizeMode = mode => (mode === 'exclude' ? 'exclude' : 'include');

function pickFirst(container, allowEnter, onEnter) {
  return event => {
    if (!event || event.isComposing) return;
    if (event.key === 'Enter' && allowEnter) {
      event.preventDefault();
      const first = container.querySelectorAll('button')[0];
      if (first) (first.fire ? first.fire('click') : first.click());
      else onEnter?.();
      return;
    }
    if (event.key === 'ArrowDown') {
      const first = container.querySelectorAll('button')[0];
      if (first) {
        event.preventDefault();
        first.focus();
      }
    }
  };
}

function setOptions(doc, select, tags, preferred) {
  select.replaceChildren();
  for (const tag of tags) {
    const option = doc.createElement('option');
    option.value = nameOf(tag);
    option.textContent = nameOf(tag);
    select.appendChild(option);
  }
  if (preferred && tags.some(tag => nameOf(tag) === preferred)) select.value = preferred;
  else if (tags.length) select.value = nameOf(tags[0]);
  else select.value = '';
}

function formatMessage(error) {
  return error instanceof Error ? error.message : String(error);
}

export function tagKey(value) {
  return String(value ?? '').normalize('NFKC').trim().toLowerCase();
}

export function sortTags(items, order = 'count') {
  return [...(items ?? [])].sort(order === 'name' ? byName : byCount);
}

export function createTagFilterState(options = {}) {
  const filters = new Map();
  let untagged = Boolean(options.untagged);

  const listMode = mode => [...filters.values()].filter(entry => entry.mode === mode).map(entry => entry.name);

  return {
    get size() {
      return filters.size;
    },
    get untagged() {
      return untagged;
    },
    get active() {
      return filters.size > 0 || untagged;
    },
    has(name, mode) {
      const entry = filters.get(tagKey(name));
      return Boolean(entry && (mode === undefined || entry.mode === mode));
    },
    add(name, mode = 'include') {
      const trimmed = String(name ?? '').trim();
      const key = tagKey(trimmed);
      if (!key) return false;
      const normalized = normalizeMode(mode);
      const prev = filters.get(key);
      if (prev && prev.name === trimmed && prev.mode === normalized) return false;
      filters.delete(key);
      filters.set(key, { name: trimmed, mode: normalized });
      return true;
    },
    toggle(name, mode = 'include') {
      if (this.has(name, mode)) return this.remove(name, mode);
      return this.add(name, mode);
    },
    remove(name, mode) {
      const key = tagKey(name);
      const entry = filters.get(key);
      if (!entry || (mode !== undefined && entry.mode !== mode)) return false;
      return filters.delete(key);
    },
    setUntagged(value) {
      const next = Boolean(value);
      if (untagged === next) return false;
      untagged = next;
      return true;
    },
    clear() {
      const changed = this.active;
      filters.clear();
      untagged = false;
      return changed;
    },
    replace(entries, nextUntagged = untagged) {
      filters.clear();
      for (const item of entries ?? []) {
        const [rawKey, entry] = Array.isArray(item) ? item : [item?.key, item];
        const name = String(entry?.name ?? entry?.label ?? '').trim();
        const key = tagKey(rawKey ?? name);
        if (!key) continue;
        filters.set(key, { name: name || key, mode: normalizeMode(entry?.mode) });
      }
      untagged = Boolean(nextUntagged);
    },
    entries() {
      return [...filters].map(([key, entry]) => [key, { ...entry }]);
    },
    includes() {
      return listMode('include');
    },
    excludes() {
      return listMode('exclude');
    },
    suggest(items, query = '') {
      const term = tagKey(query);
      const matches = (items ?? []).filter(item => {
        const key = keyOf(item);
        return Boolean(key) && !filters.has(key) && (!term || key.includes(term));
      });
      return sortTags(matches, 'count');
    },
    applyChange(action, source, target = '') {
      const srcKey = tagKey(source);
      if (!srcKey || !filters.has(srcKey)) return false;
      const dstName = String(target ?? '').trim();
      const dstKey = tagKey(dstName);
      const replacing = (action === 'rename' || action === 'merge') && Boolean(dstKey);
      if (action !== 'delete' && action !== 'remove' && !replacing) return false;
      const next = new Map();
      const hasTarget = replacing && filters.has(dstKey) && dstKey !== srcKey;
      for (const [key, entry] of filters) {
        if (key === srcKey) {
          if (replacing && !hasTarget && !next.has(dstKey)) {
            next.set(dstKey, { name: dstName, mode: entry.mode });
          }
        } else {
          next.set(key, entry);
        }
      }
      filters.clear();
      for (const [key, entry] of next) filters.set(key, entry);
      return true;
    },
  };
}

export function mountTagFilter({
  input,
  mode,
  suggestions,
  message,
  active,
  panel,
  clear,
  untagged,
  state = createTagFilterState(),
  limit = 12,
  suggestionTag = null,
  classes = {},
  labels = {},
  allowCustom = false,
  isAvailable = () => true,
  isOpen = () => !panel || Boolean(panel.open),
  onChange = () => {},
  onFocus = null,
  doc = input.ownerDocument ?? active.ownerDocument ?? globalThis.document,
}) {
  let latestItems = [];
  const label = (key, ...args) => {
    const value = typeof labels === 'function' ? labels(key, ...args) : labels[key];
    if (value !== undefined) return value;
    switch (key) {
      case 'includeTag': return 'Include';
      case 'excludeTag': return 'Exclude';
      case 'removeTag': return 'Remove filter';
      case 'clearTags': return 'Clear tags';
      case 'untagged': return 'Untagged only';
      case 'removeUntagged': return 'Remove untagged filter';
      case 'noTagsMatch': return 'No matching tags.';
      case 'noTags': return 'No tags available.';
      case 'moreTags': return `Showing ${args[0]} of ${args[1]} matching tags. Type to narrow.`;
      case 'suggestionAria': return `${args[0]} tag ${args[1]} (${args[2]})`;
      case 'chipText': return `${args[0]}: ${args[1]}`;
      case 'chipAria': return `${label('removeTag')}: ${args[0]}: ${args[1]}`;
      default: return '';
    }
  };

  const makeButton = (parent, text, action, className = classes.button) => {
    const button = doc.createElement('button');
    button.type = 'button';
    if (className) button.className = className;
    button.textContent = text;
    button.addEventListener('click', action);
    parent.appendChild(button);
    return button;
  };

  function renderSuggestions() {
    suggestions.replaceChildren();
    if (!isAvailable() || !isOpen()) {
      if (message && !isAvailable()) message.textContent = '';
      return;
    }
    const term = tagKey(input.value);
    const matches = state.suggest(latestItems, term);
    const currentMode = () => (mode?.value === 'exclude' ? 'exclude' : 'include');
    const activeMode = currentMode();
    const modeLabel = label(activeMode === 'exclude' ? 'excludeTag' : 'includeTag');
    for (const tag of matches.slice(0, limit)) {
      const name = nameOf(tag);
      const count = tag.count ?? 0;
      const parent = suggestionTag ? doc.createElement(suggestionTag) : suggestions;
      if (suggestionTag) suggestions.appendChild(parent);
      const button = makeButton(parent, `${name} (${number.format(count)})`, () => {
        input.value = '';
        state.add(name, currentMode());
        renderFilters();
        renderSuggestions();
        onChange();
        onFocus?.();
      }, classes.suggestion ?? classes.button);
      button.setAttribute('aria-label', label('suggestionAria', modeLabel, name, count));
    }
    if (message) {
      message.textContent = !matches.length
        ? label(term ? 'noTagsMatch' : 'noTags')
        : matches.length > limit
          ? label('moreTags', limit, matches.length)
          : '';
    }
  }

  function renderFilters() {
    active.replaceChildren();
    if (clear) clear.hidden = !state.active;
    else active.hidden = !state.active;
    if (untagged) untagged.checked = state.untagged;
    for (const [, entry] of state.entries()) {
      const modeLabel = label(entry.mode === 'exclude' ? 'excludeTag' : 'includeTag');
      const chip = makeButton(active, `${label('chipText', modeLabel, entry.name)} ×`, () => {
        state.remove(entry.name, entry.mode);
        renderFilters();
        onChange();
        onFocus?.();
      }, classes.chip ?? classes.button);
      chip.setAttribute('aria-label', label('chipAria', modeLabel, entry.name));
    }
    if (state.untagged) {
      const chip = makeButton(active, `${label('untagged')} ×`, () => {
        state.setUntagged(false);
        renderFilters();
        onChange();
        onFocus?.();
      }, classes.chip ?? classes.button);
      chip.setAttribute('aria-label', label('removeUntagged'));
    }
    if (!clear && state.active) {
      makeButton(active, label('clearTags'), () => {
        state.clear();
        renderFilters();
        onChange();
        onFocus?.();
      });
    }
  }

  function add(name, filterMode = 'include') {
    if (!state.add(name, filterMode)) return false;
    input.value = '';
    renderFilters();
    onChange();
    return true;
  }

  function clearAll() {
    state.clear();
    input.value = '';
    renderFilters();
    onChange();
  }

  if (panel) panel.addEventListener('toggle', renderSuggestions);
  input.addEventListener('input', renderSuggestions);
  input.addEventListener('keydown', pickFirst(suggestions, true, () => {
    if (allowCustom) add(input.value, mode?.value === 'exclude' ? 'exclude' : 'include');
  }));
  if (mode) mode.addEventListener('change', renderSuggestions);
  if (untagged) {
    untagged.addEventListener('change', () => {
      state.setUntagged(untagged.checked);
      renderFilters();
      onChange();
    });
  }
  if (clear) clear.addEventListener('click', clearAll);

  return {
    state,
    setSuggestions(items) {
      latestItems = [...(items ?? [])];
      renderSuggestions();
    },
    clearSuggestions() {
      latestItems = [];
      suggestions.replaceChildren();
    },
    renderFilters,
    renderSuggestions,
    render() {
      renderFilters();
      renderSuggestions();
    },
    relabel() {
      renderFilters();
      renderSuggestions();
    },
    add,
    clear: clearAll,
  };
}

export function mountTagList({
  search,
  sort,
  list,
  status,
  classes = {},
  hideSingleWithoutQuery = false,
  enterPicksFirst = false,
  isOpen = () => true,
  isSelected = () => false,
  renderItem = (doc, tag, button) => {
    button.textContent = `${nameOf(tag)} (${number.format(tag.count ?? 0)})`;
  },
  statusText = ({ tags, total, hidden, term }) => {
    if (hidden) return `${number.format(hidden)} tags on only one item are hidden. Search to find them.`;
    if (!total) return 'No tags yet.';
    if (!tags.length) return term ? 'No tags match your search.' : 'No tags available.';
    return `${tags.length} of ${total} ${total === 1 ? 'tag' : 'tags'}.`;
  },
  onSelect = () => {},
  doc = list.ownerDocument ?? search.ownerDocument ?? globalThis.document,
}) {
  let items = [];

  function render() {
    if (!isOpen()) return;
    const term = tagKey(search.value);
    const filtered = [];
    let hidden = 0;
    for (const tag of items) {
      const count = tag.count ?? 0;
      if (hideSingleWithoutQuery && !term && count === 1) hidden++;
      else if (!term || keyOf(tag).includes(term)) filtered.push(tag);
    }
    const tags = sortTags(filtered, sort?.value === 'name' ? 'name' : 'count');
    list.replaceChildren();
    for (const tag of tags) {
      const li = doc.createElement('li');
      const button = doc.createElement('button');
      button.type = 'button';
      if (classes.button) button.className = classes.button;
      button.setAttribute('aria-pressed', String(Boolean(isSelected(tag))));
      renderItem(doc, tag, button);
      button.addEventListener('click', () => onSelect(tag));
      li.appendChild(button);
      list.appendChild(li);
    }
    list.scrollTop = 0;
    if (status) status.textContent = statusText({ tags, total: items.length, hidden, term });
  }

  search.addEventListener('input', render);
  search.addEventListener('keydown', pickFirst(list, enterPicksFirst));
  if (sort) sort.addEventListener('change', render);

  return {
    setTags(nextItems) {
      items = [...(nextItems ?? [])];
      render();
    },
    render,
    clear() {
      list.replaceChildren();
    },
  };
}

export function mountTagManager({
  dialog,
  openButton,
  form,
  fields,
  action,
  source,
  sourceLabel,
  name,
  nameLabel,
  value,
  valueLabel,
  target,
  targetLabel,
  submit,
  close,
  previewBox,
  previewContent = previewBox,
  applyControls,
  confirm,
  apply,
  cancelPreview,
  status,
  readonlyNote,
  canWrite = () => true,
  loadCatalog,
  submitDirect,
  previewChange,
  applyChange,
  renderPreview = () => {},
  onCatalog = () => {},
  onRender = () => {},
  onApplied = async () => {},
  onApplyError,
  actionLabels = {},
  nameLabels = {},
  valueLabels = {},
  valueMaxLength = {},
  sortSource = true,
  hideSourceOnCreate = true,
  directActions = ['create', 'alias'],
  statusText = {},
  doc = form.ownerDocument ?? dialog?.ownerDocument ?? globalThis.document,
}) {
  let catalog = null;
  let catalogVersion = 0;
  let editVersion = 0;
  let pending = null;
  let busy = false;

  const text = (key, fallback, ...args) => {
    const entry = statusText[key];
    return typeof entry === 'function' ? entry(...args) : (entry ?? fallback);
  };
  const availableTags = () => {
    const tags = catalog?.tags ?? [];
    return sortSource ? sortTags(tags, 'name') : tags;
  };
  const findTag = selectedName => (catalog?.tags ?? []).find(tag => nameOf(tag) === selectedName) ?? null;

  function setHidden(node, hidden) {
    if (node) node.hidden = hidden;
  }

  function renderForm() {
    const writable = Boolean(canWrite());
    const tags = availableTags();
    const currentAction = action.value;
    const creating = currentAction === 'create';
    const aliasing = currentAction === 'alias';
    const naming = creating || currentAction === 'rename';
    const merging = currentAction === 'merge';
    const prevSource = source.value;
    const prevTarget = target.value;

    setOptions(doc, source, tags, prevSource);
    const selectedTag = findTag(source.value);
    const targetTags = tags.filter(tag => keyOf(tag) !== keyOf(source.value));
    setOptions(doc, target, targetTags, prevTarget);

    form.hidden = !writable;
    setHidden(readonlyNote, writable);
    fields.disabled = busy || !catalog || !writable;
    if (close) close.disabled = busy;

    setHidden(sourceLabel, hideSourceOnCreate && creating);
    setHidden(source, hideSourceOnCreate && creating);
    source.disabled = (hideSourceOnCreate && creating) || !tags.length;

    setHidden(nameLabel, !naming);
    setHidden(name, !naming);
    if (nameLabel && nameLabels[currentAction]) nameLabel.textContent = nameLabels[currentAction];
    name.disabled = !naming;
    name.required = naming;

    if (value) {
      const showValue = Boolean(valueLabels[currentAction]) || aliasing || (creating && valueLabels.create !== false);
      setHidden(valueLabel, !showValue);
      setHidden(value, !showValue);
      if (valueLabel && valueLabels[currentAction]) valueLabel.textContent = valueLabels[currentAction];
      if (valueMaxLength[currentAction] !== undefined) value.maxLength = valueMaxLength[currentAction];
      value.disabled = !showValue;
      value.required = showValue;
    }

    setHidden(targetLabel, !merging);
    setHidden(target, !merging);
    target.disabled = !merging || !targetTags.length;
    target.required = merging;

    if (actionLabels[currentAction]) submit.textContent = actionLabels[currentAction];
    else if (action.selectedOptions?.[0]?.textContent) submit.textContent = action.selectedOptions[0].textContent;
    submit.disabled = busy || !catalog || !writable || (!creating && !selectedTag) || (merging && !target.value);

    const hasPending = Boolean(pending);
    if (confirm) confirm.disabled = busy || !hasPending;
    if (apply) apply.disabled = busy || !hasPending || !confirm?.checked;
    onRender({ catalog, tag: selectedTag, busy, writable, action: currentAction });
  }

  function resetPreview() {
    editVersion++;
    const hadPreview = Boolean(pending) || Boolean(previewBox && !previewBox.hidden);
    pending = null;
    if (confirm) confirm.checked = false;
    setHidden(applyControls, true);
    setHidden(previewBox, true);
    if (previewContent) previewContent.replaceChildren();
    if (apply) apply.disabled = true;
    if (hadPreview && status && catalog) status.textContent = text('reset', '', catalog);
  }

  function invalidate() {
    catalogVersion++;
    catalog = null;
    resetPreview();
    onCatalog(null);
  }

  async function load(preferred = source.value) {
    const version = ++catalogVersion;
    catalog = null;
    resetPreview();
    if (status && (!dialog || dialog.open)) status.textContent = text('loading', 'Loading tags…');
    try {
      const next = await loadCatalog();
      if (version !== catalogVersion) return null;
      catalog = next;
      setOptions(doc, source, availableTags(), preferred);
      renderForm();
      if (status) status.textContent = text('loaded', '', catalog);
      onCatalog(catalog);
      return catalog;
    } catch (error) {
      if (version !== catalogVersion) return null;
      renderForm();
      if (status) status.textContent = text('loadError', `Cannot load tags: ${formatMessage(error)}`, error);
      return null;
    }
  }

  async function open() {
    if (busy || dialog?.open) return;
    const preferred = source.value;
    action.value = 'create';
    name.value = '';
    if (value) value.value = '';
    catalog = null;
    resetPreview();
    busy = true;
    renderForm();
    if (dialog) {
      if (typeof dialog.showModal === 'function') dialog.showModal();
      else dialog.open = true;
    }
    try {
      await load(preferred);
    } finally {
      busy = false;
      renderForm();
      if (!catalog && close) close.focus();
    }
  }

  async function handleSubmit(event) {
    if (event?.submitter?.formMethod === 'dialog') return;
    event?.preventDefault?.();
    if (busy || !canWrite() || !catalog || submit.disabled) return;
    const op = action.value;
    const selectedName = op === 'create' ? name.value.trim() : source.value;
    const dst = op === 'rename' ? name.value.trim() : op === 'merge' ? target.value : '';
    const direct = directActions.includes(op);
    if (!selectedName || ((op === 'rename' || op === 'merge') && !dst)) {
      if (status) status.textContent = text('missingInput', 'Enter the required tag names.');
      return;
    }
    const version = catalogVersion;
    const submitEdit = ++editVersion;
    busy = true;
    pending = null;
    if (confirm) confirm.checked = false;
    setHidden(applyControls, true);
    setHidden(previewBox, true);
    if (previewContent) previewContent.replaceChildren();
    renderForm();
    if (status) status.textContent = text(direct ? 'saving' : 'previewing', direct ? 'Saving tag…' : 'Loading preview…', op);
    let saved = false;
    try {
      if (direct) {
        const result = await submitDirect({
          action: op,
          name: selectedName,
          value: value ? value.value : '',
          catalog,
        });
        saved = true;
        if (version !== catalogVersion) return;
        name.value = '';
        if (value) value.value = '';
        const reloaded = result?.reload !== false ? await load(result?.selected ?? selectedName) : catalog;
        if (status) {
          const message = typeof result?.status === 'function' ? result.status(reloaded) : result?.status;
          status.textContent = message ?? text('saved', `Saved tag "${selectedName}".`, op, selectedName, reloaded);
        }
      } else {
        const preview = await previewChange({ action: op, source: selectedName, target: dst, catalog });
        if (version !== catalogVersion || submitEdit !== editVersion) return;
        if (previewContent) previewContent.replaceChildren();
        renderPreview(previewContent, preview, { doc, action: op, source: selectedName, target: dst });
        setHidden(previewBox, false);
        const applicable = preview?.canApply !== false;
        pending = applicable ? { action: op, source: selectedName, target: dst, preview, version } : null;
        setHidden(applyControls, !applicable);
        if (confirm) confirm.checked = false;
        if (status) status.textContent = text(applicable ? 'previewReady' : 'previewBlocked', applicable ? 'Preview ready. Confirm to apply.' : 'This change cannot be applied yet.', preview, catalog);
      }
    } catch (error) {
      if (version === catalogVersion && (direct || submitEdit === editVersion)) {
        if (status) status.textContent = text('submitError', `Cannot ${op} tag: ${formatMessage(error)}`, op, error, saved);
      }
    } finally {
      busy = false;
      renderForm();
      if (saved && close) close.focus();
    }
  }

  async function handleApply() {
    if (busy || !canWrite() || !pending || !confirm?.checked) return;
    const current = pending;
    busy = true;
    pending = null;
    confirm.checked = false;
    setHidden(applyControls, true);
    renderForm();
    if (status) status.textContent = text('applying', 'Applying tag change…', current);
    let applied = false;
    try {
      const result = await applyChange(current);
      applied = true;
      const stale = current.version !== catalogVersion;
      if (!stale && result?.keepPreview) setHidden(previewBox, false);
      else if (!stale) setHidden(previewBox, true);
      if (!stale && name && result?.clearName !== false) name.value = '';
      if (!stale && status && typeof result?.status === 'string') status.textContent = result.status;
      await onApplied({ ...current, result, stale, previewContent });
      if (!stale && result?.reloadCatalog !== false) {
        const nextStatus = result?.status;
        const reloaded = await load(result?.selected ?? current.source);
        if (status) {
          const message = typeof nextStatus === 'function' ? nextStatus(reloaded) : nextStatus;
          if (message) status.textContent = message;
        }
      }
    } catch (error) {
      const stale = current.version !== catalogVersion;
      if (!stale) {
        if (onApplyError) {
          onApplyError({ ...current, error, applied, previewBox, previewContent, status });
        } else if (status) {
          status.textContent = text('applyError', `Cannot change tag: ${formatMessage(error)}`, error, applied);
        }
      }
    } finally {
      busy = false;
      renderForm();
    }
  }

  if (openButton) openButton.addEventListener('click', open);
  if (close) {
    close.addEventListener('click', () => {
      if (busy || !dialog) return;
      if (typeof dialog.close === 'function') dialog.close();
      else dialog.open = false;
    });
  }
  if (dialog) {
    dialog.addEventListener('cancel', event => { if (busy) event.preventDefault(); });
    dialog.addEventListener('close', () => { if (!dialog.open) resetPreview(); });
  }
  action.addEventListener('change', () => {
    name.value = '';
    if (value) value.value = '';
    resetPreview();
    renderForm();
  });
  source.addEventListener('change', () => {
    resetPreview();
    renderForm();
  });
  name.addEventListener('input', resetPreview);
  if (value) value.addEventListener('input', resetPreview);
  target.addEventListener('change', resetPreview);
  if (confirm) confirm.addEventListener('change', renderForm);
  if (cancelPreview) {
    cancelPreview.addEventListener('click', () => {
      resetPreview();
      renderForm();
    });
  }
  form.addEventListener('submit', handleSubmit);
  if (apply) apply.addEventListener('click', handleApply);

  return {
    get catalog() { return catalog; },
    get busy() { return busy; },
    open,
    load,
    invalidate,
    resetPreview,
    render: renderForm,
    setSource(selectedName, nextAction) {
      if (nextAction) action.value = nextAction;
      source.value = selectedName;
      resetPreview();
      renderForm();
    },
  };
}
