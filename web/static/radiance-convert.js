(function (global) {
    'use strict';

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
            corpus_id: state.corpusID || 'starter',
            calib_layers_override: state.calibLayersOverride || '',
            run_calibration: Boolean(state.runCalibration) && !state.stripCalib && !state.savedCalibID,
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
        const needsGPU = Boolean(state.runCalibration && !state.stripCalib && !state.savedCalibID) || Boolean(state.runKLD) || Boolean(state.useGPUConvert);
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
        const needsDraft = Boolean(state.selectedCandidate && state.selectedCandidate.recipe && state.selectedCandidate.recipe.needs_draft_model);
        const hasDraft = state.draftKind === 'local_checkpoint'
            ? Boolean((state.draftLocalPath || '').trim())
            : Boolean((state.draftRepo || '').trim());
        if (needsDraft && !hasDraft) {
            return { ok: false, reason: 'This recipe merges a DFlash/DFlash2 draft model (--draft-model). Go back to Step 3 and enter a draft Hugging Face repo (or pick a non-draft recipe).' };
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
            st.recipeText = advice.custom_recipe_text;
            st.selectedRecipeName = 'assistant-custom.recipe';
            if (advice.verified_fit) st.selectedCandidate = advice.verified_fit;
            applied.push('custom recipe');
        } else if (advice.recommended_recipe && Array.isArray(candidates)) {
            const match = candidates.find(c => c.recipe && c.recipe.name === advice.recommended_recipe);
            if (match) {
                st.selectedCandidate = match;
                st.selectedRecipeName = match.recipe.name;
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
        selectedRecipeName: '',
        selectedCandidate: null,
        recipeText: '',
        stripCalib: false,
        runCalibration: false,
        runKLD: false,
        useGPUConvert: false,
        savedCalibID: '',
        corpusID: 'starter',
        calibLayersOverride: '',
        gpus: [],
        allGPUs: [],
        gpusTouched: false,
        pauseRadiance: true,
        keepGPUsOnFailure: false,
        outputSlug: '',
        outputFilename: '',
        serveHints: null,
        diagnoseJobID: '',
        publishJobID: '',
        publishTimer: null,
        logES: null,
        logJobID: '',
    };

    function byId(id) { return typeof document !== 'undefined' ? document.getElementById(id) : null; }

    function showError(msg) {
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
        showError('');
    }

    async function loadWizardLookups() {
        try {
            const [imgRes, srcRes, calRes, corpRes, modRes] = await Promise.all([
                fetch('/api/radiance/convert/images').then(r => r.json()),
                fetch('/api/radiance/convert/sources').then(r => r.json()),
                fetch('/api/radiance/convert/calibrations').then(r => r.json()),
                fetch('/api/radiance/convert/corpora').then(r => r.json()),
                fetch('/api/radiance/convert/assistant/models').then(r => r.json()),
            ]);

            const imgSel = byId('cw-image-select');
            if (imgSel) {
                imgSel.innerHTML = '';
                (imgRes.images || []).forEach(im => {
                    const o = document.createElement('option');
                    o.value = im.ref;
                    o.textContent = im.tag + ' (' + im.ref + ')';
                    imgSel.appendChild(o);
                });
                if (!imgSel.options.length) {
                    const o = document.createElement('option');
                    o.value = 'stilldeadcode/radiance:latest';
                    o.textContent = 'stilldeadcode/radiance:latest';
                    imgSel.appendChild(o);
                }
            }

            const ckptSel = byId('cw-local-checkpoint');
            const draftLocalSel = byId('cw-draft-local');
            if (ckptSel) {
                ckptSel.innerHTML = '';
                (srcRes.checkpoints || []).forEach(c => {
                    const o = document.createElement('option');
                    o.value = c.Path || c.path;
                    o.textContent = o.value;
                    ckptSel.appendChild(o);
                });
                if (!ckptSel.options.length) {
                    const o = document.createElement('option');
                    o.value = '';
                    o.textContent = '(No local checkpoint folders found)';
                    ckptSel.appendChild(o);
                }
            }
            if (draftLocalSel) {
                draftLocalSel.innerHTML = '<option value="">None (no draft model)</option>';
                (srcRes.checkpoints || []).forEach(c => {
                    const o = document.createElement('option');
                    o.value = c.Path || c.path;
                    o.textContent = o.value;
                    draftLocalSel.appendChild(o);
                });
            }

            ['cw-reuse-rad', 'cw-reuse-rad-adv'].forEach(id => {
                const sel = byId(id);
                if (!sel) return;
                sel.innerHTML = '<option value="">None (full conversion)</option>';
                (srcRes.rad_files || []).forEach(f => {
                    const o = document.createElement('option');
                    o.value = f.Path || f.path;
                    o.textContent = o.value;
                    sel.appendChild(o);
                });
            });

            const calSel = byId('cw-saved-calib');
            if (calSel) {
                calSel.innerHTML = '<option value="">Record new calibration</option>';
                (calRes.calibrations || []).filter(c => c.complete).forEach(c => {
                    const o = document.createElement('option');
                    o.value = c.id;
                    o.textContent = c.name + ' (' + c.source_key + ')';
                    calSel.appendChild(o);
                });
            }

            const corpSel = byId('cw-corpus-select');
            if (corpSel) {
                corpSel.innerHTML = '';
                (corpRes.corpora || []).forEach(c => {
                    const o = document.createElement('option');
                    o.value = c.id;
                    o.textContent = c.name + ' (' + c.lines + ' prompts)';
                    corpSel.appendChild(o);
                });
            }

            populateAssistantSelect('cw-assistant-model', modRes.models || []);
            populateAssistantSelect('cd-assistant-model', modRes.models || []);
        } catch (err) {
            showError('Could not load converter metadata: ' + err.message);
        }
    }

    function populateAssistantSelect(id, list) {
        const sel = byId(id);
        if (!sel) return;
        sel.innerHTML = '';
        list.forEach(m => {
            const o = document.createElement('option');
            o.value = m.ref;
            o.textContent = '[' + m.engine + '] ' + m.label + ' — ' + m.readiness;
            sel.appendChild(o);
        });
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
        state.target.ramGB = parseInt(byId('cw-target-ram-gb')?.value || '64', 10) || 64;
        state.target.ctxK = parseInt(byId('cw-target-ctx-k')?.value || '32', 10) || 32;
        state.target.kvDType = byId('cw-kv-dtype')?.value || 'i8';
        state.target.priority = byId('cw-priority')?.value || 'balanced';
        state.target.allowOffload = Boolean(byId('cw-allow-offload')?.checked);
    }

    async function inspectSource(customRecipeText) {
        readStep1And2Inputs();
        showError('');
        const statusEl = byId('cw-inspect-status');
        if (statusEl) statusEl.textContent = 'Inspecting model & probing image...';
        try {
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
                custom_recipe_text: customRecipeText || '',
                gpus: state.gpus,
            };
            const resp = await fetch('/api/radiance/convert/inspect', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify(body),
            });
            const data = await resp.json();
            if (!resp.ok) throw new Error(data.error || ('HTTP ' + resp.status));
            state.inspectData = data;
            if (statusEl) statusEl.textContent = 'Inspected.';
            renderInspectResults(data);
            return data;
        } catch (err) {
            if (statusEl) statusEl.textContent = '';
            showError(err.message);
            return null;
        }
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
            const archWarn = data.fit_plan && data.fit_plan.arch_warning
                ? '<p style="color:#b86e00;margin:0.4rem 0 0;">' + escapeHTML(data.fit_plan.arch_warning) + '</p>'
                : '<p style="color:var(--pico-ins-color);margin:0.4rem 0 0;">Architecture supported by selected Radiance image.</p>';
            const recipeWarn = data.fit_plan && data.fit_plan.recipe_warning
                ? '<p style="color:#b86e00;margin:0.35rem 0 0;"><strong>No stock recipe yet:</strong> ' + escapeHTML(data.fit_plan.recipe_warning) + '</p>'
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
        const banner = byId('cw-feasibility-banner');
        if (banner) {
            const extraWarn = plan.recipe_warning
                ? '<div style="margin-top:0.4rem;color:#b86e00;font-size:0.84rem;"><strong>Warning:</strong> ' + escapeHTML(plan.recipe_warning) + '</div>'
                : '';
            if (plan.feasible) {
                const best = (plan.candidates || [])[0];
                const isOffload = best && best.verdict === 'fits_offload';
                banner.style.borderLeft = (isOffload || plan.recipe_warning) ? '4px solid #b86e00' : '4px solid var(--pico-ins-color)';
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

        const cards = byId('cw-recipe-cards');
        if (cards) {
            cards.innerHTML = '';
            (plan.candidates || []).slice(0, 6).forEach((cand, idx) => {
                const card = document.createElement('label');
                card.style.cssText = 'display:block;padding:0.6rem;border:1px solid var(--pico-muted-border-color);border-radius:var(--pico-border-radius);cursor:pointer;margin:0;';
                const checked = idx === 0 ? 'checked' : '';
                const radGiB = ((cand.estimated_rad_bytes || 0) / (1024 ** 3)).toFixed(1);
                card.innerHTML =
                    '<input type="radio" name="cw-recipe-pick" value="' + idx + '" ' + checked + '> ' +
                    '<strong>' + escapeHTML(cand.recipe.name) + '</strong> ' +
                    '<mark>' + escapeHTML(cand.recipe.quant_family) + '</mark> ' +
                    (!cand.arch_matched ? '<small style="color:#b86e00;">[generic fallback]</small> ' : '') +
                    '<small class="convert-muted">~' + radGiB + ' GiB · ' + escapeHTML(cand.verdict) +
                    (cand.recipe.needs_calib ? ' · calibrated' : ' · data-free') +
                    (cand.recipe.needs_draft_model ? (' · <span style="color:var(--pico-ins-color);">+ DFlash draft' + (cand.recipe.suggested_draft_repo ? ': ' + escapeHTML(cand.recipe.suggested_draft_repo) : '') + '</span>') : '') + '</small><br>' +
                    '<small>' + escapeHTML(cand.reason || '') + '</small>';
                card.querySelector('input').onchange = () => selectCandidate(cand);
                cards.appendChild(card);
                if (idx === 0) selectCandidate(cand);
            });
        }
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
                    ? '<span style="color:var(--pico-ins-color);">This recipe merges a DFlash/DFlash2 draft model.</span> Auto-filled <code>' + escapeHTML(cand.recipe.suggested_draft_repo) + '</code> (downloads automatically before conversion).'
                    : '<span style="color:#b86e00;">This recipe merges a DFlash/DFlash2 draft model (<code>--draft-model</code>).</span> Enter its Hugging Face repo ID or pick a local folder below.';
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
        const ta = byId('cw-recipe-text');
        if (ta && ta.value.trim()) state.recipeText = ta.value;
        state.stripCalib = Boolean(byId('cw-strip-calib')?.checked);
        state.runCalibration = Boolean(byId('cw-run-calib')?.checked);
        state.runKLD = Boolean(byId('cw-run-kld')?.checked);
        state.useGPUConvert = Boolean(byId('cw-use-gpu-convert')?.checked);
        state.savedCalibID = byId('cw-saved-calib')?.value || '';
        state.corpusID = byId('cw-corpus-select')?.value || 'starter';
        state.calibLayersOverride = (byId('cw-calib-layers')?.value || '').trim();
        const advReuse = byId('cw-reuse-rad-adv')?.value;
        if (advReuse !== undefined) state.reuseRADPath = advReuse;
        const draftKindEl = typeof document !== 'undefined' ? document.querySelector('input[name="cw-draft-kind"]:checked') : null;
        state.draftKind = draftKindEl ? draftKindEl.value : 'hf_repo';
        state.draftRepo = (byId('cw-draft-hf-repo')?.value || '').trim();
        state.draftLocalPath = (byId('cw-draft-local')?.value || '').trim();
    }

    function renderStep4Review() {
        syncStep3Inputs();
        const slugInput = byId('cw-output-slug');
        const fileInput = byId('cw-output-filename');
        if (slugInput && !slugInput.value) {
            slugInput.value = sanitizeSlug(state.sourceRepo || state.sourceLocalPath);
        }
        if (fileInput && !fileInput.value) {
            const fam = (state.selectedCandidate?.recipe?.quant_family || 'rad').toLowerCase();
            fileInput.value = (slugInput.value || 'model') + '-' + fam + '.rad';
        }
        state.outputSlug = slugInput?.value || '';
        state.outputFilename = fileInput?.value || '';

        const needsGPU = (state.runCalibration && !state.stripCalib && !state.savedCalibID) || state.runKLD || state.useGPUConvert;
        const stages = [];
        if (state.sourceKind === 'hf_repo') stages.push('Download HF checkpoint (no GPU swap)');
        const draftLabel = state.draftKind === 'local_checkpoint' ? state.draftLocalPath : state.draftRepo;
        if (state.draftKind !== 'local_checkpoint' && state.draftRepo) {
            stages.push('Download draft model ' + state.draftRepo + ' (no GPU swap)');
        }
        if (state.runCalibration && !state.stripCalib && !state.savedCalibID && state.runKLD) {
            stages.push('Single-pass Hessian calibration + KLD reference on GPU(s) ' + state.gpus.join(', '));
        } else if (state.runCalibration && !state.stripCalib && !state.savedCalibID) {
            stages.push('Hessian calibration on GPU(s) ' + state.gpus.join(', '));
        } else if (state.runKLD) {
            stages.push('KLD reference recording on GPU(s) ' + state.gpus.join(', '));
        }
        stages.push('Convert with rad-convert (' + (state.useGPUConvert ? ('GPU(s) ' + state.gpus.join(', ') + ', ') : 'CPU, ') + (state.stripCalib ? 'RTN fallback' : (state.selectedRecipeName || 'custom recipe')) + (draftLabel ? (', + draft ' + draftLabel) : '') + ')');
        stages.push('Promote atomically to <models>/rad/local--' + state.outputSlug + '/' + state.outputFilename);
        if (state.runKLD) stages.push('Score promoted .rad with KLD verification');

        const rev = byId('cw-review-summary');
        if (rev) {
            rev.innerHTML = '<strong>Planned stages (' + (needsGPU ? '1 batched GPU swap window' : '0 GPU swaps — main Radiance stays hot') + '):</strong><ol style="margin:0.4rem 0 0 1.25rem;">' +
                stages.map(s => '<li>' + escapeHTML(s) + '</li>').join('') + '</ol>';
        }

        const diskBox = byId('cw-disk-summary');
        if (diskBox && state.inspectData) {
            if (state.inspectData.disk_error) {
                diskBox.innerHTML = '<strong style="color:var(--pico-del-color);">Disk check failed: ' + escapeHTML(state.inspectData.disk_error) + '</strong>';
            } else if (state.inspectData.disk) {
                const availGB = (state.inspectData.disk.models_avail_bytes / (1024 ** 3)).toFixed(1);
                diskBox.innerHTML = '<span style="color:var(--pico-ins-color);">Disk space OK</span> (' + availGB + ' GiB free on models volume).';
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

        const check = canSubmitStep4(state, state.inspectData);
        const startBtn = byId('cw-start-btn');
        if (startBtn) startBtn.disabled = !check.ok;
        if (!check.ok) showError(check.reason);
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
            archEl.textContent = archs.length
                ? 'Supported LLM plugins in this image (' + archs.length + '): ' + archs.slice(0, 14).join(', ') + (archs.length > 14 ? '…' : '')
                : 'Probed image architectures will appear once an image is selected.';
        }

        const f = state.discoverFilter || 'all';
        let items = [];
        const seen = new Set();
        (d.curated || []).forEach(m => {
            seen.add((m.repo || '').toLowerCase());
            items.push(m);
        });
        (d.hf_results || []).forEach(m => {
            if (!seen.has((m.repo || '').toLowerCase())) items.push(m);
        });

        items = items.filter(m => {
            if (f === 'tp1') return m.min_tp === 1;
            if (f === 'multi') return m.min_tp >= 2;
            if (f === 'rtn') return !m.needs_calib && m.source !== 'huggingface';
            if (f === 'calib') return Boolean(m.needs_calib);
            return true;
        });

        if (d.search_error) {
            box.innerHTML = '<small style="color:var(--pico-del-color);">HF search failed: ' + escapeHTML(d.search_error) + '</small>';
            return;
        }
        if (!items.length) {
            box.innerHTML = '<small class="convert-muted">No matching models found. Try another search term or switch filters.</small>';
            return;
        }
        box.innerHTML = '';
        items.forEach(m => {
            const row = document.createElement('div');
            row.style.cssText = 'display:flex;justify-content:space-between;align-items:center;gap:0.6rem;padding:0.45rem 0.6rem;border:1px solid var(--pico-muted-border-color);border-radius:var(--pico-border-radius);';
            const badges = [];
            if (m.params_label) badges.push(m.params_label);
            if (m.min_tp) badges.push('tp≥' + m.min_tp);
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
                '</div>' +
                '<button type="button" class="outline" style="width:auto;margin:0;padding:0.2rem 0.6rem;font-size:0.78rem;flex-shrink:0;">Use</button>';
            row.querySelector('button').onclick = () => api.pickDiscoveredRepo(m.repo);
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
            try {
                const url = '/api/radiance/convert/discover?image=' + encodeURIComponent(state.image || '') +
                    (q ? '&q=' + encodeURIComponent(q) : '');
                const resp = await fetch(url);
                const data = await resp.json();
                if (!resp.ok) throw new Error(data.error || ('HTTP ' + resp.status));
                state.discoverData = data;
                if (q) state.discoverFilter = 'all';
                renderDiscoverList();
            } catch (err) {
                if (box) box.innerHTML = '<small style="color:var(--pico-del-color);">' + escapeHTML(err.message) + '</small>';
            }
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
            state.extraSetFlags = [];
            const dInp = byId('cw-draft-hf-repo');
            if (dInp) dInp.value = '';
            const dDet = byId('cw-draft-details');
            if (dDet) dDet.open = false;
            updateDraftHFLink();
            setStep(1);
            dlg.showModal();
            await loadWizardLookups();
        },

        closeWizard() {
            byId('convert-wizard-dialog')?.close();
        },

        toggleAdvanced() {
            const on = Boolean(byId('cw-advanced-toggle')?.checked);
            const panel = byId('cw-advanced-panel');
            if (panel) panel.hidden = !on;
            const advSel = byId('cw-reuse-rad-adv');
            if (advSel) advSel.value = byId('cw-reuse-rad')?.value || '';
        },

        inspectSource,

        async recheckCustomRecipe() {
            const txt = byId('cw-recipe-text')?.value || '';
            await inspectSource(txt);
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
                await inspectSource(byId('cw-advanced-toggle')?.checked ? state.recipeText : '');
                renderStep4Review();
                setStep(4);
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
            if (res.needsReinspect) {
                const custom = adv.custom_recipe_text && !adv.custom_recipe_error ? adv.custom_recipe_text : '';
                await inspectSource(custom);
                applyAdviceToState(state, adv, state.inspectData?.fit_plan?.candidates || [], state.allGPUs);
            }
            renderGPUCheckboxes(state.inspectData?.presets);

            // Sync DOM controls in Step 3 to match state.
            const freshCands = (state.inspectData?.fit_plan?.candidates || []).slice(0, 6);
            const matchIdx = freshCands.findIndex(c => c.recipe && c.recipe.name === state.selectedRecipeName);
            if (matchIdx >= 0) {
                const radio = document.querySelector('input[name="cw-recipe-pick"][value="' + matchIdx + '"]');
                if (radio) radio.checked = true;
                selectCandidate(freshCands[matchIdx]);
                // Restore assistant's explicit calibration/KLD/strip choices after selectCandidate's defaults.
                applyAdviceToState(state, adv, freshCands, state.allGPUs);
            }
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
                        name: (mode === 'format' ? 'Formatted custom' : 'Starter + ' + (byId('cw-assistant-goal')?.value || 'domain')),
                        jsonl: data.jsonl,
                        blend_base_id: mode === 'format' ? '' : 'starter',
                    }),
                });
                const saved = await saveResp.json();
                if (!saveResp.ok) throw new Error(saved.error || 'Could not save corpus');
                const sel = byId('cw-corpus-select');
                if (sel) {
                    const opt = document.createElement('option');
                    opt.value = saved.id;
                    opt.textContent = saved.name + ' (' + saved.lines + ' prompts)';
                    sel.appendChild(opt);
                    sel.value = saved.id;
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
            const payload = buildJobPayload(state);
            try {
                const resp = await fetch('/api/radiance/convert/jobs', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify(payload),
                });
                const data = await resp.json();
                if (!resp.ok) throw new Error(data.error || ('HTTP ' + resp.status));
                api.closeWizard();
                if (typeof htmx !== 'undefined') htmx.trigger(document.body, 'convertJobsChanged');
                api.watchLogs(data.id);
            } catch (err) {
                showError(err.message);
            }
        },

        watchLogs(jobID) {
            if (!jobID) return;
            if (state.logES) { state.logES.close(); state.logES = null; }
            state.logJobID = jobID;
            const pre = byId('convert-log-output');
            const lbl = byId('convert-log-job-label');
            if (lbl) lbl.textContent = '(' + jobID + ')';
            if (pre) pre.textContent = '';
            if (typeof EventSource === 'undefined') return;
            const es = new EventSource('/api/radiance/convert/jobs/' + encodeURIComponent(jobID) + '/logs');
            es.onmessage = ev => {
                if (!pre) return;
                pre.textContent += ev.data + '\n';
                pre.scrollTop = pre.scrollHeight;
            };
            es.onerror = () => { es.close(); if (state.logES === es) state.logES = null; };
            state.logES = es;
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
            const modRes = await fetch('/api/radiance/convert/assistant/models').then(r => r.json()).catch(() => ({ models: [] }));
            populateAssistantSelect('cd-assistant-model', modRes.models || []);
            byId('convert-diagnose-dialog')?.showModal();
        },

        async runDiagnose() {
            const st = byId('cd-status');
            const res = byId('cd-result');
            st.textContent = 'Analyzing failure logs...';
            res.hidden = true;
            try {
                const diag = await callAssistantWithRestorePoll(fetch, '/api/radiance/convert/assistant/diagnose', {
                    model: byId('cd-assistant-model')?.value || 'default',
                    job_id: state.diagnoseJobID,
                }, (_inst, msg) => { st.textContent = msg; });
                st.textContent = '';
                res.hidden = false;
                let html = '<p><strong>' + escapeHTML(diag.summary) + '</strong></p><p>' + escapeHTML(diag.root_cause) + '</p>';
                (diag.suggested_fixes || []).forEach((fix, idx) => {
                    html += '<div style="padding:0.5rem;border:1px solid var(--pico-muted-border-color);border-radius:var(--pico-border-radius);margin-bottom:0.4rem;">' +
                        '<strong>' + escapeHTML(fix.title) + '</strong><br><small>' + escapeHTML(fix.explanation) + '</small>';
                    if (fix.patch) {
                        html += '<div style="margin-top:0.35rem;"><button type="button" class="outline" style="width:auto;margin:0;padding:0.2rem 0.6rem;font-size:0.8rem;" data-apply-fix="' + idx + '">Apply fix &amp; Resume</button></div>';
                    }
                    html += '</div>';
                });
                res.innerHTML = html;
                (diag.suggested_fixes || []).forEach((fix, idx) => {
                    const btn = res.querySelector('[data-apply-fix="' + idx + '"]');
                    if (btn && fix.patch) {
                        btn.onclick = () => api.applyFixAndResume(state.diagnoseJobID, fix.patch);
                    }
                });
            } catch (err) {
                st.innerHTML = '<span style="color:var(--pico-del-color);">' + escapeHTML(err.message) + '</span>';
            }
        },

        async applyFixAndResume(jobID, patch) {
            const pResp = await fetch('/api/radiance/convert/jobs/' + encodeURIComponent(jobID), {
                method: 'PATCH',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify(patch),
            });
            if (!pResp.ok) {
                const d = await pResp.json();
                byId('cd-status').textContent = 'Patch failed: ' + (d.error || pResp.status);
                return;
            }
            const rResp = await fetch('/api/radiance/convert/jobs/' + encodeURIComponent(jobID) + '/resume', { method: 'POST' });
            if (!rResp.ok) {
                const d = await rResp.json();
                byId('cd-status').textContent = 'Resume failed: ' + (d.error || rResp.status);
                return;
            }
            byId('convert-diagnose-dialog')?.close();
            if (typeof htmx !== 'undefined') htmx.trigger(document.body, 'convertJobsChanged');
            api.watchLogs(jobID);
        },

        async openPublish(jobID, slug) {
            if (state.publishTimer) { clearInterval(state.publishTimer); state.publishTimer = null; }
            state.publishJobID = jobID;
            byId('cp-job-label').textContent = '(' + jobID + ')';
            const errEl = byId('cp-error');
            if (errEl) { errEl.hidden = true; errEl.textContent = ''; }
            byId('cp-private').checked = true;
            byId('cp-progress-box').hidden = true;
            byId('cp-cancel-upload-btn').hidden = true;
            setPublishButtonBusy(false);
            byId('convert-publish-dialog')?.showModal();

            // Check if an upload for this job is already in flight so reopening
            // the dialog immediately re-attaches to its live progress banner.
            let activeStatus = null;
            try {
                const stResp = await fetch('/api/radiance/convert/jobs/' + encodeURIComponent(jobID) + '/publish/status');
                if (stResp.ok) {
                    const st = await stResp.json();
                    if (st && st.status === 'uploading') {
                        activeStatus = st;
                        setPublishButtonBusy(true, 'Uploading…');
                        byId('cp-cancel-upload-btn').hidden = false;
                        applyPublishProgressUI(st);
                        api.pollPublishStatus(jobID);
                    }
                }
            } catch (_) {}

            const modRes = await fetch('/api/radiance/convert/assistant/models').then(r => r.json()).catch(() => ({ models: [] }));
            populateAssistantSelect('cp-assistant-model', modRes.models || []);

            let defaultRepo = (activeStatus && activeStatus.repo_id) || ((slug || 'model') + '-rad');
            if (!activeStatus || !activeStatus.repo_id) {
                try {
                    const whoResp = await fetch('/api/radiance/convert/publish/whoami');
                    const who = await whoResp.json();
                    if (!whoResp.ok) {
                        errEl.textContent = who.error || 'Hugging Face token cannot publish.';
                        errEl.hidden = false;
                    } else if (who.username) {
                        defaultRepo = who.username + '/' + defaultRepo;
                    }
                } catch (e) {
                    errEl.textContent = e.message;
                    errEl.hidden = false;
                }
            }
            byId('cp-repo-id').value = defaultRepo;

            try {
                const rmResp = await fetch('/api/radiance/convert/jobs/' + encodeURIComponent(jobID) + '/readme', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ repo_id: defaultRepo }),
                });
                const rm = await rmResp.json();
                if (rmResp.ok) byId('cp-readme').value = rm.markdown || '';
            } catch (_) {}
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
            const errEl = byId('cp-error');
            errEl.hidden = true;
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
                const resp = await fetch('/api/radiance/convert/jobs/' + encodeURIComponent(state.publishJobID) + '/publish', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify(payload),
                });
                const data = await resp.json();
                if (!resp.ok) throw new Error(data.error || ('HTTP ' + resp.status));
                setPublishButtonBusy(true, 'Uploading…');
                byId('cp-cancel-upload-btn').hidden = false;
                if (typeof htmx !== 'undefined') htmx.trigger(document.body, 'convertJobsChanged');
                api.pollPublishStatus(state.publishJobID);
            } catch (err) {
                setPublishButtonBusy(false);
                byId('cp-progress-box').hidden = true;
                errEl.textContent = err.message;
                errEl.hidden = false;
            }
        },

        pollPublishStatus(jobID) {
            if (state.publishTimer) clearInterval(state.publishTimer);
            const tick = async () => {
                try {
                    const st = await fetch('/api/radiance/convert/jobs/' + encodeURIComponent(jobID) + '/publish/status').then(r => r.json());
                    applyPublishProgressUI(st);
                    if (st.status === 'uploading') {
                        return;
                    }
                    clearInterval(state.publishTimer);
                    state.publishTimer = null;
                    byId('cp-cancel-upload-btn').hidden = true;
                    setPublishButtonBusy(false);
                    if (typeof htmx !== 'undefined') htmx.trigger(document.body, 'convertJobsChanged');
                    if (st.status !== 'done' && st.error) {
                        const errEl = byId('cp-error');
                        errEl.textContent = st.error;
                        errEl.hidden = false;
                    }
                } catch (_) {}
            };
            tick();
            state.publishTimer = setInterval(tick, 1500);
        },

        async cancelPublish() {
            const btn = byId('cp-cancel-upload-btn');
            if (btn) { btn.disabled = true; btn.setAttribute('aria-busy', 'true'); }
            await fetch('/api/radiance/convert/jobs/' + encodeURIComponent(state.publishJobID) + '/publish/cancel', { method: 'POST' });
            if (btn) { btn.disabled = false; btn.removeAttribute('aria-busy'); }
        },

        async openHandoff(jobID, filename, tp) {
            const newURL = '/server?add_radiance_convert=' + encodeURIComponent(jobID) + '#radiance';
            let instances = [];
            try {
                const resp = await fetch('/api/radiance/instances');
                if (resp.ok) {
                    const data = await resp.json();
                    instances = Array.isArray(data) ? data : (data.instances || []);
                }
            } catch (_) {}

            const dlg = byId('convert-handoff-dialog');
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
            if (logBtn) api.watchLogs(logBtn.getAttribute('data-convert-logs'));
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
                if (state.publishTimer) {
                    clearInterval(state.publishTimer);
                    state.publishTimer = null;
                }
            });
        }
    }

    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        global.radConvert = api;
    }
})(typeof window !== 'undefined' ? window : globalThis);
