// Runs static/apps-poll.js against a minimal DOM stub: a visible page polls
// the panels with data-apps-poll every tick, a hidden page does not, a
// failed poll backs off and a successful answer ends the back-off.
// Usage: node apps_poll_test.js <path to apps-poll.js>
'use strict';
const fs = require('fs');
const src = fs.readFileSync(process.argv[2], 'utf8');
const fail = (m) => { console.error('FAIL: ' + m); process.exit(1); };

const listeners = {};
let tick = null;
let now = 1000;
const polls = [];
const panel = { matches: (sel) => sel === '[data-apps-poll]' };
const other = { matches: () => false };
global.document = {
  visibilityState: 'visible',
  querySelectorAll: (sel) => (sel === '[data-apps-poll]' ? [panel] : []),
  addEventListener: (name, f) => { (listeners[name] = listeners[name] || []).push(f); },
};
global.window = { htmx: { trigger: (el, name) => { if (el === panel && name === 'apps-poll') polls.push(now); } } };
global.setInterval = (f, ms) => { if (ms !== 3000) fail('interval ' + ms); tick = f; };
Date.now = () => now;
const fire = (name, ev) => (listeners[name] || []).forEach((f) => f(ev));
eval(src);

tick();
if (polls.length !== 1) fail('a visible page did not poll');
document.visibilityState = 'hidden';
tick();
if (polls.length !== 1) fail('a hidden page polled');
document.visibilityState = 'visible';
fire('htmx:responseError', { target: panel });
tick();
if (polls.length !== 1) fail('a failed poll did not back off');
now += 6001;
tick();
if (polls.length !== 2) fail('the back-off did not end');
fire('htmx:timeout', { target: panel });
fire('htmx:sendError', { target: other });
fire('htmx:afterRequest', { target: panel, detail: { successful: true } });
tick();
if (polls.length !== 3) fail('a successful answer did not end the back-off');
console.log('ok');
