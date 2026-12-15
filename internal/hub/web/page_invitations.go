package web

// Onboarding pages, part 1: shared plumbing and the invitations page (Story
// 6.7, R91, UX-DR7, AD-7, AD-19). The invitations, API keys and "Add worker"
// pages are for every signed-in user, not only for admins. Like the admin
// pages they never touch a store: every read and every change is one
// operation of the catalog, called over the REST pipeline as the signed-in user
// (AD-18), so authorisation, act-as rules and the audit trail are those of the
// API; only the one-time keys of small devices go through the key service
// itself (page_invitation_codes.go). The secrets these pages show (an
// invitation code, an invitation key, an API key) travel only in the answer to
// the post that created them, or that checked the credential again for one
// invitation code; no list renders them.
//
// The first half of this file is the plumbing the three pages share (the
// signed-in user, form routes, time and address helpers, the copy-button
// script); the second half is the invitations page itself: the invitation
// codes, and the invitation keys with revoke (page_invitation_codes.go).

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// Paths of the onboarding pages and their script.
const (
	pathInvitations = "/invitations"
	pathAPIKeys     = "/api-keys"
	pathAddWorker   = "/workers/add"
	pathOnboardingJ = "/onboarding.js"
)

// Navigation order of the onboarding entries: before the admin entries.
const onboardingNavOrder = 600

// maxOnboardingFormBytes bounds the body of an onboarding form post.
const maxOnboardingFormBytes = 16 << 10

// pageUser is the signed-in user as the onboarding pages need them.
type pageUser struct {
	// ID is the user the operations run for: the target while an admin acts as
	// another user, else the signed-in user.
	ID       string
	Username string
	// Admin is true for an admin acting as themselves. While acting as another
	// user the API treats the session as that user, so the admin-only choices
	// (infrastructure keys, "everything", manage) are not offered.
	Admin bool
}

func userOf(r *http.Request) (pageUser, bool) {
	sess, ok := session.FromContext(r.Context())
	if !ok {
		return pageUser{}, false
	}
	u := pageUser{ID: sess.UserID, Username: sess.Username, Admin: sess.Role == authz.RoleAdmin && sess.ActAs == nil}
	if sess.ActAs != nil {
		u.ID, u.Username = sess.ActAs.TargetID, sess.ActAs.TargetUsername
	}
	return u, true
}

// userPageData runs fn as the data function of a page for any signed-in user:
// the connected caller, and the mapping of a failed call to a page status.
func userPageData(fn func(r *http.Request, c OpCaller, u pageUser) (any, error)) func(r *http.Request) (any, error) {
	return func(r *http.Request) (any, error) {
		u, ok := userOf(r)
		if !ok {
			return nil, ErrNotFound()
		}
		c, err := adminCaller()
		if err != nil {
			return nil, err
		}
		data, err := fn(r, c, u)
		if err != nil {
			return nil, pageError(err)
		}
		return data, nil
	}
}

// userRoute wraps the handler of an onboarding form post: a connected caller
// and a bounded form body. The shell has already required a session.
func userRoute(fn func(w http.ResponseWriter, r *http.Request, c OpCaller, u pageUser)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := userOf(r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		c, err := adminCaller()
		if err != nil {
			writeResultError(w, "This page is not connected to the Hub yet.")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxOnboardingFormBytes)
		if err := r.ParseForm(); err != nil {
			writeResultError(w, "The form could not be read.")
			return
		}
		fn(w, r, c, u)
	})
}

// onboardingNow is the clock of the pages; tests replace it.
var onboardingNow = time.Now

// formatTime renders an optional timestamp for a table cell; none is the text
// for an absent one.
func formatTime(t *ops.Timestamp, none string) string {
	if t == nil {
		return none
	}
	return t.Time().Format("2006-01-02 15:04") + " UTC"
}

func isoTime(t *ops.Timestamp) string {
	if t == nil {
		return ""
	}
	return t.Time().Format(time.RFC3339)
}

// Choice is one entry of a select or a group of checkboxes.
type Choice struct {
	Value    string
	Label    string
	Help     string
	Selected bool
}

// -- the Hub address in the Worker commands ---------------------------------

// publicURL is the optional source of the Hub's configured public URL
// (MINION_PUBLIC_URL). Without it the address comes from the request.
var publicURL atomic.Pointer[func(*http.Request) string]

// SetPublicURL tells the onboarding pages how to find the Hub's public URL
// (the Hub's web module passes the configured MINION_PUBLIC_URL). An empty
// answer, or no source, makes the pages use the address of the request; nil
// removes the source. The returned function removes this source again, but only
// while it is still the current one, so a Hub that stops late never removes the
// source of a Hub that started after it in the same process.
func SetPublicURL(f func(r *http.Request) string) (release func()) {
	if f == nil {
		publicURL.Store(nil)
		return func() {}
	}
	p := &f
	publicURL.Store(p)
	return func() { publicURL.CompareAndSwap(p, nil) }
}

// hubFingerprint is the optional source of the Hub fingerprint (the 52
// characters of the root key), "" while the Hub has none.
var hubFingerprint atomic.Pointer[func() string]

// SetHubFingerprint tells the onboarding pages how to find the Hub
// fingerprint (the Hub's web module passes the root of the identity
// snapshot). An empty answer, or no source, hides the fingerprint blocks; nil
// removes the source. The returned function removes this source again, but
// only while it is still the current one (as for [SetPublicURL]).
func SetHubFingerprint(f func() string) (release func()) {
	if f == nil {
		hubFingerprint.Store(nil)
		return func() {}
	}
	p := &f
	hubFingerprint.Store(p)
	return func() { hubFingerprint.CompareAndSwap(p, nil) }
}

// currentHubFingerprint returns the Hub fingerprint, or "" when it is not
// known or not a valid fingerprint.
func currentHubFingerprint() string {
	f := hubFingerprint.Load()
	if f == nil {
		return ""
	}
	fp, err := identity.ParseFingerprint((*f)())
	if err != nil {
		return ""
	}
	return fp.String()
}

// placeholderHub is shown when no usable address is known.
const placeholderHub = "https://YOUR-HUB-ADDRESS"

var hostPattern = regexp.MustCompile(`^[A-Za-z0-9._:\[\]-]{1,255}$`)

// hubURL returns the address that Workers use to reach this Hub, without a
// trailing slash: the configured public URL, else the scheme and host of the
// request. The last X-Forwarded-Proto value is honoured unconditionally, from
// any client: it can only change the scheme shown on the requester's own page,
// and the configured public URL always takes precedence over it.
func hubURL(r *http.Request) string {
	if f := publicURL.Load(); f != nil {
		if u := strings.TrimRight((*f)(r), "/"); u != "" {
			return u
		}
	}
	if !hostPattern.MatchString(r.Host) {
		return placeholderHub
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	vals := strings.Split(strings.Join(r.Header.Values("X-Forwarded-Proto"), ","), ",")
	switch strings.ToLower(strings.TrimSpace(vals[len(vals)-1])) {
	case "https":
		scheme = "https"
	case "http":
		scheme = "http"
	}
	return scheme + "://" + r.Host
}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]+$`)

// shellArg quotes s for a POSIX shell when it needs it.
func shellArg(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// -- the copy button ---------------------------------------------------------

// onboardingScript is the only script of the onboarding pages: a delegated
// handler for buttons with data-copy="#id", which copy the text or value of
// that element, and one for the "Show code" buttons with
// data-reveal-start="<address>" of a session that signed in through an
// identity provider: it posts to that address of the Hub, with the CSRF
// header, and opens the identity provider's page that the answer names; a
// refusal is shown in the element data-reveal-result names. A "Show code"
// form with a password (data-reveal-password) is cleared when its request
// ends, so that every reveal asks for the password again. It also shows the
// large view of a QR code and drives the wait panel of a code
// (page_invite_qr.go). The Content-Security-Policy allows scripts only from this origin, so it is
// served by a route instead of being inline.
const onboardingScript = `(function () {
  'use strict';
  function textOf(el) { return el.value !== undefined ? el.value : el.textContent; }
  function selectAll(el) {
    if (typeof el.select === 'function') { el.select(); return; }
    var range = document.createRange();
    range.selectNodeContents(el);
    var sel = window.getSelection();
    sel.removeAllRanges();
    sel.addRange(range);
  }
  document.addEventListener('click', function (ev) {
    var btn = ev.target.closest ? ev.target.closest('[data-copy]') : null;
    if (!btn) { return; }
    var el = document.querySelector(btn.getAttribute('data-copy'));
    if (!el) { return; }
    selectAll(el);
    // A copy button with an icon keeps it: it shows the copy by its class.
    if (btn.querySelector && btn.querySelector('svg')) {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(textOf(el)).then(function () {
          btn.classList.add('is-copied');
          setTimeout(function () { btn.classList.remove('is-copied'); }, 2000);
        }, function () {});
      }
      return;
    }
    var label = btn.getAttribute('data-label') || btn.textContent;
    btn.setAttribute('data-label', label);
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(textOf(el)).then(
        function () { btn.textContent = 'Copied'; setTimeout(function () { btn.textContent = label; }, 2000); },
        function () { btn.textContent = 'Press Ctrl+C to copy'; });
    } else {
      btn.textContent = 'Press Ctrl+C to copy';
    }
  });
  document.addEventListener('click', function (ev) {
    var btn = ev.target.closest ? ev.target.closest('[data-reveal-start]') : null;
    if (!btn) { return; }
    var out = document.getElementById(btn.getAttribute('data-reveal-result'));
    var meta = document.querySelector('meta[name="csrf-token"]');
    function fail(text) { btn.disabled = false; if (out) { out.textContent = text; } }
    btn.disabled = true;
    fetch(btn.getAttribute('data-reveal-start'), {
      method: 'POST', credentials: 'same-origin',
      headers: { 'Accept': 'application/json', 'X-Minion-CSRF': meta ? meta.getAttribute('content') : '' }
    }).then(function (resp) {
      return resp.json().then(function (d) { return { ok: resp.ok, d: d }; }, function () { return { ok: false, d: null }; });
    }).then(function (r) {
      if (r.ok && r.d && r.d.redirect_url) { window.location.assign(r.d.redirect_url); return; }
      fail(r.d && r.d.error && r.d.error.message ? r.d.error.message : 'The sign-in could not be started.');
    }, function () { fail('The Hub could not be reached.'); });
  });
  document.addEventListener('htmx:afterRequest', function (ev) {
    var form = ev.target && ev.target.closest ? ev.target.closest('[data-reveal-password]') : null;
    if (form) { form.reset(); }
  });

  // Scan to join (page_invite_qr.go). The large view of a QR code is a dialog:
  // Esc (the browser's own), a click anywhere in it, or Close ends it.
  function closeDialogs(root) {
    if (!root) { return; }
    var open = root.querySelectorAll('dialog.qr-dialog');
    for (var i = 0; i < open.length; i++) { if (open[i].open) { open[i].close(); } }
  }
  document.addEventListener('click', function (ev) {
    var btn = ev.target.closest ? ev.target.closest('[data-qr-open]') : null;
    if (btn) {
      var dlg = document.getElementById(btn.getAttribute('data-qr-open'));
      if (dlg && typeof dlg.showModal === 'function' && !dlg.open) { dlg.showModal(); }
      return;
    }
    var inDialog = ev.target.closest ? ev.target.closest('dialog.qr-dialog') : null;
    if (inDialog && inDialog.open) { inDialog.close(); }
  });

  // The wait panel of a code ([data-invite-wait]) is polled every 2 seconds
  // while the page is visible and the panel says so (data-poll), sooner after
  // Approve or Reject, and less often after a failed poll. The Hub answers 204
  // when nothing changed. When a device that the page did not see before
  // appears, the page closes the large QR code, moves to the panel and says
  // so; when the code can enroll no more devices, the QR code is marked as
  // used.
  var seen = {};
  var backoff = {};
  function poll(el) {
    if (window.htmx && el && el.isConnected) { window.htmx.trigger(el, 'invite-poll'); }
  }
  function tick() {
    if (document.visibilityState === 'hidden') { return; }
    var now = Date.now();
    var panels = document.querySelectorAll('[data-invite-wait][data-poll]');
    for (var i = 0; i < panels.length; i++) {
      var b = backoff[panels[i].getAttribute('data-invite-wait')];
      if (b && now < b.next) { continue; }
      poll(panels[i]);
    }
  }
  setInterval(tick, 2000);
  document.addEventListener('visibilitychange', function () {
    if (document.visibilityState === 'visible') { backoff = {}; tick(); }
  });
  function failed(ev) {
    var el = ev.target;
    if (!el || !el.matches || !el.matches('[data-invite-wait]')) { return; }
    // A session that ended (401) shows its notice outside the large QR code,
    // which a modal dialog would keep out of reach: close it.
    var xhr = ev.detail && ev.detail.xhr;
    if (xhr && xhr.status === 401) { closeDialogs(el.closest('[data-invite-qr]')); }
    var id = el.getAttribute('data-invite-wait');
    var b = backoff[id] || { fails: 0 };
    b.fails++;
    b.next = Date.now() + Math.min(30000, 2000 * Math.pow(2, b.fails));
    backoff[id] = b;
  }
  document.addEventListener('htmx:responseError', failed);
  document.addEventListener('htmx:sendError', failed);
  document.addEventListener('htmx:timeout', failed);
  // Any answer of the Hub, also 204 (nothing changed), ends the back-off.
  document.addEventListener('htmx:afterRequest', function (ev) {
    var el = ev.target;
    if (el && el.matches && el.matches('[data-invite-wait]') && ev.detail && ev.detail.successful) {
      delete backoff[el.getAttribute('data-invite-wait')];
    }
  });
  document.addEventListener('invite-poll-now', function (ev) {
    var box = ev.target && ev.target.closest ? ev.target.closest('[data-invite-qr]') : null;
    if (box) { setTimeout(function () { poll(box.querySelector('[data-invite-wait]')); }, 0); }
  });
  function panel(el) {
    var id = el.getAttribute('data-invite-wait');
    var box = el.closest('[data-invite-qr]');
    var ids = (el.getAttribute('data-devices') || '').split(' ').filter(function (x) { return x !== ''; });
    var before = seen[id];
    seen[id] = ids;
    delete backoff[id];
    if (box) {
      var warn = box.querySelectorAll('[data-qr-at-once]');
      for (var i = 0; i < warn.length; i++) { if (el.hasAttribute('data-at-once')) { warn[i].hidden = false; } }
    }
    var ended = el.hasAttribute('data-ended');
    // Whether the large QR code is open, before anything closes it.
    var large = false;
    if (box) {
      var dl = box.querySelectorAll('dialog.qr-dialog');
      for (var j = 0; j < dl.length; j++) { if (dl[j].open) { large = true; } }
    }
    if (ended && box) {
      closeDialogs(box);
      box.classList.add('invite-qr-ended');
      var thumb = box.querySelector('[data-qr-open]');
      if (thumb) { thumb.disabled = true; }
    }
    if (before === undefined) {
      // The first render of the panel on this page: ask at once.
      if (el.hasAttribute('data-poll')) { setTimeout(function () { poll(el); }, 0); }
      return;
    }
    var fresh = ids.filter(function (x) { return before.indexOf(x) < 0; });
    if (fresh.length) {
      // The page moves only for the first device, or when the large QR code
      // was open: later devices are added below without moving anything
      // under the pointer, and are announced.
      if (box) { closeDialogs(box); }
      if (before.length === 0 || large) {
        var reduce = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
        el.scrollIntoView({ block: 'start', behavior: reduce ? 'auto' : 'smooth' });
        var head = el.querySelector('.invite-wait-head');
        if (head) { head.focus({ preventScroll: true }); }
      }
      var dev = el.querySelector('[data-invite-device="' + fresh[0] + '"] strong');
      var say = box ? box.querySelector('[data-invite-announce]') : null;
      if (say) {
        say.textContent = (dev ? dev.textContent : 'A device') + ' used the code' +
          (el.querySelector('[data-invite-device="' + fresh[0] + '"][data-pending]') ? ': compare the words and approve it below.' : '.');
      }
    }
  }
  document.addEventListener('htmx:load', function (ev) {
    var root = ev.target;
    if (!root || !root.querySelectorAll) { return; }
    if (root.matches && root.matches('[data-invite-wait]')) { panel(root); }
    var inner = root.querySelectorAll('[data-invite-wait]');
    for (var i = 0; i < inner.length; i++) { panel(inner[i]); }
  });
  // A code shown again with a password appears above the table: go there.
  document.addEventListener('htmx:afterSwap', function (ev) {
    var t = ev.detail && ev.detail.target;
    if (!t || t.id !== 'code-revealed') { return; }
    var shown = t.querySelector('[data-code-revealed]') || t;
    shown.scrollIntoView({ block: 'start' });
    if (shown.focus) { shown.focus({ preventScroll: true }); }
  });
})();
`

func handleOnboardingScript(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/javascript; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte(onboardingScript))
}

func init() {
	RegisterRoute(Route{Pattern: "GET " + pathOnboardingJ, Handler: http.HandlerFunc(handleOnboardingScript)})
}

// -- the invitations page ---------------------------------------------------

// InvitationsPage is what invitations.html sees as .Data.
type InvitationsPage struct {
	// CodeRows are the invitation codes; Invitations the invitation keys
	// below them. KeysUnavailable says that the keys could not be listed.
	CodeRows        []CodeRow
	Invitations     []InvitationRow
	KeysUnavailable bool
	// Admin lists every user's codes and keys and names their creators.
	Admin bool
	// Notices are the texts the upgrade left on keys it limited (F-02), so the
	// owner learns why a key now expires or runs out.
	Notices []InvitationNotice
	// RevealOIDC: Show code signs in again at the identity provider (said
	// once above the codes, not in every row).
	RevealOIDC bool
}

// InvitationNotice is the upgrade notice of one key.
type InvitationNotice struct {
	Name string
	Text string
}

// InvitationRow is one invitation key as the list shows it. It has no secret.
type InvitationRow struct {
	ID   string
	Name string
	// WorkerName is the name a Worker enrolled with the key gets; empty when
	// the Worker keeps its own.
	WorkerName string
	Mode       string
	Kind       string
	Uses       string
	Expires    string
	ExpiresAt  string
	Status     string
	CreatorID  string
	// CreatorName is the creator's name (the id, or "the key file", when the
	// name is not known).
	CreatorName string
	// CanRevoke is true for a key that can still enroll Workers.
	CanRevoke bool
	// Notice is the text the upgrade to 0.6 left on the key.
	Notice string
}

var invitationTTLLabels = map[string]string{
	ops.TTL1h: "1 hour", ops.TTL4h: "4 hours", ops.TTL8h: "8 hours", ops.TTL24h: "24 hours",
	ops.TTL1w: "1 week", ops.TTL1m: "1 month", ops.TTLUnlimited: "Unlimited",
}

// invitationTTLChoices lists the TTLs a person may choose; 24 hours is
// preselected. Only an admin may choose a key that is valid longer than a week.
func invitationTTLChoices(admin bool) []Choice {
	var out []Choice
	max, _ := ops.InvitationTTLDuration(ops.NonAdminMaxInvitationTTL)
	for _, t := range ops.InvitationTTLs() {
		if d, _ := ops.InvitationTTLDuration(t); !admin && (d == 0 || d > max) {
			continue
		}
		out = append(out, Choice{Value: t, Label: invitationTTLLabels[t], Selected: t == ops.TTL24h})
	}
	return out
}

func invitationRow(i ops.InvitationInfo) InvitationRow {
	row := InvitationRow{
		ID: i.ID, Name: i.Name, WorkerName: i.WorkerName, Kind: i.Kind, Status: i.Status, CreatorID: i.CreatorID,
		Expires: formatTime(i.ExpiresAt, "never"), ExpiresAt: isoTime(i.ExpiresAt),
		CanRevoke: i.Status == ops.InvitationActive, Notice: i.Notice,
	}
	if row.Name == "" {
		row.Name = "(no name)"
	}
	if i.Source == "infra_file" {
		row.Name += " (MINION_INFRA_INVITE_KEY_FILE)"
		row.CreatorID = "the key file"
	}
	row.CreatorName = row.CreatorID
	row.Mode = "one-time"
	if i.Mode == ops.InvitationReusable {
		row.Mode = "reusable"
	}
	if i.MaxUses != nil {
		row.Uses = fmt.Sprintf("%d of %d", i.Uses, *i.MaxUses)
	} else {
		row.Uses = fmt.Sprintf("%d", i.Uses)
	}
	return row
}

func invitationsData(r *http.Request, c OpCaller, u pageUser) (any, error) {
	page := InvitationsPage{Admin: u.Admin}
	if err := codesPage(r, c, u, &page); err != nil {
		return nil, err
	}
	return page, nil
}

var invitationFragments = fragments("invitations.html", "_hosted_join.html", "_invitation_codes.html")

func handleInvitationRevoke(w http.ResponseWriter, r *http.Request, c OpCaller, _ pageUser) {
	args := ops.InvitationCodeRevokeArgs{WriteArgs: newWriteArgs(), ID: r.PathValue("id")}
	writeOp(w, r, c, ops.OpInvitationRevoke, args, "The invitation is revoked. Workers that already enrolled with it are not affected.")
}

func init() {
	RegisterPage(Page{Pattern: pathInvitations, Title: "Invitations", Template: "invitations.html", Data: userPageData(invitationsData)})
	RegisterNav(NavItem{Label: "Invitations", Path: pathInvitations, Order: onboardingNavOrder, Group: NavGroupAccess, Icon: "i-invite"})
	RegisterRoute(Route{Pattern: "POST " + pathInvitations + "/{id}/revoke", Handler: userRoute(handleInvitationRevoke)})
}
