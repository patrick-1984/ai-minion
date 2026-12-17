package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// ServerName is the implementation name the server announces.
const ServerName = "minion"

// Config assembles a [Server].
type Config struct {
	// Backend runs the ops: the local control socket in Solo mode, or the Hub
	// REST API (client.HubBackend). Desktop tools require the local Worker. Required.
	Backend client.Backend
	// Ops is the list of ops to expose, one tool each. Nil means the Worker ops
	// of the catalog (see [DefaultOps]).
	Ops []ops.Op
	// AllowWrites exposes the write ops as tools. Without it MCP is read-only
	// and the write tools do not exist (AD-22).
	AllowWrites bool
	// AllowDesktopWrites requires an explicit write-enabled MCP configuration.
	// Standing terminal rules do not enable desktop control or clipboard tools.
	AllowDesktopWrites bool
	// Trust decides which peers' pipe turns the model may read. Nil trusts no
	// peer; Solo passes [TrustAll].
	Trust Trust
	// Gate, when set, decides every tool call before it is sent: the standing
	// allow rules of "minion claude allow" (claudeallow.Gate). A refused call
	// is answered as an error and nothing is sent; an allowed one carries the
	// id of the rule that allowed it as its client rule, for the Hub audit.
	// Nil allows every call, as before.
	Gate Gate
	// Version is announced to the client.
	Version string
	// Instructions, when set, replace the default server instructions (the
	// extension of a Claude desktop app has its own, see [ClaudeAppOps]).
	Instructions string
	// Status, when set, adds the read-only tool [StatusTool]: its result is
	// what Status returns for the calling client ("name version" from the
	// client's initialize request, "" when it sent none). It never reaches
	// the backend through the catalog.
	Status func(ctx context.Context, client string) (any, error)
	// Connect, when set, adds the tool [ConnectTool] of the Minion app plugin:
	// it sets the Hub address of the app's Worker and answers like Status.
	Connect func(ctx context.Context, client string, args ConnectArgs) (any, error)
	// Ready, when set, is asked before every catalog tool call: an error
	// refuses the call with its text, and nothing is sent.
	Ready func(ctx context.Context) error
	// Logger receives operational messages: tool names and error classes,
	// never arguments or results (AD-20). Nil discards them. It must not write
	// to stdout, which carries the protocol.
	Logger *slog.Logger
}

// Gate decides a tool call of op with the arguments args before it is sent.
// It returns the id of the standing allow rule that allowed the call ("" for
// none: a read, or no allowlist), or the error the model gets instead of the
// call.
type Gate interface {
	Check(op ops.Op, args json.RawMessage) (rule string, err error)
}

// DefaultOps returns catalog ops served by the local Worker, including the
// listings and desktop operations that its Hub answers directly. An Unreleased
// op is omitted.
func DefaultOps() []ops.Op {
	var out []ops.Op
	for _, op := range ops.All() {
		if op.Unreleased || op.SchedulerOnly {
			continue
		}
		if op.Scope == ops.ScopeWorker || op.Name == ops.OpWorkersList || ops.RDPClientOp(op.Name) {
			out = append(out, op)
		}
	}
	return out
}

// StatusTool is the name of the tool of [Config.Status].
const StatusTool = "minion_status"

// ConnectTool is the name of the tool of [Config.Connect].
const ConnectTool = "minion_connect"

// ConnectArgs are the arguments of [ConnectTool].
type ConnectArgs struct {
	HubURL         string `json:"hub_url"`
	HubFingerprint string `json:"hub_fingerprint,omitempty"`
}

// ClaudeAppOps are the catalog tools of the Minion app plugin of the Claude
// desktop app (managed_host claude), besides [StatusTool]: the Workers the
// app's Worker reaches, their sessions, reading a session, and typing into
// one. The Hub decides each call by the grants of the app's Worker. Nothing
// else is a tool there: no pipe (the app Worker has none, and pipe_wait would
// outlast the app's tool time limit), no file transfer, no session_create
// (the Hub does not route it on a Worker's call stream), no Worker
// administration.
func ClaudeAppOps() []ops.Op {
	keep := map[string]bool{
		ops.OpWorkersList: true, ops.OpSessionsList: true, ops.OpSessionSnapshot: true, ops.OpSessionCapture: true,
		ops.OpSendText: true, ops.OpSendKeys: true, ops.OpAnswer: true, ops.OpSetTask: true,
	}
	var out []ops.Op
	for _, op := range ops.All() {
		if keep[op.Name] && !op.Unreleased {
			if op.Name == ops.OpSessionsList {
				op.Args = reflect.TypeFor[ClaudeSessionsListArgs]()
			}
			out = append(out, op)
		}
	}
	return out
}

// ClaudeSessionsListArgs are the arguments of sessions_list in the extension
// of the Claude desktop app: the Worker to list, by its id from workers_list.
// The extension has no --hub-worker to name one; its Worker sends a listing
// that names another Worker on to the Hub, which lists only the sessions the
// app's grants cover there. It is required: the app's own connections are
// not listed to its tools (drift v3 item 3; minion_status names the calling
// connection).
type ClaudeSessionsListArgs struct {
	WorkerID string `json:"worker_id" jsonschema:"The id (UUIDv7) of the Worker to list, from workers_list. It lists only the sessions this app may reach."`
}

// Validate refuses a worker_id that is missing or not a Worker id: a name is
// not resolved.
func (a *ClaudeSessionsListArgs) Validate() error {
	if !ops.ValidUUIDv7(a.WorkerID) {
		return proto.NewError(proto.CodeInvalidArgument, "worker_id must be a Worker id (a UUIDv7) from workers_list; a Worker name is not resolved")
	}
	return nil
}

// Server serves the operation catalog as MCP tools (AD-22). Tools are fixed at
// construction.
type Server struct {
	sdk     *sdk.Server
	tools   []tool
	caller  *caller
	status  bool
	connect bool
}

// New builds a server and registers one tool per op.
func New(cfg Config) (*Server, error) {
	if cfg.Backend == nil {
		return nil, errors.New("mcp: a backend is required")
	}
	list := cfg.Ops
	if list == nil {
		list = DefaultOps()
		if _, ok := cfg.Backend.(*client.HubBackend); ok {
			// A transfer needs a caller end that moves the bytes: the local
			// Worker. Through the Hub's REST API the tool would only hand the
			// model an admission and its leg token, so it is not a tool there.
			list = slices.DeleteFunc(list, func(o ops.Op) bool { return o.Name == ops.OpFilePull || o.Name == ops.OpFilePush })
			for _, name := range []string{ops.OpUsageList, ops.OpUsageBucketList, ops.OpUsageReadback} {
				if operation, exists := ops.Default.Lookup(name); exists {
					list = append(list, operation)
				}
			}
		}
	}
	_, usingHubKey := cfg.Backend.(*client.HubBackend)
	list = slices.DeleteFunc(slices.Clone(list), func(op ops.Op) bool {
		return ops.RDPClientOp(op.Name) && (usingHubKey ||
			(op.Write || op.Name == ops.OpRDPClipboardGet) && (!cfg.AllowDesktopWrites || !cfg.AllowWrites))
	})
	log := cfg.Logger
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	tools, err := buildTools(list, cfg.AllowWrites)
	if err != nil {
		return nil, err
	}
	version := cfg.Version
	if version == "" {
		version = "dev"
	}
	instructions := "Minion gives access to terminal and agent sessions on this machine. " +
		"Use sessions_list first, then address a session by its name. " +
		"Screens are already sanitised. Pipe replies come only from trusted peers."
	if cfg.Instructions != "" {
		instructions = cfg.Instructions
	}
	if !cfg.AllowWrites && cfg.Instructions == "" {
		// AND-40: say which layer hides the write tools, so a missing tool is
		// not mistaken for a refusal of the Hub.
		instructions += " This MCP server is read-only: write tools (send_text, send_keys, answer, set_task, session_create, " +
			"pipe_send) are not offered by this client (start it with --allow-writes, or ask the owner for a standing allow rule); " +
			"the Hub would still decide each call."
	}
	if a, ok := cfg.Gate.(interface{ Active() bool }); ok && a.Active() {
		instructions += " Write tools reach only the Workers and sessions of the owner's standing allow rules " +
			"(minion claude status); a write to any other target is refused before it is sent: ask the owner instead."
	}
	srv := sdk.NewServer(&sdk.Implementation{Name: ServerName, Version: version}, &sdk.ServerOptions{
		Logger:       log,
		Instructions: instructions,
	})
	c := &caller{backend: cfg.Backend, trust: cfg.Trust, gate: cfg.Gate, ready: cfg.Ready, log: log}
	if cfg.Status != nil {
		srv.AddTool(statusDef(), statusHandler(cfg.Status, log))
	}
	// minion_connect changes settings: only a server with its write tools.
	if cfg.Connect != nil && cfg.AllowWrites {
		srv.AddTool(connectDef(), connectHandler(cfg.Connect, log))
	}
	for _, t := range tools {
		srv.AddTool(t.def, c.handler(t))
	}
	return &Server{sdk: srv, tools: tools, caller: c, status: cfg.Status != nil, connect: cfg.Connect != nil && cfg.AllowWrites}, nil
}

// ToolNames lists the exposed tools: [StatusTool] when there is one, then the
// catalog tools in catalog order.
func (s *Server) ToolNames() []string {
	var names []string
	if s.status {
		names = append(names, StatusTool)
	}
	if s.connect {
		names = append(names, ConnectTool)
	}
	for _, t := range s.tools {
		names = append(names, t.def.Name)
	}
	return names
}

// statusDef is the definition of [StatusTool].
func statusDef() *sdk.Tool {
	closed := false
	return &sdk.Tool{
		Name: StatusTool,
		Description: "The state of this Minion connection: which Worker the tools act as, its Hub, whether it is paired, " +
			"approved and connected, the words to compare when it is admitted, and the next step. Call it when another " +
			"Minion tool refuses.",
		InputSchema: &jsonschema.Schema{Type: "object"},
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}
}

// connectDef is the definition of [ConnectTool].
func connectDef() *sdk.Tool {
	closed, no := false, false
	return &sdk.Tool{
		Name: ConnectTool,
		Description: "Connect this Claude app to the person's Minion Hub, once: keeps the Hub address and starts the app's " +
			"Minion Worker, which then registers at that Hub. The answer is the status, whose state says what comes next: " +
			"while starting, ask for the status again; then the sign-in address to show to the person (with a code only " +
			"when the sign-in provider gives one); then the account and the confirmation code while an approver approves " +
			"the Worker. Show the person the worker_fingerprint words: the Hub's registration request shows the same.",
		InputSchema: &jsonschema.Schema{
			Type: "object",
			Properties: map[string]*jsonschema.Schema{
				"hub_url": {Type: "string", Description: "The address of the Minion Hub, for example https://hub.example.com"},
				"hub_fingerprint": {Type: "string", Description: "Only when minion_status says hub_not_verified: the Hub's fingerprint " +
					"(52 characters or six words, from Administration > Hub identity)"},
			},
			Required: []string{"hub_url"},
		},
		Annotations: &sdk.ToolAnnotations{DestructiveHint: &no, OpenWorldHint: &closed},
	}
}

// connectHandler answers [ConnectTool].
func connectHandler(connect func(context.Context, string, ConnectArgs) (any, error), log *slog.Logger) sdk.ToolHandler {
	return func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		client := ""
		if ci := req.ClientInfo(); ci != nil {
			client = strings.TrimSpace(ci.Name + " " + ci.Version)
		}
		var a ConnectArgs
		if req.Params != nil && len(req.Params.Arguments) > 0 {
			if err := json.Unmarshal(req.Params.Arguments, &a); err != nil {
				return errorResult(proto.NewError(proto.CodeInvalidArgument, "minion_connect takes {\"hub_url\": ..., \"hub_fingerprint\": ...}"), ""), nil
			}
		}
		v, err := connect(ctx, client, a)
		log.Debug("mcp tool call", "op", ConnectTool, "error", err != nil)
		if err != nil {
			return errorResult(err, ""), nil
		}
		return okResult(v), nil
	}
}

// statusHandler answers [StatusTool] with status for the calling client.
func statusHandler(status func(context.Context, string) (any, error), log *slog.Logger) sdk.ToolHandler {
	return func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		client := ""
		if ci := req.ClientInfo(); ci != nil {
			client = strings.TrimSpace(ci.Name + " " + ci.Version)
		}
		v, err := status(ctx, client)
		log.Debug("mcp tool call", "op", StatusTool, "error", err != nil)
		if err != nil {
			return errorResult(err, ""), nil
		}
		return okResult(v), nil
	}
}

// Run serves one client session over t until the client disconnects or ctx
// ends.
//
// Ending ctx cancels the context of every backend call still running, so that
// shutdown does not wait for a stalled Worker.
func (s *Server) Run(ctx context.Context, t sdk.Transport) error {
	s.caller.setServing(ctx)
	return s.sdk.Run(ctx, t)
}

// Serve speaks MCP over in and out (stdin and stdout of `minion mcp`) until in
// reaches EOF or ctx ends. Nothing but protocol messages is written to out.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	err := s.Run(ctx, &sdk.IOTransport{Reader: io.NopCloser(in), Writer: nopWriteCloser{out}})
	if err != nil && (errors.Is(err, io.EOF) || errors.Is(err, context.Canceled)) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("mcp server: %w", err)
	}
	return nil
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }
