'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

function node(attributes = {}) {
  const listeners = new Map();
  const attrs = new Map(Object.entries(attributes));
  return {
    addEventListener(event, listener) {
      if (!listeners.has(event)) listeners.set(event, new Set());
      listeners.get(event).add(listener);
    },
    removeEventListener(event, listener) { listeners.get(event)?.delete(listener); },
    fire(event, detail) { for (const listener of listeners.get(event) || []) listener(detail); },
    focus() { document.activeElement = this; },
    closest() { return null; },
    getAttribute(name) { return attrs.get(name) ?? null; },
    setAttribute(name, value) { attrs.set(name, value); },
    removeAttribute(name) { attrs.delete(name); },
  };
}

function makeTable(id, names) {
  const headingButton = { ...node(), textContent: 'Account' };
  const header = { ...node({'data-sort': 'text'}), cellIndex: 0, querySelector: () => headingButton };
  const body = {
    rows: [],
    insertBefore(row, next) {
      this.rows.splice(this.rows.indexOf(row), 1);
      this.rows.splice(next ? this.rows.indexOf(next) : this.rows.length, 0, row);
    },
  };
  for (const name of names) {
    const row = {
      cells: [{ ...node(), textContent: name }],
      parentNode: body,
      get nextElementSibling() { return body.rows[body.rows.indexOf(this) + 1] ?? null; },
    };
    body.rows.push(row);
  }
  return {
    ...node(), id, header, headingButton, className: 'usage-table', tBodies: [body], contains: () => false,
    closest(selector) { return selector === '[id], [data-key]' ? this : null; },
    tHead: {
      querySelectorAll: () => [header],
      querySelector: () => header.getAttribute('aria-sort') === null ? null : headingButton,
    },
    order: () => body.rows.map((row) => row.cells[0].textContent),
  };
}

const subscriptionsID = 'usage-subscriptions';
const accountsID = 'usage-accounts';
const otherID = 'ordinary-table';
const reset = (id) => ({...node({'data-usage-reset-sort': id}), hidden: true});
const accountReset = reset(accountsID);
let subscriptionReset = reset(subscriptionsID);
const otherReset = reset(otherID);
let subscriptions = makeTable(subscriptionsID, ['Zulu', 'Austin', 'Boise']);
const accounts = makeTable(accountsID, ['Norway', 'Australia']);
const other = makeTable(otherID, ['Spruce', 'Oak']);

const document = {
  ...node(),
  activeElement: null,
  getElementById() { return null; },
  querySelector(selector) {
    return [subscriptionReset, accountReset, otherReset].find((button) =>
      selector === `[data-usage-reset-sort="${button.getAttribute('data-usage-reset-sort')}"]`) ?? null;
  },
  querySelectorAll(selector) { return selector === 'table[data-sortable]' ? [subscriptions, accounts, other] : []; },
};
const storage = new Map();
const storageKey = 'minion:table-sorts:/usage';
const window = {
  location: { pathname: '/usage' },
  sessionStorage: { getItem: (key) => storage.get(key), setItem: (key, value) => storage.set(key, value) },
  addEventListener() {}, setInterval() {},
};
const uiExtras = fs.readFileSync(path.join(__dirname, '../static/ui-extras.js'), 'utf8');
vm.runInNewContext(uiExtras, {document, window});

function savedTableIDs() {
  return Object.keys(JSON.parse(storage.get(storageKey))).map((key) => JSON.parse(JSON.parse(key)[0])[0]).sort();
}

assert.ok(subscriptionReset.hidden && accountReset.hidden, 'server order does not show a reset button');
for (const table of [subscriptions, accounts, other]) table.headingButton.fire('click');
assert.equal(subscriptionReset.hidden, false, 'a Subscription header sort makes saved order available');
assert.equal(accountReset.hidden, false, 'an Accounts header sort makes saved order available');
assert.equal(otherReset.hidden, true, 'the reset is limited to the two Usage tables');
assert.deepEqual(subscriptions.order(), ['Austin', 'Boise', 'Zulu']);
assert.deepEqual(accounts.order(), ['Australia', 'Norway']);
assert.deepEqual(other.order(), ['Oak', 'Spruce']);

function refreshSubscriptions(names) {
  subscriptions = makeTable(subscriptionsID, names);
  subscriptionReset = reset(subscriptionsID);
  document.fire('htmx:afterSwap', {target: {contains: (node) => node === subscriptions}});
}

refreshSubscriptions(['Zurich', 'Detroit', 'Boston']);
assert.deepEqual(subscriptions.order(), ['Boston', 'Detroit', 'Zurich'], 'selected column sort survives refresh');
assert.equal(subscriptionReset.hidden, false);
subscriptionReset.focus();
subscriptionReset.fire('click');
assert.deepEqual(subscriptions.order(), ['Zurich', 'Detroit', 'Boston'], 'reset restores the most recent server order');
assert.equal(subscriptionReset.hidden, true);
assert.equal(subscriptions.header.getAttribute('aria-sort'), null);
assert.equal(document.activeElement, subscriptions.headingButton);
assert.deepEqual(accounts.order(), ['Australia', 'Norway'], 'reset does not change the Accounts sort');
assert.deepEqual(other.order(), ['Oak', 'Spruce'], 'reset does not change ordinary table sorting');
assert.deepEqual(savedTableIDs(), [accountsID, otherID].sort(), 'only the Subscription preference was removed');

refreshSubscriptions(['Denver', 'Calgary', 'Boulder']);
assert.deepEqual(subscriptions.order(), ['Denver', 'Calgary', 'Boulder'], 'saved order persists through the next refresh');
assert.equal(subscriptionReset.hidden, true);
accounts.headingButton.fire('click');
assert.equal(accounts.header.getAttribute('aria-sort'), 'descending', 'ordinary header direction still toggles');
accountReset.fire('click');
assert.deepEqual(accounts.order(), ['Norway', 'Australia']);
assert.equal(accountReset.hidden, true);

function loadView(table, resetButton) {
  const view = {
    ...document, ...node(), activeElement: null,
    querySelector(selector) {
      return selector === `[data-usage-reset-sort="${table.id}"]` ? resetButton : null;
    },
    querySelectorAll(selector) { return selector === 'table[data-sortable]' ? [table] : []; },
  };
  vm.runInNewContext(uiExtras, {document: view, window});
  return view;
}

function loadSaveResponse(view, {editor = true, status = 200, redirect = '/usage?view=accounts&worker=synthetic'} = {}) {
  const form = {
    matches: (selector) => editor && selector === '.usage-display form[hx-post="/usage/account"]',
  };
  view.fire('htmx:beforeOnLoad', {detail: {
    elt: {closest: (selector) => selector === 'form' ? form : null},
    xhr: {status, getResponseHeader: (name) => name === 'HX-Redirect' ? redirect : null},
  }});
}

for (const from of [subscriptionsID, accountsID]) {
  const subscriptionRows = makeTable(subscriptionsID, ['New Zulu', 'Austin']);
  const accountRows = makeTable(accountsID, ['New Norway', 'Australia']);
  for (const table of [subscriptionRows, accountRows]) {
    loadView(table, reset(table.id));
    table.headingButton.fire('click');
  }
  const editedTable = from === subscriptionsID ? subscriptionRows : accountRows;
  const editedView = loadView(editedTable, reset(from));
  for (const response of [{redirect: null}, {status: 422}, {editor: false}, {redirect: '/login?next=%2Fusage'}]) {
    loadSaveResponse(editedView, response);
    assert.deepEqual(savedTableIDs(), [subscriptionsID, accountsID, otherID].sort(), 'a failed or unrelated save preserves all sorts');
  }
  loadSaveResponse(editedView, from === subscriptionsID ? {redirect: '/usage'} : {});
  assert.deepEqual(savedTableIDs(), [otherID], `a successful edit from ${from} clears both temporary Usage account sorts`);

  for (const table of [
    makeTable(subscriptionsID, ['New Zulu', 'Austin']),
    makeTable(accountsID, ['New Norway', 'Australia']),
  ]) {
    const savedOrder = table.order();
    const resetButton = reset(table.id);
    loadView(table, resetButton);
    assert.deepEqual(table.order(), savedOrder, 'the reloaded view follows the saved server order');
    assert.equal(resetButton.hidden, true);
    table.headingButton.fire('click');
    assert.deepEqual(table.order(), savedOrder.toReversed(), 'an explicit column sort still works after saving');
  }
}
