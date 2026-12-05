// Upload model dialog on the Models page (#816). The user picks GGUF
// files or a folder (or drops them), names the model folder, and the
// files go to the server in chunks: POST /api/models/uploads/plan says
// what to send, PUT /api/models/uploads/file takes each chunk, and POST
// /api/models/uploads/finish puts the files in place and scans. A
// stopped upload keeps what arrived; picking the same files again
// continues from there.
//
// The dialog shows its errors in its own message line, not in the page
// notice of errors.js. The send loop runs one request after another, so
// this file uses async functions.
(function () {
    const UPLOAD_CHUNK = 64 * 1024 * 1024;
    const UPLOAD_RETRIES = 3;

    // uploadIsGGUF reports whether a file name ends in .gguf.
    function uploadIsGGUF(name) {
        return /\.gguf$/i.test(name || '');
    }

    // uploadSplitPicked turns picked files into upload entries. Each item is
    // {file, path}, where path is the file's path from the picked root ("a/b.gguf"
    // for a picked folder "a", "b.gguf" for a picked file). When every path
    // starts with the same folder, that folder is the suggested model folder
    // and is cut from the paths. Files that are not GGUFs are listed in
    // ignored and not sent.
    function uploadSplitPicked(items) {
        const paths = items.map(it => it.path || it.file.name);
        let top = '';
        if (paths.length && paths.every(p => p.indexOf('/') > 0)) {
            const first = paths[0].split('/')[0];
            if (paths.every(p => p.split('/')[0] === first)) top = first;
        }
        const entries = [];
        const ignored = [];
        items.forEach((it, i) => {
            const rel = top ? paths[i].slice(top.length + 1) : paths[i];
            if (uploadIsGGUF(rel)) entries.push({ file: it.file, path: rel });
            else ignored.push(rel);
        });
        return { folder: top, entries, ignored };
    }

    // uploadGiB formats bytes as GiB with one decimal, or as MiB or KiB
    // for a small file (a projector, a split model's last part).
    function uploadGiB(bytes) {
        const k = 1024;
        if (bytes >= k * k * k) return (bytes / (k * k * k)).toFixed(1) + ' GiB';
        if (bytes >= k * k) return Math.round(bytes / (k * k)) + ' MiB';
        return Math.max(1, Math.round(bytes / k)) + ' KiB';
    }

    // uploadJSON sends a JSON request and returns {ok, status, body}. A
    // network failure throws.
    async function uploadJSON(fetchFn, method, url, data) {
        const resp = await fetchFn(url, {
            method,
            headers: data === undefined ? {} : { 'Content-Type': 'application/json' },
            body: data === undefined ? undefined : JSON.stringify(data),
        });
        let body = null;
        try { body = await resp.json(); } catch (e) { body = null; }
        return { ok: resp.ok, status: resp.status, body };
    }

    // uploadErrorText is the message of a failed uploadJSON answer: the
    // server's "error" field, or what failed and the status.
    function uploadErrorText(r, what) {
        return (r.body && r.body.error) || (what + ' (HTTP ' + r.status + ').');
    }

    // uploadSend sends every file of the plan that is new or can resume,
    // then finishes. deps: fetch, signal (an AbortSignal), onProgress(sent,
    // total, path), sleep(ms). It returns the finish answer, or throws an
    // Error whose message is for the user. An abort throws an error named
    // AbortError.
    async function uploadSend(folder, entries, plan, deps) {
        const byPath = new Map(entries.map(e => [e.path, e.file]));
        const toSend = plan.files.filter(f => f.status === 'new' || f.status === 'resume');
        const total = toSend.reduce((n, f) => n + f.size - f.offset, 0);
        let sent = 0;
        for (const f of toSend) {
            const file = byPath.get(f.path);
            let offset = f.offset;
            let tries = 0;
            while (offset < f.size) {
                const end = Math.min(offset + UPLOAD_CHUNK, f.size);
                const q = new URLSearchParams({ folder, path: f.path, offset: String(offset), total: String(f.size) });
                let resp;
                try {
                    resp = await deps.fetch('/api/models/uploads/file?' + q.toString(), {
                        method: 'PUT', body: file.slice(offset, end), signal: deps.signal,
                        headers: { 'Content-Type': 'application/octet-stream' },
                    });
                } catch (e) {
                    if (e && e.name === 'AbortError') throw e;
                    if (++tries > UPLOAD_RETRIES) throw new Error('The connection to llama-toolchest broke during ' + f.path + '.');
                    await deps.sleep(2000 * tries);
                    continue;
                }
                let body = null;
                try { body = await resp.json(); } catch (e) { body = null; }
                if (resp.status === 409 && body && typeof body.offset === 'number') {
                    // The server has a different amount: go on from there.
                    sent += body.offset - offset;
                    offset = body.offset;
                    continue;
                }
                if (!resp.ok) {
                    if (resp.status >= 500 && ++tries <= UPLOAD_RETRIES) { await deps.sleep(2000 * tries); continue; }
                    throw new Error((body && body.error) || ('The server refused ' + f.path + ' (HTTP ' + resp.status + ').'));
                }
                tries = 0;
                sent += body.offset - offset;
                offset = body.offset;
                deps.onProgress(sent, total, f.path);
            }
        }
        const files = plan.files
            .filter(f => f.status === 'new' || f.status === 'resume' || f.status === 'done')
            .map(f => ({ path: f.path, size: f.size }));
        const r = await uploadJSON(deps.fetch, 'POST', '/api/models/uploads/finish', { folder, files });
        if (!r.ok) throw new Error(uploadErrorText(r, 'Finishing the upload failed'));
        return r.body;
    }

    // --- Folder drop: read a dropped folder's files ---

    function uploadReadEntries(reader) {
        return new Promise((resolve, reject) => reader.readEntries(resolve, reject));
    }

    // uploadWalkEntry collects the files under a dropped FileSystemEntry.
    async function uploadWalkEntry(entry, prefix, out) {
        if (entry.isFile) {
            const file = await new Promise((resolve, reject) => entry.file(resolve, reject));
            out.push({ file, path: prefix + entry.name });
            return;
        }
        if (!entry.isDirectory) return;
        const reader = entry.createReader();
        // readEntries gives a few entries at a time, until it gives none.
        for (;;) {
            const batch = await uploadReadEntries(reader);
            if (!batch.length) break;
            for (const child of batch) await uploadWalkEntry(child, prefix + entry.name + '/', out);
        }
    }

    // --- The dialog ---

    const modelUpload = {
        entries: [],
        ignored: [],
        plan: null,
        controller: null,
        busy: false,
        planSeq: 0,

        el(sel) { return document.querySelector('#model-upload-dialog ' + sel); },

        open() {
            const d = document.getElementById('model-upload-dialog');
            if (!d) return;
            if (!this.busy) this.reset();
            this.loadPartials();
            d.showModal();
        },

        reset() {
            this.entries = []; this.ignored = []; this.plan = null;
            this.el('.mu-folder').value = '';
            this.el('.mu-files').hidden = true;
            this.el('.mu-progress-box').hidden = true;
            this.message('', '');
            this.updateButtons();
        },

        close() {
            if (this.busy) return; // Stop first.
            document.getElementById('model-upload-dialog').close();
        },

        message(text, kind) {
            const m = this.el('.mu-message');
            m.textContent = text;
            m.hidden = !text;
            m.dataset.kind = kind || '';
        },

        pickFiles(input) { this.setPicked(Array.from(input.files).map(f => ({ file: f, path: f.webkitRelativePath || f.name }))); input.value = ''; },

        async drop(ev) {
            ev.preventDefault();
            this.el('.mu-drop').classList.remove('mu-over');
            if (this.busy) return;
            const items = Array.from(ev.dataTransfer.items || []);
            const out = [];
            const entries = items.map(it => it.webkitGetAsEntry && it.webkitGetAsEntry()).filter(Boolean);
            if (entries.length) {
                for (const e of entries) await uploadWalkEntry(e, '', out);
            } else {
                Array.from(ev.dataTransfer.files || []).forEach(f => out.push({ file: f, path: f.name }));
            }
            this.setPicked(out);
        },

        setPicked(items) {
            if (this.busy) return;
            const split = uploadSplitPicked(items);
            this.entries = split.entries;
            this.ignored = split.ignored;
            if (split.folder) this.el('.mu-folder').value = split.folder;
            if (!this.entries.length) {
                this.plan = null;
                this.el('.mu-files').hidden = true;
                this.message('No .gguf files found in what you picked.', 'error');
                this.updateButtons();
                return;
            }
            this.refreshPlan();
        },

        folderChanged() {
            clearTimeout(this.folderTimer);
            this.folderTimer = setTimeout(() => this.refreshPlan(), 400);
        },

        // refreshPlan asks the server for a plan. keepMessage leaves the
        // message line as it is (after a stop, it says why).
        async refreshPlan(keepMessage) {
            if (!this.entries.length) return;
            const seq = ++this.planSeq;
            const folder = this.el('.mu-folder').value;
            this.plan = null;
            this.updateButtons();
            let r;
            try {
                r = await uploadJSON(fetch, 'POST', '/api/models/uploads/plan', {
                    folder, files: this.entries.map(e => ({ path: e.path, size: e.file.size })),
                });
            } catch (e) {
                if (seq === this.planSeq) this.message('Could not reach llama-toolchest.', 'error');
                return;
            }
            if (seq !== this.planSeq) return; // a newer plan is on its way
            if (!r.ok) {
                this.el('.mu-files').hidden = true;
                this.message(uploadErrorText(r, 'Checking the upload failed'), 'error');
                this.updateButtons();
                return;
            }
            this.plan = r.body;
            this.renderPlan(keepMessage);
        },

        renderPlan(keepMessage) {
            const p = this.plan;
            this.el('.mu-model-id').textContent = 'Shows as ' + p.model_id + ' on the Models page.';
            const tbody = this.el('.mu-files tbody');
            tbody.innerHTML = '';
            const roles = { model: 'Model', projector: 'Projector', mtp: 'MTP head' };
            const statuses = { new: '', resume: 'continues', done: 'already there', conflict: 'name in use', skipped: 'skipped' };
            p.files.forEach(f => {
                const tr = document.createElement('tr');
                const name = document.createElement('td');
                name.className = 'mono';
                name.textContent = f.path;
                const role = document.createElement('td');
                role.textContent = roles[f.role] || f.role;
                const size = document.createElement('td');
                size.textContent = uploadGiB(f.size);
                size.style.textAlign = 'right';
                size.style.whiteSpace = 'nowrap';
                const st = document.createElement('td');
                st.textContent = f.note ? statuses[f.status] + ': ' + f.note : statuses[f.status];
                if (f.status === 'conflict' || f.status === 'skipped') st.className = 'mu-bad';
                tr.append(name, role, size, st);
                tbody.appendChild(tr);
            });
            const ign = this.el('.mu-ignored');
            const shown = this.ignored.slice(0, 5).join(', ') + (this.ignored.length > 5 ? ' and ' + (this.ignored.length - 5) + ' more' : '');
            ign.textContent = this.ignored.length ? 'Not sent (not .gguf): ' + shown : '';
            ign.hidden = !this.ignored.length;
            this.el('.mu-files').hidden = false;
            let summary = uploadGiB(p.to_send) + ' to send.';
            if (p.available >= 0) summary += ' ' + uploadGiB(p.available) + ' free.';
            this.el('.mu-summary').textContent = summary;
            if (p.error) this.message(p.error, 'error');
            else if (!keepMessage) this.message('', '');
            this.updateButtons();
        },

        canStart() {
            const p = this.plan;
            return !!p && !p.error && p.files.some(f => f.status === 'new' || f.status === 'resume' || f.status === 'done');
        },

        updateButtons() {
            this.el('.mu-start').disabled = this.busy || !this.canStart();
            this.el('.mu-start').hidden = this.busy;
            this.el('.mu-stop').hidden = !this.busy;
            this.el('.mu-close').disabled = this.busy;
            this.el('.mu-folder').disabled = this.busy;
            this.el('.mu-drop').classList.toggle('mu-disabled', this.busy);
            this.el('.mu-drop').querySelectorAll('button').forEach(b => { b.disabled = this.busy; });
        },

        async start() {
            if (!this.canStart() || this.busy) return;
            this.busy = true;
            this.controller = new AbortController();
            this.updateButtons();
            this.message('', '');
            const box = this.el('.mu-progress-box');
            const bar = this.el('.mu-progress');
            const text = this.el('.mu-progress-text');
            box.hidden = false;
            bar.value = 0;
            text.textContent = 'Starting…';
            const t0 = Date.now();
            window.addEventListener('beforeunload', uploadBeforeUnload);
            try {
                const out = await uploadSend(this.plan.folder, this.entries, this.plan, {
                    fetch: fetch.bind(window),
                    signal: this.controller.signal,
                    sleep: ms => new Promise(r => setTimeout(r, ms)),
                    onProgress: (sent, total, path) => {
                        bar.value = total ? sent / total : 1;
                        const secs = (Date.now() - t0) / 1000;
                        const rate = secs > 0 ? sent / secs / (1024 * 1024) : 0;
                        text.textContent = uploadGiB(sent) + ' of ' + uploadGiB(total) + ' · ' + Math.round(rate) + ' MiB/s · ' + path;
                    },
                });
                bar.value = 1;
                text.textContent = 'Done.';
                const n = out.new_models || 0;
                this.message(n === 1 ? 'Added 1 model.' : 'Added ' + n + ' models.', 'ok');
                this.entries = [];
                this.plan = null;
                this.el('.mu-files').hidden = true;
                if (typeof htmx !== 'undefined') htmx.trigger(document.body, 'modelsChanged');
            } catch (e) {
                if (e && e.name === 'AbortError') {
                    this.message('Stopped. The data sent so far is kept: pick the same files again to continue.', 'error');
                } else {
                    this.message((e && e.message) || 'The upload failed.', 'error');
                }
            } finally {
                window.removeEventListener('beforeunload', uploadBeforeUnload);
                this.busy = false;
                this.controller = null;
                this.updateButtons();
                this.loadPartials();
                // After a stop or a failure, ask again what is on the server, so
                // Upload continues from there.
                if (this.entries.length) this.refreshPlan(true);
            }
        },

        stop() {
            if (this.controller) this.controller.abort();
        },

        // loadPartials lists the unfinished uploads, each with a Discard
        // button. A failed request says so in the dialog's message line.
        async loadPartials() {
            const box = this.el('.mu-partials');
            let r;
            try {
                r = await uploadJSON(fetch, 'GET', '/api/models/uploads');
            } catch (e) {
                this.message('Could not reach llama-toolchest to list unfinished uploads.', 'error');
                return;
            }
            if (!r.ok) {
                this.message(uploadErrorText(r, 'Listing unfinished uploads failed'), 'error');
                return;
            }
            const list = Array.isArray(r.body) ? r.body : [];
            const ul = box.querySelector('ul');
            ul.innerHTML = '';
            const byFolder = new Map();
            list.forEach(p => {
                if (!byFolder.has(p.folder)) byFolder.set(p.folder, []);
                byFolder.get(p.folder).push(p);
            });
            byFolder.forEach((parts, folder) => {
                const li = document.createElement('li');
                const bytes = parts.reduce((n, p) => n + p.bytes, 0);
                const label = document.createElement('span');
                label.className = 'mono';
                label.textContent = folder + ' (' + parts.length + (parts.length === 1 ? ' file, ' : ' files, ') + uploadGiB(bytes) + ') ';
                const btn = document.createElement('button');
                btn.type = 'button';
                btn.className = 'outline secondary mu-small';
                btn.textContent = 'Discard';
                btn.title = 'Delete the unfinished files of this upload';
                btn.disabled = this.busy;
                btn.onclick = async () => {
                    btn.disabled = true;
                    let r;
                    try {
                        r = await uploadJSON(fetch, 'POST', '/api/models/uploads/discard', { folder, paths: parts.map(p => p.path) });
                    } catch (e) {
                        r = null;
                    }
                    if (!r || !r.ok) {
                        // Keep the row: its files are still there.
                        btn.disabled = false;
                        this.message(r ? uploadErrorText(r, 'Discarding ' + folder + ' failed') : 'Could not reach llama-toolchest to discard ' + folder + '.', 'error');
                        return;
                    }
                    this.message('', '');
                    this.loadPartials();
                    if (this.entries.length) this.refreshPlan();
                };
                li.append(label, btn);
                ul.appendChild(li);
            });
            box.hidden = !byFolder.size;
        },
    };

    function uploadBeforeUnload(e) {
        e.preventDefault();
        e.returnValue = '';
    }

    // The template's buttons call modelUpload; the node tests load the
    // pure parts.
    if (typeof window !== 'undefined') window.modelUpload = modelUpload;
    if (typeof module !== 'undefined') {
        module.exports = { uploadSplitPicked, uploadSend, uploadGiB, uploadIsGGUF, UPLOAD_CHUNK };
    }
})();
