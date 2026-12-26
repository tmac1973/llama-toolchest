// The data side of the visualization page (web/static/visualize.js):
// which points a chart may draw, the heatmap grid, the 3D surface, and
// the Pareto frontier. Run by internal/api/js_visualize_test.go.
const assert = require('assert');
const path = require('path');
const { pointsWith, buildGrid, paretoFront, surfaceChart, scene3d, CONFIG } = require(path.join(__dirname, 'visualize.js'));

// ---- pointsWith ----
// Not every run carries every metric: a run measured before memory was
// recorded, or under a router below log verbosity 4, has timings and no
// footprint. Drawing it at zero would claim it used no memory, and
// Plotly's formatter throws on undefined, so the page has to leave those
// runs out.
const points = [
    { run_id: 'a', metrics: { gen: 40, mem_gpu: 23 } },
    { run_id: 'b', metrics: { gen: 55 } },
    { run_id: 'c', metrics: { gen: 60, mem_gpu: 0 } }
];

const speed = pointsWith(points, { key: 'gen' });
assert.strictEqual(speed.length, 3, 'every run has a speed');

const mem = pointsWith(points, { key: 'mem_gpu' });
assert.strictEqual(mem.length, 2, 'the run with no footprint is left out of a memory chart');
assert.ok(mem.every(p => p.run_id !== 'b'), 'and it is the right one that is left out');

// Zero is a measurement, not an absence — a model whose weights are all
// on the CPU really does use no GPU memory.
assert.ok(mem.some(p => p.run_id === 'c'), 'a measured zero is still plotted');

assert.strictEqual(pointsWith(points, null).length, 3, 'a chart with no metric keeps every point');

// ---- buildGrid ----
const x = { name: 'batch', values: ['512', '1024'] };
const y = { name: 'ubatch', values: ['128', '256', '512'] };
const run = (id, b, u, gen, ttft, more) => ({
    run_id: id, dims: Object.assign({ batch: b, ubatch: u }, more || {}), metrics: { gen: gen, ttft: ttft }
});
const gen = { key: 'gen', higher_is_better: true };
const ttft = { key: 'ttft', higher_is_better: false };

// One run per cell, one cell empty, one run off the axes' values.
let g = buildGrid([
    run('1', '512', '128', 10, 300),
    run('2', '1024', '128', 20, 200),
    run('3', '512', '256', 30, 100),
    run('4', '2048', '128', 99, 1),      // batch 2048 is not on the x axis
    { run_id: '5', dims: { batch: '512' }, metrics: { gen: 77 } } // no ubatch
], gen, x, y);
assert.deepStrictEqual(g.z, [[10, 20], [30, null], [null, null]],
    'rows are y values, columns x values; a missing pair stays null: ' + JSON.stringify(g.z));
assert.strictEqual(g.collisions, 0, 'no cell had two runs');

// Several runs on one cell (a parameter not on the axes varies): the cell
// keeps the BEST value, not the last run, and the collision is counted.
const crowd = [
    run('a', '512', '128', 50, 400, { quant: 'Q4' }),
    run('b', '512', '128', 70, 300, { quant: 'Q5' }),
    run('c', '512', '128', 60, 350, { quant: 'Q6' }),
    run('d', '1024', '256', 5, 900, { quant: 'Q4' }),
    run('e', '1024', '256', 8, 800, { quant: 'Q5' })
];
g = buildGrid(crowd, gen, x, y);
assert.strictEqual(g.z[0][0], 70, 'higher is better: the highest of 50, 70, 60 is kept, got ' + g.z[0][0]);
assert.strictEqual(g.z[1][1], 8, 'and of 5 and 8, got ' + g.z[1][1]);
assert.strictEqual(g.collisions, 3, 'two extra runs on one cell and one on the other, got ' + g.collisions);

g = buildGrid(crowd, ttft, x, y);
assert.strictEqual(g.z[0][0], 300, 'lower is better: the lowest time is kept, got ' + g.z[0][0]);
assert.strictEqual(g.z[1][1], 800, 'and of 900 and 800, got ' + g.z[1][1]);
assert.strictEqual(g.collisions, 3, 'the count does not depend on the metric');

// A best value that comes first is not replaced by a worse one after it.
g = buildGrid([run('a', '512', '128', 90, 1), run('b', '512', '128', 10, 1)], gen, x, y);
assert.strictEqual(g.z[0][0], 90, 'the first, better value stays');

// A measured zero counts as a value, not as an empty cell.
g = buildGrid([run('a', '512', '128', 0, 0), run('b', '512', '128', 0, 5)], ttft, x, y);
assert.strictEqual(g.z[0][0], 0, 'zero is kept');
assert.strictEqual(g.collisions, 1, 'a second run on a zero cell is a collision');

// ---- surfaceChart ----
// The surface is drawn on indices, for even and uneven steps and for
// text values. The ticks and the hover text carry the real values.
const speedM = { key: 'gen', label: 'Generation speed', unit: 'tok/s', higher_is_better: true };
const uneven = { name: 'batch', values: ['1024', '2048', '4096'], numeric: true };
const even = { name: 'micro-batch', values: ['256', '512', '768'], numeric: true };
const quant = { name: 'quant', values: ['Q4_K_M', 'Q8_0'], numeric: false };
[[uneven, even], [even, uneven], [quant, uneven]].forEach(([sx, sy]) => {
    const names = sx.name + ' by ' + sy.name;
    const z = sy.values.map((_, j) => sx.values.map((_, i) => 40 + i + j / 10));
    z[0][1] = null;
    const { trace, scene } = surfaceChart(z, speedM, sx, sy, '#ccc');
    assert.deepStrictEqual(trace.x, sx.values.map((_, i) => i), names + ': x is the index of each value');
    assert.deepStrictEqual(trace.y, sy.values.map((_, i) => i), names + ': y is the index of each value');
    assert.strictEqual(trace.z, z, names + ': the measurements are not changed');
    [[scene.xaxis, sx], [scene.yaxis, sy]].forEach(([axis, d]) => {
        assert.strictEqual(axis.tickmode, 'array', names + ': the ticks are given, not chosen by Plotly');
        assert.deepStrictEqual(axis.tickvals, d.values.map((_, i) => i), names + ': one tick for each value');
        assert.deepStrictEqual(axis.ticktext, d.values, names + ': the tick labels are the real values');
        assert.strictEqual(axis.title.text, d.name, names + ': the axis keeps its title');
    });
    assert.strictEqual(trace.text[1][0],
        sx.name + ' ' + sx.values[0] + '<br>' + sy.name + ' ' + sy.values[1] + '<br>Generation speed 40.1 tok/s',
        names + ': the hover text has the real values');
    assert.ok(trace.text[0][1].endsWith('no run at this combination'), names + ': an empty cell says so');
    assert.strictEqual(trace.hovertemplate, '%{text}<extra></extra>', names + ': the hover shows that text');
});

// ---- scene3d ----
// A measurement that rises or falls steadily along both axes is a flat
// plane through the middle of the box. A camera in that plane sees it
// from the edge, and the chart looks empty; Plotly's default camera, at
// 1.25 on every axis, is in all of the planes that rise on both. The
// angle between the plane and the line of sight has to be more than a
// few degrees for every share of the rise and every direction.
const degreesOffPlane = (eye, a, b) =>
    Math.asin(Math.abs(eye.z - a * eye.x - b * eye.y) /
              (Math.hypot(eye.x, eye.y, eye.z) * Math.hypot(a, b, 1))) * 180 / Math.PI;
assert.ok(degreesOffPlane({ x: 1.25, y: 1.25, z: 1.25 }, 0.3, 0.7) < 0.001, 'the check finds the camera that failed');
const box = scene3d(uneven, even, speedM, '#ccc');
assert.strictEqual(box.aspectmode, 'cube', 'the box is a cube, or the planes are tilted differently');
for (let share = 0; share <= 10; share++) {
    [[1, 1], [1, -1], [-1, 1], [-1, -1]].forEach(([dx, dy]) => {
        const deg = degreesOffPlane(box.camera.eye, dx * share / 10, dy * (10 - share) / 10);
        assert.ok(deg > 10, 'the camera sees a steady rise from ' + deg.toFixed(1) + ' degrees, share ' + share +
            ', direction ' + dx + ',' + dy);
    });
}
// The toolbar button that goes to Plotly's own camera would empty the
// chart again.
assert.ok(CONFIG.modeBarButtonsToRemove.includes('resetCameraDefault3d'), 'no button to the camera that fails');

// ---- paretoFront ----
const sp = (id, prompt, genSpeed) => ({ run_id: id, metrics: { prompt: prompt, gen: genSpeed } });
const front = paretoFront([
    sp('fast-prompt', 1000, 10),
    sp('balanced', 600, 30),
    sp('dominated', 500, 25),     // balanced beats it on both
    sp('fast-gen', 200, 50),
    sp('worst', 100, 5),
    sp('tie-low', 600, 20)        // same prompt as balanced, slower gen
]);
assert.deepStrictEqual(Object.keys(front).sort(), ['balanced', 'fast-gen', 'fast-prompt'],
    'the frontier is the runs nothing beats on both speeds: ' + JSON.stringify(front));

// The input order does not matter, and it is not changed.
const shuffled = [sp('c', 200, 50), sp('a', 1000, 10), sp('b', 600, 30)];
assert.deepStrictEqual(Object.keys(paretoFront(shuffled)).sort(), ['a', 'b', 'c'], 'every run is on the frontier');
assert.deepStrictEqual(shuffled.map(p => p.run_id), ['c', 'a', 'b'], 'the caller\'s array keeps its order');

// A run equal to another on prompt speed and slower on generation is not
// on the frontier; one that equals the best generation seen is not
// either (it must beat it).
const eq = paretoFront([sp('x', 500, 40), sp('y', 400, 40)]);
assert.deepStrictEqual(Object.keys(eq), ['x'], 'a run that only matches the generation speed is dominated');

// ---- CONFIG ----
// Plotly 4 shows a "Share chart" button that uploads the chart's data to
// its own server unless the page says no. This page has to say no.
assert.strictEqual(CONFIG.showSendToCloud, false, 'no button that uploads the runs to Plotly');
assert.strictEqual(CONFIG.plotlyServerURL, '', 'no server to upload the runs to');

console.log('ALL PASS');
