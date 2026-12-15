package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/qr"
)

// Scan to join (v0.35.0): the QR code of a code, the wait panel of its
// devices and the posts of the panel.

func TestJoinQRText(t *testing.T) {
	if got := joinQRText("https://hub.example.com:8443", "MN-H7Q4-9XTB"); got != "https://hub.example.com:8443/join#code=MN-H7Q4-9XTB" {
		t.Errorf("text = %q", got)
	}
	if got := joinQRText("https://example.com/minion/", "MN-H7Q4-9XTB-ABCD"); got != "https://example.com/minion/join#code=MN-H7Q4-9XTB-ABCD" {
		t.Errorf("text below a path = %q", got)
	}
	for _, tc := range [][2]string{{"", "MN-H7Q4-9XTB"}, {"https://hub.example", ""}, {"https://" + strings.Repeat("a", 500) + ".example", "MN-H7Q4-9XTB"}} {
		if got := joinQRText(tc[0], tc[1]); got != "" {
			t.Errorf("joinQRText(%q, %q) = %q, want none", tc[0], tc[1], got)
		}
	}
	if newInviteQR("", codeUnused, "H7Q4", codeShort, false) != nil || newInviteQR(codeHub, "not-an-id", "H7Q4", codeShort, false) != nil {
		t.Error("a QR block without an address or with a bad id")
	}
}

// devicesFixture answers invitation_list with the sample codes and
// workers_list with ws.
func devicesFixture(t *testing.T, ws ...ops.WorkerInfo) *fakeOps {
	t.Helper()
	withCodes(t)
	f := newFakeOps().reply(ops.OpInvitationList, sampleCodes()).reply(ops.OpWorkersList, ops.WorkersListResult{Workers: ws}).
		reply(ops.OpWorkerApprove, delivered).reply(ops.OpWorkerRemove, delivered)
	connect(t, f)
	return f
}

func enrolledAt(minutes int) *ops.Timestamp {
	ts := ops.Timestamp(onbNow.Add(time.Duration(minutes) * time.Minute))
	return &ts
}

const (
	devA = "0190a1b2-c3d4-7e5f-8a6b-0000000000e1"
	devB = "0190a1b2-c3d4-7e5f-8a6b-0000000000e2"
	devC = "0190a1b2-c3d4-7e5f-8a6b-0000000000e3"
)

func TestInvitationDevicesPanel(t *testing.T) {
	t.Run("waiting", func(t *testing.T) {
		devicesFixture(t)
		rec := onbGet(t, onbUser(t), invitationDevicesPath(codeUnused))
		body := rec.Body.String()
		if rec.Code != 200 {
			t.Fatalf("GET = %d %s", rec.Code, body)
		}
		mustHave(t, body, `data-invite-wait="`+codeUnused+`" data-devices=""`, "data-poll", `hx-get="/invitations/`+codeUnused+`/devices?v=`,
			`hx-trigger="invite-poll queue:none" hx-target="this" hx-swap="outerHTML"`, "Waiting for a device to use this code")
		mustNotHave(t, body, "data-ended", "data-at-once", "Approve")
	})
	t.Run("pending, approved, approved at once, in the order they enrolled", func(t *testing.T) {
		fp := "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567ABCDEFGHIJKLMNOPQRST"
		f := devicesFixture(t,
			ops.WorkerInfo{ID: devB, Name: "pixel-8", OwnerID: onbUserID, Pending: true, Fingerprint: fp, FingerprintWords: "orbit-canvas-tiger-melody-rapid-salt",
				EnrollAddr: "192.0.2.44", OS: "android", Arch: "arm64", InvitationID: codePartly, EnrolledAt: enrolledAt(5)},
			ops.WorkerInfo{ID: devA, Name: "tablet", OwnerID: onbUserID, ApprovedAtOnce: true, InvitationID: codePartly, EnrolledAt: enrolledAt(1)},
			ops.WorkerInfo{ID: devC, Name: "other", OwnerID: onbUserID, Pending: true, InvitationID: codeUnused, EnrolledAt: enrolledAt(2)},
			ops.WorkerInfo{ID: onbWorkerID, Name: "old", OwnerID: onbUserID},
		)
		body := onbGet(t, onbUser(t), invitationDevicesPath(codePartly)).Body.String()
		mustHave(t, body, `data-devices="`+devA+` `+devB+`"`, "data-at-once", "data-poll", "Approve this device",
			"Compare all six words", `<span class="fp-words">orbit-canvas-tiger-melody-rapid-salt</span>`, "android/arm64", "<code>192.0.2.44</code>",
			`hx-post="/invitations/`+codePartly+`/devices/`+devB+`/approve" hx-target="#invite-result-`+codePartly+`"`,
			`<input type="hidden" name="fingerprint" value="`+fp+`">`, "<span>Approve</span><span class=\"sr-only\"> pixel-8</span>",
			`hx-post="/invitations/`+codePartly+`/devices/`+devB+`/reject"`, `hx-confirm="Reject pixel-8?`,
			"Joined, approved at once by this invitation.", `href="/workers/`+devA+`"`,
			"Waiting for another device to use this code… 2 of 3 uses left.")
		// The other invitation's device and the Worker of no invitation are not listed.
		mustNotHave(t, body, devC, onbWorkerID, "data-ended")
		// The device that enrolled first comes first: a new one is appended.
		if strings.Index(body, devA) > strings.Index(body, devB) {
			t.Error("the devices are not in the order they enrolled")
		}
		// A user reads their own Workers.
		if c := f.called(ops.OpWorkersList); len(c) != 1 || c[0].Args["all"] != nil {
			t.Errorf("workers_list calls = %+v", c)
		}
	})
	t.Run("ended", func(t *testing.T) {
		devicesFixture(t, ops.WorkerInfo{ID: devA, Name: "box", OwnerID: onbUserID, InvitationID: codeUsed})
		body := onbGet(t, onbUser(t), invitationDevicesPath(codeUsed)).Body.String()
		mustHave(t, body, "data-ended", "This code is used up.", `<a href="/workers/add">Create a new code</a>`, "Approved. It receives operations")
		mustNotHave(t, body, "data-poll", "hx-get", "Waiting for")
		body = onbGet(t, onbUser(t), invitationDevicesPath(codeRevoked)).Body.String()
		mustHave(t, body, "data-ended", "This code was revoked.")
		body = onbGet(t, onbUser(t), invitationDevicesPath("0190a1b2-c3d4-7e5f-8a6b-0000000000ff")).Body.String()
		mustHave(t, body, "data-ended", "This invitation is no longer listed.")
		mustNotHave(t, body, "data-poll")
	})
	t.Run("a used-up code with a pending device still polls", func(t *testing.T) {
		devicesFixture(t, ops.WorkerInfo{ID: devA, Name: "box", OwnerID: onbUserID, Pending: true, InvitationID: codeUsed})
		body := onbGet(t, onbUser(t), invitationDevicesPath(codeUsed)).Body.String()
		// The QR code is marked as used (data-ended) while the panel still polls for the approval.
		mustHave(t, body, "data-ended data-poll", "Approve this device", "This code is used up.")
	})
	t.Run("unchanged is 204", func(t *testing.T) {
		devicesFixture(t)
		s := onbUser(t)
		body := onbGet(t, s, invitationDevicesPath(codeUnused)).Body.String()
		v := regexp.MustCompile(`devices\?v=([0-9a-f]{16})"`).FindStringSubmatch(body)
		if v == nil {
			t.Fatalf("no version in %s", body)
		}
		rec := onbGet(t, s, invitationDevicesPath(codeUnused)+"?v="+v[1])
		if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
			t.Errorf("unchanged = %d %q", rec.Code, rec.Body)
		}
		if rec := onbGet(t, s, invitationDevicesPath(codeUnused)+"?v=0000000000000000"); rec.Code != 200 {
			t.Errorf("changed = %d", rec.Code)
		}
	})
	t.Run("an admin reads every user's Workers, also for their own code", func(t *testing.T) {
		// A device of the admin's code that was reassigned to another owner stays in the panel.
		withCodes(t)
		f := newFakeOps().reply(ops.OpInvitationList, sampleCodes()).reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{
			{ID: devA, Name: "fleet-1", OwnerID: adminUserID, Pending: true, InvitationID: codeUnused}}})
		connect(t, f)
		body := onbGet(t, onbAdmin(t), invitationDevicesPath(codeUnused)).Body.String()
		if c := f.called(ops.OpWorkersList); len(c) != 1 || c[0].Args["all"] != true {
			t.Errorf("workers_list calls = %+v", c)
		}
		mustHave(t, body, "fleet-1", "Approve this device")
	})
	t.Run("a failed read keeps the panel", func(t *testing.T) {
		withCodes(t)
		connect(t, newFakeOps())
		if rec := onbGet(t, onbUser(t), invitationDevicesPath(codeUnused)); rec.Code < 400 {
			t.Errorf("failed read = %d, want an error status that htmx does not swap", rec.Code)
		}
		if rec := onbGet(t, onbUser(t), pathInvitations+"/x/devices"); rec.Code != http.StatusNotFound {
			t.Errorf("bad id = %d", rec.Code)
		}
	})
}

func TestInvitationDevicePosts(t *testing.T) {
	fp := "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567ABCDEFGHIJKLMNOPQRST"
	pending := ops.WorkerInfo{ID: devA, Name: "pixel-8", OwnerID: onbUserID, Pending: true, Fingerprint: fp, InvitationID: codeUnused}
	approved := ops.WorkerInfo{ID: devB, Name: "tablet", OwnerID: onbUserID, InvitationID: codeUnused}
	f := devicesFixture(t, pending, approved)
	s := onbUser(t)

	// Approve: worker_approve with the fingerprint the panel showed, answered
	// in place (no reload), and the panel is asked to poll at once.
	rec := onbPost(t, s, inviteDevicePath(codeUnused, devA, "approve"), url.Values{"fingerprint": {fp}})
	if rec.Header().Get("HX-Refresh") != "" || rec.Header().Get("HX-Trigger") != "invite-poll-now" {
		t.Errorf("approve headers = %v", rec.Header())
	}
	mustHave(t, rec.Body.String(), "pixel-8 is approved.")
	if c := f.called(ops.OpWorkerApprove); len(c) != 1 || c[0].Args["worker_id"] != devA || c[0].Args["fingerprint"] != fp {
		t.Fatalf("approve calls = %+v", c)
	}
	// An approved device is not approved again.
	mustHave(t, onbPost(t, s, inviteDevicePath(codeUnused, devB, "approve"), url.Values{"fingerprint": {fp}}).Body.String(), "tablet is already approved.")
	if n := len(f.called(ops.OpWorkerApprove)); n != 1 {
		t.Errorf("approve calls = %d", n)
	}

	// Reject removes a device that still waits, without a reload...
	rec = onbPost(t, s, inviteDevicePath(codeUnused, devA, "reject"), url.Values{})
	if rec.Header().Get("HX-Refresh") != "" {
		t.Error("reject reloads the page")
	}
	mustHave(t, rec.Body.String(), "pixel-8 is rejected and removed.")
	if c := f.called(ops.OpWorkerRemove); len(c) != 1 || c[0].Args["worker_id"] != devA || c[0].Args["only_pending"] != true {
		t.Fatalf("remove calls = %+v", c)
	}
	// ...and refuses one that was approved meanwhile.
	mustHave(t, onbPost(t, s, inviteDevicePath(codeUnused, devB, "reject"), url.Values{}).Body.String(), "was approved meanwhile")
	// A Worker of another invitation, or of none, is not a device of this one.
	mustHave(t, onbPost(t, s, inviteDevicePath(codePartly, devA, "reject"), url.Values{}).Body.String(), "not a device of this invitation")
	mustHave(t, onbPost(t, s, inviteDevicePath(codeUnused, onbWorkerID, "approve"), url.Values{}).Body.String(), "not a device of this invitation")
	if n := len(f.called(ops.OpWorkerRemove)); n != 1 {
		t.Errorf("remove calls = %d", n)
	}
	// A refusal of the Hub is shown.
	f.on(ops.OpWorkerApprove, func(map[string]any) (any, error) {
		return nil, &OpError{Status: 409, Code: "conflict", Message: "the fingerprint does not match"}
	})
	mustHave(t, onbPost(t, s, inviteDevicePath(codeUnused, devA, "approve"), url.Values{"fingerprint": {"x"}}).Body.String(), "the fingerprint does not match")
}

// Show code with a password answers in the panel above the table, with the QR
// code and the wait panel.
func TestInvitationRevealShowsTheQRCode(t *testing.T) {
	withCodes(t)
	f := newFakeOps().reply(ops.OpInvitationList, sampleCodes()).reply(ops.OpInvitationReveal, ops.InvitationRevealResult{Code: codeShort})
	connect(t, f)
	s := onbUser(t)
	page := mainOf(t, onbGet(t, s, pathInvitations).Body.String())
	mustHave(t, page, `<div id="code-revealed" class="code-revealed" aria-live="polite"></div>`, `hx-target="#code-revealed"`,
		`<div class="invite-actions">`, `hx-sync="#code-revealed:replace"`, `>Password<span class="sr-only">, to show the code of ABCD</span></label>`)
	body := onbPost(t, s, pathInvitations+"/"+codeUnused+"/reveal", url.Values{"password": {"pw"}}).Body.String()
	qrc, err := qr.Encode(codeHub + "/join#code=" + codeShort)
	if err != nil {
		t.Fatal(err)
	}
	mustHave(t, body, "<h3>Invitation H7Q4</h3>", qrc.SVG("QR code of the invitation code H7Q4: scan it with the Minion app"),
		`data-invite-wait="`+codeUnused+`"`, "minion worker up --server "+codeHub+" --code "+codeShort, `data-qr-at-once hidden`)
	// A code that approves at once warns from the start.
	body = onbPost(t, s, pathInvitations+"/"+codePartly+"/reveal", url.Values{"password": {"pw"}}).Body.String()
	mustHave(t, body, "Anyone who scans this QR code joins at once, approved.")
	mustNotHave(t, body, `data-qr-at-once hidden`)
	// Without the mode (a code the list does not show), the code without a QR code.
	f.on(ops.OpInvitationList, func(map[string]any) (any, error) { return ops.InvitationCodeListResult{}, nil })
	body = onbPost(t, s, pathInvitations+"/"+codeUnused+"/reveal", url.Values{"password": {"pw"}}).Body.String()
	mustHave(t, body, `id="revealed-code-`+codeUnused+`">`+codeShort+`</code>`)
	mustNotHave(t, body, `role="img"`, "data-invite-qr")
}

// An admin sees the creator's name, not the user id.
func TestInvitationsShowTheCreatorsName(t *testing.T) {
	withCodes(t)
	f := newFakeOps().reply(ops.OpInvitationList, sampleCodes()).
		reply(ops.OpUsersList, ops.UsersListResult{Users: []ops.UserInfo{{ID: onbUserID, Username: "bob"}}})
	connect(t, f)
	withKeys(t, &recordingKeys{})
	body := mainOf(t, onbGet(t, onbAdmin(t), pathInvitations).Body.String())
	mustHave(t, body, `title="`+onbUserID+`" tabindex="0">bob</td>`)
	mustNotHave(t, body, `tabindex="0">`+onbUserID+`</td>`)
}

// The page a camera app opens shows no code and needs no sign-in.
func TestJoinPage(t *testing.T) {
	rec := onbGet(t, onbUser(t), pathJoin)
	if rec.Code != 200 {
		t.Fatalf("GET /join = %d", rec.Code)
	}
	mustHave(t, rec.Body.String(), "Join a Minion Hub", "Scan QR code", "was not sent to the Hub")
	if !registeredPublicPage(pathJoin) {
		t.Error("/join is not public")
	}
}

func registeredPublicPage(pattern string) bool {
	DefaultRegistry.mu.Lock()
	defer DefaultRegistry.mu.Unlock()
	for _, p := range DefaultRegistry.pages {
		if p.Pattern == "GET "+pattern || p.Pattern == pattern {
			return p.Public
		}
	}
	return false
}

// The answer page of a sign-in at the identity provider gets the same QR
// block from RevealPanel.
func TestRevealPanel(t *testing.T) {
	withCodes(t)
	r := httptest.NewRequest(http.MethodGet, "https://hub.example.com:8443/auth/reauth/oidc/callback", nil)
	got := string(RevealPanel(r, codeUnused, codeShort, false))
	mustHave(t, got, `data-invite-qr="`+codeUnused+`"`, `<dialog class="qr-dialog"`, `data-invite-wait="`+codeUnused+`"`, codeShort,
		`class="icon-sprite"`, `data-qr-at-once hidden`)
	// A code that approves at once shows its warning from the start.
	atOnce := string(RevealPanel(r, codeUnused, codeShort, true))
	mustNotHave(t, atOnce, `data-qr-at-once hidden`)
	mustHave(t, atOnce, "Anyone who scans this QR code joins at once, approved.", `data-invite-wait="`+codeUnused+`" data-devices="" data-at-once`)
	if RevealPanel(r, codeUnused, "MN-H7Q4", false) != "" {
		t.Error("a panel for a bad code")
	}
}

// TestInviteWaitScript runs the scan-to-join part of /onboarding.js against a
// DOM stub (testdata/invite_wait_test.js).
func TestInviteWaitScript(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	script, err := filepath.Abs(filepath.Join("testdata", "invite_wait_test.js"))
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "onboarding.js")
	if err := os.WriteFile(src, []byte(onboardingScript), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, script, src).CombinedOutput(); err != nil {
		t.Fatalf("onboarding.js: %v\n%s", err, out)
	}
}
