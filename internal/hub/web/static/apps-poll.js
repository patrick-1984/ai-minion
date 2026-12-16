// Polls the app install panel of a Worker page while one of its jobs runs
// (data-apps-poll, AND-19): every 3 seconds while the page is visible, by
// the job's id in the panel's URL. The Hub answers 204 when nothing changed;
// a failed poll waits longer before the next (up to 30 seconds), and any
// answer ends that back-off.
(function () {
  'use strict';
  var backoff = { fails: 0, next: 0 };
  function tick() {
    if (document.visibilityState === 'hidden' || !window.htmx) { return; }
    if (Date.now() < backoff.next) { return; }
    var panels = document.querySelectorAll('[data-apps-poll]');
    for (var i = 0; i < panels.length; i++) { window.htmx.trigger(panels[i], 'apps-poll'); }
  }
  setInterval(tick, 3000);
  document.addEventListener('visibilitychange', function () {
    if (document.visibilityState === 'visible') { backoff = { fails: 0, next: 0 }; tick(); }
  });
  function failed(ev) {
    var el = ev.target;
    if (!el || !el.matches || !el.matches('[data-apps-poll]')) { return; }
    backoff.fails++;
    backoff.next = Date.now() + Math.min(30000, 3000 * Math.pow(2, backoff.fails));
  }
  document.addEventListener('htmx:responseError', failed);
  document.addEventListener('htmx:sendError', failed);
  document.addEventListener('htmx:timeout', failed);
  document.addEventListener('htmx:afterRequest', function (ev) {
    var el = ev.target;
    if (el && el.matches && el.matches('[data-apps-poll]') && ev.detail && ev.detail.successful) {
      backoff = { fails: 0, next: 0 };
    }
  });
})();
