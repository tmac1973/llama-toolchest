// The Strata dialog (web/static/strata-form.js): the chosen model shows what
// Strata says about it and fills in its name and its context without losing
// what the user chose, several GPUs need a Main card, and the output of a save
// stays as the user left it.
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const { El, makeDocument } = require('./dom.js');
const doc = makeDocument();
global.window = global;
eval(fs.readFileSync(path.join(__dirname, 'managed-form.js'), 'utf8'));
eval(fs.readFileSync(path.join(__dirname, 'strata-form.js'), 'utf8'));

function el(tag, attrs, parent) {
  const e = new El(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === 'name') e.setAttribute('name', v); else e[k] = v;
  }
  (parent || doc.body).appendChild(e);
  return e;
}
const dialog = el('dialog', { id: 'strata-form-dialog', open: false });
dialog.showModal = () => { assert.ok(!dialog.open, 'showModal on an open dialog throws'); dialog.open = true; };
dialog.close = () => { dialog.open = false; };
const title = el('span', { id: 'strata-form-title' });
const root = el('div', { id: 'strata-form' }, dialog);
const form = el('form', {}, root);
const field = el('div', { id: 'strata-model-field' }, form);
const model = el('select', { name: 'model' }, field);
model.options = [
  { value: '', dataset: {} },
  { value: 'qwen', dataset: { name: 'qwen4-35b', images: 'true', context: '131072' } },
  { value: 'glimmer', dataset: { name: 'glimmer', images: 'false', context: '65536' } },
];
const abouts = ['qwen', 'glimmer'].map(key => el('div', { className: 'strata-model-about', hidden: true, dataset: { model: key } }, field));
const name = el('input', { name: 'model_name', value: '' }, form);
const context = el('select', { name: 'context', value: '65536', dataset: { usual: '65536' } }, form);
const vision = el('select', { name: 'vision', value: 'no' }, form);
vision.options = ['gpu', 'cpu', 'no'].map(value => ({ value, disabled: false }));

function choose(i) {
  model.selectedIndex = i;
  model.value = model.options[i].value;
  strataForm.modelChanged(model);
}
const state = () => [name.value, vision.value, vision.options.map(o => o.disabled), abouts.map(a => a.hidden)];

strataForm.open({ detail: { successful: false } }, 'Add');
assert.ok(!dialog.open);
strataForm.open({ detail: { successful: true } }, 'Add Strata instance');
assert.ok(dialog.open && title.textContent === 'Add Strata instance');

// Each model brings its name, and image input when it has the file.
choose(1);
assert.deepStrictEqual(state(), ['qwen4-35b', 'gpu', [false, false, false], [false, true]]);
choose(2);
assert.deepStrictEqual(state(), ['glimmer', 'no', [true, true, false], [true, false]]);
choose(0);
assert.deepStrictEqual(state(), ['', 'no', [true, true, false], [true, true]]);

// A typed name stays.
name.value = 'mine';
choose(1);
assert.strictEqual(name.value, 'mine');

// A tested build brings its context, and the next model its own. A context
// that the user chose stays.
assert.strictEqual(context.value, '131072');
choose(0);
assert.strictEqual(context.value, '131072', 'no model has no context');
choose(2);
assert.strictEqual(context.value, '65536');
context.value = '32768';
choose(1);
assert.strictEqual(context.value, '32768');

// A scan replaces the list. The user's choice of the image input stays,
// unless the model has no image file any more.
vision.value = 'cpu';
strataForm.modelsLoaded(field);
assert.deepStrictEqual([vision.value, vision.options[0].disabled], ['cpu', false]);
vision.value = 'no';
strataForm.modelsLoaded(field);
assert.strictEqual(vision.value, 'no');
vision.value = 'cpu';
model.options[1].dataset.images = 'false';
strataForm.modelsLoaded(field);
assert.deepStrictEqual([vision.value, vision.options[0].disabled], ['no', true]);
model.options[1].dataset.images = 'true';
strataForm.modelsLoaded(field);
assert.deepStrictEqual([vision.value, vision.options[0].disabled], ['gpu', false], 'the image file came with a download');

// The output of a save: closed at first, then as the user left it.
function poll(height) {
  root.children.slice().forEach(c => root.removeChild(c));
  const details = el('details', { className: 'strata-output', open: false }, root);
  const pre = el('pre', { scrollHeight: height, clientHeight: 100 }, details);
  strataForm.loaded(root);
  return { details, pre };
}
assert.ok(!poll(300).details.open);
let now = poll(300);
now.details.open = true;
strataForm.outputToggled(now.details);
assert.strictEqual(now.pre.scrollTop, 300, 'it opens at the end');
now = poll(400);
assert.deepStrictEqual([now.details.open, now.pre.scrollTop], [true, 400], 'it follows the end');
now.pre.scrollTop = 50;
strataForm.outputScrolled(now.pre);
now = poll(500);
assert.strictEqual(now.pre.scrollTop, 50, 'it stays where the user reads');
now.pre.scrollTop = 398;
strataForm.outputScrolled(now.pre);
assert.strictEqual(poll(600).pre.scrollTop, 600);
now.details.open = false;
strataForm.outputToggled(now.details);
assert.ok(!poll(600).details.open);
now.details.open = true;
strataForm.outputToggled(now.details);
strataForm.open({ detail: { successful: true } }, 'Edit Strata instance');
assert.ok(!poll(600).details.open, 'another dialog starts with it closed');

// A link from the Download Models page opens the dialog with the file, once:
// the address loses it, so that a reload does not open it again.
{
  const asked = [], urls = [];
  global.htmx = { ajax: (method, url, opts) => { assert.ok(opts.source === root && opts.target === root); asked.push(method + ' ' + url); } };
  global.history = { replaceState: (_, __, url) => urls.push(url) };
  const visit = search => {
    strataForm.done();
    root.listeners = {};
    global.location = { search, pathname: '/server', hash: '#strata' };
    strataForm.openFromAddress();
    root.dispatch('htmx:afterRequest', { detail: { successful: true } });
  };
  visit('?strata_file=strata%2Fa--b%2Fq+%26+4.gguf&x=1');
  assert.ok(dialog.open && title.textContent === 'Add Strata instance');
  visit('?x=1');
  assert.ok(!dialog.open);
  assert.deepStrictEqual(asked, ['GET /api/strata/instances/form?file=strata%2Fa--b%2Fq+%26+4.gguf']);
  assert.deepStrictEqual(urls, ['/server?x=1#strata']);
}

// Several GPUs: the dialog asks for the Main card, and there is one request at
// a time.
{
  const form = el('form', {}, dialog);
  const gpus = el('fieldset', { id: 'strata-gpus' }, form);
  const boxes = ['0', '1', '2'].map(value => el('input', { name: 'gpu', type: 'checkbox', value }, gpus));
  const several = el('div', { id: 'strata-several', hidden: true }, form);
  // The best one is first.
  const main = el('select', { name: 'main_gpu', value: '2' }, several);
  main.options = ['2', '0', '1'].map(value => ({ value, disabled: true, hidden: true }));
  const parallel = el('input', { name: 'parallel', value: '4', readOnly: false }, form);
  const choose = (...on) => {
    boxes.forEach(box => { box.checked = on.includes(box.value); });
    strataForm.gpusChanged(gpus);
    return [several.hidden, main.value, parallel.value, parallel.readOnly];
  };
  assert.deepStrictEqual(choose('0'), [true, '0', '4', false]);
  assert.deepStrictEqual(choose('0', '1'), [false, '0', '1', true]);
  assert.deepStrictEqual(main.options.map(o => [o.disabled, o.hidden]), [[true, true], [false, false], [false, false]]);
  assert.deepStrictEqual(choose('0', '1', '2'), [false, '2', '1', true], 'a better card is the proposal');
  main.value = '1';
  main.dataset.chosen = 'true';
  assert.deepStrictEqual(choose('1', '2'), [false, '1', '1', true], 'the choice of the user stays');
  assert.deepStrictEqual(choose('0', '2'), [false, '2', '1', true], 'without this card, the proposal is back');
  assert.deepStrictEqual(choose('0', '1'), [false, '0', '1', true], 'and it is a proposal again');
  assert.deepStrictEqual(choose('1'), [true, '1', '4', false], 'the number of requests is back');
  assert.deepStrictEqual(choose(), [true, '1', '4', false]);
  // The dialog of an instance that has two GPUs.
  parallel.value = '1';
  parallel.readOnly = true;
  delete parallel.dataset.before;
  assert.deepStrictEqual(choose('0'), [true, '0', '1', false]);
}

strataForm.done();
assert.ok(!dialog.open);
strataForm.failed();
assert.ok(dialog.open);
strataForm.loaded(el('div', {}));

console.log('ALL PASS');
