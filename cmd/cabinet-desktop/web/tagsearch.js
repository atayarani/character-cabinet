// Canonical source. Copy to character-cabinet-extension/extension/tagsearch.js.
const normalize = text => text.normalize('NFKC').trim().toLowerCase();
const collator = new Intl.Collator(undefined, {numeric: true, sensitivity: 'base'});
const byLabel = (a, b) => collator.compare(a.label, b.label) || (a.key < b.key ? -1 : 1);
const byCount = (a, b) => b.count - a.count || byLabel(a, b);
const number = new Intl.NumberFormat();
// Fewer cards or a smaller lift is too weak to call a relationship.
const minRelatedCards = 3;
const minLift = 1.25;

const add = (parent, tag, className = '') => {
  const node = parent.ownerDocument.createElement(tag);
  node.className = className;
  parent.append(node);
  return node;
};

export function buildTagIndex(cards) {
  const labels = new Map();
  const totals = new Map();
  const entries = cards.map(card => {
    const tags = new Set();
    for (const tag of Array.isArray(card.tags) ? card.tags : []) {
      if (typeof tag !== 'string') continue;
      const key = normalize(tag);
      if (!key) continue;
      if (!labels.has(key)) labels.set(key, tag.trim());
      tags.add(key);
    }
    for (const key of tags) totals.set(key, (totals.get(key) ?? 0) + 1);
    return {card, tags, title: normalize(card.title ?? '')};
  });

  const countTags = matches => {
    const counts = new Map();
    for (const {tags} of matches) {
      for (const key of tags) counts.set(key, (counts.get(key) ?? 0) + 1);
    }
    return counts;
  };

  return {
    size: labels.size,
    // Whole-library counts. Tags on only one card stay hidden until the user searches.
    list(query, order) {
      const term = normalize(query);
      const tags = [];
      let hidden = 0;
      for (const [key, count] of totals) {
        if (!term && count === 1) hidden++;
        else if (key.includes(term)) tags.push({key, count, label: labels.get(key)});
      }
      return {tags: tags.sort(order === 'name' ? byLabel : byCount), hidden};
    },
    // Rank by how far the count exceeds a random draw of the same size (hypergeometric z-score).
    related(matches, filters, limit = 8) {
      const size = entries.length;
      const drawn = matches.length;
      const result = [];
      for (const [key, count] of countTags(matches)) {
        const share = totals.get(key) / size;
        const expected = drawn * share;
        if (filters.has(key) || count < minRelatedCards || count < expected * minLift) continue;
        const deviation = Math.sqrt(expected * (1 - share) * (size - drawn) / (size - 1));
        result.push({key, count, label: labels.get(key), score: (count - expected) / deviation});
      }
      return result.sort((a, b) => b.score - a.score || byCount(a, b)).slice(0, limit);
    },
    // Weighted Jaccard: the weight of the shared tags divided by the weight of all tags on either card.
    similar(id, limit = 24) {
      const source = entries.find(({card}) => card.id === id);
      if (!source) return [];
      const size = entries.length;
      const weights = new Map();
      // A tag on one card cannot match another card, so it has no weight.
      for (const [key, count] of totals) weights.set(key, count > 1 ? Math.log(size / count) : 0);
      const sum = tags => {
        let total = 0;
        for (const key of tags) total += weights.get(key);
        return total;
      };
      const own = sum(source.tags);
      const result = [];
      for (const {card, tags, title} of entries) {
        const shared = [...source.tags].filter(key => tags.has(key));
        const copy = title === source.title && shared.length === tags.size && tags.size === source.tags.size;
        // Very common tags add to the score, but they cannot make a match alone.
        if (card === source.card || copy || shared.filter(key => totals.get(key) <= size / 2).length < 2) continue;
        const overlap = sum(shared);
        // Rounding keeps equal scores equal when the tags were added in a different order.
        result.push({card, shared, score: Math.round(1e9 * overlap / (own + sum(tags) - overlap))});
      }
      return result.sort((a, b) => b.score - a.score || collator.compare(a.card.title ?? '', b.card.title ?? '') ||
        (a.card.id < b.card.id ? -1 : 1)).slice(0, limit).map(({card, shared}) => ({
        card, shared: shared.map(key => ({key, count: totals.get(key), label: labels.get(key)}))
          .sort((a, b) => a.count - b.count || byLabel(a, b)).slice(0, 3).map(({label}) => label)
      }));
    },
    match(title, filters) {
      const words = normalize(title).split(/\s+/).filter(Boolean);
      const active = [...filters];
      return entries.filter(entry => words.every(word => entry.title.includes(word)) &&
        active.every(([key, mode]) => entry.tags.has(key) === (mode === 'include')));
    },
    suggest(matches, query, filters) {
      const term = normalize(query);
      return [...countTags(matches)].filter(([key]) => !filters.has(key) && key.includes(term))
        .map(([key, count]) => ({key, count, label: labels.get(key)})).sort(byCount);
    }
  };
}

// Root is a details element. The client supplies tile(parent, card), which adds a link or button with the cover.
export function mountSimilarCards(root, text, tile, {summary: summaryClass, button, heading = 'similarCards'} = {}) {
  const summary = add(root, 'summary', summaryClass);
  const list = add(root, 'ul', 'similar-list');
  const more = add(root, 'button', button);
  more.type = 'button';
  let matches = [];
  root.hidden = true;

  function append(end) {
    for (const {card, shared} of matches.slice(list.childElementCount, end)) {
      const control = tile(add(list, 'li'), card);
      const info = add(control, 'span', 'similar-info');
      const title = card.title || text('untitled');
      add(info, 'span', 'similar-name').textContent = title;
      const tags = shared?.join(', ');
      if (tags) add(info, 'span', 'similar-tags').textContent = tags;
      control.setAttribute('aria-label', tags ? `${title}. ${text('sharedTags')}: ${tags}` : title);
    }
    more.hidden = matches.length <= end;
  }
  more.onclick = () => {
    const next = list.childElementCount;
    append(24);
    list.children[next].firstElementChild.focus();
  };

  return {
    show(similar) {
      matches = similar.slice(0, 24);
      summary.textContent = text(heading);
      more.textContent = text('showMore');
      list.replaceChildren();
      append(8);
      root.hidden = !matches.length;
    }
  };
}

// The client owns navigation: open(tag) shows one tag as a new view, back() returns, canGoBack() reports the state.
export function mountTagSearch(root, title, change, text, {open, back, canGoBack}, classes = {}) {
  const filters = new Map();
  let index = buildTagIndex([]);
  let matches = [];
  const button = (parent, label, action) => {
    const node = add(parent, 'button', classes.button);
    node.type = 'button';
    node.textContent = label;
    node.onclick = action;
    return node;
  };
  const choice = (parent, {label, count}, action) =>
    button(add(parent, 'li'), `${label} (${number.format(count)})`, action);
  // Enter picks the first result. The down arrow moves into the results.
  const pickFirst = list => event => {
    if (event.isComposing || !['ArrowDown', 'Enter'].includes(event.key)) return;
    const first = list.querySelector('button');
    if (!first) return;
    event.preventDefault();
    if (event.key === 'Enter') first.click();
    else first.focus();
  };

  const backButton = button(root, '', () => back());
  const explore = button(root, '', () => {
    exploreQuery.value = '';
    dialog.showModal();
    renderExplorer();
  });
  explore.setAttribute('aria-haspopup', 'dialog');
  backButton.hidden = true;
  const panel = add(root, 'details');
  const summary = add(panel, 'summary');
  const controls = add(panel, 'div', 'tag-controls');
  const query = add(controls, 'input', classes.input);
  query.type = 'search';
  query.autocomplete = 'off';
  const mode = add(controls, 'select', classes.select);
  for (const value of ['include', 'exclude']) add(mode, 'option').value = value;
  const choices = add(panel, 'ul', 'tag-choices');
  const message = add(panel, 'p', 'tag-message');
  message.setAttribute('role', 'status');
  const active = add(root, 'div', 'tag-active');
  const related = add(root, 'div', 'tag-related');
  const relatedTitle = add(related, 'span');
  const relatedTags = add(related, 'ul');
  root.hidden = related.hidden = true;

  // The dialog sits outside the root so that a refresh cannot hide it while it is modal.
  const dialog = add(root.ownerDocument.body, 'dialog', classes.dialog ?? 'tag-explorer');
  const heading = add(dialog, 'div', 'tag-explorer-bar');
  const headingText = add(heading, 'h2');
  const close = button(heading, '', () => dialog.close());
  const exploreControls = add(dialog, 'div', 'tag-controls');
  const exploreQuery = add(exploreControls, 'input', classes.input);
  exploreQuery.type = 'search';
  exploreQuery.autocomplete = 'off';
  exploreQuery.autofocus = true;
  const order = add(exploreControls, 'select', classes.select);
  for (const value of ['count', 'name']) add(order, 'option').value = value;
  const exploreMessage = add(dialog, 'p', 'tag-message');
  exploreMessage.setAttribute('role', 'status');
  const exploreTags = add(dialog, 'ul', 'tag-explorer-list');

  function renderExplorer() {
    if (!dialog.open) return;
    const {tags, hidden} = index.list(exploreQuery.value, order.value);
    const rows = root.ownerDocument.createDocumentFragment();
    for (const tag of tags) {
      choice(rows, tag, () => {
        dialog.close();
        open(tag.label);
      });
    }
    exploreTags.replaceChildren(rows);
    exploreTags.scrollTop = 0;
    exploreMessage.textContent = hidden ? text('singleTags').replace('{count}', number.format(hidden)) :
      tags.length ? '' : text('noTagsMatch');
  }

  function renderRelated() {
    const tags = filters.size ? index.related(matches, filters) : [];
    related.hidden = !tags.length;
    relatedTags.replaceChildren();
    for (const tag of tags) {
      const control = choice(relatedTags, tag, () => setFilter(tag.key, {label: tag.label, mode: 'include'}));
      control.setAttribute('aria-label', `${text('includeTag')}: ${control.textContent}`);
    }
  }

  function setFilter(key, filter) {
    if (filter) filters.set(key, filter);
    else filters.delete(key);
    renderFilters();
    change();
    (panel.open ? query : summary).focus();
  }

  function renderChoices() {
    if (!panel.open || root.hidden) return;
    const suggestions = index.suggest(matches, query.value, filters);
    choices.replaceChildren();
    for (const tag of suggestions.slice(0, 12)) {
      const control = choice(choices, tag, () => {
        query.value = '';
        setFilter(tag.key, {label: tag.label, mode: mode.value});
      });
      control.setAttribute('aria-label', `${mode.selectedOptions[0].textContent}: ${control.textContent}`);
    }
    message.textContent = !suggestions.length ? text('noTagsMatch') :
      suggestions.length > 12 ? text('moreTags') : '';
  }

  function renderFilters() {
    active.replaceChildren();
    active.hidden = filters.size === 0;
    for (const [key, {label, mode}] of filters) {
      const caption = `${text(mode === 'include' ? 'includeTag' : 'excludeTag')}: ${label}`;
      const chip = button(active, `${caption} ×`, () => setFilter(key));
      chip.setAttribute('aria-label', `${text('removeTag')}: ${caption}`);
    }
    if (filters.size) button(active, text('clearTags'), () => {
      filters.clear();
      renderFilters();
      change();
      (panel.open ? query : summary).focus();
    });
  }

  panel.ontoggle = query.oninput = mode.onchange = renderChoices;
  query.onkeydown = pickFirst(choices);
  exploreQuery.oninput = order.onchange = renderExplorer;
  exploreQuery.onkeydown = pickFirst(exploreTags);
  // The close event arrives late. Keep the list if the dialog is open again.
  dialog.onclose = () => { if (!dialog.open) exploreTags.replaceChildren(); };

  const relabel = () => {
    summary.textContent = text('tagFilters');
    query.placeholder = text('searchTags');
    query.setAttribute('aria-label', query.placeholder);
    mode.setAttribute('aria-label', text('tagAction'));
    mode.options[0].textContent = text('includeTag');
    mode.options[1].textContent = text('excludeTag');
    choices.setAttribute('aria-label', text('tagSuggestions'));
    backButton.textContent = `← ${text('back')}`;
    explore.textContent = headingText.textContent = text('exploreTags');
    dialog.setAttribute('aria-label', explore.textContent);
    close.textContent = text('close');
    exploreQuery.placeholder = query.placeholder;
    exploreQuery.setAttribute('aria-label', query.placeholder);
    order.setAttribute('aria-label', text('sortTags'));
    order.options[0].textContent = text('popularTags');
    order.options[1].textContent = text('nameTags');
    exploreTags.setAttribute('aria-label', explore.textContent);
    relatedTitle.textContent = text('oftenTogether');
    relatedTags.setAttribute('aria-label', relatedTitle.textContent);
    renderFilters();
    renderChoices();
    renderRelated();
    renderExplorer();
  };
  relabel();

  return {
    setCards(cards) {
      index = buildTagIndex(cards);
      renderExplorer();
    },
    setLoading(loading) {
      root.hidden = loading || (!index.size && !filters.size);
    },
    similar: id => index.similar(id),
    get active() { return filters.size > 0; },
    get state() { return {title: title.value, filters: new Map(filters)}; },
    // Neither method renders the cards. The client sets the page first.
    restore(state) {
      if (dialog.open) dialog.close();
      title.value = state.title;
      filters.clear();
      for (const [key, filter] of state.filters) filters.set(key, filter);
      renderFilters();
    },
    select(tag) {
      const key = normalize(tag);
      this.restore({title: '', filters: new Map(key ? [[key, {label: tag.trim(), mode: 'include'}]] : [])});
    },
    match() {
      matches = index.match(title.value, [...filters].map(([key, filter]) => [key, filter.mode]));
      root.hidden = !index.size && !filters.size;
      const wasFocused = root.ownerDocument.activeElement === backButton;
      backButton.hidden = !canGoBack();
      if (wasFocused && backButton.hidden) explore.focus();
      renderChoices();
      renderRelated();
      return matches.map(({card}) => card);
    },
    relabel
  };
}
