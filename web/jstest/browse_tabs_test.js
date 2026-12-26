// Drives the Download Models page's script (models_browse.html) with
// web/static/engine-tabs.js and the DOM stub: the GGUF search and the
// kinds of model are tabs, the search opens first, one card shows at a
// time, a card is loaded once and kept, Hide goes back to the search, the
// open tab is in the hash, and an older ?open= link still opens its tab.
// Run by internal/api/js_browse_tabs_test.go.
const assert = require('assert');
const fs = require('fs');
const { El, makeDocument } = require('./dom.js');

global.window = global;
const winListeners = {};
window.addEventListener = (t, f) => { (winListeners[t] = winListeners[t] || []).push(f); };
global.CustomEvent = class { constructor(type, o) { this.type = type; this.bubbles = !!(o && o.bubbles); } };

// load builds the page and runs its scripts with the address search+hash.
function load(search, hash) {
  const doc = makeDocument();
  global.location = { search: search || '', pathname: '/models/browse', hash: hash || '' };
  const urls = [];
  global.history = {
    replaceState(_, __, url) {
      urls.push(url);
      const h = url.indexOf('#');
      const path = h >= 0 ? url.slice(0, h) : url;
      location.hash = h >= 0 ? url.slice(h) : '';
      location.search = path.includes('?') ? path.slice(path.indexOf('?')) : '';
    },
  };
  const loads = [];
  global.htmx = {
    ajax(method, url, opts) {
      loads.push(url);
      opts.target.innerHTML = '<article>' + url + '</article>';
      return { finally(f) { f(); return this; } };
    },
  };
  // A tablist with the search and three kinds, their panels, and the
  // search form.
  const section = new El('section'); section.id = 'dl-tabs';
  const bar = new El('div'); bar.className = 'engine-tab-bar';
  const list = new El('div'); list.setAttribute('role', 'tablist');
  bar.appendChild(list); section.appendChild(bar);
  const kinds = { search: 'gguf-search', recommended: 'recommend-feed', embedding: 'embedding-presets', rerank: 'rerank-presets', basalt: 'basalt-catalog' };
  for (const [name, panelID] of Object.entries(kinds)) {
    const b = new El('button'); b.id = name; b.setAttribute('role', 'tab'); b.setAttribute('aria-controls', panelID);
    b.focus = () => {};
    list.appendChild(b);
    const p = new El('div'); p.id = panelID; p.setAttribute('aria-labelledby', name); p.hidden = true;
    section.appendChild(p);
  }
  doc.body.appendChild(section);
  let focused = 0;
  const q = new El('input'); q.setAttribute('name', 'q'); q.focus = () => { focused++; };
  doc.body.appendChild(q);

  eval(fs.readFileSync('engine-tabs.js', 'utf8'));
  eval(fs.readFileSync('browse.js', 'utf8'));
  return {
    bar, loads, urls,
    focused: () => focused,
    tab: n => doc.getElementById(n),
    shown: () => Object.keys(kinds).filter(n => !doc.getElementById(kinds[n]).hidden),
  };
}

{
  const p = load();
  // The search is open at first; it loads nothing, is focused, and the
  // address is not rewritten.
  assert.deepStrictEqual(p.shown(), ['search']);
  assert.strictEqual(p.tab('search').getAttribute('aria-selected'), 'true');
  assert.deepStrictEqual(p.loads, []);
  assert.strictEqual(p.focused(), 1);
  assert.deepStrictEqual(p.urls, []);

  // A click opens one tab, loads its card and puts it in the hash.
  p.bar.dispatch('click', { target: p.tab('embedding') });
  assert.deepStrictEqual(p.shown(), ['embedding']);
  assert.strictEqual(p.tab('embedding').getAttribute('aria-selected'), 'true');
  assert.deepStrictEqual(p.loads, ['/api/models/embedding-presets']);
  assert.strictEqual(location.hash, '#embedding');

  // Another tab closes the first; only one card shows.
  p.bar.dispatch('click', { target: p.tab('recommended') });
  assert.deepStrictEqual(p.shown(), ['recommended']);
  assert.strictEqual(p.tab('embedding').getAttribute('aria-selected'), 'false');

  // Back to the first: its card is kept, not loaded again.
  p.bar.dispatch('click', { target: p.tab('embedding') });
  assert.deepStrictEqual(p.shown(), ['embedding']);
  assert.strictEqual(p.loads.length, 2);

  // Hide in a card goes back to the search and takes it out of the address.
  toggleDownloadCard('embedding', false);
  assert.deepStrictEqual(p.shown(), ['search']);
  assert.strictEqual(location.hash, '');

  // The arrow keys move to the next tab and open it.
  let prevented = false;
  p.bar.dispatch('keydown', { key: 'ArrowRight', target: p.tab('recommended'), preventDefault() { prevented = true; } });
  assert.ok(prevented);
  assert.deepStrictEqual(p.shown(), ['embedding']);
}

{
  // A reload keeps the tab in the hash.
  const p = load('', '#rerank');
  assert.deepStrictEqual(p.shown(), ['rerank']);
  assert.deepStrictEqual(p.loads, ['/api/models/rerank-presets']);
  assert.strictEqual(p.focused(), 0);
}

{
  // Links to Basalt's tab open it.
  const p = load('', '#basalt');
  assert.deepStrictEqual(p.shown(), ['basalt']);
  assert.deepStrictEqual(p.loads, ['/api/basalt/models/catalog']);
}

{
  // An older link with ?open= opens its tab, and the address moves to the
  // hash; with several, the first.
  const p = load('?open=embedding,rerank', '');
  assert.deepStrictEqual(p.shown(), ['embedding']);
  assert.strictEqual(location.search, '');
  assert.strictEqual(location.hash, '#embedding');
}

{
  // An unknown ?open= opens the search.
  const p = load('?open=nope', '');
  assert.deepStrictEqual(p.shown(), ['search']);
  assert.strictEqual(location.search, '');
}

console.log('ALL PASS');
