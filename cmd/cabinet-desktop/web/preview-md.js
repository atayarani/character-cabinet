// A small, offline card preview. Source text can never add active HTML or load a URL.
const entities = { '&': '&amp;', '<': '&lt;', '>': '&gt;' };
const escape = text => text.replace(/[&<>]/g, char => entities[char]);
const spans = /`([^`\n]+)`|(\*{1,3}|_{1,3}|~~)([^*_~\n]+?)\2/g;

function inline(text) {
  let html = '';
  let cursor = 0;
  for (const match of text.matchAll(spans)) {
    html += escape(text.slice(cursor, match.index));
    if (match[1] !== undefined) {
      html += `<code>${escape(match[1])}</code>`;
    } else {
      const content = escape(match[3]);
      const mark = match[2];
      if (mark === '~~') html += `<del>${content}</del>`;
      else if (mark.length === 3) html += `<strong><em>${content}</em></strong>`;
      else if (mark.length === 2) html += `<strong>${content}</strong>`;
      else html += `<em>${content}</em>`;
    }
    cursor = match.index + match[0].length;
  }
  return html + escape(text.slice(cursor));
}

const blockRules = [
  ['fence', /^(`{3,}|~{3,})(.*)$/],
  ['heading', /^(#{1,6})\s+(.+)$/],
  ['rule', /^(?:-\s*){3,}$|^(?:_\s*){3,}$|^(?:\*\s*){3,}$/],
  ['ul', /^[-*+]\s+(.+)$/],
  ['ol', /^(\d{1,9})[.)]\s+(.+)$/],
  ['blockquote', /^>\s?(.*)$/],
];

export function renderCardPreviewMarkdown(input) {
  const html = [];
  let pending;
  let fence;
  const flush = () => {
    if (!pending) return;
    const { kind, lines, start } = pending;
    const formatted = lines.map(inline);
    const list = kind === 'ol' || kind === 'ul';
    const body = list ? formatted.map(item => `<li>${item}</li>`).join('') : formatted.join('<br>');
    html.push(`<${kind}${start > 1 ? ` start="${start}"` : ''}>${body}</${kind}>`);
    pending = undefined;
  };
  const closeFence = () => {
    html.push(`<pre><code>${escape(fence.lines.join('\n'))}</code></pre>`);
    fence = undefined;
  };

  for (const line of String(input ?? '').split(/\r\n?|\n/)) {
    const trimmed = line.trim();
    if (fence) {
      if (trimmed.length >= fence.mark.length && [...trimmed].every(char => char === fence.mark[0])) closeFence();
      else fence.lines.push(line);
      continue;
    }
    if (!trimmed) { flush(); continue; }
    let kind = 'p';
    let match;
    for (const [type, rule] of blockRules) {
      match = rule.exec(trimmed);
      if (match) { kind = type; break; }
    }
    if (pending?.kind !== kind) flush();
    if (kind === 'fence') {
      fence = { mark: match[1], lines: [] };
    } else if (kind === 'heading') {
      const level = match[1].length;
      html.push(`<h${level}>${inline(match[2])}</h${level}>`);
    } else if (kind === 'rule') {
      html.push('<hr>');
    } else {
      pending ??= { kind, lines: [], start: kind === 'ol' ? Number(match[1]) : 0 };
      pending.lines.push(match?.[2] ?? match?.[1] ?? line);
    }
  }
  if (fence) closeFence();
  flush();
  return html.join('');
}
