'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const listeners = () => ({
  on: new Map(),
  addEventListener(name, fn) { this.on.set(name, fn); },
  fire(name, event) { return this.on.get(name)?.(event); },
});
const node = (extra = {}) => ({
  hidden: false, value: '', checked: false, textContent: '', dataset: {},
  setAttribute(name, value) { this[name] = value; },
  hasAttribute(name) { return Boolean(this[name]); },
  closest() { return null; },
  focus() { document.activeElement = this; },
  ...extra,
});
const names = new Map();
const rows = [node(), node(), node()];
const cells = rows.map(() => node());
const all = node({'data-usage-select-all': true, matches: () => true});
const destination = node({matches: () => true});
const form = node({
  elements: {bucket: destination},
  reset() { for (const row of rows) row.checked = false; destination.value = ''; },
});
const matches = [
  node({dataset: {usageCandidate: 'Beta Codex codex-profile@example.test build'}}),
  node({dataset: {usageCandidate: 'Alpha Claude Code anthro-user@example.test lab'}}),
];
const source = node({'data-usage-refresh': true});
const fired = [];
let busyPanel = false;
let rowControls = [];
const page = {
  ...listeners(),
  querySelectorAll(selector) {
    if (selector === '[data-usage-choice]') return cells;
    if (selector === '[data-usage-candidate]') return matches;
    if (selector === '[data-key]') return rowControls;
    if (selector.startsWith('input[name="member"]')) return rows;
    return [];
  },
  querySelector(selector) {
    if (selector === '[data-usage-select-all]') return all;
    if (selector.includes(':popover-open') && busyPanel) return node();
    return null;
  },
};
const document = {
  body: listeners(), activeElement: null,
  getElementById(id) { return names.get(id) || null; },
};
const el = (name) => names.get('usage-' + name);
const tray = ['page', 'batch-open', 'batch', 'batch-submit', 'batch-cancel', 'selected', 'selected-count', 'candidate-filter',
  'candidate-search', 'search-count', 'candidates-no-match'];
for (const name of tray) names.set('usage-' + name, node());
names.set('usage-page', page);
names.set('usage-selected', form);
vm.runInNewContext(fs.readFileSync(path.join(__dirname, '../static/usage.js'), 'utf8'), {
  document, window: {htmx: {trigger(_el, name) { fired.push(name); }}}, setTimeout(fn) { fn(); },
});

function click(id) { page.fire('click', {target: {closest: (selector) => selector === '#usage-' + id}}); }
function refresh(kind, trigger = 'timer', target = null) {
  const detail = {elt: source, requestConfig: {elt: source, triggeringEvent: {type: trigger}}, target};
  const event = {detail, prevented: false, preventDefault() { this.prevented = true; }};
  document.body.fire('htmx:' + kind, event);
  return event;
}

assert.equal(el('batch-open').hidden, false, 'named action is the entry point');
assert.equal(el('batch').hidden, true);
assert.ok(cells.every((cell) => cell.hidden), 'selection controls are outside the ordinary review flow');
click('batch-open');
assert.equal(el('batch').hidden, false);
assert.ok(cells.every((cell) => !cell.hidden));
assert.equal(document.activeElement, destination, 'keyboard focus enters the named workflow');
assert.equal(el('batch-submit').disabled, true, 'explicit destination and rows are required');
rows[0].checked = true;
page.fire('change', {target: node({matches: () => true})});
assert.equal(el('selected-count').textContent, '1 selected');
assert.equal(all.indeterminate, true);
assert.equal(el('batch-submit').disabled, true);
destination.value = 'named-bucket';
page.fire('change', {target: destination});
assert.equal(el('batch-submit').disabled, false);
assert.equal(el('batch-submit').textContent, 'Move 1 row');
all.checked = true;
page.fire('change', {target: all});
assert.equal(el('batch-submit').textContent, 'Move 3 rows');
assert.equal(el('selected-count').textContent, '3 selected');
assert.equal(refresh('beforeRequest').prevented, true, 'background request cannot discard the move in progress');
document.activeElement = null;
click('batch-cancel');
assert.ok(rows.every((row) => !row.checked));
assert.equal(destination.value, '');
assert.equal(document.activeElement, el('batch-open'));
assert.equal(fired.at(-1), 'usage-refreshed', 'deferred data refresh resumes after cancel');

el('candidate-search').value = 'CLAUDE lab';
page.fire('input', {target: el('candidate-search')});
assert.equal(matches[0].hidden, true);
assert.equal(matches[1].hidden, false);
assert.equal(el('search-count').textContent, '1 of 2 sessions on this page');
document.body.fire('htmx:afterSwap', {detail: {target: {id: 'usage-data'}}});
assert.equal(matches[0].hidden, true, 'live replacement re-applies the search');

busyPanel = true;
assert.equal(refresh('beforeSwap').detail.shouldSwap, false, 'an editor opened after the request also prevents a stale swap');
assert.equal(refresh('beforeRequest', 'usage-monitor-changed').prevented, false, 'the explicit save can read back the new monitor');
const savedRow = node({dataset: {key: 'monitor-a'}, querySelectorAll: () => []});
const focusedAction = node({dataset: {control: 'start-monitor'}, closest: (query) => query === '[data-key]' ? savedRow : null});
document.activeElement = focusedAction;
rowControls = [savedRow];
refresh('beforeSwap', 'usage-monitor-changed', {contains: (item) => item === focusedAction});
document.body.fire('htmx:afterSwap', {detail: {target: {id: 'usage-data'}}});
assert.equal(document.activeElement, savedRow, 'a successful nomination falls back to the same row when its original control disappeared');

const inline = node({checked: true, defaultChecked: false});
const afterSetting = (ok, header) => document.body.fire('htmx:afterRequest', {detail: {
  elt: {classList: {contains: (name) => name === 'usage-auto-inline'}, querySelector: () => inline},
  successful: ok, xhr: {getResponseHeader: () => header},
}});
afterSetting(true, null);
assert.equal(inline.checked, false, 'a stale row must not appear enabled after a refused change');
inline.checked = true;
afterSetting(true, 'usage-monitor-changed');
assert.equal(inline.defaultChecked, true, 'committed checkbox state becomes the new default');
inline.checked = false;
afterSetting(false, null);
assert.equal(inline.checked, true, 'a lost response restores the last confirmed state');
