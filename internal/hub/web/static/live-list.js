// live-list.js keeps a live list usable while the Hub updates it. A list page
// (control center, workers, sessions) receives the whole result fragment on
// every change. This script makes that update invisible to the person using the
// page:
//  - the focused row control is focused again after the swap, without scrolling.
//    It is matched by the row's data-key and the control's own identity
//    (data-control, else its id), never by its position: a row can gain or lose a
//    control (the session-count link of a worker row) and the neighbour that moves
//    into the old position is a different action. When the control is gone the
//    focus goes to the row itself (a non-mutating target, tabindex -1), and when the
//    row is gone to the page heading; no other control is ever substituted;
//  - the scroll position of the page and of every scrollable table container is
//    restored; a disclosure (details[data-keep-open], the sessions of a worker row)
//    that was open is open again;
//  - a choice the person made in a select[data-keep-value] (the owner of a
//    registration request) is chosen again, matched by the select's id, while
//    the new list still offers it; an untouched select keeps the new default.
//    When the new list no longer offers the choice, nothing is chosen and the
//    form's approve button stays disabled until the person chooses again
//    (data-fresh-choice), across further updates too;
//  - the filter form lives outside the swapped region and is never touched;
//  - a polite status line announces only the short summary ("3 of 7 workers"),
//    and only when it changed; the list itself is not a live region.
(function () {
  'use strict';

  var saved = null;
  var lastSummary = {};

  function isList(el) {
    return !!el && typeof el.hasAttribute === 'function' && el.hasAttribute('data-live-list');
  }

  var CONTROLS = 'a, button, input, select, textarea, summary';

  // identity is what stays the same for one control across updates.
  function identity(c) {
    if (!c || typeof c.getAttribute !== 'function') { return null; }
    return c.getAttribute('data-control') || null;
  }

  function focusKey(list, active) {
    if (!active || !list.contains || !list.contains(active)) { return null; }
    var row = active.closest ? active.closest('[data-key]') : null;
    return { key: row ? row.getAttribute('data-key') : null, control: identity(active), id: active.id || null };
  }

  function focusIt(el) {
    if (el && typeof el.focus === 'function') { el.focus({ preventScroll: true }); return true; }
    return false;
  }

  // makeFocusable lets a non-interactive element take the script's focus.
  function makeFocusable(el) {
    if (el && typeof el.setAttribute === 'function') { el.setAttribute('tabindex', '-1'); }
    return el;
  }

  function heading() {
    return document.querySelector('#content h1') || document.querySelector('h1');
  }

  // restoreFocus returns the control to focus, or falls back to a safe element.
  function restoreFocus(list, f) {
    if (!f.key) {
      return f.id ? document.getElementById(f.id) : null;
    }
    var rows = list.querySelectorAll('[data-key]');
    var row = null;
    for (var i = 0; i < rows.length; i++) {
      if (rows[i].getAttribute('data-key') === f.key) { row = rows[i]; break; }
    }
    if (!row) { return makeFocusable(heading()); }
    if (f.control) {
      var controls = row.querySelectorAll(CONTROLS);
      for (var j = 0; j < controls.length; j++) {
        if (identity(controls[j]) === f.control) { return controls[j]; }
      }
    }
    // The control is gone (or never had an identity): the row takes the focus.
    return makeFocusable(row);
  }

  // openDetails lists the disclosures that are open, by their stable id.
  function openDetails(list) {
    var out = [];
    var found = list.querySelectorAll('details[data-keep-open]');
    for (var i = 0; i < found.length; i++) {
      if (found[i].hasAttribute('open')) { out.push(found[i].getAttribute('data-keep-open')); }
    }
    return out;
  }

  function reopen(list, ids) {
    if (!ids.length) { return; }
    var found = list.querySelectorAll('details[data-keep-open]');
    for (var i = 0; i < found.length; i++) {
      if (ids.indexOf(found[i].getAttribute('data-keep-open')) >= 0) { found[i].setAttribute('open', ''); }
    }
  }

  function wraps(list) {
    var out = [];
    var found = list.querySelectorAll('.table-wrap');
    for (var i = 0; i < found.length; i++) { out.push({ left: found[i].scrollLeft, top: found[i].scrollTop }); }
    return out;
  }

  // keptValues lists the values the person chose in the select[data-keep-value]
  // (other than the option the page selected), by their id; a select that
  // waits for a fresh choice is listed with the value null.
  function keptValues(list) {
    var out = [];
    var found = list.querySelectorAll('select[data-keep-value]');
    for (var i = 0; i < found.length; i++) {
      if (!found[i].id) { continue; }
      if (found[i].hasAttribute('data-fresh-choice')) { out.push({ id: found[i].id, value: null }); continue; }
      var opts = found[i].options || [];
      var chosen = false;
      for (var j = 0; j < opts.length; j++) {
        if (opts[j].value === found[i].value && !opts[j].defaultSelected) { chosen = true; }
      }
      if (chosen) { out.push({ id: found[i].id, value: found[i].value }); }
    }
    return out;
  }

  // approveButton is the approve button of the select's form.
  function approveButton(sel) {
    var form = sel.form || (sel.closest ? sel.closest('form') : null);
    return form ? form.querySelector('[data-control="approve"]') : null;
  }

  // needFreshChoice leaves the select without a choice and its approve button
  // disabled: the owner the person chose is no longer offered, and the page
  // default (the approving admin) must not take its place silently.
  function needFreshChoice(sel) {
    sel.selectedIndex = -1;
    sel.setAttribute('data-fresh-choice', '');
    var b = approveButton(sel);
    if (b) { b.disabled = true; }
  }

  function restoreValues(list, values) {
    for (var i = 0; i < values.length; i++) {
      var found = list.querySelectorAll('select[data-keep-value]');
      for (var j = 0; j < found.length; j++) {
        if (found[j].id !== values[i].id) { continue; }
        var opts = found[j].options || [];
        var offered = false;
        for (var k = 0; k < opts.length && values[i].value !== null; k++) {
          if (opts[k].value === values[i].value) { found[j].value = values[i].value; offered = true; break; }
        }
        if (!offered) { needFreshChoice(found[j]); }
      }
    }
  }

  // A fresh choice enables the approve button again.
  document.body.addEventListener('change', function (ev) {
    var sel = ev.target;
    if (!sel || typeof sel.hasAttribute !== 'function' || !sel.hasAttribute('data-fresh-choice') || sel.selectedIndex < 0) { return; }
    sel.removeAttribute('data-fresh-choice');
    var b = approveButton(sel);
    if (b) { b.disabled = false; }
  });

  document.body.addEventListener('htmx:sseBeforeMessage', function (ev) {
    var list = ev.target;
    if (!isList(list)) { return; }
    saved = {
      list: list,
      focus: focusKey(list, document.activeElement),
      values: keptValues(list),
      open: openDetails(list),
      wraps: wraps(list),
      x: window.scrollX || 0,
      y: window.scrollY || 0
    };
  });

  document.body.addEventListener('htmx:sseMessage', function (ev) {
    var list = ev.target;
    if (!isList(list) || !saved || saved.list !== list) { return; }
    var s = saved;
    saved = null;
    reopen(list, s.open || []);
    restoreValues(list, s.values || []);
    if (s.focus) { focusIt(restoreFocus(list, s.focus)); }
    var now = list.querySelectorAll('.table-wrap');
    for (var j = 0; j < now.length && j < s.wraps.length; j++) {
      now[j].scrollLeft = s.wraps[j].left;
      now[j].scrollTop = s.wraps[j].top;
    }
    if (typeof window.scrollTo === 'function') { window.scrollTo(s.x, s.y); }

    var status = document.getElementById('list-announce');
    var summary = list.querySelector('[data-summary]');
    if (status && summary) {
      var text = summary.getAttribute('data-summary');
      var id = list.id || 'list';
      if (lastSummary[id] !== undefined && lastSummary[id] !== text) { status.textContent = 'Updated: ' + text + '.'; }
      lastSummary[id] = text;
    }
  });

  // The first fragment sets the baseline summary without announcing it.
  var first = document.querySelectorAll('[data-live-list]');
  for (var k = 0; k < first.length; k++) {
    var el = first[k].querySelector('[data-summary]');
    if (el) { lastSummary[first[k].id || 'list'] = el.getAttribute('data-summary'); }
  }
})();
