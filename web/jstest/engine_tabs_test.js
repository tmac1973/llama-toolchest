// Drives web/static/engine-tabs.js with a small fake page: tabs, panels,
// the URL hash and keys. Run by internal/api/js_engine_tabs_test.go.
const assert = require('assert');
const fs = require('fs');
const path = require('path');

class Node {
  constructor(id, attrs) {
    this.id = id; this.attrs = Object.assign({}, attrs || {}); this.hidden = false;
    this.listeners = {}; this.events = []; this.focused = false; this.children = [];
  }
  getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  addEventListener(t, f) { (this.listeners[t] = this.listeners[t] || []).push(f); }
  dispatchEvent(e) { this.events.push(e.type); (this.listeners[e.type] || []).forEach(f => f(e)); }
  focus() { this.focused = true; }
  closest(sel) { return sel === '[role="tab"]' && this.attrs.role === 'tab' ? this : null; }
  contains(n) { return this === n || this.children.includes(n); }
  querySelectorAll() { return this.children.filter(c => c.attrs.role === 'tab'); }
}

const byId = {};
const winListeners = {};
global.window = global;
window.addEventListener = (t, f) => { (winListeners[t] = winListeners[t] || []).push(f); };
global.CustomEvent = class { constructor(type, o) { this.type = type; this.bubbles = o && o.bubbles; } };
global.document = { getElementById: id => byId[id] || null };
global.location = { hash: '', pathname: '/server', search: '' };
const replaced = [];
global.history = {
  replaceState(_, __, url) {
    replaced.push(url);
    const i = url.indexOf('#');
    location.hash = i >= 0 ? url.slice(i) : '';
  },
};

// A root with three tabs and their panels.
const root = new Node('engine-tabs-root');
for (const id of ['llama', 'generation', 'radiance']) {
  const tab = new Node(id, { role: 'tab', 'aria-controls': 'panel-' + id });
  root.children.push(tab);
  byId['panel-' + id] = new Node('panel-' + id);
}
const tab = id => root.children.find(t => t.id === id);
const panel = id => byId['panel-' + id];
const shown = () => root.children.filter(t => !panel(t.id).hidden).map(t => t.id);

eval(fs.readFileSync(path.join(__dirname, 'engine-tabs.js'), 'utf8'));

// The hash names the open tab at load; the URL is not rewritten.
location.hash = '#radiance';
engineTabs.init(root);
assert.deepStrictEqual(shown(), ['radiance']);
assert.strictEqual(tab('radiance').getAttribute('aria-selected'), 'true');
assert.strictEqual(tab('radiance').getAttribute('tabindex'), '0');
assert.strictEqual(tab('llama').getAttribute('tabindex'), '-1');
assert.ok(engineTabs.isOpen('radiance') && !engineTabs.isOpen('llama'));
assert.deepStrictEqual(panel('radiance').events, ['engine-tab-shown']);
assert.deepStrictEqual(replaced, []);

// A click opens a tab, puts it in the hash and tells its panel.
root.listeners.click[0]({ target: tab('generation') });
assert.deepStrictEqual(shown(), ['generation']);
assert.strictEqual(location.hash, '#generation');
assert.deepStrictEqual(panel('generation').events, ['engine-tab-shown']);

// Arrow keys move and wrap; Home and End go to the ends.
const key = (k, on) => { let prevented = false; root.listeners.keydown[0]({ key: k, target: on, preventDefault() { prevented = true; } }); return prevented; };
assert.ok(key('ArrowRight', tab('generation')));
assert.deepStrictEqual(shown(), ['radiance']);
assert.ok(tab('radiance').focused);
key('ArrowRight', tab('radiance'));
assert.deepStrictEqual(shown(), ['llama']);
key('ArrowLeft', tab('llama'));
assert.deepStrictEqual(shown(), ['radiance']);
key('Home', tab('radiance'));
assert.deepStrictEqual(shown(), ['llama']);
key('End', tab('llama'));
assert.deepStrictEqual(shown(), ['radiance']);
assert.ok(!key('a', tab('radiance')));

// A hash change to a tab opens it; one to anything else is left alone.
location.hash = '#generation';
winListeners.hashchange.forEach(f => f());
assert.deepStrictEqual(shown(), ['generation']);
location.hash = '#something-else';
winListeners.hashchange.forEach(f => f());
assert.deepStrictEqual(shown(), ['generation']);

// A hash that names no tab (a tab that went away) keeps the open tab and
// is dropped from the address.
location.hash = '#fork-gone';
engineTabs.init(root);
assert.deepStrictEqual(shown(), ['generation']);
assert.strictEqual(replaced[replaced.length - 1], '/server');
assert.strictEqual(location.hash, '');
location.hash = '#generation';

// After the tab list is swapped, init keeps the open tab and does not
// tell the panel again.
const before = panel('generation').events.length;
engineTabs.init(root);
assert.deepStrictEqual(shown(), ['generation']);
assert.strictEqual(panel('generation').events.length, before);

// An unknown tab falls back to the first.
engineTabs.select('gone');
assert.deepStrictEqual(shown(), ['llama']);

console.log('ALL PASS');
