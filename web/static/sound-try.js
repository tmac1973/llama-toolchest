// The Try it dialog of a sound-effect (audio.cpp) instance on the Server
// page: make takes of a prompt, play them and download them.
//
// Make sounds posts the form to /api/gen/instances/{id}/sound, which runs
// the same job as /v1/sound/jobs. The dialog then reads the job every
// second and adds one row per take as it is made: a player, its seed, a
// Download WAV link and Keep seed, which copies the seed into the form.
// Rows are added once and never rebuilt, so a playing take keeps playing
// while the next one arrives.
//
// Closing the dialog does not cancel the job; Cancel does. Opening the
// dialog again for the same instance shows the job where it is.
(function () {
    var POLL_MS = 1000;
    var state = {inst: '', job: '', timer: null, prompt: '', rows: {}};

    function el(id) { return document.getElementById(id); }

    // soundFileName is a take's download name: the first three words of
    // the prompt and the seed, e.g. "metal-sword-swing-s12.wav".
    function soundFileName(prompt, seed) {
        var words = String(prompt || '').toLowerCase().replace(/[^a-z0-9]+/g, ' ').trim().split(' ');
        var base = words.filter(Boolean).slice(0, 3).join('-').slice(0, 40) || 'sound';
        return base + '-s' + seed + '.wav';
    }

    // statusText says in one line where the job is.
    function statusText(job) {
        var takes = job.takes || [];
        var made = takes.filter(function (t) { return t.status === 'succeeded'; }).length;
        switch (job.status) {
        case 'queued':
            return job.queue_position > 0
                ? 'Waiting for the GPU: ' + job.queue_position + ' job' + (job.queue_position === 1 ? '' : 's') + ' first.'
                : 'Waiting for the GPU.';
        case 'running':
            if (job.phase === 'starting') return 'Starting the instance.';
            return 'Making take ' + Math.min(made + 1, takes.length) + ' of ' + takes.length + '.';
        case 'succeeded':
            return 'Done: ' + made + ' take' + (made === 1 ? '' : 's') + '.';
        case 'cancelled':
            return 'Cancelled after ' + made + ' take' + (made === 1 ? '' : 's') + '.';
        default:
            return 'Failed: ' + (job.error || 'no reason given') + (made ? ' The takes made before it are below.' : '');
        }
    }

    function finished(job) {
        return job.status === 'succeeded' || job.status === 'failed' || job.status === 'cancelled';
    }

    function takeRow(take) {
        var row = document.createElement('div');
        row.className = 'sound-take';
        row.dataset.index = String(take.index);
        var audio = document.createElement('audio');
        audio.controls = true;
        audio.preload = 'auto';
        audio.src = take.audio_url;
        audio.volume = 0.5;
        var seed = document.createElement('small');
        seed.className = 'sound-take-seed';
        seed.textContent = 'seed ' + take.seed + (take.seconds ? ', ' + take.seconds + ' s' : '');
        var dl = document.createElement('a');
        dl.href = take.audio_url;
        dl.setAttribute('download', soundFileName(state.prompt, take.seed));
        dl.textContent = 'Download WAV';
        dl.title = 'Saves this take as a WAV file.';
        var keep = document.createElement('button');
        keep.type = 'button';
        keep.className = 'outline secondary sound-keep-seed';
        keep.textContent = 'Keep seed';
        keep.title = 'Puts seed ' + take.seed + ' in the Seed field. Change the prompt a little to vary this sound.';
        keep.addEventListener('click', function () { el('sound-try-seed').value = String(take.seed); });
        row.append(audio, seed, dl, keep);
        return row;
    }

    // render shows job in the dialog: the status line, Cancel while it
    // runs, and a row for each take made and not shown yet.
    function render(job) {
        el('sound-try-status').textContent = statusText(job);
        el('sound-try-cancel').hidden = finished(job);
        el('sound-try-make').disabled = !finished(job);
        var list = el('sound-try-takes');
        (job.takes || []).forEach(function (t) {
            if (t.status !== 'succeeded' || !t.audio_url || state.rows[t.index]) return;
            state.rows[t.index] = takeRow(t);
            list.appendChild(state.rows[t.index]);
        });
    }

    function stopPolling() {
        if (state.timer) clearTimeout(state.timer);
        state.timer = null;
    }

    function poll() {
        stopPolling();
        var id = state.job;
        fetch('/api/gen/sound/jobs/' + encodeURIComponent(id)).then(function (r) {
            if (!r.ok) throw new Error('status ' + r.status);
            return r.json();
        }).then(function (job) {
            if (id !== state.job) return;
            render(job);
            if (!finished(job)) state.timer = setTimeout(poll, POLL_MS);
        }, function () {
            if (id === state.job) state.timer = setTimeout(poll, POLL_MS * 3);
        });
    }

    function showFailure(r, what) {
        return r.text().then(function (t) {
            var msg = window.errorMessageFrom ? window.errorMessageFrom(r.status, t, r.headers.get('Content-Type')) : t;
            el('sound-try-status').textContent = what + ': ' + msg;
        });
    }

    // request is the form as a /v1/sound/jobs body.
    function request() {
        var body = {
            prompt: el('sound-try-prompt').value.trim(),
            duration: Number(el('sound-try-duration').value),
            takes: Number(el('sound-try-takes-n').value),
            normalize: !!el('sound-try-normalize').checked,
        };
        var seed = el('sound-try-seed').value.trim();
        if (seed !== '') body.seed = Number(seed);
        return body;
    }

    function submit() {
        var body = request();
        if (!body.prompt) {
            el('sound-try-status').textContent = 'Write a prompt first.';
            return Promise.resolve();
        }
        stopPolling();
        state.job = '';
        state.rows = {};
        state.prompt = body.prompt;
        el('sound-try-takes').innerHTML = '';
        el('sound-try-make').disabled = true;
        el('sound-try-status').textContent = 'Sending.';
        return fetch('/api/gen/instances/' + encodeURIComponent(state.inst) + '/sound', {
            method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify(body),
        }).then(function (r) {
            if (!r.ok) {
                el('sound-try-make').disabled = false;
                return showFailure(r, 'Not made');
            }
            return r.json().then(function (j) {
                state.job = j.id;
                render({status: j.status, phase: j.phase, queue_position: j.queue_position, takes: []});
                poll();
            });
        }, function () {
            el('sound-try-make').disabled = false;
            el('sound-try-status').textContent = 'Not made: the server could not be reached.';
        });
    }

    function cancel() {
        if (!state.job) return Promise.resolve();
        return fetch('/api/gen/sound/jobs/' + encodeURIComponent(state.job), {method: 'DELETE'}).then(function (r) {
            if (!r.ok) return showFailure(r, 'Not cancelled');
            poll();
        });
    }

    // open shows the dialog for the instance of btn (data-id, data-name,
    // data-sound from soundTryJSON).
    function open(btn) {
        var info = JSON.parse(btn.dataset.sound || '{}');
        var dlg = el('sound-try-dialog');
        el('sound-try-name').textContent = btn.dataset.name || btn.dataset.id;
        var d = el('sound-try-duration');
        d.min = String(info.min_seconds || 0.1);
        d.max = String(info.max_seconds || 30);
        var n = el('sound-try-takes-n');
        n.max = String(info.max_takes || 8);
        var notes = [];
        if (info.note) notes.push(info.note);
        el('sound-try-note').textContent = notes.join(' ');
        var credit = el('sound-try-credit');
        credit.innerHTML = '';
        if (info.attribution) {
            var a = document.createElement('a');
            a.href = info.attribution.url;
            a.target = '_blank';
            a.rel = 'noopener';
            a.textContent = info.attribution.text;
            credit.appendChild(a);
        }
        if (btn.dataset.id !== state.inst) {
            stopPolling();
            state = {inst: btn.dataset.id, job: '', timer: null, prompt: '', rows: {}};
            el('sound-try-takes').innerHTML = '';
            el('sound-try-status').textContent = '';
            el('sound-try-cancel').hidden = true;
            el('sound-try-make').disabled = false;
        } else if (state.job) {
            poll();
        }
        dlg.showModal();
    }

    window.soundTry = {open: open, submit: submit, cancel: cancel, render: render,
        statusText: statusText, soundFileName: soundFileName, _state: function () { return state; }};
})();
