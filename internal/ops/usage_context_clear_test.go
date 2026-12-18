package ops

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

func TestUsageContextClearIsPrivateAndTyped(t *testing.T) {
	op, ok := Lookup(OpUsageContextClear)
	if !ok || !op.SchedulerOnly || op.Scope != ScopeWorker || !op.ChangesState() || !StrictArgs(op.Name) {
		t.Fatal("public or ambiguous context clear op")
	}
	a := UsageContextClearArgs{Target: Target{WorkerID: NewUUIDv7(), SessionName: "research"}, Monitor: UsageMonitorTarget{Name: "research", Harness: "claude",
		AccountID: UsageID("account"), Provider: "Anthropic", SessionID: UsageID("session"), Binding: UsageID("binding"), AuthMode: "subscription",
		ExpiresAt: time.Now().Add(45 * time.Second).UnixMilli()}, Revision: NewUUIDv7(), AttemptID: NewUUIDv7()}
	data, _ := json.Marshal(a)
	if a.Validate() != nil || !slices.Contains(RequiredFeatures(op.Name, data), proto.FeatureUsageContextClearV1) ||
		!slices.Contains(RequiredFeatures(op.Name, data), proto.FeatureUsageMonitorV1) {
		t.Fatal("valid guarded clear not gated on the capability")
	}
	for field, change := range map[string]func(*UsageContextClearArgs){
		"missing bound account": func(v *UsageContextClearArgs) { v.Monitor.AccountID = "" },
		"wrong provider":        func(v *UsageContextClearArgs) { v.Monitor.Provider = "OpenAI" },
		"revision":              func(v *UsageContextClearArgs) { v.Revision = "" },
		"attempt":               func(v *UsageContextClearArgs) { v.AttemptID = "" },
		"wrong session":         func(v *UsageContextClearArgs) { v.Target.SessionName = "other" },
		"arbitrary pane":        func(v *UsageContextClearArgs) { v.Target.Pane = "1.1" },
		"API credential":        func(v *UsageContextClearArgs) { v.Monitor.AuthMode = "api" },
		"private prompt":        func(v *UsageContextClearArgs) { v.Monitor.PrivatePrompt = true },
	} {
		v := a
		change(&v)
		if v.Validate() == nil {
			t.Errorf("accepted %s", field)
		}
	}
	for _, status := range []string{"cleared", "fresh", "recent", "busy", "needs_turn", "no_exporter", "not_shared", "signed_out", "changed", "unsupported", "unavailable", "uncertain"} {
		if (UsageContextClearResult{Status: status}).Validate() != nil {
			t.Errorf("refused %s", status)
		}
	}
	for _, bad := range []string{"", "off", "offline", "/clear", "typed arbitrary text"} {
		if (UsageContextClearResult{Status: bad}).Validate() == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestUsageMonitorKeepSmallChoiceIsSeparate(t *testing.T) {
	on := true
	base := UsageMonitorSetArgs{WorkerID: NewUUIDv7(), SessionID: UsageID("session"), Revision: NewUUIDv7(), Enabled: true, KeepSmall: &on}
	if err := base.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*UsageMonitorSetArgs){
		"no revision":    func(a *UsageMonitorSetArgs) { a.Revision = "" },
		"stop":           func(a *UsageMonitorSetArgs) { a.Enabled = false },
		"private prompt": func(a *UsageMonitorSetArgs) { a.PrivatePrompt = true },
		"updates":        func(a *UsageMonitorSetArgs) { a.AutoUpdate = &on },
		"saved action":   func(a *UsageMonitorSetArgs) { a.SavedAction = "resume" },
	} {
		a := base
		change(&a)
		if a.Validate() == nil {
			t.Errorf("accepted keep_small with %s", name)
		}
	}
}
