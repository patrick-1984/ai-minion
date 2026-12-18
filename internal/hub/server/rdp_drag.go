package server

import (
	"context"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// A drag is owned by a particular grant, not just its Worker name. Only a
// matching move/up can continue it. Recover a lost browser release at the
// last accepted coordinate, never across a change of layout or connection.
type rdpDrag struct {
	grant   rdpGrant
	release ops.RDPInputArgs
	until   time.Time
	timer   *time.Timer
}

const dragTimeout = 8 * time.Second

// trackDrag is called with the effect lane held after a confirmed input.
func (s *rdpBroker) trackDrag(d *rdpLease, g rdpGrant, in ops.RDPInputArgs) {
	switch in.Kind {
	case "down":
		d.drag = &rdpDrag{grant: g, release: ops.RDPInputArgs{
			// The release goes to the child by its own desktop ID.
			WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, DesktopID: d.procID,
			Layout: in.Layout, Button: in.Button, Kind: "up",
		}}
	case "up":
		if d.drag != nil {
			d.drag.timer.Stop()
			d.drag = nil
		}
		return
	case "move":
		if d.drag == nil {
			return
		}
		d.drag.timer.Stop()
	default:
		return
	}
	d.drag.release.X, d.drag.release.Y = in.X, in.Y
	d.drag.until = s.now().Add(dragTimeout)
	d.drag.timer = time.AfterFunc(dragTimeout, func() { s.checkDrag(d) })
}

// Revocation and timer callbacks use the same lane as caller actions. If
// a waiting callback sees a newer drag it checks its new deadline and grant.
func (s *rdpBroker) checkDrag(d *rdpLease) {
	select {
	case <-s.ctx.Done():
	case <-d.process.Done():
	case d.lane <- struct{}{}:
		defer func() { <-d.lane }()
		s.refreshDrag(d)
	}
}

// refreshDrag runs with the effect lane held. On uncertain cleanup the only
// safe continuation is a new connection.
func (s *rdpBroker) refreshDrag(d *rdpLease) bool {
	drag := d.drag
	if drag == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(s.ctx, 3*time.Second)
	defer cancel()
	// The lease's own authority rule: the creating browser for an unsaved
	// desktop, the definition and owner authority for a saved one.
	if d.process.Info().Layout != drag.release.Layout || !s.current(ctx, d) {
		drag.timer.Stop()
		d.drag = nil
		s.retire(d)
		return false
	}
	if s.now().Before(drag.until) && s.still(ctx, d, drag.grant) {
		return true
	}
	drag.timer.Stop()
	d.drag = nil
	if d.process.Input(ctx, drag.release).Outcome != ops.OutcomeDelivered {
		s.retire(d)
		return false
	}
	d.writerUntil = time.Time{}
	return true
}
