'use strict';

// Runs the previous usage.js (usage_previous_script.js) against the elements
// of a page rendered by the current templates (a JSON list written by
// TestUsagePreviousScriptStillMovesRows). A tab that still runs the previous
// script after a Hub upgrade receives the new table through its automatic
// refresh; it must still be able to choose rows, a destination and Move.

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const elements = JSON.parse(fs.readFileSync(process.argv[2], 'utf8'));
const document = {activeElement: null, body: {on: new Map(), addEventListener(name, fn) { this.on.set(name, fn); }}};
const ids = new Map();
const nodes = elements.map(({tag, attrs}) => {
  const item = {
    tag, attrs, id: attrs.id || '', name: attrs.name || '', value: attrs.value || '',
    hidden: 'hidden' in attrs, checked: false, disabled: 'disabled' in attrs, textContent: '',
    setAttribute(name, value) { this.attrs[name] = String(value); },
    hasAttribute(name) { return name in this.attrs; },
    focus() { document.activeElement = this; },
    closest(selector) { return selector === '#' + this.id ? this : null; },
  };
  if (item.id) ids.set(item.id, item);
  return item;
});
const members = nodes.filter((item) => item.tag === 'input' && item.name === 'member' && item.attrs.form === 'usage-selected');
const choices = nodes.filter((item) => 'data-usage-choice' in item.attrs);
const selectAll = nodes.find((item) => 'data-usage-select-all' in item.attrs);
const options = nodes.filter((item) => item.tag === 'option' && item.attrs.parent === 'bucket');
const form = ids.get('usage-selected');
for (const id of ['usage-page', 'usage-batch-open', 'usage-batch', 'usage-batch-submit', 'usage-batch-cancel', 'usage-selected', 'usage-selected-count']) {
  assert.ok(ids.has(id), 'the new fragment still has #' + id);
}
assert.ok(members.length > 0 && choices.length > members.length, 'row and select-all choice cells');
assert.ok(options.some((item) => item.value && !('disabled' in item.attrs)), 'a destination bucket to choose');
assert.equal(ids.get('usage-batch-open').hidden, true, 'the current script never shows the opener');

const bucket = {value: '', matches: () => true, hasAttribute: () => false, focus() { document.activeElement = this; }};
form.elements = {bucket};
form.reset = () => { for (const row of members) row.checked = false; bucket.value = ''; };
const page = Object.assign(ids.get('usage-page'), {
  on: new Map(),
  addEventListener(name, fn) { this.on.set(name, fn); },
  querySelectorAll(selector) {
    if (selector === '[data-usage-choice]') return choices;
    if (selector.startsWith('input[name="member"]')) return members;
    return [];
  },
  querySelector(selector) { return selector === '[data-usage-select-all]' ? selectAll || null : null; },
});
document.getElementById = (id) => ids.get(id) || null;
for (const row of members) row.matches = () => true;
vm.runInNewContext(fs.readFileSync(path.join(__dirname, 'usage_previous_script.js'), 'utf8'), {
  document, window: {htmx: {trigger() {}}}, setTimeout: (fn) => fn(), clearTimeout() {},
});

// The automatic refresh swaps the new table into the old tab.
document.body.on.get('htmx:afterSwap')({detail: {target: {id: 'usage-data'}}});
const el = (name) => ids.get('usage-' + name);
assert.equal(el('batch-open').hidden, false, 'the previous script offers its Move to bucket mode');
assert.ok(choices.every((cell) => cell.hidden), 'and hides the always-visible checkboxes until it is chosen');
assert.equal(el('batch').hidden, true);

const click = (item) => page.on.get('click')({target: item, button: 0, detail: 1});
click(el('batch-open'));
assert.equal(el('batch').hidden, false);
assert.ok(choices.every((cell) => !cell.hidden));
members[0].checked = true;
page.on.get('change')({target: members[0]});
bucket.value = options.find((item) => item.value && !('disabled' in item.attrs)).value;
page.on.get('change')({target: bucket});
assert.equal(el('selected-count').textContent, '1 selected');
assert.equal(el('batch-submit').textContent, 'Move 1 row');
assert.equal(el('batch-submit').disabled, false, 'the previous script can submit the move');
click(el('batch-cancel'));
assert.equal(members[0].checked, false);
assert.equal(el('batch').hidden, true);
