package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/desktop/rdpclient"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// WorkerCommand is the private entry point used by the same executable.
const WorkerCommand = "_rdp-worker"

// Failure carries a fixed diagnostic category only.
type Failure string

func (e Failure) Error() string { return string(e) }

const (
	unavailable  Failure = "unavailable"
	disconnected Failure = "disconnected"
	timeout      Failure = "timeout"
	busy         Failure = "busy"
)

type request struct {
	Secret      string                   `json:"secret,omitempty"`
	DialAddress string                   `json:"dial_address,omitempty"`
	Type        string                   `json:"type"`
	ID          uint64                   `json:"id"`
	Expires     int64                    `json:"expires"`
	DesktopID   string                   `json:"desktop,omitempty"`
	Address     string                   `json:"address,omitempty"`
	Open        *rdpclient.Config        `json:"open,omitempty"`
	Observe     *ops.RDPObserveArgs      `json:"observe,omitempty"`
	Input       *ops.RDPInputArgs        `json:"input,omitempty"`
	Set         *ops.RDPClipboardSetArgs `json:"set,omitempty"`
}

type reply struct {
	Type      string                  `json:"type"`
	ID        uint64                  `json:"id"`
	Err       Failure                 `json:"error,omitempty"`
	Peer      *rdpclient.Peer         `json:"peer,omitempty"`
	Info      *Info                   `json:"info,omitempty"`
	Frame     *ops.RDPObserveResult   `json:"frame,omitempty"`
	Write     *ops.WriteResult        `json:"write,omitempty"`
	Clipboard *ops.RDPClipboardResult `json:"clipboard,omitempty"`
}

// Info contains no display content. Revision is updated on observations.
type Info struct {
	Layout, Revision int64
	Width, Height    int
	rdpclient.State
}

// Process owns a single desktop, or a single credentials-free certificate
// inspection. Only the child holds the protocol state or decodes the peer.
type Process struct {
	ctx     context.Context
	stop    context.CancelFunc
	done    chan struct{}
	send    chan outbound
	id      string
	info    atomic.Pointer[Info]
	mu      sync.Mutex
	seq     uint64
	pending map[uint64]chan reply
	login   *credentialRequest
}

// Credentials have one possible destination, identified by the original
// pending open and the private pipe to its child. A request on an inspection
// process, a second request or a stale open fails the connection.
type credentialRequest struct {
	id  uint64
	ctx context.Context
	ask func() (string, error)
}

type outbound struct {
	ctx  context.Context
	wire []byte
}

func launch(id string) (*Process, error) {
	path, err := os.Executable()
	if err != nil {
		return nil, unavailable
	}
	ctx, stop := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, path, WorkerCommand)
	// Never inherit deployment secrets, provider settings, proxies or log
	// paths. Preserve the environment's public root certificate locations.
	cmd.Env = []string{"GOMAXPROCS=2", "GOMEMLIMIT=320MiB", "GOTRACEBACK=none"}
	for _, name := range []string{"SSL_CERT_FILE", "SSL_CERT_DIR", "SYSTEMROOT"} {
		if v := os.Getenv(name); v != "" {
			cmd.Env = append(cmd.Env, name+"="+v)
		}
	}
	cmd.Stderr = io.Discard
	in, err := cmd.StdinPipe()
	if err != nil {
		stop()
		return nil, unavailable
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		stop()
		_ = in.Close()
		return nil, unavailable
	}
	if err := cmd.Start(); err != nil {
		stop()
		_ = in.Close()
		_ = out.Close()
		return nil, unavailable
	}
	p := &Process{ctx: ctx, stop: stop, done: make(chan struct{}), send: make(chan outbound), id: id, pending: make(map[uint64]chan reply)}
	go p.writeLoop(in)
	go func() {
		p.readLoop(out)
		stop()
		_ = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

func (p *Process) writeLoop(w io.WriteCloser) {
	defer func() { _ = w.Close() }()
	for {
		select {
		case <-p.ctx.Done():
			return
		case out := <-p.send:
			if out.ctx.Err() != nil {
				continue
			}
			// A wedged decoder cannot block every further control action.
			watch := time.AfterFunc(5*time.Second, p.stop)
			n, err := w.Write(out.wire)
			watch.Stop()
			if err != nil || n != len(out.wire) {
				p.stop()
				return
			}
		}
	}
}

func (p *Process) readLoop(r io.Reader) {
	for {
		data, err := proto.ReadFrame(r, proto.StreamFrameLimit)
		if err != nil {
			return
		}
		var response reply
		if json.Unmarshal(data, &response) != nil {
			return
		}
		if response.Type == "rdp.credentials" {
			if !p.supplyCredentials(response.ID) {
				return
			}
			continue
		}
		if response.Type != "rdp.result" {
			return
		}
		if response.Info != nil {
			if prev := p.info.Load(); prev != nil && prev.Layout == response.Info.Layout {
				response.Info.Revision = max(response.Info.Revision, prev.Revision)
			}
			p.info.Store(response.Info)
		}
		if frame := response.Frame; frame != nil {
			prev := p.info.Load()
			if prev == nil || frame.DesktopID != p.id || frame.Layout != prev.Layout {
				response.Frame, response.Err = nil, Failure("stale_layout")
			} else if frame.Revision > prev.Revision {
				current := *prev
				current.Revision = frame.Revision
				p.info.Store(&current)
			}
		}
		if response.ID == 0 {
			continue
		}
		p.mu.Lock()
		ch := p.pending[response.ID]
		delete(p.pending, response.ID)
		p.mu.Unlock()
		if ch != nil {
			ch <- response
		}
	}
}

func (p *Process) supplyCredentials(id uint64) bool {
	p.mu.Lock()
	login := p.login
	p.login = nil
	ok := login != nil && login.id == id && p.pending[id] != nil && p.id != ""
	p.mu.Unlock()
	if !ok || login.ctx.Err() != nil || p.ctx.Err() != nil {
		return false
	}
	secret, err := login.ask()
	if err != nil || secret == "" || login.ctx.Err() != nil {
		return false
	}
	deadline, _ := login.ctx.Deadline()
	wire, err := proto.EncodeFrame(proto.StreamFrameLimit, request{
		ID: id, Type: "credentials", Expires: deadline.UnixMilli(), DesktopID: p.id, Secret: secret,
	})
	if err != nil {
		return false
	}
	select {
	case <-p.ctx.Done():
		return false
	case <-login.ctx.Done():
		return false
	case p.send <- outbound{login.ctx, wire}:
		return true
	}
}

// A call's waiting time is bounded independently of the remote server. Never
// replay a write after losing the response. A timeout after dispatch also
// tears down the child for a write, fencing late input to that generation.
func (p *Process) call(ctx context.Context, q request, limit time.Duration) (reply, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	ch := make(chan reply, 1)
	p.mu.Lock()
	if len(p.pending) >= 16 {
		p.mu.Unlock()
		return reply{}, busy
	}
	p.seq++
	q.ID = p.seq
	p.pending[q.ID] = ch
	if q.Type == "open" && q.Open != nil && q.Open.PasswordPrompt != nil {
		p.login = &credentialRequest{id: q.ID, ctx: ctx, ask: q.Open.PasswordPrompt}
	}
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.pending, q.ID)
		if p.login != nil && p.login.id == q.ID {
			p.login = nil
		}
		p.mu.Unlock()
	}()
	end, _ := ctx.Deadline()
	q.Expires = end.UnixMilli()
	q.DesktopID = p.id
	wire, err := proto.EncodeFrame(proto.StreamFrameLimit, q)
	if err != nil {
		return reply{}, Failure("input_invalid")
	}
	select {
	case <-ctx.Done():
		return reply{}, timeout
	case <-p.ctx.Done():
		return reply{}, disconnected
	case p.send <- outbound{ctx, wire}:
	}
	select {
	case result := <-ch:
		if result.Err != "" {
			return reply{}, result.Err
		}
		return result, nil
	case <-ctx.Done():
		if q.Input != nil || q.Set != nil {
			p.stop()
		} else if q.Observe != nil {
			p.cancelObservation(q.ID)
		}
		return reply{}, timeout
	case <-p.ctx.Done():
		// The inspection process normally exits immediately after replying.
		select {
		case result := <-ch:
			if result.Err != "" {
				return reply{}, result.Err
			}
			return result, nil
		default:
			return reply{}, disconnected
		}
	}
}

// Do not hold an observation slot for the full idle timeout when the
// viewer changes focus, closes or pauses. Expiry is the backstop.
func (p *Process) cancelObservation(id uint64) {
	wire, err := proto.EncodeFrame(proto.StreamFrameLimit, request{Type: "cancel", DesktopID: p.id, ID: id})
	if err != nil {
		return
	}
	select {
	case p.send <- outbound{p.ctx, wire}:
	default:
	}
}

// Inspect always uses a credential-free process. It cannot inherit any
// current connection, login data or cached certificate decision.
func Inspect(ctx context.Context, address, dialAddress string) (rdpclient.Peer, error) {
	p, err := launch("")
	if err != nil {
		return rdpclient.Peer{}, err
	}
	defer p.Close()
	r, err := p.call(ctx, request{Type: "inspect", Address: address, DialAddress: dialAddress}, 12*time.Second)
	if err != nil {
		return rdpclient.Peer{}, err
	}
	if r.Peer == nil {
		return rdpclient.Peer{}, unavailable
	}
	return *r.Peer, nil
}

func Connect(ctx context.Context, id string, cfg rdpclient.Config) (*Process, error) {
	if !ops.ValidUUIDv7(id) || cfg.Fingerprint == "" || cfg.PasswordPrompt == nil || cfg.Password != "" {
		return nil, Failure("input_invalid")
	}
	p, err := launch(id)
	if err != nil {
		return nil, err
	}
	r, err := p.call(ctx, request{Type: "open", Open: &cfg}, 24*time.Second)
	if err != nil || r.Info == nil || r.Info.Layout < 1 || r.Info.Width < 1 || r.Info.Height < 1 {
		p.Close()
		if err == nil {
			err = unavailable
		}
		return nil, err
	}
	return p, nil
}

func (p *Process) Info() Info {
	if current := p.info.Load(); current != nil {
		return *current
	}
	return Info{}
}

func (p *Process) Done() <-chan struct{} { return p.done }

func (p *Process) Close() {
	p.stop()
	<-p.done
}

func (p *Process) Observe(ctx context.Context, a ops.RDPObserveArgs) (ops.RDPObserveResult, error) {
	r, err := p.call(ctx, request{Type: "observe", Observe: &a}, time.Duration(a.WaitMS)*time.Millisecond+5*time.Second)
	if err != nil {
		return ops.RDPObserveResult{}, err
	}
	if r.Frame == nil || r.Frame.DesktopID != p.id {
		return ops.RDPObserveResult{}, disconnected
	}
	return *r.Frame, nil
}

func (p *Process) ReadClipboard(ctx context.Context) (string, error) {
	r, err := p.call(ctx, request{Type: "get"}, 4*time.Second)
	if err != nil {
		return "", err
	}
	if r.Clipboard == nil {
		return "", Failure("clipboard_unavailable")
	}
	return r.Clipboard.Text, nil
}
func (p *Process) Input(ctx context.Context, a ops.RDPInputArgs) ops.WriteResult {
	return p.effect(ctx, request{Type: "input", Input: &a})
}
func (p *Process) WriteClipboard(ctx context.Context, a ops.RDPClipboardSetArgs) ops.WriteResult {
	return p.effect(ctx, request{Type: "set", Set: &a})
}
func (p *Process) effect(ctx context.Context, q request) ops.WriteResult {
	r, err := p.call(ctx, q, 8*time.Second)
	if errors.Is(err, busy) {
		return refused("busy")
	}
	if err != nil || r.Write == nil || r.Write.Validate() != nil {
		return ops.WriteResult{Outcome: ops.OutcomeUnknown, Reason: "connection_lost"}
	}
	return *r.Write
}

func refused(reason string) ops.WriteResult {
	return ops.WriteResult{Outcome: ops.OutcomeFailedNotSent, Reason: reason}
}
