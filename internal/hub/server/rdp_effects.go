package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// The live desktop is the only replay domain. Reconnecting always gives a
// new ID. Neither clipboard bytes nor the hashes of individual keystrokes
// are written to the Hub's persistent operation receipt table.
type rdpReceipt struct {
	digest  [sha256.Size]byte
	until   time.Time
	outcome ops.WriteResult
}

func (s *rdpBroker) still(ctx context.Context, d *rdpLease, g rdpGrant) bool {
	current, ok := s.allowed(ctx, d, g.actor)
	return ok && current == g
}

func (s *rdpBroker) observe(ctx context.Context, a rdpActor, args ops.RDPObserveArgs) (ops.RDPObserveResult, error) {
	frame, _, _, err := s.observeLease(ctx, a, args)
	return frame, err
}

// observeLease observes and returns the lease and grant the frame was
// admitted under, for the recheck at the reply boundary.
func (s *rdpBroker) observeLease(ctx context.Context, a rdpActor, args ops.RDPObserveArgs) (ops.RDPObserveResult, *rdpLease, rdpGrant, error) {
	var empty ops.RDPObserveResult
	d, g, err := s.resolve(ctx, a, args.DesktopID)
	if err != nil {
		return empty, nil, g, err
	}
	// The child knows only its own private desktop ID.
	child := args
	child.DesktopID = d.procID
	frame, err := d.process.Observe(ctx, child)
	if err != nil {
		return empty, nil, g, rdpFailure(err)
	}
	// A long poll does not keep its original authorization alive. The
	// final check and the release of the pixels hold the desktop's
	// revocation barrier: a revocation completes only after it.
	d.offers.RLock()
	defer d.offers.RUnlock()
	if !s.still(ctx, d, g) {
		return empty, nil, g, rdpDenied()
	}
	if frame.DesktopID != d.procID || frame.Layout != d.process.Info().Layout {
		return empty, nil, g, rdpError("stale_layout")
	}
	if s.hookRelease != nil {
		s.hookRelease()
	}
	// A saved live desktop has a public ID of its own.
	frame.DesktopID = d.id
	return frame, d, g, nil
}

func (s *rdpBroker) clipboard(ctx context.Context, a rdpActor, id string) (string, error) {
	text, _, _, err := s.clipboardLease(ctx, a, id)
	return text, err
}

// clipboardLease reads the clipboard and returns the lease and grant the
// text was admitted under, for the recheck at the reply boundary.
func (s *rdpBroker) clipboardLease(ctx context.Context, a rdpActor, id string) (string, *rdpLease, rdpGrant, error) {
	d, g, err := s.resolve(ctx, a, id)
	if err != nil {
		return "", nil, g, err
	}
	if !g.clipRead {
		return "", nil, g, rdpDenied()
	}
	text, err := d.process.ReadClipboard(ctx)
	if err != nil {
		return "", nil, g, rdpFailure(err)
	}
	// The admitted grant is checked again and the text released under the
	// revocation barrier, so a revocation that completes has no reply of
	// the old grant still to come.
	d.offers.RLock()
	defer d.offers.RUnlock()
	if !s.still(ctx, d, g) {
		return "", nil, g, rdpDenied()
	}
	s.recordGrant(ctx, a, ops.OpRDPClipboardGet, d, g, "success")
	if s.hookRelease != nil {
		s.hookRelease()
	}
	return text, d, g, nil
}

func rdpRefused(reason string) ops.WriteResult {
	return ops.WriteResult{Outcome: ops.OutcomeFailedNotSent, Reason: reason}
}

func (s *rdpBroker) write(ctx context.Context, a rdpActor, op, id, requestID string, args any) (ops.WriteResult, error) {
	d, g, err := s.resolve(ctx, a, id)
	if err != nil {
		return ops.WriteResult{}, err
	}
	// A clipboard offer needs control and clipboard write on its desktop.
	if !g.control || op != ops.OpRDPInput && !g.clipWrite {
		return ops.WriteResult{}, rdpDenied()
	}
	// A copy captures its source grant now, before it queues: the pair of
	// grants admitted here is the only one it may read, offer or replay
	// under.
	var source *rdpLease
	var sourceGrant rdpGrant
	if v, ok := args.(*ops.RDPClipboardCopyArgs); ok {
		source, sourceGrant, err = s.resolve(ctx, a, v.DesktopID)
		if err != nil || !sourceGrant.clipRead {
			return ops.WriteResult{}, rdpDenied()
		}
	}
	// Serialize the clipboard and keyboard. A bounded wait avoids old
	// pointer events accumulating behind a slow or unavailable server.
	wait := time.NewTimer(2 * time.Second)
	defer wait.Stop()
	select {
	case <-ctx.Done():
		return rdpRefused("timeout"), nil
	case <-wait.C:
		return rdpRefused("writer_busy"), nil
	case d.lane <- struct{}{}:
	}
	defer func() { <-d.lane }()
	if !s.still(ctx, d, g) || source != nil && !s.still(ctx, source, sourceGrant) {
		return ops.WriteResult{}, rdpDenied()
	}
	body, err := json.Marshal(args)
	if err != nil {
		return rdpRefused("input_invalid"), nil
	}
	digest := sha256.New()
	for _, x := range []string{op, a.owner.user, a.owner.session, a.worker, g.id, g.revision, g.lease, sourceGrant.id, sourceGrant.revision, sourceGrant.lease} {
		_, _ = digest.Write([]byte(x))
		_, _ = digest.Write([]byte{0})
	}
	_, _ = digest.Write(body)
	sum := [sha256.Size]byte(digest.Sum(nil))
	now := s.now()
	if now.After(d.pruneAt) {
		for id, r := range d.receipts {
			if !now.Before(r.until) {
				delete(d.receipts, id)
			}
		}
		d.pruneAt = now.Add(time.Minute)
	}
	if r, ok := d.receipts[requestID]; ok && now.Before(r.until) {
		if r.digest != sum {
			return ops.WriteResult{}, proto.NewError(proto.CodeConflict, "The request ID already names a different desktop operation.")
		}
		return r.outcome, nil
	}
	if len(d.receipts) >= 24000 {
		return rdpRefused("rate_limited"), nil
	}
	if !s.refreshDrag(d) {
		return rdpRefused("connection_lost"), nil
	}
	in, _ := args.(*ops.RDPInputArgs)
	if d.drag != nil {
		if d.drag.grant != g || in == nil || in.Kind != "move" && in.Kind != "up" {
			return rdpRefused("writer_busy"), nil
		}
		if in.Layout != d.drag.release.Layout || in.Kind == "up" && in.Button != d.drag.release.Button {
			return rdpRefused("input_invalid"), nil
		}
	} else if in != nil && in.Kind == "up" {
		return rdpRefused("input_invalid"), nil
	}
	if d.writer != a && now.Before(d.writerUntil) {
		return rdpRefused("writer_busy"), nil
	}

	var set *ops.RDPClipboardSetArgs
	switch v := args.(type) {
	case *ops.RDPClipboardSetArgs:
		set = v
	case *ops.RDPClipboardCopyArgs:
		text, err := source.process.ReadClipboard(ctx)
		if err != nil {
			return ops.WriteResult{}, rdpFailure(err)
		}
		set = &ops.RDPClipboardSetArgs{WriteArgs: v.WriteArgs, DesktopID: id, Text: text}
		if set.Validate() != nil {
			return rdpRefused("clipboard_unavailable"), nil
		}
	}
	if source != nil {
		// Revocation can still win during the read. Once both checks
		// pass, a source withdrawal waits for this bounded submission.
		// Opposite-direction copies never need each other's effect lane.
		source.offers.RLock()
		defer source.offers.RUnlock()
	}
	// Authorization may change during the clipboard request. Do not
	// perform the destination half without rechecking the transfer.
	if !s.still(ctx, d, g) || source != nil && !s.still(ctx, source, sourceGrant) {
		return ops.WriteResult{}, rdpDenied()
	}
	if ctx.Err() != nil {
		return rdpRefused("timeout"), nil
	}
	rec := rdpReceipt{digest: sum, until: now.Add(10 * time.Minute), outcome: ops.WriteResult{Outcome: ops.OutcomeUnknown, Reason: "connection_lost"}}
	d.receipts[requestID] = rec
	d.writer = a
	// Every effect is audited with the grants that admitted it.
	defer func() { s.recordWrite(ctx, a, op, d, g, source, sourceGrant, rec.outcome) }()
	if set != nil {
		// The child knows only its own private desktop ID.
		offer := *set
		offer.DesktopID = d.procID
		rec.outcome = d.process.WriteClipboard(ctx, offer)
	} else {
		child := *in
		child.DesktopID = d.procID
		rec.outcome = d.process.Input(ctx, child)
		switch rec.outcome.Outcome {
		case ops.OutcomeDelivered:
			s.trackDrag(d, g, *in)
		case ops.OutcomeUnknown:
			// A possibly held button or modifier cannot leak into a later action.
			s.retire(d)
		}
	}
	d.writerUntil = s.now().Add(2 * time.Second)
	d.receipts[requestID] = rec
	return rec.outcome, nil
}
