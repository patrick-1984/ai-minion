package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/localapi"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// Every op of the catalog (internal/ops) is a subcommand of `minion` and of
// `mn`, named by op.CLICommand() and with flags derived from the argument
// struct (AD-2, AD-22). Nothing here lists an op by name: a story that adds an
// op to the catalog gets its command for free.

func init() {
	Register(func(root *cobra.Command) {
		addOpCommands(root, defaultOpsDeps(), ops.All())
	})
}

// HubBackendFactory returns an explicit backend for the Hub REST API, or
// (nil, nil) when it names none. It is an override (a host program or a test);
// the settings of the command (MINION_HUB_URL, MINION_API_KEY_FILE and the
// --hub-* flags) are read by the command itself, see [opsDeps.hubSettings].
type HubBackendFactory func() (client.Backend, error)

var (
	hubMu      sync.RWMutex
	hubFactory HubBackendFactory
)

// SetHubBackend installs the factory of the Hub backend. Without one (or when
// it reports no Hub configured) the op commands read the Hub client settings,
// and without those use the local control socket.
func SetHubBackend(f HubBackendFactory) {
	hubMu.Lock()
	defer hubMu.Unlock()
	hubFactory = f
}

func currentHubBackend() (client.Backend, error) {
	hubMu.RLock()
	f := hubFactory
	hubMu.RUnlock()
	if f == nil {
		return nil, nil
	}
	return f()
}

// opsDeps are the seams of the op commands that tests replace.
type opsDeps struct {
	// local returns the backend on the Worker's local control socket.
	local func() client.Backend
	// localSockets lists the candidate sockets of the local Worker, in the
	// order the client tries them, and localAt returns the backend bound to
	// exactly one of them. Both are set together. They let an implicit target
	// be confirmed and used on one and the same socket (see runOp); without
	// them local is used for both.
	localSockets func() ([]string, error)
	localAt      func(path string) client.Backend
	// hub returns an explicit Hub backend, or (nil, nil) when none is given.
	hub HubBackendFactory
	// hubSettings resolves the Hub client settings of one run (flags of cmd,
	// environment, config file). Nil means the settings are not read.
	hubSettings func(cmd *cobra.Command) (config.ClientHub, error)
	// session finds the current tmux session for the default target.
	session SessionResolver
	// confirm proves that the tmux server of the current pane is the one the
	// local Worker serves, before the current session is used as the target.
	// Nil refuses every implicit target.
	confirm ServerConfirmer
	// newID returns a fresh request id (UUIDv7).
	newID func() string
	// pinOffer offers, on a terminal, to trust the key pin of a Hub whose
	// certificate is not trusted. Nil never offers.
	pinOffer *hubPinOffer
}

func defaultOpsDeps() opsDeps {
	return opsDeps{
		local: func() client.Backend { return client.Local() },
		localSockets: func() ([]string, error) {
			return localapi.SocketCandidates(config.SystemPathEnv())
		},
		localAt: func(path string) client.Backend { return client.Local(client.WithSocketPath(path)) },
		hub:     currentHubBackend,
		hubSettings: func(cmd *cobra.Command) (config.ClientHub, error) {
			return resolveHubSettings(cmd.Flags(), os.LookupEnv, loadWorkerConfig)
		},
		session:  resolveTmuxSession(os.Getenv, newSessionLister),
		confirm:  confirmTmuxServer(os.Getenv, newSessionLister, newProbeNonce, defaultProbeLocker),
		newID:    ops.NewUUIDv7,
		pinOffer: defaultHubPinOffer(),
	}
}

// addOpCommands adds one command per op to root. A broken declaration (two
// arguments with one flag name) is a programming error and panics, which the
// tests of the whole catalog catch.
func addOpCommands(root *cobra.Command, deps opsDeps, list []ops.Op) {
	for _, op := range list {
		if op.SessionOnly || op.SchedulerOnly {
			// A passphrase operation has no generic command: `minion hub
			// identity` asks for the passphrase on the terminal instead.
			continue
		}
		if replacedByFiles(op.Name) {
			// `minion files ls|pull|push` (files.go) run a transfer.
			continue
		}
		cmd, err := newOpCmd(op, deps)
		if err != nil {
			panic("cli: op " + op.Name + ": " + err.Error())
		}
		root.AddCommand(cmd)
	}
}

func newOpCmd(op ops.Op, deps opsDeps) (*cobra.Command, error) {
	fields, err := deriveFields(op.Args)
	if err != nil {
		return nil, err
	}
	desktop := ops.RDPClientOp(op.Name)
	fields = slices.DeleteFunc(fields, func(f argField) bool {
		return ops.HiddenMember(op.Name, f.JSON) || desktop && f.JSON == "force"
	})
	hasTarget := false
	for _, f := range fields {
		hasTarget = hasTarget || f.Kind == kindTarget
	}
	cmd := &cobra.Command{
		Use:           op.CLICommand(),
		Short:         op.Summary,
		Long:          longHelp(op),
		Hidden:        op.Unreleased || op.Name == ops.OpFileReceipt, // a receipt is sent by a receiving end
		Args:          noArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runOp(cmd, deps, op, fields, hasTarget)
		},
	}
	if desktop {
		cmd.Args = func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usagef("%s accepts only flags", op.CLICommand())
			}
			return nil
		}
	}
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		if desktop {
			return usagef("invalid arguments for %s. Run %s --help for the supported flags", op.CLICommand(), op.CLICommand())
		}
		if op.Name == ops.OpSessionsList && strings.Contains(err.Error(), "--target") {
			err = fmt.Errorf("%w; sessions_list has no --target: to list the sessions of another Worker use --hub-worker ID (see workers_list for the ids)", err)
		}
		return &usageError{err}
	})
	bindFlags(cmd.Flags(), op.Name, fields)
	cmd.Flags().Bool(flagJSON, false, "print the result as JSON (one line; one line per element for a stream)")
	if desktop {
		addRDPFlags(cmd, op.Name)
	} else {
		addHubFlags(cmd.Flags())
	}
	return cmd, nil
}

// noArgs refuses positional arguments: everything is a flag.
func noArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return usagef("unexpected argument %q; %s takes only flags", args[0], cmd.CommandPath())
	}
	return nil
}

// longHelp is the long help text, derived from the declaration.
func longHelp(op ops.Op) string {
	if ops.RDPClientOp(op.Name) {
		return rdpLongHelp(op)
	}
	var b strings.Builder
	b.WriteString(op.Summary)
	b.WriteString("\n\n")
	switch {
	case op.Name == ops.OpWorkersList:
		b.WriteString("This is a Hub operation. Without a Hub configured (MINION_HUB_URL and MINION_API_KEY_FILE) the local Worker forwards it to its Hub, which answers a session with a session-control grant. A master session sees only the Workers whose \"Accepts control from\" setting names it; not_listed counts those the Hub shows it but that grant it no control now, never the Workers that grant it nothing.\n")
	case op.Scope == ops.ScopeHub:
		b.WriteString("This is a Hub operation: it needs a Hub (MINION_HUB_URL and MINION_API_KEY_FILE) and is not served by the local control socket. A Worker forwards only workers_list to its Hub, never this operation.\n")
	case op.Name == ops.OpSessionsList:
		b.WriteString("This is a Worker operation. It lists the sessions of the local Worker. To list the sessions of another Worker use --hub-worker ID (MINION_HUB_WORKER) with that Worker's id (see workers_list); there is no --target for it.\n")
	default:
		b.WriteString("This is a Worker operation. It runs on the local Worker through its control socket, or through the Hub when one is configured (MINION_HUB_URL and MINION_API_KEY_FILE, --hub-url); a configured Hub is never replaced by the local Worker.\n")
	}
	fmt.Fprintf(&b, "Accepted actions: %s.\n", op.Actions)
	switch {
	case op.Write:
		b.WriteString("\nThis is a write. The result reports the outcome, the reason, whether the refusal is forceable, any warnings and a note (for a refusal: why, and how to send anyway).\n")
		if op.Name == ops.OpSendText {
			b.WriteString("Into an agent busy with a turn (without --force), Claude Code included: the text is typed and not submitted, so an Enter cannot answer a permission prompt that opens meanwhile (partial, reason busy, with a note).\n")
		}
		b.WriteString("Exit status: 0 delivered, 3 failed_not_sent, 4 partial or unknown, 1 error, 2 usage.\n")
		b.WriteString("A FORCE refusal is repeated with --force only when you pass it.\n")
		if guardedOp(op) {
			b.WriteString("A Worker that is older than this command and lacks the safeguard this request relies on refuses it before anything is sent (exit 1, not an outcome); update and restart the Worker.\n")
		}
	case op.Mutates:
		b.WriteString("\nThis operation changes state. Exit status: 0 done, 4 unknown (the request may have been delivered and the change may or may not have been made: ask for the current state before repeating it), 1 error, 2 usage.\n")
	case op.Stream:
		b.WriteString("\nThis operation streams: every element is printed as it arrives, until it ends or you press Ctrl-C.\n")
	}
	b.WriteString("\n" + refusalLayers(op))
	if op.Scope == ops.ScopeWorker && hasWorkerIDArg(op) {
		b.WriteString("\n--worker-id names the Worker that runs the operation and is required. It is routed by the Hub (MINION_HUB_URL and MINION_API_KEY_FILE). Without a Hub the command is refused: it is never sent to the local Worker, and the local Worker would refuse an id that is not its own anyway. To change the sharing of the local Worker without a Hub use its own settings (minion worker config).\n")
	}
	return b.String()
}

// refusalLayers names the layers that can refuse op and where each is
// changed (AND-40): the Hub's authorization, the Worker's own settings and
// safeguards, and the exposure of an MCP client. A client switch never
// decides for the Hub or the Worker page.
func refusalLayers(op ops.Op) string {
	var b strings.Builder
	b.WriteString("Who can refuse it:\n")
	fmt.Fprintf(&b, "  - the Hub: it authorizes every call by the caller's standing (owner, administrator, an API key whose actions name %s) or a grant, and refuses with forbidden or not_found;\n", op.Actions)
	if op.Scope == ops.ScopeWorker {
		b.WriteString("  - the Worker: its own settings (preview only, sharing, allow_new_sessions, file transfer) and the safeguards it announces; such a refusal names the setting;\n")
	}
	switch {
	case op.Scope == ops.ScopeHub && op.Name != ops.OpWorkersList:
		b.WriteString("  - an MCP client: this is no tool of minion mcp; use the CLI or the Hub's web pages.\n")
	case op.Write:
		b.WriteString("  - an MCP client: minion mcp offers this write tool only with --allow-writes or a standing allow rule (minion claude allow), and refuses a target outside those rules before the Hub sees it. The CLI and the Hub's web pages do not depend on it.\n")
	default:
		b.WriteString("  - an MCP client: minion mcp offers this tool also when read-only (unless it is not released yet). The CLI and the Hub's web pages do not depend on it.\n")
	}
	if op.Unreleased {
		b.WriteString("This operation is not released yet: it is hidden from the help and is no MCP tool.\n")
	}
	return b.String()
}

// hasWorkerIDArg reports whether the arguments of op have a top-level worker_id
// member of their own.
func hasWorkerIDArg(op ops.Op) bool {
	for i := range op.Args.NumField() {
		f := op.Args.Field(i)
		if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name == "worker_id" {
			return true
		}
	}
	return false
}

// runOp runs one op command.
func runOp(cmd *cobra.Command, deps opsDeps, op ops.Op, fields []argField, hasTarget bool) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	asJSON, _ := cmd.Flags().GetBool(flagJSON)
	out := printer{w: cmd.OutOrStdout(), json: asJSON}
	if err := checkRDPFlags(cmd, op.Name); err != nil {
		return err
	}

	members, err := collectArgs(ctx, cmd, fields, &stdinOnce{r: cmd.InOrStdin()})
	if err != nil {
		return err
	}
	var implicit string // the current session, when it is the target
	if hasTarget {
		value, _ := cmd.Flags().GetString("target")
		raw, name, err := targetMember(ctx, value, cmd.Flags().Changed("target"), deps.session)
		if err != nil {
			return err
		}
		members["target"] = raw
		implicit = name
	}
	var requestID string
	if op.Write {
		if raw, ok := members["request_id"]; ok {
			_ = json.Unmarshal(raw, &requestID)
		} else {
			requestID = deps.newID()
			members["request_id"], _ = json.Marshal(requestID)
		}
	}
	args, err := validateArgs(op, members)
	if err != nil {
		return err
	}

	backend, local, err := pickBackend(cmd, deps, op)
	if err != nil {
		return err
	}
	if local && !delegatesTarget(op) {
		// The local control socket serves its own Worker and ignores the
		// Worker part of a target, so a foreign Worker id would silently act
		// on a same-named local session.
		if err := rejectForeignWorker(args); err != nil {
			return err
		}
	}
	if implicit != "" {
		// The session name of $TMUX_PANE belongs to the tmux server of the
		// shell; the Worker may serve another server with a session of the
		// same name. Nothing is sent until both are shown to be one server.
		if !local {
			return usagef("the current session cannot be used as the target with a Hub backend: it does not say which Worker owns it; pass --target <worker-id>:<session>")
		}
		if deps.confirm == nil {
			return usagef("the current session cannot be used as the target: the tmux server of this pane cannot be matched to the Worker; pass --target <session>")
		}
		// The write goes to the very socket that was confirmed. The client
		// would otherwise look for a Worker again on every call and could
		// fall over to another one that serves a same-named session on a
		// different tmux server.
		backend, err = confirmLocal(ctx, deps, implicit, backend)
		if err != nil {
			return err
		}
	}
	var raw json.RawMessage
	start := time.Now()
	if op.Stream {
		raw, err = backend.Stream(ctx, op.WireName(), args, func(el json.RawMessage) error {
			return out.element(op, el)
		})
	} else {
		raw, err = backend.Call(ctx, op.WireName(), args)
	}
	debugOpCall(cmd, op, local, start, err)
	if err != nil {
		return failure(cmd, out, op, requestID, err)
	}
	if op.Write {
		// The result is decoded before anything is printed: a result that
		// does not decode came from a request that was delivered, so it is an
		// unknown outcome like a lost connection (AD-15), not an error.
		var res ops.WriteResult
		if err := json.Unmarshal(raw, &res); err != nil {
			return unknownOutcome(cmd, out, op, requestID)
		}
		if err := out.result(op, raw); err != nil {
			return err
		}
		if code := outcomeExitCode(res.Outcome); code != ExitOK {
			return &exitCodeError{code}
		}
		return nil
	}
	if handled, err := outputRDP(cmd, out, op.Name, raw); handled {
		return err
	}
	return out.result(op, raw)
}

// confirmLocal proves that the tmux server of the current pane is the one the
// local Worker serves and returns the backend bound to the socket of that
// Worker. With the socket seams of deps every candidate socket is tried in
// order and the first Worker that proves the identity is used for the call;
// without them the one backend given is confirmed and used.
func confirmLocal(ctx context.Context, deps opsDeps, session string, fallback client.Backend) (client.Backend, error) {
	refuse := func(err error) error {
		return usagef("the current session %q is not used as the target: %v; pass --target <session> to name it", session, err)
	}
	if deps.localSockets == nil || deps.localAt == nil {
		if err := deps.confirm(ctx, session, fallback); err != nil {
			return nil, refuse(err)
		}
		return fallback, nil
	}
	paths, err := deps.localSockets()
	if err != nil {
		return nil, refuse(err)
	}
	var first error // the most telling refusal: not "no Worker here"
	var notRunning error
	for _, p := range paths {
		b := deps.localAt(p)
		err := deps.confirm(ctx, session, b)
		if err == nil {
			return b, nil
		}
		if errors.Is(err, client.ErrWorkerNotRunning) {
			if notRunning == nil {
				notRunning = err
			}
			continue
		}
		if first == nil {
			first = err
		}
	}
	if first == nil {
		first = notRunning
	}
	if first == nil {
		first = client.ErrWorkerNotRunning
	}
	return nil, refuse(first)
}

// pickBackend chooses the backend of one command. A Hub that is given (the
// explicit factory) or configured (MINION_HUB_URL, MINION_API_KEY_FILE, the
// --hub-* flags) always wins, also when a local control socket exists, and its
// failure is returned: the request never falls back to the local Worker or to
// another Hub. Without a Hub the local control socket is used (local is true).
// A Hub operation cannot run without a Hub, except workers_list, which the
// local Worker forwards to its Hub (session control, SC-5); for the same reason
// sessions_list with --hub-worker (MINION_HUB_WORKER) goes to the local Worker
// with that Worker as its worker_id.
func pickBackend(cmd *cobra.Command, deps opsDeps, op ops.Op) (b client.Backend, local bool, err error) {
	if ops.RDPClientOp(op.Name) {
		return deps.local(), true, nil
	}
	if deps.hub != nil {
		b, err := deps.hub()
		if err != nil {
			return nil, false, fmt.Errorf("configure the Hub backend: %w", err)
		}
		if b != nil {
			return b, false, nil
		}
	}
	hubWorker := ""
	if deps.hubSettings != nil {
		cfg, err := deps.hubSettings(cmd)
		if err != nil {
			return nil, false, fmt.Errorf("configure the Hub backend: %w", err)
		}
		if cfg.Configured() {
			hb, err := hubBackend(cfg, cmd.ErrOrStderr())
			if err != nil {
				return nil, false, fmt.Errorf("configure the Hub backend: %w", err)
			}
			return deps.pinOffer.wrap(cmd, cfg, hb), false, nil
		}
		hubWorker = cfg.Worker
	}
	if op.Scope == ops.ScopeHub && op.Name != ops.OpWorkersList {
		return nil, false, fmt.Errorf("%s is a Hub operation and no Hub is configured: %s (a Worker forwards only workers_list for its sessions, never an administration or usage operation: the Worker holds no right to them)", op.Name, client.UseHubAdvice())
	}
	lb := deps.local()
	if deps.hubSettings != nil {
		// The settings were consulted and name no Hub: a failure to find the
		// Worker also says how to configure one.
		lb = client.NoHubHint(lb)
	}
	return localHubWorker(lb, hubWorker), true, nil
}

// localHubWorker returns the local backend b that sends sessions_list with
// worker as its worker_id, so that the local Worker forwards the listing of
// another Worker to its Hub (session control). Every other op, and an empty
// worker, is b unchanged. The worker must be an id (UUIDv7): the Hub's call
// path resolves no Worker name.
func localHubWorker(b client.Backend, worker string) client.Backend {
	if worker == "" {
		return b
	}
	return hubWorkerBackend{Backend: b, worker: worker}
}

type hubWorkerBackend struct {
	client.Backend
	worker string
	// storedID returns the Worker id stored in the enrollment of the state in
	// stateDir ("" when not known); nil reads it with readPairing.
	storedID func(ctx context.Context, stateDir string) string
}

func (h hubWorkerBackend) Call(ctx context.Context, op string, args any) (json.RawMessage, error) {
	args, err := h.args(op, args)
	if err != nil {
		return nil, err
	}
	return h.Backend.Call(ctx, op, args)
}

func (h hubWorkerBackend) Stream(ctx context.Context, op string, args any, onProgress func(json.RawMessage) error) (json.RawMessage, error) {
	args, err := h.args(op, args)
	if err != nil {
		return nil, err
	}
	return h.Backend.Stream(ctx, op, args, onProgress)
}

// args adds worker_id to the arguments of sessions_list, unless they name one.
// Every other op that --hub-worker would route (it names a Worker that has no
// say in workers_list) goes on only when it can reach that Worker: an op whose
// target the local Worker forwards (session control) gets the Worker in its
// target, like a Hub call does; any other op runs on the local Worker only, so
// it is refused unless the named Worker is the local one. It never runs on the
// local Worker in place of the one named.
func (h hubWorkerBackend) args(op string, args any) (any, error) {
	if op == ops.OpWorkersList || op == agent.OpLocalStatus {
		return args, nil
	}
	if op != ops.OpSessionsList {
		return h.routeOther(op, args)
	}
	if !ops.ValidUUIDv7(h.worker) {
		return nil, usagef("--hub-worker (MINION_HUB_WORKER) must be a Worker id (a UUIDv7) without a Hub URL; a Worker name is not resolved: find the id with workers_list")
	}
	members := map[string]json.RawMessage{}
	if args != nil {
		b, err := json.Marshal(args)
		if err != nil || (string(b) != "null" && json.Unmarshal(b, &members) != nil) {
			return nil, proto.NewError(proto.CodeInvalidArgument, "the arguments of an op must be one JSON object")
		}
		if members == nil {
			members = map[string]json.RawMessage{}
		}
	}
	if _, ok := members["worker_id"]; !ok {
		members["worker_id"], _ = json.Marshal(h.worker)
	}
	b, err := json.Marshal(members)
	return json.RawMessage(b), err
}

// routeOther applies --hub-worker to an op other than sessions_list on the
// local control socket (no Hub is configured for this command).
func (h hubWorkerBackend) routeOther(op string, args any) (any, error) {
	if !ops.ValidUUIDv7(h.worker) {
		return nil, usagef("--hub-worker (MINION_HUB_WORKER) must be a Worker id (a UUIDv7) without a Hub URL; a Worker name is not resolved: find the id with workers_list")
	}
	members := map[string]json.RawMessage{}
	if args != nil {
		b, err := json.Marshal(args)
		if err != nil || (string(b) != "null" && json.Unmarshal(b, &members) != nil) {
			return nil, proto.NewError(proto.CodeInvalidArgument, "the arguments of an op must be one JSON object")
		}
		if members == nil {
			members = map[string]json.RawMessage{}
		}
	}
	var named struct {
		Target   *ops.Target `json:"target"`
		WorkerID string      `json:"worker_id"`
	}
	b, _ := json.Marshal(members)
	_ = json.Unmarshal(b, &named)
	if (named.Target != nil && named.Target.WorkerID != "") || named.WorkerID != "" {
		// The arguments name their own Worker: the default never replaces it.
		return args, nil
	}
	base, _ := localapi.SplitOp(op)
	o, known := ops.Lookup(base)
	if !known || o.Scope != ops.ScopeWorker {
		// As on the Hub: only a Worker operation is routed to a Worker.
		return args, nil
	}
	if h.isLocal() {
		// The named Worker is this one: the op runs here, as given.
		return args, nil
	}
	if named.Target != nil && delegatesTarget(o) {
		if _, isCode := ops.SessionCodeTarget(*named.Target); isCode {
			return args, nil // a session code: the local Worker resolves it
		}
		// The local Worker forwards a target on another Worker to its Hub,
		// and refuses it when it has no Hub: never run on a local session.
		named.Target.WorkerID = h.worker
		members["target"], _ = json.Marshal(named.Target)
		out, err := json.Marshal(members)
		return json.RawMessage(out), err
	}
	return nil, usagef("--hub-worker names the Worker %s, but no Hub is configured, so %s can only reach the local Worker and is not run there instead; configure a Hub (MINION_HUB_URL, MINION_API_KEY_FILE) to reach that Worker, or leave out --hub-worker (MINION_HUB_WORKER) for the local Worker", h.worker, base)
}

// isLocal reports whether the named Worker is the one behind the local
// control socket, by the id its live status reports. While the Worker is not
// connected (offline, in backoff) its status has no id from a welcome, so the
// id stored in its enrollment answers instead. Not knowing is not local.
func (h hubWorkerBackend) isLocal() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, err := h.Backend.Call(ctx, agent.OpLocalStatus, nil)
	if err != nil {
		return false
	}
	var reply agent.LiveStatusReply
	if json.Unmarshal(raw, &reply) != nil {
		return false
	}
	id := reply.WorkerID
	if id == "" && reply.StateDir != "" {
		stored := h.storedID
		if stored == nil {
			stored = storedWorkerID
		}
		id = stored(ctx, reply.StateDir)
	}
	return id != "" && strings.EqualFold(id, h.worker)
}

// storedWorkerID returns the Worker id in the enrollment of the state in
// stateDir, read only; "" when it cannot be read or the Worker is not paired.
func storedWorkerID(ctx context.Context, stateDir string) string {
	enr, ok, err := readPairing(ctx, stateDir)
	if err != nil || !ok {
		return ""
	}
	return enr.WorkerID
}

// guardedOp reports whether a request of op can rely on a safeguard of the
// Worker (ops.RequiredFeatures): the reviewed answer, the atomic submit and the
// verbatim text.
func guardedOp(op ops.Op) bool {
	switch op.Name {
	case ops.OpAnswer, ops.OpSendText, ops.OpPipeSend:
		return true
	}
	return false
}

// delegatesTarget reports whether the Worker, and not this command, decides
// what the Worker part of the target means. It is true for the pipe ops: the
// local pipe service knows whether the Worker is enrolled with a Hub, which a
// command on a shell cannot tell (and must not guess from the environment). In
// Hub mode it forwards the structured target, worker_id included, to the Hub
// with the identity of the Worker; without a Hub (Solo) it refuses a target that
// names a Worker, so nothing foreign is ever done to a local terminal. It is
// also true for the ops of session control (SC-5): the local Worker forwards a
// target on another Worker to its Hub with the calling session, and keeps a
// target on itself local. Every other op runs on the local terminals themselves
// and is refused here.
func delegatesTarget(op ops.Op) bool {
	switch op.Name {
	case ops.OpPipeSend, ops.OpPipeRead, ops.OpPipeWait,
		ops.OpSessionsList, ops.OpSessionSnapshot, ops.OpSessionCapture,
		ops.OpSendText, ops.OpSendKeys, ops.OpSetTask, ops.OpAnswer:
		return true
	}
	return false
}

// rejectForeignWorker refuses a request that names a Worker, in its target or in
// its own worker_id argument (the share operations), when the request goes to
// the local control socket. Without a Hub there is no way to route to another
// Worker: such a command can only be about the Worker it runs against, and it
// says so by leaving the Worker out. A named Worker is never sent to the local
// socket, not even when it might be the local one: the command cannot tell, and
// the local Worker holds the same line for a caller that does not come through
// this command (see Executor.requireSelf).
func rejectForeignWorker(args json.RawMessage) error {
	var a struct {
		Target   *ops.Target `json:"target"`
		WorkerID string      `json:"worker_id"`
	}
	if json.Unmarshal(args, &a) != nil {
		return nil
	}
	if a.Target != nil && a.Target.WorkerID != "" {
		return usagef("--target names the Worker %s, but no Hub is configured, so the command can only reach the local Worker; give just the session name for a session of the local Worker", a.Target.WorkerID)
	}
	if a.WorkerID != "" {
		return usagef("--worker-id names the Worker %s, but no Hub is configured, so there is nothing to route to it and the command is not sent to the local Worker instead; configure a Hub (MINION_HUB_URL, MINION_API_KEY_FILE), or change the sharing of the local Worker with its own settings (minion worker config)", a.WorkerID)
	}
	return nil
}

// retryWindow is how long the Worker remembers the result of a request id
// (store.ResultTTL). A repeat inside the window is answered from the cache; a
// repeat after it runs the write again.
const retryWindow = "10 minutes"

// outcomeUnknown reports whether err of a write leaves its outcome unknown: the
// connection broke, the reply was not understood (client.ErrProtocol is only
// returned after the request frame went out) or the command was interrupted
// (Ctrl-C, SIGTERM, a deadline), after the request may already have been
// delivered (AD-15). The
// local backend reports an interrupted call as the context error.
func outcomeUnknown(err error) bool {
	return errors.Is(err, client.ErrConnectionLost) ||
		errors.Is(err, client.ErrProtocol) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded)
}

// failure turns an error of the call into the command result. A write whose
// connection broke or that was interrupted after the request may have gone out
// has an unknown outcome (AD-15): it is printed like any write result and ends
// with status 4, never as a plain error and never as "not sent".
func failure(cmd *cobra.Command, out printer, op ops.Op, requestID string, err error) error {
	var pe *proto.Error
	switch {
	case errors.Is(err, client.ErrWorkerTooOld):
		// The running Worker refused the guarded request before anything
		// happened: a plain, definite failure with the update-needed message.
		return err
	case op.Write && outcomeUnknown(err):
		return unknownOutcome(cmd, out, op, requestID)
	case op.Mutates && outcomeUnknown(err):
		// A change of state that has no WriteResult to print (share_set): say
		// plainly that it may have been made, and how to find out.
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "The outcome of %s is unknown: the request may have been delivered and the change may or may not have been made. Do not assume either; ask for the current state (for example share_get for the sharing of a Worker) before repeating it.\n", op.Name)
		return &exitCodeError{ExitPartial}
	case errors.As(err, &pe):
		msg := pe.Message
		if msg == "" {
			msg = pe.Code.Description()
		}
		return fmt.Errorf("%s: %s", pe.Code, oneLine(msg))
	}
	return err
}

// unknownOutcome prints the unknown result of a write, tells how to repeat it
// safely and ends with status 4.
func unknownOutcome(cmd *cobra.Command, out printer, op ops.Op, requestID string) error {
	res := ops.WriteResult{Outcome: ops.OutcomeUnknown, Reason: proto.CodeConnectionLost.String()}
	raw, _ := json.Marshal(res)
	if perr := out.value(op, raw); perr != nil {
		return perr
	}
	if ops.RDPClientOp(op.Name) {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "The desktop operation may have reached the remote computer. Observe the desktop before sending another operation.")
		return &exitCodeError{ExitPartial}
	}
	_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "The outcome is unknown. Do not retry blindly. Repeating the command with --request-id %s within %s is safe, because the Worker answers a duplicate from its cache. After that the Worker has forgotten the id and would deliver again: look at the session first (for example with session_capture) and only then repeat the command.\n", requestID, retryWindow)
	return &exitCodeError{ExitPartial}
}

// readPairing reads the enrollment of the state in stateDir without creating
// or migrating the database (none means not paired).
func readPairing(ctx context.Context, stateDir string) (agent.Enrollment, bool, error) {
	if _, err := os.Stat(filepath.Join(stateDir, store.DBFile)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return agent.Enrollment{}, false, nil
		}
		return agent.Enrollment{}, false, fmt.Errorf("look at the Worker state in %s: %w", stateDir, err)
	}
	st, err := store.OpenReadOnlyContext(ctx, stateDir)
	if err != nil {
		return agent.Enrollment{}, false, fmt.Errorf("open the Worker state in %s: %w", stateDir, err)
	}
	defer func() { _ = st.Close() }()
	enr, ok, err := agent.NewEnrollments(st, stateDir).Load(ctx)
	switch {
	case err != nil && strings.Contains(err.Error(), "no such table"):
		return agent.Enrollment{}, false, nil // a state of a release before pairing
	case err != nil:
		return agent.Enrollment{}, false, fmt.Errorf("read the enrollment: %w", err)
	}
	return enr, ok, nil
}
