(function () {
  'use strict';

  const page = document.getElementById('usage-page');
  if (!page) return;
  const el = (name) => document.getElementById('usage-' + name);
  const members = () => Array.from(page.querySelectorAll('input[name="member"][form="usage-selected"]'));
  const selector = 'input[name="member"][form="usage-selected"], [data-usage-select-all], #usage-selected select';
  const readonly = '[data-usage-refresh-readonly]';
  const refreshPosts = new Set();
  const quotaReads = new Set();
  let moving = false;
  let deferred = false;
  let manualPending = false;
  let dataRead = null;
  let quotaQueued = false;
  let progressTimer;
  let openReadOnly = [];
  let restore = null;

  function text(node, value) {
    if (node.textContent !== value) node.textContent = value;
  }

  function selectionCount() {
    const form = el('selected');
    if (!form) return;
    const rows = members();
    const count = rows.filter((row) => row.checked).length;
    const all = page.querySelector('[data-usage-select-all]');
    if (all) {
      all.checked = count > 0 && count === rows.length;
      all.indeterminate = count > 0 && count < rows.length;
    }
    text(el('selected-count'), count + ' selected');
    const submit = el('batch-submit');
    text(submit, count ? 'Move ' + count + (count === 1 ? ' row' : ' rows') : 'Move selected rows');
    submit.disabled = !moving || count === 0 || !form.elements.bucket.value;
  }

  function bucketMode(value, focus = false) {
    const opener = el('batch-open');
    if (!opener) return;
    moving = value;
    opener.hidden = value;
    opener.setAttribute('aria-expanded', String(value));
    el('batch').hidden = !value;
    for (const cell of page.querySelectorAll('[data-usage-choice]')) cell.hidden = !value;
    if (!value) el('selected').reset();
    selectionCount();
    if (focus) (value ? el('selected').elements.bucket : opener).focus({preventScroll: true});
    if (!value) resume();
  }

  function filterCandidates() {
    const input = el('candidate-search');
    if (!input) return;
    const rows = Array.from(page.querySelectorAll('[data-usage-candidate]'));
    const words = input.value.toLocaleLowerCase().trim().split(/\s+/).filter(Boolean);
    let matches = 0;
    for (const row of rows) {
      const label = row.dataset.usageCandidate.toLocaleLowerCase();
      row.hidden = !words.every((word) => label.includes(word));
      if (!row.hidden) matches += 1;
    }
    el('candidate-filter').hidden = rows.length === 0;
    const none = el('candidates-no-match');
    if (none) none.hidden = matches > 0;
    text(el('search-count'), words.length ? matches + ' of ' + rows.length + ' sessions on this page' : '');
  }

  function canRefresh(manual = false) {
    const editableOnly = manual ? `:not(${readonly})` : '';
    return !moving && !page.querySelector(`[data-usage-protect][open]${editableOnly}, form.htmx-request, .usage-details:popover-open${editableOnly}`) &&
      !document.activeElement?.closest(':is(#usage-data, #usage-subscription-data) :is(input, select, textarea)');
  }

  function resume() {
    if (!window.htmx || dataRead || refreshPosts.size) return;
    if (manualPending) {
      if (canRefresh(true)) window.htmx.trigger(document.body, 'usage-refreshed', {usageManual: true});
      else progress('Refresh waiting for editing to finish.');
    } else if (deferred && canRefresh()) {
      deferred = false;
      window.htmx.trigger(document.body, 'usage-refreshed');
    }
  }

  function progress(message, transient = false) {
    const status = el('refresh-progress');
    if (!status) return;
    clearTimeout(progressTimer);
    text(status, message);
    if (transient) progressTimer = setTimeout(() => text(status, ''), 4500);
  }

  function readQueuedQuota() {
    for (const delay of [5000, 16000, 40000]) {
      const timer = setTimeout(() => {
        quotaReads.delete(timer);
        manualPending = true;
        resume();
      }, delay);
      quotaReads.add(timer);
    }
  }

  function requestSource(event) {
    return event.detail.requestConfig?.elt || event.detail.elt;
  }

  function isManualRead(event) {
    return event.detail.requestConfig?.triggeringEvent?.detail?.usageManual === true;
  }

  function blockedRead(manual) {
    return refreshPosts.size > 0 || (!manual && manualPending) || !canRefresh(manual);
  }

  function deferRead(manual) {
    if (manual) manualPending = true;
    else deferred = true;
  }

  function isMonitorChange(event) {
    return event.detail.requestConfig?.triggeringEvent?.type === 'usage-monitor-changed';
  }

  function rememberFocus(target) {
    const active = document.activeElement;
    if (!active || !target?.contains(active)) return;
    const row = active.closest('[data-key]');
    if (row) restore = {key: row.dataset.key, control: active.dataset.control, details: active.closest('.usage-details:popover-open')?.id};
    else if (active.id) restore = {id: active.id};
  }

  function restoreFocus() {
    if (!restore) return;
    const saved = restore;
    restore = null;
    if (saved.id) {
      document.getElementById(saved.id)?.focus({preventScroll: true});
      return;
    }
    const row = Array.from(page.querySelectorAll('[data-key]')).find((item) => item.dataset.key === saved.key);
    const panel = saved.details && document.getElementById(saved.details);
    if (panel && !panel.matches(':popover-open') && typeof panel.showPopover === 'function') panel.showPopover();
    const control = saved.control && Array.from(row?.querySelectorAll('[data-control]') || [])
      .find((item) => item.dataset.control === saved.control);
    const fallback = el('available-h') || page.querySelector('h1');
    if (fallback) fallback.setAttribute('tabindex', '-1');
    (control || row || fallback)?.focus({preventScroll: true});
  }

  page.addEventListener('click', (event) => {
    if (event.target.closest('#usage-batch-open')) bucketMode(true, true);
    if (event.target.closest('#usage-batch-cancel')) bucketMode(false, true);
  });
  page.addEventListener('change', (event) => {
    if (!event.target.matches(selector)) return;
    if (event.target.hasAttribute('data-usage-select-all')) {
      for (const row of members()) row.checked = event.target.checked;
    }
    selectionCount();
  });
  page.addEventListener('input', (event) => { if (event.target === el('candidate-search')) filterCandidates(); });
  page.addEventListener('keydown', (event) => {
    if (moving && event.key === 'Escape' && !page.querySelector('.usage-details:popover-open')) {
      event.preventDefault();
      bucketMode(false, true);
    }
  });
  page.addEventListener('focusout', () => setTimeout(resume, 0));
  page.addEventListener('toggle', () => setTimeout(resume, 0), true);

  document.body.addEventListener('htmx:beforeRequest', (event) => {
    const manual = isManualRead(event);
    if (requestSource(event)?.hasAttribute('data-usage-refresh') && !isMonitorChange(event) && blockedRead(manual)) {
      deferRead(manual);
      event.preventDefault();
    }
  });
  document.body.addEventListener('htmx:beforeSend', (event) => {
    const source = requestSource(event);
    if (source?.hasAttribute('data-usage-refresh-submit')) {
      refreshPosts.add(event.detail.xhr);
      if (dataRead) dataRead.stale = true;
      for (const timer of quotaReads) clearTimeout(timer);
      quotaReads.clear();
      quotaQueued = false;
      progress('');
    } else if (source?.hasAttribute('data-usage-refresh')) {
      const manual = isManualRead(event);
      dataRead = {xhr: event.detail.xhr, manual, stale: false};
      if (manual) {
        manualPending = false;
        progress(quotaReads.size ? 'Checking for quota readings…' : 'Updating view…');
      }
    }
  });
  document.body.addEventListener('htmx:beforeSwap', (event) => {
    if (!requestSource(event)?.hasAttribute('data-usage-refresh')) return;
    if (dataRead?.xhr === event.detail.xhr && dataRead?.stale) {
      event.detail.shouldSwap = false;
      return;
    }
    const manual = isManualRead(event);
    if (!isMonitorChange(event) && blockedRead(manual)) {
      event.detail.shouldSwap = false;
      deferRead(manual);
      return;
    }
    openReadOnly = manual ? Array.from(event.detail.target?.querySelectorAll(`details${readonly}[open], ${readonly}:popover-open`) || [], (item) => item.id) : [];
    rememberFocus(event.detail.target);
  });
  document.body.addEventListener('htmx:afterSwap', (event) => {
    if (!['usage-data', 'usage-subscription-data'].includes(event.detail.target?.id)) return;
    deferred = false;
    for (const id of openReadOnly) {
      const panel = document.getElementById(id);
      if (panel?.tagName === 'DETAILS') panel.open = true;
      else panel?.showPopover?.();
    }
    openReadOnly = [];
    if (el('batch-open')) bucketMode(false);
    filterCandidates();
    setTimeout(restoreFocus, 0);
  });
  document.body.addEventListener('htmx:afterRequest', (event) => {
    const form = requestSource(event);
    const {xhr, successful} = event.detail;
    if (refreshPosts.delete(xhr)) {
      const result = successful && xhr.getResponseHeader('X-Usage-Refresh');
      if (result === 'ready' || result === 'queued') {
        manualPending = true;
        progress(result === 'queued' ? 'Checking for quota readings…' : 'Updating view…');
      }
      if (!successful && !refreshPosts.size && !manualPending) progress('Could not request a refresh.', true);
      if (result === 'queued') quotaQueued = true;
      if (!refreshPosts.size && quotaQueued) {
        quotaQueued = false;
        readQueuedQuota();
      }
    }
    if (dataRead && dataRead.xhr === xhr) {
      if (dataRead.manual && !dataRead.stale && !manualPending) {
        if (quotaReads.size) progress('Checking for quota readings…');
        else progress(successful ? 'Updated' : 'Could not load refreshed Usage.', true);
      }
      dataRead = null;
    }
    if (form?.classList?.contains('usage-auto-inline')) {
      const field = form.querySelector('[data-control="quick-update"]');
      const saved = event.detail.successful && event.detail.xhr?.getResponseHeader('HX-Trigger') === 'usage-monitor-changed';
      if (field && !saved) field.checked = field.defaultChecked;
      if (field && saved) field.defaultChecked = field.checked;
    }
    setTimeout(resume, 0);
  });

  if (el('batch-open')) bucketMode(false);
  filterCandidates();
})();
