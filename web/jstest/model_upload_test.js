// Tests the pure parts of web/static/model-upload.js: how picked files
// become upload entries, and the send loop (chunks, a 409 that moves the
// offset, a retry after a network error, then finish). Run by
// internal/api/js_model_upload_test.go.
const assert = require('assert');
const path = require('path');
const { uploadSplitPicked, uploadSend, uploadGiB, UPLOAD_CHUNK } = require(path.join(__dirname, 'model-upload.js'));

const file = (name, size) => ({ name, size, slice: (a, b) => ({ start: a, end: b }) });

// A picked folder: its name is the suggested folder and is cut from the paths.
{
  const r = uploadSplitPicked([
    { file: file('m-Q4.gguf', 1), path: 'org--M-GGUF/m-Q4.gguf' },
    { file: file('mmproj.gguf', 1), path: 'org--M-GGUF/sub/mmproj.gguf' },
    { file: file('README.md', 1), path: 'org--M-GGUF/README.md' },
  ]);
  assert.strictEqual(r.folder, 'org--M-GGUF');
  assert.deepStrictEqual(r.entries.map(e => e.path), ['m-Q4.gguf', 'sub/mmproj.gguf']);
  assert.deepStrictEqual(r.ignored, ['README.md']);
}
// Picked files: no folder, paths are the names.
{
  const r = uploadSplitPicked([{ file: file('a.GGUF', 1), path: 'a.GGUF' }, { file: file('b.gguf', 1), path: '' }]);
  assert.strictEqual(r.folder, '');
  assert.deepStrictEqual(r.entries.map(e => e.path), ['a.GGUF', 'b.gguf']);
}
// Two dropped folders: no common folder, paths keep their folder.
{
  const r = uploadSplitPicked([{ file: file('a.gguf', 1), path: 'x/a.gguf' }, { file: file('b.gguf', 1), path: 'y/b.gguf' }]);
  assert.strictEqual(r.folder, '');
  assert.deepStrictEqual(r.entries.map(e => e.path), ['x/a.gguf', 'y/b.gguf']);
}

assert.strictEqual(uploadGiB(1024 * 1024 * 1024 * 3), '3.0 GiB');
assert.strictEqual(uploadGiB(1024 * 1024 * 512), '512 MiB');
assert.strictEqual(uploadGiB(2048), '2 KiB');

function response(status, body) {
  return { ok: status >= 200 && status < 300, status, json: async () => body };
}

(async () => {
  // A file of 2.5 chunks that resumes at 1 chunk, a 409 that moves the
  // offset, a network error that is retried, and a done file that is
  // only finished.
  const size = UPLOAD_CHUNK * 2 + 10;
  const big = file('big.gguf', size);
  const calls = [];
  let failOnce = true;
  let conflictOnce = true;
  const fetch = async (url, opts) => {
    calls.push({ url, opts });
    if (url.startsWith('/api/models/uploads/file')) {
      const q = new URLSearchParams(url.split('?')[1]);
      const offset = Number(q.get('offset'));
      if (offset === UPLOAD_CHUNK && conflictOnce) {
        conflictOnce = false;
        // The server already has more than the plan said.
        return response(409, { error: 'x', offset: UPLOAD_CHUNK + 5 });
      }
      if (offset === UPLOAD_CHUNK + 5 && failOnce) {
        failOnce = false;
        throw new TypeError('network');
      }
      return response(200, { offset: opts.body.end });
    }
    if (url === '/api/models/uploads/finish') return response(200, { files: 2, new_models: 1 });
    throw new Error('unexpected ' + url);
  };
  const progress = [];
  const out = await uploadSend('org--M', [{ file: big, path: 'big.gguf' }, { file: file('done.gguf', 3), path: 'done.gguf' }], {
    files: [
      { path: 'big.gguf', size, offset: UPLOAD_CHUNK, status: 'resume' },
      { path: 'done.gguf', size: 3, offset: 0, status: 'done' },
      { path: 'other.gguf', size: 3, offset: 0, status: 'conflict' },
    ],
  }, { fetch, signal: null, sleep: async () => {}, onProgress: (sent, total) => progress.push([sent, total]) });

  assert.deepStrictEqual(out, { files: 2, new_models: 1 });
  const puts = calls.filter(c => c.opts.method === 'PUT').map(c => new URLSearchParams(c.url.split('?')[1]).get('offset'));
  assert.deepStrictEqual(puts, [String(UPLOAD_CHUNK), String(UPLOAD_CHUNK + 5), String(UPLOAD_CHUNK + 5), String(UPLOAD_CHUNK * 2 + 5)]);
  const last = calls[calls.length - 1];
  assert.strictEqual(last.url, '/api/models/uploads/finish');
  assert.deepStrictEqual(JSON.parse(last.opts.body), { folder: 'org--M', files: [{ path: 'big.gguf', size }, { path: 'done.gguf', size: 3 }] });
  assert.deepStrictEqual(progress[progress.length - 1], [size - UPLOAD_CHUNK, size - UPLOAD_CHUNK]);

  // A 400 stops with the server's message.
  await assert.rejects(
    uploadSend('org--M', [{ file: file('a.gguf', 5), path: 'a.gguf' }], { files: [{ path: 'a.gguf', size: 5, offset: 0, status: 'new' }] },
      { fetch: async () => response(400, { error: 'a different file named a.gguf is already there' }), sleep: async () => {}, onProgress: () => {} }),
    /a different file named a.gguf/);

  // An abort is passed on as it is.
  const abort = new Error('aborted');
  abort.name = 'AbortError';
  await assert.rejects(
    uploadSend('org--M', [{ file: file('a.gguf', 5), path: 'a.gguf' }], { files: [{ path: 'a.gguf', size: 5, offset: 0, status: 'new' }] },
      { fetch: async () => { throw abort; }, sleep: async () => {}, onProgress: () => {} }),
    e => e.name === 'AbortError');

  console.log('ALL PASS');
})().catch(e => { console.error(e); process.exit(1); });
