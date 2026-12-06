// Runs static/live-list.js against a minimal DOM stub: a live update of the
// registration requests keeps the owner an admin chose (select[data-keep-value],
// by its id) while the new list still offers it.
// Usage: node live_list_values_test.js <path to live-list.js>
'use strict';
const fs = require('fs');
const src = fs.readFileSync(process.argv[2], 'utf8');
const fail = (m) => { console.error('FAIL: ' + m); process.exit(1); };

// select is a select whose page-selected option is def and whose value is value.
function select(id, values, value, def) {
  return { id, value, options: values.map(v => ({ value: v, defaultSelected: v === (def === undefined ? value : def) })) };
}
const list = {
  id: 'registrations', selects: [],
  hasAttribute(a) { return a === 'data-live-list'; },
  contains() { return false; },
  querySelector() { return null; },
  querySelectorAll(q) { return q === 'select[data-keep-value]' ? this.selects : []; },
};
const l = {};
const document = {
  activeElement: null,
  body: { addEventListener(n, f) { (l[n] = l[n] || []).push(f); } },
  querySelector() { return null; },
  querySelectorAll() { return []; },
  getElementById() { return null; },
};
const window = { scrollX: 0, scrollY: 0, scrollTo() {} };
new Function('document', 'window', src)(document, window);
const fire = (n) => l[n].forEach(f => f({ target: list }));

// The admin chose u-bob for request A; request B arrives.
list.selects = [select('reg-owner-A', ['u-root', 'u-bob'], 'u-bob', 'u-root')];
fire('htmx:sseBeforeMessage');
list.selects = [select('reg-owner-A', ['u-root', 'u-bob'], 'u-root'), select('reg-owner-B', ['u-root', 'u-bob'], 'u-root')];
fire('htmx:sseMessage');
if (list.selects[0].value !== 'u-bob') fail('the chosen owner was reset: ' + list.selects[0].value);
if (list.selects[1].value !== 'u-root') fail('another request changed: ' + list.selects[1].value);

// An untouched select keeps the default of the new list.
list.selects = [select('reg-owner-C', ['u-root', 'u-bob'], 'u-root')];
fire('htmx:sseBeforeMessage');
list.selects = [select('reg-owner-C', ['u-root', 'u-bob'], 'u-bob')];
fire('htmx:sseMessage');
if (list.selects[0].value !== 'u-bob') fail('an untouched select did not keep the new default: ' + list.selects[0].value);

// An owner the new list no longer offers is not chosen.
list.selects = [select('reg-owner-A', ['u-root', 'u-bob'], 'u-bob', 'u-root')];
fire('htmx:sseBeforeMessage');
list.selects = [select('reg-owner-A', ['u-root'], 'u-root')];
fire('htmx:sseMessage');
if (list.selects[0].value !== 'u-root') fail('an owner no longer offered was chosen: ' + list.selects[0].value);
