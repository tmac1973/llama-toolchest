// Drives web/static/instance-logs.js with the DOM stub: the log panel of
// an engine tab picks its instance, follows list swaps, connects only
// while its tab is open, and the ⋯ menus close. Run by
// internal/api/js_instance_logs_test.go.
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const { El, makeDocument } = require('./dom.js');

const doc = makeDocument();
global.window = global;

// Streams the page opens, and whether each is active.
const streams = [];
class FakeStream {
  constructor(url, options) {
    this.url = url; this.active = !(options && options.active === false); this.closed = false;
    this.readyState = 0; streams.push(this);
  }
  setActive(a) { this.active = a; }
  close() { this.closed = true; this.readyState = 2; }
}
FakeStream.CLOSED = 2;
global.LiveStream = FakeStream;
const live = () => streams.filter(s => !s.closed);

let openTab = 'generation';
global.engineTabs = { isOpen: id => id === openTab };

// A Generation tab panel with an instance list and a log panel.
const tab = new El('div');
tab.setAttribute('role', 'tabpanel');
tab.setAttribute('aria-labelledby', 'generation');
const list = new El('div');
list.id = 'gen-instances';
tab.appendChild(list);
const panel = new El('article');
panel.className = 'log-panel instance-log';
panel.setAttribute('data-engine', 'generation');
panel.dataset.engine = 'generation';
const select = new El('select');
const pre = new El('pre');
panel.appendChild(select);
panel.appendChild(pre);
tab.appendChild(panel);
doc.body.appendChild(tab);

function setRows(rows) {
  list.children.slice().forEach(c => list.removeChild(c));
  rows.forEach(([id, running]) => {
    const tr = new El('tr');
    tr.setAttribute('data-engine', 'generation');
    tr.setAttribute('data-instance-id', id);
    tr.dataset.instanceId = id;
    tr.dataset.instanceName = id + ' name';
    tr.dataset.instanceRunning = running ? 'true' : 'false';
    list.appendChild(tr);
  });
}
const swapped = () => doc.fire('htmx:afterSwap', { detail: { target: list } });

eval(fs.readFileSync(path.join(__dirname, 'instance-logs.js'), 'utf8'));

// No rows yet: a note, no stream.
const url = id => '/api/gen/instances/' + id + '/logs';
instanceLogs.attach(panel, url);
assert.strictEqual(pre.textContent, 'No instances yet.');
assert.strictEqual(live().length, 0);

// Rows arrive: the running one is chosen and streamed.
setRows([['ace', false], ['flux', true], ['ming', false]]);
swapped();
assert.deepStrictEqual(select.children.map(o => o.value), ['ace', 'flux', 'ming']);
assert.strictEqual(select.children[1].textContent, 'flux name');
assert.strictEqual(select.value, 'flux');
assert.deepStrictEqual(live().map(s => s.url), [url('flux')]);
assert.ok(live()[0].active);

// A poll with the same rows keeps the stream.
swapped();
assert.strictEqual(streams.length, 1);

// Choosing another instance switches the stream.
select.value = 'ace';
select.dispatch('change', { target: select });
assert.deepStrictEqual(live().map(s => s.url), [url('ace')]);

// The menu's Logs item picks an instance and scrolls to the panel.
instanceLogs.show('generation', 'ming');
assert.strictEqual(select.value, 'ming');
assert.deepStrictEqual(live().map(s => s.url), [url('ming')]);
assert.ok(panel.scrolled);

// The chosen instance is deleted: the first running one takes its place.
setRows([['ace', false], ['flux', true]]);
swapped();
assert.deepStrictEqual(live().map(s => s.url), [url('flux')]);

// Another tab opens: the stream is closed until the tab is back.
openTab = 'radiance';
doc.fire('engine-tab-shown', {});
assert.strictEqual(live()[0].active, false);
openTab = 'generation';
doc.fire('engine-tab-shown', {});
assert.strictEqual(live()[0].active, true);

// A stream made while its tab is closed starts closed.
openTab = 'llama';
select.value = 'ace';
select.dispatch('change', { target: select });
assert.strictEqual(live()[0].active, false);

// A stream refused (an instance that never ran) says so.
const s = live()[0];
s.readyState = FakeStream.CLOSED;
s.onerror();
assert.match(pre.textContent, /has not run yet/);

// The next list asks for the log again, since the instance may run by now.
// The note stays until the log comes.
const asked = streams.length;
swapped();
assert.strictEqual(streams.length, asked + 1);
assert.ok(s.closed, 'the refused stream is closed for good');
assert.match(pre.textContent, /has not run yet/);
const again = streams[asked];
assert.strictEqual(again.url, url('ace'));
again.onopen();
again.onmessage({ data: 'started' });
assert.strictEqual(pre.textContent, 'started');
swapped();
assert.strictEqual(streams.length, asked + 1);

// --- ⋯ menus ---
const menu = new El('details');
menu.className = 'instance-menu';
const summary = new El('summary');
let focused = false;
summary.focus = () => { focused = true; };
const item = new El('button');
item.className = 'menu-item';
menu.appendChild(summary);
menu.appendChild(item);
doc.body.appendChild(menu);
const syncOpen = () => { if (menu.open) menu.setAttribute('open', ''); else menu.removeAttribute('open'); };
let open = false;
Object.defineProperty(menu, 'open', { get: () => open, set: v => { open = v; syncOpen(); } });

menu.open = true;
doc.fire('click', { target: item });
assert.strictEqual(menu.open, false, 'a menu item closes its menu');
menu.open = true;
doc.fire('click', { target: summary });
assert.strictEqual(menu.open, true, 'a click in the menu keeps it');
doc.fire('click', { target: doc.body });
assert.strictEqual(menu.open, false, 'a click outside closes it');
menu.open = true;
doc.fire('keydown', { key: 'Escape' });
assert.strictEqual(menu.open, false, 'Escape closes it');
assert.ok(focused, 'Escape gives the focus back to the menu button');

// --- Refresh of the table ---
// swaps reports whether the table takes an answer to a request of elt.
const table = new El('div');
doc.body.appendChild(table);
const swaps = elt => {
  const detail = { target: table, requestConfig: { elt: elt }, shouldSwap: true };
  doc.fire('htmx:beforeSwap', { detail });
  return detail.shouldSwap;
};
assert.ok(swaps(table), 'the first load');
table.appendChild(menu);
assert.ok(swaps(table), 'a refresh with nothing in progress');
menu.open = true;
assert.ok(!swaps(table), 'a refresh does not close an open menu');
assert.ok(swaps(item), 'the answer to a button that changes the table');
menu.open = false;
item.className = 'menu-item htmx-request';
assert.ok(swaps(table), 'a button that does nothing after its answer');
item.setAttribute('hx-on::after-request', 'open()');
assert.ok(!swaps(table), 'a refresh does not remove a button that opens a dialog');
item.className = 'menu-item';
assert.ok(swaps(table), 'the button has its answer');

console.log('ALL PASS');
