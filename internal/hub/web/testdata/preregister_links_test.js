// Runs static/ui-extras.js against a minimal DOM stub: typing a name for the
// machine on the page /register puts it into every sign-in link, so that a
// link opened in a new tab carries it too; clearing the name removes it.
// Usage: node preregister_links_test.js <path to ui-extras.js>
'use strict';
const fs = require('fs');
const src = fs.readFileSync(process.argv[2], 'utf8');

function link(href) {
  return { attrs: { href }, getAttribute(k) { return this.attrs[k]; }, setAttribute(k, v) { this.attrs[k] = v; } };
}
const links = [link('/auth/oidc/default/login?purpose=preregister'), link('/auth/oidc/corp/login?purpose=preregister')];
const field = { value: '', matches(sel) { return sel === '[data-preregister-name]'; } };
const listeners = {};
const document = {
  querySelector() { return null; },
  querySelectorAll(sel) { return sel === 'a[data-preregister-start]' ? links : []; },
  addEventListener(name, f) { (listeners[name] = listeners[name] || []).push(f); },
  getElementById() { return null; },
};
const window = { location: { href: 'https://hub.example/register' }, setInterval() {}, addEventListener() {} };
new Function('document', 'window', src)(document, window);

const fail = (m) => { console.error('FAIL: ' + m); process.exit(1); };
const fire = (name) => (listeners[name] || []).forEach((f) => f({ target: field }));
field.value = '  build box ';
fire('input');
for (const l of links) {
  const u = new URL(l.getAttribute('href'), 'https://hub.example/');
  if (u.searchParams.get('name') !== 'build box' || u.searchParams.get('purpose') !== 'preregister') fail('link ' + l.attrs.href);
}
field.value = '';
fire('change');
for (const l of links) {
  if (new URL(l.getAttribute('href'), 'https://hub.example/').searchParams.has('name')) fail('name kept: ' + l.attrs.href);
}
