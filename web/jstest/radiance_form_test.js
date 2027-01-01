// The Radiance dialog's tp choices: never more than the chosen GPUs, and
// never less than 1; where a downloaded starter file goes in the file
// selects; and Use these, which puts a card's settings in its row and asks
// the server to add those of the instance to the Instance YAML (server.html).
const assert = require('assert');
const fs = require('fs');
eval(fs.readFileSync(__dirname + '/radiance.js', 'utf8'));

assert.strictEqual(radianceTPMax(0), 1, 'no GPU chosen yet: tp 1 still offered');
assert.strictEqual(radianceTPMax(1), 1, 'one GPU');
assert.strictEqual(radianceTPMax(3), 3, 'three GPUs');

assert.strictEqual(radianceTPValue('2', 4), '2', 'a tp within the GPUs is kept');
assert.strictEqual(radianceTPValue('4', 2), '2', 'a tp above the GPUs drops to their number');
assert.strictEqual(radianceTPValue('', 2), '1', 'no tp: 1');
assert.strictEqual(radianceTPValue('0', 2), '1', 'tp 0: 1');

assert.strictEqual(radianceOptionAt(['a.rad', 'other'], 'b.rad'), 1, 'a new file goes before Other');
assert.strictEqual(radianceOptionAt(['a.rad', 'other'], 'a.rad'), -1, 'a file already offered is not added again');
assert.strictEqual(radianceOptionAt(['other'], 'b.rad'), 0, 'no files yet: first');
assert.strictEqual(radianceOptionAt([], 'b.rad'), 0, 'no options at all');

// Use max-num-seqs edits the Extra YAML and keeps the rest of it.
assert.strictEqual(radianceYAMLWithSeqs('', '32'), 'max-num-seqs: 32', 'no YAML yet');
assert.strictEqual(radianceYAMLWithSeqs('kv-cache-dtype: i8\n', '32'), 'kv-cache-dtype: i8\nmax-num-seqs: 32', 'a new last line');
assert.strictEqual(radianceYAMLWithSeqs('max-num-seqs: 256\nkv-cache-dtype: i8', '32'), 'max-num-seqs: 32\nkv-cache-dtype: i8', 'the line that sets it is replaced');
assert.strictEqual(radianceYAMLWithSeqs('# max-num-seqs: 8\nmap:\n    max: 1', '16'), '# max-num-seqs: 8\nmap:\n    max: 1\nmax-num-seqs: 16', 'a comment is not a setting');

// A plugin set that was downloaded is added to the Plugins select once, and
// picked, and the form hears of the change.
global.document = {createElement: function() { return {}; }};
global.Event = function(type, init) { this.type = type; this.bubbles = init.bubbles; };
const sel = {
    options: [{value: ''}, {value: 'mine', textContent: 'mine (missing)'}], value: '', events: [],
    appendChild: function(o) { this.options.push(o); },
    dispatchEvent: function(e) { this.events.push(e.type + (e.bubbles ? ' bubbles' : '')); },
};
radianceChoosePlugins(sel, 'radiance-ktq-2.14.0-r0.7.19', 'radiance-ktq r0.7.19');
radianceChoosePlugins(sel, 'radiance-ktq-2.14.0-r0.7.19', 'radiance-ktq r0.7.19');
assert.deepStrictEqual(sel.options.map(function(o) { return o.value; }), ['', 'mine', 'radiance-ktq-2.14.0-r0.7.19'], 'a new set is added once');
assert.strictEqual(sel.options[2].textContent, 'radiance-ktq r0.7.19', 'with its label');
assert.strictEqual(sel.value, 'radiance-ktq-2.14.0-r0.7.19', 'and picked');
assert.deepStrictEqual(sel.events, ['change bubbles', 'change bubbles'], 'the form hears of it');
radianceChoosePlugins(sel, 'mine', 'mine');
assert.strictEqual(sel.options.length, 3, 'a set that was missing is not added again');
assert.strictEqual(sel.options[1].textContent, 'mine', 'and is not missing any more');

// Use these.
const { El, makeDocument } = require('./dom.js');
makeDocument();
global.window = global;
eval(fs.readFileSync(__dirname + '/errors.js', 'utf8'));
const settle = async () => { for (let i = 0; i < 10; i++) await new Promise(setImmediate); };

// The dialog: the Instance YAML, the Environment, and rows with a card.
const form = new El('form');
const text = (name, value, parent) => {
    const el = new El('textarea'), box = new El('details');
    el.setAttribute('name', name);
    el.value = value;
    box.open = false;
    box.appendChild(el);
    (parent || form).appendChild(box);
    return el;
};
const instance = text('extra_yaml', 'scheduler: {load-timeout: 3600s}');
text('env', 'A=1');
let changes = [];
form.addEventListener('change', ev => changes.push(ev.target.getAttribute('name')));
function addRow(data) {
    const row = new El('article'); row.className = 'radiance-entry';
    const field = (tag, name) => { const el = new El(tag); el.setAttribute('name', name); row.appendChild(el); return el; };
    const name = field('input', 'model_name'), tp = field('select', 'model_tp'), ctx = field('input', 'model_context_k');
    tp.options = [{value: '1'}, {value: '2'}];
    const yaml = text('model_yaml', 'old: 1', row);
    const card = new El('div'); card.className = 'radiance-card';
    const btn = new El('button'); btn.disabled = false; btn.dataset = data;
    const out = new El('p'); out.className = 'radiance-card-result';
    card.append(btn, out); row.appendChild(card); form.appendChild(row);
    return {name, tp, ctx, yaml, btn, out};
}
// Each request waits in calls until the test answers it.
let calls = [];
global.fetch = (url, opt) => new Promise((ok, fail) => calls.push({url, method: opt.method, body: opt.body, fail,
    answer: (status, body) => ok({ok: status < 300, status, text: async () => JSON.stringify(body), headers: {get: () => 'application/json'}})}));
const sent = c => [c.body.get('extra_yaml'), c.body.get('env'), c.body.get('card_yaml')];

(async () => {
    const r = addRow({name: 'm', tp: '4', context: '128', yaml: 'kv-cache-dtype: i8\n', instanceYaml: 'CARD'});
    radianceUseCard(r.btn);
    assert.deepStrictEqual([r.name.value, r.tp.value, r.ctx.value, r.yaml.value], ['m', '2', '128', 'kv-cache-dtype: i8\n'], 'the row has the settings at once');
    assert.deepStrictEqual(calls.map(c => [c.method, c.url]), [['POST', '/api/radiance/instances/merge-settings']]);
    assert.deepStrictEqual(sent(calls[0]), ['scheduler: {load-timeout: 3600s}', 'A=1', 'CARD']);

    // A second click while the request runs does nothing.
    assert.strictEqual(r.btn.disabled, true);
    r.ctx.value = '64';
    radianceUseCard(r.btn);
    assert.strictEqual(calls.length, 1);
    assert.strictEqual(r.ctx.value, '64', 'the row is not set again');

    changes = [];
    calls[0].answer(200, {yaml: 'NEW', added: ['server.kernels', 'memory.gpu-headroom-mib'], kept: [{key: 'scheduler.load-timeout', yours: '3600s', card: '1800s'}]});
    await settle();
    assert.strictEqual(instance.value, 'NEW');
    assert.strictEqual(instance.parent.open, true, 'the Instance YAML opens');
    assert.deepStrictEqual(changes, ['extra_yaml'], 'the notes of the dialog are worked out again');
    assert.strictEqual(r.out.textContent, 'Added to the Instance YAML: server.kernels, memory.gpu-headroom-mib. Your scheduler.load-timeout stays 3600s. The card has 1800s.');
    assert.strictEqual(r.btn.disabled, false);

    // Nothing to add: the text and its box stay as they are.
    instance.parent.open = false;
    changes = [];
    radianceUseCard(r.btn);
    calls[1].answer(200, {yaml: 'NEW', added: [], kept: []});
    await settle();
    assert.strictEqual(r.out.textContent, 'The Instance YAML has the instance settings of the card already.');
    assert.strictEqual(instance.parent.open, false);
    assert.ok(!changes.includes('extra_yaml'));

    // An error shows under the button, and the button works again.
    for (const [fail, want] of [
        [c => c.answer(400, {error: 'the Instance YAML cannot be read: line 1'}), 'the Instance YAML cannot be read: line 1'],
        [c => c.fail(new TypeError('Failed to fetch')), 'Failed to fetch'],
    ]) {
        radianceUseCard(r.btn);
        fail(calls[calls.length - 1]);
        await settle();
        assert.strictEqual(r.out.textContent, 'The instance settings were not added: ' + want);
        assert.strictEqual(instance.value, 'NEW');
        assert.strictEqual(r.btn.disabled, false);
    }

    // Two rows at once: the second answer must not drop what the first added.
    calls = [];
    const other = addRow({tp: '1', instanceYaml: 'OTHER'});
    radianceUseCard(r.btn);
    radianceUseCard(other.btn);
    calls[0].answer(200, {yaml: 'NEW+CARD', added: ['a'], kept: []});
    await settle();
    calls[1].answer(200, {yaml: 'NEW+OTHER', added: ['b'], kept: []});
    await settle();
    assert.strictEqual(instance.value, 'NEW+CARD', 'an answer to the old text is not used');
    assert.deepStrictEqual(sent(calls[2]), ['NEW+CARD', 'A=1', 'OTHER'], 'the new text is asked for instead');
    assert.strictEqual(other.btn.disabled, true);
    calls[2].answer(200, {yaml: 'NEW+CARD+OTHER', added: ['b'], kept: []});
    await settle();
    assert.strictEqual(instance.value, 'NEW+CARD+OTHER');
    assert.strictEqual(other.btn.disabled, false);

    // A card without instance settings asks for nothing.
    calls = [];
    radianceUseCard(addRow({tp: '1', instanceYaml: ''}).btn);
    assert.strictEqual(calls.length, 0);

    console.log('ALL PASS');
})().catch(e => { console.error(e); process.exit(1); });
