package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/version"
	"github.com/patrick-1984/ai-minion/internal/worker/devctl"
	"github.com/patrick-1984/ai-minion/internal/worker/localapi"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term/claude"
)

// Module name and start order of the local control socket. It starts after the
// core module, whose [Executor] it serves.
const (
	// ModuleLocalAPI serves the local control socket (AD-22).
	ModuleLocalAPI = "localapi"
	// OrderLocalAPI is the start order of the local socket module.
	OrderLocalAPI = 200
)

func init() {
	if err := RegisterLocalAPI(DefaultRegistry); err != nil {
		panic(err)
	}
}

// localAPIDeps are the seams of the module that tests replace.
type localAPIDeps struct {
	socketPath func() (string, error)
	// endpointPath is the socket of the Worker of a Claude app installation
	// (managed_host claude), named after its state directory.
	endpointPath func(stateDir string) (string, error)
	listen       func(path string) (net.Listener, error)
}

func defaultLocalAPIDeps() localAPIDeps {
	return localAPIDeps{
		socketPath: func() (string, error) { return localapi.SocketPath(config.SystemPathEnv()) },
		endpointPath: func(stateDir string) (string, error) {
			return localapi.EndpointSocketPath(config.SystemPathEnv(), stateDir)
		},
		listen: localapi.Listen,
	}
}

// RegisterLocalAPI registers the local socket module on r. It requires the
// *Executor of the core module and serves it on <runtime dir>/worker.sock, so
// that the CLI, `mn` and Solo MCP work without any network listener (AD-22).
// A second Worker of the same user fails to start rather than take the socket
// over. On Windows the socket is the named pipe of the user (localapi.Listen).
// Where neither exists the module logs a warning and the Worker runs without a
// local socket.
func RegisterLocalAPI(r *Registry) error {
	return r.Register(ModuleLocalAPI, OrderLocalAPI, defaultLocalAPIDeps().start)
}

func (d localAPIDeps) start(_ context.Context, env *Env) (StopFunc, error) {
	ex, err := Require[*Executor](env)
	if err != nil {
		return nil, err
	}
	log := env.Settings().logger()

	// The Worker of a Claude app installation serves the socket of its
	// installation, never the per-user socket of the normal Worker.
	app, _ := lookupService[*claude.Host](env.rt)
	var path string
	if app != nil {
		path, err = d.endpointPath(env.Settings().StateDir)
	} else {
		path, err = d.socketPath()
	}
	if err != nil {
		return nil, fmt.Errorf("find the local control socket path: %w", err)
	}
	l, err := d.listen(path)
	if errors.Is(err, localapi.ErrUnsupported) {
		log.Warn("the local control socket is not available on this system; the CLI cannot reach this Worker locally")
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// The connector is optional here: it starts earlier (same order, name
	// sorts first) in a real Worker, and a Worker without one reports an idle
	// connector.
	conn, _ := lookupService[*Connector](env.rt)
	enrollments, _ := lookupService[*Enrollments](env.rt)
	hostInfo, _ := lookupService[*SessionHostInfo](env.rt)
	health, _ := lookupService[*SessionListHealth](env.rt)
	pause, _ := lookupService[*PauseService](env.rt)
	registration, _ := lookupService[*RegistrationStatus](env.rt)
	// The policy log of the access maps (epic E4) is in the Worker store.
	var policyLog PolicyLogReader
	if st, ok := lookupService[*store.Store](env.rt); ok && st != nil {
		policyLog = st
	}
	instance := env.rt.Instance()
	daemon := &LiveDaemon{Instance: instance, Version: version.Version, StartedAt: env.rt.StartedAt(), PID: os.Getpid()}
	live := LiveStatusSource{Name: env.Settings().Name, Daemon: daemon, Registration: registration, Connector: conn, Policy: ex.Policy(),
		RunMode: workerRunMode(), Host: hostInfo, Health: health, LogSinks: env.Settings().LogSinks, Pause: pause}
	if app != nil {
		// The Claude app's tools say "connected" only once the Hub knows
		// the calling connection's session (a grant names it).
		rt := env.rt
		live.HubSessions = func() []string {
			pub, ok := lookupService[*EventPublisher](rt)
			if !ok {
				return nil
			}
			list, err := app.ListSessions(context.Background())
			if err != nil {
				return nil
			}
			var out []string
			for _, s := range list {
				if pub.Published(s.Name) {
					out = append(out, s.Name)
				}
			}
			return out
		}
	}
	if svc := ex.DeviceControl(); svc != nil {
		live.DeviceControl = func(ctx context.Context) *ops.DeviceControlStatus {
			st := toOpsStatus(svc.Report(ctx))
			return &st
		}
	}
	// The pipe module starts before this one. Without it the pipe ops are
	// refused here and never reach the executor, whose pipe_send is the
	// Hub-origin write (exec_pipe.go).
	pipeSvc, _ := lookupService[*PipeService](env.rt)
	// The call client of the Hub links starts after this module: it is looked
	// up for every forwarded request.
	calls := func() PipeCaller {
		if cc, ok := lookupService[*CallClient](env.rt); ok && cc != nil {
			return cc
		}
		return nil
	}
	// F06: the executor reports the local writes it runs to the Hub.
	ex.OnLocalWrite(newLocalReporter(calls, log).Enqueue)
	// The receipts of this Worker's pulls wait in the outbox until the Hub
	// acknowledges them, across connections and restarts (FR-15).
	receipts := NewReceiptOutbox(env.Settings().StateDir, func(ctx context.Context, a ops.FileReceiptArgs) error {
		cc, ok := calls().(*CallClient)
		if !ok || cc == nil {
			return apiErr(proto.CodeWorkerOffline, "", "no Hub connection")
		}
		return cc.Do(ctx, ops.OpFileReceipt, a, nil)
	}, log)
	if conn != nil {
		conn.OnLink("file-receipts", receipts.Serve)
	}
	srv, err := localapi.New(localapi.Config{
		Executor: localExecutor{
			ex: ex, log: log, live: live, stateDir: env.Settings().StateDir, pipe: pipeSvc, calls: calls, stop: env.RequestStop,
			rdpDisabled: !supportsRDPForward(env.Settings().Managed),
			app:         app, appHub: claudeHubOf(env.Settings()), takeover: appTakeover(app, claudeLaunchStarted()),
			instance: instance, enrollments: enrollments, pause: pause, receipts: receipts, conn: conn, registration: registration,
			policyLog: policyLog,
			master: func() masterFiles {
				if m := masterFeature(env); m != nil {
					return m.files
				}
				return nil
			},
			masterApps: func() masterFiles {
				if m := masterFeature(env); m != nil {
					return m.apps
				}
				return nil
			},
		},
		Logger: log,
	})
	if err != nil {
		_ = l.Close()
		return nil, err
	}
	go func() {
		if err := srv.Serve(l); err != nil {
			log.Error("local control socket stopped", "error", err)
		}
	}()
	log.Info("local control socket listening", "socket", path)
	return func(ctx context.Context) error { return srv.Close(ctx) }, nil
}

// localExecutor adapts the Worker [Executor] to the localapi port.
type localExecutor struct {
	ex  *Executor
	log *slog.Logger
	// live and stateDir answer OpLocalStatus, which is served here and never
	// reaches the Executor (it is not a catalog op).
	live     LiveSource
	stateDir string
	// Online Hub checks use the running Worker's enrollment and lifecycle lock.
	instance    string
	enrollments *Enrollments
	// pipe serves the pipe ops of a local call (Story 7.3); nil refuses them.
	pipe *PipeService
	// calls returns the call client that forwards a session-control request
	// to the Hub (SC-5, local_forward.go), or nil when there is none.
	calls func() PipeCaller
	// rdpDisabled belongs to managed builds without a desktop client surface.
	rdpDisabled bool
	// stop asks the runtime to stop the Worker (OpLocalStop); nil refuses it.
	stop func()
	// pause is the pause of the Hub traffic (OpLocalPause); nil refuses it.
	pause *PauseService
	// conn is the Hub connector (OpLocalReconnect); nil refuses it. It also
	// holds the access map that OpLocalAccess shows.
	conn *Connector
	// registration is the registration of this Worker
	// (OpLocalRegisterChoose); nil refuses the choice.
	registration *RegistrationStatus
	// policyLog is the log of the access maps (OpLocalAccess); nil shows no
	// rows.
	policyLog PolicyLogReader
	// receipts is the outbox of the receipts of this Worker's pulls
	// (files_receipts.go); nil sends each receipt once.
	receipts *ReceiptOutbox
	// master returns the master lane's sender of a calling session's file
	// ops (files.v1, WP12), or nil when there is none; looked up per call.
	master func() masterFiles
	// masterApps returns the master lane's sender of a calling session's app
	// install ops (v0.25.0), or nil; looked up per call.
	masterApps func() masterFiles
	// app is the session host of the Worker of a Claude app installation
	// (claude_endpoint.go), nil for every other Worker; appHub is the Hub
	// address that Worker started with.
	app    *claude.Host
	appHub string
	// takeover orders the extension processes of that installation that
	// attach with other settings (claude_endpoint.go); nil for every other
	// Worker.
	takeover *claudeTakeover
}

// appTakeover is the [claudeTakeover] of the Worker of a Claude app
// installation, nil for every other Worker.
func appTakeover(app *claude.Host, launcherStarted int64) *claudeTakeover {
	if app == nil {
		return nil
	}
	return newClaudeTakeover(launcherStarted)
}

func (l localExecutor) openCodexMonitor(ctx context.Context, rq localapi.Request, progress func(json.RawMessage)) (json.RawMessage, error) {
	if l.app != nil || l.ex == nil || !l.ex.handles(ops.OpUsageMaintenance) {
		return nil, apiErr(proto.CodeUnsupportedOp, "", "dedicated Codex monitors require a supported Linux Worker")
	}
	if l.pause != nil && l.pause.Paused() {
		return nil, pauseRefusal()
	}
	return l.ex.codexMonitors.open(ctx, l.ex, rq, progress)
}

func (l localExecutor) Execute(ctx context.Context, rq localapi.Request, progress func(json.RawMessage)) (json.RawMessage, error) {
	if base, _ := localapi.SplitOp(rq.Op); base == ops.OpUsageMaintenance || base == ops.OpUsageContextClear || base == ops.OpHarnessUpdates {
		return nil, l.protoError(base, apiErr(proto.CodeForbidden, "", "only the Hub usage scheduler can request harness maintenance"))
	}
	if rq.Op == OpLocalCodexMonitor {
		raw, err := l.openCodexMonitor(ctx, rq, progress)
		return raw, l.protoError(rq.Op, err)
	}
	// A capability-qualified request ("answer+answer.reviewed", see
	// localapi.QualifiedOp) states what the client relies on. It is checked here,
	// before anything is decided or done, against what this Worker really
	// implements; the suffix is then dropped. An older Worker never gets here: it
	// does not know the qualified name and refuses it as an unsupported operation.
	if base, need := localapi.SplitOp(rq.Op); len(need) > 0 {
		// The local socket also forwards session control (local_forward.go).
		// So does it app installs on another Worker (local_apps.go).
		have := proto.NormaliseFeatures(append(l.ex.Features(), proto.FeatureSessionForward, proto.FeatureAppInstallForward, proto.FeatureAppInstallCancelForward))
		if l.app != nil && forwardsToHub(base, rq.Args, l.ex.policy.WorkerID()) {
			// The Worker of a Claude app serves no write itself: it sends a
			// request that names another Worker on to the Hub unchanged, and
			// the Hub checks what the request needs against that Worker
			// (ops.RequiredFeatures). What it forwards is not limited by what
			// it serves as a target.
			have = proto.NormaliseFeatures(append(have, claudeForwardFeatures...))
		}
		for _, f := range need {
			if f == proto.FeatureRDPForward && ops.RDPClientOp(base) && !l.rdpDisabled {
				continue
			}
			if f == proto.FeatureFilesWorkerGrantV1 && ops.IsWorkerScopedFileOp(base, rq.Args) && l.ex.filesAnnounced() {
				// The local caller can forward this area even if it has no
				// Minion files folder of its own.
				continue
			}
			if !proto.HasFeature(have, f) {
				return nil, l.protoError(base, apiErr(proto.CodeUnsupportedOp, "", fmt.Sprintf("this Worker does not announce the feature %q that %s needs; nothing was sent", f, base)))
			}
		}
		rq.Op = base
	}
	if l.rdpDisabled && ops.RDPClientOp(rq.Op) {
		return nil, l.protoError(rq.Op, apiErr(proto.CodeUnsupportedOp, "", "this Worker does not serve desktop operations"))
	}
	if l.app != nil {
		// The Worker of a Claude app installation: its local socket serves
		// the attachments of the app's connections and their session work
		// only (claude_endpoint.go).
		if rq.Op == OpLocalAttach {
			raw, err := l.attach(ctx, rq.Args, progress)
			return raw, l.protoError(rq.Op, err)
		}
		if !claudeLocalOps[rq.Op] {
			return nil, l.protoError(rq.Op, apiErr(proto.CodeUnsupportedOp, "", "the Worker of a Claude app does not serve this operation"))
		}
		if !claudeOwnOps[rq.Op] && !forwardsToHub(rq.Op, rq.Args, l.ex.policy.WorkerID()) {
			// Session work on the app's own connections would skip the
			// Hub's grant decision: it is not served to the extension
			// (drift v3 item 3). minion_status names the calling
			// connection; the Hub reads these sessions with a grant.
			return nil, l.protoError(rq.Op, apiErr(proto.CodeUnsupportedOp, "",
				"the sessions of this Claude app are not served to its own tools; name another Worker (workers_list), or call minion_status for this connection"))
		}
		if rq.Pane != "" {
			defer l.app.Begin(rq.Pane)()
		}
	}
	if rq.Op == OpLocalStop {
		if l.stop == nil {
			return nil, l.protoError(rq.Op, apiErr(proto.CodeUnsupportedOp, "", "this Worker cannot be stopped over its control socket"))
		}
		// An installer may have inspected a foreground Worker just before
		// another instance took over this socket. Only stop the inspected one.
		var args struct {
			Instance string `json:"instance"`
			// Reason is the planned close reason the Hub is told
			// (proto.Closing*: stop, restart); empty means stop.
			Reason string `json:"reason"`
		}
		if len(rq.Args) != 0 {
			if err := json.Unmarshal(rq.Args, &args); err != nil {
				return nil, l.protoError(rq.Op, apiErr(proto.CodeInvalidArgument, "", "invalid stop request"))
			}
			if args.Instance != "" && args.Instance != l.instance {
				return nil, l.protoError(rq.Op, apiErr(proto.CodeConflict, "", "the running Worker changed"))
			}
		}
		if l.conn != nil && args.Reason != "" {
			l.conn.SetCloseReason(args.Reason)
		}
		// Reply first: the stop closes this socket.
		go func() { time.Sleep(200 * time.Millisecond); l.stop() }()
		return json.RawMessage(`{"stopping":true}`), nil
	}
	if rq.Op == OpLocalPause {
		raw, err := l.setPause(ctx, rq.Args)
		return raw, l.protoError(rq.Op, err)
	}
	if rq.Op == OpLocalPauseWork {
		raw, err := l.setPauseWork(rq.Args)
		return raw, l.protoError(rq.Op, err)
	}
	if rq.Op == OpLocalReconnect {
		raw, err := l.reconnect(rq.Args)
		return raw, l.protoError(rq.Op, err)
	}
	if rq.Op == OpLocalRegisterChoose {
		raw, err := l.registerChoose(rq.Args)
		return raw, l.protoError(rq.Op, err)
	}
	if rq.Op == OpLocalAppInstall {
		raw, err := l.localAppInstall(ctx, rq.Args)
		return raw, l.protoError(rq.Op, err)
	}
	if rq.Op == OpLocalAppFiles {
		raw, err := l.localAppFiles(rq.Args)
		return raw, l.protoError(rq.Op, err)
	}
	if rq.Op == OpLocalStatus && l.live != nil {
		raw, err := statusOp(ctx, l.stateDir, l.instance, l.live)
		if err != nil {
			return nil, l.protoError(rq.Op, err)
		}
		return raw, nil
	}
	if rq.Op == OpLocalAccess {
		raw, err := accessOp(ctx, l.stateDir, l.conn, l.policyLog)
		return raw, l.protoError(rq.Op, err)
	}
	if rq.Op == OpLocalVerifyHub {
		raw, err := l.verifyHub(ctx, rq.Args)
		return raw, l.protoError(rq.Op, err)
	}
	ctx = WithProgress(ctx, progress)
	// Device control attributes a call to the session of the connected
	// process, which the kernel names for the socket (exec_adb.go).
	ctx = devctl.WithCaller(ctx, devctl.Caller{PID: rq.PeerPID})
	// The client rule labels a call this Worker sends on to the Hub, for the
	// Hub's audit; nothing here decides by it.
	ctx = WithClientRule(ctx, rq.ClientRule)
	if isFileTransfer(rq.Op) {
		// This Worker is the caller end of the transfer (caller_files_daemon.go).
		if l.pause != nil && l.pause.Paused() {
			return nil, l.protoError(rq.Op, pauseRefusal())
		}
		raw, err := l.fileCall(ctx, Request{Op: rq.Op, Actions: rq.Actions, Args: rq.Args}, callerPane{Pane: rq.Pane, Socket: rq.TmuxSocket, ServerPID: rq.TmuxServerPID, SocketUnknown: rq.TmuxSocketUnknown, PeerPID: rq.PeerPID})
		if err != nil {
			return nil, l.protoError(rq.Op, err)
		}
		return raw, nil
	}
	if forwardsApp(rq.Op, rq.Args, l.ex.policy.WorkerID()) {
		// An app install on another Worker: the Hub decides and audits it
		// (local_apps.go).
		if l.pause != nil && l.pause.Paused() {
			return nil, l.protoError(rq.Op, pauseRefusal())
		}
		raw, err := l.appCall(ctx, Request{Op: rq.Op, Args: rq.Args}, callerPane{Pane: rq.Pane, Socket: rq.TmuxSocket, ServerPID: rq.TmuxServerPID, SocketUnknown: rq.TmuxSocketUnknown, PeerPID: rq.PeerPID})
		if err != nil {
			return nil, l.protoError(rq.Op, err)
		}
		return raw, nil
	}
	if forwardsToHub(rq.Op, rq.Args, l.ex.policy.WorkerID()) || forwardsFileList(rq.Op, rq.Args, l.ex.policy.WorkerID()) {
		if l.pause != nil && l.pause.Paused() {
			return nil, l.protoError(rq.Op, pauseRefusal())
		}
		if rq.Op == ops.OpFileList {
			// A verified calling session lists on the master lane
			// (caller_files_daemon.go); otherwise it is forwarded as before.
			caller := callerPane{Pane: rq.Pane, Socket: rq.TmuxSocket, ServerPID: rq.TmuxServerPID, SocketUnknown: rq.TmuxSocketUnknown, PeerPID: rq.PeerPID}
			if raw, handled, err := l.masterFileList(ctx, rq.Args, caller); handled {
				if err != nil {
					return nil, l.protoError(rq.Op, err)
				}
				return raw, nil
			}
		}
		// The Hub owns desktop operations and can reach other Workers.
		raw, err := l.forwardSessionControl(ctx, Request{Op: rq.Op, Actions: rq.Actions, Args: rq.Args}, callerPane{Pane: rq.Pane, Socket: rq.TmuxSocket, ServerPID: rq.TmuxServerPID, SocketUnknown: rq.TmuxSocketUnknown, PeerPID: rq.PeerPID})
		if err != nil {
			return nil, l.protoError(rq.Op, err)
		}
		return raw, nil
	}
	if IsPipeOp(rq.Op) {
		// A call from this host: the origin is this entry point, so the pipe
		// ops of the local socket never run as a Hub request, and the
		// executor's pipe_send (the Hub's write) is not reachable from here.
		if l.pipe == nil {
			return nil, l.protoError(rq.Op, apiErr(proto.CodeUnsupportedOp, "", "the pipe is not running on this Worker"))
		}
		raw, err := l.pipe.Local(ctx, Request{Op: rq.Op, Actions: rq.Actions, Args: rq.Args})
		if err != nil {
			return nil, l.protoError(rq.Op, err)
		}
		return raw, nil
	}
	raw, err := l.ex.Execute(ctx, Request{Op: rq.Op, Actions: rq.Actions, Args: rq.Args})
	if err != nil {
		return nil, l.protoError(rq.Op, err)
	}
	return raw, nil
}

// protoError maps an executor error to its wire form.
func (l localExecutor) protoError(op string, err error) error {
	if ae, ok := AsAPIError(err); ok {
		// The cause of an internal failure never reaches the caller, and the
		// executor does not log it: record it here, with the op and the code
		// only, never arguments, results or terminal content (AD-20).
		if ae.Code == proto.CodeInternal && ae.Err != nil && !ops.RDPClientOp(op) {
			l.log.Error("local op failed", "op", op, "code", string(ae.Code), "error", ae.Err)
		}
		return ae.ProtoError()
	}
	return err
}

// ProtoError returns the wire form of the error: the code, the message and,
// when there is one, the more specific reason as details {"reason": ...}. The
// cause is never included.
func (e *APIError) ProtoError() *proto.Error {
	pe := proto.NewError(e.Code, e.Message)
	if len(e.Details) > 0 {
		pe.Details = e.Details
	} else if e.Reason != "" {
		pe.Details, _ = json.Marshal(map[string]string{"reason": string(e.Reason)})
	}
	return pe
}

type progressKey struct{}

// WithProgress returns a context whose [EmitProgress] sends to fn. An entry
// point that can stream (the local socket, later the Hub op server) uses it so
// that a streaming handler, such as pipe_wait, delivers its elements as
// `op.progress` frames without knowing the entry point.
func WithProgress(ctx context.Context, fn func(json.RawMessage)) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, progressKey{}, fn)
}

// EmitProgress sends v, encoded as JSON, as one `op.progress` element of the
// current request. It does nothing when the entry point cannot stream.
func EmitProgress(ctx context.Context, v any) error {
	fn, _ := ctx.Value(progressKey{}).(func(json.RawMessage))
	if fn == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	fn(b)
	return nil
}

// OpLocalReconnect is the op of the local control socket that asks the
// connector for an immediate reconnect attempt ([Connector.Reconnect]), for
// example when the device's network came back (the Android app calls it from
// its network callback). Args: {"reason": "..."} (optional, logged).
// Reply: {"result": "dialing"|"probing"|"idle"}.
const OpLocalReconnect = "worker_reconnect"

func (l localExecutor) reconnect(args json.RawMessage) (json.RawMessage, error) {
	if l.conn == nil {
		return nil, apiErr(proto.CodeUnsupportedOp, "", "this Worker has no Hub connector")
	}
	var a struct {
		Reason string `json:"reason"`
	}
	if len(args) != 0 && string(args) != "null" {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, apiErr(proto.CodeInvalidArgument, "", `the reconnect op takes {"reason": "..."}`)
		}
	}
	reason := proto.SafeText(a.Reason, 64)
	if reason == "" {
		reason = "local request"
	}
	return json.Marshal(map[string]string{"result": l.conn.Reconnect(reason)})
}

// OpLocalRegisterChoose is the op of the local control socket that answers
// the choice of an identity provider that a registration asks for (epic E2):
// the CLI, the tray and the Android app read the providers from the local
// status (registration.providers) and send the person's choice here. Args:
// {"provider_id": "..."}. Reply: {"provider_id": "..."}.
const OpLocalRegisterChoose = "worker_register_choose"

func (l localExecutor) registerChoose(args json.RawMessage) (json.RawMessage, error) {
	var a struct {
		ProviderID string `json:"provider_id"`
	}
	if err := json.Unmarshal(args, &a); err != nil || a.ProviderID == "" {
		return nil, apiErr(proto.CodeInvalidArgument, "", `the register choose op takes {"provider_id": "..."}`)
	}
	switch err := l.registration.Choose(a.ProviderID); {
	case errors.Is(err, ErrNoProviderChoice):
		return nil, apiErr(proto.CodeConflict, "", err.Error())
	case errors.Is(err, ErrUnknownProvider):
		return nil, apiErr(proto.CodeInvalidArgument, "", err.Error())
	case err != nil:
		return nil, apiErr(proto.CodeInternal, "", err.Error())
	}
	return json.Marshal(map[string]string{"provider_id": a.ProviderID})
}

// setPause serves OpLocalPause: {"paused": true|false}. The reply comes after
// a pause has closed the Hub link, or not at all.
func (l localExecutor) setPause(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	if l.pause == nil {
		return nil, apiErr(proto.CodeUnsupportedOp, "", "this Worker cannot be paused")
	}
	var a struct {
		Paused *bool `json:"paused"`
	}
	if err := json.Unmarshal(args, &a); err != nil || a.Paused == nil {
		return nil, apiErr(proto.CodeInvalidArgument, "", `the pause op takes {"paused": true|false}`)
	}
	if *a.Paused && l.enrollments != nil {
		// Nothing to pause before the Worker is enrolled: a setup or an
		// enrollment may still be talking to the Hub on its own.
		if _, ok, err := l.enrollments.Load(ctx); err != nil {
			return nil, apiErr(proto.CodeInternal, "", "cannot read the enrollment: "+err.Error())
		} else if !ok {
			return nil, apiErr(proto.CodeConflict, "", "this Worker is not enrolled with a Hub yet, so there is nothing to pause; finish or cancel the setup first")
		}
	}
	if err := l.pause.Set(ctx, *a.Paused); err != nil {
		return nil, apiErr(proto.CodeInternal, "", err.Error())
	}
	return json.Marshal(map[string]bool{"paused": *a.Paused})
}

// setPauseWork serves OpLocalPauseWork: {"paused": true|false}. It is
// idempotent and answers the authoritative state with its revision.
func (l localExecutor) setPauseWork(args json.RawMessage) (json.RawMessage, error) {
	if l.pause == nil || l.pause.Work() == nil {
		return nil, apiErr(proto.CodeUnsupportedOp, "", "this Worker cannot pause work")
	}
	var a struct {
		Paused *bool `json:"paused"`
	}
	if err := json.Unmarshal(args, &a); err != nil || a.Paused == nil {
		return nil, apiErr(proto.CodeInvalidArgument, "", `the work pause op takes {"paused": true|false}`)
	}
	st, err := l.pause.SetWork(*a.Paused, WorkPauseSourceLocal)
	if err != nil {
		return nil, apiErr(proto.CodeInternal, "", err.Error())
	}
	return json.Marshal(st)
}
