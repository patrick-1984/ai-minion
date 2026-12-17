package ops

import (
	"strings"
	"testing"
)

func TestRDPOnlyPrivateManagementCanCarryLogin(t *testing.T) {
	id, grant := NewUUIDv7(), NewUUIDv7()
	login := RDPManageArgs{Action: "connect", Address: "desktop.test:3389", Username: "fixture", Password: "synthetic", Challenge: NewUUIDv7(), Fingerprint: strings.Repeat("a", 64)}
	for _, a := range []RDPManageArgs{
		login, {Action: "inspect", Address: login.Address}, {Action: "forget", Address: login.Address, Fingerprint: login.Fingerprint},
		{Action: "disconnect", DesktopID: id}, {Action: "share", DesktopID: id, WorkerID: grant, Access: "view", Clipboard: true},
		{Action: "share", DesktopID: id, WorkerID: grant, Access: "remove"},
	} {
		if a.Validate() != nil {
			t.Fatalf("valid %s rejected", a.Action)
		}
		if a.Action != "connect" {
			a.Password = login.Password
			if a.Validate() == nil {
				t.Errorf("%s took a password", a.Action)
			}
		}
	}
	for name, modify := range map[string]func(*RDPManageArgs){
		"missing-user": func(a *RDPManageArgs) { a.Username = " " },
		"control":      func(a *RDPManageArgs) { a.Domain = "a\x0ab" },
		"password":     func(a *RDPManageArgs) { a.Password = "a\x00b" },
		"challenge":    func(a *RDPManageArgs) { a.Challenge = "opaque" },
		"short-pin":    func(a *RDPManageArgs) { a.Fingerprint = a.Fingerprint[:60] },
		"partial-size": func(a *RDPManageArgs) { a.Width = 1920 },
		"too-large":    func(a *RDPManageArgs) { a.Width, a.Height = 2561, 1440 },
		"mixed":        func(a *RDPManageArgs) { a.WorkerID = grant },
	} {
		a := login
		modify(&a)
		if a.Validate() == nil {
			t.Errorf("accepted %s", name)
		}
	}
	if RDPClientOp(OpRDPManage) || RDPClientOp("rdp_future") {
		t.Fatal("management delegated")
	}
	for _, name := range []string{OpRDPList, OpRDPObserve, OpRDPInput, OpRDPClipboardGet, OpRDPClipboardSet, OpRDPClipboardCopy, OpRDPManage} {
		op, ok := Lookup(name)
		if !ok || op.Scope != ScopeHub || !StrictArgs(name) || op.SessionOnly != (name == OpRDPManage) || RDPClientOp(name) == op.SessionOnly {
			t.Errorf("inconsistent access for %s", name)
		}
	}
}

func TestRDPInputAndObservationBounds(t *testing.T) {
	id := NewUUIDv7()
	w := WriteArgs{RequestID: NewUUIDv7()}
	for _, a := range []RDPInputArgs{
		{Kind: "key", Key: "KeyV", Ctrl: true}, {Kind: "key", Key: "F12"}, {Kind: "text", Text: "line\n\u03a9\t"},
		{Kind: "move", X: 4095, Y: 2159}, {Kind: "click", Button: "right"}, {Kind: "down", Button: "left"}, {Kind: "up", Button: "left"},
		{Kind: "wheel", Delta: -10},
	} {
		a.WriteArgs, a.DesktopID, a.Layout = w, id, 1
		if err := a.Validate(); err != nil {
			t.Errorf("%s: %v", a.Kind, err)
		}
		a.Force = true
		if a.Validate() == nil {
			t.Errorf("%s allowed force", a.Kind)
		}
	}
	for _, a := range []RDPInputArgs{
		{Kind: "key", Key: "Keyv"}, {Kind: "key", Key: "F13"}, {Kind: "key", Key: "F01"}, {Kind: "text", Text: "\x1b[A"},
		{Kind: "text", Text: strings.Repeat("x", RDPMaxTextBytes+1)}, {Kind: "text", Text: "a", Alt: true},
		{Kind: "move", X: 4096}, {Kind: "click", Button: "X"}, {Kind: "down"}, {Kind: "up", Button: "left", Delta: 1}, {Kind: "wheel", Delta: 0},
	} {
		a.WriteArgs, a.DesktopID, a.Layout = w, id, 1
		if a.Validate() == nil {
			t.Errorf("accepted invalid %s", a.Kind)
		}
	}
	for _, a := range []RDPObserveArgs{{Since: -1}, {X: 1}, {Width: 5}, {Y: 2160, Height: 1, Width: 1}, {MaxWidth: 4097}, {WaitMS: 10001}, {X: 4095, Width: int(^uint(0) >> 1), Height: 1}, {Baseline: strings.Repeat("x", 129)}} {
		a.DesktopID = id
		if a.Validate() == nil {
			t.Error("accepted invalid region or baseline")
		}
	}
	for _, value := range []string{"", "x\x00y", strings.Repeat("z", RDPMaxClipboardBytes+1), string([]byte{0xff})} {
		if (RDPClipboardSetArgs{WriteArgs: w, DesktopID: id, Text: value}).Validate() == nil {
			t.Error("invalid clipboard payload")
		}
	}
	if (RDPClipboardCopyArgs{WriteArgs: w, DesktopID: id, ToDesktopID: id}).Validate() == nil {
		t.Fatal("copied onto the source")
	}
}
