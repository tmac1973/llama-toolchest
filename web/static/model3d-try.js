// The Try it dialog of a 3D (trellis.cpp) instance on the Server page:
// choose a picture, make a 3D model of it, turn the model around and
// download it.
//
// Make 3D model posts the form to /api/gen/instances/{id}/3d, which runs
// the same job as /v1/3d/jobs. The dialog then reads the job every second
// and shows its phase. A finished model is shown with <model-viewer>
// (model-viewer.min.js, about 1 MB), which is loaded when the dialog opens
// for the first time, so other pages do not load it.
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
    var POLL_MS = 1000;
    var VIEWER = '/static/model-viewer.min.js';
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
    var state = {inst: '', job: '', picture: '', shown: '', timer: null, info: {}};
    var viewer = null, viewerLoaded = false, previewURL = '';

    function el(id) { return document.getElementById('model3d-try-' + id); }

    // modelFileName is the download's name: the picture's name without its
    // ending, and the seed, e.g. "goblin-s42.glb".
    function modelFileName(picture, seed) {
        var base = String(picture || '').replace(/\.[^.]*$/, '')
            .replace(/[\s\\/:*?"<>|]+/g, '-').replace(/^[-.]+|-+$/g, '').slice(0, 60) || 'model';
        return base + '-s' + seed + '.glb';
    }

    function fileSize(bytes) {
        return bytes >= 1 << 20 ? (bytes / (1 << 20)).toFixed(1) + ' MiB' : Math.max(1, Math.round(bytes / 1024)) + ' KiB';
    }

    // statusText says in one line where the job is.
    function statusText(job) {
        switch (job.status) {
        case 'queued':
            return 'Waiting for the GPU' + (job.queue_position > 0 ? ' (position ' + job.queue_position + ')' : '');
        case 'running':
            return PHASES[job.phase] || 'Working';
        case 'succeeded':
            return 'Done';
        case 'cancelled':
            return 'Cancelled';
        default:
            return 'Failed: ' + (job.error || 'no reason given');
        }
    }

    function finished(job) {
        return job.status === 'succeeded' || job.status === 'failed' || job.status === 'cancelled';
    }

    // saved reads the last job of an instance, {job, picture}, and save
    // keeps one. A browser can refuse sessionStorage; the dialog works
    // without it.
    function saved(inst) {
        try { return JSON.parse(sessionStorage.getItem('model3d-try:' + inst)) || {}; } catch (e) { return {}; }
    }
    function save(inst, job, picture) {
        try {
            sessionStorage.setItem('model3d-try:' + inst, JSON.stringify({job: job, picture: picture}));
        } catch (e) { /* not kept */ }
    }

    function loadViewer() {
        if (viewerLoaded) return;
        viewerLoaded = true;
        var s = document.createElement('script');
        s.type = 'module';
        s.src = VIEWER;
        document.head.appendChild(s);
    }

    function showStatus(text) { el('status').textContent = text; }

    // clear takes the job and its model out of the dialog.
    function clear() {
        stopPolling();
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
            viewer = document.createElement('model-viewer');
            viewer.setAttribute('camera-controls', '');
            viewer.setAttribute('touch-action', 'pan-y');
            viewer.setAttribute('interaction-prompt', 'none');
            viewer.setAttribute('alt', 'The 3D model. Drag to turn it.');
            viewer.addEventListener('error', function () {
                showStatus('Done, but this browser could not show the model. You can still download it.');
            });
            el('viewer').appendChild(viewer);
        }
        viewer.setAttribute('src', job.model_url);
        el('facts').textContent = Number(job.triangles || 0).toLocaleString('en') + ' triangles, ' +
            fileSize(job.size_bytes || 0) + ', seed ' + job.seed + '.';
        el('download').setAttribute('href', job.model_url);
        el('download').setAttribute('download', modelFileName(state.picture, job.seed));
        el('result').hidden = false;
        el('result').scrollIntoView({block: 'nearest'});
    }

    function render(job) {
        showStatus(statusText(job));
        el('cancel').hidden = finished(job);
        el('make').disabled = !finished(job);
        if (job.status === 'succeeded' && job.model_url) showModel(job);
    }

    function stopPolling() {
        if (state.timer) clearTimeout(state.timer);
        state.timer = null;
    }

    function poll() {
        stopPolling();
        var id = state.job;
        if (!id) return; // a late timer, after another instance was opened
        fetch('/api/gen/3d/jobs/' + encodeURIComponent(id)).then(function (r) {
            if (r.status === 404) return null;
            if (!r.ok) throw new Error('status ' + r.status);
            return r.json();
        }).then(function (job) {
            if (id !== state.job) return;
            if (!job) {
                clear();
                save(state.inst, '', '');
                showStatus('The last job is no longer on the server.');
                return;
            }
            render(job);
            if (!finished(job)) state.timer = setTimeout(poll, POLL_MS);
        }, function () {
            if (id === state.job) state.timer = setTimeout(poll, POLL_MS * 3);
        });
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
            save(inst, j.id, file.name);
            if (inst !== state.inst) return;
            state.job = j.id;
            render(j);
            poll();
        }, function () {
            // apiCall showed why in the dialog.
            if (inst === state.inst) clear();
        });
    }

    function cancel() {
        if (!state.job) return Promise.resolve();
        return apiCall('/api/gen/3d/jobs/' + encodeURIComponent(state.job), {method: 'DELETE'},
            'Not cancelled', el('cancel')).then(function () {
            poll();
        }, function () { /* apiCall showed why in the dialog; the job goes on */ });
    }

    // Dropping a file anywhere on the dialog chooses it. Without this the
    // browser would leave the page and open the picture.
    function takeDrops(dlg) {
        function over(on) {
            return function (ev) {
                ev.preventDefault();
                dlg.classList.toggle('model3d-drop', on);
            };
        }
        dlg.addEventListener('dragover', over(true));
        dlg.addEventListener('dragleave', over(false));
        dlg.addEventListener('drop', function (ev) {
            over(false)(ev);
            var files = ev.dataTransfer && ev.dataTransfer.files;
            if (!files || !files.length) return;
            el('file').files = files;
            pictureChosen();
        });
    }

    // open shows the dialog for the instance of btn (data-id, data-name,
    // data-try3d from model3DTryJSON).
    function open(btn) {
        var dlg = el('dialog');
        if (!viewerLoaded) takeDrops(dlg);
        loadViewer();
        el('name').textContent = btn.dataset.name || btn.dataset.id;
        var before = resolution(), other = btn.dataset.id !== state.inst;
        if (other) {
            clear();
            var last = saved(btn.dataset.id);
            state.inst = btn.dataset.id;
            state.job = last.job || '';
            state.picture = last.picture || '';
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
            poll();
        }
        dlg.showModal();
    }

    window.model3dTry = {open: open, submit: submit, cancel: cancel, pictureChosen: pictureChosen,
        resolutionChosen: resolutionChosen, statusText: statusText, modelFileName: modelFileName,
        _state: function () { return state; }};
})();
