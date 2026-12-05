// Drives web/static/phone-shell.js with the DOM stub: the Sections bar
// copies the status summary after each monitor poll, shows it only while
// the status card is off the screen, and a tap on it scrolls to the top.
// Run by internal/api/js_phone_shell_test.go.
const assert = require('assert');
const fs = require('fs');
const { El, makeDocument } = require('./dom.js');

global.window = global;
let scrolled = null;
window.scrollTo = o => { scrolled = o; };
let observer = null;
global.IntersectionObserver = class {
  constructor(cb) { this.cb = cb; observer = this; }
  observe(el) { this.el = el; }
};

const doc = makeDocument();
const nav = doc.body.appendChild(new El('nav'));
const status = nav.appendChild(new El('div')); status.className = 'status-block';
const monitor = status.appendChild(new El('div')); monitor.id = 'monitor-bar';
const bar = doc.body.appendChild(new El('header')); bar.className = 'phone-bar';
const summary = bar.appendChild(new El('button')); summary.className = 'phone-summary';

eval(fs.readFileSync('phone-shell.js', 'utf8'));

// A monitor poll: the summary is copied, without the spaces around it.
const line = monitor.appendChild(new El('p')); line.className = 'monitor-summary';
line.textContent = '  VRAM 5.0/32.0GiB · CPU 6% · RAM 20.0/64.0GiB\n';
doc.body.dispatch('htmx:afterSettle', { target: monitor });
assert.strictEqual(summary.textContent, 'VRAM 5.0/32.0GiB · CPU 6% · RAM 20.0/64.0GiB');

// A swap somewhere else leaves it.
line.textContent = 'changed';
doc.body.dispatch('htmx:afterSettle', { target: new El('div') });
assert.strictEqual(summary.textContent, 'VRAM 5.0/32.0GiB · CPU 6% · RAM 20.0/64.0GiB');

// The bar shows the summary only while the status card is off the screen.
assert.strictEqual(observer.el, status);
observer.cb([{ isIntersecting: false }]);
assert.ok(bar.classList.contains('status-away'));
observer.cb([{ isIntersecting: true }]);
assert.ok(!bar.classList.contains('status-away'));

// A tap on the summary goes back to the top, where the full status is.
summary.click();
assert.deepStrictEqual(scrolled, { top: 0, behavior: 'smooth' });

console.log('ALL PASS');
