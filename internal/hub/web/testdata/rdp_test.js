'use strict';

const assert = require('node:assert/strict');
const crypto = require('node:crypto').webcrypto;
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const {Viewer, nativePoint, cropArea, displayWidth, imageRect, paintFrame, keyChord} = require('../static/rdp-screen.js');
const {ClipboardDraft, allowedClipboard, requestID, writeMessage} = require('../static/rdp.js');

function deferred() {
  let resolve;
  const promise = new Promise((next) => { resolve = next; });
  return {resolve, promise};
}

function coordinateAndKeyTests() {
  const box = {left: 80, top: 10, width: 400, height: 200};
  const crop = {x: 501, y: 272, width: 800, height: 400};
  assert.deepEqual(nativePoint(box, crop, 180, 60), {x: 701, y: 372});
  assert.deepEqual(nativePoint(box, crop, 500, -5), {x: 1300, y: 272});
  assert.deepEqual(cropArea({x: 55, y: 39}, {x: 40, y: 21}), {x: 40, y: 21, width: 16, height: 19});
  assert.equal(displayWidth(200, 150, 1000, 600), 800);
  assert.equal(displayWidth(1440, 900, 390, 600), 390);
  assert.equal(keyChord({code: 'Escape'}), null);
  assert.equal(keyChord({code: 'Tab'}), null);
  assert.equal(keyChord({code: 'ControlRight'}), null);
  assert.equal(keyChord({code: 'KeyL', ctrlKey: true}), null);
  assert.equal(keyChord({code: 'KeyR', metaKey: true}), null);
  assert.equal(keyChord({code: 'KeyA', isComposing: true}), null);
  assert.equal(keyChord({code: 'KeyA', repeat: true}), null);
  assert.deepEqual(keyChord({code: 'KeyV', ctrlKey: true, shiftKey: false, altKey: false, metaKey: false}),
    {kind: 'key', key: 'KeyV', ctrl: true, shift: false, alt: false, meta: false});
}

async function frameTests() {
  const area = {x: 100, y: 200, width: 800, height: 400};
  const windowFrame = {
    desktop_id: 'sample-desktop', layout: 2, revision: 1, baseline: 'first', screen_width: 1440, screen_height: 900,
    view_x: 100, view_y: 200, view_width: 800, view_height: 400, x: 100, y: 200, width: 800, height: 400,
    keyframe: true, format: 'png', image: 'AA==', pixel_width: 400, pixel_height: 200,
  };
  const painted = [];
  const canvas = {width: 1, height: 1, getContext: () => ({drawImage: (_image, ...args) => painted.push(args)})};
  const decode = deferred();
  const image = {naturalWidth: 400, naturalHeight: 200, decode: () => decode.promise};
  let current = true;
  const paint = paintFrame(windowFrame, area, canvas, image, () => current);
  assert.equal(canvas.width, 1);
  assert.equal(painted.length, 0);
  current = false;
  decode.resolve();
  assert.equal(await paint, false);
  assert.equal(painted.length, 0, 'late decode did not paint a replaced view');
  assert.equal(canvas.width, 1, 'late decode did not resize the canvas');

  const elements = new Map();
  const viewer = Object.assign(Object.create(Viewer.prototype), {
    el: (name) => { if (!elements.has(name)) elements.set(name, {}); return elements.get(name); },
    screen: canvas, crop: {...area, layout: 2}, ready: false,
    fit() {}, liveStatus() {}, controls() {},
  });
  const referenceDecode = deferred();
  global.Image = function () { return {...image, decode: () => referenceDecode.promise}; };
  const accepting = viewer.accept(windowFrame, windowFrame.desktop_id, () => true);
  assert.equal(viewer.frame, undefined, 'baseline awaits decode and draw');
  referenceDecode.resolve();
  await accepting;
  assert.equal(viewer.frame.baseline, 'first');
  assert.equal(viewer.frame.image, undefined);
  assert.deepEqual([canvas.width, canvas.height], [800, 400]);
  assert.deepEqual(painted, [[0, 0, 800, 400]]);

  const damage = {...windowFrame, keyframe: false, revision: 2, baseline: 'next', x: 120, y: 243, width: 45, height: 36,
    pixel_width: 45, pixel_height: 36};
  assert.deepEqual(imageRect(damage, area), {x: 20, y: 43, width: 45, height: 36});
  assert.equal(imageRect({...damage, x: 99}, area), null, 'reject pixels outside the requested crop');
  await assert.rejects(viewer.accept({...damage, x: 99}, damage.desktop_id, () => true));
  assert.equal(viewer.frame.baseline, 'first', 'a rejected patch does not advance the baseline');
  global.Image = function () { return {naturalWidth: 45, naturalHeight: 36, decode: async () => {}}; };
  await viewer.accept(damage, damage.desktop_id, () => true);
  assert.deepEqual(painted.at(-1), [20, 43, 45, 36]);
  await viewer.accept({...damage, unchanged: true, revision: 3, baseline: 'quiet', image: undefined}, damage.desktop_id, () => true);
  assert.equal(viewer.frame.baseline, 'quiet');
  assert.equal(painted.length, 2, 'unchanged result keeps the displayed pixels');
  await assert.rejects(viewer.accept({...damage, layout: 3}, damage.desktop_id, () => true));
  assert.equal(viewer.frame.layout, 2, 'a stale crop is never used for a new layout');
}

async function writeTests() {
  const target = {desktop_id: 'sample-desktop', layout: 2};
  const waiting = deferred();
  const sent = [];
  const notices = [];
  const viewer = Object.assign(Object.create(Viewer.prototype), {
    desktop: target, queue: [],
    async call(op, args, options) { sent.push({op, args, options}); return waiting.promise; },
    report(text) { notices.push(text); },
    disarm() {}, restart() {}, writeMessage,
  });
  viewer.enqueue({kind: 'key', key: 'KeyA'}, target);
  viewer.enqueue({kind: 'key', key: 'KeyB'}, target);
  waiting.resolve({outcome: 'unknown'});
  await new Promise(setImmediate);
  assert.equal(sent.length, 1, 'uncertain delivery is never resent and later queued inputs stop');
  assert.deepEqual(sent[0], {op: 'rdp_input', options: {write: true}, args: {...target, kind: 'key', key: 'KeyA'}});
  assert.match(notices[0], /Delivery is unknown/);

  const released = [];
  viewer.call = async (op, args, options) => { released.push({op, args, options}); return {outcome: 'delivered'}; };
  viewer.screen = {
    hasPointerCapture: (id) => id === 10,
    releasePointerCapture(id) { assert.equal(id, 10); },
  };
  viewer.pointer = {id: 10, button: 'left', last: {x: 30, y: 40}, target, pressed: true, dragging: true};
  viewer.desktop = {desktop_id: 'changed-desktop', layout: 9};
  viewer.releasePointer(11);
  assert.equal(released.length, 0, 'another pointer cannot end this drag');
  viewer.releasePointer();
  await new Promise(setImmediate);
  assert.equal(viewer.pointer, null);
  assert.deepEqual(released, [{op: 'rdp_input', options: {write: true, background: true, keepalive: true},
    args: {...target, kind: 'up', button: 'left', x: 30, y: 40}}], 'cleanup releases only the original desktop and layout');
}

async function observeTests() {
  const requests = [];
  const crop = {x: 24, y: 87, width: 140, height: 212, layout: 6};
  const desktop = {desktop_id: 'sample-desktop'};
  const viewer = Object.assign(Object.create(Viewer.prototype), {
    desktop, crop, generation: 1, el: () => ({clientWidth: 390}),
    async call(op, args) {
      requests.push({op, args});
      if (requests.length === 1) return {revision: 41, layout: 6, baseline: 'acknowledged'};
      if (requests.length === 2) return {revision: 41, layout: 6, baseline: 'acknowledged', unchanged: true};
      return {reset: true};
    },
    async accept(frame) { this.frame = frame; },
    restart(clear) { this.generation += 1; assert.equal(clear, true); },
    report(message) { assert.match(message, /desktop size changed/); },
  });
  await viewer.observe(1, new AbortController().signal);
  assert.equal(viewer.crop, null, 'a stale layout returns to the full desktop');
  const args = {desktop_id: desktop.desktop_id, layout: 6, x: 24, y: 87, width: 140, height: 212, max_width: 448, wait_ms: 1200};
  assert.deepEqual(requests, [
    {op: 'rdp_observe', args: {...args, since: 0}},
    {op: 'rdp_observe', args: {...args, since: 41, baseline: 'acknowledged'}},
    {op: 'rdp_observe', args: {...args, since: 41, baseline: 'acknowledged', wait_ms: 5000}},
  ]);
}

function clipboardTests() {
  let value;
  const input = {get value() { return value; }, set value(text) { value = text.replace(/\r\n?/g, '\n'); }};
  const draft = new ClipboardDraft(input);
  const text = 'Å中文\r\nsecond\rthird\t';
  draft.load(text);
  assert.equal(input.value, 'Å中文\nsecond\nthird\t');
  assert.equal(draft.text(), text, 'reading and offering an unedited value preserves exact line endings');
  input.value += 'edited';
  draft.changed();
  assert.equal(draft.source, null);
  assert.equal(draft.text(), 'Å中文\nsecond\nthird\tedited');
  draft.clear();
  assert.equal(input.value, '');
  assert.equal(draft.loadedValue, '');
  assert.equal(draft.present, false);
  assert.equal(allowedClipboard('é'.repeat(65536)), true);
  assert.equal(allowedClipboard('é'.repeat(65537)), false);
  assert.equal(allowedClipboard('🪁'.repeat(32768)), true);
  assert.equal(allowedClipboard('🪁'.repeat(32769)), false);
  if (!global.crypto) global.crypto = crypto;
  const ids = new Set(Array.from({length: 8}, requestID));
  assert.equal(ids.size, 8);
  for (const id of ids) assert.match(id, /^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
}

class Element {
  constructor() {
    this.dataset = {};
    this.handlers = new Map();
    this.textContent = '';
    this.value = '';
    this.open = false;
  }
  addEventListener(event, handler) { this.handlers.set(event, handler); }
  fire(event) { return this.handlers.get(event)?.({preventDefault() {}}); }
  querySelector() { return this.span ||= new Element(); }
  querySelectorAll() { return []; }
  replaceChildren(...children) {
    this.children = children;
    this.textContent = children.map((item) => item.textContent).join('');
  }
  append(...children) { this.children = (this.children || []).concat(children); }
  prepend(child) { this.children = [child, ...(this.children || [])]; }
  insertBefore(child) { this.prepend(child); }
  setAttribute(name, val) { this[name] = val; }
  toggleAttribute() {}
  showModal() { this.open = true; }
  close() { this.open = false; this.fire('close'); }
  focus() {}
}

async function connectionTest(state, approve) {
  const elements = new Map();
  const el = (id) => { if (!elements.has(id)) elements.set(id, new Element()); return elements.get(id); };
  el('rdp-address').value = 'desktop.example';
  el('rdp-username').value = 'test-user';
  el('rdp-password').value = 'test-password';
  el('rdp-resolution').value = '1440x900';
  const peer = {
    address: 'desktop.example:3389', fingerprint: 'a1'.repeat(32), previous: 'b2'.repeat(32),
    problem: 'self_signed', challenge: 'test-challenge',
  };
  const desk = {desktop_id: 'test-desktop', address: peer.address, owner: true, authenticated: true};
  const requests = [];
  let desktops = [];
  const script = fs.readFileSync(path.join(__dirname, '../static/rdp.js'), 'utf8');
  vm.runInNewContext(script, {
    document: {
      getElementById: el, querySelector: () => ({content: 'test-session-csrf'}), addEventListener() {},
      createElement: () => new Element(),
    },
    window: {
      MinionRDPScreen: class {
        constructor(_el, call) { this.call = call; }
        update(desktop) {
          if (desktop && !this.polled) {
            this.polled = true;
            this.call('rdp_observe', {desktop_id: desktop.desktop_id});
          }
        }
        status() {}
        empty() {}
        disarm() {}
        cancelSelection() {}
        fit() {}
      },
      addEventListener() {},
    },
    AbortController, setTimeout: () => 1, clearTimeout() {},
    async fetch(url, request) {
      assert.equal(request.method, 'POST');
      assert.equal(request.credentials, 'same-origin');
      assert.equal(request.cache, 'no-store');
      assert.equal(request.headers['X-Minion-CSRF'], 'test-session-csrf');
      assert.ok(!url.includes('?'));
      const read = /\/(rdp_list|rdp_observe|workers_list)$/.test(url);
      assert.equal(request.headers['X-Minion-Background'], read ? '1' : undefined);
      const args = JSON.parse(request.body);
      requests.push({url, args});
      const answer = args.action === 'inspect' ? {state, peer} : args.action === 'connect' ? connect() : {desktops, can_connect: true};
      return {ok: true, json: async () => answer};
    },
  });
  function connect() { desktops = [desk]; return {state: 'connected', desktop: desk}; }
  await new Promise(setImmediate);
  await el('rdp-connect-form').fire('submit');
  const manage = () => requests.filter(({url}) => url === '/api/v1/ops/rdp_manage').map(({args}) => args);
  assert.deepEqual(manage()[0], {action: 'inspect', address: 'desktop.example'}, 'inspection is credential-free');
  if (state !== 'ready') {
    assert.equal(manage().length, 1, 'credentials wait for the person to approve');
    assert.equal(el('rdp-trust-dialog').open, true);
    assert.equal(el('rdp-trust-fingerprint').textContent, peer.fingerprint.toUpperCase());
    assert.deepEqual(el('rdp-trust-fingerprint').children.map(({textContent}) => textContent), Array(8).fill('A1A1A1A1'));
    if (state === 'certificate_changed') assert.equal(el('rdp-trust-previous').textContent, peer.previous.toUpperCase());
    if (approve) el('rdp-trust-approve').fire('click');
    else el('rdp-trust-dialog').close();
  }
  await new Promise(setImmediate);
  assert.equal(el('rdp-password').value, '');
  assert.equal(el('rdp-username').value, '');
  if (state === 'ready' || approve) {
    assert.equal(manage().length, 2);
    assert.deepEqual(manage()[1], {
      action: 'connect', address: peer.address, challenge: peer.challenge, fingerprint: peer.fingerprint,
      username: 'test-user', password: 'test-password', domain: '', width: 1440, height: 900, confirm: Boolean(approve),
    });
    el('rdp-expand').fire('click');
    assert.equal(el('rdp-expanded').open, true);
    assert.equal(el('rdp-expand').textContent, 'Exit expanded view');
    assert.equal(el('rdp-secondary').hidden, true);
    el('rdp-more').fire('click');
    assert.equal(el('rdp-secondary').hidden, false);
    el('rdp-expanded').fire('cancel');
    assert.equal(el('rdp-expanded').open, false);
    assert.equal(el('rdp-expand').textContent, 'Expand');
    await el('rdp-share-open').fire('click');
    assert.ok(requests.some(({url}) => url.endsWith('/workers_list')), 'share requests the approved Worker options');
    assert.ok(requests.some(({url}) => url.endsWith('/rdp_observe')), 'active viewer requests an observation');
  } else {
    assert.equal(manage().length, 1);
  }
}

// Save as Worker: one action from the form. The save carries the address and
// login name, never the password; the sign-in that follows reviews the saved
// desktop without credentials and sends the password only with its connect.
async function saveWorkerTest(state) {
  const elements = new Map();
  const el = (id) => { if (!elements.has(id)) elements.set(id, new Element()); return elements.get(id); };
  el('rdp-address').value = 'desktop.example';
  el('rdp-username').value = 'test-user';
  el('rdp-password').value = 'test-password';
  el('rdp-resolution').value = '1440x900';
  const peer = {address: 'desktop.example:3389', fingerprint: 'a1'.repeat(32), challenge: 'test-challenge'};
  const savedDesk = {worker_id: 'w-desk', worker_name: 'root-rdp-desktop-example', address: peer.address, username: 'test-user', state: 'sign_in_needed'};
  const desk = {desktop_id: 'test-desktop', address: peer.address, owner: true, authenticated: true, worker_id: 'w-desk', worker_name: savedDesk.worker_name};
  const requests = [];
  let connected = false;
  const script = fs.readFileSync(path.join(__dirname, '../static/rdp.js'), 'utf8');
  vm.runInNewContext(script, {
    document: {
      getElementById: el, querySelector: () => ({content: 'test-session-csrf'}), addEventListener() {},
      createElement: () => new Element(),
    },
    window: {
      MinionRDPScreen: class { update() {} status() {} empty() {} disarm() {} cancelSelection() {} fit() {} },
      addEventListener() {},
    },
    crypto, AbortController, setTimeout: () => 1, clearTimeout() {},
    async fetch(url, request) {
      const args = JSON.parse(request.body);
      requests.push({url, args});
      let answer = {desktops: connected ? [desk] : [], can_connect: true, saved: [savedDesk]};
      if (args.action === 'save') answer = {state: 'saved', saved: savedDesk};
      if (args.action === 'inspect') answer = {state, peer};
      if (args.action === 'connect') {
        connected = true;
        answer = {state: 'connected', desktop: desk};
      }
      return {ok: true, json: async () => answer};
    },
  });
  await new Promise(setImmediate);
  await el('rdp-save-worker').fire('click');
  await new Promise(setImmediate);
  const manage = () => requests.filter(({url}) => url === '/api/v1/ops/rdp_manage').map(({args}) => args);
  const save = manage()[0];
  assert.equal(save.action, 'save');
  assert.match(save.save_key, /^[0-9a-f]{8}-[0-9a-f]{4}-7/);
  delete save.save_key;
  assert.deepEqual(save, {action: 'save', address: 'desktop.example', username: 'test-user', domain: '', width: 1440, height: 900}, 'a save never carries the password');
  assert.deepEqual(manage()[1], {action: 'inspect', desktop_worker_id: 'w-desk'}, 'the review of a saved desktop is credential-free');
  if (state !== 'ready') {
    assert.equal(manage().length, 2, 'the password waits for the certificate approval');
    el('rdp-trust-approve').fire('click');
    await new Promise(setImmediate);
  }
  assert.deepEqual(manage()[2], {action: 'connect', desktop_worker_id: 'w-desk', address: peer.address, challenge: peer.challenge,
    fingerprint: peer.fingerprint, confirm: state !== 'ready', password: 'test-password'});
  assert.equal(manage().length, 3);
  assert.equal(el('rdp-password').value, '');
  assert.equal(el('rdp-username').value, '');
  assert.equal(el('rdp-share-open').hidden, true, 'a saved desktop has no live share');
  assert.equal(el('rdp-access-open').hidden, false, 'a saved desktop offers its access form');
}

function rdpPage(answer) {
  const elements = new Map();
  const el = (id) => { if (!elements.has(id)) elements.set(id, new Element()); return elements.get(id); };
  el('rdp-resolution').value = '1440x900';
  const requests = [];
  const windowHandlers = {};
  const script = fs.readFileSync(path.join(__dirname, '../static/rdp.js'), 'utf8');
  vm.runInNewContext(script, {
    document: {
      getElementById: el, querySelector: () => ({content: 'test-session-csrf'}), addEventListener() {},
      createElement: () => new Element(),
    },
    window: {
      MinionRDPScreen: class { update() {} status() {} empty() {} disarm() {} cancelSelection() {} fit() {} clear() {} stop() {} restart() {} },
      addEventListener(type, handler) { windowHandlers[type] = handler; },
    },
    crypto, AbortController, setTimeout: () => 1, clearTimeout() {},
    async fetch(url, request) {
      const args = JSON.parse(request.body);
      requests.push({url, args});
      const value = answer(url, args);
      if (value === null) return {ok: false, status: 401, headers: {get: () => null}, json: async () => ({error: {code: 'unauthenticated'}})};
      return {ok: true, json: async () => value};
    },
  });
  const manage = () => requests.filter(({url}) => url === '/api/v1/ops/rdp_manage').map(({args}) => args);
  return {el, requests, manage, windowHandlers};
}

// A saved desktop's pending password dies with its review: after pagehide
// (history restore) an ordinary connection to the same server cannot reuse
// it (review finding 8).
async function abandonedSavedPasswordTest() {
  const peer = {address: 'desktop.example:3389', fingerprint: 'a1'.repeat(32), challenge: 'test-challenge'};
  const savedDesk = {worker_id: 'w-desk', worker_name: 'root-rdp-desktop-example', address: peer.address, username: 'test-user', state: 'sign_in_needed'};
  const page = rdpPage((url, args) => {
    if (args.action === 'save') return {state: 'saved', saved: savedDesk};
    if (args.action === 'inspect') return {state: 'trust_required', peer};
    if (args.action === 'connect') return {state: 'connected', desktop: {desktop_id: 'd1', address: peer.address, owner: true}};
    return {desktops: [], can_connect: true, saved: [savedDesk]};
  });
  const {el, manage, windowHandlers} = page;
  await new Promise(setImmediate);
  el('rdp-address').value = 'desktop.example';
  el('rdp-username').value = 'test-user';
  el('rdp-password').value = 'saved-password';
  await el('rdp-save-worker').fire('click');
  await new Promise(setImmediate);
  assert.equal(el('rdp-trust-dialog').open, true, 'the saved sign-in waits for the review');
  windowHandlers.pagehide();
  windowHandlers.pageshow?.({persisted: true});
  el('rdp-trust-dialog').open = false;
  el('rdp-address').value = 'desktop.example';
  el('rdp-username').value = 'other-user';
  el('rdp-password').value = 'other-password';
  await el('rdp-connect-form').fire('submit');
  await new Promise(setImmediate);
  el('rdp-trust-approve').fire('click');
  await new Promise(setImmediate);
  const connects = manage().filter((args) => args.action === 'connect');
  assert.equal(connects.length, 1);
  assert.equal(connects[0].desktop_worker_id, undefined, 'an ordinary connection adopted the abandoned saved sign-in');
  assert.equal(connects[0].password, 'other-password');
}

// The Access form starts every new grant at View with clipboard off and
// shows existing permissions only for the exact pair (review finding 9).
async function accessFormDefaultsTest() {
  const workers = [{id: 'w-a', name: 'a', online: true, features: ['rdp.forward.v1']}, {id: 'w-b', name: 'b', online: true, features: ['rdp.forward.v1']}];
  const first = {worker_id: 'desk-1', worker_name: 'one', address: 'one.example:3389', username: 'u', state: 'sign_in_needed',
    grants: [{worker_id: 'w-a', access: 'control', clipboard_read: true, clipboard_write: true, current: true}]};
  const second = {worker_id: 'desk-2', worker_name: 'two', address: 'two.example:3389', username: 'u', state: 'sign_in_needed', grants: []};
  const sources = [{worker_id: 'w-a', epoch: 1}, {worker_id: 'w-b', epoch: 4}];
  const page = rdpPage((url) => url.endsWith('/workers_list') ? {workers} : {desktops: [], can_connect: true, saved: [first, second], sources});
  const {el} = page;
  await new Promise(setImmediate);
  const access = (row) => el('rdp-saved-list').children[row].children[1].children[1];
  await access(0).fire('click');
  await new Promise(setImmediate);
  el('rdp-access-worker').value = 'w-a';
  el('rdp-access-worker').fire('change');
  assert.equal(el('rdp-access-level').value, 'control-read-write', 'the exact pair shows its grant');
  el('rdp-access-worker').value = 'w-b';
  el('rdp-access-worker').fire('change');
  assert.equal(el('rdp-access-level').value, 'view', 'another Worker inherited clipboard permissions');
  el('rdp-access-level').value = 'control-read-write';
  el('rdp-access-dialog').close();
  await access(1).fire('click');
  await new Promise(setImmediate);
  assert.equal(el('rdp-access-worker').value, '');
  assert.equal(el('rdp-access-level').value, 'view', 'another desktop inherited clipboard permissions');
}

// Round 2, findings 4 and 7: a grant names the enrollment the owner chose; a
// Worker whose enrollment changed must be chosen again; a grant that ended
// (also revoked from another browser) does not leave its clipboard
// permissions selected.
async function accessEnrollmentAndRevocationTest() {
  const workers = [{id: 'w-a', name: 'a', online: true, features: ['rdp.forward.v1']}, {id: 'w-b', name: 'b', online: true, features: ['rdp.forward.v1']}];
  let epochB = 4;
  let grants = [{worker_id: 'w-a', access: 'control', clipboard_read: true, clipboard_write: true, current: true}];
  const desk = () => ({worker_id: 'desk-1', worker_name: 'one', address: 'one.example:3389', username: 'u', state: 'sign_in_needed', grants});
  const page = rdpPage((url, args) => {
    if (url.endsWith('/workers_list')) return {workers};
    if (args.action === 'grant') return {state: 'granted', saved: desk()};
    return {desktops: [], can_connect: true, saved: [desk()], sources: [{worker_id: 'w-a', epoch: 1}, {worker_id: 'w-b', epoch: epochB}]};
  });
  const {el, manage} = page;
  await new Promise(setImmediate);
  await el('rdp-saved-list').children[0].children[1].children[1].fire('click');
  await new Promise(setImmediate);
  el('rdp-access-worker').value = 'w-b';
  el('rdp-access-worker').fire('change');
  epochB = 5; // reassigned while the form is open
  await el('rdp-retry').fire('click');
  await new Promise(setImmediate);
  assert.equal(el('rdp-access-worker').value, '', 'a reassigned Worker stayed selected');
  el('rdp-access-worker').value = 'w-b';
  el('rdp-access-worker').fire('change');
  await el('rdp-access-form').fire('submit');
  await new Promise(setImmediate);
  const grant = manage().find((args) => args.action === 'grant');
  assert.equal(grant.worker_epoch, 5, 'the grant did not name the chosen enrollment');
  // The selected grant is revoked from another browser.
  el('rdp-access-worker').value = 'w-a';
  el('rdp-access-worker').fire('change');
  assert.equal(el('rdp-access-level').value, 'control-read-write');
  grants = [];
  await el('rdp-retry').fire('click');
  await new Promise(setImmediate);
  assert.equal(el('rdp-access-level').value, 'view', 'a revoked grant left its clipboard permissions selected');
}

// Round 2, follow-up: sign-out leaves no saved sign-in draft or inventory.
async function signOutClearsSavedTest() {
  const item = {worker_id: 'desk-1', worker_name: 'one', address: 'one.example:3389', username: 'u', state: 'sign_in_needed'};
  let signedIn = true;
  const page = rdpPage(() => signedIn ? {desktops: [], can_connect: true, saved: [item]} : null);
  const {el} = page;
  await new Promise(setImmediate);
  await el('rdp-saved-list').children[0].children[1].children[0].fire('click');
  assert.equal(el('rdp-signin-dialog').open, true);
  el('rdp-signin-password').value = 'typed-secret';
  signedIn = false;
  await el('rdp-retry').fire('click');
  await new Promise(setImmediate);
  assert.equal(el('rdp-signin-dialog').open, false, 'the saved sign-in dialog stayed open');
  assert.equal(el('rdp-signin-password').value, '', 'the saved sign-in password stayed');
  assert.equal(el('rdp-saved-list').children.length, 0, 'the saved inventory stayed rendered');
}

(async () => {
  coordinateAndKeyTests();
  await accessEnrollmentAndRevocationTest();
  await signOutClearsSavedTest();
  await abandonedSavedPasswordTest();
  await accessFormDefaultsTest();
  await saveWorkerTest('ready');
  await saveWorkerTest('trust_required');
  await frameTests();
  await observeTests();
  await writeTests();
  clipboardTests();
  await connectionTest('ready', false);
  await connectionTest('trust_required', false);
  await connectionTest('trust_required', true);
  await connectionTest('certificate_changed', true);
})().catch((error) => { console.error(error); process.exitCode = 1; });
