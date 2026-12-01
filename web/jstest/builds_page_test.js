// The Builds page's script (builds.html): the release-notes link follows
// the project and ref, a patch set says which release is tested, a
// project change limits the profiles, and a build start shows a Starting
// panel until its answer. Run by internal/api/js_builds_test.go.
const assert = require('assert');
const fs = require('fs');
const { El, makeDocument } = require('./dom.js');

const doc = makeDocument();
const calls = [];
global.htmx = {
  trigger(elt, name) { calls.push(['trigger', elt.id, name]); },
  ajax(method, url, opts) { calls.push(['ajax', url, opts.target]); return Promise.resolve(); },
  process(elt) { calls.push(['process', elt.className]); },
};

function el(tag, props, children) {
  const e = new El(tag);
  Object.entries(props || {}).forEach(([k, v]) => {
    if (k === 'attrs') Object.entries(v).forEach(([a, av]) => e.setAttribute(a, av)); else e[k] = v;
  });
  (children || []).forEach(c => e.appendChild(c));
  return e;
}
function select(id, value, values) {
  const s = el('select', { id, value }, values.map(v => el('option', { value: v })));
  s.options = s.children;
  s.selectedIndex = Math.max(0, values.indexOf(value));
  return s;
}

const refSelect = select('git-ref-select', 'latest', ['latest', 'b9000']);
const refLink = el('a', { id: 'ref-link' });
const refLabel = el('span', { id: 'git-ref-label' });
const patchNote = el('p', { id: 'patch-note' });
const untested = el('p', { id: 'patch-untested' });
const profile = select('build-profile', 'cuda', ['rocm', 'cuda', 'cpu']);
const projects = el('fieldset', { id: 'build-project' });
const output = el('div', { id: 'build-output' }, [el('article', { className: 'older' })]);
const form = el('form', { attrs: { 'hx-post': '/api/builds' } }, [projects, refSelect, refLabel, patchNote, untested, profile]);
doc.body.append(form, refLink, output);

eval(fs.readFileSync(__dirname + '/builds.js', 'utf8'));

// --- Release-notes link: llama.cpp when no project picker is shown.
updateRefLink();
assert.strictEqual(refLink.href, 'https://github.com/ggml-org/llama.cpp/releases/latest');
refSelect.value = 'b9000';
updateRefLink();
assert.strictEqual(refLink.href, 'https://github.com/ggml-org/llama.cpp/releases/tag/b9000');

// A project's own links, with the ref escaped.
const sd = el('input', { checked: true, value: 'sd.cpp', attrs: {
  name: 'project', 'data-backends': 'rocm,cpu',
  'data-latest': 'https://sd/latest', 'data-notes': 'https://sd/tag/{ref}' } });
projects.appendChild(sd);
refSelect.value = 'master-1/x';
updateRefLink();
assert.strictEqual(refLink.href, 'https://sd/tag/master-1%2Fx');

// --- Patch set note: none for a plain project.
updatePatchNote();
assert.strictEqual(refLabel.textContent, 'Git Ref');
assert.strictEqual(patchNote.hidden, true);
assert.strictEqual(untested.hidden, true);
// A patch set: its tested release gets the plain note, any other the
// other-release note and the warning.
sd.checked = false;
const patch = el('input', { checked: true, value: 'rdna', attrs: {
  name: 'project', 'data-patch-note': 'Tested on r360.', 'data-patch-pinned': 'r360',
  'data-patch-other-note': 'r360 is the tested release.' } });
projects.appendChild(patch);
refSelect.value = 'r360';
updatePatchNote();
assert.strictEqual(refLabel.textContent, 'Release');
assert.deepStrictEqual([patchNote.textContent, patchNote.hidden, untested.hidden], ['Tested on r360.', false, true]);
refSelect.value = 'r361';
updatePatchNote();
assert.deepStrictEqual([patchNote.textContent, patchNote.hidden, untested.hidden], ['r360 is the tested release.', false, false]);

// --- A project change keeps the profiles it builds with.
patch.checked = false;
sd.checked = true;
refSelect.value = 'latest';
calls.length = 0;
buildProjectChanged(sd);
assert.deepStrictEqual(profile.options.map(o => !!o.disabled), [false, true, false], 'sd.cpp builds with ROCm and CPU only');
assert.strictEqual(profile.value, 'rocm', 'a profile the project cannot use moves to the first one it can');
assert.deepStrictEqual(calls.slice(0, 2), [
  ['trigger', 'build-profile', 'change'],
  ['ajax', '/api/builds/refs?project=sd.cpp', '#git-ref-select'],
]);
assert.strictEqual(refLink.href, 'https://sd/latest');
// A project with no backend list allows every profile.
const llama = el('input', { value: 'llama.cpp', attrs: { name: 'project' } });
profile.selectedIndex = 0;
buildProjectChanged(llama);
assert.deepStrictEqual(profile.options.map(o => !!o.disabled), [false, false, false]);

// --- Build start: a Starting panel with a fresh token, in front of the
// older log panels.
const params = {};
doc.fire('htmx:configRequest', { detail: { elt: form, parameters: params } });
assert.match(params.start_token, /^[0-9a-f]{32}$/, 'the start carries a 32-hex token');
const panel = output.children[0];
assert.strictEqual(panel.className, 'log-panel');
assert.strictEqual(output.children[1].className, 'older', 'the Starting panel goes first');
assert.strictEqual(panel.children[0].textContent, 'Starting a sd.cpp build: fetching the source…');
assert.strictEqual(panel.children[1].getAttribute('sse-connect'), '/api/builds/start/' + params.start_token + '/logs');
assert.deepStrictEqual(calls[calls.length - 1], ['process', 'log-panel']);
// A failed start takes the panel away.
doc.fire('htmx:afterRequest', { detail: { elt: form, successful: false } });
assert.strictEqual(output.children[0].className, 'older');
assert.strictEqual(form._startingPanel, null);

// A second start gets another token. One that works leaves the swap to
// htmx and forgets the panel.
const again = {};
doc.fire('htmx:configRequest', { detail: { elt: form, parameters: again } });
assert.notStrictEqual(again.start_token, params.start_token);
doc.fire('htmx:afterRequest', { detail: { elt: form, successful: true } });
assert.strictEqual(output.children[0].className, 'log-panel');
assert.strictEqual(form._startingPanel, null);

// Other forms and requests are left alone.
const other = el('form', { attrs: { 'hx-post': '/api/settings' } });
const otherParams = {};
doc.fire('htmx:configRequest', { detail: { elt: other, parameters: otherParams } });
assert.deepStrictEqual(otherParams, {});
doc.fire('htmx:afterRequest', { detail: { elt: other, successful: false } });

console.log('ALL PASS');
