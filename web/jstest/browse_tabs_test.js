// Drives the Download Models page's script (models_browse.html) with the
// DOM stub: the GGUF search and the kinds of model are tabs, the search
// opens first, one card shows at a time, a card is loaded once and kept,
// Hide goes back to the search, and the open tab is in the address. Run by internal/api/js_browse_tabs_test.go.
const assert = require('assert');
const fs = require('fs');
const { El, makeDocument } = require('./dom.js');

const doc = makeDocument();
global.window = global;
global.location = { search: '', pathname: '/models/browse', hash: '' };
const urls = [];
global.history = { replaceState(_, __, url) { urls.push(url); location.search = url.includes('?') ? url.slice(url.indexOf('?')) : ''; } };
const loads = [];
global.htmx = {
  ajax(method, url, opts) {
    loads.push(url);
    opts.target.innerHTML = '<article>' + url + '</article>';
    return { finally(f) { f(); return this; } };
  },
};

// The page: a tablist with the search and three tabs, their panels, and
// the search box.
const section = new El('section'); section.id = 'dl-tabs';
const list = new El('div'); list.setAttribute('role', 'tablist');
section.appendChild(list);
const kinds = { search: 'gguf-search', recommended: 'recommend-feed', embedding: 'embedding-presets', rerank: 'rerank-presets' };
for (const [name, target] of Object.entries(kinds)) {
  const b = new El('button'); b.id = 'dl-btn-' + name; b.setAttribute('role', 'tab'); b.focus = () => {};
  list.appendChild(b);
  const p = new El('div'); p.id = target; p.hidden = true;
  section.appendChild(p);
}
doc.body.appendChild(section);
const q = new El('input'); q.setAttribute('name', 'q'); q.focus = () => {};
doc.body.appendChild(q);

eval(fs.readFileSync('browse.js', 'utf8'));

const panel = n => doc.getElementById(kinds[n]);
const tab = n => doc.getElementById('dl-btn-' + n);
const shown = () => Object.keys(kinds).filter(n => !panel(n).hidden);

// The search is open at first; it loads nothing and stays out of the address.
let focused = 0;
q.focus = () => { focused++; };
assert.deepStrictEqual(shown(), ['search']);
assert.strictEqual(tab('search').getAttribute('aria-selected'), 'true');
assert.deepStrictEqual(loads, []);
assert.strictEqual(location.search, '');

// A click opens one tab and loads its card.
list.dispatch('click', { target: tab('embedding') });
assert.deepStrictEqual(shown(), ['embedding']);
assert.strictEqual(tab('embedding').getAttribute('aria-selected'), 'true');
assert.deepStrictEqual(loads, ['/api/models/embedding-presets']);
assert.strictEqual(location.search, '?open=embedding');

// Another tab closes the first; only one card shows.
list.dispatch('click', { target: tab('recommended') });
assert.deepStrictEqual(shown(), ['recommended']);
assert.strictEqual(tab('embedding').getAttribute('aria-selected'), 'false');

// Back to the first: its card is kept, not loaded again.
list.dispatch('click', { target: tab('embedding') });
assert.deepStrictEqual(shown(), ['embedding']);
assert.strictEqual(loads.length, 2);

// Hide in a card goes back to the search and takes it out of the address.
toggleDownloadCard('embedding', false);
assert.deepStrictEqual(shown(), ['search']);
assert.strictEqual(location.search, '');

// Back to the search with a click: nothing loads, and the box is not
// focused (the arrow keys stay on the tabs).
list.dispatch('click', { target: tab('search') });
assert.deepStrictEqual(shown(), ['search']);
assert.strictEqual(loads.length, 2);
assert.strictEqual(focused, 0);

// The arrow keys move to the next tab and open it.
let prevented = false;
list.dispatch('keydown', { key: 'ArrowRight', target: tab('recommended'), preventDefault() { prevented = true; } });
assert.ok(prevented);
assert.deepStrictEqual(shown(), ['embedding']);

console.log('ALL PASS');
