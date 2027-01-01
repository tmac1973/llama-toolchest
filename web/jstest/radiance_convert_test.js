'use strict';

// Drives web/static/radiance-convert.js: first its pure helpers, then the
// wizard, the publish and diagnose dialogs and the job log with the DOM
// stub, a fake server and the real errors.js and live-stream.js. Run by
// internal/api/js_radiance_test.go.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { El, makeDocument } = require('./dom.js');

const doc = makeDocument();
global.window = global;
doc.hidden = false;
doc.removeEventListener = (type, f) => { doc.listeners[type] = (doc.listeners[type] || []).filter(g => g !== f); };

// The parts of the page that the tests use. A dialog's elements are inside
// its article, as in the templates, so that a notice can land there.
const main = doc.body.appendChild(new El('main'));
function add(parent, id, tag) {
    const el = parent.appendChild(new El(tag || 'div'));
    el.id = id;
    return el;
}
function addDialog(id, fields) {
    const dlg = add(main, id, 'dialog');
    dlg.showModal = () => dlg.setAttribute('open', '');
    dlg.close = () => { dlg.removeAttribute('open'); dlg.dispatch('close'); };
    const article = dlg.appendChild(new El('article'));
    article.appendChild(new El('header'));
    fields.forEach(f => add(article, ...f.split(':')));
    return dlg;
}
const $ = id => doc.getElementById(id);
add(main, 'convert-jobs-section', 'section');
add(main, 'convert-log-job-label', 'span');
add(main, 'convert-log-output', 'pre');
const wizard = addDialog('convert-wizard-dialog', ['cw-step-label:span', 'cw-error', 'cw-image-select:select', 'cw-image-warning:small',
    'cw-local-checkpoint:select', 'cw-draft-local:select', 'cw-reuse-rad:select', 'cw-reuse-rad-adv:select',
    'cw-saved-calib:select', 'cw-corpus-select:select', 'cw-kld-corpus-select:select', 'cw-corpus-hint:small', 'cw-assistant-model:select', 'cw-inspect-btn:button',
    'cw-inspect-status:span', 'cw-model-summary', 'cw-feasibility-banner', 'cw-discover-panel', 'cw-discover-q:input', 'cw-discover-archs:small', 'cw-discover-list',
    'cw-recipe-cards', 'cw-advanced-toggle:input', 'cw-run-calib:input', 'cw-use-gpu-convert:input', 'cw-hf-repo:input',
    'cw-assistant-output', 'cw-recipe-text:textarea', 'cw-run-kld:input', 'cw-output-slug:input', 'cw-output-filename:input', 'cw-disk-summary',
    'cw-review-summary', 'cw-strip-calib:input',
    'cw-blocked-box', 'cw-blocked-list:ul', 'cw-start-btn:button']);
const diagnose = addDialog('convert-diagnose-dialog', ['cd-job-id:span', 'cd-assistant-model:select', 'cd-status', 'cd-result']);
const publish = addDialog('convert-publish-dialog', ['cp-job-label:span', 'cp-error', 'cp-progress-box', 'cp-progress-title:strong',
    'cp-progress-elapsed:small', 'cp-progress-bar:progress', 'cp-progress-text', 'cp-repo-id:input', 'cp-private:input',
    'cp-inc-recipe:input', 'cp-inc-kld:input', 'cp-assistant-model:select', 'cp-readme:textarea',
    'cp-cancel-upload-btn:button', 'cp-start-btn:button']);
addDialog('convert-handoff-dialog', ['ch-subtitle:p', 'ch-existing-list', 'ch-new-link:a']);

// Log connections that the page opens.
const sources = [];
class FakeSource {
    constructor(url) { this.url = url; this.readyState = 0; this.closed = false; this.listeners = {}; sources.push(this); }
    addEventListener(t, f) { (this.listeners[t] = this.listeners[t] || []).push(f); }
    close() { this.closed = true; this.readyState = 2; }
    // The server's side. drop() is a connection that ends without "done".
    open(...lines) { this.readyState = 1; this.onopen({ type: 'open' }); lines.forEach(data => this.onmessage({ data })); }
    done() { (this.listeners.done || []).forEach(f => f({ type: 'done' })); }
    drop() { this.readyState = 0; this.onerror({ type: 'error' }); }
    refuse() { this.readyState = 2; this.onerror({ type: 'error' }); }
}
global.EventSource = FakeSource;
const liveSources = () => sources.filter(s => !s.closed);

// Events that the page sends to the htmx lists.
const triggered = [];
global.htmx = { trigger: (_el, name) => triggered.push(name) };

// Timers run only when a test says so.
let timers = [];
global.setTimeout = f => { const t = { f }; timers.push(t); return t; };
global.setInterval = f => { const t = { f, repeat: true }; timers.push(t); return t; };
global.clearTimeout = global.clearInterval = t => { timers = timers.filter(x => x !== t); };
const settle = async () => { for (let i = 0; i < 20; i++) await new Promise(r => setImmediate(r)); };
async function runTimers() {
    const due = timers;
    timers = timers.filter(t => t.repeat);
    due.forEach(t => t.f());
    await settle();
}

// The fake server: "METHOD path" to an answer, or to a function that
// makes one from the request body. A path without an answer cannot be
// reached.
let routes = {};
let requests = [];
const reply = (status, body) => ({
    ok: status >= 200 && status < 300, status,
    headers: { get: () => 'application/json' },
    json: async () => body,
    text: async () => JSON.stringify(body),
});
global.fetch = async (url, options) => {
    const key = ((options && options.method) || 'GET') + ' ' + url.split('?')[0];
    const body = options && options.body ? JSON.parse(options.body) : undefined;
    requests.push({ key, body });
    const answer = routes[key];
    if (!answer) throw new TypeError('Failed to fetch');
    return typeof answer === 'function' ? answer(body) : answer;
};
const sent = key => requests.filter(r => r.key === key);
const JOBS = '/api/radiance/convert/jobs';

eval(fs.readFileSync(path.join(__dirname, 'errors.js'), 'utf8'));
eval(fs.readFileSync(path.join(__dirname, 'live-stream.js'), 'utf8'));
const rc = require('./radiance-convert.js');

const notice = () => $('error-notice');
const noticeText = () => (notice() && !notice().hidden ? notice().querySelector('.error-notice-text').textContent : '');
const optionTexts = id => $(id).children.map(o => o.textContent);
function reset() {
    hideError();
    routes = {};
    requests = [];
    timers = [];
    triggered.length = 0;
    sources.splice(0).forEach(s => s.close());
}

// click sends a click on el to the page's own listener on the document.
const click = el => doc.fire('click', { type: 'click', target: el });

// 1. Slug sanitization.
assert.equal(rc.sanitizeSlug('google/gemma-4-31b-it'), 'google-gemma-4-31b-it');
assert.equal(rc.sanitizeSlug('  ..bad/name..  '), 'bad-name');

// 2. Build job payload carries target TP/VRAM, planned host_pool_mib, and defaults KeepGPUsOnFailure false.
const payload = rc.buildJobPayload({
    image: 'stilldeadcode/radiance:2.4.1',
    sourceKind: 'hf_repo',
    sourceRepo: 'google/gemma-4-31b-it',
    target: { tp: 2, vramGB: 32, ramGB: 120, ctxK: 64, kvDType: 'i8', allowOffload: true, priority: 'quality' },
    selectedRecipeName: 'gemma4-iq4r.recipe',
    selectedCandidate: { host_pool_mib: 16384 },
    recipeText: 'blk.*.attn_q.weight gptq codes=i4 calib=$CALIB\n',
    stripCalib: false,
    runCalibration: true,
    runKLD: true,
    savedCalibID: '',
    corpusID: 'corpus-1',
    kldCorpusID: 'corpus-2',
    calibLayersOverride: 'chunk=12',
    gpus: [0, 1],
    pauseRadiance: true,
    keepGPUsOnFailure: false,
    outputSlug: 'gemma4',
    outputFilename: 'gemma4-iq4r',
});
assert.equal(payload.output_filename, 'gemma4-iq4r.rad');
assert.equal(payload.target.tp, 2);
assert.equal(payload.target.vram_per_gpu_mib, 32 * 1024);
assert.equal(payload.planned_host_pool_mib, 16384);
assert.equal(payload.run_calibration, true);
assert.deepEqual([payload.corpus_id, payload.kld_corpus_id], ['corpus-1', 'corpus-2']);
assert.equal(payload.pause_conflicting_radiance, true);
assert.equal(payload.keep_gpus_on_failure, false);

// 3. Step 4 submit guard blocks locked Radiance conflicts and disk errors.
const lockedRes = rc.canSubmitStep4(
    { runCalibration: true, gpus: [0], recipeText: 'blk.*.w gptq codes=i4 calib=$CALIB' },
    { gpu_conflicts: { has_locked_radiance: true } }
);
assert.equal(lockedRes.ok, false);
assert.match(lockedRes.reason, /locked/i);

// A recipe without calib= records no calibration, so it needs no GPU for one.
for (const [recipeText, runs] of [
    ['blk.*.w gptq codes=i4 calib=$CALIB', true],
    ['# gptq calib=$CALIB is not needed\nblk.*.w rtn codes=i4 # no calib=', false],
]) {
    const st = { runCalibration: true, gpus: [], recipeText, target: { tp: 1 } };
    assert.equal(rc.canSubmitStep4(st, {}).ok, !runs, recipeText);
    assert.equal(rc.buildJobPayload(st).run_calibration, runs, recipeText);
    assert.deepEqual([rc.buildJobPayload(st).corpus_id, rc.buildJobPayload(st).kld_corpus_id], ['general', 'score']);
}

const diskErrRes = rc.canSubmitStep4(
    { runCalibration: false, recipeText: 'blk.*.w rtn codes=i4' },
    { disk_error: 'not enough free disk space' }
);
assert.equal(diskErrRes.ok, false);

const cpuOK = rc.canSubmitStep4(
    { runCalibration: false, runKLD: false, gpus: [], recipeText: 'blk.*.w rtn codes=i4' },
    { gpu_conflicts: { has_locked_radiance: true } }
);
assert.equal(cpuOK.ok, true, 'CPU-only job does not need GPUs even if Radiance is locked');

// 4. Assistant 202 restoring -> poll /assistant/readiness -> retry 200.
(async () => {
    let postCalls = 0;
    let pollCalls = 0;
    const restoringNotes = [];
    const fakeFetch = async (url, opts) => {
        if (url.startsWith('/api/radiance/convert/assistant/readiness')) {
            pollCalls++;
            return {
                ok: true,
                status: 200,
                json: async () => ({ status: pollCalls >= 2 ? 'ready' : 'restoring', instance: 'main-tp4' }),
            };
        }
        postCalls++;
        if (postCalls === 1) {
            return {
                ok: false,
                status: 202,
                json: async () => ({ status: 'restoring', instance: 'main-tp4', reason: 'Restoring Radiance instance main-tp4...' }),
            };
        }
        return {
            ok: true,
            status: 200,
            json: async () => ({ summary: 'OOM on layer 30', suggested_fixes: [] }),
        };
    };

    const result = await rc.callAssistantWithRestorePoll(
        fakeFetch,
        '/api/radiance/convert/assistant/diagnose',
        { model: 'radiance:main-tp4:glm5', job_id: 'conv-1' },
        (inst, msg) => restoringNotes.push(inst + ':' + msg),
        async () => {}
    );
    assert.equal(result.summary, 'OOM on layer 30');
    assert.equal(postCalls, 2);
    assert.equal(pollCalls, 2);
    assert.ok(restoringNotes.length >= 1);

    // 5. README polish with assistant_model also polls readiness using assistant_model.
    let queriedReadinessURL = '';
    let polishCalls = 0;
    const fakePolishFetch = async (url) => {
        if (url.startsWith('/api/radiance/convert/assistant/readiness')) {
            queriedReadinessURL = url;
            return { ok: true, status: 200, json: async () => ({ status: 'ready', instance: 'main-tp4' }) };
        }
        polishCalls++;
        if (polishCalls === 1) {
            return { ok: false, status: 202, json: async () => ({ status: 'restoring', instance: 'main-tp4' }) };
        }
        return { ok: true, status: 200, json: async () => ({ markdown: '# Polished Card\n' }) };
    };
    const polishRes = await rc.callAssistantWithRestorePoll(
        fakePolishFetch,
        '/api/radiance/convert/jobs/conv-1/readme',
        { repo_id: 'alice/model-rad', polish: true, assistant_model: 'radiance:main-tp4:glm5', draft: '# Draft' },
        null,
        async () => {}
    );
    assert.equal(polishRes.markdown, '# Polished Card\n');
    assert.ok(queriedReadinessURL.includes(encodeURIComponent('radiance:main-tp4:glm5')));

    // 6. defaultWizardGPUs defaults to all detected GPUs, and applyAdviceToState applies
    // assistant recipe, calibration, KLD, context, KV dtype, and recommended_calib_gpus.
    const allGPUs = rc.defaultWizardGPUs([
        { label: '1x R9700', gpu_indices: [0] },
        { label: '2x R9700', gpu_indices: [0, 1] },
        { label: '4x R9700', gpu_indices: [0, 1, 2, 3] },
    ]);
    assert.deepEqual(allGPUs, [0, 1, 2, 3]);

    const wizState = {
        target: { tp: 1, vramGB: 32, ramGB: 64, ctxK: 32, kvDType: 'bf16', allowOffload: false, priority: 'balanced' },
        selectedRecipeName: '',
        selectedCandidate: null,
        recipeText: '',
        runCalibration: false,
        runKLD: false,
        stripCalib: false,
        gpus: [0, 1, 2, 3],
        allGPUs: allGPUs,
        gpusTouched: false,
    };
    const candList = [
        { recipe: { name: 'gemma4-iq4r.recipe', content: 'blk.*.w gptq codes=i4 calib=$CALIB\n' }, host_pool_mib: 0 },
    ];
    const applyRes = rc.applyAdviceToState(wizState, {
        recommended_recipe: 'gemma4-iq4r.recipe',
        recommend_calibration: true,
        recommend_kld: true,
        recommend_strip_calib: false,
        recommended_context_k: 128,
        recommended_kv_dtype: 'i8',
        recommended_calib_gpus: 2,
    }, candList, allGPUs);
    assert.equal(wizState.selectedRecipeName, 'gemma4-iq4r.recipe');
    assert.equal(wizState.pickedRecipe, 'gemma4-iq4r.recipe');
    assert.equal(wizState.runCalibration, true);
    assert.equal(wizState.runKLD, true);
    assert.equal(wizState.target.ctxK, 128);
    assert.equal(wizState.target.kvDType, 'i8');
    assert.deepEqual(wizState.gpus, [0, 1]);
    assert.equal(wizState.gpusTouched, true);
    assert.equal(applyRes.needsReinspect, true);

    // 7. GPU convert auto-detection for trellis/GPTQ recipes.
    assert.equal(rc.recipeBenefitsFromGPUConvert('blk.*.w gptq codes=u4 tcq=16 calib=$CALIB', false), true);
    assert.equal(rc.recipeBenefitsFromGPUConvert('blk.*.w gptq codes=u4 tcq=16 calib=$CALIB', true), false);
    assert.equal(rc.recipeBenefitsFromGPUConvert('blk.*.w rtn codes=i8 group=128', false), false);

    // 8. A draft model is optional: rad-convert accepts a recipe with rules
    // for one also without it.
    const dfMissing = rc.canSubmitStep4(
        { runCalibration: false, runKLD: false, recipeText: 'dflash.fc.weight rtn codes=i8', selectedCandidate: { recipe: { needs_draft_model: true } }, draftKind: 'hf_repo', draftRepo: '' },
        {}
    );
    assert.deepEqual(dfMissing, { ok: true, reason: '' });

    const dfPayload = rc.buildJobPayload({
        image: 'stilldeadcode/radiance:2.13.0',
        sourceKind: 'hf_repo',
        sourceRepo: 'Qwen/Qwen4-35B-A3B',
        draftKind: 'hf_repo',
        draftRepo: 'RadixArk/Qwen4-35B-A3B-Dflash2',
        extraSetFlags: ['quantization_config.quant_method=compressed-tensors'],
        target: { tp: 2, vramGB: 32, ramGB: 64, ctxK: 1024, kvDType: 'i8', allowOffload: false, priority: 'balanced' },
        recipeText: 'dflash.fc.weight rtn codes=i8\n',
        outputSlug: 'qwen4-df2',
        outputFilename: 'qwen4-df2.rad',
    });
    assert.deepEqual(dfPayload.draft_source, { kind: 'hf_repo', repo: 'RadixArk/Qwen4-35B-A3B-Dflash2' });
    assert.deepEqual(dfPayload.extra_set_flags, ['quantization_config.quant_method=compressed-tensors']);

    // 9. Publish progress formatting (indeterminate startup vs active Xet transfer with speed/elapsed).
    const pubInit = rc.formatPublishProgress({
        status: 'uploading',
        started_at: '2026-12-24T04:00:00Z',
        progress: { stage: 'uploading (xet)', file: 'big.rad', bytes_sent: 0, bytes_total: 58538763610, percent: 1 },
    }, Date.parse('2026-12-24T04:01:05Z'));
    assert.equal(pubInit.indeterminate, true);
    assert.equal(pubInit.elapsed, '1m 5s');
    assert.match(pubInit.title, /Xet/);

    const pubMid = rc.formatPublishProgress({
        status: 'uploading',
        started_at: '2026-12-24T04:00:00Z',
        progress: { stage: 'uploading (xet)', file: 'big.rad', bytes_sent: 29269381805, bytes_total: 58538763610, percent: 50, detail: 'Uploaded 27.3 GiB / 54.5 GiB · 48.2 MB/s' },
    }, Date.parse('2026-12-24T04:05:10Z'));
    assert.equal(pubMid.indeterminate, false);
    assert.equal(pubMid.percent, 50);
    assert.equal(pubMid.elapsed, '5m 10s');
    assert.match(pubMid.detail, /48\.2 MB\/s/);

    await testWizard();
    await testDiscover();
    await testRecipeChoice();
    await testStartJob();
    await testWatchLogs();
    await testDiagnose();
    await testPublish();
    await testHandoff();
    console.log('ALL PASS');
})().catch(err => {
    console.error(err);
    process.exit(1);
});

async function testWizard() {
    // Lookups that work fill the lists. The tag warning shows, and the
    // default image is on offer when there are no tags.
    reset();
    const api = '/api/radiance/convert/';
    routes = {
        ['GET ' + api + 'images']: reply(200, { images: null, warning: 'Docker Hub: timeout' }),
        ['GET ' + api + 'sources']: reply(200, { checkpoints: null, rad_files: [{ Path: 'local--a/a.rad' }] }),
        ['GET ' + api + 'calibrations']: reply(200, { calibrations: [{ id: 'c1', name: 'Cal', source_key: 'k', complete: true }, { id: 'c2', name: 'Part' }] }),
        ['GET ' + api + 'corpora']: reply(200, { corpora: [{ id: 'starter', name: 'Starter', lines: 48, bytes: 6000 }, { id: 'score', name: 'Score', lines: 30, bytes: 60000 }, { id: 'general', name: 'General', lines: 90, bytes: 400000 }] }),
        ['GET ' + api + 'assistant/models']: reply(200, { models: [{ ref: 'default', engine: 'Helper', label: 'Default', readiness: 'loads on use' }] }),
    };
    await rc.openWizard();
    assert.ok(wizard.getAttribute('open') !== null);
    assert.deepEqual($('cw-image-select').children.map(o => o.value), ['stilldeadcode/radiance:latest']);
    assert.match($('cw-image-warning').textContent, /Docker Hub: timeout/);
    assert.equal($('cw-image-warning').hidden, false);
    assert.deepEqual(optionTexts('cw-local-checkpoint'), ['(No local checkpoint folders found)']);
    assert.deepEqual(optionTexts('cw-reuse-rad'), ['None (full conversion)', 'local--a/a.rad']);
    assert.deepEqual(optionTexts('cw-saved-calib'), ['Record new calibration', 'Cal (k)']);
    assert.equal(noticeText(), '');

    // Each text has its own default, wherever it is in the list.
    assert.equal($('cw-corpus-select').value, 'general');
    assert.equal($('cw-kld-corpus-select').value, 'score');
    assert.equal($('cw-corpus-hint').hidden, true);

    // The wizard says when a corpus has too little text to calibrate with.
    $('cw-corpus-select').value = 'starter';
    rc.updateCorpusHint();
    assert.equal($('cw-corpus-hint').hidden, false);
    assert.match($('cw-corpus-hint').textContent, /about 1,500 tokens/);
    $('cw-corpus-select').value = 'general';
    rc.updateCorpusHint();
    assert.equal($('cw-corpus-hint').hidden, true);

    // A failed lookup shows the server's message in the dialog. Its list
    // says that it failed, and the other lists still load.
    routes['GET ' + api + 'sources'] = reply(500, { error: 'cannot read the rad folder' });
    await rc.openWizard();
    assert.equal(noticeText(), 'Could not load the local checkpoints: cannot read the rad folder');
    assert.ok(wizard.contains(notice()), 'the notice is behind the dialog');
    assert.deepEqual(optionTexts('cw-local-checkpoint'), ['(Could not load this list)']);
    assert.deepEqual(optionTexts('cw-reuse-rad'), ['None (full conversion)', '(Could not load this list)']);
    assert.deepEqual($('cw-reuse-rad').children.map(o => o.disabled), [false, true]);
    assert.equal($('cw-saved-calib').children.length, 2);

    // Without a server, the lists keep the built-in defaults, and the next
    // time the wizard opens the old message is gone.
    const working = routes;
    routes = {};
    await rc.openWizard();
    assert.match(noticeText(), /the server could not be reached/);
    assert.equal($('cw-corpus-select').children[0].value, 'general');
    assert.equal($('cw-kld-corpus-select').children[0].value, 'score');
    assert.deepEqual(optionTexts('cw-assistant-model'), ['(Could not load this list)']);
    routes = Object.assign(working, { ['GET ' + api + 'sources']: reply(200, {}) });
    await rc.openWizard();
    assert.equal(noticeText(), '');

    // An image that could not be probed is not "supported".
    const inspected = { model_spec: { model_type: 'qwen4' }, fit_plan: { feasible: true, summary: 'Fits', candidates: [] }, image_info: {} };
    routes['POST ' + api + 'inspect'] = reply(200, Object.assign({ probe_warning: 'pull <failed>' }, inspected));
    await rc.inspectSource();
    for (const id of ['cw-model-summary', 'cw-feasibility-banner']) {
        assert.match($(id).innerHTML, /unknown: pull &lt;failed&gt;/, id);
    }
    assert.doesNotMatch($('cw-model-summary').innerHTML, /Architecture supported/);
    routes['POST ' + api + 'inspect'] = reply(200, inspected);
    await rc.inspectSource();
    assert.match($('cw-model-summary').innerHTML, /was not checked/);
    routes['POST ' + api + 'inspect'] = reply(200, Object.assign({}, inspected, { image_info: { architectures: ['qwen4'] } }));
    await rc.inspectSource();
    assert.match($('cw-model-summary').innerHTML, /Architecture supported/);

    routes['POST ' + api + 'inspect'] = reply(502, { error: 'no such repo' });
    assert.equal(await rc.inspectSource(), null);
    assert.equal(noticeText(), 'Could not inspect the model: no such repo');
    assert.equal($('cw-inspect-status').textContent, '');

    // Step 3 to 4: a check that fails stays on step 3 and shows why.
    routes['POST ' + api + 'inspect'] = reply(200, inspected);
    await rc.nextStep();
    await rc.nextStep();
    assert.equal($('cw-step-label').textContent, 'Step 3 of 4');
    routes['POST ' + api + 'inspect'] = reply(400, { error: 'custom recipe: line 2' });
    await rc.nextStep();
    assert.equal($('cw-step-label').textContent, 'Step 3 of 4');
    assert.equal(noticeText(), 'Could not inspect the model: custom recipe: line 2');

    // Step 4 says why the job cannot start, what else uses the GPUs, and
    // that the free disk space is unknown.
    $('cw-advanced-toggle').checked = true;
    $('cw-recipe-text').value = 'a rtn';
    $('cw-run-kld').checked = true;
    const review = (disk, extra) => reply(200, Object.assign({}, inspected, {
        presets: [{ label: '1x', gpu_indices: [0], target: { tp: 1, vram_per_gpu_mib: 32768, host_ram_budget_mib: 65536 } }],
        disk, gpu_conflicts: { blocking_occupants: ['GPU 0: <ming> image model'] } }, extra));
    routes['POST ' + api + 'inspect'] = review({ models_avail_bytes: -1, data_avail_bytes: 5 }, { disk_error: '' });
    await rc.nextStep();
    assert.equal($('cw-step-label').textContent, 'Step 4 of 4');
    assert.match($('cw-disk-summary').innerHTML, /unknown/);
    assert.equal($('cw-blocked-box').hidden, false);
    assert.match($('cw-blocked-list').innerHTML, /GPU 0: &lt;ming&gt; image model/);
    assert.equal($('cw-error').hidden, true);
    rc.prevStep();
    $('cw-run-kld').checked = false;
    routes['POST ' + api + 'inspect'] = review({ models_avail_bytes: 2 ** 30 }, { disk_error: 'not enough space' });
    await rc.nextStep();
    assert.equal($('cw-blocked-box').hidden, true, 'a job without GPU stages shows what uses the GPUs');
    assert.equal($('cw-error').textContent, 'not enough space');
    assert.equal($('cw-error').hidden, false);
    assert.equal($('cw-start-btn').disabled, true);

    // The model browser shows the probe warning too.
    routes['GET ' + api + 'discover'] = reply(200, { recipe_models: null, hf_results: null, probe_warning: 'pull failed' });
    await rc.searchDiscover();
    assert.match($('cw-discover-archs').textContent, /unknown: pull failed/);
    assert.match($('cw-discover-list').innerHTML, /The recipes of this image are unknown\. Search Hugging Face above\./);
    routes['GET ' + api + 'discover'] = reply(500, { error: 'down' });
    await rc.searchDiscover();
    assert.equal(noticeText(), 'Could not load the compatible models: down');
    assert.match($('cw-discover-list').innerHTML, /did not load/);

    // A message from the last time does not show when the wizard opens again.
    wizard.close();
    await rc.openWizard();
    assert.equal(noticeText(), '');
    wizard.close();
}

// The recipe that the user picks or writes stays in use until the job
// starts, with the other choices of step 3. Each step checks the model again.
// The browser lists the models that the image's recipes name, then the
// results of a search.
async function testDiscover() {
    reset();
    const api = '/api/radiance/convert/';
    const list = $('cw-discover-list');
    const rows = () => list.children.map(row => row.innerHTML);
    const names = () => rows().map(html => html.match(/>([^<>]*) ↗</)[1]);
    const qwen = { repo: 'Qwen/Qwen4-35B-A3B', needs_calib: true, suggested_recipe: 'qwen4-35b-a3b-iqr-v4.recipe', supported: true, source: 'image_recipe', summary: '<b>calibrated</b>' };
    const lfm = { repo: 'LiquidAI/LFM3-1.7B', needs_calib: false, suggested_recipe: 'lfm3-1.7b-iq8r.recipe', supported: true, source: 'image_recipe' };
    const answer = (recipe_models, hf_results, more) => {
        routes['GET ' + api + 'discover'] = reply(200, Object.assign({ supported_archs: ['lfm3', 'qwen4'], recipe_models, hf_results }, more));
    };

    answer([qwen, lfm], null);
    $('cw-discover-panel').hidden = true;
    await rc.toggleDiscover();
    assert.equal($('cw-discover-panel').hidden, false);
    assert.deepEqual(names(), [qwen.repo, lfm.repo]);
    assert.match(rows()[0], />GPTQ calib · qwen4-35b-a3b-iqr-v4\.recipe</);
    assert.match(rows()[0], /&lt;b&gt;calibrated/);
    assert.match(rows()[1], />Fast RTN · lfm3-1\.7b-iq8r\.recipe</);
    assert.doesNotMatch(rows().join(), /undefined|tp≥/);

    // A search adds results, without the models that are there already.
    answer([qwen], [
        { repo: 'qwen/qwen4-35b-a3b', supported: true, source: 'huggingface', downloads: 9 },
        { repo: 'someone/qwen4-tune', supported: true, source: 'huggingface', downloads: 1200, gated: true },
        { repo: 'someone/phi', supported: false, source: 'huggingface' },
    ]);
    $('cw-discover-q').value = ' qwen4 ';
    rc.filterDiscover('rtn');
    await rc.searchDiscover();
    assert.deepEqual(names(), [qwen.repo, 'someone/qwen4-tune', 'someone/phi'], 'a search keeps the filter of before');
    assert.match(rows()[1], /1,200 dl · gated/);
    assert.match(rows()[2], /unverified arch/);
    rc.filterDiscover('calib');
    assert.deepEqual(names(), [qwen.repo]);
    rc.filterDiscover('rtn');
    assert.match(list.innerHTML, /No matching models found/);
    rc.filterDiscover('all');
    assert.equal(names().length, 3);

    // Nothing to show: only without a search is it about the recipes.
    answer(null, null);
    await rc.searchDiscover();
    assert.match(list.innerHTML, /No matching models found/);
    $('cw-discover-q').value = '';
    await rc.searchDiscover();
    assert.match(list.innerHTML, /The recipes of this image name no models\. Search Hugging Face above\./);
    answer([lfm], null);
    await rc.searchDiscover();
    rc.filterDiscover('calib');
    assert.match(list.innerHTML, /No matching models found/);
    rc.filterDiscover('all');

    // Use fills in the repository and checks it.
    routes['POST ' + api + 'inspect'] = reply(500, { error: 'not in this test' });
    list.children[0].querySelector('button').onclick();
    await settle();
    assert.equal($('cw-hf-repo').value, lfm.repo);
    assert.equal($('cw-discover-panel').hidden, true);
    assert.equal(sent('POST ' + api + 'inspect').length, 1);
    $('cw-hf-repo').value = '';
}

async function testRecipeChoice() {
    reset();
    const api = '/api/radiance/convert/';
    const recipe = (name, content, extra) => ({
        arch_matched: true, verdict: 'fits_vram',
        recipe: Object.assign({ name, content, quant_family: 'IQ4R', needs_calib: content.includes('calib=') }, extra),
    });
    // The server's plan: a custom recipe is in the list, but not first.
    let listed = ['a', 'b', 'c'].map(n => recipe(n + '.recipe', n + '.* gptq calib=$CALIB\n'));
    // Without a recipe for the model in the image, the plan has generic
    // recipes, but not next to a custom one.
    let generic = false;
    routes = Object.fromEntries(['images', 'sources', 'calibrations', 'corpora', 'assistant/models'].map(p => ['GET ' + api + p, reply(200, {})]));
    routes['POST ' + api + 'inspect'] = body => {
        if (body.custom_recipe_text.includes('bad')) return reply(400, { error: 'custom recipe: line 1' });
        const custom = body.custom_recipe_text ? [recipe('custom.recipe', body.custom_recipe_text)] : [];
        return reply(200, { model_spec: {}, image_info: {}, disk: { models_avail_bytes: 2 ** 40, data_avail_bytes: 2 ** 40 },
            fit_plan: { feasible: true, candidates: (generic && custom.length ? custom : listed.concat(custom)).map(c => Object.assign({ host_pool_mib: body.target.tp }, c)) } });
    };
    routes['POST ' + JOBS] = reply(200, { id: 'conv-9' });
    const step = () => $('cw-step-label').textContent;
    const radios = () => $('cw-recipe-cards').children.map(c => c.children[0]);
    const picked = () => radios().findIndex(r => r.checked);
    const pick = i => { radios().forEach((r, j) => { r.checked = i === j; }); radios()[i].onchange(); };
    const lastCustom = () => sent('POST ' + api + 'inspect').at(-1).body.custom_recipe_text;
    const open = async repo => {
        $('cw-advanced-toggle').checked = false;
        await rc.openWizard();
        $('cw-hf-repo').value = repo;
        for (let i = 0; i < 2; i++) await rc.nextStep();
        assert.equal(step(), 'Step 3 of 4');
    };
    const startJob = async () => {
        await rc.startJob();
        assert.equal(noticeText(), '');
        return sent('POST ' + JOBS).at(-1).body;
    };

    // The best match is selected with its defaults. The third recipe and a
    // changed checkbox go to step 4 and into the job.
    await open('org/m');
    assert.equal(picked(), 0);
    assert.equal($('cw-run-calib').checked, true);
    pick(2);
    $('cw-run-calib').checked = false;
    await rc.nextStep();
    assert.equal(step(), 'Step 4 of 4');
    assert.equal(picked(), 2);
    let job = await startJob();
    assert.equal(job.recipe_name, 'c.recipe');
    assert.equal(job.recipe_text, 'c.* gptq calib=$CALIB\n');
    assert.equal(job.run_calibration, false);

    // Step 4 lists what will run. A recipe with rules for a drafter runs
    // without one, and says so.
    const stages = async (r, before) => {
        listed = [r];
        await open('org/stages');
        if (before) before();
        await rc.nextStep();
        assert.equal(step(), 'Step 4 of 4');
        const html = $('cw-review-summary').innerHTML;
        wizard.close();
        return html;
    };
    const all = listed;
    assert.match(await stages(recipe('x.recipe', 'x.* gptq calib=$CALIB\n')), /<li>Hessian calibration on GPU/);
    // Radiance runs one text per pass, so two texts take two passes.
    const withKLD = async corpus => {
        const html = await stages(recipe('x.recipe', 'x.* gptq calib=$CALIB\n'), () => {
            $('cw-run-kld').checked = true;
            $('cw-kld-corpus-select').value = corpus;
        });
        $('cw-run-kld').checked = false;
        return html;
    };
    assert.match(await withKLD('score'), /<li>Hessian calibration on GPU.*<li>KLD reference recording on GPU/);
    assert.match(await withKLD('general'), /<li>Hessian calibration \+ KLD reference in one pass/);
    assert.match(await stages(recipe('x.recipe', 'x.* gptq calib=$CALIB\n'), () => { $('cw-strip-calib').checked = true; }), /x\.recipe without calibration/);
    $('cw-strip-calib').checked = false;
    assert.doesNotMatch(await stages(recipe('x.recipe', 'x.* rtn\n'), () => { $('cw-run-calib').checked = true; }), /calibration/);
    assert.match(await stages(recipe('x.recipe', 'x.* rtn\n', { needs_draft_model: true })), /will have no drafter/);
    assert.equal($('cw-start-btn').disabled, false);

    // A card says in words how the recipe fits and what it needs first.
    await stages(recipe('x.recipe', 'x.* rtn\n', { prep_tool: 'tools/<prep>.py' }));
    const card = $('cw-recipe-cards').children[0].children[1].innerHTML;
    assert.match(card, /fits in VRAM · no calibration/);
    assert.match(card, /tools\/&lt;prep&gt;\.py/);
    listed = all;

    // Back to step 2 and forward again keeps it too.
    await open('org/m');
    assert.equal(picked(), 0, 'the choice of the last job is still there');
    pick(1);
    rc.prevStep();
    await rc.nextStep();
    assert.equal(picked(), 1);

    // A recipe further down than the cards go stays in view. One that is
    // gone gives way to the best match, and the banner says so.
    const few = listed;
    listed = ['d', 'e', 'f', 'g', 'h', 'i'].map(n => recipe(n + '.recipe', n + '.* rtn\n')).concat(few);
    await rc.inspectSource();
    assert.equal(radios().length, 7);
    assert.equal(picked(), 6);
    assert.match($('cw-recipe-cards').children[6].children[1].innerHTML, /b\.recipe/);
    listed = [few[0], few[2]];
    await rc.inspectSource();
    assert.equal(picked(), 0);
    assert.match($('cw-feasibility-banner').innerHTML, /b\.recipe is not available/);
    await rc.inspectSource();
    assert.doesNotMatch($('cw-feasibility-banner').innerHTML, /not available/);
    listed = few;
    await rc.inspectSource();

    // Another model starts with its own best match.
    pick(2);
    $('cw-hf-repo').value = 'org/other';
    await rc.inspectSource();
    assert.equal(picked(), 0);

    // The user's own text goes to the check and into the job.
    await open('org/m');
    $('cw-run-calib').checked = false;
    $('cw-advanced-toggle').checked = true;
    $('cw-recipe-text').value = 'mine.* rtn\n';
    await rc.nextStep();
    assert.equal(step(), 'Step 4 of 4');
    assert.equal(lastCustom(), 'mine.* rtn\n');
    assert.equal(picked(), 3);
    assert.equal($('cw-recipe-text').value, 'mine.* rtn\n');
    job = await startJob();
    assert.equal(job.recipe_name, 'custom.recipe');
    assert.equal(job.recipe_text, 'mine.* rtn\n');
    assert.equal(job.run_calibration, false);

    // "Re-check fit" keeps the text, and sets the options that it needs.
    await open('org/m');
    $('cw-run-calib').checked = false;
    $('cw-advanced-toggle').checked = true;
    $('cw-recipe-text').value = 'mine.* gptq calib=$CALIB\n';
    await rc.recheckCustomRecipe();
    assert.equal(picked(), 3);
    assert.equal($('cw-recipe-text').value, 'mine.* gptq calib=$CALIB\n');
    assert.equal($('cw-run-calib').checked, true);

    // Without Advanced a recipe of the list is in use. The text comes back
    // with Advanced.
    $('cw-advanced-toggle').checked = false;
    rc.toggleAdvanced();
    assert.equal(picked(), 0);
    await rc.nextStep();
    assert.equal(lastCustom(), '');
    assert.equal((await startJob()).recipe_name, 'a.recipe');
    $('cw-advanced-toggle').checked = true;
    rc.prevStep();
    await rc.nextStep();
    assert.equal((await startJob()).recipe_text, 'mine.* gptq calib=$CALIB\n');

    // The same when the last check had only the user's text: the list comes
    // back with the recipe that the user picked in it.
    await open('org/m');
    generic = true;
    pick(1);
    $('cw-advanced-toggle').checked = true;
    $('cw-recipe-text').value = 'mine.* rtn\n';
    await rc.recheckCustomRecipe();
    assert.equal(radios().length, 1);
    $('cw-advanced-toggle').checked = false;
    await rc.toggleAdvanced();
    assert.equal(radios().length, 3);
    assert.equal(picked(), 1);
    assert.doesNotMatch($('cw-feasibility-banner').innerHTML, /not available/);
    assert.equal($('cw-recipe-text').value, 'mine.* rtn\n');
    await rc.nextStep();
    assert.equal((await startJob()).recipe_name, 'b.recipe');
    generic = false;

    // A text that the server refuses does not block the steps before it.
    await open('org/m');
    $('cw-advanced-toggle').checked = true;
    $('cw-recipe-text').value = 'bad';
    await rc.nextStep();
    assert.equal(step(), 'Step 3 of 4');
    assert.match(noticeText(), /line 1/);
    rc.prevStep();
    await rc.nextStep();
    assert.equal(step(), 'Step 3 of 4');
    assert.equal(lastCustom(), '');
    assert.equal($('cw-recipe-text').value, 'bad');
    await rc.nextStep();
    assert.equal(step(), 'Step 3 of 4', 'a refused recipe went to step 4');

    // The assistant's choices stay as well: a recipe of the list, and one
    // of its own.
    await open('org/m');
    routes['POST ' + api + 'assistant/advise'] = reply(200, { summary: 's', recommended_recipe: 'b.recipe', recommend_calibration: false, recommended_context_k: 128 });
    await rc.askAssistant('explain');
    await rc.applyAssistantAdvice();
    assert.equal(picked(), 1);
    await rc.nextStep();
    job = await startJob();
    assert.equal(job.recipe_name, 'b.recipe');
    assert.equal(job.run_calibration, false);
    // It can also recommend the text that the user wrote.
    await open('org/m');
    $('cw-advanced-toggle').checked = true;
    $('cw-recipe-text').value = 'mine.* rtn\n';
    await rc.recheckCustomRecipe();
    routes['POST ' + api + 'assistant/advise'] = reply(200, { summary: 's', recommended_recipe: 'custom.recipe', recommend_calibration: false });
    await rc.askAssistant('explain');
    await rc.applyAssistantAdvice();
    assert.equal(picked(), 3);
    await rc.nextStep();
    assert.equal(lastCustom(), 'mine.* rtn\n');
    job = await startJob();
    assert.equal(job.recipe_name, 'custom.recipe');
    assert.equal(job.recipe_text, 'mine.* rtn\n');
    await open('org/m');
    const text = 'theirs.* gptq calib=$CALIB\n';
    routes['POST ' + api + 'assistant/advise'] = reply(200, { summary: 's', custom_recipe_text: text, recommend_calibration: true, recommended_context_k: 128,
        verified_fit: Object.assign({ host_pool_mib: 7 }, recipe('assistant-custom.recipe', text)) });
    await rc.askAssistant('draft_recipe');
    await rc.applyAssistantAdvice();
    assert.equal($('cw-advanced-toggle').checked, true);
    assert.equal(radios().length, 4, 'the proposal is there twice');
    assert.equal(picked(), 3);
    await rc.nextStep();
    assert.equal(lastCustom(), text);
    job = await startJob();
    assert.equal(job.recipe_name, 'assistant-custom.recipe');
    assert.equal(job.recipe_text, text);
    assert.equal(job.run_calibration, true);
    assert.equal(job.planned_host_pool_mib, 1, 'the numbers are from before the last check');
    $('cw-advanced-toggle').checked = false;

    // The suggested output names follow the recipe and the model, so that a
    // job does not replace the file of another one.
    const names = () => [$('cw-output-slug').value, $('cw-output-filename').value];
    listed = [recipe('a.recipe', 'a.* rtn\n', { quant_family: 'W4A8' }), recipe('b.recipe', 'b.* rtn\n')];
    await open('org/m');
    await rc.nextStep();
    assert.deepEqual(names(), ['org-m', 'org-m-w4a8.rad']);
    rc.prevStep();
    pick(1);
    await rc.nextStep();
    assert.deepEqual(names(), ['org-m', 'org-m-iq4r.rad']);
    job = await startJob();
    assert.deepEqual([job.output_slug, job.output_filename], ['org-m', 'org-m-iq4r.rad']);
    await open('org/other');
    await rc.nextStep();
    assert.deepEqual(names(), ['org-other', 'org-other-w4a8.rad']);

    // A name that the user typed stays when the recipe changes. A folder
    // that they typed is in the suggested file name.
    $('cw-output-slug').value = 'My folder';
    rc.prevStep();
    await rc.nextStep();
    assert.deepEqual(names(), ['My folder', 'my-folder-w4a8.rad']);
    $('cw-output-filename').value = 'mine.rad';
    rc.prevStep();
    pick(1);
    await rc.nextStep();
    assert.deepEqual(names(), ['My folder', 'mine.rad']);

    // It does not stay for another model in the same wizard.
    for (let i = 0; i < 3; i++) rc.prevStep();
    $('cw-hf-repo').value = 'org/m';
    for (let i = 0; i < 3; i++) await rc.nextStep();
    assert.deepEqual(names(), ['org-m', 'org-m-w4a8.rad']);

    // A local checkpoint gives its own name, not the one of a repository
    // that is still in the other field.
    const kind = add(wizard, 'kind', 'input');
    Object.assign(kind, { value: 'local_checkpoint', checked: true });
    kind.setAttribute('name', 'cw-source-kind');
    $('cw-local-checkpoint').value = 'my-tiny';
    for (let i = 0; i < 3; i++) rc.prevStep();
    for (let i = 0; i < 3; i++) await rc.nextStep();
    kind.remove();
    assert.deepEqual(names(), ['my-tiny', 'my-tiny-w4a8.rad']);
    wizard.close();
}

async function testStartJob() {
    // A refused job keeps the wizard open, says why, and gives the button back.
    reset();
    wizard.showModal();
    routes['POST ' + JOBS] = reply(409, { error: 'GPU 0 is held by a locked instance' });
    await rc.startJob();
    assert.equal(noticeText(), 'Could not start the conversion: GPU 0 is held by a locked instance');
    assert.ok(wizard.getAttribute('open') !== null);
    assert.equal($('cw-start-btn').disabled, false);
    assert.equal(sources.length, 0);

    // A job that starts closes the wizard and shows its log.
    $('cw-output-slug').value = 'My Model';
    routes['POST ' + JOBS] = reply(201, { id: 'conv-1' });
    await rc.startJob();
    assert.equal(sent('POST ' + JOBS)[1].body.output_slug, 'my-model');
    assert.equal(wizard.getAttribute('open'), null);
    assert.deepEqual(triggered, ['convertJobsChanged']);
    assert.deepEqual(liveSources().map(s => s.url), [JOBS + '/conv-1/logs']);
    assert.equal($('convert-log-job-label').textContent, '(conv-1)');
}

async function testWatchLogs() {
    const log = () => $('convert-log-output').textContent;

    // A server that sends "done": the log ends there. Lines come with a
    // line end from the shared stream helper, and without one before it.
    reset();
    rc.watchLogs('conv-1');
    liveSources()[0].open('one\n', 'two');
    assert.equal(log(), 'one\ntwo\n');
    liveSources()[0].done();
    await settle();
    assert.equal(liveSources().length, 0);
    assert.equal(timers.length, 0, 'a finished log connects again');

    // A lost connection of a running job connects again, after a wait, and
    // the log that comes again replaces the old one.
    reset();
    routes['GET ' + JOBS + '/conv-2'] = reply(200, { status: 'running' });
    rc.watchLogs('conv-2');
    liveSources()[0].open('one');
    liveSources()[0].drop();
    await settle();
    assert.equal(liveSources().length, 0, 'it connected again without a wait');
    assert.equal(log(), 'one\n', 'the log went away while the page waits');
    await runTimers();
    liveSources()[0].open('one', 'two');
    assert.equal(log(), 'one\ntwo\n');

    // The job then ends on a server that sends no "done": one more
    // connection gets the whole log, and it is the last one.
    routes['GET ' + JOBS + '/conv-2'] = reply(200, { status: 'completed' });
    liveSources()[0].drop();
    await settle();
    await runTimers();
    liveSources()[0].open('one', 'two', 'three');
    liveSources()[0].drop();
    await settle();
    assert.equal(sources.length, 3);
    assert.equal(liveSources().length, 0);
    assert.equal(timers.length, 0, 'a finished job replays its log');
    assert.equal(log(), 'one\ntwo\nthree\n');

    // The Logs button of a finished job: one connection is enough.
    reset();
    const row = $('convert-jobs-section').appendChild(new El('tr'));
    row.setAttribute('data-job-status', 'failed');
    const logs = row.appendChild(new El('button'));
    logs.setAttribute('data-convert-logs', 'conv-3');
    click(logs);
    liveSources()[0].open('failed');
    liveSources()[0].drop();
    await settle();
    assert.equal(sources.length, 1);
    assert.equal(timers.length, 0);
    assert.equal(requests.length, 0);

    // While the server is away the page keeps trying.
    reset();
    rc.watchLogs('conv-4');
    liveSources()[0].drop();
    await settle();
    await runTimers();
    assert.equal(liveSources().length, 1);

    // A hidden tab holds no connection. Another job's log closes this one.
    doc.hidden = true;
    doc.fire('visibilitychange');
    assert.equal(liveSources().length, 0);
    doc.hidden = false;
    doc.fire('visibilitychange');
    assert.equal(liveSources().length, 1);
    rc.watchLogs('conv-5');
    assert.deepEqual(liveSources().map(s => s.url), [JOBS + '/conv-5/logs']);

    liveSources()[0].refuse();
    await settle();
    assert.equal(log(), 'There is no log for this job.');
    assert.equal(timers.length, 0);
}

async function testDiagnose() {
    // Every field of a fix is listed, also one without a label.
    assert.deepEqual(rc.fixChanges({ image: 'evil.example/x:1', strip_calib: true, gpus: [0, 1], target: null }).map(c => c.label + '=' + c.value),
        ['Container image=evil.example/x:1', 'Strip calibration (fast RTN fallback)=on', 'gpus=[0,1]']);
    assert.deepEqual(rc.fixChanges(undefined), []);

    reset();
    const image = 'registry.example.com/some/very/long/path/radiance-fork:2.13.0-rocm<b>';
    routes['GET /api/radiance/convert/assistant/models'] = reply(503, { error: 'starting' });
    await rc.openDiagnose('conv-1');
    assert.equal(noticeText(), 'Could not load the assistant models: starting');
    assert.ok(diagnose.contains(notice()));
    routes['POST /api/radiance/convert/assistant/diagnose'] = reply(200, {
        summary: 'Old image', root_cause: 'No plugin',
        suggested_fixes: [
            { title: 'Use a new image', explanation: 'It has the plugin.', patch: { image, recipe_text: 'a rtn\n' } },
            { title: 'Buy RAM', explanation: 'No patch.' },
        ],
    });
    await rc.runDiagnose();
    const cards = $('cd-result').children;
    assert.equal(cards.length, 2);
    assert.ok(cards[0].innerHTML.includes('radiance-fork:2.13.0-rocm&lt;b&gt;'), 'the image name is not shown in full');
    assert.ok(cards[0].innerHTML.includes('a rtn'), 'the recipe is not shown');
    assert.equal(cards[1].querySelector('button'), null, 'a fix without a patch has a button');

    // Apply: a refused patch, then a refused resume, keep the dialog open
    // and say why. The button works again each time.
    const apply = cards[0].querySelector('button');
    routes['PATCH ' + JOBS + '/conv-1'] = reply(400, { error: 'recipe: line 1' });
    apply.click();
    assert.equal(apply.disabled, true);
    await settle();
    assert.equal(noticeText(), 'Could not apply the fix: recipe: line 1');
    assert.equal(apply.disabled, false);
    assert.equal(sent('POST ' + JOBS + '/conv-1/resume').length, 0);
    routes['PATCH ' + JOBS + '/conv-1'] = reply(200, {});
    apply.click();
    await settle();
    assert.equal(noticeText(), 'The fix is saved, but the job did not resume: the server could not be reached.');
    assert.equal(apply.disabled, false);
    assert.ok(diagnose.getAttribute('open') !== null);
    assert.equal(sources.length, 0);
    routes['POST ' + JOBS + '/conv-1/resume'] = reply(200, {});
    apply.click();
    await settle();
    assert.deepEqual(sent('PATCH ' + JOBS + '/conv-1')[2].body, { image, recipe_text: 'a rtn\n' });
    assert.equal(noticeText(), '');
    assert.equal(diagnose.getAttribute('open'), null);
    assert.equal(liveSources()[0].url, JOBS + '/conv-1/logs');

    // An answer for one job does not show after the dialog opened for another.
    reset();
    let answer;
    routes['GET /api/radiance/convert/assistant/models'] = reply(200, { models: [] });
    routes['POST /api/radiance/convert/assistant/diagnose'] = () => new Promise(r => { answer = r; });
    await rc.openDiagnose('conv-1');
    const running = rc.runDiagnose();
    await settle();
    await rc.openDiagnose('conv-2');
    answer(reply(200, { summary: 'For conv-1', root_cause: '', suggested_fixes: [{ title: 'x', explanation: '', patch: { image } }] }));
    await running;
    assert.equal($('cd-result').children.length, 0);
    assert.equal($('cd-result').hidden, true);
    diagnose.close();

    // The Resume button in the jobs table: the log opens only if it worked.
    reset();
    const btn = $('convert-jobs-section').appendChild(new El('button'));
    btn.setAttribute('data-convert-resume', 'conv-9');
    routes['POST ' + JOBS + '/conv-9/resume'] = reply(409, { error: 'job conv-9 is running and cannot be resumed' });
    click(btn);
    await settle();
    assert.equal(noticeText(), 'Could not resume the job: job conv-9 is running and cannot be resumed');
    assert.equal(sources.length, 0);
    routes['POST ' + JOBS + '/conv-9/resume'] = reply(200, {});
    click(btn);
    await settle();
    assert.equal(noticeText(), '');
    assert.equal(liveSources()[0].url, JOBS + '/conv-9/logs');
}

async function testPublish() {
    const job = JOBS + '/conv-1';
    const status = 'GET ' + job + '/publish/status';
    const start = $('cp-start-btn');
    const cancel = $('cp-cancel-upload-btn');

    // A token that cannot publish shows its reason. The draft still loads.
    reset();
    routes = {
        [status]: reply(200, { status: 'idle' }),
        'GET /api/radiance/convert/assistant/models': reply(200, { models: [] }),
        'GET /api/radiance/convert/publish/whoami': reply(400, { error: 'the token is read-only' }),
        ['POST ' + job + '/readme']: reply(200, { markdown: '# Card' }),
    };
    await rc.openPublish('conv-1', 'demo');
    assert.equal(noticeText(), 'Could not check the Hugging Face token: the token is read-only');
    assert.ok(publish.contains(notice()));
    assert.equal($('cp-repo-id').value, 'demo-rad');
    assert.equal($('cp-readme').value, '# Card');
    routes['GET /api/radiance/convert/publish/whoami'] = reply(200, { username: 'alice' });
    routes['POST ' + job + '/readme'] = reply(500, { error: 'no recipe' });
    await rc.openPublish('conv-1', 'demo');
    assert.equal($('cp-repo-id').value, 'alice/demo-rad');
    assert.equal(noticeText(), 'Could not write the model card draft: no recipe');

    // A new repository name goes into the title of the card, but a title that
    // the user wrote stays.
    $('cp-readme').value = '---\ntags:\n---\n\n# alice/demo-rad\n\ntext';
    $('cp-repo-id').value = 'alice/other';
    rc.renameCard();
    assert.equal($('cp-readme').value, '---\ntags:\n---\n\n# alice/other\n\ntext');
    $('cp-readme').value = '# My model';
    $('cp-repo-id').value = 'alice/demo-rad';
    rc.renameCard();
    assert.equal($('cp-readme').value, '# My model');

    // The private flag goes out as the box says, on by default. A refused
    // upload says why and gives the button back.
    assert.equal($('cp-private').checked, true);
    routes['POST ' + job + '/publish'] = reply(409, { error: 'alice/demo-rad is public' });
    await rc.startPublish();
    assert.equal(sent('POST ' + job + '/publish')[0].body.private, true);
    assert.equal(sent('POST ' + job + '/publish')[0].body.repo_id, 'alice/demo-rad');
    assert.equal(noticeText(), 'Could not start the upload: alice/demo-rad is public');
    assert.equal(start.disabled, false);
    assert.equal($('cp-progress-box').hidden, true);
    assert.equal(timers.length, 0, 'a refused upload is polled');

    $('cp-private').checked = false;
    routes['POST ' + job + '/publish'] = reply(202, { status: 'uploading' });
    routes[status] = reply(200, { status: 'uploading', progress: { stage: 'uploading', percent: 40, bytes_sent: 4, bytes_total: 10 } });
    await rc.startPublish();
    await settle();
    assert.equal(sent('POST ' + job + '/publish')[1].body.private, false);
    assert.equal(noticeText(), '');
    assert.equal(start.disabled, true);
    assert.equal(cancel.hidden, false);
    assert.equal($('cp-progress-bar').value, 40);

    // One or two polls that fail are quiet. The third shows the reason, and
    // a poll that works clears it.
    const uploading = routes[status];
    routes[status] = reply(502, { error: 'bad gateway' });
    await runTimers();
    await runTimers();
    assert.equal(noticeText(), '');
    await runTimers();
    assert.equal(noticeText(), 'Could not read the upload progress: bad gateway');
    assert.equal(start.disabled, true, 'a failed poll ended the upload view');
    routes[status] = uploading;
    await runTimers();
    assert.equal(noticeText(), '');

    // Cancel: a network error shows, and the button works again.
    await rc.cancelPublish();
    assert.equal(noticeText(), 'Could not cancel the upload: the server could not be reached.');
    assert.equal(cancel.disabled, false);
    assert.equal(cancel.getAttribute('aria-busy'), null);
    routes['POST ' + job + '/publish/cancel'] = reply(200, { status: 'canceled' });
    await rc.cancelPublish();
    assert.equal(noticeText(), '');
    assert.equal(sent('POST ' + job + '/publish/cancel').length, 2);

    // The end of the upload stops the polls and shows its error.
    triggered.length = 0;
    routes[status] = reply(200, { status: 'failed', error: 'commit refused', progress: {} });
    await runTimers();
    assert.equal(timers.length, 0);
    assert.equal(start.disabled, false);
    assert.equal(cancel.hidden, true);
    assert.equal($('cp-error').textContent, 'commit refused');
    assert.equal($('cp-error').hidden, false);
    assert.deepEqual(triggered, ['convertJobsChanged']);

    // A server that restarted no longer knows the upload.
    routes[status] = reply(200, { status: 'idle' });
    await rc.pollPublishStatus('conv-1');
    assert.match($('cp-error').textContent, /no longer knows this upload/);
    assert.equal($('cp-progress-box').hidden, true);

    routes[status] = reply(200, { status: 'done', result: { repo_id: 'alice/demo-rad', repo_url: 'https://huggingface.co/alice/demo-rad' } });
    $('cp-error').hidden = true;
    await rc.pollPublishStatus('conv-1');
    assert.match($('cp-progress-text').innerHTML, /alice\/demo-rad<\/a>/);
    assert.equal($('cp-error').hidden, true);

    routes[status] = reply(200, { status: 'done', error: 'the publish record was not saved', result: { repo_id: 'a/b', repo_url: 'https://huggingface.co/a/b' } });
    await rc.pollPublishStatus('conv-1');
    assert.equal($('cp-error').textContent, 'the publish record was not saved');
    $('cp-error').hidden = true;

    // A poll that is still out when the dialog closes changes nothing.
    let answer;
    routes[status] = () => new Promise(r => { answer = r; });
    $('cp-progress-title').textContent = 'before';
    const poll = rc.pollPublishStatus('conv-1');
    await settle();
    publish.close();
    assert.equal(timers.length, 0);
    answer(reply(200, { status: 'failed', error: 'late' }));
    await poll;
    assert.equal($('cp-progress-title').textContent, 'before');
    assert.equal($('cp-error').hidden, true);
}

async function testHandoff() {
    // A failed instance list says so. It does not look like "no instances",
    // which goes on to a new instance.
    reset();
    global.location = { href: '' };
    routes['GET /api/radiance/instances'] = reply(500, { error: 'store is unreadable' });
    await rc.openHandoff('conv-1', 'a.rad', '2');
    assert.equal(noticeText(), 'Could not load the Radiance instances: store is unreadable');
    assert.equal(location.href, '');
    routes['GET /api/radiance/instances'] = reply(200, []);
    await rc.openHandoff('conv-1', 'a.rad', '2');
    assert.equal(noticeText(), '');
    assert.equal(location.href, '/server?add_radiance_convert=conv-1#radiance');
}
