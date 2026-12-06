package agent

import (
	"bytes"
	"context"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// A Worker without an enrollment whose invitation code exchange or
// registration is under way (its welcome was lost, or the request waits): the
// key renewal retires the old key at the Hub of that record, because the Hub
// may know it, and the resume records end with the old key.
func TestRenewWorkerIdentityRetiresTheKeyOfAnAdmissionUnderWay(t *testing.T) {
	code := identity.NewPairingCode()
	for _, tc := range []struct {
		name string
		save func(*store.Store) error
	}{
		{"an invitation code exchange", func(st *store.Store) error {
			return st.SaveEnrollResume(context.Background(), store.EnrollResume{HubURL: "https://hub-a.example",
				PairingID: code.PairingID(), RootPub: bytes.Repeat([]byte{7}, 32), Serial: 3, CertSHA256: bytes.Repeat([]byte{1}, 32)})
		}},
		{"a registration", func(st *store.Store) error {
			return st.SaveRegisterResume(context.Background(), store.RegisterResume{HubURL: "https://hub-a.example",
				RootPub: bytes.Repeat([]byte{7}, 32), Serial: 3, CertSHA256: bytes.Repeat([]byte{1}, 32), Basis: store.RegisterBasisTLS,
				RequestID: "req-1", Nonce: bytes.Repeat([]byte{2}, 32), State: store.RegisterAwaitingApproval})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, st, _ := newEnrollments(t)
			old, err := e.LoadOrCreateKey()
			if err != nil {
				t.Fatal(err)
			}
			if err := tc.save(st); err != nil {
				t.Fatal(err)
			}
			if _, err := RenewWorkerIdentity(context.Background(), e); err != nil {
				t.Fatal(err)
			}
			r := loadRetired(t, e.RetiredStore())
			if r.HubURL != "https://hub-a.example" || !bytes.Equal(r.Pin.Pub, bytes.Repeat([]byte{7}, 32)) || r.MaxSerial != 3 ||
				r.Fingerprint() != string(old.Fingerprint()) {
				t.Fatalf("retired = %+v", r)
			}
			if _, ok, _ := e.LoadEnrollResume(context.Background()); ok {
				t.Error("the enrollment resume record of the old key was kept")
			}
			if _, ok, _ := e.LoadRegisterResume(context.Background()); ok {
				t.Error("the registration resume record of the old key was kept")
			}
		})
	}
}
