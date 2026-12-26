// The Benchmarks page outside the parameter controls (those are in
// params_test.js): the run list's filter, groups and bulk actions, the
// job list's selection and bulk delete, the job actions, the profile name
// check, and the job form's KL row and submit. Drives
// web/static/benchmarks.js against the DOM stub in dom.js. Run by
// internal/api/js_benchmarks_test.go.
const assert = require('assert');
const path = require('path');
const { El, makeDocument, buildJobForm } = require('./dom.js');
const bench = require(path.join(__dirname, 'benchmarks.js'));

// ---- Page globals the script calls, recorded ----
let calls;
function reset() {
    calls = { apiCall: [], showError: [], hideError: 0, ajax: [], confirm: [], alert: [], fetch: [], events: [] };
}
reset();
let confirmAnswer = true;
let apiAnswer = () => Promise.resolve({ json: () => Promise.resolve({}) });
let fetchAnswer = () => Promise.resolve({ ok: true });
global.confirm = (m) => { calls.confirm.push(m); return confirmAnswer; };
global.alert = (m) => { calls.alert.push(m); };
global.showError = (m) => { calls.showError.push(m); };
global.hideError = () => { calls.hideError++; };
global.apiCall = (url, opts, what) => { calls.apiCall.push({ url, opts, what }); return apiAnswer(); };
global.fetch = (url, opts) => { calls.fetch.push({ url, opts }); return fetchAnswer(); };
global.errorMessageFrom = (status, text) => 'E' + status + ': ' + text;
global.htmx = { ajax: (method, url, o) => { calls.ajax.push({ method, url, o }); return Promise.resolve(); } };
global.CustomEvent = function (type, init) { this.type = type; this.detail = init && init.detail; };
global.window = { location: {} };

// ticks lets promise chains run to their end.
const ticks = () => new Promise(r => setTimeout(r, 0));

// el builds an element: props are set on it, data goes to dataset.
function el(tag, props, children) {
    const e = new El(tag);
    Object.entries(props || {}).forEach(([k, v]) => {
        if (k === 'data') Object.assign(e.dataset, v);
        else if (k === 'attrs') Object.entries(v).forEach(([a, av]) => e.setAttribute(a, av));
        else e[k] = v;
    });
    (children || []).forEach(c => e.appendChild(c));
    return e;
}

// listen records the custom events fired on the body.
function listen(doc) {
    ['jobChanged', 'evalDataChanged'].forEach(t => doc.body.addEventListener(t, () => calls.events.push(t)));
}

(async function () {
    // ================= Run list =================
    let doc = makeDocument();
    listen(doc);
    const header = (model) => el('tbody', { className: 'bench-group-header', data: { model } },
                                 [el('span', { className: 'caret', textContent: '▾' })]);
    const group = (model, search, id) => el('tbody', { className: 'bench-row-group', data: { model, search } },
                                            [el('input', { className: 'bench-check', value: id })]);
    const hA = header('Qwen'), hB = header('Llama');
    const a1 = group('Qwen', 'qwen q4_k_m b1', 'r1');
    const a2 = group('Qwen', 'qwen q8_0 b2', 'r2');
    const b1 = group('Llama', 'llama q4_k_m b1', 'r3');
    const filter = el('input', { type: 'search' });
    const listBtn = el('button');
    const runs = el('div', { className: 'bench-runs-container' }, [
        filter, listBtn, el('table', {}, [hA, a1, a2, hB, b1])
    ]);
    doc.body.appendChild(runs);
    doc.body.appendChild(el('div', { id: 'comparison-view' }));
    const shown = (e) => e.style.display !== 'none';
    const check = (...ids) => runs.querySelectorAll('.bench-check').forEach(c => { c.checked = ids.includes(c.value); });

    // toggleBenchGroup hides and shows only its own model's rows.
    bench.toggleBenchGroup(hB);
    assert.ok(hB.classList.contains('collapsed'), 'the group is collapsed');
    assert.strictEqual(hB.querySelector('.caret').textContent, '▸', 'its caret points right');
    assert.ok(!shown(b1), 'its rows are hidden');
    assert.ok(shown(a1) && shown(a2), 'the other group is untouched');
    bench.toggleBenchGroup(hB);
    assert.ok(shown(b1) && hB.querySelector('.caret').textContent === '▾', 'a second toggle opens it again');
    bench.toggleBenchGroup(null); // no header: nothing happens

    bench.collapseAllBenchGroups(listBtn);
    assert.ok(hA.classList.contains('collapsed') && hB.classList.contains('collapsed'), 'collapse all');
    assert.ok(!shown(a1) && !shown(a2) && !shown(b1), 'every row hidden');
    bench.expandAllBenchGroups(listBtn);
    assert.ok(!hA.classList.contains('collapsed') && !hB.classList.contains('collapsed'), 'expand all');
    assert.ok(shown(a1) && shown(a2) && shown(b1), 'every row shown');
    bench.collapseAllBenchGroups(el('button')); // outside a container: nothing happens

    // filterBenchmarks: case and spaces do not matter; a matching group
    // opens, a group with no match is hidden with its rows.
    bench.toggleBenchGroup(hA); // collapsed by hand
    bench.filterBenchmarks(filter, '  Q8_0 ');
    assert.ok(shown(hA) && !hA.classList.contains('collapsed'), 'the matching group shows and opens');
    assert.strictEqual(hA.querySelector('.caret').textContent, '▾', 'its caret follows');
    assert.ok(!shown(a1) && shown(a2), 'only the matching row of it shows');
    assert.ok(!shown(hB) && !shown(b1), 'a group with no match is hidden');
    assert.ok(hB.classList.contains('collapsed'), 'and collapsed');

    bench.filterBenchmarks(filter, 'q4_k_m');
    assert.ok(shown(hA) && shown(hB), 'a query in both groups shows both');
    assert.ok(shown(a1) && !shown(a2) && shown(b1), 'and their matching rows');

    // Clearing shows every group and keeps the collapse state as it is.
    bench.toggleBenchGroup(hB);
    bench.filterBenchmarks(filter, '');
    assert.ok(shown(hA) && shown(hB), 'clear shows every group');
    assert.ok(shown(a1) && shown(a2), 'rows of an open group show');
    assert.ok(hB.classList.contains('collapsed') && !shown(b1), 'a collapsed group stays collapsed');
    bench.toggleBenchGroup(hB);
    bench.filterBenchmarks(filter, null);
    assert.ok(shown(b1), 'a null query is no filter');

    // compare / visualize need two runs; one gets the notice instead.
    reset();
    check('r1');
    bench.compareSelectedRuns(listBtn);
    assert.deepStrictEqual(calls.showError, ['Select at least 2 benchmarks to compare.'], 'one run: the notice');
    assert.strictEqual(calls.ajax.length, 0, 'and no comparison');
    check('r1', 'r3');
    bench.compareSelectedRuns(listBtn);
    assert.strictEqual(calls.hideError, 1, 'the notice goes once two are checked');
    assert.strictEqual(calls.ajax[0].url, '/api/benchmarks/compare?ids=' + encodeURIComponent('r1,r3'), 'compare URL');
    assert.strictEqual(calls.ajax[0].o.target, doc.getElementById('comparison-view'), 'into the comparison view');
    await ticks();
    assert.ok(doc.getElementById('comparison-view').scrolled, 'and scrolled to');
    bench.compareSelectedRuns(listBtn);
    assert.strictEqual(calls.hideError, 1, 'hideError only when a notice of ours is shown');

    bench.visualizeSelectedRuns(listBtn);
    assert.strictEqual(window.location.href, '/benchmarks/visualize?ids=' + encodeURIComponent('r1,r3'), 'visualize opens the page');

    // export needs one run; the format defaults to CSV.
    reset();
    check();
    bench.exportSelectedRuns(listBtn);
    assert.deepStrictEqual(calls.alert, ['Select benchmarks to export.'], 'export with nothing checked');
    check('r2', 'r3');
    window.location = {};
    bench.exportSelectedRuns(listBtn);
    assert.strictEqual(window.location, '/api/benchmarks/export?ids=r2,r3&format=csv', 'CSV by default');
    bench.exportSelectedRuns(listBtn, 'json');
    assert.strictEqual(window.location, '/api/benchmarks/export?ids=r2,r3&format=json', 'the format asked for');
    window.location = {};

    // deleteSelectedRuns: asks first, then refreshes the lists on success.
    reset();
    check();
    bench.deleteSelectedRuns(listBtn);
    assert.deepStrictEqual(calls.alert, ['Select benchmarks to delete.'], 'delete with nothing checked');
    check('r1', 'r2');
    confirmAnswer = false;
    bench.deleteSelectedRuns(listBtn);
    assert.deepStrictEqual(calls.confirm, ['Delete 2 benchmark(s)?'], 'it asks');
    assert.strictEqual(calls.apiCall.length, 0, 'a no sends nothing');
    confirmAnswer = true;
    bench.deleteSelectedRuns(listBtn);
    assert.strictEqual(calls.apiCall[0].url, '/api/benchmarks/batch-delete?ids=' + encodeURIComponent('r1,r2'), 'delete URL');
    assert.strictEqual(calls.apiCall[0].opts.method, 'DELETE', 'DELETE method');
    await ticks();
    // Under node the page wiring (the evalDataChanged relay) is off, so
    // only the jobChanged event itself shows here.
    assert.deepStrictEqual(calls.events, ['jobChanged'], 'a delete refreshes the lists');
    reset();
    apiAnswer = () => Promise.reject(new Error('refused'));
    bench.deleteSelectedRuns(listBtn);
    await ticks();
    assert.deepStrictEqual(calls.events, [], 'a refused delete refreshes nothing (apiCall showed the error)');
    apiAnswer = () => Promise.resolve({ json: () => Promise.resolve({}) });

    // Cells of a job: the same two-or-more rule, on .cell-check.
    reset();
    const cellBtn = el('button');
    const detail = el('div', { className: 'job-detail' }, [
        el('input', { className: 'cell-check', value: 'c1', checked: true }),
        el('input', { className: 'cell-check', value: 'c2' }),
        cellBtn
    ]);
    doc.body.appendChild(detail);
    bench.visualizeSelectedCells(cellBtn);
    assert.deepStrictEqual(calls.showError, ['Select at least 2 cells to visualize.'], 'one cell: the notice');
    detail.querySelectorAll('.cell-check')[1].checked = true;
    bench.compareSelectedCells(cellBtn);
    assert.strictEqual(calls.ajax[0].url, '/api/benchmarks/compare?ids=' + encodeURIComponent('c1,c2'), 'cells compare');

    // ================= Job list =================
    doc = makeDocument();
    listen(doc);
    reset();
    const box = (id, status, name, runsN, autotune) => el('input', {
        type: 'checkbox', className: 'job-select', value: id,
        data: Object.assign({ status, name, runs: String(runsN) }, autotune ? { autotune: '1' } : {})
    });
    const jobs = [
        box('j1', 'completed', 'Sweep A', 4),
        box('j2', 'failed', 'Sweep B', 2, true),
        box('j3', 'canceled', 'Sweep C', 0),
        box('j4', 'pending', 'Sweep D', 1)
    ];
    const bar = el('div', { className: 'job-bulk-bar' });
    const count = el('span', { id: 'job-bulk-count' });
    const all = el('input', { id: 'job-select-all', type: 'checkbox' });
    const btns = [el('button', { className: 'job-bulk-btn' }), el('button', { className: 'job-bulk-btn' })];
    const jobList = el('div', { id: 'job-list' }, [el('div', {}, [bar, count, all].concat(btns)), ...jobs]);
    doc.body.appendChild(jobList);

    bench.updateJobSelection();
    assert.strictEqual(count.textContent, '0 selected', 'nothing selected');
    assert.ok(btns.every(b => b.disabled), 'bulk buttons off');
    assert.strictEqual(bar.hidden, false, 'the bar shows when there are boxes');
    assert.strictEqual(all.checked, false, 'select-all off');
    assert.strictEqual(all.indeterminate, false, 'and not half');

    bench.selectFinishedJobs();
    assert.deepStrictEqual(jobs.map(c => c.checked), [true, true, true, false], 'completed, failed and canceled jobs');
    assert.strictEqual(count.textContent, '3 selected', 'the count follows');
    assert.ok(btns.every(b => !b.disabled), 'bulk buttons on');
    assert.strictEqual(all.indeterminate, true, 'select-all shows a part selection');
    assert.strictEqual(all.checked, false, 'and is not checked');

    bench.selectAllJobs(true);
    assert.ok(jobs.every(c => c.checked), 'select all');
    assert.strictEqual(all.checked, true, 'select-all checked');
    assert.strictEqual(all.indeterminate, false, 'not half');
    bench.selectAllJobs(false);
    assert.ok(jobs.every(c => !c.checked) && count.textContent === '0 selected', 'select none');

    // deleteSelectedJobs: the question names the jobs, counts the runs and
    // says what happens to autotune stages.
    bench.deleteSelectedJobs('keep');
    assert.strictEqual(calls.confirm.length, 0, 'nothing selected: no question');
    bench.selectFinishedJobs();
    confirmAnswer = false;
    bench.deleteSelectedJobs('keep');
    const keepMsg = calls.confirm[0];
    assert.ok(keepMsg.startsWith('Delete 3 jobs? Their 6 runs will move to Ad-Hoc Runs.'), keepMsg);
    assert.ok(keepMsg.includes('\n\n  Sweep A\n  Sweep B\n  Sweep C'), 'the names are listed: ' + keepMsg);
    assert.ok(keepMsg.includes('1 of these is a stage of an autotune run.'), 'the autotune note: ' + keepMsg);
    assert.strictEqual(calls.apiCall.length, 0, 'a no sends nothing');
    jobs[1].checked = false;
    bench.deleteSelectedJobs('cascade');
    assert.ok(calls.confirm[1].startsWith('Delete 2 jobs and their 4 runs?'), calls.confirm[1]);
    assert.ok(!calls.confirm[1].includes('autotune'), 'no autotune note without a stage');
    jobs[1].checked = true;

    // More than 15 names: the rest are counted.
    const many = [];
    for (let i = 0; i < 17; i++) many.push(box('m' + i, 'completed', 'Job ' + i, 1));
    many.forEach(c => { c.checked = true; jobList.appendChild(c); });
    bench.deleteSelectedJobs('keep');
    assert.ok(calls.confirm[2].includes('  … and 5 more'), '20 jobs: 15 names and the rest counted: ' + calls.confirm[2]);
    many.forEach(c => c.remove());

    confirmAnswer = true;
    reset();
    apiAnswer = () => Promise.resolve({ json: () => Promise.resolve({ deleted: ['j1', 'j3'], skipped: { j2: 'running' } }) });
    bench.deleteSelectedJobs('keep');
    assert.strictEqual(calls.apiCall[0].url, '/api/benchmark-jobs/delete', 'bulk delete URL');
    assert.deepStrictEqual(JSON.parse(calls.apiCall[0].opts.body), { ids: ['j1', 'j2', 'j3'], runs: 'keep' }, 'the request');
    await ticks();
    assert.deepStrictEqual(calls.showError, ['2 deleted. These were not deleted: Sweep B (running)'], 'skipped jobs are named');
    assert.deepStrictEqual(calls.events, ['jobChanged'], 'and the list refreshes');
    reset();
    apiAnswer = () => Promise.reject(new Error('refused'));
    bench.deleteSelectedJobs('keep');
    await ticks();
    assert.deepStrictEqual(calls.events, [], 'a refused delete refreshes nothing');
    apiAnswer = () => Promise.resolve({ json: () => Promise.resolve({}) });

    // A list with no boxes (only Ad-Hoc Runs or a running job) hides the bar.
    jobs.forEach(c => c.remove());
    bench.updateJobSelection();
    assert.strictEqual(bar.hidden, true, 'no boxes: no bar');

    // ================= Job actions =================
    reset();
    confirmAnswer = false;
    bench.cancelJob('j 1');
    assert.deepStrictEqual(calls.confirm, ['Cancel job j 1?'], 'cancel asks');
    assert.strictEqual(calls.apiCall.length, 0, 'a no sends nothing');
    confirmAnswer = true;
    bench.cancelJob('j 1');
    assert.deepStrictEqual([calls.apiCall[0].url, calls.apiCall[0].opts.method, calls.apiCall[0].what],
        ['/api/benchmark-jobs/j%201/cancel', 'POST', 'Cancel failed'], 'cancel request');
    bench.retryFailed('j1');
    assert.strictEqual(calls.apiCall[1].url, '/api/benchmark-jobs/j1/retry-failed', 'retry request');
    bench.deleteJob('j1', 'cascade');
    assert.strictEqual(calls.confirm[2], 'Delete job j1 AND its runs?', 'cascade question');
    assert.deepStrictEqual([calls.apiCall[2].url, calls.apiCall[2].opts.method],
        ['/api/benchmark-jobs/j1?runs=cascade', 'DELETE'], 'cascade request');
    bench.deleteJob('j1', 'keep');
    assert.strictEqual(calls.confirm[3], 'Delete job j1 but keep runs (move to Ad-Hoc)?', 'keep question');
    await ticks();
    assert.deepStrictEqual(calls.events, ['jobChanged', 'jobChanged', 'jobChanged', 'jobChanged'], 'each action refreshes');

    // ================= Save as a profile: name check =================
    const note = el('p', { id: 'bench-use-replaces', hidden: true });
    const existing = el('datalist', { id: 'bench-use-existing' }, [
        el('option', { value: 'Fast  Profile' }), el('option', { value: 'long context' })
    ]);
    doc.body.appendChild(note);
    doc.body.appendChild(existing);
    bench.benchUseCheckName(el('input', { value: '  fast profile ' }));
    assert.strictEqual(note.hidden, false, 'a name that folds to a saved one shows the note');
    assert.strictEqual(note.textContent, 'This replaces the saved profile "Fast  Profile".', note.textContent);
    bench.benchUseCheckName(el('input', { value: 'fast profiles' }));
    assert.strictEqual(note.hidden, true, 'a new name hides it');
    assert.strictEqual(note.textContent, '', 'and clears it');

    // ================= Job form =================
    const form = buildJobForm();
    listen(document);
    reset();
    const modal = document.getElementById('job-form-modal');
    let closed = 0;
    modal.close = () => { closed++; };
    const errEl = document.getElementById('job-form-error');

    // The KL reference row shows only with a kl-divergence preset.
    const kl = form.appendChild(el('input', { type: 'checkbox', attrs: { name: 'preset', 'data-kl': '1' }, value: 'kl-quick' }));
    bench.updateKLReferenceRow();
    assert.strictEqual(document.getElementById('kl-reference-row').style.display, 'none', 'no KL preset: hidden');
    kl.checked = true;
    bench.updateKLReferenceRow();
    assert.strictEqual(document.getElementById('kl-reference-row').style.display, '', 'a KL preset: shown');
    kl.checked = false;
    bench.updateKLReferenceRow();
    assert.strictEqual(document.getElementById('kl-reference-row').style.display, 'none', 'hidden again');

    // A new job: POST with what is checked; overrides and params empty.
    form.elements.name.value = '  My job ';
    bench.state.editingJobID = '';
    bench.state.unmappedOverrides = {};
    bench.submitNewJob();
    assert.strictEqual(calls.fetch[0].url, '/api/benchmark-jobs', 'new job URL');
    assert.strictEqual(calls.fetch[0].opts.method, 'POST', 'new job: POST');
    assert.deepStrictEqual(JSON.parse(calls.fetch[0].opts.body), {
        name: 'My job', description: '', model_ids: ['m1'], build_ids: ['b1'],
        presets: ['internal-quick'], params: null, overrides: null
    }, 'the payload: ' + calls.fetch[0].opts.body);
    await ticks();
    assert.strictEqual(closed, 1, 'success closes the form');
    assert.deepStrictEqual(calls.events, ['jobChanged'], 'and refreshes the list');
    assert.strictEqual(errEl.style.display, 'none', 'no error shows');

    // Editing: PUT to the job, a set parameter and an override the form
    // cannot show are sent, and an explicit KL reference.
    reset();
    bench.state.editingJobID = 'job 1';
    bench.state.unmappedOverrides = { draft_model_path: '/d.gguf' };
    const ub = form.querySelector('.param-row[data-param="ubatch_size"]');
    const v512 = ub.querySelectorAll('.param-value').find(c => c.value === '512');
    v512.checked = true;
    bench.onParamValueToggle(v512);
    const klSel = form.appendChild(el('select', { attrs: { name: 'kl_reference' }, value: 'm2' }));
    bench.submitNewJob();
    assert.strictEqual(calls.fetch[0].url, '/api/benchmark-jobs/job%201', 'edit URL');
    assert.strictEqual(calls.fetch[0].opts.method, 'PUT', 'edit: PUT');
    let sent = JSON.parse(calls.fetch[0].opts.body);
    assert.deepStrictEqual(sent.params, { ubatch_size: ['512'] }, 'the set parameter');
    assert.deepStrictEqual(sent.overrides, { draft_model_path: '/d.gguf' }, 'the override with no control');
    assert.strictEqual(sent.kl_reference, 'm2', 'the KL reference');
    klSel.value = '';
    await ticks();

    // A fork, Radiance or Basalt model takes no server overrides.
    reset();
    const fork = form.appendChild(el('input', { type: 'checkbox', checked: true, value: 'fork:f1',
                                                attrs: { name: 'model', 'data-engine': 'fork' } }));
    bench.submitNewJob();
    sent = JSON.parse(calls.fetch[0].opts.body);
    assert.deepStrictEqual(sent.model_ids, ['m1', 'fork:f1'], 'both models');
    assert.strictEqual(sent.overrides, null, 'no overrides with a fork model');
    assert.ok(!('kl_reference' in sent), 'an empty KL reference is not sent');
    fork.remove();
    await ticks();

    // Saved profiles run as saved: starts are sent, params and overrides
    // are not.
    reset();
    const starts = form.appendChild(el('div', { className: 'start-list', attrs: { 'data-model': 'm1' } }, [
        el('input', { type: 'checkbox', value: '', attrs: { name: 'start' } }),
        el('input', { type: 'checkbox', value: 'fast', checked: true, attrs: { name: 'start' } })
    ]));
    bench.submitNewJob();
    sent = JSON.parse(calls.fetch[0].opts.body);
    assert.deepStrictEqual(sent.starts, { m1: ['fast'] }, 'the starting points');
    assert.deepStrictEqual(sent.params, {}, 'parameters are not sent');
    assert.strictEqual(sent.overrides, null, 'overrides are not sent');
    starts.remove();
    await ticks();

    // A refusal shows the server's message in the form, which stays open.
    reset();
    closed = 0;
    fetchAnswer = () => Promise.resolve({ ok: false, status: 400, text: () => Promise.resolve('no builds'),
                                          headers: { get: () => 'text/plain' } });
    bench.submitNewJob();
    await ticks(); await ticks();
    assert.strictEqual(errEl.textContent, 'E400: no builds', 'the error text: ' + errEl.textContent);
    assert.strictEqual(errEl.style.display, '', 'the error shows');
    assert.strictEqual(closed, 0, 'the form stays open');
    assert.deepStrictEqual(calls.events, [], 'nothing refreshes');

    // The next submit hides the old error first; a network failure says so.
    fetchAnswer = () => Promise.reject(new TypeError('Failed to fetch'));
    bench.submitNewJob();
    assert.strictEqual(errEl.style.display, 'none', 'the old error hides on submit');
    await ticks(); await ticks();
    assert.strictEqual(errEl.textContent, 'The server could not be reached.', errEl.textContent);
    assert.strictEqual(errEl.style.display, '', 'and shows');

    // prefillStarts: a profile deleted since the job was saved is listed,
    // unchecked and off.
    const list = form.appendChild(el('div', { className: 'start-list', attrs: { 'data-model': 'm1' } }, [
        el('input', { type: 'checkbox', value: '', attrs: { name: 'start' } }),
        el('input', { type: 'checkbox', value: 'fast', attrs: { name: 'start' } })
    ]));
    bench.prefillStarts(form, { m1: ['fast', 'gone'] });
    const boxes = list.querySelectorAll('input[name=start]');
    assert.deepStrictEqual(boxes.map(c => c.checked), [false, true], 'the saved starting points are checked');
    const added = list.children[list.children.length - 1];
    assert.strictEqual(added.tag, 'label', 'the deleted profile gets a row');
    assert.strictEqual(added.children[0].disabled, true, 'which is off');
    assert.strictEqual(added.children[1].textContent, 'gone (deleted — will be removed on save)', 'and says so');
    bench.prefillStarts(form, {});
    assert.deepStrictEqual(list.querySelectorAll('input[name=start]').map(c => c.checked).slice(0, 2), [true, false],
        'a job with no starts measures current settings only');

    console.log('ALL PASS');
})().catch(e => { console.error(e); process.exit(1); });
