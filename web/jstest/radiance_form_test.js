// The Radiance dialog's tp choices: never more than the chosen GPUs, and
// never less than 1; and where a downloaded starter file goes in the file
// selects (server.html).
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

console.log('ALL PASS');
