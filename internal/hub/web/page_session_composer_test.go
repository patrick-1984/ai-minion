package web

// The composer's two buttons post an `enter` value (Send: 1, "Paste without Enter": 0). The route turns exactly enter=1 into ONE
// send_text call with submit=true; anything else is submit=false. These tests pin that contract at the route, with the values the
// browser (htmx, from the clicked button) really posts.

import (
	"net/url"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func TestSendTextSubmitFlagFollowsTheClickedButtonExactly(t *testing.T) {
	for _, tc := range []struct {
		name   string
		form   url.Values
		submit bool
	}{
		{"Send (enter=1)", url.Values{"text": {"ls"}, "enter": {"1"}}, true},
		{"Paste without Enter (enter=0)", url.Values{"text": {"ls"}, "enter": {"0"}}, false},
		{"no submitter at all", url.Values{"text": {"ls"}}, false},
		{"an unexpected value", url.Values{"text": {"ls"}, "enter": {"true"}}, false},
	} {
		s, f := sessionOps(t)
		rec := post(t, s, "/s/pi-1/minion-1/text", sessUser, tc.form)
		want := "<strong>Text:</strong> Typed: the text is in the input line; Enter was not pressed."
		if tc.submit {
			want = "<strong>Text:</strong> Submitted: the text was typed and Enter was pressed."
		}
		mustHave(t, rec.Body.String(), want)
		if n := len(f.called(ops.OpSendText)); n != 1 {
			t.Fatalf("%s: %d send_text calls, want exactly one (the text and its Enter are one call)", tc.name, n)
		}
		if n := len(f.called(ops.OpSendKeys)); n != 0 {
			t.Errorf("%s: a separate key call was made (%d): Enter must never be a second request", tc.name, n)
		}
		if a := argsOf(f, ops.OpSendText, 0); (a["submit"] == true) != tc.submit || a["text"] != "ls" {
			t.Errorf("%s: args %+v, want submit=%v", tc.name, a, tc.submit)
		}
	}
	// Two enter values in one request (a hand-made POST) are still ONE call and the first value decides: the page never makes two.
	s, f := sessionOps(t)
	post(t, s, "/s/pi-1/minion-1/text", sessUser, url.Values{"text": {"ls"}, "enter": {"1", "1"}})
	if n := len(f.called(ops.OpSendText)); n != 1 {
		t.Errorf("duplicate enter values made %d calls", n)
	}
}

// An empty text is refused before any call: a blank box is never a remote Enter (the Send Enter key is its own action).
func TestBlankTextIsNeverARemoteEnter(t *testing.T) {
	s, f := sessionOps(t)
	rec := post(t, s, "/s/pi-1/minion-1/text", sessUser, url.Values{"text": {""}, "enter": {"1"}})
	mustHave(t, rec.Body.String(), "Type some text first.")
	if n := len(f.called(ops.OpSendText)) + len(f.called(ops.OpSendKeys)); n != 0 {
		t.Errorf("an empty text made %d calls", n)
	}
}

// A whitespace-only primary Send (enter=1) is refused by the route before any native call, exactly like the box's Enter; an explicit
// paste without Enter (enter=0) keeps its whitespace, and a forced retry of a blank text is refused too.
func TestWhitespaceOnlyEnterSendIsRefusedBeforeAnyNativeCall(t *testing.T) {
	for _, blank := range []string{" ", "   ", "\t", "\n", "\r\n \r\n", "\u00a0", "\ufeff"} {
		for _, extra := range []url.Values{{}, {"force": {"1"}}} {
			s, f := sessionOps(t)
			form := url.Values{"text": {blank}, "enter": {"1"}}
			for k, v := range extra {
				form[k] = v
			}
			rec := post(t, s, "/s/pi-1/minion-1/text", sessUser, form)
			mustHave(t, rec.Body.String(), "Type some text first.")
			if n := len(f.called(ops.OpSendText)) + len(f.called(ops.OpSendKeys)); n != 0 {
				t.Errorf("blank %q (%v) made %d native calls", blank, extra, n)
			}
		}
	}
	s, f := sessionOps(t)
	post(t, s, "/s/pi-1/minion-1/text", sessUser, url.Values{"text": {"   "}, "enter": {"0"}})
	if n := len(f.called(ops.OpSendText)); n != 1 {
		t.Fatalf("explicit paste-only whitespace made %d calls, want 1", n)
	}
	if a := argsOf(f, ops.OpSendText, 0); a["submit"] == true || a["text"] != "   " {
		t.Errorf("paste-only args %+v", a)
	}
	s, f = sessionOps(t)
	post(t, s, "/s/pi-1/minion-1/text", sessUser, url.Values{"text": {" ls "}, "enter": {"1"}})
	if a := argsOf(f, ops.OpSendText, 0); a["submit"] != true || a["text"] != " ls " {
		t.Errorf("non-blank text must be sent untrimmed with submit=true: %+v", a)
	}
}

// AND-26: on an Android Worker that announces send_text.shell, the Send of
// the session page is the direct send to the displayed shell (shell=true,
// never force); elsewhere it is not.
func TestSendTextShellOnlyOnAnAndroidWorkerThatSupportsIt(t *testing.T) {
	if shellSend(ops.WorkerInfo{OS: "linux", Features: []string{proto.FeatureSendTextShell}}) {
		t.Error("a desktop Worker gets the shell send")
	}
	if shellSend(ops.WorkerInfo{OS: "android"}) {
		t.Error("an Android Worker without the feature gets the shell send")
	}
	if !shellSend(ops.WorkerInfo{OS: "android", Features: []string{proto.FeatureSendTextShell}}) {
		t.Error("an Android Worker with the feature lacks the shell send")
	}
	s, f := sessionOps(t)
	post(t, s, "/s/pi-1/minion-1/text", sessUser, url.Values{"text": {"ls"}, "enter": {"1"}})
	if a := argsOf(f, ops.OpSendText, 0); a["shell"] != nil && a["shell"] != false || a["force"] != false {
		t.Errorf("desktop args = %+v", a)
	}
}

// Gate finding 9: on an Android Worker with the shell send, the panel of a
// displayed shell carries that pane's identity into the text form, and the
// Send posts it as shell_pane; without the fields (an agent was displayed, or
// no script) no shell send is made; a desktop Worker never gets one.
func TestShellSendIsBoundToTheDisplayedPane(t *testing.T) {
	tablet := sessionWorker()
	tablet.OS, tablet.Features = "android", append(tablet.Features, proto.FeatureSendTextShell)
	shell := ops.PaneInfo{Session: "minion-1", ID: "%3", Command: "sh", Kind: ops.PaneKindShell, State: "stable", PID: 777, SessionCreated: 1794308400}
	f := newFakeOps().
		reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{tablet}}).
		reply(ops.OpSessionSnapshot, ops.SessionSnapshotResult{Pane: shell, Screen: hostileScreen()}).
		reply(ops.OpSessionsList, ops.SessionsListResult{Sessions: []ops.SessionInfo{{Name: "minion-1"}}}).
		reply(ops.OpSendText, delivered)
	connect(t, f)
	s := adminServer(t)
	body := get(t, s, "/s/pi-1/minion-1", "X-Test-Session", sessUser).Body.String()
	mustHave(t, body, `id="send-text-form"`, `form="send-text-form" name="shell_pane_id" value="%3"`, `name="shell_pid" value="777"`,
		`name="shell_command" value="sh"`, `name="shell_session_created" value="1794308400"`)
	post(t, s, "/s/pi-1/minion-1/text", sessUser, url.Values{"text": {"ls"}, "enter": {"1"},
		"shell_pane_id": {"%3"}, "shell_pid": {"777"}, "shell_command": {"sh"}, "shell_session_created": {"1794308400"}})
	a := argsOf(f, ops.OpSendText, 0)
	sp, _ := a["shell_pane"].(map[string]any)
	if a["shell"] != true || a["force"] != false || sp["pane_id"] != "%3" || sp["pid"] != float64(777) || sp["command"] != "sh" || sp["session_created"] != float64(1794308400) {
		t.Fatalf("bound args = %+v", a)
	}
	// Without the binding: no shell send.
	post(t, s, "/s/pi-1/minion-1/text", sessUser, url.Values{"text": {"ls"}, "enter": {"1"}})
	if a := argsOf(f, ops.OpSendText, 1); a["shell"] == true || a["shell_pane"] != nil {
		t.Fatalf("unbound args = %+v", a)
	}
	// A desktop Worker ignores posted fields.
	d, df := sessionOps(t)
	post(t, d, "/s/pi-1/minion-1/text", sessUser, url.Values{"text": {"ls"}, "enter": {"1"},
		"shell_pane_id": {"%3"}, "shell_pid": {"777"}, "shell_command": {"sh"}, "shell_session_created": {"1794308400"}})
	if a := argsOf(df, ops.OpSendText, 0); a["shell"] == true {
		t.Fatalf("desktop args = %+v", a)
	}
	if strings.Contains(get(t, d, "/s/pi-1/minion-1", "X-Test-Session", sessUser).Body.String(), "data-shell-binding") {
		t.Fatal("a desktop Worker's panel carries a shell binding")
	}
}
