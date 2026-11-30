// The Radiance dialog's tp choices: never more than the chosen GPUs, and
// never less than 1 (server.html).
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

console.log('ALL PASS');
