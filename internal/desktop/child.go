package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/desktop/canvas"
	"github.com/patrick-1984/ai-minion/internal/desktop/rdpclient"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// ServeChild is the private binary worker. Only bounded observations may
// run concurrently. All protocol I/O, including clipboard, is serialized by
// this goroutine. No callback or protocol diagnostic is logged.
func ServeChild(parent context.Context, in io.Reader, out io.Writer) {
	ctx, stop := context.WithCancel(parent)
	defer stop()
	go watchDecoderMemory(ctx, stop)
	requests := make(chan request, 16)
	go func() {
		defer stop()
		for {
			data, err := proto.ReadFrame(in, proto.StreamFrameLimit)
			if err != nil {
				return
			}
			var req request
			if json.Unmarshal(data, &req) != nil || req.ID == 0 {
				return
			}
			select {
			case requests <- req:
			case <-ctx.Done():
				return
			}
		}
	}()
	var output sync.Mutex
	send := func(r reply) {
		if r.Type == "" {
			r.Type = "rdp.result"
		}
		output.Lock()
		defer output.Unlock()
		if err := proto.WriteFrame(out, proto.StreamFrameLimit, r); err != nil {
			stop()
		}
	}
	var start request
	select {
	case <-ctx.Done():
		return
	case start = <-requests:
	}
	if start.Expires <= time.Now().UnixMilli() {
		send(reply{ID: start.ID, Err: timeout})
		return
	}
	if start.Type == "inspect" && start.Open == nil {
		peer, err := rdpclient.InspectAt(ctx, start.Address, start.DialAddress)
		send(reply{ID: start.ID, Peer: &peer, Err: Failure(rdpclient.ErrorCode(err))})
		return
	}
	if start.Type != "open" || start.Open == nil || !ops.ValidUUIDv7(start.DesktopID) {
		return
	}
	id := start.DesktopID
	start.Open.PasswordPrompt = func() (string, error) {
		send(reply{Type: "rdp.credentials", ID: start.ID})
		deadline, cancel := context.WithDeadline(ctx, time.UnixMilli(start.Expires))
		defer cancel()
		select {
		case <-deadline.Done():
			return "", timeout
		case q := <-requests:
			if q.ID != start.ID || q.DesktopID != id || q.Type != "credentials" ||
				q.Expires != start.Expires || deadline.Err() != nil {
				return "", disconnected
			}
			return q.Secret, nil
		}
	}
	board := canvas.New(id)
	defer board.Close()
	c, err := rdpclient.Open(ctx, *start.Open, board.Paint)
	start.Open = nil
	if err != nil {
		send(reply{ID: start.ID, Err: Failure(rdpclient.ErrorCode(err))})
		return
	}
	defer func() { _ = c.Close() }()
	current := func() Info {
		l, v, w, h := board.Geometry()
		return Info{Layout: l, Revision: v, Width: w, Height: h, State: c.State()}
	}
	last := current()
	send(reply{ID: start.ID, Info: &last})
	var polls sync.Mutex
	slots := make(map[uint64]context.CancelFunc)
	for ctx.Err() == nil {
		// Even during a continuous input burst, pump the network between
		// actions so that a resize or a disconnect takes effect promptly.
		wait := 12 * time.Millisecond
		if len(requests) > 0 {
			wait = time.Millisecond
		}
		if err := c.Pump(wait); err != nil {
			return
		}
		info := current()
		if last.Layout != info.Layout || last.State != info.State {
			send(reply{Info: &info})
			last = info
		}
		var q request
		select {
		case q = <-requests:
		default:
			continue
		}
		if q.Type == "cancel" && q.DesktopID == id {
			polls.Lock()
			if cancel := slots[q.ID]; cancel != nil {
				cancel()
			}
			polls.Unlock()
			continue
		}
		if q.DesktopID != id || time.Now().UnixMilli() >= q.Expires {
			send(reply{ID: q.ID, Err: timeout})
			continue
		}
		if q.Type == "observe" && q.Observe != nil {
			polls.Lock()
			if len(slots) >= 5 || slots[q.ID] != nil {
				polls.Unlock()
				send(reply{ID: q.ID, Err: busy})
				continue
			}
			view, cancel := context.WithDeadline(ctx, time.UnixMilli(q.Expires))
			slots[q.ID] = cancel
			polls.Unlock()
			go func() {
				defer cancel()
				frame, err := board.Observe(view, *q.Observe)
				polls.Lock()
				delete(slots, q.ID)
				polls.Unlock()
				if err != nil {
					send(reply{ID: q.ID, Err: frameFailure(err)})
					return
				}
				send(reply{ID: q.ID, Frame: &frame})
			}()
			continue
		}
		res := reply{ID: q.ID, Info: &info}
		switch {
		case q.Type == "input" && q.Input != nil:
			a := q.Input
			var w ops.WriteResult
			switch {
			case a.DesktopID != id || a.Validate() != nil:
				w = refused("input_invalid")
			case a.Layout != info.Layout:
				w = refused("stale_layout")
			case a.Revision != 0 && a.Revision != info.Revision:
				w = refused("stale_revision")
			case a.X >= info.Width || a.Y >= info.Height:
				w = refused("input_invalid")
			default:
				w = c.Input(*a)
			}
			res.Write = &w
		case q.Type == "set" && q.Set != nil:
			if q.Set.DesktopID != id || q.Set.Validate() != nil {
				res.Err = "input_invalid"
				break
			}
			w := c.WriteClipboard(q.Set.Text)
			res.Write = &w
		case q.Type == "get":
			text, err := c.ReadClipboard()
			res.Err = Failure(rdpclient.ErrorCode(err))
			if err == nil {
				res.Clipboard = &ops.RDPClipboardResult{Text: text}
			}
		default:
			res.Err = "input_invalid"
		}
		send(res)
	}
}

func frameFailure(err error) Failure {
	switch {
	case errors.Is(err, canvas.ErrClosed):
		return disconnected
	case errors.Is(err, ops.ErrInvalidArgument):
		return "input_invalid"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return timeout
	default:
		return unavailable
	}
}
