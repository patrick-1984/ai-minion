package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/filexfer"
	"github.com/patrick-1984/ai-minion/internal/hub/files"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/updates"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func TestManagedRecoveryDispatchAndProof(t *testing.T) {
	for _, scenario := range []string{"success", "no_controller", "different_attempt", "pending", "cancelled", "legacy", "store_failure", "tamper", "policy_change", "lost_response", "retry_upload", "unavailable"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			f := newAppFixture(oneRelease())
			f.online = f.online[:1]
			f.online[0].Features = append(f.online[0].Features, proto.FeatureAndroidControllerV1)
			if scenario != "legacy" {
				f.online[0].Features = append(f.online[0].Features, proto.FeatureManagedUpdateIdleV1)
			}
			slices.Sort(f.online[0].Features)
			body := []byte("signed APK bytes")
			digest := sha256.Sum256(body)
			sha := hex.EncodeToString(digest[:])
			file := filepath.Join(t.TempDir(), "staged.apk")
			if err := os.WriteFile(file, body, 0600); err != nil {
				t.Fatal(err)
			}
			candidate := updates.AndroidCandidate{Tag: "android-v0.35.9", Build: "v0.35.9", SHA256: sha, Size: int64(len(body)), Asset: "minion-android-0.35.9.apk"}
			target := updates.AndroidTarget{Tag: candidate.Tag, Build: candidate.Build, Candidate: candidate, Verified: true}
			id := ops.NewUUIDv7()
			f.db.rows["tablet"] = store.AndroidUpdateAttempt{WorkerID: "tablet", Actor: "admin-1", Build: target.Build, Tag: target.Tag, SHA256: sha, State: store.AndroidAttemptAttention, JobID: id, RequestID: id, SentAt: f.now.Add(-time.Hour)}
			code := 3
			f.status = ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, To: target.Tag, Running: "v0.35.0", AttemptID: id, ReasonCode: "os_permission_denied", Attempt: &ops.AndroidUpdateAttempt{ID: id, Final: true, OSStatus: &code, OSMessage: "INSTALL_FAILED_ABORTED: Permission denied"}}
			switch scenario {
			case "different_attempt":
				f.status.AttemptID = ops.NewUUIDv7()
			case "pending":
				f.status.State = ops.UpdateStateNeedsConfirmation
			case "cancelled":
				f.status.Attempt.CancelRequested = true
			case "store_failure":
				f.db.failPut = true
			}
			proof := false
			uploads, installs := 0, 0
			transfer := ops.NewUUIDv7()
			m := &managedRecovery{
				submitted: func(context.Context, store.AndroidUpdateAttempt) (bool, error) { return installs > 0, nil },
				ready:     func(context.Context, string) bool { return scenario != "no_controller" },
				proof:     func(context.Context, store.AndroidUpdateAttempt) (bool, error) { return proof, nil },
				get:       func(context.Context, updates.AndroidCandidate) (*os.File, error) { return os.Open(file) },
				serve: func(w http.ResponseWriter, r *http.Request, leg files.CallerLeg) {
					uploads++
					got, err := io.ReadAll(r.Body)
					if err != nil || string(got) != string(body) || r.Method != "PUT" || r.URL.Path != proto.FilesLegPath(transfer) || leg.Identity != files.IdentityOf(principalOf("admin-1")) || r.Header.Get(proto.HeaderLegToken) != "test-leg" {
						t.Fatal("wrong file handoff")
					}
					md, err := filexfer.SingleFileManifest(candidate.Asset, candidate.Size, digest).Digest()
					if err != nil || r.Trailer.Get(proto.HeaderManifestDigest) != proto.FormatDigestField(md[:]) || r.Trailer.Get(proto.HeaderContentDigest) != proto.FormatDigestField(digest[:]) {
						t.Fatal("bad transfer digest")
					}
					gotSHA := sha
					if scenario == "tamper" || scenario == "unavailable" || scenario == "retry_upload" && uploads == 1 {
						gotSHA = "different"
					}
					if scenario == "policy_change" {
						delete(f.pols, "tablet")
					}
					w.WriteHeader(http.StatusCreated)
					if err := json.NewEncoder(w).Encode(ops.FileReceipt{Outcome: ops.OutcomeDelivered, Files: 1, Bytes: candidate.Size, ManifestDigest: hex.EncodeToString(md[:]), Entries: []ops.FileTransferEntry{{Path: "copy-1.apk", SHA256: gotSHA, Size: candidate.Size}}}); err != nil {
						t.Fatal(err)
					}
				}}
			tick := func() {
				a := f.updater()
				a.newID = ops.NewUUIDv7
				a.resolve = func(string, bool) updates.AndroidTarget { return target }
				a.recovery = m
				a.call = func(_ context.Context, req workers.CallRequest) (any, error) {
					if req.WorkerID != "tablet" || req.Principal.UserID != "admin-1" {
						t.Fatal("wrong authority")
					}
					switch req.Op {
					case ops.OpWorkerUpdateStatus:
						return f.status, nil
					case ops.OpFilePush:
						args := req.Args.(ops.FilePushArgs)
						if args.Area != ops.FileAreaMinionFiles || args.Overwrite || args.SHA256 != sha || f.att().RecoveryID == "" {
							t.Fatal("unsafe or unreserved transfer")
						}
						return ops.FileTransferResult{Stage: ops.FileStageAdmitted, TransferID: transfer, LegToken: "test-leg"}, nil
					case ops.OpAppInstall:
						installs++
						args := req.Args.(ops.AppInstallArgs)
						if !args.IsUnattended() || args.EffectiveIntent() != ops.AppInstallIntentUpdateOnly || args.SHA256 != sha || args.APKPath() != "copy-1.apk" || args.SubmissionID != f.att().RecoveryID {
							t.Fatal("wrong managed submission")
						}
						if scenario == "lost_response" {
							return nil, errors.New("connection lost")
						}
						return ops.AppInstallResult{Outcome: ops.AppInstallInstalling}, nil
					}
					t.Fatalf("unexpected operation %s", req.Op)
					return nil, nil
				}
				a.tick(ctx)
			}
			tick()
			tick()
			if scenario == "retry_upload" || scenario == "unavailable" {
				reservation := f.att().RecoveryID
				if uploads != 1 || reservation == "" || installs != 0 {
					t.Fatal("no backoff after unsuccessful staging")
				}
				for range 4 {
					f.now = f.now.Add(time.Hour)
					tick()
				}
				if f.att().RecoveryID != reservation {
					t.Fatal("changed the original submission identity")
				}
				if scenario == "unavailable" {
					if uploads != 3 || installs != 0 {
						t.Fatal("unbounded retry or installation without receipt")
					}
				} else if uploads != 2 || installs != 1 {
					t.Fatal("did not recover from a failed transfer")
				}
				return
			}
			want := 0
			if scenario == "success" || scenario == "lost_response" {
				want = 1
			}
			if installs != want || uploads > 1 {
				t.Fatalf("uploads=%d installs=%d, want %d installs", uploads, installs, want)
			}
			if want == 0 {
				return
			}
			f.now = f.now.Add(time.Hour)
			tick()
			if installs != 1 || uploads != 1 {
				t.Fatal("retried a recorded job")
			}
			f.online[0].Facts.Build = target.Build
			tick()
			if f.att().State == store.AndroidAttemptSucceeded {
				t.Fatal("stale connection counted")
			}
			f.online[0].ConnectedAt = f.now.Add(time.Second)
			tick()
			if f.att().State == store.AndroidAttemptSucceeded {
				t.Fatal("missing proof counted")
			}
			proof = true
			tick()
			if f.att().State != store.AndroidAttemptSucceeded {
				t.Fatalf("not reconciled: %+v", f.att())
			}
		})
	}
}
