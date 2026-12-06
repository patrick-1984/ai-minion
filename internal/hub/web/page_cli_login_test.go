package web

// Tests of the page of a command line sign-in (epic E8, W13) and of the mark
// of login keys on the API keys page.

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

const cliID = "0190a1b2-c3d4-7e5f-8a6b-0000000000c1"

// fakeCLILogins is a CLI sign-in that waits on the page with the code
// 7K3Q-9FXT and records the answers.
type fakeCLILogins struct {
	mu        sync.Mutex
	waiting   bool
	confirmed []api.CLIUser
	declined  int
	limited   bool
}

func (f *fakeCLILogins) Waiting(id string) (string, string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return "laptop <b>", "192.0.2.10", f.waiting && id == cliID
}

func (f *fakeCLILogins) Confirm(_ *http.Request, id, code string, u api.CLIUser) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case f.limited:
		return &api.Error{Code: proto.CodeRateLimited}
	case !f.waiting || id != cliID:
		return api.ErrCLISignInGone
	case code != "7K3Q-9FXT":
		return api.ErrCLICodeWrong
	}
	f.waiting = false
	f.confirmed = append(f.confirmed, u)
	return nil
}

func (f *fakeCLILogins) Decline(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.waiting || id != cliID {
		return api.ErrCLISignInGone
	}
	f.waiting = false
	f.declined++
	return nil
}

// cliLoginServer connects the page to logins and returns a server whose
// registry has the page.
func cliLoginServer(t *testing.T, logins *fakeCLILogins) *Server {
	t.Helper()
	t.Cleanup(SetCLILoginPages(&CLILoginPages{Logins: logins}))
	reg := NewRegistry()
	registerCLILoginPage(reg)
	return newServer(t, reg)
}

// The page needs a Hub session; it shows the device label and the source
// address of the waiting command line, the code field and both answers, and
// signs the command line in as the user of the session.
func TestCLISignInPageConfirm(t *testing.T) {
	logins := &fakeCLILogins{waiting: true}
	srv := cliLoginServer(t, logins)
	path := api.CLILoginPagePath(cliID)

	rec := get(t, srv, path)
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login?next=") {
		t.Fatalf("GET without a session = %d %v", rec.Code, rec.Header())
	}
	rec = get(t, srv, path, "X-Test-Session", userHeader)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d", rec.Code)
	}
	body := mainOf(t, rec.Body.String())
	mustHave(t, body, "data-cli-login", "laptop &lt;b&gt;", "192.0.2.10", "<strong>bob</strong>", `name="code"`,
		`hx-post="`+path+`/confirm"`, `hx-post="`+path+`/decline"`, "Sign in this command line", "Not mine")

	rec = post(t, srv, path+"/confirm", userHeader, url.Values{"code": {"0000-0000"}})
	mustHave(t, rec.Body.String(), "does not match")
	if rec.Header().Get("HX-Retarget") != "" || len(logins.confirmed) != 0 {
		t.Fatalf("a wrong code answered %v, confirmed %+v", rec.Header(), logins.confirmed)
	}
	rec = post(t, srv, path+"/confirm", userHeader, url.Values{"code": {"7K3Q-9FXT"}})
	if rec.Header().Get("HX-Retarget") != "#cli-login-answer" {
		t.Fatalf("confirm = %d %v", rec.Code, rec.Header())
	}
	mustHave(t, rec.Body.String(), "data-cli-login-answered", "Signed in.")
	if len(logins.confirmed) != 1 || logins.confirmed[0].ID != "u-bob" || logins.confirmed[0].Username != "bob" {
		t.Fatalf("confirmed = %+v", logins.confirmed)
	}
	// The sign-in no longer waits: the page says so.
	rec = get(t, srv, path, "X-Test-Session", userHeader)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no longer waits") {
		t.Errorf("GET after the sign-in = %d", rec.Code)
	}
	mustHave(t, post(t, srv, path+"/confirm", userHeader, url.Values{"code": {"7K3Q-9FXT"}}).Body.String(), "no longer waits")
	logins.limited = true
	mustHave(t, post(t, srv, path+"/confirm", userHeader, url.Values{"code": {"7K3Q-9FXT"}}).Body.String(), "Too many attempts")
}

// "Not mine" ends the sign-in; an admin acting as another user signs no
// command line in; without the CLI sign-in of the Hub module the page is not
// found.
func TestCLISignInPageDeclineAndRefusals(t *testing.T) {
	logins := &fakeCLILogins{waiting: true}
	srv := cliLoginServer(t, logins)
	path := api.CLILoginPagePath(cliID)

	actAs := adminHeader + ":actas-bob"
	if rec := get(t, srv, path, "X-Test-Session", actAs); rec.Code != http.StatusForbidden {
		t.Errorf("GET while acting as another user = %d", rec.Code)
	}
	mustHave(t, post(t, srv, path+"/confirm", actAs, url.Values{"code": {"7K3Q-9FXT"}}).Body.String(), "Stop acting as another user")
	if len(logins.confirmed) != 0 {
		t.Fatal("a command line was signed in while acting as another user")
	}

	rec := post(t, srv, path+"/decline", userHeader, url.Values{})
	if rec.Header().Get("HX-Retarget") != "#cli-login-answer" || logins.declined != 1 {
		t.Fatalf("decline = %v, declined %d", rec.Header(), logins.declined)
	}
	mustHave(t, rec.Body.String(), "declined")
	mustHave(t, post(t, srv, path+"/decline", userHeader, url.Values{}).Body.String(), "no longer waits")

	if rec := get(t, srv, pathCLILogin+"/not-an-id", "X-Test-Session", userHeader); rec.Code != http.StatusNotFound {
		t.Errorf("GET of a malformed id = %d", rec.Code)
	}
	SetCLILoginPages(nil)
	if rec := get(t, srv, path, "X-Test-Session", userHeader); rec.Code != http.StatusNotFound {
		t.Errorf("GET without the CLI sign-in = %d", rec.Code)
	}
}

// The Hub serves the page only once the build switch of epic E8 is on.
func TestCLISignInPageBuildSwitch(t *testing.T) {
	DefaultRegistry.mu.Lock()
	served := DefaultRegistry.hasPattern("GET " + pathCLILogin + "/{id}")
	DefaultRegistry.mu.Unlock()
	if served != proto.CLILoginEnabled {
		t.Errorf("switch %v: the page /login/cli/{id} is served: %v", proto.CLILoginEnabled, served)
	}
}

// The API keys page marks a login key with the label of its device instead
// of the scope; it is revoked like any key.
func TestLoginKeyOnTheAPIKeysPage(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	login := ops.APIKeyInfo{ID: "k1", Name: "laptop", Hint: "abcdefgh", OwnerID: "u-bob",
		Resources: []ops.KeyResource{{Kind: ops.KeyResourceEverything}}, Actions: []ops.Action{ops.ActionManage, ops.ActionRead},
		CreatedAt: ops.Timestamp(now), Origin: ops.APIKeyOriginLogin, DeviceLabel: "laptop"}
	row := apiKeyRow(login, "u-bob", nil, now)
	if !strings.Contains(row.Scope, "command line on laptop") || strings.Contains(row.Scope, "everything") ||
		row.Expires != "never" || !row.CanRevoke {
		t.Errorf("login key row = %+v", row)
	}
	plain := login
	plain.Origin, plain.DeviceLabel = "", ""
	if row := apiKeyRow(plain, "u-bob", nil, now); !strings.HasPrefix(row.Scope, "everything") {
		t.Errorf("key of a person = %+v", row)
	}
}
