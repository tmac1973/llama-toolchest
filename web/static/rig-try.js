// The rigging dialog on the Server page: give a 3D model a skeleton and skin
// weights, watch it move, and download it.
//
// It has two ways in. Rig it in the 3D dialog opens it with a finished 3D job
// (openModel). Try it on the row of a rigging instance opens it with a field
// for a GLB file (open). Rig model posts to /api/gen/3d/rig/jobs, which runs
// the same job as /v1/3d/rig/jobs. The dialog then reads the job every second
// (model3d-view.js) and shows the result in a viewer.
//
// The viewer plays a test motion, so that the user sees a bad rig before the
// download. Only the preview's address has that motion; the file to download
// is another address.
//
// Closing the dialog does not cancel the job; Cancel does. The last job of
// each source (a 3D job, or an instance that gets files) is kept in the
// browser tab's sessionStorage, as in the 3D dialog.
(function () {
    var JOBS = '/api/gen/3d/rig/jobs/';
    var view = window.model3dView;
    var jobs = view.jobStore('rig-try:');
    var PHASES = {
        rigging: 'Making the skeleton and the skin weights',
        finishing: 'Putting the rig into the model',
    };
    // The status line of a finished job, by what the viewer does. The server
    // reads one model at a time, so a preview can take a while.
    var PREVIEW = {
        loading: 'Done. Loading the preview',
        shown: 'Done',
        failed: 'Done, but the preview could not be shown. You can still download the model.',
    };
    // source is the name of what gets the rig, for the store. model is the 3D
    // job of Rig it, and inst the instance of Try it; the other one is empty.
    // name is the name of the picture or of the GLB file, for the name of the
    // download. result is the finished job in the dialog.
    var state = {source: '', model: '', inst: '', name: '', job: '', result: null, preview: ''};
    // sending has the status line of each source whose job the server has not
    // made yet. It has to get the file and check it first.
    var sending = {};
    // names is the chosen kind of bone names. The field shows another one
    // while the choice is off.
    var viewer = null, ready = false, names = '', listed = '';

    function el(id) { return document.getElementById('rig-try-' + id); }

    // info is what the page knows about the rigging instances (rigTryInfo in
    // gen_rig_try.go). It comes with the instance rows, which the page reads
    // again every few seconds.
    function info() {
        var table = document.querySelector('#gen-instances [data-rig-try]');
        return table ? JSON.parse(table.getAttribute('data-rig-try')) : {max_file_mib: 0, instances: [], others: 0};
    }

    // rigFileName is the download's name: the name of the picture or of the
    // file, and the seed of the rig, e.g. "goblin-s42-rigged.glb".
    function rigFileName(name, seed) {
        return view.fileBase(name) + '-s' + seed + '-rigged.glb';
    }

    function statusText(job) { return view.statusText(job, PHASES); }

    // showStatus writes a new text only: screen readers read out every change.
    function showStatus(text) {
        if (el('status').textContent !== text) el('status').textContent = text;
    }

    var reader = view.jobReader(JOBS, render, function () {
        clear();
        jobs.write(state.source, '', '');
        showStatus('The last job is no longer on the server.');
    });

    // clear takes the job and its model out of the dialog.
    function clear() {
        reader.stop();
        state.job = state.preview = '';
        state.result = null;
        el('result').hidden = true;
        if (viewer) viewer.removeAttribute('src');
        el('cancel').hidden = true;
        el('make').disabled = false;
        showStatus('');
    }

    function previewIs(now) {
        if (!state.result) return; // a late event of a model that is gone
        state.preview = now;
        showStatus(PREVIEW[now]);
    }

    // showModel puts the finished model in the viewer: with the test motion,
    // or as it is in the file.
    function showModel() {
        if (!state.result) return;
        if (!viewer) {
            viewer = view.create(el('viewer'), 'The rigged 3D model. Drag to turn it.');
            viewer.setAttribute('autoplay', '');
            // From the side and a little away: the legs swing forward, and the
            // arms go above the head.
            viewer.setAttribute('camera-orbit', '35deg 75deg 120%');
            viewer.addEventListener('load', function () { previewIs('shown'); });
            viewer.addEventListener('error', function () { previewIs('failed'); });
        }
        previewIs('loading');
        viewer.setAttribute('src', el('motion').checked ? JOBS + encodeURIComponent(state.job) + '/preview' : state.result.model_url);
    }

    // showLink points the download at the model with the chosen bone names.
    // Toolchest names no bones in a skeleton that is not human-like.
    function showLink() {
        var job = state.result, human = job.skeleton === 'humanoid', field = el('bone-names');
        field.disabled = !human;
        field.value = human ? names : 'none';
        el('bone-names-field').title = human ? 'Other programs find the body parts by these names. Fingers and other extra bones are always called bone_N.'
            : 'Toolchest names the bones of human-like skeletons only.';
        el('download').setAttribute('href', job.model_url + (human ? '?bone_names=' + encodeURIComponent(names) : ''));
        el('download').setAttribute('download', rigFileName(state.name, job.seed));
    }

    function namesChosen() {
        names = el('bone-names').value;
        if (state.result) showLink();
    }

    // showResult shows a finished job, once.
    function showResult(job) {
        if (state.result) {
            showStatus(PREVIEW[state.preview]);
            return;
        }
        state.result = job;
        el('facts').textContent = job.joints + (job.joints === 1 ? ' joint, ' : ' joints, ') +
            (job.skeleton === 'humanoid' ? 'human-like' : 'other') + ' skeleton, ' +
            view.fileSize(job.size_bytes || 0) + ', seed ' + job.seed + '.';
        showLink();
        el('result').hidden = false; // the viewer loads nothing while it is hidden
        showModel();
        el('result').scrollIntoView({block: 'nearest'});
    }

    function render(job) {
        el('cancel').hidden = view.finished(job);
        el('make').disabled = !view.finished(job);
        if (job.status === 'succeeded') showResult(job);
        else showStatus(statusText(job));
    }

    // listInstances fills the choice of instances, which shows only when there
    // are several. Automatic leaves the choice to the server, which allows that
    // only when they all have the same model set. For a new source, the row's
    // instance of Try it is chosen, or the first line; otherwise the choice
    // stays.
    function listInstances(fresh) {
        var list = info().instances, field = el('instance');
        var now = JSON.stringify(list);
        if (now === listed && !fresh) return; // a new list would close an open choice
        var want = fresh ? state.inst : field.value;
        listed = now;
        field.innerHTML = '';
        var choices = list.map(function (i) { return {id: i.id, text: i.name + ' (GPU ' + i.gpu + ')'}; });
        if (list.every(function (i) { return i.set === list[0].set; })) {
            choices.unshift({id: '', text: 'Automatic'});
        }
        choices.forEach(function (c) {
            var option = document.createElement('option');
            option.value = c.id;
            option.textContent = c.text;
            field.appendChild(option);
        });
        var there = choices.some(function (c) { return c.id === want; });
        field.value = there ? want : choices[0].id;
        el('instance-field').hidden = list.length < 2;
    }

    // request is the form as a /v1/3d/rig/jobs body. Without a model, the
    // server takes the instance whose GPU has the fewest jobs.
    function request(file) {
        var body = new FormData();
        if (file) body.append('file', file, file.name);
        else body.append('job', state.model);
        var model = el('instance-field').hidden ? state.inst : el('instance').value;
        if (model) body.append('model', model);
        var seed = String(el('seed').value).trim();
        if (seed !== '') body.append('seed', seed);
        return body;
    }

    function fileChosen() {
        if (!state.job && !sending[state.source]) showStatus('');
    }

    // wait shows that the server has no job for the source yet.
    function wait(text) {
        el('make').disabled = true;
        showStatus(text);
    }

    function submit() {
        if (el('make').disabled) return Promise.resolve();
        var file = state.model ? null : (el('file').files || [])[0];
        if (!state.model && !file) {
            showStatus('Choose a GLB file first.');
            return Promise.resolve();
        }
        var most = info().max_file_mib;
        if (file && most && file.size > most * (1 << 20)) {
            showStatus('The file is larger than ' + most + ' MiB.');
            return Promise.resolve();
        }
        var source = state.source, name = file ? file.name : state.name;
        clear();
        sending[source] = file ? 'Sending the model' : 'Checking the model';
        wait(sending[source]);
        return apiCall(JOBS.slice(0, -1), {method: 'POST', body: request(file)}, 'Not rigged', el('make')).then(function (r) {
            return r.json();
        }).then(function (j) {
            // The dialog can show another source by now: the job is kept for
            // when it comes back to this one.
            delete sending[source];
            jobs.write(source, j.id, name);
            if (source !== state.source) return;
            state.job = j.id;
            state.name = name;
            render(j);
            reader.start(j.id);
        }, function () {
            // apiCall showed why in the dialog.
            delete sending[source];
            if (source === state.source) clear();
        });
    }

    function cancel() {
        if (!state.job) return Promise.resolve();
        return apiCall(JOBS + encodeURIComponent(state.job), {method: 'DELETE'},
            'Not cancelled', el('cancel')).then(function () {
            if (state.job) reader.start(state.job);
        }, function () { /* apiCall showed why in the dialog; the job goes on */ });
    }

    function prepare() {
        if (ready) return;
        ready = true;
        view.takeDrops(el('dialog'), el('file'), fileChosen);
        names = el('bone-names').value;
        el('motion').checked = !(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);
    }

    // show opens the dialog for a source, with its last job.
    function show(source, from) {
        prepare();
        view.load();
        var other = source !== state.source;
        if (other) {
            clear();
            if (el('dialog').querySelector('#error-notice')) hideError(); // it is about the source before
            var last = jobs.read(source);
            state.source = source;
            state.model = from.model || '';
            state.inst = from.inst || '';
            state.job = last.job || '';
            state.name = last.name || from.name || '';
        }
        el('title').textContent = from.title;
        el('model').hidden = !state.model;
        el('model-name').textContent = from.file || '';
        el('file-field').hidden = !!state.model;
        el('file').disabled = !!state.model;
        listInstances(other);
        if (sending[source]) {
            reader.stop();
            wait(sending[source]);
        } else if (state.job) {
            el('make').disabled = true;
            reader.start(state.job);
        }
        el('dialog').showModal();
    }

    // open is Try it: the dialog for a GLB file and the instance of btn
    // (data-id, data-name).
    function open(btn) {
        show('inst:' + btn.dataset.id, {inst: btn.dataset.id, title: 'Try ' + (btn.dataset.name || btn.dataset.id)});
    }

    // openModel is Rig it: the dialog for the finished 3D job id. picture is
    // the name of its picture, and file the name of its GLB file.
    function openModel(id, picture, file) {
        show('job:' + id, {model: id, name: picture, file: file, title: 'Rig a 3D model'});
    }

    view.onInstances(function () { if (ready) listInstances(false); });

    window.rigTry = {open: open, openModel: openModel, submit: submit, cancel: cancel, info: info, fileChosen: fileChosen,
        motionChanged: showModel, namesChosen: namesChosen, statusText: statusText, rigFileName: rigFileName};
})();
