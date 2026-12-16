package server

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/patrick-1984/ai-minion/internal/filexfer"
	"github.com/patrick-1984/ai-minion/internal/hub/files"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/updates"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// The normal updater owns the first attempt. Only a terminal Android
// permission refusal may be retried by an enrolled device owner.
type managedRecovery struct {
	submitted func(context.Context, store.AndroidUpdateAttempt) (bool, error)
	get       func(context.Context, updates.AndroidCandidate) (*os.File, error)
	serve     func(http.ResponseWriter, *http.Request, files.CallerLeg)
	ready     func(context.Context, string) bool
	proof     func(context.Context, store.AndroidUpdateAttempt) (bool, error)
}

func newManagedRecovery(env *Env, st *store.Store) *managedRecovery {
	cache, e1 := Require[*updates.APKCache](env)
	relay, e2 := Require[*files.Service](env)
	diag, e3 := Require[*workers.Diag](env)
	if e1 != nil || e2 != nil || e3 != nil {
		return nil
	}
	return &managedRecovery{get: cache.Get, serve: relay.ServeLeg, proof: st.VerifiedAndroidRecovery, submitted: st.AndroidRecoverySubmitted,
		ready: func(ctx context.Context, id string) bool {
			d, err := diag.Status(ctx, id)
			if err != nil || !d.Online || !d.DeviceLive {
				return false
			}
			var status struct {
				Controller struct {
					State        string
					Owner        bool `json:"device_owner"`
					WorkerUpdate int  `json:"worker_update"`
				}
			}
			if json.Unmarshal(d.DeviceStatus, &status) != nil || status.Controller.State != "ready" || !status.Controller.Owner || status.Controller.WorkerUpdate != 1 {
				return false
			}
			_, ok, err := st.AndroidController(ctx, id)
			return err == nil && ok
		}}
}

func (m *managedRecovery) confirmed(ctx context.Context, att store.AndroidUpdateAttempt) bool {
	if m == nil || att.RecoveryID == "" || att.State != store.AndroidAttemptAttention {
		return false
	}
	ok, err := m.proof(ctx, att)
	return err == nil && ok
}

func (a *appAutoUpdater) tryManagedRecovery(ctx context.Context, on workers.Online, att store.AndroidUpdateAttempt, c updates.AndroidCandidate) {
	if !on.HasFeature(proto.FeatureManagedUpdateIdleV1) || !on.HasFeature(proto.FeatureAndroidControllerV1) || on.Facts.UpdateBlock != "" || !a.recovery.ready(ctx, att.WorkerID) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	st, ok := a.status(ctx, att.Actor, att.WorkerID)
	if !ok || !managedAndroidFailure(st) || st.To != att.Tag || !androidRecoveryJobMatches(st, att) || !sameBuild(st.Running, on.Facts.Build) {
		return
	}
	// The caller's session list hides private sessions. Require a Worker
	// that reserves its own idle window before releasing the signed grant.
	if att.RecoveryID != "" {
		if att.NextAt.IsZero() || a.now().Before(att.NextAt) {
			return
		}
		if submitted, err := a.recovery.submitted(ctx, att); err != nil || submitted {
			return
		}
	} else {
		att.RecoveryID = a.newID()
	}
	// Count only pre-forwarding retries, independently of the ordinary updater.
	if att.RecoveryTries >= 3 {
		return
	}
	att.RecoveryTries++
	att.NextAt = a.now().Add(time.Duration(att.RecoveryTries) * 5 * time.Minute)
	if att.RecoveryTries == 3 {
		att.NextAt = time.Time{}
	}
	att.SentAt = a.now()
	att.Reason = "Android refused the ordinary update. Waiting for the managed update and reconnect."
	att, ok = a.store(ctx, att)
	if !ok {
		return
	}
	path, err := a.pushRecovery(ctx, att, c)
	if err == nil {
		policies, e := a.policies(ctx)
		t := a.resolve(on.Facts.Build, on.HasFeature(proto.FeatureSelfUpdateComponent))
		if e != nil || policies[att.WorkerID].Actor != att.Actor || !t.Verified || t.Tag != att.Tag || t.Candidate.SHA256 != att.SHA256 {
			err = errors.New("the device or update policy changed during staging")
		} else {
			args := ops.AppInstallArgs{WorkerID: att.WorkerID, Intent: ops.AppInstallIntentUpdateOnly, Path: path, SHA256: att.SHA256, SubmissionID: att.RecoveryID}.Unattended()
			res, sendErr := a.call(ctx, workers.CallRequest{Principal: principalOf(att.Actor), Op: ops.OpAppInstall, WorkerID: att.WorkerID, Args: args})
			result, accepted := res.(ops.AppInstallResult)
			if sendErr != nil || !accepted || (result.Outcome != ops.AppInstallInstalling && result.Outcome != ops.AppInstallInstalled) {
				err = errors.New("managed update submission was not confirmed")
			}
		}
	}
	if err != nil {
		att.Reason = "Managed update could not be confirmed. Check the device's app jobs before retrying."
		a.store(ctx, att)
		a.record(ctx, att.Actor, att.WorkerID, att.Tag, "failed", "auto=true managed=unconfirmed")
	}
}

// recoveryReceipt captures the bounded JSON receipt of the in-process file service.
type recoveryReceipt struct {
	bytes.Buffer
	header http.Header
	status int
}

func (r *recoveryReceipt) Header() http.Header    { return r.header }
func (r *recoveryReceipt) WriteHeader(status int) { r.status = status }

// pushRecovery uses ordinary file admission and the same commit gate as
// uploads from the Hub. Never overwrite an existing user file.
func (a *appAutoUpdater) pushRecovery(ctx context.Context, att store.AndroidUpdateAttempt, c updates.AndroidCandidate) (string, error) {
	file, err := a.recovery.get(ctx, c)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	bad := errors.New("managed update APK transfer was not verified")
	info, err := file.Stat()
	digest, decodeErr := hex.DecodeString(c.SHA256)
	if err != nil || info.Size() != c.Size || c.Size <= 0 || decodeErr != nil || len(digest) != 32 || c.SHA256 != att.SHA256 {
		return "", bad
	}
	md, err := filexfer.SingleFileManifest(c.Asset, c.Size, [32]byte(digest)).Digest()
	if err != nil {
		return "", err
	}
	p := principalOf(att.Actor)
	args := ops.FilePushArgs{Target: ops.Target{WorkerID: att.WorkerID}, Area: ops.FileAreaMinionFiles, Path: c.Asset, As: c.Asset, Kind: ops.FileKindFile, Size: c.Size, Entries: 1, SHA256: c.SHA256}
	v, err := a.call(ctx, workers.CallRequest{Principal: p, Op: ops.OpFilePush, WorkerID: att.WorkerID, Args: args})
	adm, ok := v.(ops.FileTransferResult)
	if err != nil || !ok || adm.Stage != ops.FileStageAdmitted || adm.LegToken == "" || !ops.ValidUUIDv7(adm.TransferID) {
		return "", bad
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPut, proto.FilesLegPath(adm.TransferID), io.LimitReader(file, c.Size))
	if err != nil {
		return "", bad
	}
	r.Header.Set("Content-Type", proto.ContentTypeFile)
	r.Header.Set(proto.HeaderLegToken, adm.LegToken)
	r.ContentLength = -1
	r.Trailer = http.Header{}
	r.Trailer.Set(proto.HeaderContentDigest, proto.FormatDigestField(digest))
	r.Trailer.Set(proto.HeaderReprDigest, proto.FormatDigestField(digest))
	r.Trailer.Set(proto.HeaderManifestDigest, proto.FormatDigestField(md[:]))
	w := &recoveryReceipt{header: http.Header{}}
	a.recovery.serve(w, r, files.CallerLeg{Identity: files.IdentityOf(p)})
	var rec ops.FileReceipt
	if w.status != http.StatusCreated || json.Unmarshal(w.Bytes(), &rec) != nil || rec.Validate() != nil || rec.Outcome != ops.OutcomeDelivered || rec.ManifestDigest != hex.EncodeToString(md[:]) || len(rec.Entries) != 1 {
		return "", bad
	}
	e := rec.Entries[0]
	if e.SkippedReason != "" || e.SHA256 != c.SHA256 || e.Size != c.Size || e.Path == "" || ops.CheckFilePath(e.Path, false) != nil {
		return "", bad
	}
	return e.Path, nil
}
