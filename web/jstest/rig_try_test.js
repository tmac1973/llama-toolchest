// Drives web/static/rig-try.js with the stub document in dom.js, next to the
// 3D dialog (model3d-try.js), with which it shares model3d-view.js: a file or
// a 3D job is needed, what is sent as the instance, the texts before and
// during the job, a finished job sets the viewer and the download once, the
// switch changes between the two addresses, the bone names change only the
// link, Cancel, refusals, a job found again after a page load or another
// model, and a dropped file in both dialogs, whichever opens first. Run by
// internal/api/js_rig_try_test.go, which takes the elements from the dialogs'
// templates (ids.json, ids3d.json).
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const { El, makeDocument } = require('./dom.js');
const read = f => fs.readFileSync(path.join(__dirname, f), 'utf8');

const doc = makeDocument();
global.window = global;
let shown, E, E3, dlg, dlg3, rows;
// page builds the document anew. A dialog's handlers stay with its elements.
function page() {
  doc.head = new El('head');
  doc.body.innerHTML = ''; doc.body.listeners = {};
  rows = new El('div'); rows.id = 'gen-instances'; doc.body.appendChild(rows);
  shown = [];
  const dialog = (prefix, file) => {
    const d = new El('dialog'), els = {};
    d.id = prefix + 'dialog'; d.setAttribute('open', '');
    d.showModal = () => { shown.push(d.id); };
    for (const id of JSON.parse(read(file))) {
      if (id === 'dialog') continue;
      els[id] = new El('div'); els[id].id = prefix + id; d.appendChild(els[id]);
    }
    doc.body.appendChild(d);
    return [d, els];
  };
  [dlg, E] = dialog('rig-try-', 'ids.json');
  [dlg3, E3] = dialog('model3d-try-', 'ids3d.json');
  E3['texture-size'].options = [new El('option')];
  E['bone-names'].value = 'mixamo';
  E.result.hidden = E.cancel.hidden = E.model.hidden = E['instance-field'].hidden = true;
}

let timers = [];
global.setTimeout = f => { timers.push(f); return timers.length; };
global.clearTimeout = () => { timers = []; };
const runTimers = () => { const t = timers; timers = []; t.forEach(f => f()); };
const settle = () => new Promise(r => setImmediate(r));

const store = {};
global.sessionStorage = { getItem: k => (k in store ? store[k] : null), setItem: (k, v) => { store[k] = v; } };
let reduced = false;
global.matchMedia = q => ({ matches: reduced && q === '(prefers-reduced-motion: reduce)' });
URL.createObjectURL = () => 'blob:';
URL.revokeObjectURL = () => {};
global.FormData = class { constructor() { this.fields = {}; } append(k, v) { this.fields[k] = v; } };

// fetch answers job reads from a queue; it records every call. failNext,
// when set, answers the next call instead.
let calls = [], jobReads = [], failNext = null;
const resp = (code, body) => ({ ok: code < 300, status: code, json: async () => body,
  text: async () => JSON.stringify(body), headers: { get: () => 'application/json' } });
global.fetch = async (url, opt) => {
  calls.push({ url, method: (opt && opt.method) || 'GET', body: opt && opt.body });
  if (failNext) { const f = failNext; failNext = null; return f(); }
  if (opt && opt.method === 'POST') return resp(202, { id: 'rig1', status: 'queued', phase: 'queued', queue_position: 2 });
  if (opt && opt.method === 'DELETE') return resp(204, {});
  const job = jobReads.shift();
  return job ? resp(200, job) : resp(404, { error: { message: 'no rig job' } });
};
let unhandled = null;
process.on('unhandledRejection', e => { unhandled = e; });

// load runs the page scripts, as a page load does.
function load() {
  timers = [];
  page();
  ['errors.js', 'model3d-view.js', 'model3d-try.js', 'rig-try.js'].forEach(f => eval(read(f)));
}
// instances puts the rigging instances into the page, as the table of
// instances does when it is read again.
const inst = (id, gpu, set) => ({ id, name: id.toUpperCase(), gpu, set: set || 'f16' });
function instances(list, others) {
  rows.innerHTML = '';
  const table = new El('table');
  table.setAttribute('data-rig-try', JSON.stringify({ max_file_mib: 256, instances: list, others: others || 0 }));
  rows.appendChild(table);
  doc.body.dispatch('htmx:afterSwap', { detail: { target: rows } });
}
const row = id => { const b = new El('button'); b.dataset = { id, name: id.toUpperCase() }; return b; };
const file = (name, size) => ({ name, size: size || 1000 });
const status = () => E.status.textContent;
const viewer = () => E.viewer.children[0];
const noticeText = () => { const n = doc.getElementById('error-notice'); return n && !n.hidden ? n.querySelector('.error-notice-text').textContent : ''; };
const choices = () => E.instance.children.map(o => [o.value, o.textContent]);
const post = () => calls.find(c => c.method === 'POST').body.fields;
const running = phase => ({ id: 'rig1', status: 'running', phase });
const done = { id: 'rig1', status: 'succeeded', seed: 42, skeleton: 'humanoid', joints: 34, size_bytes: 17 * 1048576,
  model_url: '/api/gen/3d/rig/jobs/rig1/model' };
const preview = '/api/gen/3d/rig/jobs/rig1/preview';

(async () => {
  load();
  instances([inst('rig', 0)]);
  for (const [name, want] of [['goblin.png', 'goblin-s42-rigged.glb'], ['My golem.v2.glb', 'My-golem.v2-s42-rigged.glb'], ['', 'model-s42-rigged.glb']]) {
    assert.strictEqual(rigTry.rigFileName(name, 42), want);
  }

  // Try it: a field for a file, and no choice with one instance. Without a
  // file, or with one that is too large, nothing is sent.
  rigTry.open(row('rig'));
  assert.deepStrictEqual(shown, ['rig-try-dialog']);
  assert.strictEqual(E.title.textContent, 'Try RIG');
  assert.deepStrictEqual([E.model.hidden, E['file-field'].hidden, E.file.disabled, E['instance-field'].hidden], [true, false, false, true]);
  await rigTry.submit();
  assert.strictEqual(status(), 'Choose a GLB file first.');
  E.file.files = [file('huge.glb', 256 * 1048576 + 1)];
  await rigTry.submit();
  assert.strictEqual(status(), 'The file is larger than 256 MiB.');
  assert.strictEqual(calls.length, 0);
  E.file.files = [file('golem.glb', 256 * 1048576)];
  rigTry.fileChosen();
  assert.strictEqual(status(), '');

  // The file goes to the row's instance. Until the server has a job, the
  // status says so, and a second press sends nothing.
  jobReads.push(running('rigging'));
  let sent = rigTry.submit();
  assert.strictEqual(status(), 'Sending the model');
  assert.strictEqual(E.make.disabled, true);
  assert.strictEqual(E.cancel.hidden, true, 'there is no job to cancel yet');
  rigTry.submit();
  await sent; await settle();
  assert.deepStrictEqual(calls.map(c => c.method + ' ' + c.url), ['POST /api/gen/3d/rig/jobs', 'GET /api/gen/3d/rig/jobs/rig1']);
  assert.deepStrictEqual(post(), { file: E.file.files[0], model: 'rig' });
  assert.strictEqual(E.cancel.hidden, false);
  assert.strictEqual(E.make.disabled, true);

  // The texts of a job.
  for (const [job, want] of [[{ status: 'queued', queue_position: 2 }, 'Waiting for the GPU (position 2)'], [{ status: 'queued', queue_position: 0 }, 'Waiting for the GPU'],
    [running('rigging'), 'Making the skeleton and the skin weights'], [running('finishing'), 'Putting the rig into the model'], [running('new'), 'Working'],
    [{ status: 'failed', error: 'the GPU memory ran out' }, 'Failed: the GPU memory ran out'], [{ status: 'cancelled' }, 'Cancelled']]) {
    assert.strictEqual(rigTry.statusText(job), want);
  }
  assert.strictEqual(status(), 'Making the skeleton and the skin weights');
  // A read that fails is tried again, with no message.
  failNext = async () => { throw new TypeError('Failed to fetch'); };
  runTimers(); await settle();
  assert.strictEqual(timers.length, 1);

  // Done: the preview with its motion, the facts and the download. The
  // preview can take a while, and the status says so.
  jobReads.push(done);
  runTimers(); await settle();
  assert.strictEqual(E.result.hidden, false);
  assert.strictEqual(status(), 'Done. Loading the preview');
  viewer().dispatch('load');
  assert.strictEqual(status(), 'Done');
  assert.strictEqual(viewer().tag, 'model-viewer');
  assert.ok(viewer().hasAttribute('autoplay') && viewer().hasAttribute('camera-controls') && !viewer().hasAttribute('ar'));
  assert.strictEqual(E.motion.checked, true);
  assert.strictEqual(viewer().getAttribute('src'), preview);
  assert.strictEqual(E.facts.textContent, '34 joints, human-like skeleton, 17.0 MiB, seed 42.');
  assert.strictEqual(E.download.getAttribute('href'), done.model_url + '?bone_names=mixamo');
  assert.strictEqual(E.download.getAttribute('download'), 'golem-s42-rigged.glb');
  assert.deepStrictEqual([E.cancel.hidden, E.make.disabled, timers.length], [true, false, 0]);

  // The switch changes between the two addresses. The bone names change the
  // link, and the viewer loads nothing for them.
  E.motion.checked = false; rigTry.motionChanged();
  assert.strictEqual(viewer().getAttribute('src'), done.model_url);
  assert.strictEqual(status(), 'Done. Loading the preview');
  viewer().dispatch('load');
  viewer().setAttribute('src', 'kept');
  for (const names of ['godot', 'none', 'mixamo', 'godot']) {
    E['bone-names'].value = names; rigTry.namesChosen();
    assert.strictEqual(E.download.getAttribute('href'), done.model_url + '?bone_names=' + names);
  }
  assert.strictEqual(viewer().getAttribute('src'), 'kept');
  assert.strictEqual(status(), 'Done');
  // Opened again, the model stays in the viewer.
  jobReads.push(done);
  rigTry.open(row('rig')); await settle();
  assert.strictEqual(viewer().getAttribute('src'), 'kept');
  assert.strictEqual(status(), 'Done');
  E.motion.checked = true; rigTry.motionChanged();
  assert.strictEqual(viewer().getAttribute('src'), preview);
  // A preview that does not come leaves the download.
  viewer().dispatch('error');
  assert.match(status(), /^Done, but the preview could not be shown/);
  assert.strictEqual(E.result.hidden, false);

  // Another try: the old model goes at once, and the seed is sent. A
  // skeleton that is not human-like has no choice of names; the next one has
  // the choice of before.
  const other = Object.assign({}, done, { skeleton: 'other', joints: 1, seed: 7 });
  E.seed.value = ' 7 ';
  calls = []; jobReads.push(other);
  sent = rigTry.submit();
  assert.ok(E.result.hidden && !viewer().hasAttribute('src'));
  viewer().dispatch('load');
  assert.strictEqual(status(), 'Sending the model', 'the event of the old model');
  await sent; await settle();
  assert.deepStrictEqual(post(), { file: E.file.files[0], model: 'rig', seed: '7' });
  assert.strictEqual(E.facts.textContent, '1 joint, other skeleton, 17.0 MiB, seed 7.');
  assert.deepStrictEqual([E['bone-names'].disabled, E['bone-names'].value], [true, 'none']);
  assert.strictEqual(E['bone-names-field'].title, 'Toolchest names the bones of human-like skeletons only.');
  assert.strictEqual(E.download.getAttribute('href'), done.model_url);
  assert.strictEqual(E.download.getAttribute('download'), 'golem-s7-rigged.glb');
  jobReads.push(done);
  await rigTry.submit(); await settle();
  assert.deepStrictEqual([E['bone-names'].disabled, E['bone-names'].value], [false, 'godot']);
  assert.strictEqual(E.download.getAttribute('href'), done.model_url + '?bone_names=godot');
  E.seed.value = '';

  // Cancel.
  calls = []; jobReads.push(running('rigging'));
  await rigTry.submit(); await settle();
  failNext = async () => resp(500, { error: { message: 'not now' } });
  await rigTry.cancel(); await settle();
  assert.strictEqual(noticeText(), 'Not cancelled: not now');
  assert.strictEqual(timers.length, 1, 'the job is not read any more');
  calls = []; jobReads.push({ id: 'rig1', status: 'cancelled' });
  await rigTry.cancel(); await settle();
  assert.deepStrictEqual([calls[0].method, calls[0].url], ['DELETE', '/api/gen/3d/rig/jobs/rig1']);
  assert.deepStrictEqual([status(), E.make.disabled, E.cancel.hidden, E.result.hidden], ['Cancelled', false, true, true]);

  // A refusal, and a server that is gone, show why, and the user can try
  // again. A job that fails says why in the status.
  failNext = async () => resp(400, { error: { message: 'the model already has a skeleton; send it without one' } });
  await rigTry.submit(); await settle();
  assert.strictEqual(noticeText(), 'Not rigged: the model already has a skeleton; send it without one');
  assert.deepStrictEqual([status(), E.make.disabled], ['', false]);
  failNext = async () => { throw new TypeError('Failed to fetch'); };
  await rigTry.submit(); await settle();
  assert.strictEqual(noticeText(), 'Not rigged: the server could not be reached.');
  jobReads.push({ id: 'rig1', status: 'failed', error: 'the instance is disabled' });
  await rigTry.submit(); await settle();
  assert.strictEqual(noticeText(), '');
  assert.deepStrictEqual([status(), E.make.disabled], ['Failed: the instance is disabled', false]);

  // Several instances with one model set: Automatic is there, and Try it
  // chooses its row. Automatic sends no instance.
  instances([inst('rig', 0), inst('two', 1)]);
  rigTry.open(row('two')); await settle();
  assert.strictEqual(E['instance-field'].hidden, false);
  assert.deepStrictEqual(choices(), [['', 'Automatic'], ['rig', 'RIG (GPU 0)'], ['two', 'TWO (GPU 1)']]);
  assert.strictEqual(E.instance.value, 'two');
  calls = []; jobReads.push(done);
  await rigTry.submit(); await settle();
  assert.strictEqual(post().model, 'two');
  E.instance.value = '';
  calls = []; jobReads.push(done);
  await rigTry.submit(); await settle();
  assert.ok(!('model' in post()));
  // The list follows the page. The choice stays while it is there, and the
  // list is not written again without a reason: that would close it.
  E.instance.value = 'rig';
  const before = E.instance.children[0];
  instances([inst('rig', 0), inst('two', 1)]);
  assert.strictEqual(E.instance.children[0], before);
  instances([inst('rig', 0), inst('two', 1), inst('three', 2)]);
  assert.deepStrictEqual([E.instance.value, choices().length], ['rig', 4]);
  instances([inst('two', 1), inst('three', 2)]);
  assert.strictEqual(E.instance.value, '');
  // One is left, and it is not the row's: the row's is sent, and the server
  // says what is wrong with it.
  instances([inst('three', 2)], 1);
  assert.strictEqual(E['instance-field'].hidden, true);
  calls = []; failNext = async () => resp(503, { error: { message: 'backend two is disabled' } });
  await rigTry.submit(); await settle();
  assert.strictEqual(post().model, 'two');
  assert.strictEqual(noticeText(), 'Not rigged: backend two is disabled');
  // Different model sets: no Automatic, as the server would refuse it.
  instances([inst('rig', 0), inst('two', 1, 'f32')]);
  assert.deepStrictEqual(choices(), [['rig', 'RIG (GPU 0)'], ['two', 'TWO (GPU 1)']]);
  assert.strictEqual(E.instance.value, 'rig');

  // Rig it: the model's name and no file. The first instance is chosen
  // without Automatic. The notice about the last model is gone.
  rigTry.openModel('3f9c', 'goblin.png', 'goblin-s5.glb');
  assert.strictEqual(noticeText(), '');
  assert.strictEqual(E.title.textContent, 'Rig a 3D model');
  assert.strictEqual(E['model-name'].textContent, 'goblin-s5.glb');
  assert.deepStrictEqual([E.model.hidden, E['file-field'].hidden, E.file.disabled, E.instance.value, status()], [false, true, true, 'rig', '']);
  calls = []; jobReads.push(done);
  sent = rigTry.submit();
  assert.strictEqual(status(), 'Checking the model');
  await sent; await settle();
  assert.deepStrictEqual(post(), { job: '3f9c', model: 'rig' });
  assert.strictEqual(E.download.getAttribute('download'), 'goblin-s42-rigged.glb');
  // With Automatic, or with one instance, no instance is sent.
  for (const list of [[inst('rig', 0), inst('two', 1)], [inst('rig', 0)]]) {
    instances(list);
    rigTry.openModel('j' + list.length, 'goblin.png', 'goblin-s5.glb');
    assert.deepStrictEqual([E.instance.value, E['instance-field'].hidden], ['', list.length === 1]);
    calls = []; jobReads.push(done);
    await rigTry.submit(); await settle();
    assert.deepStrictEqual(post(), { job: 'j' + list.length });
  }

  // Another model is opened while the server checks this one. Back at this
  // one, it is still checked and not sent twice; its job comes later.
  let answer;
  delete store['rig-try:job:3f9c'];
  rigTry.openModel('3f9c', 'goblin.png', 'goblin-s5.glb');
  calls = []; jobReads = [];
  failNext = () => new Promise(r => { answer = () => r(resp(202, { id: 'rig9', status: 'queued', phase: 'queued', queue_position: 1 })); });
  sent = rigTry.submit();
  jobReads.push(running('rigging'));
  rigTry.openModel('j1', 'knight.png', 'knight-s1.glb'); await settle();
  assert.strictEqual(status(), 'Making the skeleton and the skin weights');
  rigTry.openModel('3f9c', 'goblin.png', 'goblin-s5.glb');
  assert.deepStrictEqual([status(), E.make.disabled, timers.length], ['Checking the model', true, 0]);
  rigTry.submit();
  assert.strictEqual(calls.filter(c => c.method === 'POST').length, 1);
  answer(); await sent;
  assert.strictEqual(status(), 'Waiting for the GPU (position 1)');
  assert.strictEqual(JSON.parse(store['rig-try:job:3f9c']).job, 'rig9');
  await settle();

  // An answer about the job of before comes after another model was opened.
  store['rig-try:job:late'] = JSON.stringify({ job: 'rig1', name: 'ogre.png' });
  failNext = () => new Promise(r => { answer = () => r(resp(200, done)); });
  rigTry.openModel('late', 'ogre.png', 'ogre-s1.glb');
  rigTry.openModel('j3', 'chair.png', 'chair-s1.glb');
  answer(); await settle();
  assert.deepStrictEqual([status(), E.result.hidden, timers.length], ['', true, 0]);

  // A job is found again after a page load, for its own source only, and one
  // that the server has deleted is not asked for twice. With reduced motion
  // the switch is off at first.
  reduced = true;
  store['rig-try:inst:rig'] = JSON.stringify({ job: 'rig1', name: 'golem.glb' });
  load(); instances([inst('rig', 0)]);
  jobReads = [done];
  rigTry.open(row('rig')); await settle();
  assert.strictEqual(E.motion.checked, false);
  assert.strictEqual(viewer().getAttribute('src'), done.model_url);
  assert.strictEqual(E.download.getAttribute('download'), 'golem-s42-rigged.glb');
  rigTry.open(row('two')); await settle();
  assert.deepStrictEqual([status(), E.result.hidden], ['The last job is no longer on the server.', true]);
  calls = [];
  load(); instances([inst('rig', 0)]);
  rigTry.open(row('two')); await settle();
  assert.strictEqual(calls.length, 0, 'a job that is gone is asked for again');

  // Each dialog takes dropped files, whichever opens first, and the viewer is
  // loaded once.
  const button3D = new El('button');
  button3D.dataset = { id: 'g', name: 'G', try3d: JSON.stringify({ limit: 512, resolution: 512, defaults: {} }) };
  for (const order of [[0, 1], [1, 0]]) {
    Object.keys(store).forEach(k => delete store[k]);
    load(); instances([inst('rig', 0)]);
    const opens = [() => rigTry.open(row('rig')), () => model3dTry.open(button3D)];
    order.forEach(i => { opens[i](); opens[i](); });
    for (const [d, els, name] of [[dlg, E, 'golem.glb'], [dlg3, E3, 'goblin.png']]) {
      let prevented = 0;
      const drag = files => ({ preventDefault() { prevented++; }, dataTransfer: { files } });
      d.dispatch('dragover', drag());
      assert.ok(d.classList.contains('model3d-drop'), order + ' ' + name);
      d.dispatch('drop', drag([file(name)]));
      assert.ok(!d.classList.contains('model3d-drop'));
      assert.strictEqual(prevented, 2, 'one handler for each event, in the order ' + order);
      assert.strictEqual(els.file.files[0].name, name);
    }
    assert.strictEqual(doc.head.children.length, 1);
    assert.strictEqual(doc.head.children[0].src, '/static/model-viewer.min.js');
  }
  // Rig it has its model already: a dropped file changes nothing, but the
  // browser does not open it.
  rigTry.openModel('3f9c', 'goblin.png', 'goblin-s5.glb');
  let prevented = 0;
  for (const type of ['dragover', 'drop']) {
    dlg.dispatch(type, { preventDefault() { prevented++; }, dataTransfer: { files: [file('other.glb')] } });
    assert.ok(!dlg.classList.contains('model3d-drop'));
  }
  assert.strictEqual(prevented, 2);
  assert.strictEqual(E.file.files[0].name, 'golem.glb');

  // Without rows in the table there is no instance, and no error.
  rows.innerHTML = '';
  assert.deepStrictEqual(rigTry.info().instances, []);
  // Without sessionStorage the dialog still works.
  global.sessionStorage = undefined;
  load(); instances([inst('rig', 0)]);
  jobReads = [done];
  rigTry.openModel('3f9c', 'goblin.png', 'goblin-s5.glb');
  await rigTry.submit(); await settle();
  assert.strictEqual(E.result.hidden, false);
  assert.strictEqual(unhandled, null, 'an unhandled rejection');
  console.log('ALL PASS');
})().catch(e => { console.error(e); process.exit(1); });
