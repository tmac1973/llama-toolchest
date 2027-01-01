// Drives radiancePublisher, in the Download Models page's script
// (models_browse.html), with the DOM stub: a click on a publisher in the
// results of the Radiance search adds that publisher to the filter once,
// selects it, empties the name and searches once. Search all publishers
// keeps the name. The kind, tp and order stay in both cases.
// Run by internal/api/js_radiance_search_test.go.
const assert = require('assert');
const fs = require('fs');
const { El, makeDocument } = require('./dom.js');

global.window = global;
window.addEventListener = () => {};
global.location = { search: '', pathname: '/models/browse', hash: '' };
global.history = { replaceState() {} };
global.CustomEvent = global.Event = class { constructor(type, o) { this.type = type; this.bubbles = !!(o && o.bubbles); } };

const doc = makeDocument();
const field = (tag, name, value) => {
  const el = new El(tag);
  el.setAttribute('name', name);
  el.value = value;
  el.focus = () => {};
  return el;
};

// The tabs, with the GGUF search and its own field named q, which comes
// first in the page.
const tabs = new El('section'); tabs.id = 'dl-tabs';
const bar = new El('div'); bar.className = 'engine-tab-bar';
const list = new El('div'); list.setAttribute('role', 'tablist');
const tab = new El('button'); tab.id = 'search'; tab.setAttribute('role', 'tab'); tab.setAttribute('aria-controls', 'gguf-search');
tab.focus = () => {};
const panel = new El('div'); panel.id = 'gguf-search'; panel.setAttribute('aria-labelledby', 'search');
const gguf = field('input', 'q', 'a gguf');
list.appendChild(tab); bar.appendChild(list); panel.appendChild(gguf); tabs.append(bar, panel);

// The form of the Radiance card.
const form = new El('form');
const q = field('input', 'q', 'qwen4');
const author = field('select', 'author', 'StillDeadcode'); author.id = 'radiance-search-author';
Object.defineProperty(author, 'options', { get() { return this.children; } });
for (const value of ['StillDeadcode', '']) {
  const o = new El('option'); o.value = value;
  author.appendChild(o);
}
const others = { kind: 'image', tp: '2', sort: 'likes' };
const fields = Object.entries(others).map(([name, value]) => field('select', name, value));
form.append(q, author, ...fields);
doc.body.append(tabs, form);

// What the form would search for at each change of the filter.
const searches = [];
author.addEventListener('change', () => searches.push([author.value, q.value]));

eval(fs.readFileSync('engine-tabs.js', 'utf8'));
eval(fs.readFileSync('browse.js', 'utf8'));
const options = () => author.options.map(o => o.value);

// A publisher that the filter does not have yet.
radiancePublisher('someone');
assert.deepStrictEqual(options(), ['StillDeadcode', '', 'someone']);
assert.strictEqual(author.options[2].textContent, 'someone');
assert.deepStrictEqual(searches, [['someone', '']]);

// All publishers, with the name that was typed.
q.value = 'glm';
radiancePublisher('');
assert.deepStrictEqual(searches[1], ['', 'glm']);

// The same publisher again, and the one that the card opens with.
radiancePublisher('someone');
radiancePublisher('StillDeadcode');
assert.deepStrictEqual(options(), ['StillDeadcode', '', 'someone']);
assert.deepStrictEqual(searches.slice(2), [['someone', ''], ['StillDeadcode', '']]);

// The other filters, and the field of the GGUF search.
assert.deepStrictEqual(fields.map(f => f.value), Object.values(others));
assert.strictEqual(gguf.value, 'a gguf');

console.log('ALL PASS');
