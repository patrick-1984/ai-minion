package oidc

import (
	"context"
	"encoding/json"
	"html/template"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// fakeRevealer answers every invitation of its table for any user and
// records the calls.
type fakeRevealer struct {
	mu    sync.Mutex
	codes map[string]string
	err   error
	calls []string // "<user> <invitation>"
	// sessions are the sessions of the calls, in order.
	sessions []string
}

func (f *fakeRevealer) RevealInvitationCode(_ context.Context, userID, sessionID, invitationID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, userID+" "+invitationID)
	f.sessions = append(f.sessions, sessionID)
	if f.err != nil {
		return "", f.err
	}
	c, ok := f.codes[invitationID]
	if !ok {
		return "", proto.NewError(proto.CodeNotFound, "invitation not found")
	}
	return c, nil
}

func (f *fakeRevealer) callList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// startPath posts the start of a re-authentication at path (the address of
// RevealStartPath, or another one) and returns the URL of the IdP.
func (h *reauthHub) startPath(t *testing.T, path string) (idpURL string, status int, code proto.Code) {
	t.Helper()
	req, _ := http.NewRequest("POST", h.srv.URL+path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(session.CSRFHeader, session.CSRFToken(h.token))
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		RedirectURL string `json:"redirect_url"`
		Error       struct {
			Code proto.Code `json:"code"`
		} `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out.RedirectURL, resp.StatusCode, out.Error.Code
}

// callback follows the callback URL as the browser and returns the answer
// with its headers.
func (h *reauthHub) callback(t *testing.T, cb string) (status int, body string, header http.Header) {
	t.Helper()
	resp, err := h.client.Get(cb)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

const (
	revealA = "01900000-0000-7000-8000-00000000000a"
	revealB = "01900000-0000-7000-8000-00000000000b"
	codeA   = "MN-AAAA-1111"
	codeB   = "MN-BBBB-2222"
)

func newRevealHub(t *testing.T) (*reauthHub, *fakeRevealer) {
	t.Helper()
	h := newReauthHub(t, nil)
	rv := &fakeRevealer{codes: map[string]string{revealA: codeA, revealB: codeB}}
	h.svc.SetInvitationRevealer(rv)
	return h, rv
}

func TestInvitationOpsRevealShowsTheCodeOfThatInvitationAfterTheReauthentication(t *testing.T) {
	h, rv := newRevealHub(t)
	before := h.current(t)
	idpURL, status, _ := h.startPath(t, RevealStartPath(revealA))
	if status != http.StatusOK {
		t.Fatalf("start = %d", status)
	}
	if !strings.Contains(idpURL, "max_age=0") || !strings.Contains(idpURL, "prompt=login") {
		t.Errorf("authorization request = %s", idpURL)
	}
	h.setAuthTime(time.Now().Unix())
	cb := h.walk(t, idpURL)
	code, body, hdr := h.callback(t, cb)
	if code != http.StatusOK || !strings.Contains(body, codeA) {
		t.Fatalf("callback = %d %s", code, body)
	}
	// The answer shows that invitation alone and is never cached.
	if strings.Contains(body, codeB) || hdr.Get("Cache-Control") != "no-store" || !strings.HasPrefix(hdr.Get("Content-Type"), "text/html") {
		t.Errorf("answer headers = %v body = %s", hdr, body)
	}
	if calls := rv.callList(); len(calls) != 1 || calls[0] != h.sess.UserID+" "+revealA {
		t.Errorf("revealer calls = %v", calls)
	}
	// The revealer reads the code bound to the session that started it.
	rv.mu.Lock()
	if len(rv.sessions) != 1 || rv.sessions[0] != h.sess.ID {
		t.Errorf("revealer sessions = %v, want %s", rv.sessions, h.sess.ID)
	}
	rv.mu.Unlock()
	// The session is not raised: a reveal neither reads nor writes auth_at.
	after := h.current(t)
	if after.Fresh(time.Now()) || !after.AuthAt.Equal(before.AuthAt) {
		t.Errorf("session after the reveal = %+v", after)
	}
	// The same state again shows nothing: it was used.
	code, body, _ = h.callback(t, cb)
	if code == http.StatusOK || strings.Contains(body, codeA) {
		t.Errorf("replay = %d %s", code, body)
	}
	if calls := rv.callList(); len(calls) != 1 {
		t.Errorf("the replay reached the revealer: %v", calls)
	}
	failed := false
	for _, ev := range h.aud.all() {
		if ev.Action == AuditActionReauthFailed && strings.Contains(ev.Target, "reason=replay") && strings.Contains(ev.Target, "purpose=reveal") {
			failed = true
		}
		if strings.Contains(ev.Target+ev.Detail, codeA) {
			t.Errorf("event with the code: %+v", ev)
		}
	}
	if !failed {
		t.Error("the replay was not audited")
	}
}

func TestInvitationOpsRevealIsMadeForOneInvitation(t *testing.T) {
	h, rv := newRevealHub(t)
	// Started for A, then for B: the start for B replaces the one for A, and
	// each callback can only ever show the invitation its state names.
	idpA, _, _ := h.startPath(t, RevealStartPath(revealA))
	idpB, _, _ := h.startPath(t, RevealStartPath(revealB))
	h.setAuthTime(time.Now().Unix())
	cbA := h.walk(t, idpA)
	cbB := h.walk(t, idpB)
	code, body, _ := h.callback(t, cbB)
	if code != http.StatusOK || !strings.Contains(body, codeB) || strings.Contains(body, codeA) {
		t.Errorf("callback for B = %d %s", code, body)
	}
	if code, body, _ := h.callback(t, cbA); code == http.StatusOK || strings.Contains(body, codeA) || strings.Contains(body, codeB) {
		t.Errorf("callback of the replaced start = %d %s", code, body)
	}
	for _, c := range rv.callList() {
		if strings.HasSuffix(c, revealA) {
			t.Errorf("the revealer was asked for A: %v", rv.callList())
		}
	}
	// A re-authentication of the session (no purpose) shows no code at all.
	idp, status := h.start(t)
	if status != http.StatusOK {
		t.Fatalf("start = %d", status)
	}
	h.setAuthTime(time.Now().Unix())
	r := h.get(h.client, h.walk(t, idp))
	if r.status != http.StatusSeeOther || r.location != ReauthResultPath+"?reauth=ok" || strings.Contains(r.body, codeA) || strings.Contains(r.body, codeB) {
		t.Errorf("identity re-authentication = %d %s %s", r.status, r.location, r.body)
	}
	if n := len(rv.callList()); n != 1 {
		t.Errorf("revealer calls = %d", n)
	}
}

func TestInvitationOpsRevealFailuresShowNoCode(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(h *reauthHub, rv *fakeRevealer)
		status  int
	}{
		{"another subject", func(h *reauthHub, _ *fakeRevealer) {
			h.setAuthTime(time.Now().Unix())
			h.idp.set(func(f *fakeIdP) { f.subject = "user-2" })
		}, http.StatusForbidden},
		{"no auth_time", func(h *reauthHub, _ *fakeRevealer) { h.setAuthTime(nil) }, http.StatusForbidden},
		{"auth_time before the start", func(h *reauthHub, _ *fakeRevealer) {
			h.setAuthTime(time.Now().Add(-10 * time.Minute).Unix())
		}, http.StatusForbidden},
		{"used code", func(h *reauthHub, rv *fakeRevealer) {
			h.setAuthTime(time.Now().Unix())
			rv.err = proto.NewError(proto.CodeConflict, "used")
		}, http.StatusConflict},
		{"not the user's invitation", func(h *reauthHub, rv *fakeRevealer) {
			h.setAuthTime(time.Now().Unix())
			rv.err = proto.NewError(proto.CodeNotFound, "invitation not found")
		}, http.StatusNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, rv := newRevealHub(t)
			idpURL, status, _ := h.startPath(t, RevealStartPath(revealA))
			if status != http.StatusOK {
				t.Fatalf("start = %d", status)
			}
			c.prepare(h, rv)
			code, body, hdr := h.callback(t, h.walk(t, idpURL))
			if code != c.status || strings.Contains(body, codeA) || hdr.Get("Cache-Control") != "no-store" {
				t.Errorf("callback = %d %s", code, body)
			}
			if !strings.Contains(body, "Back to invitations") {
				t.Errorf("the page does not lead back: %s", body)
			}
		})
	}
}

func TestInvitationOpsRevealStartRefusals(t *testing.T) {
	h := newReauthHub(t, nil)
	// Without a revealer the purpose is not available.
	if _, status, code := h.startPath(t, RevealStartPath(revealA)); status != http.StatusForbidden || code != proto.CodeReauthUnavailable {
		t.Errorf("start without a revealer = %d %s", status, code)
	}
	h.svc.SetInvitationRevealer(&fakeRevealer{})
	for _, path := range []string{
		ReauthStartPath + "?purpose=other",
		ReauthStartPath + "?purpose=reveal",
		ReauthStartPath + "?purpose=reveal&invitation_id=not-an-id",
		ReauthStartPath + "?invitation_id=" + revealA,
	} {
		if _, status, code := h.startPath(t, path); status != http.StatusBadRequest || code != proto.CodeInvalidArgument {
			t.Errorf("start %s = %d %s", path, status, code)
		}
	}
	// A session that signed in with a password has no OIDC re-authentication.
	user, _ := h.st.UserByIdentifier(context.Background(), h.sess.Username)
	local, err := session.NewManager(h.st).CreateAuth(context.Background(), user, time.Hour, session.Auth{At: time.Now(), Method: session.AuthMethodLocal})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("POST", h.srv.URL+RevealStartPath(revealA), strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", session.CookieName+"="+local.Token)
	req.Header.Set(session.CSRFHeader, local.CSRFToken)
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("start by a local session = %d", resp.StatusCode)
	}
	if got := RevealStartPath(revealA); got != "/auth/reauth/oidc?purpose=reveal&invitation_id="+revealA {
		t.Errorf("RevealStartPath = %q", got)
	}
}

// A session that is revoked while its reveal waits at the identity provider
// shows no code: the callback checks the session that started the reveal.
func TestInvitationOpsRevealNeedsTheSessionThatStartedIt(t *testing.T) {
	h, rv := newRevealHub(t)
	idpURL, status, _ := h.startPath(t, RevealStartPath(revealA))
	if status != http.StatusOK {
		t.Fatalf("start = %d", status)
	}
	h.setAuthTime(time.Now().Unix())
	cb := h.walk(t, idpURL)
	if err := session.NewManager(h.st).Revoke(context.Background(), h.token); err != nil {
		t.Fatal(err)
	}
	code, body, _ := h.callback(t, cb)
	if code == http.StatusOK || strings.Contains(body, codeA) {
		t.Fatalf("callback after the revocation = %d %s", code, body)
	}
	if calls := rv.callList(); len(calls) != 0 {
		t.Errorf("the revealer was asked: %v", calls)
	}
	audited := false
	for _, ev := range h.aud.all() {
		if ev.Action == AuditActionReauthFailed && strings.Contains(ev.Target, "reason=session") && strings.Contains(ev.Target, "purpose=reveal") {
			audited = true
		}
	}
	if !audited {
		t.Error("the refusal was not audited")
	}
}

// With the Hub's panel (v0.35.0) the answer shows the code's QR code and the
// panel that waits for its devices: it loads the Hub's scripts and sends the
// CSRF header of the session that started the reveal. Without it the answer
// is the code alone, as before.
func TestInvitationOpsRevealShowsThePanelOfTheHub(t *testing.T) {
	h, _ := newRevealHub(t)
	var gotID, gotCode string
	var gotUser string
	h.svc.SetRevealPanel(func(_ *http.Request, userID, invitationID, code string) template.HTML {
		gotUser, gotID, gotCode = userID, invitationID, code
		return `<div data-invite-qr="panel"></div>`
	})
	idpURL, _, _ := h.startPath(t, RevealStartPath(revealA))
	h.setAuthTime(time.Now().Unix())
	status, body, _ := h.callback(t, h.walk(t, idpURL))
	if status != http.StatusOK || gotUser != h.sess.UserID || gotID != revealA || gotCode != codeA {
		t.Fatalf("callback = %d, panel for %q %q\n%s", status, gotID, gotCode, body)
	}
	csrf := session.CSRFToken(h.token)
	for _, want := range []string{`<div data-invite-qr="panel"></div>`, `<meta name="csrf-token" content="` + csrf + `">`,
		`hx-headers='{"X-Minion-CSRF":"` + csrf + `"}'`, `<script src="/static/htmx.min.js" defer>`,
		`<script src="/onboarding.js" defer>`, "Scan the QR code with the Minion app", "reveal-card",
		`<div id="flash-area" aria-live="polite"></div>`} {
		if !strings.Contains(body, want) {
			t.Errorf("the answer lacks %s:\n%s", want, body)
		}
	}
	// Without a panel, no script and no token.
	h.svc.SetRevealPanel(func(*http.Request, string, string, string) template.HTML { return "" })
	idpURL, _, _ = h.startPath(t, RevealStartPath(revealB))
	h.setAuthTime(time.Now().Unix())
	_, body, _ = h.callback(t, h.walk(t, idpURL))
	if !strings.Contains(body, codeB) || strings.Contains(body, "<script") || strings.Contains(body, csrf) {
		t.Errorf("the answer without a panel:\n%s", body)
	}
}
