// Drives web/static/sound-try.js with the stub document in dom.js: Make
// sounds posts the form to the instance's route, take rows appear once
// each as the job reads come in (so a playing take is not rebuilt), Keep
// seed fills the Seed field, Cancel deletes the job, a refused or
// unreachable Make sounds or Cancel shows why through apiCall's notice
// (errors.js) with no unhandled rejection, and reopening the dialog for
// another instance starts clean. Run by
// internal/api/js_sound_try_test.go.
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const { El, makeDocument } = require('./dom.js');

const doc = makeDocument();
global.window = global;
const ids = ['sound-try-dialog', 'sound-try-name', 'sound-try-prompt', 'sound-try-duration', 'sound-try-takes-n',
  'sound-try-seed', 'sound-try-normalize', 'sound-try-note', 'sound-try-credit', 'sound-try-status',
  'sound-try-takes', 'sound-try-cancel', 'sound-try-make'];
const E = {};
for (const id of ids) { E[id] = new El('div'); E[id].id = id; doc.body.appendChild(E[id]); }
E['sound-try-normalize'].checked = true;
let shown = 0;
E['sound-try-dialog'].showModal = () => { shown++; };

let timers = [];
global.setTimeout = f => { timers.push(f); return timers.length; };
global.clearTimeout = () => {};
const runTimers = () => { const t = timers; timers = []; t.forEach(f => f()); };
const settle = () => new Promise(r => setImmediate(r));

// fetch answers from a queue of job reads; it records every call.
// failNext, when set, answers the next call instead.
let calls = [], jobReads = [], failNext = null;
const resp = (code, body) => ({ ok: code < 300, status: code, json: async () => body,
  text: async () => JSON.stringify(body), headers: { get: () => 'application/json' } });
global.fetch = async (url, opt) => {
  calls.push({ url, opt });
  if (failNext) { const f = failNext; failNext = null; return f(); }
  if (opt && opt.method === 'POST') return resp(202, { id: 'job1', status: 'running', phase: 'starting', queue_position: 0 });
  if (opt && opt.method === 'DELETE') return resp(204, {});
  return resp(200, jobReads.shift());
};

eval(fs.readFileSync(path.join(__dirname, 'errors.js'), 'utf8'));
eval(fs.readFileSync(path.join(__dirname, 'sound-try.js'), 'utf8'));
const notice = () => doc.getElementById('error-notice');
const noticeText = () => notice().querySelector('.error-notice-text').textContent;
let unhandled = null;
process.on('unhandledRejection', e => { unhandled = e; });

const take = (i, status) => ({ index: i, seed: 11 + i, status, seconds: 0.5,
  audio_url: status === 'succeeded' ? '/api/gen/sound/jobs/job1/takes/' + i + '/audio' : undefined });

(async () => {
  assert.strictEqual(soundTry.soundFileName('Metal sword swing and impact', 12), 'metal-sword-swing-s12.wav');
  assert.strictEqual(soundTry.soundFileName('  !! ', 3), 'sound-s3.wav');

  const btn = new El('button');
  btn.dataset = { id: 'sfx0', name: 'SA3', sound: JSON.stringify({ min_seconds: 0.1, max_seconds: 30, max_takes: 8,
    attribution: { text: 'Powered by Stability AI', url: 'https://stability.ai/' } }) };
  soundTry.open(btn);
  assert.strictEqual(shown, 1);
  assert.strictEqual(E['sound-try-credit'].children[0].textContent, 'Powered by Stability AI');
  assert.strictEqual(E['sound-try-note'].textContent, '');

  // No prompt: nothing is sent.
  await soundTry.submit();
  assert.strictEqual(calls.length, 0);
  assert.match(E['sound-try-status'].textContent, /prompt/);

  E['sound-try-prompt'].value = 'Metal sword swing';
  E['sound-try-duration'].value = '0.5';
  E['sound-try-takes-n'].value = '2';
  E['sound-try-seed'].value = '';
  jobReads.push({ status: 'running', phase: 'generating', takes: [take(0, 'succeeded'), take(1, 'running')] });
  await soundTry.submit(); await settle();
  assert.strictEqual(calls[0].url, '/api/gen/instances/sfx0/sound');
  assert.deepStrictEqual(JSON.parse(calls[0].opt.body), { prompt: 'Metal sword swing', duration: 0.5, takes: 2, normalize: true });
  assert.strictEqual(calls[1].url, '/api/gen/sound/jobs/job1');
  assert.strictEqual(E['sound-try-status'].textContent, 'Making take 2 of 2.');
  assert.strictEqual(E['sound-try-cancel'].hidden, false);
  assert.strictEqual(E['sound-try-make'].disabled, true);
  const rows = E['sound-try-takes'].children;
  assert.strictEqual(rows.length, 1);
  const first = rows[0];
  const audio = first.children[0];
  assert.strictEqual(audio.src, '/api/gen/sound/jobs/job1/takes/0/audio');
  assert.strictEqual(audio.volume, 0.5);
  assert.strictEqual(first.children[2].getAttribute('download'), 'metal-sword-swing-s11.wav');

  // The next read adds take 1 and keeps take 0's row as it was.
  jobReads.push({ status: 'succeeded', takes: [take(0, 'succeeded'), take(1, 'succeeded')] });
  runTimers(); await settle();
  assert.strictEqual(rows.length, 2);
  assert.strictEqual(rows[0], first);
  assert.strictEqual(E['sound-try-status'].textContent, 'Done: 2 takes.');
  assert.strictEqual(E['sound-try-cancel'].hidden, true);
  assert.strictEqual(E['sound-try-make'].disabled, false);
  assert.strictEqual(timers.length, 0, 'a finished job is not read again');

  // Keep seed copies take 1's seed.
  rows[1].children[3].dispatch('click');
  assert.strictEqual(E['sound-try-seed'].value, '12');

  // A seed is sent as a number; Cancel deletes the running job.
  calls = [];
  jobReads.push({ status: 'running', phase: 'generating', takes: [take(0, 'running')] });
  await soundTry.submit(); await settle();
  assert.strictEqual(JSON.parse(calls[0].opt.body).seed, 12);
  assert.strictEqual(E['sound-try-takes'].children.length, 0, 'a new job starts with no rows');
  jobReads.push({ status: 'cancelled', takes: [take(0, 'cancelled')] });
  await soundTry.cancel(); await settle();
  assert.strictEqual(calls[2].url, '/api/gen/sound/jobs/job1');
  assert.strictEqual(calls[2].opt.method, 'DELETE');
  assert.strictEqual(E['sound-try-status'].textContent, 'Cancelled after 0 takes.');

  // A refused Cancel shows the server's reason; the job goes on.
  failNext = async () => ({ ok: false, status: 409, headers: { get: () => 'text/plain' },
    text: async () => 'the job already ended' });
  await soundTry.cancel(); await settle();
  assert.strictEqual(notice().hidden, false);
  assert.strictEqual(noticeText(), 'Not cancelled: the job already ended');

  // An unreachable server on Cancel says so, and the rejection is handled.
  failNext = async () => { throw new TypeError('Failed to fetch'); };
  await soundTry.cancel(); await settle();
  assert.strictEqual(noticeText(), 'Not cancelled: the server could not be reached.');
  assert.strictEqual(unhandled, null, 'Cancel left an unhandled rejection');

  // A Cancel that works clears the notice.
  jobReads.push({ status: 'cancelled', takes: [] });
  await soundTry.cancel(); await settle();
  assert.strictEqual(notice().hidden, true, 'a Cancel that worked left the notice');

  // A refused Make sounds shows the reason and lets the user try again.
  failNext = async () => ({ ok: false, status: 400, headers: { get: () => 'application/json' },
    text: async () => JSON.stringify({ error: { message: 'duration must be at most 30 seconds' } }) });
  await soundTry.submit(); await settle();
  assert.strictEqual(noticeText(), 'Not made: duration must be at most 30 seconds');
  assert.strictEqual(E['sound-try-make'].disabled, false);
  assert.strictEqual(E['sound-try-status'].textContent, '');
  failNext = async () => { throw new TypeError('Failed to fetch'); };
  await soundTry.submit(); await settle();
  assert.strictEqual(noticeText(), 'Not made: the server could not be reached.');
  assert.strictEqual(E['sound-try-make'].disabled, false);
  assert.strictEqual(unhandled, null, 'Make sounds left an unhandled rejection');

  // Another instance opens clean, with its own note and no credit.
  const moss = new El('button');
  moss.dataset = { id: 'sfx1', name: 'MOSS', sound: JSON.stringify({ min_seconds: 0.1, max_seconds: 30, max_takes: 8, note: 'Each take takes about 30–40 s.' }) };
  soundTry.open(moss);
  assert.strictEqual(E['sound-try-status'].textContent, '');
  assert.strictEqual(E['sound-try-credit'].children.length, 0);
  assert.match(E['sound-try-note'].textContent, /30–40 s/);
  assert.strictEqual(soundTry._state().inst, 'sfx1');

  // Status lines.
  assert.strictEqual(soundTry.statusText({ status: 'queued', queue_position: 2, takes: [] }), 'Waiting for the GPU: 2 jobs first.');
  assert.strictEqual(soundTry.statusText({ status: 'running', phase: 'starting', takes: [] }), 'Starting the instance.');
  assert.match(soundTry.statusText({ status: 'failed', error: 'take 1: boom', takes: [take(0, 'succeeded')] }), /^Failed: take 1: boom The takes made/);
  console.log('ALL PASS');
})().catch(e => { console.error(e); process.exit(1); });
