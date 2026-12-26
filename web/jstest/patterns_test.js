// Checks the pattern of every input in the templates as a browser does:
// compiled with the v flag and matched against the whole value.
// inputs.json comes from TestInputPatternsJS.
const inputs = require('./inputs.json');

// What the fields must take and refuse, by the input's name. The server
// changes a build tag to lower case, so the field takes capitals.
const samples = {
    id: { ok: ['main', 'qwen4-35b_a3b.v2', '-'], bad: ['Main', 'a b', 'a/b', 'ä'] },
    tag: { ok: ['rocwmma', 'mtp-2', 'ROCWMMA'], bad: ['a b', '-a', 'a.b', 'a_b'] },
};

let failed = 0;
const seen = {};
for (const { File, Name, Pattern } of inputs) {
    const where = `${File}: ${Name} pattern ${Pattern}`;
    let re;
    try {
        re = new RegExp(`^(?:${Pattern})$`, 'v');
    } catch (e) {
        console.log(`FAIL ${where} is ignored by browsers: ${e.message}`);
        failed++;
        continue;
    }
    seen[Name] = (seen[Name] || 0) + 1;
    const s = samples[Name] || { ok: [], bad: [] };
    for (const [values, want] of [[s.ok, true], [s.bad, false]]) {
        for (const v of values) {
            if (re.test(v) !== want) {
                console.log(`FAIL ${where}: "${v}" is ${want ? 'refused' : 'taken'}`);
                failed++;
            }
        }
    }
}
for (const name of Object.keys(samples)) {
    if (!seen[name]) {
        console.log(`FAIL no input named ${name} with a valid pattern found`);
        failed++;
    }
}
if (failed) process.exit(1);
console.log('ALL PASS');
