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
  isConnected: true,
  getClientRects() { return this.hidden ? [] : [{}]; },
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
const pendingTimers = new Map();
let timerID = 0;
let busyPanel = false;
let editing = false;
let readOnlyOpen = false;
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
    if (selector.includes('[data-usage-protect]') && (editing || (readOnlyOpen && !selector.includes(':not(')))) return node();
    return null;
  },
};
const document = {
  body: listeners(), activeElement: null,
  getElementById(id) { return names.get(id) || null; },
};
const el = (name) => names.get('usage-' + name);
const tray = ['page', 'batch-open', 'batch', 'batch-submit', 'batch-cancel', 'selected', 'selected-count', 'candidate-filter',
  'candidate-search', 'search-count', 'candidates-no-match', 'refresh-progress'];
for (const name of tray) names.set('usage-' + name, node());
// Rendered hidden only for a tab still running the previous script.
names.get('usage-batch-open').hidden = true;
names.set('usage-page', page);
names.set('usage-selected', form);
vm.runInNewContext(fs.readFileSync(path.join(__dirname, '../static/usage.js'), 'utf8'), {
  document, window: {htmx: {trigger(_el, name, detail) { fired.push(detail?.usageManual ? 'manual' : name); }}},
  setTimeout(fn, delay = 0) {
    if (!delay) { fn(); return; }
    const id = ++timerID;
    pendingTimers.set(id, {fn, delay});
    return id;
  },
  clearTimeout(id) { pendingTimers.delete(id); },
});

function click(id) { page.fire('click', {target: {closest: (selector) => selector === '#usage-' + id}}); }
function refresh(kind, trigger = 'timer', target = null) {
  const detail = {elt: source, requestConfig: {elt: source, triggeringEvent: {type: trigger}}, target};
  const event = {detail, prevented: false, preventDefault() { this.prevented = true; }};
  document.body.fire('htmx:' + kind, event);
  return event;
}

// Ticking a row is the whole entry: no mode button, the checkboxes are
// always there and the move bar appears with the first tick.
assert.equal(el('batch').hidden, true, 'no move bar while no row is ticked');
assert.ok(cells.every((cell) => !cell.hidden), 'row checkboxes are always visible');
assert.equal(refresh('beforeRequest').prevented, false, 'an untouched list keeps refreshing');
rows[0].checked = true;
page.fire('change', {target: node({matches: () => true})});
assert.equal(el('batch').hidden, false, 'the first tick shows the move bar');
assert.equal(el('selected-count').textContent, '1 selected');
assert.equal(all.indeterminate, true);
assert.equal(el('batch-submit').disabled, true, 'a destination is still required');
destination.value = 'named-bucket';
page.fire('change', {target: destination});
assert.equal(el('batch-submit').disabled, false);
assert.equal(el('batch-submit').textContent, 'Move 1 row');
all.checked = true;
page.fire('change', {target: all});
assert.equal(el('batch-submit').textContent, 'Move 3 rows');
assert.equal(el('selected-count').textContent, '3 selected');
assert.equal(refresh('beforeRequest').prevented, true, 'background request cannot discard the move in progress');
assert.equal(refresh('beforeSwap').detail.shouldSwap, false, 'a late response cannot wipe the ticks');
document.activeElement = null;
click('batch-cancel');
assert.ok(rows.every((row) => !row.checked));
assert.equal(destination.value, '');
assert.equal(el('batch').hidden, true, 'cancel hides the move bar');
assert.equal(document.activeElement, all, 'focus returns to the selection column');
assert.equal(fired.at(-1), 'usage-refreshed', 'deferred data refresh resumes after cancel');

// Escape clears the ticks unless it closes an open panel first.
rows[1].checked = true;
page.fire('change', {target: node({matches: () => true})});
assert.equal(el('batch').hidden, false);
let escaped = false;
busyPanel = true;
page.fire('keydown', {key: 'Escape', preventDefault() { escaped = true; }});
assert.equal(rows[1].checked, true, 'Escape closes the open Details first and keeps the ticks');
busyPanel = false;
page.fire('keydown', {key: 'Escape', preventDefault() { escaped = true; }});
assert.equal(escaped, true);
assert.equal(rows[1].checked, false, 'Escape clears the ticks');
assert.equal(el('batch').hidden, true);

// Unticking the last row hides the bar and lets a deferred refresh through.
rows[2].checked = true;
page.fire('change', {target: node({matches: () => true})});
const beforeUntick = fired.length;
assert.equal(refresh('beforeRequest').prevented, true, 'one ticked row defers the timed read');
rows[2].checked = false;
page.fire('change', {target: node({matches: () => true})});
assert.equal(el('batch').hidden, true);
assert.equal(fired.length, beforeUntick + 1);
assert.equal(fired.at(-1), 'usage-refreshed', 'the deferred read runs once nothing is ticked');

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

// The context clearing checkbox is restored the same way after a refusal.
const keepSmall = node({checked: false, defaultChecked: true});
const afterContext = (ok, header) => document.body.fire('htmx:afterRequest', {detail: {
  elt: {classList: {contains: (name) => name === 'usage-auto-inline'},
    querySelector: (selector) => selector.split(',').some((part) => part.includes('"keep-small"')) ? keepSmall : null},
  successful: ok, xhr: {getResponseHeader: () => header},
}});
afterContext(false, null);
assert.equal(keepSmall.checked, true, 'a rejected context change restores the saved preference');
keepSmall.checked = false;
afterContext(true, 'usage-monitor-changed');
assert.equal(keepSmall.defaultChecked, false, 'a saved context change becomes the new default');

const refreshForm = node({'data-usage-refresh-submit': true});
const averagesID = 'usage-account-averages';
const reviewID = 'usage-review';
const region = {
  id: 'usage-subscription-data',
  contains: () => false,
  querySelectorAll: () => readOnlyOpen ? [{id: averagesID}, {id: reviewID}] : [],
};
function request(element, {manual = false, response = null} = {}) {
  const xhr = { getResponseHeader: (name) => name === 'X-Usage-Refresh' ? response : null };
  const requestConfig = {elt: element, triggeringEvent: {detail: {usageManual: manual}}};
  return (kind, extra = {}) => {
    const detail = {elt: element, xhr, requestConfig, target: region, shouldSwap: true, successful: true, ...extra};
    const event = {detail, prevented: false, preventDefault() { this.prevented = true; }};
    document.body.fire('htmx:' + kind, event);
    return event;
  };
}
function manualRead() {
  const read = request(source, {manual: true});
  assert.equal(read('beforeRequest').prevented, false);
  read('beforeSend');
  return read;
}
function runTimer(delay) {
  const entry = Array.from(pendingTimers).find(([, timer]) => timer.delay === delay);
  assert.ok(entry, `expected timer at ${delay}ms`);
  pendingTimers.delete(entry[0]);
  entry[1].fn();
}

busyPanel = false;
document.activeElement = null;
const oldRead = request(source);
oldRead('beforeSend');
const ready = request(refreshForm, {response: 'ready'});
const initialTriggers = fired.length;
ready('beforeSend');
ready('beforeSwap');
assert.equal(fired.length, initialTriggers, 'posting alone does not dispatch a data read');
ready('afterRequest');
assert.equal(fired.length, initialTriggers, 'manual read waits behind the existing data GET');
assert.equal(oldRead('beforeSwap').detail.shouldSwap, false, 'a read started before the newer POST cannot overwrite the view');
assert.equal(el('refresh-progress').textContent, 'Updating view…');
readOnlyOpen = true;
oldRead('afterRequest');
assert.equal(fired.at(-1), 'manual', 'POST completion eventually dispatches an explicit data read');
assert.equal(refresh('beforeRequest').prevented, true, 'background reads defer while readonly detail is open');

const pending = manualRead();
editing = true;
assert.equal(pending('beforeSwap').detail.shouldSwap, false, 'an edit opened in flight blocks even an explicit swap');
pending('afterRequest');
assert.match(el('refresh-progress').textContent, /waiting for editing/i);
editing = false;
const beforeResume = fired.length;
page.fire('toggle', {});
assert.equal(fired.length, beforeResume + 1);
assert.equal(fired.at(-1), 'manual', 'finishing the edit resumes the pending explicit read');
const read = manualRead();
assert.equal(read('beforeSwap').detail.shouldSwap, true, 'explicit read can refresh readonly review');
const nextAverages = node({tagName: 'DETAILS', open: false});
const nextReview = node({showPopover() { this.open = true; }});
names.set(averagesID, nextAverages);
names.set(reviewID, nextReview);
read('afterSwap');
read('afterRequest');
assert.equal(nextAverages.open, true, 'the refreshed Account averages stays open');
assert.equal(nextReview.open, true, 'the refreshed readonly account details stays open');
assert.equal(el('refresh-progress').textContent, 'Updated');
assert.deepEqual(Array.from(pendingTimers.values(), (timer) => timer.delay), [4500], 'ordinary refresh does not add quota follow-ups');

const queued = request(refreshForm, {response: 'queued'});
queued('beforeSend');
queued('afterRequest');
assert.deepEqual(Array.from(pendingTimers.values(), (timer) => timer.delay), [5000, 16000, 40000]);
const first = manualRead();
first('beforeSwap');
first('afterSwap');
first('afterRequest');
assert.match(el('refresh-progress').textContent, /checking for quota readings/i);
for (const delay of [5000, 16000, 40000]) {
  const beforeFollowup = fired.length;
  runTimer(delay);
  assert.equal(fired.length, beforeFollowup + 1);
  assert.equal(fired.at(-1), 'manual', 'queued quotas trigger bounded reads of the existing view');
  const followup = manualRead();
  followup('beforeSwap');
  followup('afterSwap');
  followup('afterRequest');
}
assert.deepEqual(Array.from(pendingTimers.values(), (timer) => timer.delay), [4500]);
runTimer(4500);
assert.equal(el('refresh-progress').textContent, '', 'the completed notice clears');

const refused = request(refreshForm);
refused('beforeSend');
const beforeRefusal = fired.length;
refused('afterRequest', {successful: false});
assert.equal(fired.length, beforeRefusal, 'a failed POST does not kick off quota reads');
assert.equal(el('refresh-progress').textContent, 'Could not request a refresh.');
assert.deepEqual(Array.from(pendingTimers.values(), (timer) => timer.delay), [4500]);

const noUpdate = request(refreshForm);
noUpdate('beforeSend');
noUpdate('afterRequest');
assert.equal(fired.length, beforeRefusal, 'a response without the refresh header leaves data untouched');

// A row is a shortcut to its own button. Refreshing or sorting the table
// must not leave the original opener attached to a different account.
const opened = [];
let selecting = false;
document.getSelection = () => ({isCollapsed: !selecting});
function usageRow(name) {
  const button = node({click: () => opened.push(name)});
  const row = node({querySelector: (q) => q.includes('[data-control="details"]') ? button : null});
  const cell = (part = '') => node({closest: (q) => {
    if (q.includes('tbody') && q.includes('tr')) return row;
    return part && q.split(',').map(s => s.trim()).includes(part) ? {} : null;
  }});
  return {button, cell};
}
function activate(item, part, extra = {}) {
  page.fire('click', {target: item.cell(part), button: 0, detail: 1, ...extra});
}
const original = usageRow('first');
activate(original);
assert.deepEqual(opened, ['first']);
assert.equal(document.activeElement, original.button, 'keyboard focus follows the invoked Details control');
const replacement = usageRow('second');
document.body.fire('htmx:afterSwap', {detail: {target: {id: 'usage-subscription-data'}}});
activate(replacement, '', {pointerType: 'touch'});
assert.deepEqual(opened, ['first', 'second']);
for (const part of ['button', 'a', 'input', 'label', 'select', 'summary', '[popover]', 'form', '[contenteditable]', '[data-control]']) {
  activate(replacement, part);
}
// The whole selection cell toggles its checkbox and never opens Details.
const box = node({click() { this.checked = !this.checked; page.fire('change', {target: this}); }, matches: () => true});
rows.push(box);
const choiceCell = node({querySelector: (q) => q.includes('checkbox') ? box : null});
const inChoice = (onInput) => node({closest: (q) => {
  if (q.includes('[data-usage-choice]')) return choiceCell;
  if (q.includes('tbody') && q.includes('tr')) return {querySelector: () => replacement.button};
  return onInput && q.includes('input') ? box : null;
}});
page.fire('click', {target: inChoice(false), button: 0, detail: 1});
assert.equal(box.checked, true, 'a tap beside the checkbox ticks it');
assert.equal(el('batch').hidden, false);
page.fire('click', {target: inChoice(true), button: 0, detail: 1});
assert.equal(box.checked, true, 'a click on the checkbox itself is left to the browser');
// A ticked row still opens its Details, and the ticks stay.
activate(replacement);
assert.deepEqual(opened, ['first', 'second', 'second'], 'row text opens Details while rows are ticked');
assert.equal(box.checked, true, 'opening Details keeps the ticks');
click('batch-cancel');
assert.equal(box.checked, false);
rows.pop();
opened.pop();
for (const extra of [{button: 1}, {button: 2}, {metaKey: true}, {ctrlKey: true}, {altKey: true},
                     {shiftKey: true}, {defaultPrevented: true}, {detail: 2}]) activate(replacement, '', extra);
selecting = true;
activate(replacement);
selecting = false;
assert.deepEqual(opened, ['first', 'second'], 'controls, selection and modified clicks stay independent');

// A manual quota follow-up can replace an open read-only account panel.
const beforeRow = node({dataset: {key: 'account-a'}});
const textInPanel = node({closest: (q) => q === '[data-key]' ? beforeRow : q === '.usage-details:popover-open' ? {id: reviewID} : null});
document.activeElement = textInPanel;
const newPanel = node({open: false, matches() { return this.open; }, showPopover() { this.open = true; }});
let returnFocus;
const newButton = node({popoverTargetElement: newPanel, click() { returnFocus = document.activeElement; newPanel.open = true; }});
const afterRow = node({dataset: beforeRow.dataset, querySelector: () => newButton});
rowControls = [afterRow];
readOnlyOpen = true;
region.contains = (item) => item === textInPanel;
const updatePanel = manualRead();
updatePanel('beforeSwap');
names.set(reviewID, newPanel);
updatePanel('afterSwap');
updatePanel('afterRequest');
assert.equal(newPanel.open, true);
assert.equal(document.activeElement, newPanel, 'focus stays inside the restored panel');
assert.equal(returnFocus, newButton, 'the replacement button remains the native return target');

// Browsers can synthesize a click on the common ancestor after a drag
// across two cells, even if the drag left no selected text.
page.fire('pointerdown', {button: 0, clientX: 34, clientY: 117});
activate(replacement, '', {clientX: 122, clientY: 117});
assert.equal(opened.length, 2, 'cross-cell drag is not an activation');
page.fire('pointerdown', {button: 0, clientX: 34, clientY: 117});
activate(replacement, '', {clientX: 36, clientY: 118});
assert.equal(opened.length, 3, 'a slight movement still allows a single tap');

// The select-all header cell never toggles anything by itself: a drag or a
// modified click in its padding leaves the rows alone. Body cells apply the
// same drag and modifier guards. The select-all checkbox still works.
const headerCell = node({querySelector: () => ({click() { all.checked = !all.checked; page.fire('change', {target: all}); }})});
const inHeader = node({closest: (q) => q === '[data-usage-choice]' ? headerCell : null});
const bodyBox = node({name: 'member', matches: () => true, click() { this.checked = !this.checked; page.fire('change', {target: this}); }});
const bodyCell = node({querySelector: () => bodyBox});
const inBody = node({closest: (q) => q.includes('[data-usage-choice]') ? bodyCell : null});
rows.push(bodyBox);
const ticked = () => rows.map((row) => row.checked).join();
const untouched = ticked();
page.fire('pointerdown', {button: 0, clientX: 10, clientY: 10});
page.fire('click', {target: inHeader, button: 0, detail: 1, clientX: 120, clientY: 12});
page.fire('click', {target: inHeader, button: 0, detail: 1, ctrlKey: true});
page.fire('click', {target: inHeader, button: 0, detail: 1});
assert.equal(ticked(), untouched, 'header padding never selects rows');
page.fire('pointerdown', {button: 0, clientX: 10, clientY: 40});
page.fire('click', {target: inBody, button: 0, detail: 1, clientX: 90, clientY: 41});
page.fire('click', {target: inBody, button: 0, detail: 1, metaKey: true});
page.fire('click', {target: inBody, button: 1, detail: 1});
assert.equal(bodyBox.checked, false, 'a drag or modified click in a row cell does not tick it');
all.checked = true;
page.fire('change', {target: all});
assert.ok(rows.every((row) => row.checked), 'the select-all checkbox selects every row');
click('batch-cancel');
assert.ok(rows.every((row) => !row.checked));

// Narrow layouts hide the column header with select-all. Cancel then returns
// focus to the last ticked checkbox, else the table heading, else the first
// row checkbox: never to the hidden header.
const heading = node({tagName: 'H2'});
const table = node({closest: (q) => q === 'section' ? {querySelector: (h) => h === 'h2' ? heading : null} : null});
for (const row of rows) row.closest = (q) => q === '.usage-table' ? table : null;
all.hidden = true;
bodyBox.click();
document.activeElement = el('batch-cancel');
click('batch-cancel');
assert.equal(document.activeElement, bodyBox, 'focus returns to the last ticked checkbox');
bodyBox.click();
bodyBox.hidden = true;
page.fire('keydown', {key: 'Escape', preventDefault() {}});
assert.equal(document.activeElement, heading, 'a hidden checkbox and header leave the table heading');
assert.equal(heading.tabindex, '-1', 'the heading can take focus');
heading.hidden = true;
rows[0].checked = true;
page.fire('change', {target: node({matches: () => true})});
click('batch-cancel');
assert.equal(document.activeElement, rows[0], 'or the first row checkbox');
assert.equal(el('batch-open').hidden, true, 'the current script never shows the previous opener');
