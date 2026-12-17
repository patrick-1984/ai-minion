package workers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func TestDesktopCallUsesEnrolledWorkerAndTypedArguments(t *testing.T) {
	var logs bytes.Buffer
	r := newCallRig(t, func(cfg *CallServerConfig) {
		cfg.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	desktop := ops.NewUUIDv7()
	clipboardMarker := "synthetic clipboard marker"
	frameMarker := "synthetic screenshot marker"
	write := func() ops.WriteArgs { return ops.WriteArgs{RequestID: ops.NewUUIDv7()} }

	for _, tc := range []struct {
		op     string
		args   any
		result any
	}{
		{ops.OpRDPList, &ops.RDPListArgs{}, ops.RDPListResult{}},
		{ops.OpRDPObserve, &ops.RDPObserveArgs{DesktopID: desktop}, ops.RDPObserveResult{Image: frameMarker}},
		{ops.OpRDPInput, &ops.RDPInputArgs{DesktopID: desktop, Layout: 1, Kind: "text", Text: clipboardMarker, WriteArgs: write()}, ops.WriteResult{Outcome: ops.OutcomeDelivered}},
		{ops.OpRDPClipboardGet, &ops.RDPClipboardGetArgs{DesktopID: desktop}, ops.RDPClipboardResult{Text: clipboardMarker}},
		{ops.OpRDPClipboardSet, &ops.RDPClipboardSetArgs{DesktopID: desktop, Text: clipboardMarker, WriteArgs: write()}, ops.WriteResult{Outcome: ops.OutcomeDelivered}},
		{ops.OpRDPClipboardCopy, &ops.RDPClipboardCopyArgs{DesktopID: desktop, ToDesktopID: ops.NewUUIDv7(), WriteArgs: write()}, ops.WriteResult{Outcome: ops.OutcomeDelivered}},
	} {
		t.Run(tc.op, func(t *testing.T) {
			if err := r.cs.Handle(tc.op, func(_ context.Context, c *CallContext, _ func(any) error) (any, error) {
				if c.Op.Name != tc.op || c.Op.Scope != ops.ScopeHub || c.WorkerID != wAlicePi1.ID ||
					c.Principal.Kind != authz.KindWorker || c.Principal.WorkerID != wAlicePi1.ID ||
					c.Principal.UserID != "" || c.Principal.KeyID != "" || c.Principal.Scope != nil ||
					len(c.Principal.DirectGrants()) != 0 || c.SourceSession != "" || c.RequestWorkerID != "" ||
					c.caller != nil || c.Actor != "worker:"+wAlicePi1.ID {
					t.Error("desktop endpoint received an unexpected caller")
				}
				if !reflect.DeepEqual(c.Args, tc.args) {
					t.Error("desktop endpoint received arguments with a wrong type or value")
				}
				return tc.result, nil
			}); err != nil {
				t.Fatal(err)
			}
			frames := r.call(t, wAlicePi1.ID, unsignedRequest(tc.op, tc.args, ""))
			typ, body := lastFrame(t, frames)
			var frame struct {
				Result json.RawMessage `json:"result"`
			}
			want, _ := json.Marshal(tc.result)
			if typ != proto.TypeOpResult || json.Unmarshal(body, &frame) != nil || !bytes.Equal(frame.Result, want) {
				t.Fatal("desktop operation did not return its typed result")
			}
		})
	}

	events := r.audit.all()
	if len(events) != 3 {
		t.Fatalf("audit recorded %d events, want three writes", len(events))
	}
	for _, event := range events {
		if event.Actor != "worker:"+wAlicePi1.ID || !strings.HasPrefix(event.Target, desktop) ||
			event.Source != "" || !ops.RDPClientOp(event.Action) {
			t.Fatalf("unexpected desktop audit event: %+v", event)
		}
	}
	auditJSON, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{clipboardMarker, frameMarker} {
		if strings.Contains(logs.String(), marker) || bytes.Contains(auditJSON, []byte(marker)) {
			t.Fatal("desktop material entered diagnostic or audit output")
		}
	}
}

func TestDesktopCallRefusesOtherAuthoritiesAndUnknownMembers(t *testing.T) {
	r := newCallRig(t, nil)
	dispatch := func(context.Context, *CallContext, func(any) error) (any, error) {
		t.Error("an invalid desktop call reached the handler")
		return nil, nil
	}
	if err := r.cs.Handle(ops.OpRDPManage, dispatch); err == nil {
		t.Fatal("browser-only RDP management registered on Worker calls")
	}
	if err := r.cs.HandleGrantOnly(ops.OpRDPList, dispatch); err == nil {
		t.Fatal("desktop list was eligible for a terminal grant handler")
	}
	if err := r.cs.Handle(ops.OpRDPList, dispatch); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		field string
		value any
	}{
		{"api_key", keyBoundPi1},
		{"api_key", keyUnbound},
		{"source_session", "known"},
		{"caller", &proto.CallerProof{}},
		{"client_rule", ops.NewUUIDv7()},
	} {
		req := unsignedRequest(ops.OpRDPList, ops.RDPListArgs{}, "")
		req[tc.field] = tc.value
		if got := errCodeOf(t, r.call(t, wAlicePi1.ID, req)); got != proto.CodeForbidden {
			t.Errorf("%s returned %s", tc.field, got)
		}
	}
	if r.keys.calls != 0 {
		t.Fatal("desktop call looked up a presented key instead of rejecting its use")
	}
	for _, field := range []string{"worker_id", "target", "password", "desktop_id"} {
		req := unsignedRequest(ops.OpRDPList, map[string]string{field: "synthetic"}, "")
		if got := errCodeOf(t, r.call(t, wAlicePi1.ID, req)); got != proto.CodeInvalidArgument {
			t.Errorf("%s returned %s", field, got)
		}
	}
	if got := errCodeOf(t, r.call(t, wAlicePi1.ID, unsignedRequest(ops.OpRDPManage, nil, ""))); got != proto.CodeUnsupportedOp {
		t.Fatalf("desktop management returned %s", got)
	}
}

func TestDesktopCallCancelsWhenWorkerLeaves(t *testing.T) {
	r := newCallRig(t, nil)
	started := make(chan struct{})
	done := make(chan struct{})
	err := r.cs.Handle(ops.OpRDPObserve, func(ctx context.Context, _ *CallContext, _ func(any) error) (any, error) {
		close(started)
		<-ctx.Done()
		// Even a handler returning a result while cancellation arrives must
		// not send it to the caller that left.
		return ops.RDPObserveResult{Image: "synthetic image"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	st := newCallStream(t, unsignedRequest(ops.OpRDPObserve, ops.RDPObserveArgs{DesktopID: ops.NewUUIDv7(), WaitMS: 10000}, ""))
	t.Cleanup(st.Reset)
	go func() {
		defer close(done)
		r.cs.Serve(context.Background(), wAlicePi1.ID, st)
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("observation did not start")
	}
	st.Reset()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("observation did not cancel")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.written) != 0 {
		t.Fatal("the Hub answered a desktop call after its Worker left")
	}
}

func TestDesktopCallDiagnosticDropsInternalErrorContent(t *testing.T) {
	var logs bytes.Buffer
	r := newCallRig(t, func(cfg *CallServerConfig) {
		cfg.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	const marker = "synthetic sensitive failure marker"
	if err := r.cs.Handle(ops.OpRDPClipboardGet, func(context.Context, *CallContext, func(any) error) (any, error) {
		return nil, errors.New(marker)
	}); err != nil {
		t.Fatal(err)
	}
	frames := r.call(t, wAlicePi1.ID, unsignedRequest(ops.OpRDPClipboardGet, ops.RDPClipboardGetArgs{DesktopID: ops.NewUUIDv7()}, ""))
	if got := errCodeOf(t, frames); got != proto.CodeInternal {
		t.Fatalf("error code %s", got)
	}
	_, body := lastFrame(t, frames)
	if strings.Contains(logs.String(), marker) || bytes.Contains(body, []byte(marker)) {
		t.Fatal("desktop error exposed its underlying content")
	}
}
