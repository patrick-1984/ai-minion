(function () {
  'use strict';

  const page = document.getElementById('usage-page');
  if (!page) return;
  const el = (name) => document.getElementById('usage-' + name);
  const members = () => Array.from(page.querySelectorAll('input[name="member"][form="usage-selected"]'));
  const selector = 'input[name="member"][form="usage-selected"], [data-usage-select-all], #usage-selected select';
  let moving = false;
  let deferred = false;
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

  function canRefresh() {
    return !moving && !page.querySelector('[data-usage-protect][open], form.htmx-request, .usage-details:popover-open') &&
      !document.activeElement?.closest('#usage-data input, #usage-data select, #usage-data textarea');
  }

  function resume() {
    if (deferred && canRefresh() && window.htmx) {
      deferred = false;
      window.htmx.trigger(document.body, 'usage-refreshed');
    }
  }

  function refreshSource(event) {
    const config = event.detail.requestConfig;
    const source = config?.elt || event.detail.elt;
    return source?.hasAttribute('data-usage-refresh');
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
    if (panel && typeof panel.showPopover === 'function') panel.showPopover();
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
    if (refreshSource(event) && !isMonitorChange(event) && !canRefresh()) {
      deferred = true;
      event.preventDefault();
    }
  });
  document.body.addEventListener('htmx:beforeSwap', (event) => {
    if (!refreshSource(event)) return;
    if (!isMonitorChange(event) && !canRefresh()) {
      event.detail.shouldSwap = false;
      deferred = true;
      return;
    }
    rememberFocus(event.detail.target);
  });
  document.body.addEventListener('htmx:afterSwap', (event) => {
    if (!['usage-data', 'usage-subscription-data'].includes(event.detail.target?.id)) return;
    deferred = false;
    if (el('batch-open')) bucketMode(false);
    filterCandidates();
    setTimeout(restoreFocus, 0);
  });
  document.body.addEventListener('htmx:afterRequest', (event) => {
    const form = event.detail.elt;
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
