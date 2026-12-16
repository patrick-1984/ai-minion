package store

import (
	"context"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
)

func TestUsageIntentVerifiedWelcomeConsumesOnce(t *testing.T) {
	ctx := context.Background()
	for _, spec := range []struct {
		name   string
		policy int
		target string
		want   bool
	}{
		{"modern", 1, "https://hub.example", true}, {"legacy", 0, "https://hub.example", false}, {"newer-policy", 2, "https://hub.example", false}, {"different-hub", 1, "https://other.example", false},
	} {
		t.Run(spec.name, func(t *testing.T) {
			s := openStore(t, t.TempDir())
			pub := pubKey(7)
			fp, err := identity.FingerprintOf(pub)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.PrepareUsageIntent(ctx, "https://hub.example", fp.String()); err != nil {
				t.Fatal(err)
			}
			en := Enrollment{HubPub: pub, WorkerID: "work", Owner: "owner"}
			if err := s.SaveEnrollment(ctx, en); err != nil {
				t.Fatal(err)
			}
			if err := s.ConsumeUsageIntent(ctx, spec.target, "work", "owner", pub, spec.policy); err != nil {
				t.Fatal(err)
			}
			ok, err := s.UsageRegistration(ctx, "work")
			if err != nil || ok != spec.want {
				t.Fatalf("approved=%t err=%v", ok, err)
			}
			if _, err := s.db.Exec(`UPDATE hub_enrollment SET usage_policy=0 WHERE id=1`); err != nil {
				t.Fatal(err)
			}
			if err := s.ConsumeUsageIntent(ctx, "https://hub.example", "work", "owner", pub, 1); err != nil {
				t.Fatal(err)
			}
			if ok, _ := s.UsageRegistration(ctx, "work"); ok {
				t.Fatal("replayed prior consent")
			}
		})
	}
}

func TestUsageIntentTVPairingExpiryAndOwnerBinding(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	server := "https://hub.example"
	en := Enrollment{HubPub: pubKey(8), WorkerID: "work", Owner: "alice"}
	if err := s.PrepareUsageIntent(ctx, server, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	if err := s.ConsumeUsageIntent(ctx, server, en.WorkerID, en.Owner, en.HubPub, 1); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.UsageRegistration(ctx, en.WorkerID); !ok {
		t.Fatal("trusted TV welcome did not consume consent")
	}
	if err := s.PrepareUsageIntent(ctx, server, ""); err != nil {
		t.Fatal(err)
	}
	en.Owner = "bob"
	if err := s.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	if err := s.ConsumeUsageIntent(ctx, server, en.WorkerID, en.Owner, en.HubPub, 1); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.UsageRegistration(ctx, en.WorkerID); ok {
		t.Fatal("previous owner granted new enrollment")
	}
	if err := s.PrepareUsageIntent(ctx, server, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE usage_registration_intent SET expires_at=1`); err != nil {
		t.Fatal(err)
	}
	if err := s.ConsumeUsageIntent(ctx, server, en.WorkerID, en.Owner, en.HubPub, 1); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.UsageRegistration(ctx, en.WorkerID); ok {
		t.Fatal("expired intent enabled monitoring")
	}
}

// AND-29: the usage choice made at join stays bound to the pending
// registration it was disclosed for, through a delayed approval, and is
// consumed once by the enrollment the approval commits.
func TestUsageIntentBoundToPendingRegistrationSurvivesDelayedApproval(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	clk := func() time.Time { return now }
	s := openStore(t, t.TempDir(), WithClock(clk))
	server := "https://hub.example"
	if err := s.PrepareUsageIntent(ctx, server, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveRegisterResume(ctx, registerResumeOf(3, RegisterBasisTLS, RegisterAwaitingApproval)); err != nil {
		t.Fatal(err)
	}
	// The approval comes two days later, long after the 30 minutes.
	now = now.Add(48 * time.Hour)
	en := Enrollment{HubPub: pubKey(3), WorkerID: "work", Owner: "alice"}
	if err := s.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	if err := s.ConsumeUsageIntent(ctx, server, en.WorkerID, en.Owner, en.HubPub, 1); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.UsageRegistration(ctx, en.WorkerID); !ok {
		t.Fatal("the delayed approval lost the disclosed usage choice")
	}
	// Consumed once: a later reassignment does not reuse it.
	en.Owner = "bob"
	if err := s.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	if err := s.ConsumeUsageIntent(ctx, server, en.WorkerID, en.Owner, en.HubPub, 1); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.UsageRegistration(ctx, en.WorkerID); ok {
		t.Fatal("consent moved to another owner")
	}
}

func TestUsageIntentNotCarriedToAnotherRegistration(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	s := openStore(t, t.TempDir(), WithClock(func() time.Time { return now }))
	server := "https://hub.example"
	if err := s.PrepareUsageIntent(ctx, server, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveRegisterResume(ctx, registerResumeOf(3, RegisterBasisTLS, RegisterAwaitingApproval)); err != nil {
		t.Fatal(err)
	}
	// The registration was ended and a new request filed: the choice does
	// not move to it.
	if err := s.SaveRegisterResume(ctx, registerResumeOf(4, RegisterBasisTLS, RegisterAwaitingApproval)); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	en := Enrollment{HubPub: pubKey(4), WorkerID: "work", Owner: "alice"}
	if err := s.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	if err := s.ConsumeUsageIntent(ctx, server, en.WorkerID, en.Owner, en.HubPub, 1); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.UsageRegistration(ctx, en.WorkerID); ok {
		t.Fatal("the choice of one request was carried to another")
	}
}

func TestUsageIntentUnboundStillExpires(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	s := openStore(t, t.TempDir(), WithClock(func() time.Time { return now }))
	server := "https://hub.example"
	if err := s.PrepareUsageIntent(ctx, server, ""); err != nil {
		t.Fatal(err)
	}
	now = now.Add(31 * time.Minute)
	en := Enrollment{HubPub: pubKey(5), WorkerID: "work", Owner: "alice"}
	if err := s.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	if err := s.ConsumeUsageIntent(ctx, server, en.WorkerID, en.Owner, en.HubPub, 1); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.UsageRegistration(ctx, en.WorkerID); ok {
		t.Fatal("an expired intent without a registration granted consent")
	}
}

// Gate finding 8: a registration that ends without an enrollment takes its
// usage intent with it, and a new join's fresh disclosure binds to the new
// request and survives its delayed approval (rejection or expiry, then a new
// join; also a new join while the old record is still there).
func TestUsageIntentNewJoinAfterAnEndedRegistration(t *testing.T) {
	ctx := context.Background()
	server := "https://hub.example"
	for _, ended := range []string{"deleted", "replaced"} {
		t.Run(ended, func(t *testing.T) {
			now := time.Now()
			s := openStore(t, t.TempDir(), WithClock(func() time.Time { return now }))
			if err := s.PrepareUsageIntent(ctx, server, ""); err != nil {
				t.Fatal(err)
			}
			if err := s.SaveRegisterResume(ctx, registerResumeOf(3, RegisterBasisTLS, RegisterAwaitingApproval)); err != nil {
				t.Fatal(err)
			}
			if ended == "deleted" {
				// Rejected or expired: the Hub ends the registration.
				if _, err := s.DeleteRegisterResume(ctx); err != nil {
					t.Fatal(err)
				}
				var n int
				_ = s.db.QueryRow(`SELECT COUNT(*) FROM usage_registration_intent`).Scan(&n)
				if n != 0 {
					t.Fatal("the ended registration kept its usage intent")
				}
			}
			// The new join discloses again and files a new request.
			if err := s.PrepareUsageIntent(ctx, server, ""); err != nil {
				t.Fatal(err)
			}
			if err := s.SaveRegisterResume(ctx, registerResumeOf(4, RegisterBasisTLS, RegisterAwaitingLogin)); err != nil {
				t.Fatal(err)
			}
			now = now.Add(48 * time.Hour)
			en := Enrollment{HubPub: pubKey(4), WorkerID: "work", Owner: "alice"}
			if err := s.SaveEnrollment(ctx, en); err != nil {
				t.Fatal(err)
			}
			if err := s.ConsumeUsageIntent(ctx, server, en.WorkerID, en.Owner, en.HubPub, 1); err != nil {
				t.Fatal(err)
			}
			if ok, _ := s.UsageRegistration(ctx, en.WorkerID); !ok {
				t.Fatal("the new join lost its disclosed usage choice")
			}
		})
	}
}

// Gate finding 8: a fresh disclosure while a registration already waits
// binds on the record's next write (the sign-in moves its state).
func TestUsageIntentBindsAWaitingRegistrationOnItsNextWrite(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	s := openStore(t, t.TempDir(), WithClock(func() time.Time { return now }))
	server := "https://hub.example"
	if err := s.SaveRegisterResume(ctx, registerResumeOf(3, RegisterBasisTLS, RegisterAwaitingLogin)); err != nil {
		t.Fatal(err)
	}
	if err := s.PrepareUsageIntent(ctx, server, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveRegisterResume(ctx, registerResumeOf(3, RegisterBasisTLS, RegisterAwaitingApproval)); err != nil {
		t.Fatal(err)
	}
	now = now.Add(48 * time.Hour)
	en := Enrollment{HubPub: pubKey(3), WorkerID: "work", Owner: "alice"}
	if err := s.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	if err := s.ConsumeUsageIntent(ctx, server, en.WorkerID, en.Owner, en.HubPub, 1); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.UsageRegistration(ctx, en.WorkerID); !ok {
		t.Fatal("the disclosure was not bound to the waiting registration")
	}
}
