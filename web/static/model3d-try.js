// The Try it dialog of a 3D (trellis.cpp) instance on the Server page:
// choose a picture, make a 3D model of it, turn the model around and
// download it.
//
// Make 3D model posts the form to /api/gen/instances/{id}/3d, which runs
// the same job as /v1/3d/jobs. The dialog then reads the job every second
// and shows its phase, and a finished model in a viewer (model3d-view.js has
// these parts). Rig it opens the rigging dialog (rig-try.js) with the model.
//
// Closing the dialog does not cancel the job; Cancel does. A model takes
// minutes, so the last job of each instance is also kept in the browser
// tab's sessionStorage: the dialog shows it again after the page was
// loaded anew or another instance was tried.
//
// Make 3D model and Cancel go through apiCall (errors.js), which shows a
// refusal or an unreachable server in the dialog. The job reads are
// background polling: a failed read is tried again, with no message.
(function () {
    var view = window.model3dView;
    var jobs = view.jobStore('model3d-try:');
    var PHASES = {
        starting: 'Starting trellis-server',
        preparing: 'Preparing the picture',
        structure: 'Finding the rough shape',
        shape: 'Building the surface',
        texture: 'Painting the texture',
        finishing: 'Reducing and packing the model',
    };
    // picture is the name of the picture's file, for the name of the
    // download, and shown the job whose model is in the viewer.
    var state = {inst: '', job: '', picture: '', shown: '', info: {}};
    var viewer = null, takesDrops = false, previewURL = '';

    function el(id) { return document.getElementById('model3d-try-' + id); }

    // modelFileName is the download's name: the picture's name without its
    // ending, and the seed, e.g. "goblin-s42.glb".
    function modelFileName(picture, seed) {
        return view.fileBase(picture) + '-s' + seed + '.glb';
    }

    function statusText(job) { return view.statusText(job, PHASES); }

    var reader = view.jobReader('/api/gen/3d/jobs/', render, function () {
        clear();
        jobs.write(state.inst, '', '');
        showStatus('The last job is no longer on the server.');
    });

    // showStatus writes a new text only: screen readers read out every change.
    function showStatus(text) {
        if (el('status').textContent !== text) el('status').textContent = text;
    }

    // clear takes the job and its model out of the dialog.
    function clear() {
        reader.stop();
        state.job = state.shown = '';
        el('result').hidden = true;
        if (viewer) viewer.removeAttribute('src');
        el('cancel').hidden = true;
        el('make').disabled = false;
        showStatus('');
    }

    // showModel puts a finished job's model in the viewer, once.
    function showModel(job) {
        if (state.shown === state.job) return;
        state.shown = state.job;
        if (!viewer) {
            viewer = view.create(el('viewer'), 'The 3D model. Drag to turn it.');
            viewer.addEventListener('error', function () {
                showStatus('Done, but this browser could not show the model. You can still download it.');
            });
        }
        viewer.setAttribute('src', job.model_url);
        el('facts').textContent = Number(job.triangles || 0).toLocaleString('en') + ' triangles, ' +
            view.fileSize(job.size_bytes || 0) + ', seed ' + job.seed + '.';
        el('download').setAttribute('href', job.model_url);
        el('download').setAttribute('download', modelFileName(state.picture, job.seed));
        showRig();
        el('result').hidden = false;
        el('result').scrollIntoView({block: 'nearest'});
    }

    // showRig turns Rig it on when a rigging instance can take a job now. The
    // reason is on the element around the button: a browser shows no tooltip
    // for a button that is off.
    function showRig() {
        var info = window.rigTry.info(), off = !info.instances.length;
        el('rig').disabled = off;
        el('rig-hint').title = !off ? 'Gives this model a skeleton, so that it can be animated. Shows it with a test motion.'
            : info.others ? 'No rigging instance is ready. Enable or measure one on this page first.'
            : 'Download SkinTokens and add an instance on this page first.';
    }

    // rig opens the rigging dialog with the model in the viewer.
    function rig() {
        if (!state.shown || el('rig').disabled) return;
        window.rigTry.openModel(state.shown, state.picture, el('download').getAttribute('download'));
    }

    function render(job) {
        showStatus(statusText(job));
        el('cancel').hidden = view.finished(job);
        el('make').disabled = !view.finished(job);
        if (job.status === 'succeeded' && job.model_url) showModel(job);
    }

    function radios() {
        return el('dialog').querySelectorAll('input[name="model3d-try-resolution"]');
    }

    function resolution() {
        var chosen = '';
        radios().forEach(function (r) { if (r.checked) chosen = r.value; });
        return chosen;
    }

    // resolutionChosen shows what the empty fields stand for at the chosen
    // resolution.
    function resolutionChosen() {
        var d = (state.info.defaults || {})[resolution()] || {};
        el('faces').placeholder = d.faces ? String(d.faces) : '';
        el('texture-size').options[0].textContent = 'Default' + (d.texture_size ? ' (' + d.texture_size + ')' : '');
    }

    function picture() { return (el('file').files || [])[0]; }

    function pictureChosen() {
        var file = picture();
        if (previewURL) URL.revokeObjectURL(previewURL);
        previewURL = file ? URL.createObjectURL(file) : '';
        el('preview').src = previewURL;
        el('preview').hidden = !file;
        if (!state.job) showStatus('');
    }

    // request is the form as a /v1/3d/jobs body. Empty fields are left
    // out, so the job gets the defaults.
    function request(file) {
        var body = new FormData();
        body.append('image', file, file.name);
        var fields = {
            resolution: resolution(),
            faces: el('faces').value,
            seed: el('seed').value,
            texture_size: el('texture-size').value,
            texture_format: el('texture-format').value,
            normal_map: el('normal-map').checked ? 'true' : 'false',
            bg_removal: el('bg-removal').value,
            uv: el('uv').value,
        };
        Object.keys(fields).forEach(function (k) {
            var v = String(fields[k]).trim();
            if (v !== '') body.append(k, v);
        });
        return body;
    }

    function submit() {
        var file = picture();
        if (el('make').disabled) return Promise.resolve();
        if (!file) {
            showStatus('Choose a picture first.');
            return Promise.resolve();
        }
        var most = state.info.max_picture_mib;
        if (most && file.size > most * (1 << 20)) {
            showStatus('The picture is larger than ' + most + ' MiB.');
            return Promise.resolve();
        }
        var inst = state.inst;
        clear();
        state.picture = file.name;
        el('make').disabled = true;
        showStatus('Sending the picture');
        return apiCall('/api/gen/instances/' + encodeURIComponent(inst) + '/3d', {
            method: 'POST', body: request(file),
        }, 'Not made', el('make')).then(function (r) {
            return r.json();
        }).then(function (j) {
            // The dialog can show another instance by now: the job is kept
            // for when it comes back to this one.
            jobs.write(inst, j.id, file.name);
            if (inst !== state.inst) return;
            state.job = j.id;
            render(j);
            reader.start(j.id);
        }, function () {
            // apiCall showed why in the dialog.
            if (inst === state.inst) clear();
        });
    }

    function cancel() {
        if (!state.job) return Promise.resolve();
        return apiCall('/api/gen/3d/jobs/' + encodeURIComponent(state.job), {method: 'DELETE'},
            'Not cancelled', el('cancel')).then(function () {
            if (state.job) reader.start(state.job);
        }, function () { /* apiCall showed why in the dialog; the job goes on */ });
    }

    // open shows the dialog for the instance of btn (data-id, data-name,
    // data-try3d from model3DTryJSON).
    function open(btn) {
        var dlg = el('dialog');
        if (!takesDrops) view.takeDrops(dlg, el('file'), pictureChosen);
        takesDrops = true;
        view.load();
        el('name').textContent = btn.dataset.name || btn.dataset.id;
        var before = resolution(), other = btn.dataset.id !== state.inst;
        if (other) {
            clear();
            var last = jobs.read(btn.dataset.id);
            state.inst = btn.dataset.id;
            state.job = last.job || '';
            state.picture = last.name || '';
        }
        state.info = JSON.parse(btn.dataset.try3d || '{}');
        radios().forEach(function (r) {
            var above = Number(r.value) > state.info.limit;
            r.disabled = above;
            r.parentNode.title = above ? 'Measure the instance at this resolution first.' : '';
            if (above && r.value === before) before = '';
        });
        if (other || !before) before = String(state.info.resolution);
        radios().forEach(function (r) { r.checked = r.value === before; });
        resolutionChosen();
        if (state.job) {
            el('make').disabled = true;
            reader.start(state.job);
        }
        dlg.showModal();
    }

    view.onInstances(function () { if (state.shown) showRig(); });

    window.model3dTry = {open: open, submit: submit, cancel: cancel, rig: rig, pictureChosen: pictureChosen,
        resolutionChosen: resolutionChosen, statusText: statusText, modelFileName: modelFileName,
        _state: function () { return state; }};
})();
