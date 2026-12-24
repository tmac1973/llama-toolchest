'use strict';

const assert = require('node:assert/strict');
const rc = require('./radiance-convert.js');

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
    corpusID: 'starter',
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
assert.equal(payload.pause_conflicting_radiance, true);
assert.equal(payload.keep_gpus_on_failure, false);

// 3. Step 4 submit guard blocks locked Radiance conflicts and disk errors.
const lockedRes = rc.canSubmitStep4(
    { runCalibration: true, gpus: [0], recipeText: 'blk.*.w rtn codes=i4' },
    { gpu_conflicts: { has_locked_radiance: true } }
);
assert.equal(lockedRes.ok, false);
assert.match(lockedRes.reason, /locked/i);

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

    // 8. Draft model (--draft-model) payload and Step 4 validation.
    const dfMissing = rc.canSubmitStep4(
        { runCalibration: false, runKLD: false, recipeText: 'dflash.fc.weight rtn codes=i8', selectedCandidate: { recipe: { needs_draft_model: true } }, draftKind: 'hf_repo', draftRepo: '' },
        {}
    );
    assert.equal(dfMissing.ok, false);
    assert.match(dfMissing.reason, /--draft-model/);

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
    console.log('ALL PASS');
})().catch(err => {
    console.error(err);
    process.exit(1);
});
