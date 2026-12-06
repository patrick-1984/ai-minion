package web

// Tests of the menu "Registration requests", its badge, notice line and live
// refresh (epic E2, W4, H28; P7, P21; G8).

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// regMenu connects the registration requests, with changes as the event
// feed of the menu when it is not nil, and returns the server of a registry
// that has the menu and one other page.
func regMenu(t *testing.T, changes func(context.Context, *http.Request) (<-chan struct{}, error)) *Server {
	t.Helper()
	t.Cleanup(SetRegistrationPages(&RegistrationPages{Requests: &fakeRegRequests{waiting: map[string]string{}}, Changes: changes}))
	reg := NewRegistry()
	registerRegistrationsMenu(reg)
	if err := reg.RegisterPage(Page{Pattern: "/workers", Title: "Workers", Template: "probe.html"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.RegisterNav(NavItem{Label: "Workers", Path: "/workers"}); err != nil {
		t.Fatal(err)
	}
	return newServer(t, reg)
}

// regUsers are the Hub users an admin may choose as the owner.
var regUsers = ops.UsersListResult{Users: []ops.UserInfo{
	{ID: "u-alice", Username: "alice", Active: true}, {ID: "u-carol", Username: "carol", Active: true},
	{ID: "u-dave", Username: "dave", Active: false},
}}

// requestsOf is the list of the operation with n requests that wait, as an
// admin sees them.
func requestsOf(n int) ops.RegistrationRequestListResult {
	out := ops.RegistrationRequestListResult{Requests: []ops.RegistrationRequestInfo{}}
	for i := range n {
		q := waitingRequest(true, "").Requests[0]
		if i > 0 {
			q.ID = q.ID[:len(q.ID)-1] + string(rune('a'+i))
			q.WorkerName = regName + "-" + string(rune('a'+i))
		}
		out.Requests = append(out.Requests, q)
	}
	return out
}

// The menu lists the requests the user may decide: an admin's rows have the
// confirmation code, Approve with the owner and Reject, and refresh
// themselves; a user's rows have the field for the code and no owner.
func TestRegistrationsMenuListByRole(t *testing.T) {
	srv := regMenu(t, nil)

	t.Run("admin", func(t *testing.T) {
		connect(t, newFakeOps().reply(ops.OpRegistrationRequestList, waitingRequest(true, "")).reply(ops.OpUsersList, regUsers))
		rec := get(t, srv, pathRegistrations, "X-Test-Session", adminHeader)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET = %d", rec.Code)
		}
		body := mainOf(t, rec.Body.String())
		mustHave(t, body, regName, regSource, "linux/amd64", "alice@example.com", `<code data-confirmation-code>`+regCode+`</code>`,
			identity.Fingerprint(regFP).Words(), `<input type="hidden" name="worker_fingerprint" value="`+regFP+`">`,
			`data-key="`+regID+`"`, `hx-post="/registrations/`+regID+`/approve"`, `hx-post="/registrations/`+regID+`/reject"`,
			`<select id="reg-owner-`+regID+`" name="owner_id"`, `<option value="u-alice" selected>alice (you)</option>`,
			`<option value="u-carol">carol</option>`, `sse-swap="registration_list"`)
		mustNotHave(t, body, `name="confirmation_code"`, "dave", "nonce")

		connect(t, newFakeOps().reply(ops.OpRegistrationRequestList, waitingRequest(true, "u-carol")).reply(ops.OpUsersList, regUsers))
		body = mainOf(t, get(t, srv, pathRegistrations, "X-Test-Session", adminHeader).Body.String())
		mustHave(t, body, "Owner: <strong>carol</strong>", regCode)
		mustNotHave(t, body, `name="owner_id"`)
	})

	t.Run("user", func(t *testing.T) {
		f := newFakeOps().reply(ops.OpRegistrationRequestList, waitingRequest(false, "u-bob"))
		connect(t, f)
		body := mainOf(t, get(t, srv, pathRegistrations, "X-Test-Session", userHeader).Body.String())
		mustHave(t, body, regName, "Confirmation code shown on the client", `name="confirmation_code"`, "data-registration-approve",
			"data-registration-reject", identity.Fingerprint(regFP).Words())
		mustNotHave(t, body, regCode, "data-confirmation-code", `name="owner_id"`, "sse-swap", "nonce")
		if len(f.called(ops.OpUsersList)) != 0 {
			t.Error("a user's menu listed the users")
		}
		if c := f.called(ops.OpRegistrationRequestList); len(c) == 0 || c[0].User != "bob" {
			t.Errorf("list calls = %+v", c)
		}
	})

	t.Run("nothing waits", func(t *testing.T) {
		connect(t, newFakeOps().reply(ops.OpRegistrationRequestList, ops.RegistrationRequestListResult{}))
		body := mainOf(t, get(t, srv, pathRegistrations, "X-Test-Session", userHeader).Body.String())
		mustHave(t, body, "No registration request waits for approval.")
	})

	t.Run("not connected", func(t *testing.T) {
		connect(t, newFakeOps().reply(ops.OpRegistrationRequestList, waitingRequest(true, "")))
		SetRegistrationPages(nil)
		if rec := get(t, srv, pathRegistrations, "X-Test-Session", adminHeader); rec.Code != http.StatusNotFound {
			t.Errorf("GET = %d", rec.Code)
		}
	})
}

// The entry of the menu carries the number of requests the user may decide;
// an admin also sees the notice line on every page, and the stream that
// refreshes both (with the list on the menu). A user sees the badge only.
func TestRegistrationsMenuBadgeCount(t *testing.T) {
	srv := regMenu(t, nil)
	nav := func(body string) string {
		t.Helper()
		return between(t, body, `href="/registrations"`, `</a>`)
	}

	connect(t, newFakeOps().reply(ops.OpRegistrationRequestList, requestsOf(2)))
	body := get(t, srv, "/workers", "X-Test-Session", adminHeader).Body.String()
	mustHave(t, nav(body), `<span class="badge plain nav-badge" data-tone="warning">2<span class="sr-only"> waiting</span></span>`,
		`sse-swap="registration_badge"`)
	notice := between(t, body, `id="banner-slot"`, `id="flash-area"`)
	mustHave(t, notice, `<a href="/registrations">2 registration requests wait for approval</a>`, `sse-swap="registration_notice"`)
	mustHave(t, body, `<div class="shell" sse-connect="/live/registrations">`)
	mustHave(t, get(t, srv, pathRegistrations, "X-Test-Session", adminHeader).Body.String(),
		`<div class="shell" sse-connect="/live/registrations?list=1">`)

	connect(t, newFakeOps().reply(ops.OpRegistrationRequestList, requestsOf(1)))
	body = get(t, srv, "/workers", "X-Test-Session", adminHeader).Body.String()
	mustHave(t, body, "1 registration request waits for approval", `nav-badge" data-tone="warning">1<`)

	f := newFakeOps().reply(ops.OpRegistrationRequestList, waitingRequest(false, "u-bob"))
	connect(t, f)
	body = get(t, srv, "/workers", "X-Test-Session", userHeader).Body.String()
	mustHave(t, nav(body), `nav-badge" data-tone="warning">1<`)
	mustNotHave(t, body, "wait for approval", "waits for approval", "sse-connect", "sse-swap")
	if c := f.called(ops.OpRegistrationRequestList); len(c) != 1 || c[0].User != "bob" {
		t.Errorf("count calls = %+v", c)
	}

	// An admin acting as a user is that user here.
	connect(t, newFakeOps().reply(ops.OpRegistrationRequestList, requestsOf(1)))
	body = get(t, srv, "/workers", "X-Test-Session", adminHeader+":actas-bob").Body.String()
	mustNotHave(t, body, "waits for approval", "sse-connect")

	connect(t, newFakeOps().reply(ops.OpRegistrationRequestList, ops.RegistrationRequestListResult{}))
	body = get(t, srv, "/workers", "X-Test-Session", adminHeader).Body.String()
	mustHave(t, nav(body), `<span hidden></span>`)
	mustNotHave(t, body, "nav-badge\"", "wait for approval")

	// A failed count shows nothing; a visitor without a session is not
	// counted.
	f = newFakeOps()
	connect(t, f)
	body = get(t, srv, "/workers", "X-Test-Session", adminHeader).Body.String()
	mustNotHave(t, body, "data-registrations-badge", "data-registrations-notice", "sse-connect")
	get(t, srv, "/login")
	if n := len(f.called(ops.OpRegistrationRequestList)); n != 1 {
		t.Errorf("count calls = %d", n)
	}

	// Without the registrations connected, and on a Server without the
	// menu, nothing is counted.
	f = newFakeOps().reply(ops.OpRegistrationRequestList, requestsOf(1))
	connect(t, f)
	SetRegistrationPages(nil)
	mustNotHave(t, get(t, srv, "/workers", "X-Test-Session", adminHeader).Body.String(), "data-registrations-badge")
	other, _, _ := regPages(t, map[string]string{})
	mustNotHave(t, get(t, other, "/workers", "X-Test-Session", adminHeader).Body.String(), "data-registrations-badge")
	if n := f.total(); n != 0 {
		t.Errorf("%d operations were called", n)
	}
}

// liveFeed is the event feed of the menu in a test: send signals a
// registration_request, end ends the feed.
type liveFeed struct {
	ch   chan struct{}
	once sync.Once
}

func newLiveFeed() *liveFeed { return &liveFeed{ch: make(chan struct{}, 1)} }

func (l *liveFeed) send() { l.ch <- struct{}{} }
func (l *liveFeed) end()  { l.once.Do(func() { close(l.ch) }) }

// liveFeeds hands the next stream of the menu the current feed, or err.
type liveFeeds struct {
	mu  sync.Mutex
	cur *liveFeed
	err error
}

func (h *liveFeeds) set(f *liveFeed, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cur, h.err = f, err
}

func (h *liveFeeds) changes(context.Context, *http.Request) (<-chan struct{}, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.err != nil {
		return nil, h.err
	}
	return h.cur.ch, nil
}

type liveMsg struct{ event, data string }

// openLive opens the stream of the menu as user and returns its events.
func openLive(t *testing.T, ts *httptest.Server, user, query string) (*http.Response, <-chan liveMsg) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+pathLiveRegistrations+query, nil)
	req.Header.Set("X-Test-Session", user)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	out := make(chan liveMsg, 64)
	go func() {
		defer close(out)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		var m liveMsg
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if m.event != "" {
					out <- m
				}
				m = liveMsg{}
			case strings.HasPrefix(line, "event: "):
				m.event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				if m.data != "" {
					m.data += "\n"
				}
				m.data += strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	return resp, out
}

func nextLive(t *testing.T, msgs <-chan liveMsg, event string) string {
	t.Helper()
	select {
	case m, ok := <-msgs:
		if !ok || m.event != event {
			t.Fatalf("got %+v (open %v), want %s", m, ok, event)
		}
		return m.data
	case <-time.After(5 * time.Second):
		t.Fatalf("no %s", event)
	}
	return ""
}

// The stream sends the badge, the notice line and the list on connect and
// again after each registration_request of the feed, only what changed, and
// ends with the feed. Every event has data, also when nothing waits.
func TestRegistrationsMenuEvent(t *testing.T) {
	feed, feeds := newLiveFeed(), &liveFeeds{}
	feeds.set(feed, nil)
	srv := regMenu(t, feeds.changes)
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	var mu sync.Mutex
	n := 1
	f := newFakeOps().on(ops.OpRegistrationRequestList, func(map[string]any) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		return requestsOf(n), nil
	}).reply(ops.OpUsersList, regUsers)
	connect(t, f)

	resp, msgs := openLive(t, ts, adminHeader, "?list=1")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("GET = %d %v", resp.StatusCode, resp.Header)
	}
	mustHave(t, nextLive(t, msgs, sseRegistrationBadge), `nav-badge" data-tone="warning">1<`)
	mustHave(t, nextLive(t, msgs, sseRegistrationNotice), "1 registration request waits for approval")
	mustHave(t, nextLive(t, msgs, sseRegistrationList), regName, regCode, `hx-post="/registrations/`+regID+`/approve"`)

	mu.Lock()
	n = 2
	mu.Unlock()
	feed.send()
	mustHave(t, nextLive(t, msgs, sseRegistrationBadge), `nav-badge" data-tone="warning">2<`)
	mustHave(t, nextLive(t, msgs, sseRegistrationNotice), "2 registration requests wait for approval")
	mustHave(t, nextLive(t, msgs, sseRegistrationList), regName+"-b")

	// Nothing changed: nothing is sent. Then nothing waits any more.
	feed.send()
	mu.Lock()
	n = 0
	mu.Unlock()
	feed.send()
	if got := nextLive(t, msgs, sseRegistrationBadge); got != `<span hidden></span>` {
		t.Errorf("badge = %q", got)
	}
	if got := nextLive(t, msgs, sseRegistrationNotice); got != `<span hidden></span>` {
		t.Errorf("notice = %q", got)
	}
	mustHave(t, nextLive(t, msgs, sseRegistrationList), "No registration request waits for approval.")

	feed.end()
	select {
	case m, ok := <-msgs:
		if ok {
			t.Fatalf("after the end of the feed: %+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stream stayed open after the feed ended")
	}

	// Without list=1 the stream has no list; the user is the one of the
	// session.
	feed = newLiveFeed()
	feeds.set(feed, nil)
	_, msgs = openLive(t, ts, adminHeader, "")
	nextLive(t, msgs, sseRegistrationBadge)
	nextLive(t, msgs, sseRegistrationNotice)
	feed.end()
	if m, ok := <-msgs; ok {
		t.Errorf("unexpected %+v", m)
	}
	for _, c := range f.called(ops.OpRegistrationRequestList) {
		if c.User != "alice" {
			t.Errorf("list call as %q", c.User)
		}
	}

	// A refused feed answers with its status; without the registrations
	// there is no stream.
	feeds.set(nil, &OpError{Status: http.StatusForbidden, Code: "forbidden", Message: "this credential cannot read the event feed"})
	if resp, _ := openLive(t, ts, adminHeader, ""); resp.StatusCode != http.StatusForbidden {
		t.Errorf("refused feed = %d", resp.StatusCode)
	}
	SetRegistrationPages(nil)
	if resp, _ := openLive(t, ts, adminHeader, ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("without the registrations = %d", resp.StatusCode)
	}
}

// The feed of the menu in process follows registration_request only.
func TestRegistrationsMenuEventFilter(t *testing.T) {
	var n int
	input := "event: snapshot\ndata: {}\n\nevent: state_changed\ndata: {}\n\nevent: registration_request\ndata: {}\n\n" +
		"event: screen_changed\ndata: {}\n\nevent: registration_request\ndata: {}\n\nevent: reset\ndata: {}\n\nevent: registration_request\n\n"
	followNamedEvents(strings.NewReader(input), func(ev string) bool { return ev == "registration_request" }, func() { n++ })
	if n != 2 {
		t.Fatalf("signals = %d, want 2", n)
	}
}

// The decisions of the menu are the operations, run as the signed-in user:
// a wrong code says how many attempts are left; a decision reloads the menu
// with its outcome.
func TestRegistrationsMenuDecisions(t *testing.T) {
	srv := regMenu(t, nil)
	f := newFakeOps().on(ops.OpRegistrationRequestApprove, func(a map[string]any) (any, error) {
		if a["confirmation_code"] == "111-111" {
			return nil, &OpError{Status: 403, Code: string(proto.CodeConfirmationCodeWrong), Message: "wrong",
				Details: map[string]any{"attempts_left": float64(3)}}
		}
		return ops.RegistrationRequestApproveResult{WorkerID: onbWorkerID, OwnerID: "u-bob"}, nil
	}).reply(ops.OpRegistrationRequestReject, delivered)
	connect(t, f)
	path := registrationsPath(regID)

	rec := post(t, srv, path+"/approve", userHeader, url.Values{"worker_fingerprint": {regFP}, "confirmation_code": {"111-111"}})
	mustHave(t, rec.Body.String(), "does not match", "Attempts left: 3.")
	if rec.Header().Get("HX-Refresh") != "" {
		t.Errorf("a refusal reloaded the menu: %v", rec.Header())
	}

	rec = post(t, srv, path+"/approve", userHeader, url.Values{"worker_fingerprint": {regFP}, "confirmation_code": {" " + regCode + " "}})
	if rec.Header().Get("HX-Refresh") != "true" || len(flashesOf(rec)) != 1 || !strings.HasPrefix(flashesOf(rec)[0].Text, "Approved.") {
		t.Fatalf("approve = %d %v %+v", rec.Code, rec.Header(), flashesOf(rec))
	}
	calls := f.called(ops.OpRegistrationRequestApprove)
	if last := calls[len(calls)-1]; last.User != "bob" || last.Args["id"] != regID || last.Args["worker_fingerprint"] != regFP ||
		last.Args["confirmation_code"] != regCode || last.Args["owner_id"] != nil {
		t.Errorf("approve call = %+v", last)
	}

	post(t, srv, path+"/approve", adminHeader, url.Values{"worker_fingerprint": {regFP}, "owner_id": {"u-carol"}})
	calls = f.called(ops.OpRegistrationRequestApprove)
	if last := calls[len(calls)-1]; last.User != "alice" || last.Args["owner_id"] != "u-carol" || last.Args["confirmation_code"] != nil {
		t.Errorf("admin approve call = %+v", last)
	}

	rec = post(t, srv, path+"/reject", userHeader, url.Values{})
	if rec.Header().Get("HX-Refresh") != "true" || len(flashesOf(rec)) != 1 || !strings.HasPrefix(flashesOf(rec)[0].Text, "Rejected.") {
		t.Fatalf("reject = %d %v", rec.Code, rec.Header())
	}
	if c := f.called(ops.OpRegistrationRequestReject); len(c) != 1 || c[0].User != "bob" || c[0].Args["id"] != regID || c[0].Args["request_id"] == nil {
		t.Errorf("reject calls = %+v", c)
	}
	// Only a signed-in user decides.
	if rec := post(t, srv, path+"/reject", "", url.Values{}); !strings.HasPrefix(rec.Header().Get("HX-Redirect"), pathLogin) {
		t.Errorf("anonymous reject = %d %v", rec.Code, rec.Header())
	}
}

// The Hub serves the menu, its posts and its stream.
func TestRegistrationsMenuServed(t *testing.T) {
	DefaultRegistry.mu.Lock()
	defer DefaultRegistry.mu.Unlock()
	for _, p := range []string{"GET " + pathRegistrations, "GET " + pathLiveRegistrations, "POST " + pathRegistrations + "/{id}/approve",
		"POST " + pathRegistrations + "/{id}/reject"} {
		if !DefaultRegistry.hasPattern(p) {
			t.Errorf("%s is not served", p)
		}
	}
}

// A live update of the list keeps the owner an admin chose for a request
// (A6): run the real live-list.js against a DOM stub; the owner select
// carries data-keep-value.
func TestRegistrationsMenuKeepsTheChosenOwner(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	script, err := filepath.Abs(filepath.Join("testdata", "live_list_values_test.js"))
	if err != nil {
		t.Fatal(err)
	}
	js, err := filepath.Abs(filepath.Join("static", "live-list.js"))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, script, js).CombinedOutput(); err != nil {
		t.Fatalf("live-list.js: %v\n%s", err, out)
	}
	tpl, err := templateFiles.ReadFile("templates/registrations.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(tpl), `data-control="owner" data-keep-value`) {
		t.Error("the owner select does not keep its value")
	}
}
