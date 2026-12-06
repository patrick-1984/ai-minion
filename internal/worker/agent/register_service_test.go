package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/localapi"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// localCall sends one request on the Worker's local socket, as the CLI, the
// tray and the Android app do, and returns the result or the error frame.
func localCall(t *testing.T, socket, op string, args any) (json.RawMessage, *proto.Error) {
	t.Helper()
	if err := localapi.VerifySocket(socket); err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("unix", socket, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	rq := localapi.RequestFrame{Type: proto.TypeOpRequest, Op: op}
	if args != nil {
		rq.Args, _ = json.Marshal(args)
	}
	if err := proto.WriteFrame(conn, proto.StreamFrameLimit, rq); err != nil {
		t.Fatal(err)
	}
	raw, err := proto.ReadFrame(conn, proto.StreamFrameLimit)
	if err != nil {
		t.Fatal(err)
	}
	var head struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(raw, &head)
	if head.Type == proto.TypeError {
		var f proto.ErrorFrame
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatal(err)
		}
		return nil, f.Err()
	}
	var frame localapi.ResultFrame
	if err := json.Unmarshal(raw, &frame); err != nil || frame.Type != proto.TypeOpResult {
		t.Fatalf("local answer %s", raw)
	}
	return frame.Result, nil
}

// localRegistration waits until the local status shows a registration view
// that ok accepts.
func localRegistration(t *testing.T, socket string, ok func(RegistrationView) bool) RegistrationView {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		raw, perr := localCall(t, socket, OpLocalStatus, nil)
		if perr != nil {
			t.Fatal(perr)
		}
		var reply LiveStatusReply
		if err := json.Unmarshal(raw, &reply); err != nil {
			t.Fatal(err)
		}
		if reply.Registration != nil && ok(*reply.Registration) {
			return *reply.Registration
		}
		if time.Now().After(deadline) {
			t.Fatalf("the local status never showed the registration; it shows %+v", reply.Registration)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// The service continues a registration whose record exists, instead of
// showing a pairing code, and keeps waiting: the local status shows the
// providers, the choice comes back over the local socket and goes to the Hub,
// then the account and the confirmation code; the welcome is committed.
func TestWorkerRegisterServiceKeepsWaiting(t *testing.T) {
	skipWindows(t)
	h := newStubRegHub(t)
	root := h.root()
	certHash := sha256.Sum256(root.Cert.Bytes())
	rec := store.RegisterResume{
		HubURL: h.url(), RootPub: root.Root.Public(), Serial: root.Cert.Serial, CertSHA256: certHash[:], Basis: store.RegisterBasisTLS,
		RequestID: "req-1", Nonce: regNonce, State: store.RegisterAwaitingLogin,
	}
	_, pd, _, rt := startAutoPairRuntimeOpts(t, map[string]string{"MINION_SERVER": h.url()}, func(_ string, st *store.Store) {
		if err := st.SaveRegisterResume(context.Background(), rec); err != nil {
			t.Fatal(err)
		}
	}, true)
	socket := filepath.Join(rt.settings.StateDir, "local.sock")

	c := h.next(t)
	if _, perr := localCall(t, socket, OpLocalRegisterChoose, map[string]string{"provider_id": "corp"}); perr == nil || perr.Code != proto.CodeConflict {
		t.Fatalf("a choice nobody asked for: %v", perr)
	}
	provs := []proto.RegisterProvider{{ID: "default", Name: "Example ID"}, {ID: "corp", Name: "Corp ID"}}
	c.pending(proto.RegisterPending{RequestID: "req-1", RequestNonce: regNonceText, State: proto.RegisterAwaitingLogin, Providers: provs})
	localRegistration(t, socket, func(v RegistrationView) bool { return len(v.Providers) == 2 })
	if _, perr := localCall(t, socket, OpLocalRegisterChoose, map[string]string{"provider_id": "other"}); perr == nil ||
		perr.Code != proto.CodeInvalidArgument {
		t.Fatalf("an unknown provider: %v", perr)
	}
	raw, perr := localCall(t, socket, OpLocalRegisterChoose, map[string]string{"provider_id": "corp"})
	if perr != nil || string(raw) != `{"provider_id":"corp"}` {
		t.Fatalf("choose: %s, %v", raw, perr)
	}
	var f proto.RegisterChoose
	if err := json.Unmarshal(c.read(), &f); err != nil || f.ProviderID != "corp" {
		t.Fatalf("the Hub got %+v, %v", f, err)
	}
	c.pending(deviceFrame("req-1", "WDJB-MJHT"))
	v := localRegistration(t, socket, func(v RegistrationView) bool { return v.SignInCode != "" })
	if v.Address != "https://idp.example/device" || len(v.QR) == 0 {
		t.Fatalf("sign-in view %+v", v)
	}
	c.pending(approvalFrame(h.url(), "req-1"))
	v = localRegistration(t, socket, func(v RegistrationView) bool { return v.State == proto.RegisterAwaitingApproval })
	enr, _ := lookupService[*Enrollments](rt)
	key, err := enr.LoadKey()
	if err != nil {
		t.Fatal(err)
	}
	want, _ := identity.ConfirmCode(root.Root.Public(), key.Public(), regNonce)
	if v.Account != "alice@example.com" || v.ConfirmationCode != want || v.ApproveURL == "" {
		t.Fatalf("approval view %+v", v)
	}
	if n := pd.nCalls(); n != 0 {
		t.Fatalf("a pairing code was shown (%d pairing calls)", n)
	}

	c.welcome()
	deadline := time.Now().Add(10 * time.Second)
	for {
		got, ok, err := enr.Load(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			if got.Check() != store.HubCheckTLS || got.WorkerID != "w-build-box" {
				t.Fatalf("enrollment %+v", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the welcome was not committed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok, _ := enr.LoadRegisterResume(context.Background()); ok {
		t.Error("the record outlived the commit")
	}
}
