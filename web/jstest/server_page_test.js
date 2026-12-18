// The Server page's own scripts (server.html): the fork instance form,
// the Radiance dialog's tp limit, and the engine notes strip. Run by
// internal/api/js_server_test.go.
const assert = require('assert');
const fs = require('fs');
const { El, makeDocument } = require('./dom.js');

const doc = makeDocument();
const ajax = [];
global.htmx = { ajax(method, url, opts) { ajax.push({ method, url, opts }); } };
eval(fs.readFileSync(__dirname + '/server.js', 'utf8'));

function el(tag, props, children) {
  const e = new El(tag);
  Object.entries(props || {}).forEach(([k, v]) => {
    if (k === 'dataset') Object.assign(e.dataset, v); else e[k] = v;
  });
  (children || []).forEach(c => e.appendChild(c));
  return e;
}
// select builds a <select> whose options list is its children, as the
// scripts read it.
function select(id, value, opts) {
  const s = el('select', { id, value }, opts.map(o => el('option', o)));
  s.options = s.children;
  s.options.forEach(o => { o.selected = o.value === value; });
  return s;
}

// --- Fork instance form ---
const fork = select('fork-form-fork', 'avalon', [{ value: 'avalon' }, { value: 'other' }]);
const aboutAvalon = el('div', { className: 'fork-form-about', dataset: { fork: 'avalon', maxGpus: '2', hrx: 'true' } });
const aboutOther = el('div', { className: 'fork-form-about', dataset: { fork: 'other', maxGpus: '1', decensor: 'true' } });
const gpu = select('fork-form-gpu', '0', [{ value: '0' }, { value: '1' }]);
const second = select('fork-form-second-gpu', '0', [{ value: '' }, { value: '0' }, { value: '1' }]);
const secondLabel = el('label', { id: 'fork-form-second-gpu-label' });
const build = select('fork-form-build', 'b-other', [
  { value: '' }, { value: 'b-avalon', dataset: { fork: 'avalon' } }, { value: 'b-other', dataset: { fork: 'other' } },
]);
const set = select('fork-form-set', 'b', [
  { value: 'iq3ks', dataset: { fork: 'avalon', ready: 'false' } },
  { value: 'a', dataset: { fork: 'other', ready: 'false' } },
  { value: 'b', dataset: { fork: 'other', ready: 'true' } },
]);
const setMissing = el('p', { id: 'fork-form-set-missing' });
const decensor = el('input', { id: 'fork-form-decensor' });
const decensorLabel = el('label', { id: 'fork-form-decensor-label' });
const hrx = el('input', { id: 'fork-form-hrx' });
const hrxLabel = el('label', { id: 'fork-form-hrx-label' });
doc.body.appendChild(el('form', { id: 'fork-form' }, [fork, aboutAvalon, aboutOther, set, setMissing, gpu, secondLabel, second, build, decensorLabel, decensor, hrxLabel, hrx]));

forkFormChanged();
assert.strictEqual(aboutAvalon.hidden, false, 'the chosen fork\'s notes show');
assert.strictEqual(aboutOther.hidden, true, 'another fork\'s notes are hidden');
assert.strictEqual(secondLabel.hidden, false, 'a fork that can use two GPUs offers the second GPU');
assert.strictEqual(second.disabled, false);
assert.strictEqual(decensorLabel.hidden, true, 'a fork without refusal removal hides the switch');
assert.strictEqual(decensor.disabled, true, 'and does not send it');
assert.strictEqual(hrxLabel.hidden, false, 'a fork with HRX shows the switch');
assert.strictEqual(hrx.disabled, false);
assert.strictEqual(second.options[1].hidden, true, 'the second GPU cannot be the first one');
assert.strictEqual(second.value, '', 'a second GPU equal to the first is cleared');
assert.strictEqual(build.options[1].hidden, false, 'the fork\'s own build is offered');
assert.strictEqual(build.options[2].hidden, true, 'another fork\'s build is hidden');
assert.strictEqual(build.value, '', 'a hidden build is no longer chosen');
assert.deepStrictEqual(set.options.map(o => o.hidden), [false, true, true], 'only the fork\'s own sets are offered');
assert.strictEqual(set.value, 'iq3ks', 'a set of another fork is replaced by one of this fork');
assert.strictEqual(setMissing.hidden, false, 'a set not downloaded yet says so');
let q = new URLSearchParams(ajax.pop().url.split('?')[1]);
assert.deepStrictEqual([q.get('fork'), q.get('set'), q.get('gpu'), q.get('second_gpu'), q.get('build')], ['avalon', 'iq3ks', '0', '', '']);

// Another first GPU frees GPU 0 for the second and asks the server again.
gpu.value = '1';
second.value = '0';
forkGPUChanged();
assert.strictEqual(second.options[1].hidden, false);
assert.strictEqual(second.options[2].hidden, true);
q = new URLSearchParams(ajax.pop().url.split('?')[1]);
assert.strictEqual(q.get('second_gpu'), '0', 'the second GPU goes with the needs check');

// A one-GPU fork hides the second GPU and leaves it out of the check.
fork.value = 'other';
forkFormChanged();
assert.strictEqual(secondLabel.hidden, true);
assert.strictEqual(second.disabled, true);
assert.strictEqual(decensorLabel.hidden, false, 'a fork with refusal removal shows the switch');
assert.strictEqual(decensor.disabled, false);
assert.strictEqual(hrxLabel.hidden, true, 'a fork without HRX hides the switch');
assert.strictEqual(hrx.disabled, true, 'and does not send it');
assert.strictEqual(build.options[1].hidden, true);
assert.strictEqual(build.options[2].hidden, false);
assert.strictEqual(set.value, 'b', 'the fork\'s downloaded set is chosen first');
assert.strictEqual(setMissing.hidden, true);
q = new URLSearchParams(ajax.pop().url.split('?')[1]);
assert.strictEqual(q.get('second_gpu'), '', 'a disabled second GPU is not sent');
assert.strictEqual(q.get('set'), 'b');

// Choosing another set of the same fork keeps it.
set.options.forEach(o => { o.selected = o.value === 'a'; });
set.value = 'a';
forkFormChanged();
assert.strictEqual(set.value, 'a', 'a chosen set of this fork is kept');
assert.strictEqual(setMissing.hidden, false);
ajax.pop();

// --- Card preset field ---
// The Edit form keeps the stored preset on its first fetch; later changes
// ask for the suggestion.
const presetField = el('div', { id: 'fork-preset-field', dataset: { keep: 'true', preset: '16dense', headless: 'true' } });
doc.getElementById('fork-form').appendChild(presetField);
ajax.length = 0;
forkFormChanged();
let pq = new URLSearchParams(ajax.pop().url.split('?')[1]);
assert.strictEqual(ajax.pop().url.split('?')[0], '/api/forks/needs', 'the needs check is asked too');
assert.deepStrictEqual([pq.get('fork'), pq.get('set'), pq.get('preset'), pq.get('headless')], ['other', 'a', '16dense', 'true'],
  'the stored preset goes with the first fetch');
forkGPUChanged();
pq = new URLSearchParams(ajax.pop().url.split('?')[1]);
assert.strictEqual(pq.has('preset'), false, 'a GPU change asks for the suggestion');
assert.strictEqual(pq.get('gpu'), '1');
ajax.length = 0;

// The no-display box shows only for a preset with that variant.
const presetSel = select('fork-form-preset', '16dense', [
  { value: '16dense', dataset: { headless: 'true' } }, { value: '12dense', dataset: { headless: 'false' } },
  { value: '', dataset: { headless: 'false' } },
]);
const headlessBox = el('input', { id: 'fork-form-headless', checked: true });
const headlessLabel = el('label', { id: 'fork-form-headless-label' }, [headlessBox]);
presetField.appendChild(presetSel);
presetField.appendChild(headlessLabel);
forkPresetChanged();
assert.strictEqual(headlessLabel.hidden, false);
assert.strictEqual(headlessBox.checked, true);
presetSel.options.forEach(o => { o.selected = o.value === '12dense'; });
forkPresetChanged();
assert.strictEqual(headlessLabel.hidden, true, 'a preset without the variant hides the box');
assert.strictEqual(headlessBox.checked, false, 'and clears it');

// --- Radiance tp limit ---
const tp = n => select('', String(n), [1, 2, 3, 4].map(v => ({ value: String(v) })));
const tpA = tp(4), tpB = tp(1);
tpA.className = tpB.className = 'radiance-tp';
const gpus = [true, true, false].map(c => el('input', { className: 'radiance-gpu', checked: c }));
doc.body.appendChild(el('form', { id: 'radiance-edit-form' }, gpus.concat([tpA, tpB])));
radianceLimitTP();
assert.deepStrictEqual(tpA.options.map(o => o.hidden), [false, false, true, true], 'tp above the two GPUs is hidden');
assert.strictEqual(tpA.value, '2', 'tp 4 drops to the two GPUs');
assert.strictEqual(tpB.value, '1', 'tp 1 stays');
gpus[2].checked = true;
radianceLimitTP();
assert.deepStrictEqual(tpA.options.map(o => o.hidden), [false, false, false, true]);

// --- Engine notes strips ---
// Each engine tab has its strip; each keeps its own last fingerprint.
const strip = el('div', { className: 'engine-notes', dataset: { sig: 'loading', level: 'warn' } });
const llamaStrip = el('div', { id: 'engine-notes-llama', className: 'engine-notes-strip' }, [strip]);
doc.body.appendChild(llamaStrip);
markNewEngineNotes(llamaStrip);
assert.strictEqual(strip.classList.contains('is-new'), false, 'the loading strip does not pulse');
strip.dataset.sig = 'a';
markNewEngineNotes(llamaStrip);
assert.strictEqual(strip.classList.contains('is-new'), true, 'new failures pulse');
strip.classList.remove('is-new');
markNewEngineNotes(llamaStrip);
assert.strictEqual(strip.classList.contains('is-new'), false, 'the same failures do not pulse again');
strip.dataset.sig = 'b';
strip.dataset.level = 'quiet';
markNewEngineNotes(llamaStrip);
assert.strictEqual(strip.classList.contains('is-new'), false, 'a quiet strip does not pulse');
strip.dataset.sig = 'c';
strip.dataset.level = 'warn';
markNewEngineNotes(llamaStrip);
assert.strictEqual(strip.classList.contains('is-new'), true, 'a change after a quiet strip pulses');

// A second strip with the same failures as the first still pulses once:
// it has its own last fingerprint.
const genInner = el('div', { className: 'engine-notes', dataset: { sig: 'c', level: 'warn' } });
const genStrip = el('div', { id: 'engine-notes-generation', className: 'engine-notes-strip' }, [genInner]);
doc.body.appendChild(genStrip);
markNewEngineNotes(genStrip);
assert.strictEqual(genInner.classList.contains('is-new'), true, 'the generation strip pulses on its first failures');
strip.classList.remove('is-new');
markNewEngineNotes(llamaStrip);
assert.strictEqual(strip.classList.contains('is-new'), false, 'the llama.cpp strip does not pulse for the other strip');
markNewEngineNotes(null); // no strip: nothing happens

// Times move to the browser's zone; the UTC text stays as the title.
const now = new Date();
const today = el('time', { textContent: 'today UTC' });
today.setAttribute('datetime', now.toISOString());
const older = el('time', { textContent: 'older UTC' });
older.setAttribute('datetime', new Date(now.getTime() - 3 * 86400e3).toISOString());
const bad = el('time', { textContent: 'not a date' });
bad.setAttribute('datetime', 'nonsense');
const notes = el('div', {}, [today, older, bad]);
localEngineNotesTimes(notes);
assert.strictEqual(today.title, 'today UTC');
assert.strictEqual(today.textContent, now.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }), 'today shows the time only');
assert.strictEqual(older.title, 'older UTC');
assert.notStrictEqual(older.textContent, 'older UTC', 'an older note shows its date');
assert.ok(older.textContent.length > today.textContent.length, 'an older note shows the date as well as the time');
assert.strictEqual(bad.textContent, 'not a date', 'an unreadable time stays as it is');
assert.ok(!bad.title, 'an unreadable time gets no title');

console.log('ALL PASS');
