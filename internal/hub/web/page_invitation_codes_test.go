package web

// Tests of the pages of the invitation codes (epic E1, items W1, W2, W3 and
// W8; G8).

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/qr"
)

const (
	codeHub     = "https://hub.example.com:8443"
	codeShort   = "MN-H7Q4-9XTB"
	codeLong    = "MN-WXYZ-2345-6789"
	codeUnused  = "0190a1b2-c3d4-7e5f-8a6b-0000000000f1"
	codePartly  = "0190a1b2-c3d4-7e5f-8a6b-0000000000f2"
	codeUsed    = "0190a1b2-c3d4-7e5f-8a6b-0000000000f3"
	codeRevoked = "0190a1b2-c3d4-7e5f-8a6b-0000000000f4"
)

// withCodes gives one test this Hub's public address and a release whose
// installer the page offers.
func withCodes(t *testing.T) {
	t.Helper()
	oldVersion := hubVersion
	hubVersion = func() string { return "v0.27.0" }
	t.Cleanup(func() { hubVersion = oldVersion })
	SetPublicURL(func(*http.Request) string { return codeHub })
	t.Cleanup(func() { SetPublicURL(nil) })
}

// withKeys connects the pages to an in-memory key service.
func withKeys(t *testing.T, k OneTimeKeys) {
	t.Helper()
	t.Cleanup(SetOneTimeKeys(k))
}

// recordingKeys is a key service that records the callers it was given.
type recordingKeys struct {
	memInvites
	mu      sync.Mutex
	callers []workers.InvitationCaller
	args    []ops.InvitationCreateArgs
}

func (k *recordingKeys) Create(ctx context.Context, c workers.InvitationCaller, a ops.InvitationCreateArgs) (ops.InvitationCreateResult, error) {
	k.mu.Lock()
	k.callers, k.args = append(k.callers, c), append(k.args, a)
	k.mu.Unlock()
	return k.memInvites.Create(ctx, c, a)
}

// codeSessions attaches a session that signed in with method ("local" or
// "oidc:<provider>").
type codeSessions struct {
	role   authz.Role
	method string
}

func (o codeSessions) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s := &session.Session{ID: "s1", UserID: onbUserID, Username: "bob", Role: o.role, CSRFToken: "csrf-bob", AuthMethod: o.method}
		next.ServeHTTP(w, r.WithContext(session.WithSession(r.Context(), s)))
	})
}

func sampleCodes() ops.InvitationCodeListResult {
	hour := ops.Timestamp(onbNow.Add(3600e9))
	return ops.InvitationCodeListResult{Invitations: []ops.InvitationCodeInfo{
		{ID: codeUnused, PairingID: "ABCD", Label: "build-1", WorkerName: "build-1", Creator: onbUserID, State: ops.InvitationActive,
			Kind: ops.KindPrivate, MaxUses: 1, CreatedAt: onbTime, ExpiresAt: &hour},
		{ID: codePartly, PairingID: "WXYZ", Label: "fleet", Creator: onbUserID, State: ops.InvitationActive,
			Kind: ops.KindInfrastructure, MaxUses: 3, Uses: 1, CreatedAt: onbTime, ApproveAtOnce: true},
		{ID: codeUsed, PairingID: "QRST", Creator: onbUserID, State: ops.InvitationUsed, Kind: ops.KindPrivate, MaxUses: 1, Uses: 1, CreatedAt: onbTime, ExpiresAt: &hour},
		{ID: codeRevoked, PairingID: "JKLM", Creator: onbUserID, State: ops.InvitationRevoked, Kind: ops.KindPrivate, MaxUses: 1, CreatedAt: onbTime, ExpiresAt: &hour},
	}}
}

// The Add worker page offers the code form with its fields by role and the
// one-time key form for small devices; no join token form, no invitation key
// form (W1) and, since epic E6, no pairing code form (W12).
func TestWebInvitationCodeFormsByRole(t *testing.T) {
	withCodes(t)
	connect(t, newFakeOps())
	user := mainOf(t, onbGet(t, onbUser(t), pathAddWorker).Body.String())
	mustHave(t, user, "data-code-panel", `hx-post="/workers/add/code"`, `name="validity"`,
		`<option value="1h" selected>1 hour</option>`, `<option value="1w">1 week</option>`, "(at most 1 week)",
		`name="max_uses" value="1" min="1" max="100"`,
		"data-small-device-key", `hx-post="/workers/add/key"`, "One-time key for a small device (ESP32, OpenWrt)", `name="ttl"`)
	mustNotHave(t, user, `value="unlimited"`, `name="validity_other"`, `name="kind"`, `name="approve_at_once"`,
		"data-join-panel", "/workers/add/join", "Join token", "invite-method", "Create an invitation key", "Reusable", "mnj1-", "mnk_",
		`hx-post="/workers/add"`, `name="code"`)

	admin := mainOf(t, onbGet(t, onbAdmin(t), pathAddWorker).Body.String())
	mustHave(t, admin, `<option value="unlimited">Unlimited</option>`, `name="validity_other"`, `max="1000000"`,
		`<select id="code-kind" name="kind">`, `<select id="key-kind" name="kind">`,
		`<input type="checkbox" id="code-approve" name="approve_at_once" value="1" aria-describedby="code-approve-help">`)
	mustNotHave(t, admin, "(at most 1 week)", "data-join-panel", "Reusable")
}

// A new code is shown once, with the one line that holds it and the hosted
// installer commands that pass it on (W1, W3, G8).
func TestWebInvitationCodeCreateShowsTheCodeAndTheCommandOnce(t *testing.T) {
	withCodes(t)
	hour := ops.Timestamp(onbNow.Add(3600e9))
	f := newFakeOps().on(ops.OpInvitationCreate, func(a map[string]any) (any, error) {
		code := codeShort
		if a["max_uses"] != float64(1) {
			code = codeLong
		}
		return ops.InvitationCodeCreateResult{ID: codeUnused, PairingID: code[3:7], Code: code, ExpiresAt: &hour, Kind: ops.KindPrivate,
			MaxUses: int(a["max_uses"].(float64)), Command: "minion worker up --server " + codeHub + " --code " + code}, nil
	}).reply(ops.OpInvitationList, sampleCodes())
	connect(t, f)
	withKeys(t, &recordingKeys{})
	s := onbUser(t)
	rec := onbPost(t, s, pathAddWorkerCode, url.Values{"name": {" build-1 "}, "validity": {"4h"}, "max_uses": {"1"}})
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("POST = %d %v\n%s", rec.Code, rec.Header(), rec.Body)
	}
	c := f.called(ops.OpInvitationCreate)
	if len(c) != 1 || c[0].Args["label"] != "build-1" || c[0].Args["worker_name"] != "build-1" || c[0].Args["validity"] != "4h" ||
		c[0].Args["max_uses"] != float64(1) || c[0].Args["kind"] != nil || c[0].Args["approve_at_once"] != nil {
		t.Fatalf("create calls = %+v", c)
	}
	body := rec.Body.String()
	mustHave(t, body, "data-code-created", `<code class="copy-value" id="code-value-`+codeUnused+`">`+codeShort+`</code>`,
		`<pre class="copy-value" id="code-command">minion worker up --server `+codeHub+` --code `+codeShort+`</pre>`,
		"data-code-saved", "approve it right here when it appears below", "data-code-done")
	// The QR code of the code, its large view and the wait panel (v0.35.0).
	qrc, err := qr.Encode(codeHub + "/join#code=" + codeShort)
	if err != nil {
		t.Fatal(err)
	}
	svg := qrc.SVG("QR code of the invitation code H7Q4: scan it with the Minion app")
	if n := strings.Count(body, svg); n != 2 {
		t.Errorf("the QR code of %s/join#code=%s is in the answer %d times, want 2 (small and large)", codeHub, codeShort, n)
	}
	mustHave(t, body, `data-invite-qr="`+codeUnused+`"`, `data-qr-open="qr-dialog-`+codeUnused+`"`,
		`<dialog class="qr-dialog" id="qr-dialog-`+codeUnused+`"`, `data-invite-wait="`+codeUnused+`"`,
		`data-poll hx-get="/invitations/`+codeUnused+`/devices" hx-trigger="invite-poll queue:none" hx-target="this" hx-swap="outerHTML"`,
		`id="invite-result-`+codeUnused+`"`, "Waiting for a device to use this code")
	mustNotHave(t, body, "<script", "style=")
	// Nothing of the answer is inside the create form: no form is nested.
	if strings.Count(body, "<form") != strings.Count(body, "</form>") {
		t.Error("unbalanced forms in the answer")
	}
	p := pres(body)
	for id, want := range map[string]string{
		"code-oneliner":        "sh -s -- --server " + codeHub + " --code " + codeShort + " --name build-1 --accept-usage",
		"code-masked":          "sh -s -- --server " + codeHub + " --name build-1 --accept-usage",
		"code-service-install": "sh -s -- --server " + codeHub + " --code " + codeShort + " --service --name build-1 --accept-usage",
		"code-root-install":    "sh -s -- --server " + codeHub + " --code " + codeShort + " --root --name build-1 --accept-usage",
	} {
		if !strings.Contains(p[id], want) || !strings.Contains(p[id], "MINION_VERSION=v0.27.0 ") {
			t.Errorf("%s = %q, want %q", id, p[id], want)
		}
	}
	mustNotHave(t, p["code-masked"], codeShort)
	// No join token, no invitation key and no MINION_JOIN anywhere.
	mustNotHave(t, body, "MINION_JOIN", "--join", "mnj1-", "mnk_", "--invite-key")
	// Never again: not on the Add worker page, not on the Invitations page.
	mustNotHave(t, onbGet(t, s, pathAddWorker).Body.String(), codeShort)
	mustNotHave(t, onbGet(t, s, pathInvitations).Body.String(), codeShort, "9XTB")

	// A code for several machines has the long form.
	rec = onbPost(t, s, pathAddWorkerCode, url.Values{"max_uses": {"3"}})
	mustHave(t, rec.Body.String(), `">`+codeLong+`</code>`, "It is for 3 machines")
}

// An admin's choices reach the operation; the Hub decides who may make them.
// Bad input is refused before anything is made.
func TestWebInvitationCodeCreateChoicesAndRefusals(t *testing.T) {
	withCodes(t)
	f := newFakeOps().on(ops.OpInvitationCreate, func(a map[string]any) (any, error) {
		if a["kind"] == ops.KindInfrastructure && a["validity"] == "90d" {
			return ops.InvitationCodeCreateResult{ID: codeUnused, PairingID: "ABCD", Code: codeShort, Kind: ops.KindInfrastructure, MaxUses: 1,
				ApproveAtOnce: true, Command: "minion worker up --server " + codeHub + " --code " + codeShort}, nil
		}
		return nil, &OpError{Status: 403, Code: "forbidden", Message: "only an admin can choose unlimited"}
	})
	connect(t, f)
	admin := onbAdmin(t)
	rec := onbPost(t, admin, pathAddWorkerCode, url.Values{"validity": {"1h"}, "validity_other": {"90d"}, "kind": {"infrastructure"}, "approve_at_once": {"1"}})
	mustHave(t, rec.Body.String(), "data-code-created", "kind infrastructure", "valid until: never (unlimited)", "approved at once")
	c := f.called(ops.OpInvitationCreate)
	if len(c) != 1 || c[0].Args["validity"] != "90d" || c[0].Args["kind"] != "infrastructure" || c[0].Args["approve_at_once"] != true {
		t.Fatalf("create calls = %+v", c)
	}
	user := onbUser(t)
	mustHave(t, onbPost(t, user, pathAddWorkerCode, url.Values{"validity": {"unlimited"}}).Body.String(), "only an admin can choose unlimited")
	n := len(f.called(ops.OpInvitationCreate))
	mustHave(t, onbPost(t, user, pathAddWorkerCode, url.Values{"name": {"two words"}}).Body.String(), "without spaces or colons")
	mustHave(t, onbPost(t, user, pathAddWorkerCode, url.Values{"max_uses": {"many"}}).Body.String(), "whole number from 1")
	mustHave(t, onbPost(t, user, pathAddWorkerCode, url.Values{"max_uses": {"0"}}).Body.String(), "whole number from 1")
	SetPublicURL(func(*http.Request) string { return placeholderHub })
	mustHave(t, onbPost(t, user, pathAddWorkerCode, url.Values{}).Body.String(), "Set MINION_PUBLIC_URL")
	if got := len(f.called(ops.OpInvitationCreate)); got != n {
		t.Errorf("refused input made %d codes", got-n)
	}
}

// The one-time key for a small device is made with the key service as the
// signed-in user and shown once, with no command (Q1, G8).
func TestWebInvitationCodeSmallDeviceKey(t *testing.T) {
	withCodes(t)
	connect(t, newFakeOps())
	keys := &recordingKeys{}
	withKeys(t, keys)
	rec := onbPost(t, onbUser(t), pathAddWorkerKey, url.Values{"name": {"esp-1"}, "ttl": {"4h"}})
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("POST = %d\n%s", rec.Code, rec.Body)
	}
	if len(keys.args) != 1 || keys.args[0].Mode != ops.InvitationOneTime || keys.args[0].TTL != "4h" || keys.args[0].Name != "esp-1" ||
		keys.args[0].WorkerName != "esp-1" || keys.args[0].Kind != "" {
		t.Fatalf("create args = %+v", keys.args)
	}
	if c := keys.callers[0]; c.UserID != onbUserID || c.Actor != onbUserID || c.ActingAs != "" || c.Admin {
		t.Errorf("caller = %+v", c)
	}
	body := rec.Body.String()
	mustHave(t, body, "data-small-key-created", `>`+sampleKey+`</textarea>`, "shown only once", "/workers/esphome")
	mustNotHave(t, body, "worker up", "--invite-key", "MINION_JOIN", "mnj1-", "<pre")
	// An admin may choose the kind; the service decides it.
	onbPost(t, onbAdmin(t), pathAddWorkerKey, url.Values{"kind": {"infrastructure"}})
	if len(keys.callers) != 2 || !keys.callers[1].Admin || keys.args[1].Kind != "infrastructure" || keys.args[1].TTL != ops.TTL1h {
		t.Errorf("admin call = %+v %+v", keys.callers, keys.args)
	}
	// Without the key service nothing is made.
	SetOneTimeKeys(nil)
	mustHave(t, onbPost(t, onbUser(t), pathAddWorkerKey, url.Values{}).Body.String(), "cannot make invitation keys")
}

// The Invitations page lists the codes by pairing id, never the code, with
// revoke for a live code and Show code for an unused one; a second table
// lists the keys with revoke; nothing makes a key there (W2).
func TestWebInvitationCodeInvitationsPage(t *testing.T) {
	withCodes(t)
	f := newFakeOps().reply(ops.OpInvitationList, sampleCodes())
	connect(t, f)
	keys := &recordingKeys{}
	withKeys(t, keys)
	if _, err := keys.memInvites.Create(context.Background(), workers.InvitationCaller{UserID: onbUserID, Actor: onbUserID},
		ops.InvitationCreateArgs{Mode: ops.InvitationOneTime, TTL: ops.TTL1h, Name: "esp-1"}); err != nil {
		t.Fatal(err)
	}
	body := mainOf(t, onbGet(t, onbUser(t), pathInvitations).Body.String())
	mustHave(t, body, "<h1>Invitations</h1>", "Your invitation codes", `<code class="nowrap">ABCD</code> <span class="nowrap">build-1</span>`,
		`<code class="nowrap">WXYZ</code> <span class="nowrap">fleet</span>`, `<td class="nowrap">0 of 1</td>`, `<td class="nowrap">1 of 3</td>`, "<td>unlimited</td>", "<td>yes</td>", "data-key-list", "esp-1")
	if n := strings.Count(body, "data-reveal-password"); n != 1 || !strings.Contains(body, `hx-post="/invitations/`+codeUnused+`/reveal"`) {
		t.Errorf("Show code forms = %d, want 1 for the unused code", n)
	}
	for _, id := range []string{codeUnused, codePartly} {
		mustHave(t, body, `hx-post="/invitations/`+id+`/revoke"`)
	}
	for _, id := range []string{codeUsed, codeRevoked} {
		mustNotHave(t, body, `/invitations/`+id+`/revoke"`, `/invitations/`+id+`/reveal"`)
	}
	if n := strings.Count(body, `hx-post="/invitations/keys/`); n != 1 {
		t.Errorf("key revoke forms = %d, want 1", n)
	}
	mustNotHave(t, body, codeShort, "MN-", `hx-post="/invitations" `, `hx-post="/invitations"`, "Created by", "data-reveal-start")
	if c := f.called(ops.OpInvitationList); len(c) != 1 || len(c[0].Args) != 0 {
		t.Errorf("list calls = %+v", c)
	}
	// An admin sees who made each code; nothing makes a key on this page.
	mustHave(t, onbGet(t, onbAdmin(t), pathInvitations).Body.String(), "Invitation codes of every user", "Created by")
	if rec := onbPost(t, onbUser(t), pathInvitations, url.Values{"mode": {"one_time"}}); rec.Code != http.StatusNotFound {
		t.Errorf("POST %s = %d, want 404", pathInvitations, rec.Code)
	}
}

// "Show code" asks for the credential every time: the password goes with
// each call and the code is shown only in the answer to a call whose check
// passed; a session of an identity provider is sent through it (H24, W2, G8).
func TestWebInvitationCodeShowCodeAsksEveryTime(t *testing.T) {
	withCodes(t)
	f := newFakeOps().on(ops.OpInvitationReveal, func(a map[string]any) (any, error) {
		switch a["password"] {
		case nil:
			return nil, &OpError{Status: 401, Code: "reauth_required", Message: "Enter your password to show this code."}
		case "right":
			return ops.InvitationRevealResult{Code: codeShort}, nil
		}
		return nil, &OpError{Status: 401, Code: "reauth_required", Message: "The password was not accepted."}
	}).reply(ops.OpInvitationList, sampleCodes())
	connect(t, f)
	s := onbUser(t)
	path := pathInvitations + "/" + codeUnused + "/reveal"
	for i, step := range []struct{ password, want, not string }{
		{"", "Enter your password to show this code.", codeShort},
		{"wrong", "The password was not accepted.", codeShort},
		{"right", codeShort, "right"},
		{"", "Enter your password to show this code.", codeShort},
	} {
		form := url.Values{}
		if step.password != "" {
			form.Set("password", step.password)
		}
		rec := onbPost(t, s, path, form)
		body := rec.Body.String()
		mustHave(t, body, step.want)
		mustNotHave(t, body, step.not)
		if c := f.called(ops.OpInvitationReveal); len(c) != i+1 || c[i].Args["id"] != codeUnused {
			t.Fatalf("reveal calls = %+v", c)
		}
		if step.password == "right" {
			mustHave(t, body, "data-code-revealed", "minion worker up --server "+codeHub+" --code "+codeShort)
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
			}
		}
	}
	// A session of an identity provider gets the sign-in there instead of a
	// password field.
	oidcSrv := onbServer(t, codeSessions{role: authz.RoleUser, method: session.AuthMethodOIDCPrefix + "idp"})
	body := mainOf(t, onbGet(t, oidcSrv, pathInvitations).Body.String())
	mustHave(t, body, `data-reveal-start="/auth/reauth/oidc?purpose=reveal&amp;invitation_id=`+codeUnused+`"`, `data-reveal-result="reveal-`+codeUnused+`"`)
	mustNotHave(t, body, `type="password"`, "data-reveal-password")
	// An admin acting as another user is not offered Show code: only a
	// session acting as itself may run invitation_reveal.
	actAs := onbServer(t, onbSessions{role: authz.RoleAdmin, target: "carol"})
	actBody := mainOf(t, onbGet(t, actAs, pathInvitations).Body.String())
	mustHave(t, actBody, "data-code-list", `hx-post="/invitations/`+codeUnused+`/revoke"`)
	mustNotHave(t, actBody, "data-reveal-password", "data-reveal-start", "/reveal\"")
	// The page script starts that sign-in with the CSRF header.
	mustHave(t, onbGet(t, s, pathOnboardingJ).Body.String(), "data-reveal-start", "X-Minion-CSRF", "redirect_url")
}

// Revoking a code is invitation_revoke; revoking a key is the key service.
func TestWebInvitationCodeRevoke(t *testing.T) {
	withCodes(t)
	f := newFakeOps().reply(ops.OpInvitationRevoke, delivered)
	connect(t, f)
	keys := &recordingKeys{}
	withKeys(t, keys)
	s := onbUser(t)
	rec := onbPost(t, s, pathInvitations+"/"+codeUnused+"/revoke", url.Values{})
	if fl := flashesOf(rec); rec.Header().Get("HX-Refresh") != "true" || len(fl) != 1 || !strings.Contains(fl[0].Text, "The invitation is revoked") {
		t.Fatalf("code revoke = %d %v", rec.Code, fl)
	}
	if c := f.called(ops.OpInvitationRevoke); len(c) != 1 || c[0].Args["id"] != codeUnused {
		t.Errorf("revoke calls = %+v", c)
	}
	res, err := keys.memInvites.Create(context.Background(), workers.InvitationCaller{UserID: onbUserID, Actor: onbUserID},
		ops.InvitationCreateArgs{Mode: ops.InvitationOneTime, TTL: ops.TTL1h})
	if err != nil {
		t.Fatal(err)
	}
	rec = onbPost(t, s, pathInvitations+"/keys/"+res.ID+"/revoke", url.Values{})
	if fl := flashesOf(rec); rec.Header().Get("HX-Refresh") != "true" || len(fl) != 1 || !strings.Contains(fl[0].Text, "key is revoked") {
		t.Fatalf("key revoke = %d %v", rec.Code, fl)
	}
	if keys.list[0].Status != ops.InvitationRevoked {
		t.Errorf("key = %+v", keys.list[0])
	}
	mustHave(t, onbPost(t, s, pathInvitations+"/keys/not-an-id/revoke", url.Values{}).Body.String(), "not an invitation key")
}

// No join token is made: the post of the join command is gone, and neither
// the Add worker page nor the Invitations page makes a key form.
func TestWebInvitationCodeNoJoinRoute(t *testing.T) {
	withCodes(t)
	f := newFakeOps()
	connect(t, f)
	withKeys(t, &recordingKeys{})
	s := onbUser(t)
	if rec := onbPost(t, s, pathAddWorker+"/join", url.Values{}); rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "mnj1-") {
		t.Errorf("join = %d %s", rec.Code, rec.Body)
	}
	if c := f.called(ops.OpInvitationCreate); len(c) != 0 {
		t.Errorf("create calls = %+v", c)
	}
}

// The Worker page says that the invitation code approved the Worker at once
// (W8).
func TestWebInvitationCodeApprovedAtOnceOnTheWorkerPage(t *testing.T) {
	// The snapshot carries it from workers_list.
	api := &fakeAPI{workers: ops.WorkersListResult{Workers: []ops.WorkerInfo{
		{ID: "w1", Name: "laptop", Kind: ops.WorkerKindPrivate, ApprovedAtOnce: true}, {ID: "w2", Name: "buildbox", Kind: ops.WorkerKindPrivate},
	}}, sessions: `{"sessions":[]}`}
	d, err := NewHandlerSource(NewHandlerCaller(api.handler())).Snapshot(sourceRequest(t), false)
	if err != nil || len(d.Workers) != 2 || !d.Workers[0].ApprovedAtOnce || d.Workers[1].ApprovedAtOnce {
		t.Fatalf("workers = %+v, %v", d.Workers, err)
	}
	// The Worker page shows it.
	atOnce := wPrivate
	atOnce.ApprovedAtOnce = true
	mine := Dashboard{Workers: []WorkerRow{atOnce}, Sessions: snapMine.Sessions}
	s, _ := workerPageServer(t, mine, snapAll, wAliceInfo, wBobInfo)
	mustHave(t, get(t, s, "/workers/w1", "X-Test-Session", "alice:user").Body.String(),
		`<dt>Approval</dt><dd data-approved-at-once>approved at once by its invitation code</dd>`)
	s, _ = workerPageServer(t, snapMine, snapAll, wAliceInfo, wBobInfo)
	mustNotHave(t, get(t, s, "/workers/w1", "X-Test-Session", "alice:user").Body.String(), "data-approved-at-once")
}
