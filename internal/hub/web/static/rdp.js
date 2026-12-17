(function () {
  'use strict';

  const failureText = {
    authentication_failed: 'The server rejected the desktop credentials.',
    certificate_changed: 'The server certificate changed. Connect again to review the current fingerprint.',
    challenge_expired: 'The certificate check expired. Connect again to check the current certificate.',
    clipboard_too_large: 'Clipboard text exceeds 128 KiB.',
    clipboard_unavailable: 'This desktop’s text clipboard is unavailable.',
    conflict: 'The desktop changed while you were working. Check its current state and try again.',
    disconnected: 'The remote desktop disconnected.',
    forbidden: 'Your Hub session does not have access to this operation.',
    input_invalid: 'This key or pointer action is unavailable on the remote desktop.',
    invalid_argument: 'The Hub could not use the submitted details. Check the fields and try again.',
    not_found: 'The requested desktop or operation is unavailable.',
    protocol: 'The Hub could not establish a compatible RDP session.',
    session_idle: 'Your Hub sign-in paused due to inactivity. Reload this page to sign in again.',
    stale_layout: 'The desktop size changed. Wait for the view to refresh before sending input.',
    stale_revision: 'The desktop changed before this action. Check the latest view before sending again.',
    timeout: 'The remote desktop did not respond in time.',
    trust_required: 'The server certificate requires your approval.',
    unauthenticated: 'Your Hub session has ended. Reload this page to sign in again.',
    unavailable: 'The Hub could not reach the RDP server. Check the address and whether RDP is running.',
    unsupported: 'This Hub or RDP server does not support the requested operation.',
    unsupported_op: 'This Hub does not support RDP Desktops. Update the Hub to a version with RDP support.',
    writer_busy: 'The desktop is busy. Check the latest view before sending again.',
  };
  const trustMessages = {
    self_signed: 'The server presented a self-signed certificate.',
    untrusted: 'The Hub could not verify the certificate issuer.',
    name_mismatch: 'The certificate does not match the server address.',
    not_yet_valid: 'The certificate’s validity period has not started.',
    expired: 'The certificate has expired.',
  };
  const clipboardLimit = 128 * 1024;

  function requestID() {
    const bytes = crypto.getRandomValues(new Uint8Array(16));
    let ms = Date.now();
    for (let i = 5; i >= 0; i--) {
      bytes[i] = ms % 256;
      ms = Math.floor(ms / 256);
    }
    bytes[6] = (bytes[6] & 15) | 112;
    bytes[8] = (bytes[8] & 63) | 128;
    const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
    return [hex.slice(0, 8), hex.slice(8, 12), hex.slice(12, 16), hex.slice(16, 20), hex.slice(20)].join('-');
  }

  function failure(code, message) {
    return Object.assign(new Error(message || failureText[code] || 'The Hub could not complete this action.'), {code});
  }

  function writeMessage(result, fallback) {
    if (result.outcome === 'unknown') return 'Delivery is unknown. Check the desktop before sending again.';
    if (result.outcome === 'partial') return 'Part of the action may have reached the desktop. Check it before sending again.';
    return failureText[result.reason] || fallback;
  }

  function allowedClipboard(text) {
    return typeof text === 'string' && text.length <= clipboardLimit && new TextEncoder().encode(text).length <= clipboardLimit;
  }

  // Textareas normalize CRLF to LF. Preserve the supplied text when the person
  // copies it as received or sends it without editing.
  class ClipboardDraft {
    constructor(input) { this.input = input; this.clear(); }
    load(text) { this.input.value = text; this.source = text; this.loadedValue = this.input.value; this.present = true; }
    changed() { this.source = null; this.loadedValue = ''; this.present = true; }
    clear() { this.input.value = ''; this.source = null; this.loadedValue = ''; this.present = false; }
    text() { return this.source !== null && this.input.value === this.loadedValue ? this.source : this.input.value; }
  }

  if (typeof module !== 'undefined' && module.exports) {
    module.exports = {requestID, ClipboardDraft, allowedClipboard, writeMessage};
    return;
  }

  const page = document.getElementById('rdp-page');
  if (!page) return;
  const el = (name) => document.getElementById('rdp-' + name);
  const csrf = document.querySelector('meta[name="csrf-token"]')?.content || '';

  async function call(op, args, options = {}) {
    const controller = new AbortController();
    const abort = () => controller.abort();
    const timeout = setTimeout(abort, options.timeout || 12000);
    options.signal?.addEventListener('abort', abort, {once: true});
    if (options.signal?.aborted) abort();
    const headers = {'Content-Type': 'application/json', 'Accept': 'application/json', 'X-Minion-CSRF': csrf};
    if (options.background || ['rdp_observe', 'rdp_list', 'workers_list'].includes(op)) headers['X-Minion-Background'] = '1';
    try {
      const response = await fetch('/api/v1/ops/' + op, {
        method: 'POST', credentials: 'same-origin', cache: 'no-store', redirect: 'error', signal: controller.signal,
        headers, keepalive: Boolean(options.keepalive),
        body: JSON.stringify(options.write ? {...args, request_id: requestID()} : args),
      });
      const payload = await response.json().catch(() => null);
      if (response.ok && payload && !payload.error) return payload;
      const reason = payload?.error?.details?.reason;
      if (response.status === 401) throw failure(reason === 'session_idle' || response.headers?.get('X-Minion-Session') === 'idle' ? 'session_idle' : 'unauthenticated');
      const code = payload?.error?.code || (response.status === 404 ? 'not_found' : 'internal');
      throw failure(Object.hasOwn(failureText, reason) ? reason : code);
    } catch (error) {
      if (error.code) throw error;
      throw failure('network', 'No response from the Hub. Check your connection.');
    } finally {
      clearTimeout(timeout);
      options.signal?.removeEventListener('abort', abort);
    }
  }

  function report(message = '', tone = 'neutral', target = el('notice')) {
    target.textContent = message;
    target.dataset.tone = tone;
    target.hidden = !message;
  }

  function setText(node, text) {
    if (node.textContent !== text) node.textContent = text;
  }

  function make(tag, text) {
    const node = document.createElement(tag);
    if (text) node.textContent = text;
    return node;
  }

  function showFingerprint(node, value) {
    const groups = value.toUpperCase().match(/.{1,8}/g) || [];
    node.replaceChildren(...groups.map((group) => make('span', group)));
  }

  function option(value, label) {
    const node = make('option', label);
    node.value = value;
    return node;
  }

  function button(label, action) {
    const node = make('button', label);
    node.className = 'btn btn-secondary';
    node.type = 'button';
    node.addEventListener('click', action);
    return node;
  }

  function openDialog(id) {
    viewer.disarm();
    viewer.cancelSelection();
    el(id).showModal();
  }

  for (const close of page.querySelectorAll('[data-rdp-close]')) {
    close.addEventListener('click', () => close.closest('dialog').close());
  }

  let desktops = [];
  let trusted = [];
  let selected = '';
  let canConnect = false;
  let listVersion = 0;
  let listTimer = 0;
  let signInEnded = false;
  let setupOpen = false;
  let managementBusy = false;
  let connectVersion = 0;
  let reviewedPeer = null;
  let workers = [];
  let shareBusy = false;
  let shareVersion = 0;
  let clipboardBusy = false;
  let clipboardVersion = 0;
  const clipboardDraft = new ClipboardDraft(el('clip-text'));
  const viewer = new window.MinionRDPScreen(el, call, report, writeMessage, observationEnded);
  const desktop = () => desktops.find((item) => item.desktop_id === selected);

  function moreControls(show) {
    el('secondary').hidden = !show;
    el('more').setAttribute('aria-expanded', String(show));
    setText(el('more'), show ? 'Fewer controls' : 'More controls');
  }

  function collapseView(restoreFocus = true) {
    const dialog = el('expanded');
    if (!dialog.open) return;
    viewer.disarm();
    viewer.cancelSelection();
    dialog.close();
    el('workspace').prepend(el('view'));
    page.insertBefore(el('notice'), el('workspace'));
    setText(el('expand'), 'Expand');
    el('more').hidden = true;
    moreControls(true);
    viewer.fit();
    if (restoreFocus) el('expand').focus({preventScroll: true});
  }

  function expandView() {
    if (!desktop()) return;
    viewer.disarm();
    viewer.cancelSelection();
    el('view').append(el('notice'));
    el('expanded').append(el('view'));
    el('expanded').showModal();
    setText(el('expand'), 'Exit expanded view');
    el('more').hidden = false;
    moreControls(false);
    viewer.fit();
    el('expand').focus({preventScroll: true});
  }

  el('expand').addEventListener('click', () => el('expanded').open ? collapseView() : expandView());
  el('more').addEventListener('click', () => moreControls(el('secondary').hidden));
  el('expanded').addEventListener('cancel', (event) => {
    event.preventDefault();
    if (viewer.controlling) viewer.disarm();
    else if (viewer.selecting) viewer.cancelSelection();
    else collapseView();
  });

  function renderConnect() {
    const active = Boolean(desktop());
    el('connect').hidden = !canConnect || active && !setupOpen;
    el('new').hidden = !active || setupOpen || !canConnect;
    el('connect-close').hidden = !active;
    el('connect-close').disabled = managementBusy;
    el('connect-fields').disabled = managementBusy || !canConnect;
    el('connect-submit').disabled = !canConnect;
  }

  function desktopLabels() {
    const tally = new Map();
    for (const item of desktops) tally.set(item.address, (tally.get(item.address) || 0) + 1);
    return desktops.map((item) => {
      const distinct = tally.get(item.address) > 1 ? ` · ${item.desktop_id.slice(-6)}` : '';
      return {id: item.desktop_id, label: item.address + distinct};
    });
  }

  let displayedDesktops = '';
  function renderDesktops() {
    const current = desktop();
    if (!current) collapseView(false);
    const labels = desktopLabels();
    const signature = JSON.stringify(labels);
    if (signature !== displayedDesktops) {
      el('desktop').replaceChildren(...labels.map(({id, label}) => option(id, label)));
      displayedDesktops = signature;
    }
    el('desktop').value = selected;
    el('desktop').hidden = !current;
    el('view-label').hidden = Boolean(current);
    el('expand').hidden = !current;
    el('status').hidden = !current;
    el('toolbar').hidden = !current;
    el('view-footer').hidden = !current;
    el('disconnect').hidden = !current?.owner;
    el('share-open').hidden = !current?.owner;
    el('clipboard-open').hidden = !(current?.owner || current?.can_clipboard);
    page.toggleAttribute('data-active', Boolean(current));
    viewer.update(current);
    renderConnect();
    if (el('clipboard-dialog').open) refreshClipboardTargets();
  }

  function select(id) {
    if (selected !== id) {
      selected = id;
      for (const dialog of ['clipboard-dialog', 'share-dialog', 'keys-dialog']) {
        if (el(dialog).open) el(dialog).close();
      }
    }
    renderDesktops();
  }

  function emptyState(title, message, tone, retry = false) {
    viewer.status(title, tone);
    viewer.empty(title, message);
    el('retry').hidden = !retry;
  }

  async function refreshList() {
    if (signInEnded) return;
    const version = ++listVersion;
    try {
      const list = await call('rdp_list', {});
      if (version !== listVersion) return;
      if (!Object.hasOwn(list, 'can_connect')) throw failure('unsupported_op');
      const previous = selected;
      desktops = Array.isArray(list.desktops) ? list.desktops : [];
      trusted = Array.isArray(list.trusted) ? list.trusted : [];
      canConnect = Boolean(list.can_connect);
      el('certificates').disabled = !canConnect && trusted.length === 0;
      el('retry').hidden = true;
      if (previous && !desktop()) report('The desktop disconnected or your access ended.');
      select(desktop() ? selected : desktops[0]?.desktop_id || '');
      if (!desktop()) {
        if (canConnect) emptyState('No desktop connected', 'Enter your server address and desktop credentials to open a live view.', 'neutral');
        else emptyState('No desktop available', 'Your Hub session cannot open an RDP connection.', 'neutral');
      }
    } catch (error) {
      if (version !== listVersion) return;
      if (['session_idle', 'unauthenticated'].includes(error.code)) {
        stopSignedOut(error);
        return;
      }
      if (desktop() && error.code === 'network') return; // observation checks its own connection
      if (error.code !== 'network') {
        desktops = [];
        trusted = [];
        select('');
      }
      canConnect = false;
      renderConnect();
      const older = ['not_found', 'unsupported_op', 'unsupported'].includes(error.code);
      emptyState(older ? 'RDP unavailable' : 'Hub unavailable', older ? failureText.unsupported_op : error.message, 'warning', !older);
    }
  }

  function pollList() {
    clearTimeout(listTimer);
    if (document.hidden || signInEnded) return;
    listTimer = setTimeout(async () => { await refreshList(); pollList(); }, desktop()?.authenticated ? 8000 : 4000);
  }

  function stopSignedOut(error) {
    signInEnded = true;
    clearTimeout(listTimer);
    ++listVersion;
    ++connectVersion;
    canConnect = false;
    desktops = [];
    trusted = [];
    reviewedPeer = null;
    clearCredentials();
    busy(false);
    if (el('trust-dialog').open) el('trust-dialog').close();
    if (el('cert-dialog').open) el('cert-dialog').close();
    el('certificates').disabled = true;
    select('');
    setText(el('retry').querySelector('span'), 'Sign in again');
    emptyState('Hub sign-in needed', error.message, 'warning', true);
  }

  function observationEnded(error) {
    if (['session_idle', 'unauthenticated'].includes(error.code)) {
      stopSignedOut(error);
      return;
    }
    const id = selected;
    const remove = ['not_found', 'disconnected', 'forbidden'].includes(error.code);
    report(error.code === 'not_found' ? 'The remote desktop disconnected.' : error.message, 'danger');
    if (remove) {
      desktops = desktops.filter((item) => item.desktop_id !== id);
      select(desktops[0]?.desktop_id || '');
      if (!desktop()) emptyState('Desktop offline', 'Open a new connection when the remote server is available.', 'warning');
      refreshList();
    } else {
      emptyState('Display unavailable', error.message, 'warning');
    }
  }

  function busy(value, label = 'Connect') {
    managementBusy = value;
    setText(el('connect-submit').querySelector('span'), label);
    renderConnect();
  }

  function clearCredentials() {
    el('username').value = '';
    el('domain').value = '';
    el('password').value = '';
  }

  function formatDate(ms) {
    if (!Number.isFinite(ms) || ms <= 0) return 'Unknown';
    return new Date(ms).toLocaleDateString(undefined, {year: 'numeric', month: 'short', day: 'numeric', timeZone: 'UTC'});
  }

  function showTrust(state, peer) {
    const changed = state === 'certificate_changed';
    const fingerprint = /^[a-f\d]{64}$/i;
    if (!fingerprint.test(peer.fingerprint) || (changed && !fingerprint.test(peer.previous))) {
      throw failure('protocol', 'The Hub did not provide the full certificate fingerprint.');
    }
    reviewedPeer = peer;
    setText(el('trust-title'), changed ? 'Server certificate changed' : 'Review server certificate');
    const warnings = new Set([peer.problem]);
    if (peer.self_signed) warnings.add('self_signed');
    if (peer.name_mismatch) warnings.add('name_mismatch');
    const details = [...warnings].map((issue) => trustMessages[issue]).filter(Boolean).join(' ');
    setText(el('trust-reason'), changed ? `This certificate differs from the one you approved for this address. ${details}` :
      details || 'The Hub needs your approval for this server certificate.');
    setText(el('trust-address'), peer.address);
    showFingerprint(el('trust-fingerprint'), peer.fingerprint);
    el('trust-previous-label').hidden = !changed;
    el('trust-previous-value').hidden = !changed;
    showFingerprint(el('trust-previous'), changed ? peer.previous : '');
    setText(el('trust-subject'), peer.subject || 'Unknown');
    setText(el('trust-issuer'), peer.issuer || 'Unknown');
    setText(el('trust-validity'), `${formatDate(peer.not_before)} to ${formatDate(peer.not_after)} (UTC)`);
    setText(el('trust-approve'), changed ? 'Replace trust and connect' : 'Trust and connect');
    openDialog('trust-dialog');
  }

  async function connectToPeer(peer, confirm, version) {
    busy(true, 'Signing in…');
    report('Signing in to the desktop…', 'neutral', el('connect-result'));
    const [width, height] = el('resolution').value.split('x').map(Number);
    const args = {
      action: 'connect', address: peer.address, challenge: peer.challenge, fingerprint: peer.fingerprint, confirm,
      username: el('username').value, domain: el('domain').value, password: el('password').value, width, height,
    };
    clearCredentials();
    try {
      const request = call('rdp_manage', args, {timeout: 30000});
      // The serialized request already owns its copy for this handshake.
      args.password = '';
      args.username = '';
      args.domain = '';
      const result = await request;
      if (version !== connectVersion) return;
      if (result.state !== 'connected' || !result.desktop?.desktop_id) throw failure('protocol');
      ++listVersion;
      desktops = desktops.filter((item) => item.desktop_id !== result.desktop.desktop_id).concat(result.desktop);
      setupOpen = false;
      if (peer.pinned && (peer.problem === 'expired' || peer.problem === 'not_yet_valid')) {
        report(`The saved fingerprint matches. ${trustMessages[peer.problem]}`, 'danger');
      } else {
        report('');
      }
      report('', 'neutral', el('connect-result'));
      select(result.desktop.desktop_id);
      el('desktop').focus();
    } catch (error) {
      if (version !== connectVersion) return;
      report(error.code === 'network' ? 'The connection outcome is unknown. Check the desktop list before connecting again.' : error.message,
        'danger', el('connect-result'));
    } finally {
      if (version === connectVersion) {
        busy(false);
        refreshList();
      }
    }
  }

  el('connect-form').addEventListener('submit', async (event) => {
    event.preventDefault();
    if (managementBusy || !canConnect) return;
    const version = ++connectVersion;
    busy(true, 'Checking certificate…');
    report('Checking the server certificate…', 'neutral', el('connect-result'));
    try {
      const inspect = await call('rdp_manage', {action: 'inspect', address: el('address').value.trim()}, {timeout: 18000});
      if (version !== connectVersion) return;
      if (!inspect.peer?.challenge) throw failure('protocol');
      if (inspect.state === 'ready') {
        await connectToPeer(inspect.peer, false, version);
        return;
      }
      if (inspect.state !== 'trust_required' && inspect.state !== 'certificate_changed') throw failure('protocol');
      report('', 'neutral', el('connect-result'));
      showTrust(inspect.state, inspect.peer);
    } catch (error) {
      if (version !== connectVersion) return;
      clearCredentials();
      busy(false);
      report(error.message, 'danger', el('connect-result'));
    }
  });

  el('trust-approve').addEventListener('click', () => {
    if (!reviewedPeer) return;
    const peer = reviewedPeer;
    reviewedPeer = null;
    el('trust-dialog').close();
    connectToPeer(peer, true, connectVersion);
  });
  el('trust-dialog').addEventListener('close', () => {
    if (!reviewedPeer) return;
    reviewedPeer = null;
    clearCredentials();
    busy(false);
    el('connect-submit').focus();
  });

  el('new').addEventListener('click', () => {
    setupOpen = true;
    renderConnect();
    el('address').focus();
  });
  el('connect-close').addEventListener('click', () => {
    setupOpen = false;
    clearCredentials();
    report('', 'neutral', el('connect-result'));
    renderConnect();
    el('new').focus();
  });
  el('desktop').addEventListener('change', () => { report(''); select(el('desktop').value); });
  el('retry').addEventListener('click', () => {
    if (signInEnded) window.location.reload();
    else refreshList();
  });

  el('disconnect').addEventListener('click', async () => {
    const current = desktop();
    if (!current?.owner) return;
    viewer.disarm();
    el('disconnect').disabled = true;
    try {
      await call('rdp_manage', {action: 'disconnect', desktop_id: current.desktop_id});
      ++listVersion;
      desktops = desktops.filter((item) => item.desktop_id !== current.desktop_id);
      select(desktop() ? selected : desktops[0]?.desktop_id || '');
      report('Desktop disconnected.', 'positive');
    } catch (error) {
      report(error.code === 'network' ? 'The Hub did not confirm the disconnect. Check the desktop list.' : error.message, 'danger');
    } finally {
      el('disconnect').disabled = false;
      refreshList();
    }
  });

  function renderCertificates() {
    const rows = trusted.map((peer) => {
      const row = make('li');
      const forget = button('Forget trust', async () => {
        forget.disabled = true;
        const result = el('cert-result');
        try {
          await call('rdp_manage', {action: 'forget', address: peer.address, fingerprint: peer.fingerprint});
          ++listVersion;
          trusted = trusted.filter((saved) => saved.address !== peer.address);
          renderCertificates();
          report('Certificate approval removed.', 'positive', result);
        } catch (error) {
          report(error.message, 'danger', result);
        } finally {
          forget.disabled = false;
          await refreshList();
          if (el('cert-dialog').open) renderCertificates();
        }
      });
      const fingerprint = make('code');
      fingerprint.className = 'rdp-fingerprint';
      showFingerprint(fingerprint, peer.fingerprint);
      row.append(make('strong', peer.address), fingerprint, forget);
      return row;
    });
    el('trusted').replaceChildren(...(rows.length ? rows : [make('li', 'No certificates have been saved.')]));
  }

  el('certificates').addEventListener('click', () => {
    renderCertificates();
    report('', 'neutral', el('cert-result'));
    openDialog('cert-dialog');
  });

  function workerLabel(worker) {
    return `${worker.name}${worker.owner ? ' · ' + worker.owner : ''}${!worker.online ? ' · Offline' :
      worker.features?.includes('rdp.forward.v1') ? '' : ' · RDP forwarding unavailable'}`;
  }

  function shareChoice() {
    const share = (desktop()?.shares || []).find((item) => item.worker_id === el('share-worker').value);
    el('share-access').value = share ? share.access + (share.clipboard ? '-clipboard' : '') : 'view';
    setText(el('share-submit'), share ? 'Update access' : 'Grant access');
  }

  async function changeShare(workerID, access, clipboard, result) {
    if (shareBusy || !desktop()?.owner) return;
    const id = selected;
    const version = shareVersion;
    shareBusy = true;
    el('share-fields').disabled = true;
    report('Applying desktop access…', 'neutral', result);
    try {
      const response = await call('rdp_manage', {action: 'share', desktop_id: id, worker_id: workerID, access, clipboard});
      if (response.desktop) {
        ++listVersion;
        desktops = desktops.map((item) => item.desktop_id === id ? response.desktop : item);
      }
      await refreshList();
      if (version !== shareVersion || id !== selected) return;
      report(access === 'remove' ? 'Worker access revoked.' : 'Worker access saved.', 'positive', result);
    } catch (error) {
      if (version !== shareVersion || id !== selected) return;
      const message = error.code === 'network' ? 'The Hub did not confirm the change. Check the access list.' : error.message;
      await refreshList();
      if (version === shareVersion) report(message, 'danger', result);
    } finally {
      shareBusy = false;
      if (el('share-dialog').open) renderShares();
    }
  }

  function renderShares() {
    const current = desktop();
    const rows = (current?.shares || []).map((share) => {
      const row = make('li');
      const worker = workers.find((item) => item.id === share.worker_id);
      const permission = share.access === 'control' ? 'View and control' : 'View';
      const clipboard = share.clipboard ? (share.access === 'control' ? ' · Clipboard read and write' : ' · Clipboard read') : '';
      const revoke = button('Revoke access', () => changeShare(share.worker_id, 'remove', false, el('share-result')));
      revoke.disabled = shareBusy;
      row.append(make('strong', worker ? workerLabel(worker) : share.worker_id), make('span', permission + clipboard), revoke);
      return row;
    });
    el('shares').replaceChildren(...(rows.length ? rows : [make('li', 'No Workers have access.')]));
    const selectedWorker = el('share-worker').value;
    const options = workers.map((worker) => {
      const entry = option(worker.id, workerLabel(worker));
      entry.disabled = worker.online && !worker.features?.includes('rdp.forward.v1');
      return entry;
    });
    const available = options.some((entry) => !entry.disabled);
    const placeholder = option('', available ? 'Choose a Worker' :
      workers.length ? 'No Worker supports RDP forwarding' : 'No approved Workers available');
    placeholder.disabled = true;
    el('share-worker').replaceChildren(placeholder, ...options);
    el('share-worker').value = options.some((entry) => entry.value === selectedWorker && !entry.disabled) ? selectedWorker : '';
    el('share-fields').disabled = shareBusy || !available;
    shareChoice();
  }

  el('share-open').addEventListener('click', async () => {
    const current = desktop();
    if (!current?.owner) return;
    const version = ++shareVersion;
    setText(el('share-target'), current.address);
    renderShares();
    el('share-fields').disabled = true;
    report('Loading approved Workers…', 'neutral', el('share-result'));
    openDialog('share-dialog');
    try {
      const list = await call('workers_list', {all: true});
      if (version !== shareVersion || !el('share-dialog').open) return;
      workers = (list.workers || []).filter((worker) => !worker.pending);
      renderShares();
      report('', 'neutral', el('share-result'));
    } catch (error) {
      if (version === shareVersion) report(error.message, 'danger', el('share-result'));
    }
  });
  el('share-dialog').addEventListener('close', () => { shareVersion += 1; });
  el('share-worker').addEventListener('change', shareChoice);
  el('share-form').addEventListener('submit', (event) => {
    event.preventDefault();
    const worker = el('share-worker').value;
    const [access, clipboard] = el('share-access').value.split('-');
    if (worker) changeShare(worker, access, Boolean(clipboard), el('share-result'));
  });

  function clipboardState() {
    const current = desktop();
    const enabled = current?.can_clipboard && current.clipboard;
    el('clip-get').disabled = clipboardBusy || !enabled;
    el('clip-local-read').disabled = clipboardBusy || !enabled || !current.can_control;
    el('clip-text').disabled = clipboardBusy || !enabled;
    el('clip-set').disabled = clipboardBusy || !enabled || !current.can_control || !clipboardDraft.text();
    el('clip-local-write').disabled = clipboardBusy || !enabled || !clipboardDraft.present;
    el('clip-copy').disabled = clipboardBusy || !enabled || !el('clip-destination').value;
    el('clip-destination').disabled = clipboardBusy;
  }

  let displayedDestinations = '';
  function refreshClipboardTargets() {
    const current = desktop();
    if (!current) return;
    const destinations = desktopLabels().filter(({id}) => id !== selected && desktops.some((item) =>
      item.desktop_id === id && item.clipboard && item.can_clipboard && item.can_control));
    const signature = JSON.stringify(destinations);
    if (signature !== displayedDestinations) {
      const previous = el('clip-destination').value;
      const placeholder = option('', 'Choose a desktop');
      placeholder.disabled = true;
      el('clip-destination').replaceChildren(placeholder, ...destinations.map(({id, label}) => option(id, label)));
      el('clip-destination').value = destinations.some(({id}) => id === previous) ? previous : '';
      displayedDestinations = signature;
    }
    el('clip-transfer').hidden = !current.clipboard || !current.can_clipboard || !destinations.length;
    clipboardState();
  }

  async function clipboardAction(action, remoteWrite = false) {
    const current = desktop();
    if (!current?.clipboard || !current.can_clipboard || clipboardBusy) return;
    const version = clipboardVersion;
    const live = () => version === clipboardVersion && el('clipboard-dialog').open && selected === current.desktop_id;
    clipboardBusy = true;
    clipboardState();
    report('Working with the clipboard…', 'neutral', el('clip-result'));
    try {
      const message = await action(current.desktop_id, live);
      if (live()) report(message, 'positive', el('clip-result'));
    } catch (error) {
      if (live()) report(remoteWrite && error.code === 'network' ? 'Clipboard delivery is unknown. Check the desktop before sending again.' : error.message,
        'danger', el('clip-result'));
    } finally {
      clipboardBusy = false;
      clipboardState();
    }
  }

  function loadClipboard(text, live) {
    if (!allowedClipboard(text)) throw failure('clipboard_too_large');
    if (live()) clipboardDraft.load(text);
  }

  el('clipboard-open').addEventListener('click', () => {
    const current = desktop();
    if (!current) return;
    clipboardVersion += 1;
    clipboardDraft.clear();
    el('clip-destination').value = '';
    el('clip-transfer').open = false;
    setText(el('clipboard-target'), current.address);
    refreshClipboardTargets();
    report(current.clipboard && current.can_clipboard ? '' : failureText.clipboard_unavailable, 'neutral', el('clip-result'));
    openDialog('clipboard-dialog');
  });
  el('clipboard-dialog').addEventListener('close', () => {
    clipboardVersion += 1;
    clipboardDraft.clear();
    report('', 'neutral', el('clip-result'));
  });
  el('clip-text').addEventListener('input', () => { clipboardDraft.changed(); clipboardState(); });
  el('clip-destination').addEventListener('change', clipboardState);
  el('clip-get').addEventListener('click', () => clipboardAction(async (id, live) => {
    const result = await call('rdp_clipboard_get', {desktop_id: id});
    loadClipboard(result.text, live);
    return 'Text read from the desktop clipboard.';
  }));
  el('clip-local-read').addEventListener('click', () => clipboardAction(async (_id, live) => {
    let text;
    try { text = await navigator.clipboard.readText(); }
    catch (_) { throw failure('local_clipboard', 'The browser could not read this device’s clipboard. Paste into the text box instead.'); }
    loadClipboard(text, live);
    return 'Text read from this device.';
  }));
  el('clip-local-write').addEventListener('click', () => clipboardAction(async () => {
    const text = clipboardDraft.text();
    if (!allowedClipboard(text)) throw failure('clipboard_too_large');
    try { await navigator.clipboard.writeText(text); }
    catch (_) { throw failure('local_clipboard', 'The browser could not copy the text. Select it in the text box and copy it manually.'); }
    return 'Copied to this device’s clipboard.';
  }));
  el('clip-set').addEventListener('click', () => clipboardAction(async (id, live) => {
    const text = clipboardDraft.text();
    if (!allowedClipboard(text)) throw failure('clipboard_too_large');
    if (!text || text.includes('\u0000')) throw failure('text', 'Enter nonempty clipboard text without null characters.');
    const result = await call('rdp_clipboard_set', {desktop_id: id, text}, {write: true});
    if (result.outcome !== 'delivered') throw failure('write', writeMessage(result, 'The Hub could not offer the text to the desktop.'));
    if (live()) clipboardDraft.clear();
    return 'Text offered to the desktop clipboard. Paste it in the remote app when ready.';
  }, true));
  el('clip-copy').addEventListener('click', () => clipboardAction(async (id) => {
    const to = el('clip-destination').value;
    if (!to) throw failure('invalid_argument', 'Choose a destination desktop.');
    const result = await call('rdp_clipboard_copy', {desktop_id: id, to_desktop_id: to}, {write: true});
    if (result.outcome !== 'delivered') throw failure('write', writeMessage(result, 'The Hub could not offer the text to the other desktop.'));
    return 'Text offered to the destination clipboard. Paste it in that desktop’s app when ready.';
  }, true));

  el('keys-open').addEventListener('click', () => {
    report('', 'neutral', el('keys-result'));
    openDialog('keys-dialog');
  });
  el('keys').addEventListener('click', (event) => {
    const button = event.target.closest('[data-rdp-key]');
    if (button) viewer.sendKey(button.dataset.rdpKey, 'rdpCtrl' in button.dataset, 'rdpShift' in button.dataset);
  });

  document.addEventListener('visibilitychange', () => {
    if (document.hidden) {
      viewer.stop();
      clearTimeout(listTimer);
    } else {
      viewer.restart();
      refreshList();
      pollList();
    }
  });
  window.addEventListener('pagehide', () => {
    ++connectVersion;
    ++listVersion;
    ++clipboardVersion;
    reviewedPeer = null;
    clearCredentials();
    clipboardDraft.clear();
    collapseView(false);
    for (const dialog of page.querySelectorAll('dialog[open]')) dialog.close();
    viewer.clear();
    clearTimeout(listTimer);
  });
  window.addEventListener('pageshow', (event) => {
    if (!event.persisted) return;
    busy(false);
    viewer.restart(true);
    refreshList();
    pollList();
  });

  refreshList();
  pollList();
})();
