// The benchmark comparison table (partials/benchmark_compare.html): the
// sort buttons reorder the bar charts and the details table, keeping
// each run's rows together; the constant columns toggle; and the width
// hint. Run by internal/api/js_bench_compare_test.go.
const assert = require('assert');
const fs = require('fs');
const { El, makeDocument } = require('./dom.js');

const doc = makeDocument();
eval(fs.readFileSync(__dirname + '/compare.js', 'utf8'));

// el builds an element. data sets data-* both as dataset and as
// attributes, since the scripts read one and select by the other.
function el(tag, props, children) {
  const e = new El(tag);
  Object.entries(props || {}).forEach(([k, v]) => {
    if (k === 'data') {
      Object.entries(v).forEach(([dk, dv]) => {
        e.dataset[dk] = dv;
        e.setAttribute('data-' + dashCase(dk), dv);
      });
    } else e[k] = v;
  });
  (children || []).forEach(c => e.appendChild(c));
  return e;
}

assert.strictEqual(dashCase('sortGen'), 'sort-gen');
assert.strictEqual(dashCase('runId'), 'run-id');

// Runs a, b, c have bars; d is a capability run with only table rows;
// e has no value for the sort at all. a and c were measured at two
// prompt sizes, so they have two table rows each.
const runs = {
  a: { gen: '10', name: 'Qwen 10', pps: ['512', '2048'], bar: true },
  b: { gen: '30', name: 'Qwen 2', pps: ['512'], bar: true },
  c: { gen: '20', name: 'Qwen 9', pps: ['512', '2048'], bar: true },
  d: { gen: '25', name: 'Llama 1', pps: ['512'], bar: false },
};
const btn = (key, dir, active) => el('button', { className: active ? 'active' : '', data: { sortKey: key, sortDir: dir } });
const genDesc = btn('gen', 'desc', true), nameAsc = btn('name', 'asc');
const bars = el('div', { className: 'bench-compare-bars' }, ['a', 'b', 'c'].map(id =>
  el('div', { className: 'bench-compare-row', data: { runId: id, sortGen: runs[id].gen, sortName: runs[id].name } })));
// The table starts in another order (e first), each run's rows in
// prompt-size order.
const rows = [el('tr', { data: { runId: 'e', pp: '512' } })];
['a', 'c', 'd', 'b'].forEach(id => runs[id].pps.forEach(pp =>
  rows.push(el('tr', { data: { runId: id, pp, sortGen: runs[id].gen, sortName: runs[id].name } }))));
const tbody = el('tbody', {}, rows);
const table = el('table', { className: 'bench-compare-table' }, [tbody]);
const hint = el('p', { className: 'bench-compare-widehint', hidden: true });
const scroll = el('div', { className: 'bench-compare-scroll', scrollWidth: 800, clientWidth: 600 }, [table]);
const toggle = el('input', { checked: true });
const view = el('div', { id: 'comparison-view' }, [
  el('div', { className: 'bench-sort-bar' }, [genDesc, nameAsc]), toggle, bars, el('div', {}, [scroll, hint]),
]);
doc.body.appendChild(view);

const barOrder = () => bars.children.map(r => r.dataset.runId).join(' ');
const rowOrder = () => tbody.children.map(r => r.dataset.runId + (r.dataset.pp === '2048' ? '+' : '')).join(' ');

sortBenchCompare(genDesc);
assert.strictEqual(barOrder(), 'b c a', 'bars by gen tok/s, highest first');
assert.strictEqual(rowOrder(), 'b d c c+ a a+ e',
  'table by gen tok/s: the table-only run d takes its place, each run\'s rows stay together in prompt-size order, and the run with no value goes last');

sortBenchCompare(nameAsc);
assert.ok(nameAsc.classList.contains('active') && !genDesc.classList.contains('active'), 'the pressed button is the active one');
assert.strictEqual(barOrder(), 'b c a', 'names sort with numbers in order: Qwen 2, Qwen 9, Qwen 10');
assert.strictEqual(rowOrder(), 'd b c c+ a a+ e', 'Llama before Qwen, case aside');

sortBenchCompare(null); // no button: nothing happens
assert.strictEqual(rowOrder(), 'd b c c+ a a+ e');

// The constant columns hide and come back, and the width hint follows
// the table's width.
toggle.checked = false;
scroll.scrollWidth = 500;
toggleConstantColumns(toggle);
assert.ok(table.classList.contains('hide-constant'), 'unticked: constant columns hidden');
assert.strictEqual(hint.hidden, true, 'a table that fits needs no hint');
toggle.checked = true;
scroll.scrollWidth = 800;
toggleConstantColumns(toggle);
assert.ok(!table.classList.contains('hide-constant'), 'ticked: constant columns back');
assert.strictEqual(hint.hidden, false, 'a table wider than its box gets the hint');
scroll.scrollWidth = 601; // within a pixel of the box: rounding, not overflow
benchCompareWidthHint();
assert.strictEqual(hint.hidden, true);

console.log('ALL PASS');
