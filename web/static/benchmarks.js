// Benchmarks page (benchmarks.html): the run list (filter, collapse,
// compare, visualize, export, delete), the job list (bulk selection,
// cancel, retry, delete), the About and "Save as a profile" dialogs, and
// the batch job form with its parameter controls and matrix count.
//
// The page's markup and the partials it loads (benchmark_list, job_list,
// job_detail, job_form, benchmark_form, bench_use) call the handlers by
// name, so those are put on window. Under node (web/jstest) the module
// exports every function instead and wires nothing to the page.
(function () {
    // --- Benchmark list: collapse/expand a single model group ---
    function toggleBenchGroup(header) {
        if (!header) return;
        var collapsed = header.classList.toggle('collapsed');
        var caret = header.querySelector('.caret');
        if (caret) caret.textContent = collapsed ? '▸' : '▾';
        var root = header.parentElement;
        if (!root) return;
        var name = header.dataset.model || '';
        root.querySelectorAll('tbody.bench-row-group').forEach(function(tb) {
            if ((tb.dataset.model || '') === name) {
                tb.style.display = collapsed ? 'none' : '';
            }
        });
    }

    function benchContainer(btn) {
        return btn && btn.closest ? btn.closest('.bench-runs-container') : null;
    }

    function collapseAllBenchGroups(btn) {
        var root = benchContainer(btn);
        if (!root) return;
        root.querySelectorAll('tbody.bench-group-header').forEach(function(h) {
            if (!h.classList.contains('collapsed')) toggleBenchGroup(h);
        });
    }

    function expandAllBenchGroups(btn) {
        var root = benchContainer(btn);
        if (!root) return;
        root.querySelectorAll('tbody.bench-group-header').forEach(function(h) {
            if (h.classList.contains('collapsed')) toggleBenchGroup(h);
        });
    }

    // checkedIDs returns the comma-joined values of the boxes matching
    // selector under root, or "" after telling the user, in the page's error
    // notice, when fewer than two are checked. Runs and job cells are two
    // selection surfaces with the same actions, so both go through here.
    var selectionNoticeShown = false;
    function checkedIDs(root, selector, noun, verb) {
        if (!root) return '';
        var checks = root.querySelectorAll(selector + ':checked');
        if (checks.length < 2) {
            showError('Select at least 2 ' + noun + ' to ' + verb + '.', root);
            selectionNoticeShown = true;
            return '';
        }
        if (selectionNoticeShown) { hideError(); selectionNoticeShown = false; }
        return Array.from(checks).map(function(c){return c.value;}).join(',');
    }

    // showComparison loads the comparison table for ids below the lists.
    // htmx.ajax (not raw fetch + innerHTML) so the inline <script> in the
    // compare partial actually runs — innerHTML doesn't execute scripts.
    function showComparison(ids) {
        var view = document.getElementById('comparison-view');
        htmx.ajax('GET', '/api/benchmarks/compare?ids=' + encodeURIComponent(ids), {target: view, swap: 'innerHTML'})
            .then(function(){ view.scrollIntoView({behavior:'smooth'}); });
    }

    // The charts are their own PAGE — only it loads the plotting library,
    // which is larger than everything else this application serves put
    // together, so the pages people use all day never load it. It navigates
    // in the current tab: "Back to benchmarks" (or the browser back button)
    // returns here, rather than leaving a pile of chart tabs behind.
    function openVisualization(ids) {
        window.location.href = '/benchmarks/visualize?ids=' + encodeURIComponent(ids);
    }

    function compareSelectedRuns(btn) {
        var ids = checkedIDs(benchContainer(btn), '.bench-check', 'benchmarks', 'compare');
        if (ids) showComparison(ids);
    }

    function visualizeSelectedRuns(btn) {
        var ids = checkedIDs(benchContainer(btn), '.bench-check', 'benchmarks', 'visualize');
        if (ids) openVisualization(ids);
    }

    function exportSelectedRuns(btn, format) {
        var root = benchContainer(btn);
        if (!root) return;
        var checks = root.querySelectorAll('.bench-check:checked');
        if (checks.length === 0) { alert('Select benchmarks to export.'); return; }
        var ids = Array.from(checks).map(function(c){return c.value;}).join(',');
        var fmt = format || 'csv';
        window.location = '/api/benchmarks/export?ids=' + ids + '&format=' + fmt;
    }

    function deleteSelectedRuns(btn) {
        var root = benchContainer(btn);
        if (!root) return;
        var checks = root.querySelectorAll('.bench-check:checked');
        if (checks.length === 0) { alert('Select benchmarks to delete.'); return; }
        if (!confirm('Delete '+checks.length+' benchmark(s)?')) return;
        var ids = Array.from(checks).map(function(c){return c.value;}).join(',');
        apiCall('/api/benchmarks/batch-delete?ids='+encodeURIComponent(ids), {method:'DELETE',headers:{'HX-Request':'true'}}, 'Delete failed')
            .then(function(){
                document.body.dispatchEvent(new CustomEvent('jobChanged'));
            }, function(){});
    }

    function filterBenchmarks(input, q) {
        q = (q || '').trim().toLowerCase();
        var root = benchContainer(input);
        if (!root) return;

        var rows = root.querySelectorAll('tbody.bench-row-group');
        var headers = root.querySelectorAll('tbody.bench-group-header');

        var matchingByModel = {};
        rows.forEach(function(tb) {
            var matches = !q || (tb.dataset.search || '').indexOf(q) !== -1;
            tb._matches = matches;
            if (matches) matchingByModel[tb.dataset.model || ''] = true;
        });

        var setExpanded = function(header, expanded) {
            if (expanded) header.classList.remove('collapsed');
            else header.classList.add('collapsed');
            var caret = header.querySelector('.caret');
            if (caret) caret.textContent = expanded ? '▾' : '▸';
        };

        // While filtering, expand matching groups so hits are visible. On
        // clear, leave the user's manual collapse state alone.
        if (q) {
            headers.forEach(function(h) {
                setExpanded(h, !!matchingByModel[h.dataset.model || '']);
            });
        }

        var collapsed = {};
        headers.forEach(function(h) {
            collapsed[h.dataset.model || ''] = h.classList.contains('collapsed');
        });

        headers.forEach(function(h) {
            var name = h.dataset.model || '';
            h.style.display = (!q || matchingByModel[name]) ? '' : 'none';
        });
        rows.forEach(function(tb) {
            var name = tb.dataset.model || '';
            tb.style.display = (tb._matches && !collapsed[name]) ? '' : 'none';
        });
    }


    // --- About Benchmarks modal: lazy-loads its content on first open so
    //     the preset table + sample commands stay in sync with whatever the
    //     server is currently configured to do.
    function openBenchHelp() {
        var dialog = document.getElementById('bench-help');
        var slot = document.getElementById('bench-about-slot');
        if (!slot.dataset.loaded) {
            // Marked loaded only on success, so a failed load is tried again
            // on the next open.
            apiCall('/api/benchmarks/about', {headers:{'HX-Request':'true'}}, 'Loading the benchmark help failed')
                .then(function(r){ return r.text(); })
                .then(function(html){ slot.innerHTML = html; slot.dataset.loaded = '1'; })
                .catch(function(){ /* apiCall has already shown the error */ });
        }
        dialog.showModal();
    }

    // --- "Use" on a cell: save the run's settings as a profile ---
    function openBenchUse(runID) {
        var slot = document.getElementById('bench-use-slot');
        slot.innerHTML = 'Loading…';
        document.getElementById('bench-use-modal').showModal();
        htmx.ajax('GET', '/api/benchmarks/'+encodeURIComponent(runID)+'/use', {target: slot, swap: 'innerHTML'});
    }
    // benchUseCheckName says when the typed name replaces a profile the model
    // already has. Names match the way the server matches them: ignoring case
    // and runs of spaces.
    function benchUseCheckName(input) {
        if (!input) return;
        var note = document.getElementById('bench-use-replaces');
        var fold = function(v){ return v.trim().split(/\s+/).join(' ').toLowerCase(); };
        var typed = fold(input.value), hit = '';
        document.querySelectorAll('#bench-use-existing option').forEach(function(o){
            if (fold(o.value) === typed) hit = o.value;
        });
        note.hidden = !hit;
        note.textContent = hit ? 'This replaces the saved profile "' + hit + '".' : '';
    }

    // --- Job form modal ---
    // editingJobID is empty for a new job; set to a job ID when the modal
    // was opened via "Edit & Re-run" so submit chooses PUT over POST.
    var editingJobID = '';

    function openJobForm() {
        unmappedOverrides = {};
        editingJobID = '';
        loadJobForm('New Batch Job', null);
    }
    function openJobEditForm(id) {
        editingJobID = id;
        // The job JSON loads in parallel with the form, then pre-fills it.
        var job = apiCall('/api/benchmark-jobs/'+encodeURIComponent(id), {headers:{'Accept':'application/json'}}, 'Could not load the job')
            .then(function(r){ return r.json(); });
        loadJobForm('Edit Batch Job', job);
    }
    // loadJobForm opens the job modal and loads the form into it, pre-filled
    // from job (a promise of the job's JSON) when editing.
    function loadJobForm(title, job) {
        document.getElementById('job-form-title').textContent = title;
        var modal = document.getElementById('job-form-modal');
        var slot = document.getElementById('job-form-slot');
        slot.innerHTML = 'Loading…';
        var form = apiCall('/api/benchmark-jobs/form', {headers:{'HX-Request':'true'}}, 'Could not load the job form')
            .then(function(r){ return r.text(); });
        Promise.all([job, form]).then(function(arr) {
            slot.innerHTML = arr[1];
            htmx.process(slot);
            if (arr[0]) prefillJobForm(arr[0]);
            updateMatrixCount();
            updateKLReferenceRow();
        }).catch(function(e){
            slot.textContent = 'The form could not be loaded: ' + e.message;
        });
        modal.showModal();
    }
    function prefillJobForm(job) {
        var form = document.getElementById('new-job-form');
        if (!form) return;
        form.elements.name.value = job.name || '';
        form.elements.description.value = job.description || '';
        var setChecked = function(name, values) {
            var set = {};
            (values || []).forEach(function(v){ set[v] = true; });
            form.querySelectorAll('input[name='+name+']').forEach(function(c){ c.checked = !!set[c.value]; });
        };
        setChecked('model', job.model_ids);
        setChecked('build', job.build_ids);
        setChecked('preset', job.presets);
        prefillStarts(form, job.starts || {});
        // The KL reference dropdown: restore a saved explicit reference, or
        // leave the "automatic" default.
        var klSel = form.elements.kl_reference;
        if (klSel) klSel.value = job.kl_reference || '';
        // Rebuild the parameter controls from the job's stored shape. Saved
        // jobs still carry overrides and sweeps separately, so both are
        // folded back into one selection per parameter — a fixed override is
        // just a one-value selection.
        var selections = {};
        var ov = job.overrides || {};
        // Overrides the form has no control for (e.g. draft_model_path, which
        // is settable via the JSON API but not sweepable). Carried through
        // untouched on save so editing a job's name can't silently delete a
        // setting the form can't display.
        unmappedOverrides = {};
        Object.keys(ov).forEach(function(field){
            var v = ov[field];
            if (v === null || v === undefined) return;
            if (typeof v === 'boolean') v = v ? 'true' : 'false';
            if (!form.querySelector('.param-row[data-param="'+field+'"]')) {
                unmappedOverrides[field] = v;
                return;
            }
            selections[field] = [String(v)];
        });
        (job.sweeps || []).forEach(function(axis){
            selections[axis.field] = (axis.values || []).map(String);
        });

        paramRows(form).forEach(function(row){
            var name = row.getAttribute('data-param');
            var values = selections[name] || [];

            var text = row.querySelector('[data-param-text]');
            if (text) {
                var sep = row.getAttribute('data-sep') || ',';
                text.value = values.join(sep === ',' ? ',' : ' ' + sep + ' ');
                return;
            }

            // Match numerically where both sides parse as numbers: a stored
            // 1.0 arrives from JSON as the number 1, whose string form is
            // "1" and matches no "1.0" checkbox. Without this, editing turns
            // a curated choice into a spurious custom entry — and ticking
            // the visible one too would sweep "1" against "1.0", two cells
            // measuring the same thing.
            var wanted = values.slice();
            row.querySelectorAll('.param-value').forEach(function(c){
                var hit = wanted.findIndex(function(v){ return numEq(v, c.value); });
                c.checked = hit !== -1;
                if (hit !== -1) wanted.splice(hit, 1);
            });
            // Values the curated list doesn't offer. These must still appear
            // and stay selected — dropping them silently deleted the setting
            // from the job when the user edited anything else.
            wanted.forEach(function(v){ addParamValue(row, v); });
            var inherit = row.querySelector('.param-inherit');
            if (inherit) inherit.checked = values.length === 0;
            syncParamRow(row);
        });

        // Open the parameters pane when the job actually sets something, so
        // an edit shows what it's editing without an extra click.
        if (Object.keys(selections).length > 0) {
            var pane = form.querySelector('details');
            if (pane) pane.open = true;
        }
        // Tweak submit button label so it reads natural in edit mode.
        var btn = document.getElementById('job-submit-btn');
        if (btn) btn.textContent = 'Save & Re-run';
    }
    // Overrides with no matching form control, preserved across an edit.
    var unmappedOverrides = {};

    // ---- Starting points ----------------------------------------------------
    // A model with saved profiles lists them under its checkbox, next to
    // "Current settings". Each checked item becomes its own set of cells.

    // prefillStarts checks the starting points a saved job measures. A job
    // saved before profiles could be compared has none, which means current
    // settings only. A profile deleted since the job was saved is listed,
    // unchecked and disabled, so the edit shows what it will drop.
    function prefillStarts(form, starts) {
        form.querySelectorAll('.start-list').forEach(function(list){
            var model = list.getAttribute('data-model');
            var want = starts[model] || [''];
            var found = {};
            list.querySelectorAll('input[name=start]').forEach(function(c){
                c.checked = want.indexOf(c.value) !== -1;
                found[c.value] = true;
            });
            want.forEach(function(name){
                if (found[name]) return;
                var label = document.createElement('label');
                label.title = 'This profile no longer exists. Saving the job removes its cells; their results move to Ad-Hoc Runs.';
                label.style.color = 'var(--pico-muted-color)';
                var box = document.createElement('input');
                box.type = 'checkbox';
                box.disabled = true;
                label.appendChild(box);
                var text = document.createElement('span');
                text.textContent = name + ' (deleted — will be removed on save)';
                label.appendChild(text);
                list.appendChild(label);
            });
        });
    }

    // checkedModelStarts maps each checked model that has a starting-point
    // list to the starting points checked in it. Models without saved
    // profiles are left out: they are measured from their current settings.
    function checkedModelStarts(form) {
        var checked = {};
        form.querySelectorAll('input[name=model]').forEach(function(m){
            if (m.checked) checked[m.value] = true;
        });
        var out = {};
        form.querySelectorAll('.start-list').forEach(function(list){
            var model = list.getAttribute('data-model');
            if (!checked[model]) return;
            out[model] = Array.from(list.querySelectorAll('input[name=start]'))
                .filter(function(c){ return c.checked; })
                .map(function(c){ return c.value; });
        });
        return out;
    }

    // profilesChosen is true when any checked model has a saved profile
    // checked. Parameters are then off: each profile runs exactly as saved.
    function profilesChosen(form) {
        var starts = checkedModelStarts(form);
        return Object.keys(starts).some(function(m){
            return starts[m].some(function(v){ return v !== ''; });
        });
    }

    // updateStartLists shows each checked model's starting points, marks a
    // profile saved on a build that is not checked, marks current settings
    // that are the same as a checked profile, and turns the parameter section
    // off while saved profiles are being compared.
    function updateStartLists() {
        var form = document.getElementById('new-job-form');
        if (!form) return;
        var builds = {}, models = {};
        form.querySelectorAll('input[name=build]').forEach(function(c){ if (c.checked) builds[c.value] = true; });
        form.querySelectorAll('input[name=model]').forEach(function(c){ if (c.checked) models[c.value] = true; });
        form.querySelectorAll('.start-list').forEach(function(list){
            list.hidden = !models[list.getAttribute('data-model')];
            var checkedNames = {};
            list.querySelectorAll('input[name=start]').forEach(function(c){
                if (c.checked) checkedNames[c.value] = true;
                var warn = c.parentElement.querySelector('.start-build-warn');
                if (warn) {
                    var build = c.getAttribute('data-build');
                    warn.hidden = !(c.checked && build && Object.keys(builds).length && !builds[build]);
                }
            });
            var current = Array.from(list.querySelectorAll('input[name=start]'))
                .find(function(c){ return c.value === ''; });
            var same = current && current.getAttribute('data-same-as');
            var sameWarn = current && current.parentElement.querySelector('.start-same-warn');
            if (sameWarn) sameWarn.hidden = !(current.checked && same && checkedNames[same]);
        });
        // First: it unchecks saved profiles, which unlocks the parameters.
        updateInstanceLimits(form);
        var locked = profilesChosen(form);
        var fields = document.getElementById('job-params-fields');
        if (fields) fields.disabled = locked;
        var note = document.getElementById('job-params-off');
        if (note) note.hidden = !locked;
    }

    // quickBenchModelChanged turns off, in the Quick Benchmark form, the
    // presets a fork, Radiance, Basalt or Strata model cannot take (the ones that turn
    // thinking off through a chat template, data-style) while one is
    // picked. A turned-off preset that was picked moves to the first one
    // left, so the form never sends a preset the server refuses.
    function quickBenchModelChanged(form) {
        if (!form) return;
        var model = form.querySelector('select[name=model_id]');
        var preset = form.querySelector('select[name=preset]');
        if (!model || !preset) return;
        var opt = model.options[model.selectedIndex];
        var engine = opt ? opt.getAttribute('data-engine') : 'router';
        var instance = engine && engine !== 'router';
        Array.from(preset.options).forEach(function(o){
            o.disabled = instance && !!o.getAttribute('data-style');
        });
        var cur = preset.options[preset.selectedIndex];
        if (cur && cur.disabled) {
            var first = Array.from(preset.options).find(function(o){ return !o.disabled; });
            if (first) {
                preset.value = first.value;
                preset.dispatchEvent(new Event('change'));
            }
        }
    }

    // instanceModelsChosen is true when a checked model is a fork instance, or
    // a Radiance, Basalt or Strata model, rather than a llama.cpp model.
    function instanceModelsChosen(form) {
        return Array.from(form.querySelectorAll('input[name=model]')).some(function(c){
            var e = c.getAttribute('data-engine');
            return c.checked && e && e !== 'router';
        });
    }

    // updateInstanceLimits turns off what fork, Radiance, Basalt and Strata models
    // cannot take while one is checked: capability presets, the presets that turn
    // thinking off through a chat template (data-style), saved profiles and
    // every parameter that is not a sampling setting. Unchecking the last one turns
    // them on again. Turned-off choices are unchecked, so they are not sent;
    // the server refuses such a job anyway.
    function updateInstanceLimits(form) {
        var on = instanceModelsChosen(form);
        var note = document.getElementById('job-instance-note');
        if (note) note.hidden = !on;
        form.querySelectorAll('input[name=preset]').forEach(function(c){
            if (c.getAttribute('data-source') !== 'capability' && !c.getAttribute('data-style')) return;
            if (on) c.checked = false;
            c.disabled = on;
        });
        form.querySelectorAll('input[name=start]').forEach(function(c){
            if (c.value === '') return;               // current settings stay
            if (on) c.checked = false;
            c.disabled = on;
        });
        paramRows(form).forEach(function(row){
            if (row.getAttribute('data-sampling')) return;
            if (on) row.setAttribute('data-off', '1'); else row.removeAttribute('data-off');
            row.hidden = on;
        });
    }
    function closeJobForm() {
        document.getElementById('job-form-modal').close();
    }
    // ---- Parameter controls -------------------------------------------------
    // One control per parameter: no selection means "use each model's saved
    // value", one value fixes it for the job, several sweep it. There is no
    // separate override concept — having both was two names for one question,
    // and setting both left one of them silently ignored.

    function paramRows(form) {
        return Array.from(form.querySelectorAll('.param-row'));
    }

    // Values a row currently contributes. Free-text rows split on the
    // parameter's own separator, matching how the Go parser splits them.
    function paramValues(row) {
        var text = row.querySelector('[data-param-text]');
        if (text) {
            var sep = row.getAttribute('data-sep') || ',';
            return text.value.split(sep).map(function(v){return v.trim();}).filter(Boolean);
        }
        var inherit = row.querySelector('.param-inherit');
        if (inherit && inherit.checked) return [];
        return Array.from(row.querySelectorAll('.param-value:checked')).map(function(c){return c.value;});
    }

    // "Use model's saved value" is mutually exclusive with picking values:
    // selecting both would be asking for the default and an override at once.
    function onParamInheritToggle(cb) {
        var row = cb.closest('.param-row');
        if (cb.checked) {
            row.querySelectorAll('.param-value').forEach(function(c){ c.checked = false; });
        }
        syncParamRow(row);
    }

    // updateSpecValue re-encodes a speculative mode's checkbox value from
    // its settings inputs and its n-gram assist dropdown:
    // "mode+assist:key=value,..." with empty inputs omitted (empty = use the
    // model's saved value), bare mode names when all are empty. Editing a
    // setting selects the mode, since editing expresses intent to use it.
    //
    // "+" joins the two modes because the field's value separator is ",",
    // which already splits one cell's value from the next.
    function updateSpecValue(input) {
        var box = input.closest('.spec-params');
        var row = input.closest('.param-row');
        if (!box || !row) return;
        var mode = box.getAttribute('data-mode');

        // Reveal only the selected assist's settings, so a mode the user did
        // not choose cannot contribute its defaults to the encoded value.
        var sel = box.querySelector('.spec-assist-select');
        var assist = sel ? sel.value : '';
        box.querySelectorAll('.spec-assist-params').forEach(function (d) {
            d.hidden = d.getAttribute('data-assist') !== assist;
        });

        var pairs = [];
        box.querySelectorAll('.spec-param-input').forEach(function (inp) {
            var hiddenBlock = inp.closest('.spec-assist-params');
            if (hiddenBlock && hiddenBlock.hidden) return;
            var v = (inp.value || '').trim();
            if (v !== '') pairs.push(inp.getAttribute('data-key') + '=' + v);
        });

        var cb = Array.from(row.querySelectorAll('.param-value'))
            .find(function (c) { return c.getAttribute('data-mode') === mode; });
        if (!cb) return;
        var names = assist ? mode + '+' + assist : mode;
        cb.value = pairs.length ? names + ':' + pairs.join(',') : names;
        if (!cb.checked) {
            cb.checked = true;
            onParamValueToggle(cb);
        } else {
            syncParamRow(row);
        }
        updateMatrixCount();
    }

    function onParamValueToggle(cb) {
        var row = cb.closest('.param-row');
        var inherit = row.querySelector('.param-inherit');
        if (cb.checked && inherit) inherit.checked = false;
        syncParamRow(row);
    }

    // Numeric equality that requires the *whole* string to be a number.
    // parseFloat would accept a prefix, making gpu_assign "0-1" equal to the
    // "0" choice and silently rewriting a dual-GPU job to single-GPU.
    function numEq(a, b) {
        if (a === b) return true;
        if (a === '' || b === '') return false;
        var na = Number(a), nb = Number(b);
        return !isNaN(na) && !isNaN(nb) && na === nb;
    }

    function addParamCustom(el) {
        var row = el.closest('.param-row');
        var input = row.querySelector('.param-custom-input');
        var raw = (input.value || '').trim();
        if (!raw) return;
        addParamValue(row, raw);
        input.value = '';
    }

    // addParamValue selects `raw` in a row, creating a checkbox when the
    // curated list doesn't offer one. Works whether or not the row has a
    // custom-entry box: parameters registered without one (spec_type, the
    // booleans) previously dropped any stored value the list didn't cover,
    // silently deleting the setting when the job was edited.
    function addParamValue(row, raw) {
        // Speculative decoding values restore onto their mode's checkbox and
        // settings inputs rather than becoming custom entries: the modes are
        // the "+"-joined text before ":", the settings are key=value pairs
        // after it. One of the two names owns the checkbox; the other, if
        // present, is the n-gram assist selected inside it.
        var specNames = raw.split(':')[0].trim().split('+').map(function (n) { return n.trim(); });
        var specCb = null, specMode = '';
        for (var si = 0; si < specNames.length; si++) {
            var found = Array.from(row.querySelectorAll('.param-value'))
                .find(function (c) { return c.getAttribute('data-mode') === specNames[si]; });
            if (!found) continue;
            // A draft choice owns the checkbox when both names are present,
            // since only a draft choice carries the assist dropdown.
            var foundBox = row.querySelector('.spec-params[data-mode="' + specNames[si] + '"]');
            var ownsAssist = !!(foundBox && foundBox.querySelector('.spec-assist-select'));
            if (!specCb || ownsAssist) {
                specCb = found;
                specMode = specNames[si];
            }
        }
        if (specCb) {
            var specAssist = specNames.filter(function (n) { return n !== specMode; })[0] || '';
            var box = row.querySelector('.spec-params[data-mode="' + specMode + '"]');
            if (box) {
                var settings = {};
                (raw.split(':')[1] || '').split(',').forEach(function (pair) {
                    var kv = pair.split('=');
                    if (kv.length === 2) settings[kv[0].trim()] = kv[1].trim();
                });
                var sel = box.querySelector('.spec-assist-select');
                if (sel) sel.value = specAssist;
                box.querySelectorAll('.spec-assist-params').forEach(function (d) {
                    d.hidden = d.getAttribute('data-assist') !== specAssist;
                });
                box.querySelectorAll('.spec-param-input').forEach(function (inp) {
                    var hiddenBlock = inp.closest('.spec-assist-params');
                    if (hiddenBlock && hiddenBlock.hidden) {
                        inp.value = '';
                        return;
                    }
                    var k = inp.getAttribute('data-key');
                    inp.value = (k in settings) ? settings[k] : '';
                });
            }
            specCb.value = raw;
            specCb.checked = true;
            var inh = row.querySelector('.param-inherit');
            if (inh) inh.checked = false;
            syncParamRow(row);
            return;
        }
        // Reuse an existing checkbox when the value is already offered, so
        // this can't create a duplicate the server would reject.
        var existing = Array.from(row.querySelectorAll('.param-value'))
            .find(function(c){ return numEq(c.value, raw); });
        if (existing) {
            existing.checked = true;
        } else {
            var label = document.createElement('label');
            var cb = document.createElement('input');
            cb.type = 'checkbox';
            cb.className = 'param-value';
            cb.value = raw;
            cb.checked = true;
            cb.setAttribute('data-param-value', row.getAttribute('data-param'));
            cb.onchange = function(){ onParamValueToggle(cb); };
            label.appendChild(cb);
            label.appendChild(document.createTextNode(' ' + raw + ' (custom)'));
            var custom = row.querySelector('.param-custom');
            if (custom) {
                custom.before(label);
            } else {
                var opts = row.querySelector('.param-options');
                if (opts) opts.appendChild(label);
            }
        }
        var inherit = row.querySelector('.param-inherit');
        if (inherit) inherit.checked = false;
        syncParamRow(row);
    }

    // Keeps the collapsed summary honest about what's selected, so the state
    // is readable without opening every dropdown.
    function syncParamRow(row) {
        var summary = row.querySelector('.param-summary');
        if (summary) {
            var values = paramValues(row);
            if (!values.length) {
                summary.textContent = "Use model's saved value";
                summary.removeAttribute('data-active');
            } else if (values.length === 1) {
                summary.textContent = values[0];
                summary.setAttribute('data-active', 'fixed');
            } else {
                summary.textContent = values.join(', ') + ' — sweep';
                summary.setAttribute('data-active', 'sweep');
            }
        }
        updateMatrixCount();
    }

    // The request shape: parameter → selected values. The server decides
    // which are fixed and which are swept, so the browser never has to.
    function readParams(form) {
        var params = {};
        paramRows(form).forEach(function(row){
            if (row.getAttribute('data-off')) return;   // off for instance models
            var values = paramValues(row);
            if (values.length) params[row.getAttribute('data-param')] = values;
        });
        return Object.keys(params).length ? params : null;
    }

    function fillUbatchLadder() {
        var form = document.getElementById('new-job-form');
        if (!form) return;
        var row = form.querySelector('.param-row[data-param="ubatch_size"]');
        if (!row) return;
        var wanted = ['64','128','256','512','1024','2048'];
        row.querySelectorAll('.param-value').forEach(function(c){
            c.checked = wanted.indexOf(c.value) !== -1;
        });
        var inherit = row.querySelector('.param-inherit');
        if (inherit) inherit.checked = false;
        var menu = row.querySelector('.param-menu');
        if (menu) menu.open = true;
        syncParamRow(row);
    }

    function updateMatrixCount() {
        var form = document.getElementById('new-job-form');
        if (!form) return;
        updateStartLists();
        var models = form.querySelectorAll('input[name=model]:checked').length;
        // Fork, Radiance, Basalt and Strata models run once per preset: no build,
        // starting point or sweep reaches them.
        var instances = Array.from(form.querySelectorAll('input[name=model]:checked')).filter(function(c){
            var e = c.getAttribute('data-engine');
            return e && e !== 'router';
        }).length;
        var routerModels = models - instances;
        // Each starting point multiplies its own model's cells, so the
        // starting points take the place of the model count.
        var starts = checkedModelStarts(form);
        var m = routerModels;
        var emptyModel = false;
        Object.keys(starts).forEach(function(id){
            m += starts[id].length - 1;
            if (!starts[id].length) emptyModel = true;
        });
        var locked = profilesChosen(form);
        var b = form.querySelectorAll('input[name=build]:checked').length;
        var presetChecks = form.querySelectorAll('input[name=preset]:checked');
        var p = presetChecks.length;
        var preview = document.getElementById('job-matrix-preview');
        var btn = document.getElementById('job-submit-btn');
        if (!(models && p && (b || !routerModels))) {
            preview.textContent = 'Select models, builds, and presets to compute the matrix size.';
            btn.disabled = true;
            return;
        }
        if (emptyModel) {
            preview.textContent = 'Check at least one starting point for each checked model: its current settings or a saved profile.';
            btn.disabled = true;
            return;
        }

        // The swept axes, with what each one costs. data-affects-eval marks
        // the parameters that reach the capability-evaluation command line;
        // capability presets collapse over everything else (one cell per
        // distinct eval-reaching configuration — the runner expands exactly
        // this way, so the estimate can't overcount).
        var sweeps = [];
        var reloadPoints = 1;
        var desc = '';
        paramRows(form).forEach(function(row){
            if (locked) return;                       // parameters are off while comparing profiles
            if (row.getAttribute('data-off')) return; // off for instance models
            var n = paramValues(row).length;
            if (n < 2) return;                        // one value fixes it, no extra cells
            sweeps.push({
                n: n,
                param: row.getAttribute('data-param'),
                affectsEval: !!row.getAttribute('data-affects-eval')
            });
            if (row.getAttribute('data-restarts')) reloadPoints *= n;
            desc += ' × ' + n + ' ' + row.getAttribute('data-param');
        });

        var cells = 0, collapsed = false, anyPerf = false;
        presetChecks.forEach(function(cb){
            var cap = cb.getAttribute('data-source') === 'capability';
            if (!cap) anyPerf = true;
            var mult = 1;
            sweeps.forEach(function(s){
                if (cap && !s.affectsEval) { collapsed = true; return; }
                mult *= s.n;
            });
            cells += m*b*mult;
        });
        cells += instances*p;

        var who = m === routerModels ? m+' models' : m+' starting points ('+routerModels+' models)';
        var text = who+' × '+b+' builds × '+p+' presets'+desc;
        if (instances) {
            text = (routerModels ? text+' + ' : '')+instances+' fork, Radiance, Basalt or Strata '+(instances===1?'model':'models')+' × '+p+' presets';
        }
        text += ' = '+cells+' cells';
        if (instances && sweeps.length) {
            preview.textContent = text+' — sweeps need llama.cpp models only; pick one value per parameter, or uncheck the fork, Radiance, Basalt and Strata models';
            btn.disabled = true;
            return;
        }
        if (collapsed) {
            text += ' (capability presets collapsed to their eval-relevant parameters)';
        }

        // Reloads are what make a sweep slow, so surface them next to the
        // cell count. Matches the runner: one reload per distinct
        // (model, config), amortized across presets. Capability cells run
        // with the router stopped, so they never reload.
        if (anyPerf && (locked || sweeps.length || form.querySelector('.param-summary[data-active]'))) {
            // A saved profile always loads its own settings; current settings
            // load only when a parameter is set.
            var profileStarts = 0;
            Object.keys(starts).forEach(function(id){
                profileStarts += starts[id].filter(function(v){ return v !== ''; }).length;
            });
            var reloads = locked ? profileStarts*b : m*b*reloadPoints;
            text += ' · ~'+reloads+' llama-server reload'+(reloads===1?'':'s');
        }
        preview.textContent = text;

        var max = parseInt(form.getAttribute('data-max-cells'), 10) || Infinity;
        if (cells > max) {
            preview.textContent = text+' — over the '+max+'-cell limit';
            btn.disabled = true;
            return;
        }
        btn.disabled = false;
    }

    // The KL reference model dropdown is only relevant when a kl-divergence
    // preset is checked; hidden by default.
    function updateKLReferenceRow() {
        var form = document.getElementById('new-job-form');
        var rowEl = document.getElementById('kl-reference-row');
        if (!form || !rowEl) return;
        var any = false;
        form.querySelectorAll('input[name=preset]').forEach(function(c){
            if (c.checked && c.getAttribute('data-kl') === '1') any = true;
        });
        rowEl.style.display = any ? '' : 'none';
    }
    function submitNewJob() {
        var form = document.getElementById('new-job-form');
        var err = document.getElementById('job-form-error');
        err.style.display = 'none';
        var picked = function(name){ return Array.from(form.querySelectorAll('input[name='+name+']:checked')).map(function(c){return c.value;}); };
        var payload = {
            name: form.elements.name.value.trim(),
            description: form.elements.description.value.trim(),
            model_ids: picked('model'),
            build_ids: picked('build'),
            presets: picked('preset'),
            params: readParams(form),
            overrides: Object.keys(unmappedOverrides).length ? unmappedOverrides : null,
        };
        // Saved profiles run exactly as saved, so the parameter choices are
        // kept in the form but not sent.
        var starts = checkedModelStarts(form);
        if (Object.keys(starts).length) payload.starts = starts;
        if (profilesChosen(form)) {
            payload.params = {};
            payload.overrides = null;
        }
        // Overrides with no control in the form are server settings, which
        // fork, Radiance, Basalt and Strata models do not take.
        if (instanceModelsChosen(form)) payload.overrides = null;
        var klSel = form.elements.kl_reference;
        if (klSel && klSel.value) payload.kl_reference = klSel.value;
        var isEdit = !!editingJobID;
        var url = isEdit ? '/api/benchmark-jobs/'+encodeURIComponent(editingJobID) : '/api/benchmark-jobs';
        var method = isEdit ? 'PUT' : 'POST';
        fetch(url, {method:method, headers:{'Content-Type':'application/json'}, body: JSON.stringify(payload)})
            .then(function(r){
                if (r.ok) {
                    closeJobForm();
                    document.body.dispatchEvent(new CustomEvent('jobChanged'));
                    return;
                }
                return r.text().then(function(t){ throw new Error(errorMessageFrom(r.status, t, r.headers.get('Content-Type'))); });
            }, function(){ throw new Error('The server could not be reached.'); })
            .catch(function(e){ err.textContent = e.message; err.style.display = ''; });
    }


    // --- Job actions ---
    // The job actions go through apiCall, so a refusal (for example a job
    // that is already running) shows its reason instead of doing nothing.
    function jobAction(url, method, what) {
        apiCall(url, {method: method}, what).then(function(){
            document.body.dispatchEvent(new CustomEvent('jobChanged'));
        }, function(){});
    }
    function cancelJob(id) {
        if (!confirm('Cancel job '+id+'?')) return;
        jobAction('/api/benchmark-jobs/'+encodeURIComponent(id)+'/cancel', 'POST', 'Cancel failed');
    }
    function retryFailed(id) {
        jobAction('/api/benchmark-jobs/'+encodeURIComponent(id)+'/retry-failed', 'POST', 'Retry failed');
    }
    function deleteJob(id, disposition) {
        var msg = disposition==='cascade' ? 'Delete job '+id+' AND its runs?' : 'Delete job '+id+' but keep runs (move to Ad-Hoc)?';
        if (!confirm(msg)) return;
        jobAction('/api/benchmark-jobs/'+encodeURIComponent(id)+'?runs='+disposition, 'DELETE', 'Delete failed');
    }
    // --- Bulk delete of jobs ---
    function jobSelectBoxes() {
        return Array.from(document.querySelectorAll('#job-list .job-select'));
    }
    function updateJobSelection() {
        var boxes = jobSelectBoxes();
        var n = boxes.filter(function(c){ return c.checked; }).length;
        var count = document.getElementById('job-bulk-count');
        if (count) count.textContent = n + ' selected';
        document.querySelectorAll('#job-list .job-bulk-btn').forEach(function(b){ b.disabled = n === 0; });
        // Ad-Hoc Runs and a running job have no checkbox; with nothing else
        // in the list there is nothing to select.
        var bar = document.querySelector('#job-list .job-bulk-bar');
        if (bar) bar.hidden = boxes.length === 0;
        var all = document.getElementById('job-select-all');
        if (all) {
            all.checked = n > 0 && n === boxes.length;
            all.indeterminate = n > 0 && n < boxes.length;
        }
    }
    function selectAllJobs(on) {
        jobSelectBoxes().forEach(function(c){ c.checked = on; });
        updateJobSelection();
    }
    function selectFinishedJobs() {
        var finished = {completed: true, failed: true, canceled: true};
        jobSelectBoxes().forEach(function(c){ c.checked = !!finished[c.dataset.status]; });
        updateJobSelection();
    }
    function deleteSelectedJobs(disposition) {
        var picked = jobSelectBoxes().filter(function(c){ return c.checked; });
        if (!picked.length) return;
        var runs = 0, autotune = 0;
        var names = picked.map(function(c){
            runs += parseInt(c.dataset.runs, 10) || 0;
            if (c.dataset.autotune) autotune++;
            return '  ' + c.dataset.name;
        });
        var shown = names.slice(0, 15);
        if (names.length > shown.length) shown.push('  … and ' + (names.length - shown.length) + ' more');
        var jobs = picked.length + ' job' + (picked.length === 1 ? '' : 's');
        var runText = runs + ' run' + (runs === 1 ? '' : 's');
        var msg = disposition === 'cascade'
            ? 'Delete ' + jobs + ' and their ' + runText + '?'
            : 'Delete ' + jobs + '? Their ' + runText + ' will move to Ad-Hoc Runs.';
        msg += '\n\n' + shown.join('\n');
        if (autotune) {
            msg += '\n\n' + autotune + ' of these ' + (autotune === 1 ? 'is a stage' : 'are stages') +
                ' of an autotune run. If that autotune run is resumed later, it measures the deleted stages again.';
        }
        if (!confirm(msg)) return;
        apiCall('/api/benchmark-jobs/delete', {
            method: 'POST',
            headers: {'Content-Type': 'application/json'},
            body: JSON.stringify({ids: picked.map(function(c){ return c.value; }), runs: disposition})
        }, 'Delete failed').then(function(r){
            return r.json().then(function(res){
                var skipped = Object.keys(res.skipped || {});
                if (skipped.length) {
                    var byID = {};
                    picked.forEach(function(c){ byID[c.value] = c.dataset.name; });
                    showError((res.deleted || []).length + ' deleted. These were not deleted: ' +
                        skipped.map(function(id){ return (byID[id] || id) + ' (' + res.skipped[id] + ')'; }).join('; '));
                }
            });
        }).then(function(){
            document.body.dispatchEvent(new CustomEvent('jobChanged'));
        }, function(){ /* apiCall has already shown the error */ });
    }

    // The job matrix and the ad-hoc run list are two separate selection
    // surfaces, each with its own checkboxes. Both need every action, or an
    // action reachable from one is invisible from the other — which is
    // where sweeps actually live, since a sweep is a job.
    function visualizeSelectedCells(btn) {
        var ids = checkedIDs(btn.closest('.job-detail'), '.cell-check', 'cells', 'visualize');
        if (ids) openVisualization(ids);
    }

    function compareSelectedCells(btn) {
        var ids = checkedIDs(btn.closest('.job-detail'), '.cell-check', 'cells', 'compare');
        if (ids) showComparison(ids);
    }

    var api = {
        toggleBenchGroup: toggleBenchGroup,
        benchContainer: benchContainer,
        collapseAllBenchGroups: collapseAllBenchGroups,
        expandAllBenchGroups: expandAllBenchGroups,
        checkedIDs: checkedIDs,
        showComparison: showComparison,
        openVisualization: openVisualization,
        compareSelectedRuns: compareSelectedRuns,
        visualizeSelectedRuns: visualizeSelectedRuns,
        exportSelectedRuns: exportSelectedRuns,
        deleteSelectedRuns: deleteSelectedRuns,
        filterBenchmarks: filterBenchmarks,
        openBenchHelp: openBenchHelp,
        openBenchUse: openBenchUse,
        benchUseCheckName: benchUseCheckName,
        openJobForm: openJobForm,
        openJobEditForm: openJobEditForm,
        loadJobForm: loadJobForm,
        prefillJobForm: prefillJobForm,
        prefillStarts: prefillStarts,
        checkedModelStarts: checkedModelStarts,
        profilesChosen: profilesChosen,
        updateStartLists: updateStartLists,
        quickBenchModelChanged: quickBenchModelChanged,
        instanceModelsChosen: instanceModelsChosen,
        updateInstanceLimits: updateInstanceLimits,
        closeJobForm: closeJobForm,
        paramRows: paramRows,
        paramValues: paramValues,
        onParamInheritToggle: onParamInheritToggle,
        updateSpecValue: updateSpecValue,
        onParamValueToggle: onParamValueToggle,
        numEq: numEq,
        addParamCustom: addParamCustom,
        addParamValue: addParamValue,
        syncParamRow: syncParamRow,
        readParams: readParams,
        fillUbatchLadder: fillUbatchLadder,
        updateMatrixCount: updateMatrixCount,
        updateKLReferenceRow: updateKLReferenceRow,
        submitNewJob: submitNewJob,
        jobAction: jobAction,
        cancelJob: cancelJob,
        retryFailed: retryFailed,
        deleteJob: deleteJob,
        jobSelectBoxes: jobSelectBoxes,
        updateJobSelection: updateJobSelection,
        selectAllJobs: selectAllJobs,
        selectFinishedJobs: selectFinishedJobs,
        deleteSelectedJobs: deleteSelectedJobs,
        visualizeSelectedCells: visualizeSelectedCells,
        compareSelectedCells: compareSelectedCells
    };
    if (typeof module !== 'undefined' && module.exports) {
        // The page state the tests have to see or set: the job being
        // edited, and the overrides the form has no control for.
        api.state = {
            get editingJobID() { return editingJobID; },
            set editingJobID(v) { editingJobID = v; },
            get unmappedOverrides() { return unmappedOverrides; },
            set unmappedOverrides(v) { unmappedOverrides = v; }
        };
        module.exports = api;
        return;
    }

    // The handlers the markup calls by name.
    [
        'toggleBenchGroup', 'collapseAllBenchGroups', 'expandAllBenchGroups',
        'compareSelectedRuns', 'visualizeSelectedRuns', 'exportSelectedRuns',
        'deleteSelectedRuns', 'filterBenchmarks', 'openBenchHelp',
        'openBenchUse', 'benchUseCheckName', 'openJobForm', 'openJobEditForm',
        'closeJobForm', 'quickBenchModelChanged', 'onParamInheritToggle',
        'updateSpecValue', 'onParamValueToggle', 'addParamCustom',
        'updateMatrixCount', 'updateKLReferenceRow', 'submitNewJob',
        'cancelJob', 'retryFailed', 'deleteJob', 'updateJobSelection',
        'selectAllJobs', 'selectFinishedJobs', 'deleteSelectedJobs',
        'visualizeSelectedCells', 'compareSelectedCells'
    ].forEach(function (name) { window[name] = api[name]; });

    // --- Preserve job-row expansion state across list refreshes (the list
    //     refreshes on jobChanged: a job action, or the version check below
    //     when a job's status or counts change, such as a cell finishing), so
    //     e.g. deleting one job doesn't collapse all the others.
    //     The bulk-delete selection is kept the same way, so a refresh from
    //     another job action does not clear what the user has selected.
    //
    //     The refresh must also leave the page where it was. htmx puts the
    //     new list in before it removes the old one, and when an element in
    //     the old list has focus (the summary of the row the user opened),
    //     Chrome's scroll anchoring follows it down by the height of the new
    //     list: the page jumped to the bottom each time a cell finished. So
    //     focus is removed first. And an open row comes back empty until its
    //     detail loads again, which made the page shorter for a moment; each
    //     reopened slot keeps its old height until then.
    (function() {
        var openHeights = new Map();
        var selectedSet = new Set();
        document.body.addEventListener('htmx:beforeSwap', function(e) {
            var t = e.detail && e.detail.target;
            if (t && t.id === 'job-list') {
                if (t.contains(document.activeElement)) document.activeElement.blur();
                openHeights.clear();
                t.querySelectorAll('details.job-row[open]').forEach(function(d) {
                    var slot = d.querySelector('.job-detail-slot');
                    openHeights.set(d.dataset.jobId, slot ? slot.offsetHeight : 0);
                });
                selectedSet.clear();
                t.querySelectorAll('.job-select:checked').forEach(function(c) {
                    selectedSet.add(c.value);
                });
            }
        });
        document.body.addEventListener('htmx:afterSwap', function(e) {
            var t = e.detail && e.detail.target;
            if (t && t.id === 'job-list') {
                t.querySelectorAll('.job-select').forEach(function(c) {
                    c.checked = selectedSet.has(c.value);
                });
                updateJobSelection();
                t.querySelectorAll('details.job-row').forEach(function(d) {
                    if (!openHeights.has(d.dataset.jobId)) return;
                    d.open = true;
                    d.dataset.loaded = '1';
                    var slot = d.querySelector('.job-detail-slot');
                    if (!slot) return;
                    var url = slot.getAttribute('hx-get');
                    if (!url) return;
                    slot.style.minHeight = openHeights.get(d.dataset.jobId) + 'px';
                    var release = function() { slot.style.minHeight = ''; };
                    htmx.ajax('GET', url, {target: slot, swap: 'innerHTML'}).then(release, release);
                });
            }
        });
    })();

    // --- Keep what the user did in a running job's cells table across its
    //     2s refresh: the ticked boxes, and any open inline detail (moved
    //     across whole, so a chart or table inside it is not reloaded). The
    //     table is swapped like any other polled area. hx-preserve did this
    //     before, but htmx parks preserved elements below the page while it
    //     swaps, and the browser's scroll followed them: the page jumped to
    //     the bottom of the job, or flashed.
    (function() {
        var kept = null;
        document.body.addEventListener('htmx:beforeSwap', function(e) {
            var t = e.detail && e.detail.target;
            kept = null;
            if (!t || !t.classList || !t.classList.contains('job-detail')) return;
            kept = {target: t, checked: [], details: [], focus: null};
            t.querySelectorAll('input[type=checkbox]:checked').forEach(function(c) {
                if (c.id) kept.checked.push(c.id);
            });
            t.querySelectorAll('tr[id^="cell-detail-"]').forEach(function(row) {
                var td = row.querySelector('.bench-detail');
                if (td && td.innerHTML.trim()) kept.details.push(row);
            });
            var a = document.activeElement;
            if (a && kept.details.some(function(row) { return row.contains(a); })) kept.focus = a;
        });
        document.body.addEventListener('htmx:afterSwap', function(e) {
            if (!kept || !e.detail || e.detail.target !== kept.target) return;
            var k = kept;
            kept = null;
            k.checked.forEach(function(id) {
                var c = document.getElementById(id);
                if (c) c.checked = true;
            });
            k.details.forEach(function(row) {
                var fresh = document.getElementById(row.id);
                if (fresh) fresh.replaceWith(row);
            });
            if (k.focus && k.focus.isConnected) k.focus.focus({preventScroll: true});
        });
    })();

    // --- Keep the job list current while the page is only being watched.
    //     Every few seconds, ask the server for the version of the job list
    //     (a summary of each job's status and counts) and reload the list
    //     when it differs from the one shown. Without this a job finishing,
    //     or one started by autotune or another tab, showed only after a
    //     manual refresh. The reload keeps open rows and the selection (see
    //     above). Nothing is asked while the tab is hidden.
    (function() {
        var checking = false;
        setInterval(function() {
            if (document.hidden || checking) return;
            var shown = document.getElementById('job-list-version');
            if (!shown) return; // the list has not loaded yet
            checking = true;
            fetch('/api/benchmark-jobs/version', {cache: 'no-store'})
                .then(function(r) { return r.ok ? r.text() : null; })
                .then(function(v) {
                    if (v && v !== shown.getAttribute('data-version')) {
                        // Marked now, so the next check does not ask for a
                        // second reload while this one is on its way.
                        shown.setAttribute('data-version', v);
                        document.body.dispatchEvent(new CustomEvent('jobChanged'));
                    }
                })
                // A background check: a failure stays quiet, as the error
                // notice does for htmx polling, and the next tick tries again.
                .catch(function() {})
                .then(function() { checking = false; });
        }, 3000);
    })();

    // The Evaluation Data card refreshes whenever a job's state can have
    // changed the disk: jobs generate and delete KL logits, and the card is
    // the only place their lifetime is managed. One listener on the same
    // jobChanged event every job action already fires (create, cancel,
    // retry, delete) covers all of them.
    document.body.addEventListener('jobChanged', function() {
        document.body.dispatchEvent(new CustomEvent('evalDataChanged'));
    });
})();
