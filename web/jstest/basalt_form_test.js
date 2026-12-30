// The Basalt dialog (web/static/basalt-form.js): model rows are added and
// removed, and a tested file fills in its settings without losing a name
// that the user typed.
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const { El, makeDocument } = require('./dom.js');
const doc = makeDocument();
global.window = global;
eval(fs.readFileSync(path.join(__dirname, 'managed-form.js'), 'utf8'));
eval(fs.readFileSync(path.join(__dirname, 'basalt-form.js'), 'utf8'));

function el(tag, id, parent) {
  const e = new El(tag);
  e.id = id;
  (parent || doc.body).appendChild(e);
  return e;
}
const FIELDS = ['model_curated', 'model_name', 'model_context_k', 'model_kv', 'model_vision'];
function row() {
  const r = new El('article');
  r.className = 'basalt-entry';
  for (const name of FIELDS) {
    const f = new El('input');
    f.setAttribute('name', name);
    r.appendChild(f);
  }
  const select = new El('select');
  select.setAttribute('name', 'model_file');
  select.options = [
    { dataset: {} },
    { dataset: { curated: 'qwen', name: 'qwen4-35b', context: '128', kv: 'int8', vision: 'dynamic' } },
    { dataset: { curated: 'flash', name: 'flash-next', context: '64', kv: '', vision: 'off' } },
    { dataset: {} },
  ];
  r.appendChild(select);
  r.appendChild(new El('button'));
  return r;
}
const field = (r, name) => r.querySelector('[name="' + name + '"]');
const values = r => FIELDS.map(name => field(r, name).value);
function choose(r, i) {
  const select = field(r, 'model_file');
  select.selectedIndex = i;
  basaltForm.fileChanged(select);
}

const dialog = el('dialog', 'basalt-form-dialog');
dialog.open = false;
dialog.showModal = () => { assert.ok(!dialog.open, 'showModal on an open dialog throws'); dialog.open = true; };
dialog.close = () => { dialog.open = false; };
const title = el('span', 'basalt-form-title');
const entries = el('div', 'basalt-entries');
el('template', 'basalt-entry-new').content = { cloneNode: () => row() };

// The dialog opens only when its form came.
basaltForm.open({ detail: { successful: false } }, 'Add');
assert.ok(!dialog.open);
basaltForm.open({ detail: { successful: true } }, 'Edit Basalt instance');
assert.ok(dialog.open && title.textContent === 'Edit Basalt instance');

// A save that ends closes it. One that failed shows it, open or not.
basaltForm.done();
assert.ok(!dialog.open);
basaltForm.failed();
basaltForm.failed();
assert.ok(dialog.open);

// An update that failed at once: the dialog is open when its title comes.
basaltForm.open({ detail: { successful: true } }, 'Update Basalt instance');
assert.strictEqual(title.textContent, 'Update Basalt instance');

// Another image has its own field, which must have a name then.
{
  const label = el('label', 'image-label');
  const select = el('select', 'image', label);
  const other = el('input', 'image-other', label);
  other.setAttribute('name', 'image_other');
  let focused = 0;
  other.focus = () => { focused++; };
  for (const [value, shown] of [['other', true], ['ghcr.io/tmac1973/basalt:0.11.0', false]]) {
    select.value = value;
    basaltForm.imageChanged(select);
    assert.deepStrictEqual([other.hidden, other.required, focused], [!shown, shown, 1]);
  }
}

basaltForm.addEntry();
basaltForm.addEntry();
assert.strictEqual(entries.children.length, 2);
const [first, second] = entries.children;
basaltForm.removeEntry(second.querySelector('button'));
assert.deepStrictEqual(entries.children, [first]);

// A tested file fills its settings, and the next one replaces them.
choose(first, 1);
assert.deepStrictEqual(values(first), ['qwen', 'qwen4-35b', '128', 'int8', 'dynamic']);
choose(first, 2);
assert.deepStrictEqual(values(first), ['flash', 'flash-next', '64', '', 'off']);

// A typed name stays. Another file changes no setting.
field(first, 'model_name').value = 'mine';
choose(first, 1);
assert.deepStrictEqual(values(first), ['qwen', 'mine', '128', 'int8', 'dynamic']);
field(first, 'model_kv').value = 'nvfp4';
choose(first, 3);
assert.deepStrictEqual(values(first), ['', 'mine', '128', 'nvfp4', 'dynamic']);

// A link from the Models page opens the dialog with the file, once: the
// address loses it, so that a reload does not open it again.
{
  const form = el('div', 'basalt-form', dialog);
  const asked = [], urls = [];
  global.htmx = { ajax: (method, url, opts) => { assert.strictEqual(opts.source, form); assert.strictEqual(opts.target, form); asked.push(method + ' ' + url); } };
  global.history = { replaceState: (_, __, url) => urls.push(url) };
  const focused = [];
  for (const id of ['old', 'new']) {
    const name = el('input', id, form);
    name.setAttribute('name', 'model_name');
    name.focus = () => focused.push(id);
  }
  const visit = search => {
    basaltForm.done();
    form.listeners = {};
    global.location = { search, pathname: '/server', hash: '#basalt' };
    basaltForm.openFromAddress();
    form.dispatch('htmx:afterRequest', { detail: { successful: true } });
  };
  visit('?basalt_file=a--b%2Fq+%26+4.basalt&basalt_instance=main&x=1');
  assert.ok(dialog.open && title.textContent === 'Edit Basalt instance');
  assert.deepStrictEqual(focused, ['new']);
  visit('?basalt_file=q4.basalt');
  assert.ok(dialog.open && title.textContent === 'Add Basalt instance');
  visit('?basalt_instance=main');
  assert.ok(!dialog.open);
  assert.deepStrictEqual(asked, ['GET /api/basalt/instances/form?file=a--b%2Fq+%26+4.basalt&id=main', 'GET /api/basalt/instances/form?file=q4.basalt']);
  assert.deepStrictEqual(urls, ['/server?x=1#basalt', '/server#basalt']);
}

console.log('ALL PASS');
