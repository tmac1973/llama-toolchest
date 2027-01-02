// The Radiance dialog's tp choices: never more than the chosen GPUs, and
// never less than 1; and Use these, which puts a card's settings in its row
// and asks the server to add those of the instance to the Instance YAML; and
// Use this image, which puts the image of a card in the dialog
// (server.html).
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

// Use max-num-seqs edits the Extra YAML and keeps the rest of it.
assert.strictEqual(radianceYAMLWithSeqs('', '32'), 'max-num-seqs: 32', 'no YAML yet');
assert.strictEqual(radianceYAMLWithSeqs('kv-cache-dtype: i8\n', '32'), 'kv-cache-dtype: i8\nmax-num-seqs: 32', 'a new last line');
assert.strictEqual(radianceYAMLWithSeqs('max-num-seqs: 256\nkv-cache-dtype: i8', '32'), 'max-num-seqs: 32\nkv-cache-dtype: i8', 'the line that sets it is replaced');
assert.strictEqual(radianceYAMLWithSeqs('# max-num-seqs: 8\nmap:\n    max: 1', '16'), '# max-num-seqs: 8\nmap:\n    max: 1\nmax-num-seqs: 16', 'a comment is not a setting');

// Two names of one image: the tag, the digest and the registry that the
// container engine adds do not count.
for (const [a, b, want] of [
    ['x/radiance:1', 'x/radiance:2', true],
    ['x/radiance:1', 'docker.io/x/radiance', true],
    ['index.docker.io/x/radiance:1', ' x/radiance@sha256:ab ', true],
    ['radiance:dev', 'localhost/radiance:dev', true],
    ['registry.lan:5000/radiance', 'registry.lan:5000/radiance:2', true],
    ['registry.lan:5000/radiance', 'registry.lan:5001/radiance', false],
    ['x/radiance:1', 'x/radiance-lab:1', false],
    ['x/radiance:1', 'ghcr.io/x/radiance:1', false],
    ['x/radiance:1', 'stilldeadcode/radiance:1', false],
    [undefined, '', false],
]) assert.strictEqual(radianceSameImage(a, b), want, a + ' and ' + b);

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

const { El, makeDocument } = require('./dom.js');
makeDocument();
global.window = global;

// The hint next to a closed part: what is set in it, at most four.
assert.deepStrictEqual(radianceYAMLKeys('a-b: 1\n# c: 2\n  d: 3\n- e: 4\nf :\n  g: 5\n"h": 6\n'), ['a-b', 'f'], 'the top-level keys');
assert.deepStrictEqual(radianceYAMLKeys(''), []);
{
    const edit = new El('form'); edit.id = 'radiance-edit-form';
    document.body.appendChild(edit);
    const part = (hint) => {
        const el = new El('details'), small = new El('small');
        el.dataset.hint = hint; el.setAttribute('data-hint', hint); el.open = false;
        el.appendChild(small); edit.appendChild(el);
        return el;
    };
    const field = (parent, tag, hint, value, type) => {
        const el = new El(tag); el.dataset.hint = hint; el.setAttribute('data-hint', hint);
        el.value = value; el.type = type || ''; parent.appendChild(el);
        return el;
    };
    const advanced = part('fields'), yaml = part('keys');
    advanced.id = 'radiance-advanced';
    const plugins = field(advanced, 'select', 'Plugins', ''), uring = field(advanced, 'input', 'io_uring', 'on', 'checkbox');
    field(advanced, 'textarea', 'Environment', 'A=1\n');
    const text = new El('textarea'); text.value = 'a: 1\nb: 2\nc: 3\nd: 4'; yaml.appendChild(text);
    const hints = () => { radianceHints(); return [advanced, yaml].map(d => d.querySelector('small').textContent); };
    assert.deepStrictEqual(hints(), ['Environment', 'a, b, c, d'], 'a box that is off and an empty field are not set');
    uring.checked = true; plugins.value = 'mine'; text.value += '\ne: 5\nf: 6';
    assert.deepStrictEqual(hints(), ['Plugins, io_uring, Environment', 'a, b, c, d and 2 more']);
    text.value = '';
    assert.deepStrictEqual(hints()[1], '');

    // The link of a plugin note opens the part with the Plugins field.
    plugins.setAttribute('name', 'plugins');
    let focused = false;
    plugins.focus = () => { focused = true; };
    assert.strictEqual(radianceShowPlugins(), false, 'the link goes nowhere');
    assert.deepStrictEqual([advanced.open, focused], [true, true]);

    // The config that the user picked in a row's list: it stays when the
    // GPUs change, and goes when the model file does.
    const rows = ['', 'tp2.yaml'].map((value) => {
        const row = new El('article'), card = new El('div'), file = new El('select');
        row.className = 'radiance-entry'; card.className = 'radiance-card';
        row.append(file, card); edit.appendChild(row);
        const pick = new El('select'); pick.setAttribute('name', 'model_config'); pick.value = value;
        card.appendChild(pick);
        return {card, file, pick};
    });
    const bare = new El('article'), bareCard = new El('div'), bareFile = new El('select');
    bare.className = 'radiance-entry'; bareCard.className = 'radiance-card';
    bare.append(bareFile, bareCard); edit.appendChild(bare);
    let read = [];
    global.htmx = {trigger: (el, name) => read.push([el, name])};
    radianceGPUsChanged();
    assert.deepStrictEqual(read, rows.map(r => [r.card, 'radianceFile']), 'only the rows with a list are read again');
    assert.strictEqual(rows[1].pick.value, 'tp2.yaml');
    read = [];
    radianceReadCard(rows[1].file);
    assert.strictEqual(rows[1].pick.value, '', 'another file starts with its best fit');
    radianceReadCard(bareFile);
    assert.deepStrictEqual(read, [[rows[1].card, 'radianceFile'], [bareCard, 'radianceFile']]);
    edit.remove();
}

// Use these.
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
    const btn = new El('button'); btn.className = 'radiance-use-card'; btn.disabled = false; btn.dataset = data;
    const out = new El('p'); out.className = 'radiance-card-result';
    const image = new El('button'); image.dataset = {image: data.image};
    card.append(btn, image, out); row.appendChild(card); form.appendChild(row);
    return {name, tp, ctx, yaml, btn, image, out};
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

    // The card of a fork. With a stock image Use these takes what stock
    // Radiance knows, with the card's image also what only the fork knows.
    const tag = new El('select'), image = new El('input');
    tag.id = 'radiance-image-tag'; image.id = 'radiance-image-other';
    tag.setAttribute('name', 'image_tag'); image.setAttribute('name', 'image_other');
    form.append(tag, image);
    document.body.appendChild(form);
    const pick = (t, other) => { tag.value = t; image.value = other; image.hidden = t !== 'other'; };
    const fork = {tp: '1', yaml: 'stock', instanceYaml: 'I-STOCK', image: 'ghcr.io/x/radiance-lab:1',
        forkYaml: 'stock+fork', forkInstanceYaml: 'I-FORK', forkKeys: 'a, scheduler.b'};
    for (const [t, other, yaml, inst] of [
        ['2.14.0', '', 'stock', 'I-STOCK'],
        ['2.14.0', 'ghcr.io/x/radiance-lab:1', 'stock', 'I-STOCK'], // the hidden field does not count
        ['other', 'ghcr.io/y/radiance:1', 'stock', 'I-STOCK'],
        ['other', 'ghcr.io/x/radiance-lab:1', 'stock+fork', 'I-FORK'],
        ['other', 'ghcr.io/x/radiance-lab:2', 'stock+fork', 'I-FORK'],
    ]) {
        pick(t, other);
        calls = [];
        const f = addRow(Object.assign({}, fork));
        radianceUseCard(f.btn);
        assert.strictEqual(f.yaml.value, yaml, t + ' ' + other);
        assert.deepStrictEqual(calls.map(c => c.body.get('card_yaml')), [inst], t + ' ' + other);
        // The image changes while the request runs, and so does the text:
        // the second request asks for the same settings.
        pick('2.14.0', '');
        instance.value += ' # more';
        calls[0].answer(200, {yaml: 'NEW', added: ['c'], kept: []});
        await settle();
        assert.strictEqual(calls[1].body.get('card_yaml'), inst);
        calls[1].answer(200, {yaml: 'NEW', added: [], kept: []});
        await settle();
    }

    // Use this image, from a stock image and from another one.
    const chosen = 'The image is in the Image field. Save the instance to use it.';
    for (const [t, other] of [['2.14.0', ''], ['other', 'ghcr.io/y/radiance:1']]) {
        pick(t, other);
        const f = addRow(Object.assign({}, fork));
        changes = [];
        radianceUseImage(f.image);
        assert.deepStrictEqual([tag.value, image.value, image.hidden], ['other', 'ghcr.io/x/radiance-lab:1', false]);
        assert.deepStrictEqual(changes, ['image_tag', 'image_other'], 'the plugin builds follow');
        assert.strictEqual(f.out.textContent, chosen, 'Use these was not pressed yet');
    }

    // After Use these with another image: the fork's settings are missing.
    const again = ' Press Use these again to take the settings that only this image knows: a, scheduler.b.';
    pick('2.14.0', '');
    const late = addRow(Object.assign({}, fork, {instanceYaml: '', forkInstanceYaml: ''}));
    radianceUseCard(late.btn);
    radianceUseImage(late.image);
    assert.strictEqual(late.out.textContent, chosen + again);
    radianceUseCard(late.btn);
    assert.strictEqual(late.yaml.value, 'stock+fork');
    assert.strictEqual(late.out.textContent, '', 'the note is done');
    radianceUseImage(late.image);
    assert.strictEqual(late.out.textContent, chosen, 'the row has them already');

    // A card without settings of its own, and one with an image alone.
    pick('2.14.0', '');
    const plain = addRow(Object.assign({}, fork, {instanceYaml: '', forkInstanceYaml: '', forkKeys: ''}));
    radianceUseCard(plain.btn);
    radianceUseImage(plain.image);
    assert.strictEqual(plain.out.textContent, chosen);
    const alone = addRow(Object.assign({}, fork));
    alone.btn.remove();
    radianceUseImage(alone.image);
    assert.strictEqual(alone.out.textContent, chosen);

    console.log('ALL PASS');
})().catch(e => { console.error(e); process.exit(1); });
