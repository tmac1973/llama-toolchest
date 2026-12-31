// Drives quickBenchModelChanged (web/static/benchmarks.js) against plain stubs of
// the Quick Benchmark form's two selects. Run by
// internal/api/js_params_test.go.
const assert = require('assert');
const path = require('path');
global.Event = function(type){ this.type = type; };
const { quickBenchModelChanged } = require(path.join(__dirname, 'benchmarks.js'));

function opt(value, attrs){
  return { value: value, disabled: false, getAttribute: function(n){ return (attrs||{})[n] || null; } };
}
function select(options){
  const s = { options: options, selectedIndex: 0, changes: 0,
    dispatchEvent: function(){ s.changes++; } };
  Object.defineProperty(s, 'value', {
    get: function(){ return s.options[s.selectedIndex].value; },
    set: function(v){ s.selectedIndex = s.options.findIndex(function(o){ return o.value === v; }); },
  });
  return s;
}
const model = select([opt('m1', {'data-engine':'router'}), opt('fork:f1', {'data-engine':'fork'}), opt('basalt:main/qwen4', {'data-engine':'basalt'}), opt('strata:main/qwen4', {'data-engine':'strata'})]);
const preset = select([opt('internal-echo', {'data-style':'echo'}), opt('internal-quick'), opt('internal-code', {'data-style':'code'})]);
const form = { querySelector: function(q){ return q.indexOf('model_id') !== -1 ? model : preset; } };

quickBenchModelChanged(form);
assert.ok(preset.options.every(function(o){ return !o.disabled; }), 'a llama.cpp model takes every preset');
assert.strictEqual(preset.value, 'internal-echo', 'the pick stays');

model.selectedIndex = 1;
quickBenchModelChanged(form);
assert.strictEqual(preset.options[0].disabled, true, 'echo is off for a fork model');
assert.strictEqual(preset.options[2].disabled, true, 'code is off for a fork model');
assert.strictEqual(preset.options[1].disabled, false, 'a speed preset stays');
assert.strictEqual(preset.value, 'internal-quick', 'a turned-off pick moves to the first one left');
assert.strictEqual(preset.changes, 1, 'the move updates the description');

model.selectedIndex = 0;
quickBenchModelChanged(form);
assert.ok(preset.options.every(function(o){ return !o.disabled; }), 'presets come back');

[[2, 'Basalt'], [3, 'Strata']].forEach(function(pick){
  model.selectedIndex = pick[0];
  quickBenchModelChanged(form);
  assert.deepStrictEqual(preset.options.map(function(o){ return o.disabled; }), [true, false, true], 'a '+pick[1]+' model has the same limits');
});
quickBenchModelChanged(null);

console.log('ALL PASS');
