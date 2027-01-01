// What the dialogs with a 3D viewer on the Server page share: the 3D dialog
// (model3d-try.js) and the rigging dialog (rig-try.js). server.html loads this
// script before them.
//
// The viewer is <model-viewer> (model-viewer.min.js, about 1 MB). It is loaded
// when one of the dialogs opens for the first time, so other pages do not load
// it.
(function () {
    var POLL_MS = 1000;
    var VIEWER = '/static/model-viewer.min.js';
    var loaded = false;

    // load gets the viewer's code, once for both dialogs.
    function load() {
        if (loaded) return;
        loaded = true;
        var s = document.createElement('script');
        s.type = 'module';
        s.src = VIEWER;
        document.head.appendChild(s);
    }

    // create adds a viewer to parent. alt says what it shows.
    function create(parent, alt) {
        var viewer = document.createElement('model-viewer');
        viewer.setAttribute('camera-controls', '');
        viewer.setAttribute('touch-action', 'pan-y');
        viewer.setAttribute('interaction-prompt', 'none');
        viewer.setAttribute('alt', alt);
        parent.appendChild(viewer);
        return viewer;
    }

    function fileSize(bytes) {
        return bytes >= 1 << 20 ? (bytes / (1 << 20)).toFixed(1) + ' MiB' : Math.max(1, Math.round(bytes / 1024)) + ' KiB';
    }

    // fileBase is the name of a chosen file without its ending, for the name
    // of a download.
    function fileBase(name) {
        return String(name || '').replace(/\.[^.]*$/, '')
            .replace(/[\s\\/:*?"<>|]+/g, '-').replace(/^[-.]+|-+$/g, '').slice(0, 60) || 'model';
    }

    function finished(job) {
        return job.status === 'succeeded' || job.status === 'failed' || job.status === 'cancelled';
    }

    // statusText says in one line where the job is. phases has the texts for
    // the phases of a running job.
    function statusText(job, phases) {
        switch (job.status) {
        case 'queued':
            return 'Waiting for the GPU' + (job.queue_position > 0 ? ' (position ' + job.queue_position + ')' : '');
        case 'running':
            return phases[job.phase] || 'Working';
        case 'succeeded':
            return 'Done';
        case 'cancelled':
            return 'Cancelled';
        default:
            return 'Failed: ' + (job.error || 'no reason given');
        }
    }

    // jobStore keeps the last job of each source, {job, name}, in the browser
    // tab's sessionStorage, so that a dialog finds it after a page load. A
    // browser can refuse sessionStorage; the dialogs work without it.
    function jobStore(prefix) {
        return {
            read: function (source) {
                try { return JSON.parse(sessionStorage.getItem(prefix + source)) || {}; } catch (e) { return {}; }
            },
            write: function (source, job, name) {
                try {
                    sessionStorage.setItem(prefix + source, JSON.stringify({job: job, name: name}));
                } catch (e) { /* not kept */ }
            },
        };
    }

    // jobReader reads a job under address every second until the job has
    // ended, and gives each answer to onJob. onGone is for a job that is not
    // on the server any more. start(id) begins, or reads the job again at
    // once; stop ends it, and an answer that comes later is dropped. A failed
    // read is tried again, with no message.
    function jobReader(address, onJob, onGone) {
        var timer = null, turn = 0;
        function stop() {
            turn++;
            if (timer) clearTimeout(timer);
            timer = null;
        }
        function start(id) {
            stop();
            var mine = turn;
            function again(ms) { timer = setTimeout(function () { start(id); }, ms); }
            fetch(address + encodeURIComponent(id)).then(function (r) {
                if (r.status === 404) return null;
                if (!r.ok) throw new Error('status ' + r.status);
                return r.json();
            }).then(function (job) {
                if (mine !== turn) return;
                if (!job) { onGone(); return; }
                onJob(job);
                if (!finished(job)) again(POLL_MS);
            }, function () {
                if (mine === turn) again(POLL_MS * 3);
            });
        }
        return {start: start, stop: stop};
    }

    // takeDrops lets the user drop a file anywhere on the dialog dlg to choose
    // it in input. Without this the browser would leave the page and open the
    // file. A dialog calls it once. While input is disabled, a dropped file
    // changes nothing.
    function takeDrops(dlg, input, chosen) {
        function over(on) {
            return function (ev) {
                ev.preventDefault();
                dlg.classList.toggle('model3d-drop', on && !input.disabled);
            };
        }
        dlg.addEventListener('dragover', over(true));
        dlg.addEventListener('dragleave', over(false));
        dlg.addEventListener('drop', function (ev) {
            over(false)(ev);
            var files = ev.dataTransfer && ev.dataTransfer.files;
            if (input.disabled || !files || !files.length) return;
            input.files = files;
            chosen();
        });
    }

    // onInstances calls f each time the page has read the generation
    // instances again.
    function onInstances(f) {
        document.body.addEventListener('htmx:afterSwap', function (ev) {
            var target = ev.detail && ev.detail.target;
            if (target && target.id === 'gen-instances') f();
        });
    }

    window.model3dView = {load: load, create: create, fileSize: fileSize, fileBase: fileBase, finished: finished,
        statusText: statusText, jobStore: jobStore, jobReader: jobReader, takeDrops: takeDrops, onInstances: onInstances};
})();
