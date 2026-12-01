// The Settings page's scripts (settings.html): the runtime environment
// table's backend filter, the backup link, the restore preview that
// reads a backup file before upload, and the eviction card's restart.
// Run by internal/api/js_settings_test.go.
const assert = require('assert');
const fs = require('fs');
const { El, makeDocument } = require('./dom.js');

const doc = makeDocument();
const triggered = [];
global.htmx = { trigger(elt, name) { triggered.push(name); } };
eval(fs.readFileSync(__dirname + '/settings.js', 'utf8'));

function el(tag, props, children) {
  const e = new El(tag);
  Object.entries(props || {}).forEach(([k, v]) => {
    if (k === 'attrs') Object.entries(v).forEach(([a, av]) => e.setAttribute(a, av)); else e[k] = v;
  });
  (children || []).forEach(c => e.appendChild(c));
  return e;
}

// --- Environment filter: a row shows when it is for every backend, for
// the chosen one, or set already.
const row = (backends, set) => el('tr', { attrs: Object.assign({ 'data-backends': backends }, set ? { 'data-set': '1' } : {}) });
const all = row(''), rocm = row('rocm cuda'), cudaOnly = row('cuda'), cudaSet = row('cuda', true);
doc.body.appendChild(el('table', { id: 'runtime-env-table' }, [el('tbody', {}, [all, rocm, cudaOnly, cudaSet])]));
filterEnvRows({ value: 'rocm' });
assert.deepStrictEqual([all, rocm, cudaOnly, cudaSet].map(r => r.style.display), ['', '', 'none', ''],
  'ROCm: CUDA-only rows hide unless they are set');
filterEnvRows({ value: 'cuda' });
assert.deepStrictEqual([all, rocm, cudaOnly, cudaSet].map(r => r.style.display), ['', '', '', '']);

// --- Backup link: the secrets box switches the download URL.
const secrets = el('input', { id: 'backup-secrets' });
const exportLink = el('a', { id: 'backup-export', href: '/api/backup' });
doc.body.appendChild(el('div', {}, [secrets, exportLink]));
eval(fs.readFileSync(__dirname + '/backup.js', 'utf8'));
secrets.checked = true;
secrets.dispatch('change');
assert.strictEqual(exportLink.href, '/api/backup?secrets=1');
secrets.checked = false;
secrets.dispatch('change');
assert.strictEqual(exportLink.href, '/api/backup');

// --- Restore preview ---
// FileReader reads the chosen file at once; a file is {text}.
global.FileReader = class { readAsText(f) { this.result = f.text; this.onload(); } };
const fileInput = el('input', { id: 'restore-file', files: [] });
const submit = el('button', { id: 'restore-submit', disabled: true });
const msg = el('p', { id: 'restore-preview-msg' });
const names = ['settings', 'env', 'flags', 'models'];
const boxes = names.map(() => el('input', { checked: true, attrs: { type: 'checkbox' } }));
const labels = names.map(n => el('span', { id: 'sec-label-' + n }));
doc.body.appendChild(el('form', {}, [fileInput,
  el('div', { id: 'restore-sections' }, names.map((n, i) => el('label', {}, [boxes[i], labels[i]]))),
  msg, submit]));
eval(fs.readFileSync(__dirname + '/restore.js', 'utf8'));
assert.strictEqual(submit.disabled, true, 'no file: nothing to restore');

const choose = text => { fileInput.files = text === null ? [] : [{ text }]; fileInput.dispatch('change'); };
choose(JSON.stringify({
  version: 1,
  settings: { hf_token: 'hf_x' },
  runtime_env: { curated: { A: '1', B: '2' }, extra: 'C=3\n# comment\n\n  D=4  ' },
  flag_presets: [],
  model_configs: [{}, {}, {}],
  profiles: [{}],
}));
assert.deepStrictEqual(labels.map(l => l.textContent), [
  'Settings ⚠ contains secrets', 'Runtime env (4)', 'Flag presets (0)', 'Model configs (3) and saved profiles (1)',
], 'labels count what the file holds; comments and blank lines are not variables');
assert.deepStrictEqual(boxes.map(b => [b.checked, !!b.disabled]), [[true, false], [true, false], [false, true], [true, false]],
  'a section the file does not have is unticked and cannot be ticked');
assert.ok(msg.innerHTML.includes('contains secrets'), 'the preview warns about secrets');
assert.strictEqual(submit.disabled, false, 'a valid file with a ticked section can be restored');

// Unticking every section that can be restored disables the button.
[0, 1, 3].forEach(i => { boxes[i].checked = false; boxes[i].dispatch('change'); });
assert.strictEqual(submit.disabled, true);
boxes[3].checked = true;
boxes[3].dispatch('change');
assert.strictEqual(submit.disabled, false);

// A new file starts from its own sections, all ticked: flag presets,
// missing from the last file, and the settings, unticked for it, are
// ticked again.
choose(JSON.stringify({ version: 1, settings: {}, flag_presets: [{}], model_configs: [{}] }));
assert.strictEqual(labels[0].textContent, 'Settings');
assert.ok(msg.innerHTML.includes('File looks valid'), 'a file without secrets says it looks valid');
assert.deepStrictEqual(boxes.map(b => [b.checked, !!b.disabled]), [[true, false], [false, true], [true, false], [true, false]]);

// Another version, broken JSON or no file: nothing can be restored.
for (const bad of [JSON.stringify({ version: 2, settings: {} }), '{not json']) {
  choose(bad);
  assert.ok(msg.innerHTML.includes('not a backup file'), 'refused: ' + bad);
  assert.strictEqual(submit.disabled, true);
}
choose(JSON.stringify({ version: 1, settings: {} }));
assert.strictEqual(submit.disabled, false);
choose(null);
assert.strictEqual(submit.disabled, true, 'clearing the file disables the button');

// --- Eviction card restart ---
const status = el('div', { id: 'eviction-status' }, [el('p', { textContent: 'old' })]);
doc.body.appendChild(status);
onEvictionRestart({ detail: { successful: false, xhr: { responseText: 'a benchmark job is running\n' } } });
assert.strictEqual(status.children.length, 1);
assert.strictEqual(status.children[0].children[0].textContent, 'Restart failed: a benchmark job is running');
assert.deepStrictEqual(triggered, [], 'a refused restart does not refresh the settings');
onEvictionRestart({ detail: { successful: false } });
assert.strictEqual(status.children[0].children[0].textContent, 'Restart failed: Restart failed', 'no answer text');
onEvictionRestart({ detail: { successful: true } });
assert.strictEqual(status.children.length, 0, 'a restart that worked clears the card\'s message');
assert.deepStrictEqual(triggered, ['settingsSaved']);

console.log('ALL PASS');
