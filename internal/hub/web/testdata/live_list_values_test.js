// Runs static/live-list.js against a minimal DOM stub: a live update of the
// registration requests keeps the owner an admin chose (select[data-keep-value],
// by its id) while the new list still offers it; when it no longer does,
// nothing is chosen and Approve stays disabled until a fresh choice, also
// across further updates (follow-up A6).
// Usage: node live_list_values_test.js <path to live-list.js>
'use strict';
const fs = require('fs');
const src = fs.readFileSync(process.argv[2], 'utf8');
const fail = (m) => { console.error('FAIL: ' + m); process.exit(1); };

// select is a select whose page-selected option is def and whose value is value.
function select(id, values, value, def) {
  const attrs = {};
  const button = { disabled: false };
  return {
    id, value, selectedIndex: values.indexOf(value),
    options: values.map(v => ({ value: v, defaultSelected: v === (def === undefined ? value : def) })),
    form: { querySelector(q) { return q === '[data-control="approve"]' ? button : null; } },
    button,
    hasAttribute(a) { return a in attrs; },
    setAttribute(a, v) { attrs[a] = v; },
    removeAttribute(a) { delete attrs[a]; },
  };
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

// An owner the new list no longer offers is not replaced by the page default:
// nothing is chosen and Approve is disabled.
list.selects = [select('reg-owner-A', ['u-root', 'u-bob'], 'u-bob', 'u-root')];
fire('htmx:sseBeforeMessage');
list.selects = [select('reg-owner-A', ['u-root'], 'u-root')];
fire('htmx:sseMessage');
let a = list.selects[0];
if (a.selectedIndex !== -1) fail('an owner no longer offered was replaced: index ' + a.selectedIndex);
if (!a.button.disabled) fail('Approve is enabled without a fresh owner choice');

// A second update keeps that state: the default is not chosen again.
fire('htmx:sseBeforeMessage');
list.selects = [select('reg-owner-A', ['u-root'], 'u-root')];
fire('htmx:sseMessage');
a = list.selects[0];
if (a.selectedIndex !== -1 || !a.button.disabled) fail('a second update re-enabled Approve: index ' + a.selectedIndex + ', disabled ' + a.button.disabled);

// A fresh choice enables Approve again; the next update keeps that choice.
a.selectedIndex = 0; a.value = 'u-root';
l['change'].forEach(f => f({ target: a }));
if (a.button.disabled || a.hasAttribute('data-fresh-choice')) fail('a fresh choice did not enable Approve');
