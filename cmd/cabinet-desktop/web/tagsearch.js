// Canonical source. Copy to character-cabinet-extension/extension/tagsearch.js.
const normalize = text => text.normalize('NFKC').trim().toLowerCase();

export function buildTagIndex(cards) {
  const labels = new Map();
  const entries = cards.map(card => {
    const tags = new Set();
    for (const tag of Array.isArray(card.tags) ? card.tags : []) {
      if (typeof tag !== 'string') continue;
      const key = normalize(tag);
      if (!key) continue;
      if (!labels.has(key)) labels.set(key, tag.trim());
      tags.add(key);
    }
    return {card, tags, title: normalize(card.title ?? '')};
  });

  return {
    size: labels.size,
    match(title, filters) {
      const words = normalize(title).split(/\s+/).filter(Boolean);
      const active = [...filters];
      return entries.filter(entry => words.every(word => entry.title.includes(word)) &&
        active.every(([key, mode]) => entry.tags.has(key) === (mode === 'include')));
    },
    suggest(matches, query, filters) {
      const term = normalize(query);
      const counts = new Map();
      for (const {tags} of matches) {
        for (const key of tags) {
          if (!filters.has(key) && key.includes(term)) counts.set(key, (counts.get(key) ?? 0) + 1);
        }
      }
      return [...counts].map(([key, count]) => ({key, count, label: labels.get(key)}))
        .sort((a, b) => b.count - a.count || a.label.localeCompare(b.label) || a.key.localeCompare(b.key));
    }
  };
}

export function mountTagSearch(root, title, change, text, classes = {}) {
  const filters = new Map();
  let index = buildTagIndex([]);
  let matches = [];
  const add = (parent, tag, className = '') => {
    const node = root.ownerDocument.createElement(tag);
    node.className = className;
    parent.append(node);
    return node;
  };
  const button = (parent, label, action) => {
    const node = add(parent, 'button', classes.button);
    node.type = 'button';
    node.textContent = label;
    node.onclick = action;
    return node;
  };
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
  root.hidden = true;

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
    for (const {key, label, count} of suggestions.slice(0, 12)) {
      const control = button(add(choices, 'li'), `${label} (${count.toLocaleString()})`, () => {
        query.value = '';
        setFilter(key, {label, mode: mode.value});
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
  query.onkeydown = event => {
    if (event.isComposing || !['ArrowDown', 'Enter'].includes(event.key)) return;
    const first = choices.querySelector('button');
    if (!first) return;
    event.preventDefault();
    if (event.key === 'Enter') first.click();
    else first.focus();
  };

  const relabel = () => {
    summary.textContent = text('tagFilters');
    query.placeholder = text('searchTags');
    query.setAttribute('aria-label', query.placeholder);
    mode.setAttribute('aria-label', text('tagAction'));
    mode.options[0].textContent = text('includeTag');
    mode.options[1].textContent = text('excludeTag');
    choices.setAttribute('aria-label', text('tagSuggestions'));
    renderFilters();
    renderChoices();
  };
  relabel();

  return {
    setCards(cards) {
      index = buildTagIndex(cards);
    },
    setLoading(loading) {
      root.hidden = loading || (!index.size && !filters.size);
    },
    get active() { return filters.size > 0; },
    match() {
      matches = index.match(title.value, [...filters].map(([key, filter]) => [key, filter.mode]));
      root.hidden = !index.size && !filters.size;
      renderChoices();
      return matches.map(({card}) => card);
    },
    relabel
  };
}
