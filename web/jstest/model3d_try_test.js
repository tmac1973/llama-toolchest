// Drives web/static/model3d-try.js with the stub document in dom.js: the
// choices above the instance's limit are off, Make 3D model needs a picture
// and posts the form to the instance's route, each phase has its text, a
// finished model goes to the viewer and the download link once, Cancel
// deletes the job, a refused or unreachable Make 3D model or Cancel shows
// why through apiCall's notice (errors.js), a running job is found again
// after a page load or another instance, and Rig it is on only while a
// rigging instance can be used. Run by
// internal/api/js_model3d_try_test.go, which takes the elements from the
// dialog's template (ids.json, resolutions.json).
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const { El, makeDocument } = require('./dom.js');
const read = f => fs.readFileSync(path.join(__dirname, f), 'utf8');

const doc = makeDocument();
doc.head = new El('head');
global.window = global;
const dlg = new El('dialog');
dlg.id = 'model3d-try-dialog';
doc.body.appendChild(dlg);
let shown = 0;
dlg.showModal = () => { shown++; };
const E = {};
for (const id of JSON.parse(read('ids.json'))) {
  if (id === 'dialog') continue;
  E[id] = new El('div'); E[id].id = 'model3d-try-' + id; dlg.appendChild(E[id]);
}
E['texture-size'].options = [new El('option')];
E['texture-format'].value = 'png';
E['bg-removal'].value = 'auto';
E.uv.value = 'xatlas';
E.preview.hidden = E.result.hidden = E.cancel.hidden = true;
const radios = JSON.parse(read('resolutions.json')).map(v => {
  const label = new El('label'), r = new El('input');
  r.setAttribute('name', 'model3d-try-resolution'); r.value = v;
  label.appendChild(r); dlg.appendChild(label);
  return r;
});
const choose = v => radios.forEach(r => { r.checked = r.value === v; });
const chosen = () => radios.filter(r => r.checked).map(r => r.value).join();

let timers = [];
global.setTimeout = f => { timers.push(f); return timers.length; };
global.clearTimeout = () => { timers = []; };
const runTimers = () => { const t = timers; timers = []; t.forEach(f => f()); };
const settle = () => new Promise(r => setImmediate(r));

const store = {};
global.sessionStorage = { getItem: k => (k in store ? store[k] : null), setItem: (k, v) => { store[k] = v; } };
let madeURLs = 0, freedURLs = 0;
URL.createObjectURL = () => 'blob:' + (++madeURLs);
URL.revokeObjectURL = () => { freedURLs++; };
global.FormData = class { constructor() { this.fields = {}; } append(k, v) { this.fields[k] = v; } };

// fetch answers job reads from a queue; it records every call. failNext,
// when set, answers the next call instead.
let calls = [], jobReads = [], failNext = null;
const resp = (code, body) => ({ ok: code < 300, status: code, json: async () => body,
  text: async () => JSON.stringify(body), headers: { get: () => 'application/json' } });
global.fetch = async (url, opt) => {
  calls.push({ url, method: (opt && opt.method) || 'GET', body: opt && opt.body });
  if (failNext) { const f = failNext; failNext = null; return f(); }
  if (opt && opt.method === 'POST') return resp(202, { id: 'job1', status: 'queued', phase: 'queued', queue_position: 2 });
  if (opt && opt.method === 'DELETE') return resp(204, {});
  const job = jobReads.shift();
  return job ? resp(200, job) : resp(404, { error: { message: 'no 3D job' } });
};
let unhandled = null;
process.on('unhandledRejection', e => { unhandled = e; });

eval(read('errors.js'));
// rigs is what the page knows about the rigging instances, and rigged what
// Rig it gave the rigging dialog.
let rigs = { instances: [], others: 0 }, rigged = [];
global.rigTry = { info: () => rigs, openModel: (...args) => { rigged.push(args); } };
const rowsRead = id => doc.body.dispatch('htmx:afterSwap', { detail: { target: { id } } });
// load runs the page scripts again, as a page load does.
const load = () => { timers = []; doc.body.listeners = {}; eval(read('model3d-view.js')); eval(read('model3d-try.js')); };
load();
const notice = () => doc.getElementById('error-notice');
const noticeText = () => notice().querySelector('.error-notice-text').textContent;
const status = () => E.status.textContent;
const viewer = () => E.viewer.children[0];

const defaults = { 512: { faces: 150000, texture_size: 1024 }, 1024: { faces: 300000, texture_size: 2048 }, 1536: { faces: 300000, texture_size: 2048 } };
const button = (id, limit) => {
  const b = new El('button');
  b.dataset = { id, name: id.toUpperCase(), try3d: JSON.stringify({ limit, resolution: Math.min(1024, limit), max_picture_mib: 32, defaults }) };
  return b;
};
const running = phase => ({ id: 'job1', status: 'running', phase });
const done = { id: 'job1', status: 'succeeded', seed: 42, triangles: 24812, size_bytes: 9.9 * 1048576, model_url: '/api/gen/3d/jobs/job1/model' };
const picture = (name, size) => ({ name, size: size || 1000 });

(async () => {
  // The name of the download.
  for (const [name, want] of [['goblin.png', 'goblin-s42.glb'], ['My cat.2.JPEG', 'My-cat.2-s42.glb'], ['../a/b.png', 'a-b-s42.glb'],
    ['Bäcker 猫.webp', 'Bäcker-猫-s42.glb'], ['.png', 'model-s42.glb'], ['', 'model-s42.glb']]) {
    assert.strictEqual(model3dTry.modelFileName(name, 42), want, name);
  }

  // Measured at 1024: 1536 is off and says why. The viewer is loaded once,
  // as a module.
  assert.strictEqual(doc.head.children.length, 0, 'the viewer is loaded before the dialog opens');
  model3dTry.open(button('g', 1024));
  model3dTry.open(button('g', 1024));
  assert.strictEqual(shown, 2);
  assert.strictEqual(doc.head.children.length, 1);
  assert.strictEqual(doc.head.children[0].type, 'module');
  assert.strictEqual(doc.head.children[0].src, '/static/model-viewer.min.js');
  assert.strictEqual(E.name.textContent, 'G');
  assert.strictEqual(chosen(), '1024');
  assert.deepStrictEqual(radios.map(r => r.disabled), [false, false, true]);
  assert.deepStrictEqual(radios.map(r => r.parentNode.title), ['', '', 'Measure the instance at this resolution first.']);
  assert.strictEqual(E.faces.placeholder, '300000');
  assert.strictEqual(E['texture-size'].options[0].textContent, 'Default (2048)');
  choose('512'); model3dTry.resolutionChosen();
  assert.strictEqual(E.faces.placeholder, '150000');
  assert.strictEqual(E['texture-size'].options[0].textContent, 'Default (1024)');
  // Opened again, the choice stays, unless the limit is lower now.
  model3dTry.open(button('g', 1024));
  assert.strictEqual(chosen(), '512');
  choose('1024');
  model3dTry.open(button('g', 512));
  assert.strictEqual(chosen(), '512');
  model3dTry.open(button('g', 1536));
  assert.deepStrictEqual(radios.map(r => r.disabled), [false, false, false]);

  // No picture, or one that is too large: nothing is sent.
  await model3dTry.submit();
  assert.strictEqual(status(), 'Choose a picture first.');
  E.file.files = [picture('huge.png', 33 * 1048576)];
  await model3dTry.submit();
  assert.strictEqual(status(), 'The picture is larger than 32 MiB.');
  assert.strictEqual(calls.length, 0);

  // A dropped file becomes the picture, with a preview.
  let prevented = 0;
  const drag = files => ({ preventDefault() { prevented++; }, dataTransfer: { files } });
  dlg.dispatch('dragover', drag());
  assert.ok(dlg.classList.contains('model3d-drop'));
  dlg.dispatch('drop', drag([picture('goblin.png')]));
  assert.strictEqual(prevented, 2, 'the browser would open the dropped file');
  assert.ok(!dlg.classList.contains('model3d-drop'));
  assert.strictEqual(E.file.files[0].name, 'goblin.png');
  assert.strictEqual(E.preview.hidden, false);
  assert.strictEqual(E.preview.src, 'blob:1');
  assert.strictEqual(status(), '');
  dlg.dispatch('drop', drag([]));
  assert.strictEqual(E.file.files[0].name, 'goblin.png', 'a drop with no file keeps the picture');
  model3dTry.pictureChosen();
  assert.strictEqual(freedURLs, 1, 'the old preview is kept in memory');

  // Empty fields are left out.
  choose('1024');
  jobReads.push(running('starting'));
  await model3dTry.submit(); await settle();
  assert.strictEqual(calls[0].url, '/api/gen/instances/g/3d');
  assert.deepStrictEqual(calls[0].body.fields, { image: E.file.files[0], resolution: '1024', texture_format: 'png',
    normal_map: 'false', bg_removal: 'auto', uv: 'xatlas' });
  assert.strictEqual(calls[1].url, '/api/gen/3d/jobs/job1');
  assert.strictEqual(E.cancel.hidden, false);
  assert.strictEqual(E.make.disabled, true);
  // A second press while the job runs sends nothing.
  await model3dTry.submit();
  assert.strictEqual(calls.length, 2);

  // Each phase.
  assert.strictEqual(model3dTry.statusText({ status: 'queued', queue_position: 2 }), 'Waiting for the GPU (position 2)');
  assert.strictEqual(model3dTry.statusText({ status: 'queued', queue_position: 0 }), 'Waiting for the GPU');
  assert.strictEqual(status(), 'Starting trellis-server');
  for (const [phase, want] of [['preparing', 'Preparing the picture'], ['structure', 'Finding the rough shape'], ['shape', 'Building the surface'],
    ['texture', 'Painting the texture'], ['finishing', 'Reducing and packing the model'], ['new', 'Working']]) {
    jobReads.push(running(phase));
    runTimers(); await settle();
    assert.strictEqual(status(), want);
  }
  // A read that fails is tried again, with no message.
  failNext = async () => { throw new TypeError('Failed to fetch'); };
  runTimers(); await settle();
  assert.strictEqual(status(), 'Working');
  assert.strictEqual(timers.length, 1);

  // Done: the viewer, the facts and the download.
  jobReads.push(done);
  runTimers(); await settle();
  assert.strictEqual(status(), 'Done');
  assert.strictEqual(E.result.hidden, false);
  assert.strictEqual(viewer().tag, 'model-viewer');
  assert.strictEqual(viewer().getAttribute('src'), done.model_url);
  assert.ok(viewer().hasAttribute('camera-controls'));
  assert.ok(!viewer().hasAttribute('auto-rotate') && !viewer().hasAttribute('ar'));
  assert.strictEqual(E.facts.textContent, '24,812 triangles, 9.9 MiB, seed 42.');
  assert.strictEqual(E.download.getAttribute('href'), done.model_url);
  assert.strictEqual(E.download.getAttribute('download'), 'goblin-s42.glb');
  assert.strictEqual(E.cancel.hidden, true);
  assert.strictEqual(E.make.disabled, false);
  assert.strictEqual(timers.length, 0, 'a finished job is not read again');
  // Rig it is off without a rigging instance, and says what to do. The rows
  // are read again every few seconds, and it follows them.
  assert.strictEqual(E.rig.disabled, true);
  assert.strictEqual(E['rig-hint'].title, 'Download SkinTokens and add an instance on this page first.');
  model3dTry.rig();
  assert.strictEqual(rigged.length, 0);
  rigs = { instances: [], others: 1 }; rowsRead('gen-instances');
  assert.strictEqual(E.rig.disabled, true);
  assert.match(E['rig-hint'].title, /Enable or measure one/);
  rigs = { instances: [{ id: 'rig' }], others: 0 }; rowsRead('engine-notes-body');
  assert.strictEqual(E.rig.disabled, true, 'another part of the page was read');
  rowsRead('gen-instances');
  assert.strictEqual(E.rig.disabled, false);
  model3dTry.rig();
  assert.deepStrictEqual(rigged, [['job1', 'goblin.png', 'goblin-s42.glb']]);
  // The viewer is not loaded again when the dialog opens again.
  viewer().setAttribute('src', 'kept');
  jobReads.push(done);
  model3dTry.open(button('g', 1024)); await settle();
  assert.strictEqual(viewer().getAttribute('src'), 'kept');
  // A model the browser cannot show can still be downloaded.
  viewer().dispatch('error');
  assert.match(status(), /could not show the model/);
  assert.strictEqual(E.result.hidden, false);

  // All the options are sent; the new job takes the old model away.
  Object.assign(E.faces, { value: '5000' }); E.seed.value = '0'; E['texture-size'].value = '512';
  E['texture-format'].value = 'webp'; E['normal-map'].checked = true; E['bg-removal'].value = 'birefnet'; E.uv.value = 'box';
  choose('512');
  calls = [];
  jobReads.push(running('shape'));
  await model3dTry.submit(); await settle();
  assert.deepStrictEqual(calls[0].body.fields, { image: E.file.files[0], resolution: '512', faces: '5000', seed: '0', texture_size: '512',
    texture_format: 'webp', normal_map: 'true', bg_removal: 'birefnet', uv: 'box' });
  assert.strictEqual(E.result.hidden, true);
  assert.ok(!viewer().hasAttribute('src'));

  // A refused Cancel shows the reason and the job goes on.
  failNext = async () => resp(409, { error: { message: 'not now' } });
  await model3dTry.cancel(); await settle();
  assert.strictEqual(noticeText(), 'Not cancelled: not now');
  assert.strictEqual(timers.length, 1, 'the job is not read any more');
  calls = [];
  jobReads.push({ id: 'job1', status: 'cancelled' });
  await model3dTry.cancel(); await settle();
  assert.deepStrictEqual([calls[0].method, calls[0].url], ['DELETE', '/api/gen/3d/jobs/job1']);
  assert.strictEqual(status(), 'Cancelled');
  assert.strictEqual(E.make.disabled, false);
  assert.strictEqual(E.result.hidden, true);

  // A refused or unreachable Make 3D model shows why; the user can try
  // again.
  failNext = async () => resp(400, { error: { message: 'the picture is damaged' } });
  await model3dTry.submit(); await settle();
  assert.strictEqual(noticeText(), 'Not made: the picture is damaged');
  assert.strictEqual(E.make.disabled, false);
  assert.strictEqual(status(), '');
  failNext = async () => { throw new TypeError('Failed to fetch'); };
  await model3dTry.submit(); await settle();
  assert.strictEqual(noticeText(), 'Not made: the server could not be reached.');
  assert.strictEqual(E.make.disabled, false);

  // A failed job says why.
  jobReads.push({ id: 'job1', status: 'failed', error: 'no foreground in the picture' });
  await model3dTry.submit(); await settle();
  assert.strictEqual(status(), 'Failed: no foreground in the picture');
  assert.strictEqual(E.make.disabled, false);

  // A running job is found again after a page load, with the name of its
  // picture; another instance opens clean.
  jobReads.push(running('shape'));
  await model3dTry.submit(); await settle();
  E.viewer.innerHTML = '';
  load();
  E.file.files = [];
  model3dTry.open(button('h', 512)); await settle();
  assert.strictEqual(status(), '');
  assert.strictEqual(E.make.disabled, false);
  assert.strictEqual(chosen(), '512');
  jobReads.push(running('texture'));
  model3dTry.open(button('g', 1024)); await settle();
  assert.strictEqual(status(), 'Painting the texture');
  assert.strictEqual(E.cancel.hidden, false);
  jobReads.push(done);
  runTimers(); await settle();
  assert.strictEqual(E.download.getAttribute('download'), 'goblin-s42.glb');
  // Another instance in between takes the model away and stops the reads.
  model3dTry.open(button('h', 512)); await settle();
  assert.strictEqual(E.result.hidden, true);
  assert.strictEqual(timers.length, 0);
  // The server deletes jobs after a day.
  model3dTry.open(button('g', 1024)); await settle();
  assert.strictEqual(status(), 'The last job is no longer on the server.');
  assert.strictEqual(E.make.disabled, false);
  assert.strictEqual(timers.length, 0);
  calls = [];
  load();
  model3dTry.open(button('g', 1024)); await settle();
  assert.strictEqual(calls.length, 0, 'a job that is gone is asked for again');

  // The answer to Make 3D model comes after another instance was opened:
  // the job waits for its own instance.
  E.file.files = [picture('knight.webp')];
  const sent = model3dTry.submit();
  model3dTry.open(button('h', 512));
  await sent; await settle();
  assert.strictEqual(status(), '');
  assert.strictEqual(E.make.disabled, false);
  jobReads.push(done);
  model3dTry.open(button('g', 1024)); await settle();
  assert.strictEqual(E.download.getAttribute('download'), 'knight-s42.glb');

  // Without sessionStorage the dialog still works.
  global.sessionStorage = undefined;
  load();
  jobReads.push(running('shape'));
  model3dTry.open(button('g', 1024));
  await model3dTry.submit(); await settle();
  assert.strictEqual(status(), 'Building the surface');
  assert.strictEqual(unhandled, null, 'an unhandled rejection');
  console.log('ALL PASS');
})().catch(e => { console.error(e); process.exit(1); });
