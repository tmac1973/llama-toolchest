// The Measure dialog of a 3D instance (openGenMeasureTrellis in
// server.html): it opens at the row's resolution, sends the chosen one, and
// from Start it also asks for a start. Run by
// internal/api/js_trellis_measure_test.go.
const assert = require('assert');
const fs = require('fs');
const { El, makeDocument } = require('./dom.js');

const doc = makeDocument();
const el = (tag, id, parent) => { const e = new El(tag); e.id = id; parent.appendChild(e); return e; };
const dlg = el('dialog', 'gen-measure-trellis-dialog', doc.body);
let open = false;
dlg.showModal = () => { open = true; };
dlg.close = () => { open = false; };
for (const id of ['name', 'gpu', 'note', 'ok']) el('span', 'gen-measure-trellis-' + id, dlg);
// The dialog's own choices, read from the page.
const values = JSON.parse(fs.readFileSync(__dirname + '/resolutions.json', 'utf8'));
const radios = values.map((v) => {
    const r = new El('input');
    r.setAttribute('name', 'gen-measure-trellis-resolution');
    r.value = v;
    dlg.appendChild(r);
    return r;
});
const sent = [];
global.htmx = { ajax(method, url, o) { sent.push({ method, url, target: o.target, values: o.values }); } };
eval(fs.readFileSync(__dirname + '/trellis.js', 'utf8'));

const byID = (id) => document.getElementById('gen-measure-trellis-' + id);
const button = (data) => { const b = new El('button'); Object.assign(b.dataset, data); return b; };
const checked = () => radios.filter((r) => r.checked).map((r) => r.value);

// Measure in the menu.
openGenMeasureTrellis(button({ id: 'my 3d', name: 'My 3D', gpu: '1', resolution: '1024' }));
assert.ok(open, 'the dialog is open');
assert.strictEqual(byID('name').textContent, 'My 3D');
assert.strictEqual(byID('gpu').textContent, '1');
assert.deepStrictEqual(checked(), ['1024']);
assert.strictEqual(byID('ok').textContent, 'Measure');
assert.ok(!byID('note').textContent.includes('starts by itself'));
radios.forEach((r) => { r.checked = r.value === '512'; });
byID('ok').onclick();
assert.ok(!open, 'the dialog closes');
assert.deepStrictEqual(sent.pop(), { method: 'POST', url: '/api/gen/instances/my%203d/measure', target: '#gen-instances', values: { resolution: '512' } });

// Start on an instance with no reservation; the last choice is not kept.
openGenMeasureTrellis(button({ id: 'g', name: 'G', gpu: '0', resolution: '1536', start: '1' }));
assert.deepStrictEqual(checked(), ['1536']);
assert.strictEqual(byID('ok').textContent, 'Measure, then start');
assert.ok(byID('note').textContent.includes('starts by itself'));
byID('ok').onclick();
assert.deepStrictEqual(sent.pop().values, { resolution: '1536', start: '1' });
console.log('ALL PASS');
