(function (global) {
    'use strict';

    // As enoughCorpusTokens in internal/radconvert/calib.go.
    const ENOUGH_CORPUS_TOKENS = 65536;
    // The built-in corpora that a new job uses by default, as GeneralCorpusID
    // and ScoreCorpusID in internal/radconvert/corpus.go.
    const DEFAULT_CORPUS = 'general';
    const DEFAULT_KLD_CORPUS = 'score';

    // Pure helper functions exported for unit testing in Node (make js-test).
    function sanitizeSlug(raw) {
        return String(raw || '')
            .trim()
            .replace(/\//g, '-')
            .replace(/[^a-zA-Z0-9._ -]/g, '')
            .replace(/\s+/g, '-')
            .replace(/^[._-]+|[._-]+$/g, '')
            .toLowerCase()
            .slice(0, 80) || 'model';
    }

    // willCalibrate says whether a job records a calibration: a recipe
    // without calib= has no use for one.
    function willCalibrate(state) {
        const reads = String(state.recipeText || '').split('\n').some(l => /\bcalib=/.test(l.split('#')[0]));
        return Boolean(state.runCalibration) && reads && !state.stripCalib && !state.savedCalibID;
    }

    function hasDraftModel(state) {
        const draft = state.draftKind === 'local_checkpoint' ? state.draftLocalPath : state.draftRepo;
        return Boolean((draft || '').trim());
    }

    // verdictText is the planner's verdict in words.
    function verdictText(verdict) {
        return {
            fits_vram: 'fits in VRAM',
            fits_offload: 'fits with experts in host RAM',
            not_possible: 'does not fit',
        }[verdict] || String(verdict || 'fit unknown');
    }

    function buildJobPayload(state) {
        const tp = Math.max(1, parseInt(state.target.tp, 10) || 1);
        const vramMiB = Math.max(4, parseInt(state.target.vramGB, 10) || 32) * 1024;
        const ramMiB = Math.max(0, parseInt(state.target.ramGB, 10) || 0) * 1024;
        const ctxTokens = Math.max(4, parseInt(state.target.ctxK, 10) || 32) * 1024;
        const slug = sanitizeSlug(state.outputSlug || state.sourceRepo || state.sourceLocalPath);
        let filename = (state.outputFilename || (slug + '.rad')).trim();
        if (!filename.endsWith('.rad')) filename += '.rad';

        const payload = {
            name: filename,
            image: state.image,
            source: state.sourceKind === 'local_checkpoint'
                ? { kind: 'local_checkpoint', local_path: state.sourceLocalPath }
                : { kind: 'hf_repo', repo: state.sourceRepo },
            target: {
                tp: tp,
                vram_per_gpu_mib: vramMiB,
                host_ram_budget_mib: ramMiB,
                target_context_tokens: ctxTokens,
                kv_cache_dtype: state.target.kvDType || 'i8',
                allow_moe_offload: Boolean(state.target.allowOffload),
                priority: state.target.priority || 'balanced',
            },
            planned_host_pool_mib: state.selectedCandidate ? (state.selectedCandidate.host_pool_mib || 0) : 0,
            recipe_name: state.selectedRecipeName || '',
            recipe_text: state.recipeText || '',
            strip_calib: Boolean(state.stripCalib),
            reuse_rad_path: state.reuseRADPath || '',
            output_slug: slug,
            output_filename: filename,
            calibration_id: state.savedCalibID || '',
            corpus_id: state.corpusID || DEFAULT_CORPUS,
            kld_corpus_id: state.kldCorpusID || DEFAULT_KLD_CORPUS,
            calib_layers_override: state.calibLayersOverride || '',
            run_calibration: willCalibrate(state),
            run_kld: Boolean(state.runKLD),
            use_gpu_convert: Boolean(state.useGPUConvert),
            gpus: state.gpus || [],
            pause_conflicting_radiance: Boolean(state.pauseRadiance),
            keep_gpus_on_failure: Boolean(state.keepGPUsOnFailure),
            serve_hints: state.serveHints || null,
        };
        if (state.draftKind === 'local_checkpoint' && (state.draftLocalPath || '').trim()) {
            payload.draft_source = { kind: 'local_checkpoint', local_path: state.draftLocalPath.trim() };
        } else if ((state.draftRepo || '').trim()) {
            payload.draft_source = { kind: 'hf_repo', repo: state.draftRepo.trim() };
        }
        if (Array.isArray(state.extraSetFlags) && state.extraSetFlags.length > 0) {
            payload.extra_set_flags = state.extraSetFlags.slice();
        }
        return payload;
    }

    function canSubmitStep4(state, inspectData) {
        const needsGPU = willCalibrate(state) || Boolean(state.runKLD) || Boolean(state.useGPUConvert);
        if (inspectData && inspectData.disk_error) {
            return { ok: false, reason: inspectData.disk_error };
        }
        if (needsGPU && (!state.gpus || state.gpus.length === 0)) {
            return { ok: false, reason: 'Select at least one AMD GPU for GPU conversion, calibration, or KLD stages.' };
        }
        if (needsGPU && inspectData && inspectData.gpu_conflicts && inspectData.gpu_conflicts.has_locked_radiance) {
            return { ok: false, reason: 'A locked Radiance instance holds one of the selected GPUs. Unlock it on the Server page first.' };
        }
        if (!state.recipeText || !state.recipeText.trim()) {
            return { ok: false, reason: 'Select or enter a conversion recipe first.' };
        }
        return { ok: true, reason: '' };
    }

    async function callAssistantWithRestorePoll(fetchFn, url, payload, onRestoring, sleepFn) {
        const sleep = sleepFn || (ms => new Promise(r => setTimeout(r, ms)));
        const resp = await fetchFn(url, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(payload),
        });
        if (resp.status !== 202) {
            const data = await resp.json();
            if (!resp.ok) throw new Error(data.error || ('HTTP ' + resp.status));
            return data;
        }
        const info = await resp.json();
        if (onRestoring) onRestoring(info.instance || '', info.reason || 'Restoring Radiance instance...');
        for (let attempt = 0; attempt < 90; attempt++) {
            await sleep(2000);
            const modelRef = payload.model || payload.assistant_model || 'default';
            const rResp = await fetchFn('/api/radiance/convert/assistant/readiness?model=' + encodeURIComponent(modelRef));
            const rData = await rResp.json();
            if (rData.status === 'ready') {
                const retry = await fetchFn(url, {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify(payload),
                });
                const retryData = await retry.json();
                if (!retry.ok) throw new Error(retryData.error || ('HTTP ' + retry.status));
                return retryData;
            }
            if (rData.status !== 'restoring') {
                throw new Error(rData.reason || 'Assistant model is not ready (' + rData.status + ')');
            }
            if (onRestoring) onRestoring(rData.instance || info.instance || '', rData.reason || 'Restoring...');
        }
        throw new Error('Timed out waiting for Radiance instance to restore.');
    }

    function recipeBenefitsFromGPUConvert(recipeText, stripCalib) {
        if (stripCalib) return false;
        return /\btcq=|\bgptq\b|\bautoround\b|\bparoquant\b|\bawq\b/i.test(String(recipeText || ''));
    }

    function defaultWizardGPUs(presets) {
        const maxPreset = (presets || []).reduce((a, b) => ((b.gpu_indices || []).length > (a.gpu_indices || []).length ? b : a), { gpu_indices: [0] });
        return (maxPreset.gpu_indices && maxPreset.gpu_indices.length) ? maxPreset.gpu_indices.slice() : [0];
    }

    function applyAdviceToState(st, advice, candidates, allGPUs) {
        const applied = [];
        let needsReinspect = false;
        if (!advice) return { applied, needsReinspect };

        if (advice.custom_recipe_text && !advice.custom_recipe_error) {
            st.recipeText = st.customRecipe = advice.custom_recipe_text;
            st.selectedRecipeName = ASSISTANT_RECIPE;
            if (advice.verified_fit) st.selectedCandidate = advice.verified_fit;
            applied.push('custom recipe');
        } else if (advice.recommended_recipe && Array.isArray(candidates)) {
            const match = candidates.find(c => c.recipe && c.recipe.name === advice.recommended_recipe);
            if (match) {
                st.selectedCandidate = match;
                st.selectedRecipeName = match.recipe.name;
                chooseRecipe(st, match);
                st.recipeText = match.recipe.content || '';
                applied.push('recipe ' + match.recipe.name);
            }
        }
        if (typeof advice.recommend_calibration === 'boolean') {
            st.runCalibration = advice.recommend_calibration;
            if (advice.recommend_calibration) st.stripCalib = false;
            applied.push('calibration ' + (advice.recommend_calibration ? 'on' : 'off'));
        }
        if (typeof advice.recommend_kld === 'boolean') {
            st.runKLD = advice.recommend_kld;
            applied.push('KLD ' + (advice.recommend_kld ? 'on' : 'off'));
        }
        if (typeof advice.recommend_strip_calib === 'boolean' && !st.runCalibration) {
            st.stripCalib = advice.recommend_strip_calib;
            if (advice.recommend_strip_calib) applied.push('strip calib (RTN)');
        }
        if (advice.recommended_context_k && advice.recommended_context_k >= 4 && st.target) {
            if (st.target.ctxK !== advice.recommended_context_k) {
                st.target.ctxK = advice.recommended_context_k;
                needsReinspect = true;
            }
            applied.push('context ' + advice.recommended_context_k + 'K');
        }
        if (advice.recommended_kv_dtype && (advice.recommended_kv_dtype === 'i8' || advice.recommended_kv_dtype === 'bf16') && st.target) {
            if (st.target.kvDType !== advice.recommended_kv_dtype) {
                st.target.kvDType = advice.recommended_kv_dtype;
                needsReinspect = true;
            }
            applied.push('KV ' + advice.recommended_kv_dtype);
        }
        if (advice.recommended_calib_gpus && advice.recommended_calib_gpus >= 1 && (st.runCalibration || st.runKLD)) {
            const pool = Array.isArray(allGPUs) && allGPUs.length ? allGPUs : (Array.isArray(st.allGPUs) && st.allGPUs.length ? st.allGPUs : []);
            if (pool.length) {
                const count = Math.min(advice.recommended_calib_gpus, pool.length);
                st.gpus = pool.slice(0, count);
                st.gpusTouched = true;
                applied.push(count + ' calib GPU' + (count === 1 ? '' : 's'));
            }
        }
        return { applied, needsReinspect };
    }

    // The names of recipe text that is not from the image: text from the
    // Advanced box, and a proposal of the assistant.
    const CUSTOM_RECIPE = 'custom.recipe';
    const ASSISTANT_RECIPE = 'assistant-custom.recipe';

    const FIX_LABELS = {
        image: 'Container image',
        recipe_text: 'Recipe',
        calib_layers_override: 'Calibration layers (calib-layers)',
        strip_calib: 'Strip calibration (fast RTN fallback)',
    };

    // fixChanges lists what a suggested fix changes in the job. The assistant
    // writes the fix from log text, so the user must see all of it before
    // they apply it: a field without a label here shows under its own name.
    function fixChanges(patch) {
        return Object.keys(patch || {}).filter(key => patch[key] !== null && patch[key] !== undefined).map(key => {
            const v = patch[key];
            let value = JSON.stringify(v);
            if (typeof v === 'string') value = v;
            if (typeof v === 'boolean') value = v ? 'on' : 'off';
            return { key: key, label: FIX_LABELS[key] || key, value: value };
        });
    }

    // The wait before a lost log stream connects again.
    const LOG_RETRY_MS = 3000;

    // The image to offer when the list of image tags is empty.
    const DEFAULT_IMAGE = 'stilldeadcode/radiance:latest';

    // Browser UI controller.
    const state = {
        step: 1,
        image: '',
        sourceKind: 'hf_repo',
        sourceRepo: '',
        sourceLocalPath: '',
        draftKind: 'hf_repo',
        draftRepo: '',
        draftLocalPath: '',
        draftAutoFilled: false,
        extraSetFlags: [],
        reuseRADPath: '',
        target: { tp: 1, vramGB: 32, ramGB: 64, ctxK: 32, kvDType: 'i8', allowOffload: false, priority: 'balanced' },
        inspectData: null,
        lastAdvice: null,
        discoverData: null,
        discoverFilter: 'all',
        discoverQuery: '',
        selectedRecipeName: '',
        selectedCandidate: null,
        // What the user or the assistant chose, so that the next check of
        // the model keeps it: the name of a recipe in the list, or their own
        // recipe text. Both are '' for the best match. checkedRecipe is the
        // last text of their own that the server accepted.
        pickedRecipe: '',
        customRecipe: '',
        checkedRecipe: '',
        inspectedSource: '',
        recipeText: '',
        stripCalib: false,
        runCalibration: false,
        runKLD: false,
        useGPUConvert: false,
        savedCalibID: '',
        corpusID: DEFAULT_CORPUS,
        kldCorpusID: DEFAULT_KLD_CORPUS,
        corpora: null,
        calibLayersOverride: '',
        gpus: [],
        allGPUs: [],
        gpusTouched: false,
        pauseRadiance: true,
        keepGPUsOnFailure: false,
        outputSlug: '',
        outputFilename: '',
        suggestedNames: {},
        serveHints: null,
        diagnoseJobID: '',
        publishJobID: '',
        cardRepo: '',
        publishTimer: null,
        logStream: null,
        logJobID: '',
    };

    function byId(id) { return typeof document !== 'undefined' ? document.getElementById(id) : null; }

    // showStepError says in the wizard why a step cannot go on. A request
    // that fails shows in the shared notice (apiCall in errors.js).
    function showStepError(msg) {
        const el = byId('cw-error');
        if (!el) return;
        if (!msg) { el.hidden = true; el.textContent = ''; return; }
        el.textContent = msg;
        el.hidden = false;
    }

    function setStep(n) {
        state.step = Math.max(1, Math.min(4, n));
        for (let i = 1; i <= 4; i++) {
            const sec = byId('cw-step-' + i);
            if (sec) sec.hidden = (i !== state.step);
        }
        const lbl = byId('cw-step-label');
        if (lbl) lbl.textContent = 'Step ' + state.step + ' of 4';
        const back = byId('cw-back-btn');
        const next = byId('cw-next-btn');
        const start = byId('cw-start-btn');
        if (back) back.hidden = (state.step === 1);
        if (next) next.hidden = (state.step === 4);
        if (start) start.hidden = (state.step !== 4);
        showStepError('');
    }

    // getJSON and sendJSON make a request through the shared apiCall
    // (errors.js). When it fails, the server's message shows in the open
    // dialog that from is in, and the promise rejects, so a caller only has
    // to put its own controls back. A later success with the same from
    // clears the message: give each request its own element.
    function readJSON(what, from) {
        return resp => resp.json().catch(err => {
            global.showError(what + ': the answer of the server could not be read.', from);
            throw err;
        });
    }

    function getJSON(url, what, from) {
        return apiCall(url, undefined, what, from).then(readJSON(what, from));
    }

    function sendJSON(method, url, body, what, from) {
        const options = { method: method };
        if (body !== undefined) {
            options.headers = { 'Content-Type': 'application/json' };
            options.body = JSON.stringify(body);
        }
        return apiCall(url, options, what, from).then(readJSON(what, from));
    }

    function jobURL(jobID, rest) {
        return '/api/radiance/convert/jobs/' + encodeURIComponent(jobID) + (rest || '');
    }

    function setBusy(el, busy) {
        if (!el) return;
        el.disabled = Boolean(busy);
        if (busy) el.setAttribute('aria-busy', 'true');
        else el.removeAttribute('aria-busy');
    }

    // clearNotice hides a message left in dlg from the last time it was open.
    function clearNotice(dlg) {
        const notice = byId('error-notice');
        if (dlg && notice && dlg.contains(notice)) global.hideError();
    }

    function jobsChanged() {
        if (typeof htmx !== 'undefined') htmx.trigger(document.body, 'convertJobsChanged');
    }

    // fillSelect puts list in a select, after first (its "none" choice), if
    // it has one. A null list means that the lookup failed: the select says
    // so, because it must not look like an empty list.
    function fillSelect(id, list, toOption, first) {
        const sel = byId(id);
        if (!sel) return;
        sel.innerHTML = '';
        const add = (opt, disabled) => {
            const o = document.createElement('option');
            o.value = opt.value;
            o.textContent = opt.text;
            o.disabled = Boolean(disabled);
            sel.appendChild(o);
        };
        if (first) add(first);
        if (list) list.forEach(item => add(toOption(item)));
        else add({ value: '', text: '(Could not load this list)' }, Boolean(first));
    }

    // loadWizardLookups fills the wizard's selects. Each list loads on its
    // own, so one that fails leaves the others usable.
    async function loadWizardLookups() {
        const lookup = (path, what, selectID, fill) =>
            getJSON('/api/radiance/convert/' + path, 'Could not load the ' + what, byId(selectID)).then(fill, () => fill(null));
        const pathOption = f => ({ value: f.Path || f.path, text: f.Path || f.path });

        await Promise.all([
            lookup('images', 'Radiance images', 'cw-image-select', res => {
                const images = (res && res.images) || [];
                fillSelect('cw-image-select',
                    images.length ? images : [{ ref: DEFAULT_IMAGE }],
                    im => ({ value: im.ref, text: im.tag ? im.tag + ' (' + im.ref + ')' : im.ref }));
                const note = byId('cw-image-warning');
                if (note) {
                    note.textContent = res && res.warning ? 'Could not read the image tags: ' + res.warning : '';
                    note.hidden = !note.textContent;
                }
            }),
            lookup('sources', 'local checkpoints', 'cw-local-checkpoint', res => {
                const checkpoints = res && (res.checkpoints || []);
                const radFiles = res && (res.rad_files || []);
                fillSelect('cw-local-checkpoint', checkpoints, pathOption,
                    checkpoints && !checkpoints.length ? { value: '', text: '(No local checkpoint folders found)' } : null);
                fillSelect('cw-draft-local', checkpoints, pathOption, { value: '', text: 'None (no draft model)' });
                ['cw-reuse-rad', 'cw-reuse-rad-adv'].forEach(id =>
                    fillSelect(id, radFiles, pathOption, { value: '', text: 'None (full conversion)' }));
            }),
            lookup('calibrations', 'saved calibrations', 'cw-saved-calib', res => {
                fillSelect('cw-saved-calib', res && (res.calibrations || []).filter(c => c.complete),
                    c => ({ value: c.id, text: c.name + ' (' + c.source_key + ')' }),
                    { value: '', text: 'Record new calibration' });
            }),
            lookup('corpora', 'corpora', 'cw-corpus-select', res => {
                state.corpora = res && (res.corpora || []);
                [['cw-corpus-select', DEFAULT_CORPUS, 'Built-in general corpus'],
                    ['cw-kld-corpus-select', DEFAULT_KLD_CORPUS, 'Built-in score text']].forEach(([id, value, text]) => {
                    fillSelect(id, state.corpora,
                        c => ({ value: c.id, text: c.name + ' (' + c.lines + ' prompts)' }),
                        res ? null : { value, text });
                    if (byId(id)) byId(id).value = value;
                });
                updateCorpusHint();
            }),
            loadAssistantModels('cw-assistant-model'),
        ]);
    }

    // A calibration with little text makes the model better for that text only.
    // A token is about four bytes.
    function updateCorpusHint() {
        const hint = byId('cw-corpus-hint');
        if (!hint) return;
        const corpus = (state.corpora || []).find(c => c.id === byId('cw-corpus-select')?.value);
        const tokens = Math.round((corpus?.bytes || 0) / 400) * 100;
        hint.hidden = !tokens || tokens >= ENOUGH_CORPUS_TOKENS;
        hint.textContent = hint.hidden ? '' : 'Little text: about ' + tokens.toLocaleString('en-US') + ' tokens. ' +
            'A calibration needs about 65,000 or more. With less, the model gets better for this text, but hardly for any other.';
    }

    async function loadAssistantModels(id) {
        let models = null;
        try {
            const res = await getJSON('/api/radiance/convert/assistant/models', 'Could not load the assistant models', byId(id));
            models = res.models || [];
        } catch (_) { /* the notice says why, and the select says that it failed */ }
        fillSelect(id, models, m => ({ value: m.ref, text: '[' + m.engine + '] ' + m.label + ' — ' + m.readiness }));
    }

    function readStep1And2Inputs() {
        const customImg = (byId('cw-image-custom')?.value || '').trim();
        state.image = customImg || (byId('cw-image-select')?.value || '');
        const kindEl = typeof document !== 'undefined' ? document.querySelector('input[name="cw-source-kind"]:checked') : null;
        state.sourceKind = kindEl ? kindEl.value : 'hf_repo';
        state.sourceRepo = (byId('cw-hf-repo')?.value || '').trim();
        state.sourceLocalPath = (byId('cw-local-checkpoint')?.value || '').trim();
        state.reuseRADPath = (byId('cw-reuse-rad')?.value || '').trim();
        state.target.tp = parseInt(byId('cw-target-tp')?.value || '1', 10) || 1;
        state.target.vramGB = parseInt(byId('cw-target-vram-gb')?.value || '32', 10) || 32;
        const ramGB = parseInt(byId('cw-target-ram-gb')?.value, 10);
        state.target.ramGB = Number.isNaN(ramGB) ? 64 : ramGB;
        state.target.ctxK = parseInt(byId('cw-target-ctx-k')?.value || '32', 10) || 32;
        state.target.kvDType = byId('cw-kv-dtype')?.value || 'i8';
        state.target.priority = byId('cw-priority')?.value || 'balanced';
        state.target.allowOffload = Boolean(byId('cw-allow-offload')?.checked);
    }

    async function inspectSource() {
        readStep1And2Inputs();
        const source = state.sourceKind + ' ' + (state.sourceKind === 'local_checkpoint' ? state.sourceLocalPath : state.sourceRepo);
        if (source !== state.inspectedSource) forgetChoices();
        showStepError('');
        const statusEl = byId('cw-inspect-status');
        if (statusEl) statusEl.textContent = 'Inspecting model & probing image...';
        const body = {
            image: state.image,
            source: state.sourceKind === 'local_checkpoint'
                ? { kind: 'local_checkpoint', local_path: state.sourceLocalPath }
                : { kind: 'hf_repo', repo: state.sourceRepo },
            target: {
                tp: state.target.tp,
                vram_per_gpu_mib: state.target.vramGB * 1024,
                host_ram_budget_mib: state.target.ramGB * 1024,
                target_context_tokens: state.target.ctxK * 1024,
                kv_cache_dtype: state.target.kvDType,
                allow_moe_offload: state.target.allowOffload,
                priority: state.target.priority,
            },
            custom_recipe_text: state.customRecipe,
            gpus: state.gpus,
        };
        let data;
        try {
            data = await sendJSON('POST', '/api/radiance/convert/inspect', body, 'Could not inspect the model', byId('cw-inspect-btn'));
        } catch (_) {
            // Steps 1 and 2 must not send a text that only step 3 can correct.
            state.customRecipe = state.checkedRecipe;
            if (statusEl) statusEl.textContent = '';
            return null;
        }
        state.checkedRecipe = state.customRecipe;
        state.inspectData = data;
        state.inspectedSource = source;
        if (statusEl) statusEl.textContent = 'Inspected.';
        renderInspectResults(data);
        return data;
    }

    // archStatus says whether the image supports the model. An image that
    // could not be probed has no list of architectures, and the planner
    // then accepts every model: that is unknown, not supported.
    function archStatus(data) {
        const archs = (data.image_info && data.image_info.architectures) || [];
        const planWarning = data.fit_plan && data.fit_plan.arch_warning;
        if (data.probe_warning) {
            return { ok: false, text: 'Could not check this Radiance image, so its supported models and recipes are unknown: ' + data.probe_warning };
        }
        if (planWarning) return { ok: false, text: planWarning };
        if (!archs.length) return { ok: false, text: 'This Radiance image was not checked, so its supported models and recipes are unknown.' };
        return { ok: true, text: 'Architecture supported by selected Radiance image.' };
    }

    function renderInspectResults(data) {
        const sp = data.model_spec || {};
        const paramsB = ((sp.estimated_total_params || 0) / 1e9).toFixed(1);
        const activeB = ((sp.estimated_active_params || 0) / 1e9).toFixed(1);
        const maxCtxK = sp.max_position_embeddings ? Math.round(sp.max_position_embeddings / 1024) : 0;
        const badges = [sp.model_type || 'unknown', paramsB + 'B total'];
        if (sp.num_layers) badges.push(sp.num_layers + ' layers');
        if (sp.is_moe) badges.push('MoE (' + sp.num_experts + ' experts, ' + activeB + 'B active)');
        else badges.push('Dense');
        if (maxCtxK > 0) badges.push('max context ' + maxCtxK + 'K');
        if (sp.has_vision_tower) badges.push('Vision');
        if (sp.has_mtp_draft) badges.push('MTP draft');

        const sum = byId('cw-model-summary');
        if (sum) {
            const arch = archStatus(data);
            const archWarn = '<p style="color:' + (arch.ok ? 'var(--pico-ins-color)' : '#b86e00') + ';margin:0.4rem 0 0;">' + escapeHTML(arch.text) + '</p>';
            const recipeWarn = data.fit_plan && data.fit_plan.recipe_warning
                ? '<p style="color:#b86e00;margin:0.35rem 0 0;"><strong>Warning:</strong> ' + escapeHTML(data.fit_plan.recipe_warning) + '</p>'
                : '';
            sum.innerHTML = '<strong>' + badges.map(escapeHTML).join(' · ') + '</strong>' + archWarn + recipeWarn;
            sum.hidden = false;
        }

        const step2Info = byId('cw-step2-model-info');
        if (step2Info) {
            const srcLabel = state.sourceKind === 'local_checkpoint' ? state.sourceLocalPath : state.sourceRepo;
            step2Info.innerHTML = '<strong>' + escapeHTML(srcLabel || 'Model') + '</strong> · ' + badges.map(escapeHTML).join(' · ');
            step2Info.hidden = false;
        }

        const ctxHint = byId('cw-ctx-max-hint');
        if (ctxHint) {
            if (maxCtxK > 0) {
                ctxHint.innerHTML = 'Model trained max: <strong>' + maxCtxK + 'K</strong> ' +
                    '<button type="button" class="outline secondary" style="width:auto;margin:0 0 0 0.35rem;padding:0.05rem 0.4rem;font-size:0.75rem;" onclick="radConvert.useMaxContext()">Use max</button>';
                ctxHint.hidden = false;
            } else {
                ctxHint.hidden = true;
            }
        }

        // Render GPU presets on Step 2 and default calibration/KLD GPUs to all detected cards.
        const presetBox = byId('cw-gpu-presets');
        if (Array.isArray(data.presets)) {
            state.allGPUs = defaultWizardGPUs(data.presets);
            if (!state.gpusTouched && state.allGPUs.length) {
                state.gpus = state.allGPUs.slice();
            }
        }
        if (presetBox && Array.isArray(data.presets)) {
            presetBox.innerHTML = '';
            data.presets.forEach(pr => {
                const btn = document.createElement('button');
                btn.type = 'button';
                btn.className = 'outline secondary';
                btn.style.cssText = 'width:auto;margin:0;padding:0.25rem 0.65rem;font-size:0.8rem;';
                btn.textContent = pr.label;
                btn.onclick = () => {
                    byId('cw-target-tp').value = pr.target.tp;
                    byId('cw-target-vram-gb').value = Math.round(pr.target.vram_per_gpu_mib / 1024);
                    byId('cw-target-ram-gb').value = Math.round(pr.target.host_ram_budget_mib / 1024);
                    renderGPUCheckboxes(data.presets);
                };
                presetBox.appendChild(btn);
            });
            renderGPUCheckboxes(data.presets);
        }

        // Render Step 3 feasibility banner and candidate cards.
        const plan = data.fit_plan || {};
        const lostRecipe = updateRecipe(plan.candidates || []);
        renderRecipeCards(plan.candidates || []);
        const banner = byId('cw-feasibility-banner');
        if (banner) {
            const warnings = [plan.recipe_warning, data.probe_warning ? archStatus(data).text : '', lostRecipe].filter(Boolean);
            const extraWarn = warnings.map(w =>
                '<div style="margin-top:0.4rem;color:#b86e00;font-size:0.84rem;"><strong>Warning:</strong> ' + escapeHTML(w) + '</div>').join('');
            if (plan.feasible) {
                const best = (plan.candidates || [])[0];
                const isOffload = best && best.verdict === 'fits_offload';
                banner.style.borderLeft = (isOffload || warnings.length) ? '4px solid #b86e00' : '4px solid var(--pico-ins-color)';
                banner.style.background = 'var(--pico-card-background-color)';
                banner.innerHTML = '<strong>' + (isOffload ? 'Fits with MoE host-RAM offload' : 'Fits in VRAM') + '</strong><br>' + escapeHTML(plan.summary || '') + extraWarn;
            } else {
                banner.style.borderLeft = '4px solid var(--pico-del-color)';
                banner.style.background = 'var(--pico-card-background-color)';
                let html = '<strong>Not possible on this target</strong><br>' + escapeHTML(plan.summary || '') + extraWarn;
                if (plan.min_viable_reason) {
                    html += '<br><small>' + escapeHTML(plan.min_viable_reason) + '</small>';
                }
                if (plan.min_viable_target) {
                    html += '<div style="margin-top:0.5rem;"><button type="button" class="outline" style="width:auto;margin:0;padding:0.25rem 0.65rem;font-size:0.8rem;" onclick="radConvert.applyMinViableTarget()">Switch to tp=' + plan.min_viable_target.tp + '</button></div>';
                }
                banner.innerHTML = html;
            }
        }

        const chunksEl = byId('cw-auto-chunks');
        if (chunksEl) {
            const chunks = plan.calib_layer_chunks || [];
            chunksEl.textContent = chunks.length > 1 ? chunks.map(c => c.start + ':' + c.end).join(', ') : 'single pass';
        }
    }

    const isCustomRecipe = cand => cand.recipe.name === CUSTOM_RECIPE || cand.recipe.name === ASSISTANT_RECIPE;

    // forgetChoices drops what the user chose for one model: it says nothing
    // about another.
    function forgetChoices() {
        ['cw-output-slug', 'cw-output-filename'].forEach(id => { const el = byId(id); if (el) el.value = ''; });
        state.selectedCandidate = null;
        state.selectedRecipeName = '';
        state.recipeText = '';
        state.pickedRecipe = '';
        state.customRecipe = '';
        state.checkedRecipe = '';
        state.extraSetFlags = [];
    }

    // updateRecipe takes the recipe in use from the candidates of a new
    // check: the user's choice, or else the best match. While the recipe is
    // the same, the other choices of step 3 stay as they are, because they
    // are set to the recipe's defaults only when it changes. It returns a
    // warning when the user's choice is not in the list any more.
    function updateRecipe(cands) {
        if (state.customRecipe) {
            const custom = cands.find(isCustomRecipe);
            if (!custom && state.selectedCandidate && sameRecipe(state.selectedCandidate.recipe.content, state.customRecipe)) return '';
            state.selectedCandidate = custom || null;
            state.extraSetFlags = (custom?.recipe.extra_set_flags || []).slice();
            return custom ? '' : 'Your own recipe is not for a model in this format, so its size and fit are unknown.';
        }
        const listed = cands.filter(c => !isCustomRecipe(c));
        const picked = listed.find(c => c.recipe.name === state.pickedRecipe);
        const cand = picked || listed[0];
        let warning = '';
        if (state.pickedRecipe && !picked) {
            warning = state.pickedRecipe + ' is not available for this model and image any more.' + (cand ? ' The best match is selected instead.' : '');
            state.pickedRecipe = '';
        }
        if (!cand) return warning;
        const old = state.selectedCandidate;
        if (old && old.recipe.name === cand.recipe.name && old.recipe.content === cand.recipe.content) {
            state.selectedCandidate = cand;
            state.selectedRecipeName = cand.recipe.name;
            state.recipeText = cand.recipe.content || '';
        } else {
            selectCandidate(cand);
        }
        return warning;
    }

    // renderRecipeCards lists the best recipes, and the one in use also when
    // it is further down.
    function renderRecipeCards(cands) {
        const cards = byId('cw-recipe-cards');
        if (!cards) return;
        const shown = cands.slice(0, 6);
        if (state.selectedCandidate && !shown.includes(state.selectedCandidate)) shown.push(state.selectedCandidate);
        cards.innerHTML = '';
        shown.forEach(cand => {
            const card = document.createElement('label');
            card.style.cssText = 'display:block;padding:0.6rem;border:1px solid var(--pico-muted-border-color);border-radius:var(--pico-border-radius);cursor:pointer;margin:0;';
            const radio = document.createElement('input');
            radio.type = 'radio';
            radio.name = 'cw-recipe-pick';
            radio.checked = cand === state.selectedCandidate;
            radio.onchange = () => pickRecipe(cand);
            card.appendChild(radio);
            const radGiB = ((cand.estimated_rad_bytes || 0) / (1024 ** 3)).toFixed(1);
            const text = document.createElement('span');
            text.innerHTML =
                ' <strong>' + escapeHTML(cand.recipe.name) + '</strong> ' +
                '<mark>' + escapeHTML(cand.recipe.quant_family) + '</mark> ' +
                (!cand.arch_matched ? '<small style="color:#b86e00;">[generic fallback]</small> ' : '') +
                '<small class="convert-muted">~' + radGiB + ' GiB · ' + escapeHTML(verdictText(cand.verdict)) +
                (cand.recipe.needs_calib ? ' · with calibration' : ' · no calibration') +
                (cand.recipe.needs_draft_model ? (' · <span style="color:var(--pico-ins-color);">+ DFlash draft' + (cand.recipe.suggested_draft_repo ? ': ' + escapeHTML(cand.recipe.suggested_draft_repo) : '') + '</span>') : '') + '</small><br>' +
                '<small>' + escapeHTML(cand.reason || '') + '</small>' +
                (cand.recipe.prep_tool ? '<br><small style="color:#b86e00;">Reads a checkpoint that <code>' + escapeHTML(cand.recipe.prep_tool) + '</code> of the Radiance sources changed first, not the published one.</small>' : '');
            card.appendChild(text);
            cards.appendChild(card);
        });
    }

    // chooseRecipe notes a recipe of the list as the choice to keep. The
    // user's own text is in the list too.
    function chooseRecipe(st, cand) {
        const custom = isCustomRecipe(cand);
        st.customRecipe = custom ? cand.recipe.content : '';
        if (!custom) st.pickedRecipe = cand.recipe.name;
    }

    // pickRecipe is the user's choice of a card.
    function pickRecipe(cand) {
        chooseRecipe(state, cand);
        selectCandidate(cand);
    }

    function sameRecipe(a, b) {
        const plain = s => String(s || '').replace(/\r\n?/g, '\n').trim();
        return plain(a) === plain(b);
    }

    // readRecipeText takes the text of the Advanced box as the user's own
    // recipe, once it differs from the one in use.
    function readRecipeText() {
        const text = byId('cw-recipe-text')?.value || '';
        if (!byId('cw-advanced-toggle')?.checked || !text.trim()) return;
        if (sameRecipe(text, state.customRecipe || state.selectedCandidate?.recipe.content)) return;
        state.recipeText = state.customRecipe = text;
        state.selectedRecipeName = CUSTOM_RECIPE;
    }

    function updateDraftHFLink() {
        const link = byId('cw-draft-hf-link');
        const repo = (byId('cw-draft-hf-repo')?.value || '').trim();
        if (!link) return;
        if (repo && repo.includes('/')) {
            link.href = 'https://huggingface.co/' + repo.split('/').map(encodeURIComponent).join('/');
            link.hidden = false;
        } else {
            link.hidden = true;
        }
    }

    function selectCandidate(cand) {
        state.selectedCandidate = cand;
        state.selectedRecipeName = cand.recipe.name;
        state.recipeText = cand.recipe.content || '';
        state.extraSetFlags = Array.isArray(cand.recipe.extra_set_flags) ? cand.recipe.extra_set_flags.slice() : [];
        const ta = byId('cw-recipe-text');
        if (ta) ta.value = state.recipeText;
        const calChk = byId('cw-run-calib');
        if (calChk) calChk.checked = Boolean(cand.recipe.needs_calib);
        state.runCalibration = Boolean(cand.recipe.needs_calib);
        const wantGPU = recipeBenefitsFromGPUConvert(state.recipeText, state.stripCalib);
        const gpuChk = byId('cw-use-gpu-convert');
        if (gpuChk) gpuChk.checked = wantGPU;
        state.useGPUConvert = wantGPU;

        const draftDetails = byId('cw-draft-details');
        const draftInp = byId('cw-draft-hf-repo');
        const draftHint = byId('cw-draft-hint');
        if (cand.recipe.needs_draft_model) {
            if (draftDetails) draftDetails.open = true;
            if (cand.recipe.suggested_draft_repo && draftInp && (!draftInp.value.trim() || state.draftAutoFilled)) {
                draftInp.value = cand.recipe.suggested_draft_repo;
                state.draftRepo = cand.recipe.suggested_draft_repo;
                state.draftAutoFilled = true;
            }
            if (draftHint) {
                draftHint.innerHTML = cand.recipe.suggested_draft_repo
                    ? '<span style="color:var(--pico-ins-color);">This recipe has rules for a DFlash/DFlash2 draft model.</span> Auto-filled <code>' + escapeHTML(cand.recipe.suggested_draft_repo) + '</code> (downloads automatically before conversion). Clear the field to convert without one.'
                    : '<span style="color:var(--pico-ins-color);">This recipe has rules for a DFlash/DFlash2 draft model.</span> Enter its Hugging Face repo ID or pick a local folder below. Without one, the <code>.rad</code> file has no drafter.';
            }
        } else {
            if (state.draftAutoFilled && draftInp) {
                draftInp.value = '';
                state.draftRepo = '';
                state.draftAutoFilled = false;
            }
            if (draftDetails && !(draftInp && draftInp.value.trim()) && !(byId('cw-draft-local')?.value)) {
                draftDetails.open = false;
            }
            if (draftHint) {
                draftHint.innerHTML = 'Merge a DFlash or DFlash2 speculative drafter into the output <code>.rad</code> container for faster token generation. Auto-filled when you pick a <code>-df</code> / <code>-df2</code> recipe.';
            }
        }
        updateDraftHFLink();
    }

    function renderGPUCheckboxes(presets) {
        const box = byId('cw-gpu-checkboxes');
        if (!box) return;
        const allGPUs = defaultWizardGPUs(presets);
        state.allGPUs = allGPUs.slice();
        if (!state.gpusTouched && allGPUs.length) {
            state.gpus = allGPUs.slice();
        }
        box.innerHTML = '';
        allGPUs.forEach(idx => {
            const lbl = document.createElement('label');
            lbl.style.margin = '0';
            const checked = state.gpus.includes(idx) ? 'checked' : '';
            lbl.innerHTML = '<input type="checkbox" class="cw-gpu-chk" value="' + idx + '" ' + checked + '> GPU ' + idx;
            lbl.querySelector('input').onchange = () => {
                state.gpusTouched = true;
                state.gpus = Array.from(document.querySelectorAll('.cw-gpu-chk:checked')).map(el => parseInt(el.value, 10));
            };
            box.appendChild(lbl);
        });
    }

    function syncStep3Inputs() {
        readRecipeText();
        state.stripCalib = Boolean(byId('cw-strip-calib')?.checked);
        state.runCalibration = Boolean(byId('cw-run-calib')?.checked);
        state.runKLD = Boolean(byId('cw-run-kld')?.checked);
        state.useGPUConvert = Boolean(byId('cw-use-gpu-convert')?.checked);
        state.savedCalibID = byId('cw-saved-calib')?.value || '';
        state.corpusID = byId('cw-corpus-select')?.value || DEFAULT_CORPUS;
        state.kldCorpusID = byId('cw-kld-corpus-select')?.value || DEFAULT_KLD_CORPUS;
        state.calibLayersOverride = (byId('cw-calib-layers')?.value || '').trim();
        const advReuse = byId('cw-reuse-rad-adv')?.value;
        if (advReuse !== undefined) state.reuseRADPath = advReuse;
        const draftKindEl = typeof document !== 'undefined' ? document.querySelector('input[name="cw-draft-kind"]:checked') : null;
        state.draftKind = draftKindEl ? draftKindEl.value : 'hf_repo';
        state.draftRepo = (byId('cw-draft-hf-repo')?.value || '').trim();
        state.draftLocalPath = (byId('cw-draft-local')?.value || '').trim();
    }

    // suggestName fills an output field and returns the name in it. A name
    // that the user typed stays. A suggested one is replaced, so that it
    // follows the model and the recipe: a finished job replaces a file that
    // has the same name.
    function suggestName(id, name) {
        const el = byId(id);
        if (!el) return '';
        if (!el.value || el.value === state.suggestedNames[id]) el.value = name;
        state.suggestedNames[id] = name;
        return el.value;
    }

    function renderStep4Review() {
        syncStep3Inputs();
        const source = state.sourceKind === 'local_checkpoint' ? state.sourceLocalPath : state.sourceRepo;
        state.outputSlug = suggestName('cw-output-slug', sanitizeSlug(source));
        const fam = (state.selectedCandidate?.recipe?.quant_family || 'rad').toLowerCase();
        state.outputFilename = suggestName('cw-output-filename', sanitizeSlug(state.outputSlug) + '-' + fam + '.rad');

        const calibrates = willCalibrate(state);
        const needsGPU = calibrates || state.runKLD || state.useGPUConvert;
        // These two load the original model, on as few cards as hold it.
        const fewest = ' on GPU(s) ' + state.gpus.join(', ') + (state.gpus.length > 1 ? ' (only as many as the model needs)' : '');
        const stages = [];
        if (state.sourceKind === 'hf_repo') stages.push('Download HF checkpoint (no GPU swap)');
        const draftLabel = state.draftKind === 'local_checkpoint' ? state.draftLocalPath : state.draftRepo;
        if (state.draftKind !== 'local_checkpoint' && state.draftRepo) {
            stages.push('Download draft model ' + state.draftRepo + ' (no GPU swap)');
        }
        // One pass runs one corpus.
        if (calibrates && state.runKLD && state.corpusID === state.kldCorpusID) {
            stages.push('Hessian calibration + KLD reference in one pass' + fewest);
        } else {
            if (calibrates) stages.push('Hessian calibration' + fewest);
            if (state.runKLD) stages.push('KLD reference recording' + fewest);
        }
        stages.push('Convert with rad-convert (' + (state.useGPUConvert ? ('GPU(s) ' + state.gpus.join(', ') + ', ') : 'CPU, ') + (state.selectedRecipeName || 'custom recipe') + (state.stripCalib ? ' without calibration' : '') + (draftLabel ? (', + draft ' + draftLabel) : '') + ')');
        stages.push('Promote atomically to <models>/rad/local--' + state.outputSlug + '/' + state.outputFilename);
        if (state.runKLD) stages.push('Score promoted .rad with KLD verification');

        const rev = byId('cw-review-summary');
        if (rev) {
            rev.innerHTML = '<strong>Planned stages (' + (needsGPU ? '1 batched GPU swap window' : '0 GPU swaps — main Radiance stays hot') + '):</strong><ol style="margin:0.4rem 0 0 1.25rem;">' +
                stages.map(s => '<li>' + escapeHTML(s) + '</li>').join('') + '</ol>' +
                (state.selectedCandidate?.recipe?.needs_draft_model && !hasDraftModel(state)
                    ? '<div style="margin-top:0.4rem;color:#b86e00;">This recipe has rules for a draft model, and none is selected. The <code>.rad</code> file will have no drafter.</div>' : '');
        }

        const diskBox = byId('cw-disk-summary');
        if (diskBox && state.inspectData) {
            if (state.inspectData.disk_error) {
                diskBox.innerHTML = '<strong style="color:var(--pico-del-color);">Disk check failed: ' + escapeHTML(state.inspectData.disk_error) + '</strong>';
            } else if (state.inspectData.disk) {
                const disk = state.inspectData.disk;
                // A negative number is a volume whose free space cannot be read.
                if (disk.models_avail_bytes < 0 || disk.data_avail_bytes < 0) {
                    diskBox.innerHTML = '<span style="color:#b86e00;">Free disk space is unknown.</span> Check that there is room for the model before you start.';
                } else {
                    const availGB = (disk.models_avail_bytes / (1024 ** 3)).toFixed(1);
                    diskBox.innerHTML = '<span style="color:var(--pico-ins-color);">Disk space OK</span> (' + availGB + ' GiB free on models volume).';
                }
            }
        }

        const swapBox = byId('cw-swap-box');
        const conflicts = state.inspectData?.gpu_conflicts;
        if (swapBox) {
            if (needsGPU && conflicts && conflicts.radiance_instances && conflicts.radiance_instances.length > 0) {
                const names = conflicts.radiance_instances.map(r => r.id + (r.locked ? ' (LOCKED)' : '')).join(', ');
                byId('cw-swap-text').textContent = 'Radiance instance(s) holding selected GPUs: ' + names + '.';
                const pauseChk = byId('cw-pause-radiance');
                pauseChk.disabled = Boolean(conflicts.has_locked_radiance);
                pauseChk.checked = !conflicts.has_locked_radiance;
                byId('cw-keep-gpus-fail').checked = false;
                swapBox.hidden = false;
            } else {
                swapBox.hidden = true;
            }
        }

        const blockedBox = byId('cw-blocked-box');
        if (blockedBox) {
            const blockers = (needsGPU && conflicts && conflicts.blocking_occupants) || [];
            byId('cw-blocked-list').innerHTML = blockers.map(b => '<li>' + escapeHTML(b) + '</li>').join('');
            blockedBox.hidden = blockers.length === 0;
        }

        const check = canSubmitStep4(state, state.inspectData);
        const startBtn = byId('cw-start-btn');
        if (startBtn) startBtn.disabled = !check.ok;
        if (!check.ok) showStepError(check.reason);
    }

    function cleanPlainText(s) {
        return String(s || '')
            .replace(/^#{1,6}\s+/gm, '')
            .replace(/\*\*([^*]+)\*\*/g, '$1')
            .replace(/`([^`]+)`/g, '$1')
            .replace(/\s+---\s+/g, ' ')
            .trim();
    }

    function escapeHTML(s) {
        return String(s || '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
    }

    function renderDiscoverList() {
        const box = byId('cw-discover-list');
        if (!box || !state.discoverData) return;
        const d = state.discoverData;
        const archEl = byId('cw-discover-archs');
        if (archEl) {
            const archs = d.supported_archs || [];
            archEl.textContent = d.probe_warning
                ? 'Could not check this Radiance image, so its supported models are unknown: ' + d.probe_warning
                : archs.length
                ? 'Supported LLM plugins in this image (' + archs.length + '): ' + archs.slice(0, 14).join(', ') + (archs.length > 14 ? '…' : '')
                : 'Probed image architectures will appear once an image is selected.';
        }

        const f = state.discoverFilter || 'all';
        let items = [];
        const seen = new Set();
        (d.recipe_models || []).forEach(m => {
            seen.add((m.repo || '').toLowerCase());
            items.push(m);
        });
        (d.hf_results || []).forEach(m => {
            if (!seen.has((m.repo || '').toLowerCase())) items.push(m);
        });

        const nothing = !items.length;
        items = items.filter(m => {
            if (f === 'rtn') return !m.needs_calib && m.source !== 'huggingface';
            if (f === 'calib') return Boolean(m.needs_calib);
            return true;
        });

        if (d.search_error) {
            box.innerHTML = '<small style="color:var(--pico-del-color);">HF search failed: ' + escapeHTML(d.search_error) + '</small>';
            return;
        }
        if (!items.length) {
            // Without a search, the list has only what the recipes name.
            const text = !nothing || state.discoverQuery
                ? 'No matching models found. Try another search term or switch filters.'
                : (d.probe_warning ? 'The recipes of this image are unknown.' : 'The recipes of this image name no models.') + ' Search Hugging Face above.';
            box.innerHTML = '<small class="convert-muted">' + text + '</small>';
            return;
        }
        box.innerHTML = '';
        items.forEach(m => {
            const row = document.createElement('div');
            row.style.cssText = 'display:flex;justify-content:space-between;align-items:center;gap:0.6rem;padding:0.45rem 0.6rem;border:1px solid var(--pico-muted-border-color);border-radius:var(--pico-border-radius);';
            const badges = [];
            if (m.source !== 'huggingface') badges.push(m.needs_calib ? 'GPTQ calib' : 'Fast RTN');
            if (m.suggested_recipe) badges.push(m.suggested_recipe);
            if (m.downloads) badges.push(m.downloads.toLocaleString() + ' dl');
            if (m.gated) badges.push('gated');
            const supBadge = m.supported
                ? '<span style="color:var(--pico-ins-color);font-size:0.75rem;">✓ supported</span>'
                : '<span style="color:#b86e00;font-size:0.75rem;">unverified arch</span>';
            const hfURL = 'https://huggingface.co/' + String(m.repo || '').split('/').map(encodeURIComponent).join('/');
            row.innerHTML =
                '<div style="min-width:0;">' +
                    '<a href="' + escapeHTML(hfURL) + '" target="_blank" rel="noopener" style="font-weight:600;font-size:0.85rem;text-decoration:none;">' + escapeHTML(m.repo) + ' ↗</a> ' + supBadge +
                    '<div class="convert-muted" style="font-size:0.78rem;">' + escapeHTML(badges.join(' · ')) + '</div>' +
                    (m.summary ? '<div style="font-size:0.78rem;">' + escapeHTML(m.summary) + '</div>' : '') +
                '</div>';
            const use = document.createElement('button');
            use.type = 'button';
            use.className = 'outline';
            use.style.cssText = 'width:auto;margin:0;padding:0.2rem 0.6rem;font-size:0.78rem;flex-shrink:0;';
            use.textContent = 'Use';
            use.onclick = () => api.pickDiscoveredRepo(m.repo);
            row.appendChild(use);
            box.appendChild(row);
        });
    }

    function formatBytes(n) {
        const b = Number(n) || 0;
        if (b >= 1024 ** 3) return (b / (1024 ** 3)).toFixed(1) + ' GiB';
        if (b >= 1024 ** 2) return (b / (1024 ** 2)).toFixed(1) + ' MiB';
        if (b >= 1024) return (b / 1024).toFixed(1) + ' KiB';
        return b + ' B';
    }

    function formatElapsed(ms) {
        const sec = Math.max(0, Math.floor((Number(ms) || 0) / 1000));
        const h = Math.floor(sec / 3600);
        const m = Math.floor((sec % 3600) / 60);
        const s = sec % 60;
        if (h > 0) return h + 'h ' + m + 'm ' + s + 's';
        if (m > 0) return m + 'm ' + s + 's';
        return s + 's';
    }

    function formatPublishProgress(st, nowMs) {
        const p = (st && st.progress) || {};
        const stage = p.stage || 'uploading';
        const pct = Number(p.percent) || 0;
        const sent = Number(p.bytes_sent) || 0;
        const total = Number(p.bytes_total) || 0;
        const indeterminate = st?.status === 'uploading' && pct <= 1 && sent === 0;

        let title = 'Uploading to Hugging Face…';
        if (st?.status === 'done') title = 'Published to Hugging Face';
        else if (st?.status === 'canceled') title = 'Upload canceled';
        else if (st?.status === 'failed') title = 'Upload failed';
        else if (stage.includes('hash')) title = 'Hashing / chunking files for upload…';
        else if (stage.includes('validat')) title = 'Validating uploaded chunks…';
        else if (stage.includes('commit')) title = 'Committing files to Hugging Face…';
        else if (stage.includes('preupload')) title = 'Preparing Hugging Face upload…';
        else if (stage.includes('xet')) title = 'Uploading to Hugging Face (Xet)…';

        const parts = [];
        if (p.file) parts.push(p.file);
        if (p.detail) {
            parts.push(p.detail);
        } else if (total > 0 && sent > 0) {
            parts.push(formatBytes(sent) + ' / ' + formatBytes(total));
        } else if (total > 0) {
            parts.push(formatBytes(total) + ' total');
        }
        if (!indeterminate && pct > 0 && st?.status === 'uploading') {
            parts.push(pct + '%');
        }

        let elapsed = '';
        if (st?.started_at) {
            const startedMs = Date.parse(st.started_at);
            if (!Number.isNaN(startedMs)) {
                elapsed = formatElapsed((nowMs || Date.now()) - startedMs);
            }
        }
        return {
            title,
            detail: parts.join(' · ') || 'Starting upload…',
            percent: pct,
            indeterminate,
            elapsed,
        };
    }

    function fixChangeHTML(change) {
        const value = escapeHTML(change.value);
        if (change.key === 'recipe_text') {
            return '<div>' + escapeHTML(change.label) + ':<pre style="max-height:10rem;overflow:auto;margin:0.2rem 0 0;font-size:0.78rem;">' + value + '</pre></div>';
        }
        const tip = change.key === 'image'
            ? ' title="Toolchest runs this image on your server. The assistant suggested it, so check the name first." style="cursor:help;"'
            : '';
        return '<div' + tip + '>' + escapeHTML(change.label) + ': <code style="white-space:normal;overflow-wrap:anywhere;">' + value + '</code></div>';
    }

    // fixCard shows one suggested fix: why, what it changes, and the button
    // that applies it.
    function fixCard(fix, onApply) {
        const card = document.createElement('div');
        card.style.cssText = 'padding:0.5rem;border:1px solid var(--pico-muted-border-color);border-radius:var(--pico-border-radius);margin-bottom:0.4rem;';
        const changes = fixChanges(fix.patch);
        card.innerHTML = '<strong>' + escapeHTML(fix.title) + '</strong><br><small>' + escapeHTML(fix.explanation) + '</small>' +
            (changes.length ? '<div style="margin-top:0.35rem;font-size:0.85rem;"><strong>This fix changes:</strong>' + changes.map(fixChangeHTML).join('') + '</div>' : '');
        if (changes.length) {
            const btn = document.createElement('button');
            btn.type = 'button';
            btn.className = 'outline';
            btn.style.cssText = 'width:auto;margin:0.35rem 0 0;padding:0.2rem 0.6rem;font-size:0.8rem;';
            btn.textContent = 'Apply fix & Resume';
            btn.addEventListener('click', () => onApply(btn));
            card.appendChild(btn);
        }
        return card;
    }

    function endedStatus(status) {
        return status === 'completed' || status === 'failed' || status === 'canceled';
    }

    // jobHasEnded asks the server. No answer counts as "no", so that a lost
    // log stream keeps trying while the server restarts.
    async function jobHasEnded(jobID) {
        try {
            const resp = await fetch(jobURL(jobID));
            return resp.ok && endedStatus((await resp.json()).status);
        } catch (_) {
            return false;
        }
    }

    function stopPublishPoll() {
        if (state.publishTimer) clearInterval(state.publishTimer);
        state.publishTimer = null;
    }

    function setPublishButtonBusy(busy, label) {
        const btn = byId('cp-start-btn');
        if (!btn) return;
        btn.disabled = Boolean(busy);
        if (busy) {
            btn.setAttribute('aria-busy', 'true');
            btn.textContent = label || 'Uploading…';
        } else {
            btn.removeAttribute('aria-busy');
            btn.textContent = label || 'Publish to Hugging Face';
        }
    }

    function applyPublishProgressUI(st) {
        const box = byId('cp-progress-box');
        const titleEl = byId('cp-progress-title');
        const elapsedEl = byId('cp-progress-elapsed');
        const bar = byId('cp-progress-bar');
        const txt = byId('cp-progress-text');
        const view = formatPublishProgress(st, Date.now());
        if (box) box.hidden = false;
        if (titleEl) {
            titleEl.textContent = view.title;
            if (st?.status === 'uploading') titleEl.setAttribute('aria-busy', 'true');
            else titleEl.removeAttribute('aria-busy');
        }
        if (elapsedEl) elapsedEl.textContent = view.elapsed ? ('Elapsed ' + view.elapsed) : '';
        if (bar) {
            if (view.indeterminate) {
                bar.removeAttribute('value');
            } else {
                bar.value = st?.status === 'done' ? 100 : view.percent;
            }
        }
        if (txt) {
            if (st?.status === 'done' && st.result) {
                txt.innerHTML = 'Published to <a href="' + escapeHTML(st.result.repo_url) + '" target="_blank" rel="noopener">' + escapeHTML(st.result.repo_id) + '</a>.';
            } else {
                txt.textContent = view.detail;
            }
        }
    }

    const api = {
        sanitizeSlug,
        buildJobPayload,
        canSubmitStep4,
        callAssistantWithRestorePoll,
        defaultWizardGPUs,
        recipeBenefitsFromGPUConvert,
        applyAdviceToState,
        formatPublishProgress,
        fixChanges,

        useMaxContext() {
            const maxPos = state.inspectData?.model_spec?.max_position_embeddings || 0;
            if (!maxPos) return;
            const maxK = Math.max(4, Math.round(maxPos / 1024));
            const el = byId('cw-target-ctx-k');
            if (el) el.value = maxK;
            state.target.ctxK = maxK;
        },

        async toggleDiscover() {
            const panel = byId('cw-discover-panel');
            if (!panel) return;
            panel.hidden = !panel.hidden;
            if (!panel.hidden) {
                await api.searchDiscover();
            }
        },

        async searchDiscover() {
            const box = byId('cw-discover-list');
            if (box) box.innerHTML = '<small class="convert-muted">Checking models supported by selected Radiance image...</small>';
            readStep1And2Inputs();
            const q = (byId('cw-discover-q')?.value || '').trim();
            const url = '/api/radiance/convert/discover?image=' + encodeURIComponent(state.image || '') +
                (q ? '&q=' + encodeURIComponent(q) : '');
            try {
                state.discoverData = await getJSON(url, 'Could not load the compatible models', box);
            } catch (_) {
                if (box) box.innerHTML = '<small class="convert-muted">The list did not load.</small>';
                return;
            }
            state.discoverQuery = q;
            if (q) state.discoverFilter = 'all';
            renderDiscoverList();
        },

        filterDiscover(mode) {
            state.discoverFilter = mode || 'all';
            renderDiscoverList();
        },

        async pickDiscoveredRepo(repo) {
            const inp = byId('cw-hf-repo');
            if (inp) inp.value = repo;
            const panel = byId('cw-discover-panel');
            if (panel) panel.hidden = true;
            await inspectSource();
        },

        onDraftInput() {
            state.draftAutoFilled = false;
            state.draftRepo = (byId('cw-draft-hf-repo')?.value || '').trim();
            updateDraftHFLink();
        },

        async openWizard() {
            const dlg = byId('convert-wizard-dialog');
            if (!dlg) return;
            state.inspectData = null;
            state.serveHints = null;
            state.gpus = [];
            state.allGPUs = [];
            state.gpusTouched = false;
            state.draftKind = 'hf_repo';
            state.draftRepo = '';
            state.draftLocalPath = '';
            state.draftAutoFilled = false;
            state.inspectedSource = '';
            forgetChoices();
            const dInp = byId('cw-draft-hf-repo');
            if (dInp) dInp.value = '';
            const dDet = byId('cw-draft-details');
            if (dDet) dDet.open = false;
            updateDraftHFLink();
            setStep(1);
            clearNotice(dlg);
            dlg.showModal();
            await loadWizardLookups();
        },

        closeWizard() {
            byId('convert-wizard-dialog')?.close();
        },

        updateCorpusHint,

        async toggleAdvanced() {
            const on = Boolean(byId('cw-advanced-toggle')?.checked);
            const panel = byId('cw-advanced-panel');
            if (panel) panel.hidden = !on;
            const advSel = byId('cw-reuse-rad-adv');
            if (advSel) advSel.value = byId('cw-reuse-rad')?.value || '';
            // Without Advanced, a recipe of the list is in use.
            if (!on && state.customRecipe && state.inspectData) {
                const text = state.customRecipe;
                state.customRecipe = state.checkedRecipe = '';
                // When the image has no recipe for the model, the last check
                // had only the user's text, so the list needs a new check.
                if ((state.inspectData.fit_plan?.candidates || []).every(isCustomRecipe)) await inspectSource();
                else renderInspectResults(state.inspectData);
                // The text is there again when the user switches back.
                const ta = byId('cw-recipe-text');
                if (ta) ta.value = text;
            }
        },

        inspectSource,

        async recheckCustomRecipe() {
            syncStep3Inputs();
            if (!await inspectSource()) return;
            // The user is still on step 3 and sees that its options follow
            // the new text.
            if (state.customRecipe && state.selectedCandidate) selectCandidate(state.selectedCandidate);
        },

        async applyMinViableTarget() {
            const mt = state.inspectData?.fit_plan?.min_viable_target;
            if (!mt) return;
            byId('cw-target-tp').value = mt.tp;
            byId('cw-allow-offload').checked = Boolean(mt.allow_moe_offload);
            await inspectSource();
        },

        async nextStep() {
            if (state.step === 1) {
                if (!state.inspectData) {
                    const data = await inspectSource();
                    if (!data) return;
                }
                setStep(2);
                return;
            }
            if (state.step === 2) {
                const data = await inspectSource();
                if (!data) return;
                setStep(3);
                return;
            }
            if (state.step === 3) {
                syncStep3Inputs();
                const data = await inspectSource();
                if (!data) return;
                // setStep clears the step's message, so the review comes after it.
                setStep(4);
                renderStep4Review();
            }
        },

        prevStep() {
            setStep(state.step - 1);
        },

        async askAssistant(mode) {
            if (!state.inspectData) return;
            const out = byId('cw-assistant-output');
            out.hidden = false;
            out.textContent = 'Asking assistant...';
            try {
                const data = await callAssistantWithRestorePoll(fetch, '/api/radiance/convert/assistant/advise', {
                    model: byId('cw-assistant-model')?.value || 'default',
                    mode: mode,
                    goal: byId('cw-assistant-goal')?.value || '',
                    model_spec: state.inspectData.model_spec,
                    fit_plan: state.inspectData.fit_plan,
                    image_info: state.inspectData.image_info,
                }, (_inst, msg) => { out.textContent = msg; });
                state.lastAdvice = data;
                const preview = [];
                if (data.custom_recipe_text && !data.custom_recipe_error) preview.push('custom recipe');
                else if (data.recommended_recipe) preview.push(data.recommended_recipe);
                preview.push(data.recommend_calibration ? 'calibration on' : 'calibration off');
                preview.push(data.recommend_kld ? 'KLD on' : 'KLD off');
                if (data.recommended_context_k) preview.push(data.recommended_context_k + 'K ctx');
                if (data.recommended_kv_dtype) preview.push('KV ' + data.recommended_kv_dtype);
                if (data.recommended_calib_gpus && (data.recommend_calibration || data.recommend_kld)) {
                    preview.push(data.recommended_calib_gpus + ' calib GPU' + (data.recommended_calib_gpus === 1 ? '' : 's'));
                }

                let html = '<p style="margin:0 0 0.45rem;">' + escapeHTML(cleanPlainText(data.summary)) + '</p>';
                html += '<div style="margin:0 0 0.5rem;display:flex;align-items:center;gap:0.6rem;flex-wrap:wrap;">' +
                    '<button type="button" style="width:auto;margin:0;padding:0.25rem 0.7rem;font-size:0.8rem;" onclick="radConvert.applyAssistantAdvice()">Apply recommended settings</button>' +
                    '<small class="convert-muted">' + escapeHTML(preview.join(' · ')) + '</small>' +
                    '</div><div id="cw-assistant-applied" style="margin-bottom:0.35rem;"></div>';
                if (data.tradeoffs && data.tradeoffs.length) {
                    html += '<ul style="margin:0.25rem 0 0 1.15rem;">' + data.tradeoffs.map(t => '<li>' + escapeHTML(cleanPlainText(t)) + '</li>').join('') + '</ul>';
                }
                if (data.custom_recipe_text) {
                    html += '<p style="margin:0.4rem 0 0;"><em>Proposed custom recipe:</em> ' + escapeHTML(cleanPlainText(data.custom_recipe_rationale || '')) + '</p>';
                    if (data.custom_recipe_error) {
                        html += '<p style="color:var(--pico-del-color);margin:0.25rem 0 0;">' + escapeHTML(data.custom_recipe_error) + '</p>';
                    }
                }
                out.innerHTML = html;
            } catch (err) {
                out.innerHTML = '<span style="color:var(--pico-del-color);">' + escapeHTML(err.message) + '</span>';
            }
        },

        async applyAssistantAdvice() {
            const adv = state.lastAdvice;
            if (!adv || !state.inspectData) return;
            const cands = state.inspectData.fit_plan?.candidates || [];
            const res = applyAdviceToState(state, adv, cands, state.allGPUs);

            if (adv.recommended_context_k) {
                const el = byId('cw-target-ctx-k');
                if (el) el.value = state.target.ctxK;
            }
            if (adv.recommended_kv_dtype) {
                const el = byId('cw-kv-dtype');
                if (el) el.value = state.target.kvDType;
            }
            if (res.needsReinspect) await inspectSource();
            renderGPUCheckboxes(state.inspectData?.presets);

            // Sync DOM controls in Step 3 to match state.
            const freshCands = state.inspectData?.fit_plan?.candidates || [];
            const match = !state.customRecipe && freshCands.find(c => c.recipe.name === state.selectedRecipeName);
            if (match) selectCandidate(match);
            // The assistant's own choices come after selectCandidate's defaults.
            applyAdviceToState(state, adv, freshCands, state.allGPUs);
            updateRecipe(freshCands);
            renderRecipeCards(freshCands);
            const ta = byId('cw-recipe-text');
            if (ta && state.recipeText) ta.value = state.recipeText;
            if (adv.custom_recipe_text && !adv.custom_recipe_error) {
                const advChk = byId('cw-advanced-toggle');
                if (advChk && !advChk.checked) {
                    advChk.checked = true;
                    api.toggleAdvanced();
                }
            }
            const calChk = byId('cw-run-calib');
            if (calChk) calChk.checked = Boolean(state.runCalibration);
            const kldChk = byId('cw-run-kld');
            if (kldChk) kldChk.checked = Boolean(state.runKLD);
            const stripChk = byId('cw-strip-calib');
            if (stripChk) stripChk.checked = Boolean(state.stripCalib);
            const wantGPU = recipeBenefitsFromGPUConvert(state.recipeText, state.stripCalib);
            state.useGPUConvert = wantGPU;
            const gpuChk = byId('cw-use-gpu-convert');
            if (gpuChk) gpuChk.checked = wantGPU;

            const note = byId('cw-assistant-applied');
            if (note) {
                note.innerHTML = '<small style="color:var(--pico-ins-color);">Applied: ' + escapeHTML(res.applied.join(', ') || 'recommended settings') + '.</small>';
            }
        },

        async extractModelCard() {
            if (!state.inspectData) return;
            const out = byId('cw-assistant-output');
            out.hidden = false;
            out.textContent = 'Reading model card...';
            try {
                const hints = await callAssistantWithRestorePoll(fetch, '/api/radiance/convert/assistant/card', {
                    model: byId('cw-assistant-model')?.value || 'default',
                    card_text: state.inspectData.card_preview || '',
                    repo: state.sourceRepo,
                    model_spec: state.inspectData.model_spec,
                }, (_inst, msg) => { out.textContent = msg; });
                state.serveHints = hints;
                out.innerHTML = '<strong>Model card hints extracted</strong>' +
                    (hints.notes && hints.notes.length ? '<ul>' + hints.notes.map(n => '<li>' + escapeHTML(n) + '</li>').join('') + '</ul>' : '<p>No extra quirks noted.</p>');
            } catch (err) {
                out.innerHTML = '<span style="color:var(--pico-del-color);">' + escapeHTML(err.message) + '</span>';
            }
        },

        async generateCorpus(mode) {
            const out = byId('cw-assistant-output');
            out.hidden = false;
            out.textContent = mode === 'format' ? 'Formatting pasted text into JSONL...' : 'Generating domain calibration prompts...';
            try {
                const data = await callAssistantWithRestorePoll(fetch, '/api/radiance/convert/assistant/corpus', {
                    model: byId('cw-assistant-model')?.value || 'default',
                    mode: mode,
                    domain_description: byId('cw-assistant-goal')?.value || 'general coding and reasoning',
                    count: 12,
                    raw_text: byId('cw-corpus-raw')?.value || '',
                }, (_inst, msg) => { out.textContent = msg; });
                const saveResp = await fetch('/api/radiance/convert/corpora', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({
                        name: (mode === 'format' ? 'Formatted custom' : 'General + ' + (byId('cw-assistant-goal')?.value || 'domain')),
                        jsonl: data.jsonl,
                        blend_base_id: mode === 'format' ? '' : DEFAULT_CORPUS,
                    }),
                });
                const saved = await saveResp.json();
                if (!saveResp.ok) throw new Error(saved.error || 'Could not save corpus');
                ['cw-corpus-select', 'cw-kld-corpus-select'].map(byId).filter(Boolean).forEach(sel => {
                    const opt = document.createElement('option');
                    opt.value = saved.id;
                    opt.textContent = saved.name + ' (' + saved.lines + ' prompts)';
                    sel.appendChild(opt);
                });
                const sel = byId('cw-corpus-select');
                if (sel) {
                    sel.value = saved.id;
                    state.corpora = (state.corpora || []).concat(saved);
                    updateCorpusHint();
                }
                out.innerHTML = '<span style="color:var(--pico-ins-color);">Saved corpus "' + escapeHTML(saved.name) + '" (' + saved.lines + ' prompts) and selected it.</span>';
                if (typeof htmx !== 'undefined') htmx.trigger(document.body, 'convertCalibChanged');
            } catch (err) {
                out.innerHTML = '<span style="color:var(--pico-del-color);">' + escapeHTML(err.message) + '</span>';
            }
        },

        async startJob() {
            syncStep3Inputs();
            state.outputSlug = byId('cw-output-slug')?.value || '';
            state.outputFilename = byId('cw-output-filename')?.value || '';
            state.pauseRadiance = Boolean(byId('cw-pause-radiance')?.checked);
            state.keepGPUsOnFailure = Boolean(byId('cw-keep-gpus-fail')?.checked);
            const btn = byId('cw-start-btn');
            let job;
            setBusy(btn, true);
            try {
                job = await sendJSON('POST', '/api/radiance/convert/jobs', buildJobPayload(state), 'Could not start the conversion', btn);
            } catch (_) {
                return; // the notice says why
            } finally {
                setBusy(btn, false);
            }
            api.closeWizard();
            jobsChanged();
            api.watchLogs(job.id);
        },

        // watchLogs streams a job's log into the log card. Each connection
        // sends the log from the start again, so the card is emptied when one
        // opens. The stream ends for good on the server's "done" event. A
        // connection that ends without it was either lost, or belongs to a
        // server that does not send "done": then the job's status decides
        // whether to connect again, so that a finished job does not replay
        // its log over and over. ended says that the job had already finished
        // when the connection opened, so that connection got the whole log.
        watchLogs(jobID, ended) {
            if (!jobID) return;
            if (state.logStream) state.logStream.close();
            state.logStream = null;
            state.logJobID = jobID;
            const pre = byId('convert-log-output');
            const lbl = byId('convert-log-job-label');
            if (lbl) lbl.textContent = '(' + jobID + ')';
            if (pre) pre.textContent = '';
            if (!pre || typeof LiveStream === 'undefined') return;

            const stream = new LiveStream(jobURL(jobID, '/logs'));
            let opened = false;
            stream.onopen = () => { opened = true; pre.textContent = ''; };
            stream.onmessage = ev => { pre.textContent += ev.data.endsWith('\n') ? ev.data : ev.data + '\n'; };
            stream.onerror = async () => {
                if (stream.readyState === LiveStream.CLOSED) {
                    if (state.logStream === stream && !pre.textContent) pre.textContent = 'There is no log for this job.';
                    return;
                }
                if (ended && opened) {
                    stream.close();
                    return;
                }
                opened = false;
                stream.setActive(false);
                ended = await jobHasEnded(jobID);
                // On a closed stream, setActive does nothing.
                setTimeout(() => stream.setActive(true), LOG_RETRY_MS);
            };
            state.logStream = stream;
        },

        autoWatchActiveJob() {
            if (state.logJobID) return;
            const sec = byId('convert-jobs-section');
            if (!sec) return;
            const active = sec.querySelector('tr[data-job-status="running"], tr[data-job-status="queued"]');
            if (active) {
                const id = active.getAttribute('data-job-id');
                if (id) api.watchLogs(id);
            }
        },

        async openDiagnose(jobID) {
            state.diagnoseJobID = jobID;
            byId('cd-job-id').textContent = '(' + jobID + ')';
            byId('cd-status').textContent = '';
            byId('cd-result').hidden = true;
            byId('cd-result').innerHTML = '';
            const dlg = byId('convert-diagnose-dialog');
            clearNotice(dlg);
            dlg?.showModal();
            await loadAssistantModels('cd-assistant-model');
        },

        async runDiagnose() {
            const jobID = state.diagnoseJobID;
            const st = byId('cd-status');
            const res = byId('cd-result');
            st.textContent = 'Analyzing failure logs...';
            res.hidden = true;
            // An answer that comes after the dialog opened for another job is
            // not for this dialog: its fix would go to the wrong job.
            const current = () => state.diagnoseJobID === jobID;
            try {
                const diag = await callAssistantWithRestorePoll(fetch, '/api/radiance/convert/assistant/diagnose', {
                    model: byId('cd-assistant-model')?.value || 'default',
                    job_id: jobID,
                }, (_inst, msg) => { if (current()) st.textContent = msg; });
                if (!current()) return;
                st.textContent = '';
                res.hidden = false;
                res.innerHTML = '<p><strong>' + escapeHTML(diag.summary) + '</strong></p><p>' + escapeHTML(diag.root_cause) + '</p>';
                (diag.suggested_fixes || []).forEach(fix => {
                    res.appendChild(fixCard(fix, btn => api.applyFixAndResume(jobID, fix.patch, btn)));
                });
            } catch (err) {
                if (current()) st.innerHTML = '<span style="color:var(--pico-del-color);">' + escapeHTML(err.message) + '</span>';
            }
        },

        async resumeJob(jobID, btn) {
            setBusy(btn, true);
            try {
                // The jobs table is drawn again every few seconds, so its
                // section stands for the button.
                await sendJSON('POST', jobURL(jobID, '/resume'), undefined, 'Could not resume the job', byId('convert-jobs-section'));
            } catch (_) {
                return; // the notice says why
            } finally {
                setBusy(btn, false);
            }
            jobsChanged();
            api.watchLogs(jobID);
        },

        async applyFixAndResume(jobID, patch, btn) {
            const from = btn || byId('cd-status');
            setBusy(btn, true);
            try {
                await sendJSON('PATCH', jobURL(jobID), patch, 'Could not apply the fix', from);
                await sendJSON('POST', jobURL(jobID, '/resume'), undefined, 'The fix is saved, but the job did not resume', from);
            } catch (_) {
                return; // the notice says why
            } finally {
                setBusy(btn, false);
            }
            byId('convert-diagnose-dialog')?.close();
            jobsChanged();
            api.watchLogs(jobID);
        },

        async openPublish(jobID, slug) {
            stopPublishPoll();
            state.publishJobID = jobID;
            // The dialog can be closed, or opened for another job, while a
            // request here still runs: its answer is then not for this dialog.
            const current = () => state.publishJobID === jobID;
            byId('cp-job-label').textContent = '(' + jobID + ')';
            const errEl = byId('cp-error');
            if (errEl) { errEl.hidden = true; errEl.textContent = ''; }
            byId('cp-private').checked = true;
            byId('cp-progress-box').hidden = true;
            byId('cp-cancel-upload-btn').hidden = true;
            setPublishButtonBusy(false);
            const dlg = byId('convert-publish-dialog');
            clearNotice(dlg);
            dlg?.showModal();

            // Check if an upload for this job is already in flight so reopening
            // the dialog immediately re-attaches to its live progress banner.
            let activeRepo = '';
            try {
                const st = await getJSON(jobURL(jobID, '/publish/status'), 'Could not read the upload status', byId('cp-progress-box'));
                if (current() && st.status === 'uploading') {
                    activeRepo = st.repo_id || '';
                    setPublishButtonBusy(true, 'Uploading…');
                    byId('cp-cancel-upload-btn').hidden = false;
                    applyPublishProgressUI(st);
                    api.pollPublishStatus(jobID);
                }
            } catch (_) { /* the notice says why */ }
            if (!current()) return;

            await loadAssistantModels('cp-assistant-model');
            if (!current()) return;

            let defaultRepo = activeRepo || ((slug || 'model') + '-rad');
            if (!activeRepo) {
                try {
                    const who = await getJSON('/api/radiance/convert/publish/whoami', 'Could not check the Hugging Face token', byId('cp-repo-id'));
                    if (who.username) defaultRepo = who.username + '/' + defaultRepo;
                } catch (_) { /* the notice says why */ }
                if (!current()) return;
            }
            byId('cp-repo-id').value = defaultRepo;
            state.cardRepo = defaultRepo;

            try {
                const rm = await sendJSON('POST', jobURL(jobID, '/readme'), { repo_id: defaultRepo }, 'Could not write the model card draft', byId('cp-readme'));
                if (current()) byId('cp-readme').value = rm.markdown || '';
            } catch (_) { /* the notice says why */ }
        },

        // renameCard puts a new repository name in the title of the model
        // card. A title that the user wrote stays.
        renameCard() {
            const ta = byId('cp-readme');
            const repo = byId('cp-repo-id').value.trim();
            if (!repo) return;
            const old = '# ' + state.cardRepo;
            ta.value = ta.value.split('\n').map(l => l === old ? '# ' + repo : l).join('\n');
            state.cardRepo = repo;
        },

        async polishReadme() {
            const errEl = byId('cp-error');
            errEl.hidden = true;
            const ta = byId('cp-readme');
            try {
                const data = await callAssistantWithRestorePoll(fetch, '/api/radiance/convert/jobs/' + encodeURIComponent(state.publishJobID) + '/readme', {
                    repo_id: byId('cp-repo-id')?.value || '',
                    polish: true,
                    assistant_model: byId('cp-assistant-model')?.value || 'default',
                    draft: ta.value,
                }, (_inst, msg) => { errEl.textContent = msg; errEl.hidden = false; });
                errEl.hidden = true;
                ta.value = data.markdown || ta.value;
            } catch (err) {
                errEl.textContent = err.message;
                errEl.hidden = false;
            }
        },

        async startPublish() {
            const jobID = state.publishJobID;
            byId('cp-error').hidden = true;
            const payload = {
                repo_id: (byId('cp-repo-id')?.value || '').trim(),
                private: Boolean(byId('cp-private')?.checked),
                readme: byId('cp-readme')?.value || '',
                include_recipe: Boolean(byId('cp-inc-recipe')?.checked),
                include_kld: Boolean(byId('cp-inc-kld')?.checked),
            };
            setPublishButtonBusy(true, 'Starting upload…');
            applyPublishProgressUI({
                status: 'uploading',
                started_at: new Date().toISOString(),
                progress: { stage: 'preupload', percent: 0, detail: 'Verifying token and starting upload…' },
            });
            const scrollBody = document.querySelector('#convert-publish-dialog .cw-scroll-body');
            if (scrollBody) scrollBody.scrollTop = 0;
            try {
                await sendJSON('POST', jobURL(jobID, '/publish'), payload, 'Could not start the upload', byId('cp-start-btn'));
            } catch (_) {
                if (state.publishJobID !== jobID) return;
                setPublishButtonBusy(false);
                byId('cp-progress-box').hidden = true;
                return; // the notice says why
            }
            jobsChanged();
            if (state.publishJobID !== jobID) return; // the dialog was closed
            setPublishButtonBusy(true, 'Uploading…');
            byId('cp-cancel-upload-btn').hidden = false;
            api.pollPublishStatus(jobID);
        },

        // pollPublishStatus follows an upload until it ends or the dialog
        // closes. One poll that fails says nothing, because the next one
        // mostly works. From the third failure in a row the request goes
        // through apiCall, which shows the reason, and clears it when a poll
        // works again.
        pollPublishStatus(jobID) {
            stopPublishPoll();
            const url = jobURL(jobID, '/publish/status');
            let failures = 0;
            let waiting = false;
            const readStatus = async () => {
                if (failures >= 2) return getJSON(url, 'Could not read the upload progress', byId('cp-progress-bar'));
                const resp = await fetch(url);
                if (!resp.ok) throw new Error('HTTP ' + resp.status);
                return resp.json();
            };
            const tick = async () => {
                if (waiting) return;
                waiting = true;
                let st = null;
                try {
                    st = await readStatus();
                    failures = 0;
                } catch (_) {
                    failures++;
                } finally {
                    waiting = false;
                }
                // Another poll started, or the dialog closed, while this one ran.
                if (!st || state.publishTimer !== timer) return;
                if (st.status === 'uploading') {
                    applyPublishProgressUI(st);
                    return;
                }
                stopPublishPoll();
                byId('cp-cancel-upload-btn').hidden = true;
                setPublishButtonBusy(false);
                jobsChanged();
                // An upload that worked can have an error too: its record was not saved.
                let problem = st.error;
                if (st.status === 'idle') {
                    byId('cp-progress-box').hidden = true;
                    problem = 'The server no longer knows this upload. It may have restarted. Publish again to continue.';
                } else {
                    applyPublishProgressUI(st);
                }
                if (problem) {
                    byId('cp-error').textContent = problem;
                    byId('cp-error').hidden = false;
                }
            };
            const timer = state.publishTimer = setInterval(tick, 1500);
            return tick();
        },

        async cancelPublish() {
            const btn = byId('cp-cancel-upload-btn');
            setBusy(btn, true);
            try {
                await sendJSON('POST', jobURL(state.publishJobID, '/publish/cancel'), undefined, 'Could not cancel the upload', btn);
            } catch (_) {
                /* the notice says why */
            } finally {
                setBusy(btn, false);
            }
        },

        async openHandoff(jobID, filename, tp) {
            const newURL = '/server?add_radiance_convert=' + encodeURIComponent(jobID) + '#radiance';
            const dlg = byId('convert-handoff-dialog');
            let instances;
            try {
                const data = await getJSON('/api/radiance/instances', 'Could not load the Radiance instances', dlg);
                instances = Array.isArray(data) ? data : (data.instances || []);
            } catch (_) {
                return; // the notice says why
            }

            if (!dlg || instances.length === 0) {
                window.location.href = newURL;
                return;
            }
            const tpNum = parseInt(tp, 10) || 1;
            const sub = byId('ch-subtitle');
            if (sub) sub.textContent = (filename || 'Converted model') + ' (planned tp=' + tpNum + ')';
            const newLink = byId('ch-new-link');
            if (newLink) newLink.href = newURL;

            const list = byId('ch-existing-list');
            if (list) {
                list.innerHTML = '';
                instances.forEach(inst => {
                    const id = inst.id || inst.ID || '';
                    if (!id) return;
                    const gpus = inst.gpus || inst.GPUs || [];
                    const models = inst.models || inst.Models || [];
                    const stateTxt = inst.status?.state || inst.state || '';
                    const a = document.createElement('a');
                    a.setAttribute('role', 'button');
                    a.className = 'outline';
                    a.style.cssText = 'text-align:left;width:100%;margin:0;padding:0.5rem 0.75rem;';
                    a.href = '/server?add_radiance_convert=' + encodeURIComponent(jobID) + '&radiance_instance=' + encodeURIComponent(id) + '#radiance';
                    const warn = gpus.length > 0 && tpNum > gpus.length
                        ? ' · <span style="color:#b86e00;">has ' + gpus.length + ' GPU(s), model wants tp=' + tpNum + '</span>'
                        : '';
                    a.innerHTML = '<strong>' + escapeHTML(id) + '</strong> ' +
                        '<small class="convert-muted">GPUs [' + escapeHTML(gpus.join(', ')) + '] · ' +
                        models.length + ' model' + (models.length === 1 ? '' : 's') +
                        (stateTxt ? ' · ' + escapeHTML(stateTxt) : '') + '</small>' + warn;
                    list.appendChild(a);
                });
            }
            dlg.showModal();
        },
    };

    if (typeof document !== 'undefined') {
        document.addEventListener('change', ev => {
            if (ev.target && ev.target.name === 'cw-source-kind') {
                const isLocal = ev.target.value === 'local_checkpoint';
                const hfBox = byId('cw-src-hf-box');
                const locBox = byId('cw-src-local-box');
                if (hfBox) hfBox.hidden = isLocal;
                if (locBox) locBox.hidden = !isLocal;
            }
            if (ev.target && ev.target.name === 'cw-draft-kind') {
                const isLocal = ev.target.value === 'local_checkpoint';
                const hfBox = byId('cw-draft-hf-box');
                const locBox = byId('cw-draft-local-box');
                if (hfBox) hfBox.hidden = isLocal;
                if (locBox) locBox.hidden = !isLocal;
            }
        });
        document.addEventListener('htmx:afterSwap', ev => {
            if (ev.target && ev.target.id === 'convert-jobs-section') {
                api.autoWatchActiveJob();
            }
        });
        document.addEventListener('click', ev => {
            const logBtn = ev.target.closest('[data-convert-logs]');
            if (logBtn) {
                const row = logBtn.closest('tr');
                api.watchLogs(logBtn.getAttribute('data-convert-logs'), endedStatus(row && row.getAttribute('data-job-status')));
            }
            const resumeBtn = ev.target.closest('[data-convert-resume]');
            if (resumeBtn) api.resumeJob(resumeBtn.getAttribute('data-convert-resume'), resumeBtn);
            const diagBtn = ev.target.closest('[data-convert-diagnose]');
            if (diagBtn) api.openDiagnose(diagBtn.getAttribute('data-convert-diagnose'));
            const pubBtn = ev.target.closest('[data-convert-publish]');
            if (pubBtn) api.openPublish(pubBtn.getAttribute('data-convert-publish'), pubBtn.getAttribute('data-convert-slug'));
            const handoffBtn = ev.target.closest('[data-convert-handoff]');
            if (handoffBtn) api.openHandoff(handoffBtn.getAttribute('data-convert-handoff'), handoffBtn.getAttribute('data-convert-name'), handoffBtn.getAttribute('data-convert-tp'));
        });
        const pubDlg = byId('convert-publish-dialog');
        if (pubDlg) {
            pubDlg.addEventListener('close', () => {
                stopPublishPoll();
                state.publishJobID = '';
            });
        }
    }

    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        global.radConvert = api;
    }
})(typeof window !== 'undefined' ? window : globalThis);
