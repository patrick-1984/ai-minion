package workers

import (
	"context"
	"errors"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// OfflineGate runs a write only while a Worker has no live session and keeps
// the Worker from coming online until the write is done; *Registry implements
// it ([Registry.WhileOffline]).
type OfflineGate interface {
	WhileOffline(workerID string, fn func() error) (online bool, err error)
}

// AuditEnrollmentReissue is the audit action of worker_enrollment_reissue: the
// target is the Worker, the detail names the new invitation, never its code.
const AuditEnrollmentReissue = "worker.enrollment_reissue"

// ReissueEnrollment issues a repair code (H5) for a Worker that enrolled with
// an invitation code and never connected: the Hub committed the enrollment,
// the Worker never received the answer, and the code it used has ended. The
// new code is valid for [DefaultCodeValidity], has one use and the kind of the
// Worker, belongs to the Worker's owner and is bound to the Worker row and to
// the public key read from the row when the code is stored: only that key can
// use it, it gets its existing row back and nothing new is enrolled
// (store.Store.EnrollWithCode).
//
// The owner, an admin and a caller that manages the owner may issue it; a
// Worker of someone else is not_found. A Worker that has connected, was
// removed or was not enrolled with an invitation code is a conflict, and so is
// a Worker that is online: the code is stored while the registry keeps it from
// coming online.
func (s *Invitations) ReissueEnrollment(ctx context.Context, caller InvitationCaller, workerID string) (CodeCreated, error) {
	if err := caller.validate(); err != nil {
		return CodeCreated{}, err
	}
	if s.online == nil {
		return CodeCreated{}, errors.New("workers: the enrollment re-issue needs the registry of online Workers")
	}
	notFound := proto.NewError(proto.CodeNotFound, "no such Worker")
	w, err := s.st.WorkerByID(ctx, workerID)
	switch {
	case errors.Is(err, store.ErrWorkerNotFound):
		return CodeCreated{}, notFound
	case err != nil:
		return CodeCreated{}, err
	}
	if ok, err := caller.may(ctx, w.OwnerID); err != nil {
		return CodeCreated{}, err
	} else if !ok {
		return CodeCreated{}, notFound
	}
	var (
		row  store.InvitationCodeRow
		code identity.PairingCode
	)
	online, err := s.online.WhileOffline(w.ID, func() error {
		insert := func(ctx context.Context, r store.InvitationCodeRow, c identity.PairingCode) error {
			return s.st.InsertRepairInvitationCode(ctx, r, c, w.ID)
		}
		var err error
		row, code, err = s.makeCode(ctx, store.InvitationCodeRow{CreatorID: w.OwnerID, Kind: w.Kind, MaxUses: 1}, DefaultCodeValidity, insert)
		return err
	})
	switch {
	case online:
		return CodeCreated{}, proto.NewError(proto.CodeConflict, "this Worker is online; a new invitation code is issued only while it is offline")
	case errors.Is(err, store.ErrWorkerNotFound):
		return CodeCreated{}, notFound
	case errors.Is(err, store.ErrRepairNotAllowed):
		return CodeCreated{}, proto.NewError(proto.CodeConflict,
			"this Worker cannot get a new invitation code: it has connected before, it was removed, or it was not enrolled with an invitation code")
	case err != nil:
		return CodeCreated{}, err
	}
	s.recordDetail(ctx, caller, AuditEnrollmentReissue, w.ID, "code_issued", "invitation="+row.ID)
	return codeCreated(row, code), nil
}
