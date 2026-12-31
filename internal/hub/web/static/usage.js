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
  // At least one row is ticked for a bucket move. Ticking is the whole
  // workflow: the move bar appears and automatic refresh waits.
  let moving = false;
  let deferred = false;
  let manualPending = false;
  let dataRead = null;
  let quotaQueued = false;
  let progressTimer;
  let openReadOnly = [];
  let restore = null;
  let pointerStart = null;
  let lastTicked = null;

  function text(node, value) {
    if (node.textContent !== value) node.textContent = value;
  }

  function selectionCount() {
    const form = el('selected');
    if (!form) {
      moving = false;
      return;
    }
    const rows = members();
    const count = rows.filter((row) => row.checked).length;
    const all = page.querySelector('[data-usage-select-all]');
    if (all) {
      all.checked = count > 0 && count === rows.length;
      all.indeterminate = count > 0 && count < rows.length;
    }
    const was = moving;
    moving = count > 0;
    el('batch').hidden = !moving;
    text(el('selected-count'), count + ' selected');
    const submit = el('batch-submit');
    text(submit, count ? 'Move ' + count + (count === 1 ? ' row' : ' rows') : 'Move selected rows');
    submit.disabled = count === 0 || !form.elements.bucket.value;
    if (was && !moving) resume();
  }

  // Cancel hides itself, so focus moves to a control that is still shown:
  // the last ticked checkbox, select-all, the table heading (narrow layouts
  // hide the column header) or the first row checkbox.
  function selectionFocus() {
    const shown = (node) => node?.isConnected && node.getClientRects().length > 0;
    const table = lastTicked?.closest('.usage-table') || members()[0]?.closest('.usage-table');
    const heading = table?.closest('section')?.querySelector('h2');
    if (heading && !heading.hasAttribute('tabindex')) heading.setAttribute('tabindex', '-1');
    return [lastTicked, page.querySelector('[data-usage-select-all]'), heading, members()[0]].find(shown);
  }

  function clearSelection(focus = false) {
    const form = el('selected');
    if (!form) return;
    form.reset();
    selectionCount();
    if (focus) selectionFocus()?.focus({preventScroll: true});
    lastTicked = null;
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
      !document.activeElement?.closest(':is(#usage-data, #usage-subscription-data) :is(input:not([data-control="select-bucket"], [data-usage-select-all]), select, textarea)');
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
    if (row) {
      const own = active.popoverTargetElement;
      const panel = active.closest('.usage-details:popover-open') || (own?.matches('.usage-details:popover-open') && own);
      restore = {key: row.dataset.key, control: active.dataset.control, details: panel?.id};
    } else if (active.id) restore = {id: active.id};
  }

  function openRowDetails(row, panel) {
    const opener = row?.querySelector('button[type="button"][data-control="details"][popovertarget]');
    if (!opener || opener.disabled || (panel && opener.popoverTargetElement !== panel)) return false;
    opener.focus({preventScroll: true});
    opener.click();
    return true;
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
    if (panel && !panel.matches(':popover-open') && !openRowDetails(row, panel)) panel.showPopover?.();
    const control = saved.control && Array.from(row?.querySelectorAll('[data-control]') || [])
      .find((item) => item.dataset.control === saved.control);
    const fallback = el('available-h') || page.querySelector('h1');
    if (fallback) fallback.setAttribute('tabindex', '-1');
    (control || panel || row || fallback)?.focus({preventScroll: true});
  }

  // A drag across cells can yield a click on their common row even if
  // the browser ends up selecting no text.
  page.addEventListener('pointerdown', (event) => {
    pointerStart = event.button === 0 ? {x: event.clientX, y: event.clientY} : null;
  });
  page.addEventListener('pointercancel', () => { pointerStart = null; });
  // A slot of the last hours says its value in the heading of its lane.
  for (const [type, show] of [['pointerover', true], ['pointerout', false]]) {
    page.addEventListener(type, (event) => {
      const text = event.target.closest?.('.usage-recent-hit') && event.target.closest('.usage-recent-lane')?.querySelector('[data-usage-recent-text]');
      if (!text) return;
      text.dataset.usageRecentText ||= text.textContent;
      text.textContent = show ? event.target.dataset.text : text.dataset.usageRecentText;
    });
  }
  page.addEventListener('click', (event) => {
    const start = pointerStart;
    pointerStart = null;
    const target = event.target;
    if (target.closest('#usage-batch-cancel')) return clearSelection(true);

    // Only a plain primary click acts for the row: no drag, no modifier.
    if (event.defaultPrevented || event.button !== 0 || event.detail > 1 ||
        event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
    if (start && event.detail && Math.hypot(event.clientX - start.x, event.clientY - start.y) > 6) return;
    // The whole selection cell of a row toggles its checkbox: a comfortable
    // target on touch screens that never opens Details. The select-all
    // header cell reacts only to its own checkbox.
    if (target.closest('[data-usage-choice]')) {
      const cell = target.closest('.usage-table > tbody > tr > [data-usage-choice]');
      if (cell && !target.closest('input, label')) cell.querySelector('input[type="checkbox"]')?.click();
      return;
    }

    // Keep the table semantics and the native popover button. Resolve it on
    // each click so a sort or HTMX replacement cannot leave stale targets.
    // Ticked rows still open their Details; the ticks stay.
    const row = target.closest('.usage-table > tbody > tr');
    if (!row || target.closest('a, button, input, select, textarea, label, form, details, summary, [popover], [data-control], [data-usage-choice], [contenteditable], [data-no-row]')) return;
    if (document.getSelection()?.isCollapsed === false) return;
    openRowDetails(row);
  });
  page.addEventListener('change', (event) => {
    if (!event.target.matches(selector)) return;
    if (event.target.hasAttribute('data-usage-select-all')) {
      for (const row of members()) row.checked = event.target.checked;
    } else if (event.target.name === 'member' && event.target.checked) {
      lastTicked = event.target;
    }
    selectionCount();
  });
  page.addEventListener('input', (event) => { if (event.target === el('candidate-search')) filterCandidates(); });
  page.addEventListener('keydown', (event) => {
    if (moving && event.key === 'Escape' && !page.querySelector('.usage-details:popover-open')) {
      event.preventDefault();
      clearSelection(true);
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
      // Reopen the focused panel through its replacement button in
      // restoreFocus, so Escape still has a live element to return to.
      else if (restore?.details !== id) panel?.showPopover?.();
    }
    openReadOnly = [];
    selectionCount();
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
      const field = form.querySelector('[data-control="quick-update"], [data-control="keep-small"]');
      const saved = event.detail.successful && event.detail.xhr?.getResponseHeader('HX-Trigger') === 'usage-monitor-changed';
      if (field && !saved) field.checked = field.defaultChecked;
      if (field && saved) field.defaultChecked = field.checked;
    }
    setTimeout(resume, 0);
  });

  // A reload can restore ticks from the browser's form state.
  selectionCount();
  filterCandidates();
})();
