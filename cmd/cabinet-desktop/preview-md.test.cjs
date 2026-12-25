const assert = require('node:assert/strict');
const test = require('node:test');

const { renderCardPreviewMarkdown: render } = require('./web/preview-md.js');

test('card previews render formatting without active HTML or network requests', () => {
  assert.equal(render([
    '## A **bold** card',
    'Hello *friend* & `name`',
    'Still on the same page',
    '> A quote',
    '3. First',
    '4. ~~Second~~',
    '- One more',
    '---',
    '```html',
    '<img src="https://example.org/x">',
    '```',
    '<script src="https://example.org/x"></script>',
    '![Alt](https://example.org/image.png)',
  ].join('\n')), [
    '<h2>A <strong>bold</strong> card</h2>',
    '<p>Hello <em>friend</em> &amp; <code>name</code><br>Still on the same page</p>',
    '<blockquote>A quote</blockquote>',
    '<ol start="3"><li>First</li><li><del>Second</del></li></ol>',
    '<ul><li>One more</li></ul><hr>',
    '<pre><code>&lt;img src="https://example.org/x"&gt;</code></pre>',
    '<p>&lt;script src="https://example.org/x"&gt;&lt;/script&gt;<br>![Alt](https://example.org/image.png)</p>',
  ].join(''));
});
