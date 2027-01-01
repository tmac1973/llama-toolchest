// The set list of the generation instance form (gen_instance_form in
// gen_instances.html): choosing a set shows the fields that it uses, and
// hides and disables the others, because a browser also sends hidden
// fields. Run by internal/api/js_gen_instance_form_test.go.
const assert = require('assert');
const fs = require('fs');
const { El } = require('./dom.js');

const form = new El('form');
const field = (attr, tag) => {
    const label = new El('label');
    label.setAttribute(attr, '');
    label.appendChild(new El(tag));
    form.appendChild(label);
    return label;
};
const text = field('data-text-model', 'select');
const server = ['port', 'extra_args', 'auto_start'].map(() => field('data-server-only', 'input'));
const option = (...attrs) => { const o = new El('option'); attrs.forEach((a) => o.setAttribute(a, '')); return o; };

const select = new El('select');
select.form = form;
const onchange = new Function(fs.readFileSync(__dirname + '/onchange.js', 'utf8'));
const choose = (o) => { select.selectedOptions = [o]; onchange.call(select); };
const serverShown = (on) => server.forEach((l) => {
    assert.strictEqual(l.hidden, !on);
    assert.strictEqual(l.children[0].disabled, !on);
});

choose(option('data-per-job'));
serverShown(false);
assert.strictEqual(text.hidden, true);

choose(option('data-text-cpu'));
serverShown(true);
assert.strictEqual(text.hidden, false);

choose(option());
serverShown(true);
assert.strictEqual(text.hidden, true);
console.log('ALL PASS');
