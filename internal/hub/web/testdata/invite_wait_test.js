// Runs the scan-to-join part of the onboarding script (/onboarding.js) against a
// minimal DOM stub: the first render of a wait panel polls at once; a poll that
// shows a new device closes the large QR code, moves the page to the panel and
// says so; an ended code marks its QR code; a hidden page does not poll; a
// failed poll backs off; a click on the QR code opens the dialog and a click in
// it closes it.
// Usage: node invite_wait_test.js <path to the script>
'use strict';
const fs = require('fs');
const src = fs.readFileSync(process.argv[2], 'utf8');
const fail = (m) => { console.error('FAIL: ' + m); process.exit(1); };

const listeners = {};
const fire = (name, ev) => (listeners[name] || []).forEach((f) => f(ev));
let ticks = [];
const timers = [];
const polls = [];
let now = 1000;

function el(attrs, opts) {
  const e = Object.assign({
    attrs: Object.assign({}, attrs), children: [], parent: null, classes: new Set(), isConnected: true,
    getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; },
    hasAttribute(k) { return k in this.attrs; },
    setAttribute(k, v) { this.attrs[k] = v; },
    matches(sel) { return matches(this, sel); },
    closest(sel) { for (let n = this; n; n = n.parent) { if (matches(n, sel)) return n; } return null; },
    querySelectorAll(sel) {
      const out = [];
      const parts = sel.split(' ');
      const last = parts.pop();
      walk(this, (n) => {
        if (n === this || !matches(n, last)) return;
        // One descendant combinator: an ancestor below this one matches the first part.
        if (parts.length && !(n.parent && n.parent !== this && n.parent.closest(parts[0]))) return;
        out.push(n);
      });
      return out;
    },
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; },
    classList: null,
  }, opts || {});
  e.classList = { add: (c) => e.classes.add(c) };
  return e;
}
function add(parent, child) { child.parent = parent; parent.children.push(child); return child; }
function walk(n, f) { f(n); n.children.forEach((c) => walk(c, f)); }
// A tiny selector matcher for the selectors the script uses.
function matches(n, sel) {
  return sel.split(',').some((one) => one.trim().split(/(?=\[)/).every((part) => {
    if (part === 'dialog.qr-dialog') return n.tag === 'dialog';
    if (part === 'strong') return n.tag === 'strong';
    if (part === '.invite-wait-head') return n.tag === 'h3';
    const m = part.match(/^\[([a-z-]+)(?:="([^"]*)")?\]$/);
    if (!m) return false;
    return m[2] === undefined ? n.hasAttribute(m[1]) : n.getAttribute(m[1]) === m[2];
  }));
}

const page = el({});
const box = add(page, el({ 'data-invite-qr': 'inv1' }));
const thumb = add(box, el({ 'data-qr-open': 'qr-dialog-inv1' }));
const dialog = add(box, el({}, { tag: 'dialog', open: false, showModal() { this.open = true; }, close() { this.open = false; } }));
const warn = add(box, el({ 'data-qr-at-once': '', hidden: '' }));
warn.hidden = true;
const say = add(box, el({ 'data-invite-announce': '' }));
say.textContent = '';
function panel(devices, extra) {
  const p = el(Object.assign({ 'data-invite-wait': 'inv1', 'data-devices': devices.join(' ') }, extra || {}), {
    scrolled: 0, scrollIntoView() { this.scrolled++; },
  });
  const h = add(p, el({}, { tag: 'h3', focused: 0, focus() { this.focused++; } }));
  for (const d of devices) {
    const li = add(p, el({ 'data-invite-device': d, 'data-pending': '' }));
    add(li, el({}, { tag: 'strong', textContent: 'device ' + d }));
  }
  p.head = h;
  return p;
}
let current = add(box, panel([], { 'data-poll': '' }));
function swap(next) {
  current.isConnected = false;
  box.children = box.children.filter((c) => c !== current);
  current = add(box, next);
  fire('htmx:load', { target: next });
}

const document = {
  visibilityState: 'visible',
  addEventListener(name, f) { (listeners[name] = listeners[name] || []).push(f); },
  querySelectorAll(sel) { return page.querySelectorAll(sel); },
  querySelector(sel) { return page.querySelector(sel); },
  getElementById(id) { return id === 'qr-dialog-inv1' ? dialog : null; },
  createRange() { return {}; },
};
const window = {
  htmx: { trigger(e, name) { if (name === 'invite-poll') polls.push(e); } },
  matchMedia() { return { matches: true }; },
  getSelection() { return { removeAllRanges() {}, addRange() {} }; },
};
const sandbox = {
  setInterval(f) { ticks.push(f); return 1; },
  setTimeout(f) { timers.push(f); return 1; },
  Date: { now: () => now },
};
new Function('document', 'window', 'setInterval', 'setTimeout', 'Date', 'navigator', 'fetch', src)(
  document, window, sandbox.setInterval, sandbox.setTimeout, sandbox.Date, {}, () => {});
const runTimers = () => { while (timers.length) timers.shift()(); };
const tick = () => ticks.forEach((f) => f());
if (ticks.length !== 1) fail('one poll timer expected');

// The first render polls at once.
fire('htmx:load', { target: page });
runTimers();
if (polls.length !== 1 || polls[0] !== current) fail('the first render did not poll at once: ' + polls.length);
// The timer polls the panel while the page is visible, not while it is hidden.
tick();
if (polls.length !== 2) fail('the timer did not poll');
document.visibilityState = 'hidden';
tick();
if (polls.length !== 2) fail('a hidden page polled');
document.visibilityState = 'visible';

// A failed poll backs off: the next ticks within 4 s do not poll.
fire('htmx:responseError', { target: current });
tick();
if (polls.length !== 2) fail('no back-off after a failed poll');
now += 5000;
tick();
if (polls.length !== 3) fail('no poll after the back-off');
// A successful answer, also 204, ends the back-off at once.
fire('htmx:responseError', { target: current });
fire('htmx:responseError', { target: current });
fire('htmx:afterRequest', { target: current, detail: { successful: true } });
tick();
if (polls.length !== 4) fail('a successful poll did not end the back-off');

// The large QR code: a click on the QR code opens it, a click in it closes it.
fire('click', { target: thumb });
if (!dialog.open) fail('the QR code did not open large');
fire('click', { target: dialog });
if (dialog.open) fail('a click in the dialog did not close it');

// A new device: the dialog closes, the page moves to the panel and says so.
fire('click', { target: thumb });
const withA = panel(['A'], { 'data-poll': '', 'data-at-once': '' });
swap(withA);
if (dialog.open) fail('the dialog stays open over a new device');
if (withA.scrolled !== 1 || withA.head.focused !== 1) fail('the page did not move to the new device');
if (!/device A used the code: compare the words/.test(say.textContent)) fail('announcement: ' + say.textContent);
if (warn.hidden) fail('the approve-at-once warning is not shown');
// The same device again: nothing moves.
const againA = panel(['A'], { 'data-poll': '' });
swap(againA);
if (againA.scrolled !== 0) fail('the page moved for a device it saw before');
// A second device while the person looks at the first: nothing moves under
// the pointer, but it is announced.
const withAB = panel(['A', 'B'], { 'data-poll': '' });
swap(withAB);
if (withAB.scrolled !== 0 || withAB.head.focused !== 0) fail('a second device moved the page');
if (!/device B used the code/.test(say.textContent)) fail('the second device was not announced: ' + say.textContent);
// A replacement (A removed, C new, same count) is noticed; with the large QR
// code open, the dialog closes and the page moves.
fire('click', { target: thumb });
const withB = panel(['B', 'C'], { 'data-poll': '' });
swap(withB);
if (dialog.open || withB.scrolled !== 1) fail('a replacement device was not noticed');

// The last device of a code ends it while the large QR code is open: the dialog
// closes, the code is marked and the page still moves to the new device.
fire('click', { target: thumb });
const last = panel(['B', 'C', 'D'], { 'data-ended': '', 'data-poll': '' });
swap(last);
if (dialog.open || last.scrolled !== 1 || !box.classes.has('invite-qr-ended')) fail('the last device with the large QR code open');
// A poll that timed out backs off like a failed one.
fire('htmx:timeout', { target: last });
const atTimeout = polls.length;
tick();
if (polls.length !== atTimeout) fail('no back-off after a timed-out poll');
// A session that ended closes the large QR code, so that its notice can be used.
dialog.open = true;
fire('htmx:responseError', { target: last, detail: { xhr: { status: 401 } } });
if (dialog.open) fail('an ended session left the large QR code open');
// An ended code: the dialog closes and the QR code is marked.
fire('click', { target: thumb });
const ended = panel(['B', 'C'], { 'data-ended': '' });
swap(ended);
if (dialog.open || !box.classes.has('invite-qr-ended') || thumb.disabled !== true) fail('an ended code is not marked');
const before = polls.length;
tick();
if (polls.length !== before) fail('an ended panel is polled');
console.log('ok');
