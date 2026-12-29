import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import {resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import {runInNewContext} from 'node:vm';

const dir = resolve(process.env.CABINET_EXTENSION_DIR);
const load = name => import(pathToFileURL(resolve(dir, name)));
const {client} = await load('client.js');
const {text} = await load('strings.js');
const {appearance} = await load('theme.js');
const {buildTagIndex} = await load('tagsearch.js');
const origin = 'chrome-extension://test';
const token = process.env.CABINET_TEST_TOKEN;
const base = process.env.CABINET_TEST_URL;
const nativeFetch = globalThis.fetch;
globalThis.location = {origin};
globalThis.fetch = (url, init = {}) => nativeFetch(url, {...init, headers: {...init.headers, Origin: origin}});
async function post(path, body) {
  const response = await fetch(`${base}/v1/${path}`, {method: 'POST', headers: {Authorization: `Bearer ${token}`, 'Content-Type': 'application/json'}, body: JSON.stringify(body)});
  assert.ok(response.ok, `${path}: ${response.status} ${await response.clone().text()}`);
  return response.json();
}
const a = await post('cards', {document: {name: 'Synthetic', tags: ['alpha']}});
const b = await post('cards', {document: {name: 'Synthetic', tags: ['beta']}});
const port = Number(new URL(base).port);
const libraryId = (await client({port, token}).check()).libraryId;
const api = client({port, token, libraryId});

class Element {
  constructor() { this.children = []; this.dataset = {}; this.parentElement = {}; this.value = ''; }
  append(node) { this.children.push(...(node.fragment ? node.children : [node])); }
  replaceChildren(...nodes) { this.children = []; for (const node of nodes) this.append(node); }
  setAttribute() {}
}
const nodes = new Map();
const element = id => { if (!nodes.has(id)) nodes.set(id, new Element()); return nodes.get(id); };
let indexed = [];
const tagSearch = {
  select() {}, relabel() {}, setLoading() {},
  setCards(cards) { indexed = cards; },
  match() { return indexed; }, state: {},
};
const ui = (await readFile(resolve(dir, 'ui.js'), 'utf8')).replace(/^import .*;$/gm, '');
await runInNewContext(`(async () => {${ui}\n})()`, {
  URLSearchParams, text, appearance, buildTagIndex,
  location: {search: ''},
  document: {links: [], querySelectorAll: () => [], getElementById: element,
    createElement: () => new Element(), createDocumentFragment: () => Object.assign(new Element(), {fragment: true}),
    documentElement: {dataset: {}, style: {setProperty() {}}, toggleAttribute() {}, classList: {add() {}, toggle() {}}}},
  history: {state: null, replaceState() {}}, addEventListener() {},
  chrome: {storage: {local: {get: async defaults => defaults}, onChanged: {addListener() {}}}},
  info: async () => ({port, libraryId}), connect: async () => api,
  mountTagSearch: () => tagSearch,
});
for (let i = 0; i < 100 && element('count').textContent !== 2; i++) await new Promise(r => setTimeout(r, 10));
assert.equal(element('count').textContent, 2, 'initial library did not render');
assert.deepEqual(new Set(element('cards').children.map(node => node.dataset.id)), new Set([a.id, b.id]));
const input = {survivor_id: a.id, other_id: b.id, cover_asset: ''};
const preview = await post('duplicate-cards/preview', input);
assert.deepEqual(preview.blocked_reasons, []);
await post('duplicate-cards/merge', {...input, state_token: preview.state_token});
assert.equal(element('count').textContent, 2, 'library changed without refresh');
await element('refresh').onclick();
assert.equal(element('count').textContent, 1);
assert.deepEqual(element('cards').children.map(node => node.dataset.id), [a.id]);
assert.deepEqual(new Set(indexed[0].tags), new Set(['alpha', 'beta']));
const index = buildTagIndex(indexed);
for (const tag of ['alpha', 'beta']) assert.equal(index.list(tag, 'count').tags[0].count, 1);
console.log('Disposable companion: two cards before refresh, one survivor and both tags after refresh.');
