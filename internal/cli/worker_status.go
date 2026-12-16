package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/version"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/localapi"
	"github.com/patrick-1984/ai-minion/internal/worker/presence"
	"github.com/patrick-1984/ai-minion/internal/worker/service"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
	"github.com/patrick-1984/ai-minion/internal/worker/term/tmux"
)

func init() {
	Register(func(root *cobra.Command) {
		worker := workerCommand(root)
		worker.AddCommand(newWorkerStatusCmd(defaultWorkerStatusDeps()))
	})
}

// workerStatusDeps are the inputs of "minion worker status" that tests replace.
type workerStatusDeps struct {
	lookupEnv  func(string) (string, bool)
	loadConfig func(stateDir string) (config.FileSource, error)
	version    func() string
	// live returns the source that asks a running Worker over its local
	// socket (AD-22). It never returns nil; the default asks the real socket.
	live func(stateDir string) agent.LiveSource
	// sessions returns the session lister for the tmux socket; nil or a nil
	// result means "cannot count".
	sessions func(socket string) agent.StatusSessions
	// windowsService looks at the Worker's Windows service (query only); nil
	// means service.QueryWindowsService (nothing off Windows).
	windowsService func() (service.WindowsServiceState, error)
	// access asks a running Worker who can access it (agent.OpLocalAccess);
	// nil leaves the section "Who can access this Worker" out.
	access func(ctx context.Context, stateDir string) (agent.AccessReply, error)
}

func defaultWorkerStatusDeps() workerStatusDeps {
	return workerStatusDeps{
		lookupEnv:  os.LookupEnv,
		loadConfig: loadWorkerConfig,
		version:    func() string { return version.Version },
		live: func(stateDir string) agent.LiveSource {
			return localLive{stateDir: stateDir, backend: workerLocalBackend(stateDir)}
		},
		sessions: func(socket string) agent.StatusSessions { return tmuxSessions(socket) },
		access: func(ctx context.Context, stateDir string) (agent.AccessReply, error) {
			return localAccess(ctx, workerLocalBackend(stateDir))
		},
	}
}

// workerLocalBackend is the local control socket of the Worker of stateDir:
// the Worker of a Claude app installation (its state folder is always named
// config.ClaudeStateDirName) listens on the socket of its installation,
// every other Worker of this user on the per-user socket. The answer names
// its state folder, and status uses it only when that is stateDir.
func workerLocalBackend(stateDir string) client.Backend {
	if filepath.Base(filepath.Clean(stateDir)) == config.ClaudeStateDirName {
		if sock, err := localapi.EndpointSocketPath(config.SystemPathEnv(), stateDir); err == nil {
			return client.Local(client.WithSocketPath(sock))
		}
	}
	return client.Local()
}

// localAccess asks the running Worker of this user who can access it over the
// local control socket (epic E4, change map item A17).
func localAccess(ctx context.Context, backend client.Backend) (agent.AccessReply, error) {
	ctx, cancel := context.WithTimeout(ctx, liveStatusTimeout)
	defer cancel()
	raw, err := backend.Call(ctx, agent.OpLocalAccess, nil)
	if err != nil {
		return agent.AccessReply{}, err
	}
	var reply agent.AccessReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		return agent.AccessReply{}, fmt.Errorf("the Worker sent an access map that cannot be read: %w", err)
	}
	return reply, nil
}

// accessOf is the section "Who can access this Worker" of the report. Only a
// running Worker of this state directory, which answered the status, is
// asked; anything else is unknown. A failure of the question is returned as a
// problem.
func accessOf(ctx context.Context, ask func(context.Context, string) (agent.AccessReply, error), stateDir string, live bool) (*agent.StatusAccess, string) {
	unknown := &agent.StatusAccess{Enforcement: agent.AccessUnknown}
	if !live {
		return unknown, ""
	}
	reply, err := ask(ctx, stateDir)
	var pe *proto.Error
	switch {
	case errors.Is(err, client.ErrWorkerNotRunning), errors.As(err, &pe) && pe.Code == proto.CodeUnsupportedOp:
		// Stopped since the status, or older than this command.
		return unknown, ""
	case err != nil:
		return unknown, fmt.Sprintf("cannot ask the running Worker who can access it: %v", err)
	case reply.StateDir != "" && !sameDir(reply.StateDir, stateDir):
		return unknown, ""
	}
	a := reply.Status()
	if reply.LogError != "" {
		// The map is live; only its history could not be read (C20).
		return &a, "cannot read the log of access maps (\"minion worker access log\"): " + reply.LogError
	}
	return &a, ""
}

// liveStatusTimeout bounds the question to a running Worker, so that status
// still answers when a Worker hangs.
const liveStatusTimeout = 5 * time.Second

// localLive asks the running Worker of this user for its live status over the
// local control socket (AD-22).
type localLive struct {
	// stateDir is the state directory this status is about; an answer from a
	// Worker that uses another one is not about this Worker.
	stateDir string
	backend  client.Backend
}

// LiveStatus implements [agent.LiveSource]. It returns [agent.ErrNoLiveWorker]
// when no Worker runs, or when the one that runs uses another state directory.
// Any other failure (an untrusted socket, a broken answer) is returned as is,
// and status reports it as a problem.
func (l localLive) LiveStatus(ctx context.Context) (agent.LiveStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, liveStatusTimeout)
	defer cancel()
	raw, err := l.backend.Call(ctx, agent.OpLocalStatus, nil)
	if err != nil {
		if errors.Is(err, client.ErrWorkerNotRunning) {
			return agent.LiveStatus{}, agent.ErrNoLiveWorker
		}
		return agent.LiveStatus{}, err
	}
	var reply agent.LiveStatusReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		return agent.LiveStatus{}, fmt.Errorf("the Worker sent a status that cannot be read: %w", err)
	}
	if reply.StateDir != "" && !sameDir(reply.StateDir, l.stateDir) {
		return agent.LiveStatus{}, agent.ErrNoLiveWorker
	}
	return reply.LiveStatus()
}

// sameDir reports whether a and b name the same directory, following symbolic
// links where both exist.
func sameDir(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}

// tmuxSessions lists the sessions of the tmux server on socket. It does not
// start a server. An empty socket (Windows, where ConPTY hosts the sessions
// inside the Worker) or a missing tmux means "cannot count".
func tmuxSessions(socket string, opts ...tmux.Option) agent.StatusSessions {
	if socket == "" {
		return nil
	}
	h, err := tmux.New(socket, opts...)
	if err != nil {
		return failingSessions{err: err}
	}
	return h
}

// failingSessions reports why the sessions could not be counted.
type failingSessions struct{ err error }

func (f failingSessions) ListSessions(context.Context) ([]term.Session, error) { return nil, f.err }

func newWorkerStatusCmd(deps workerStatusDeps) *cobra.Command {
	var asJSON, wait bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the state of this Worker",
		Long: `Show the state of this Worker: version, mode (Solo or Hub), Hub URL,
connection state and last error, pinned Hub fingerprint, Worker fingerprint,
owner, share mode, preview-only flag, tmux socket and the number of tmux
sessions.

Status reads the Worker's state directory, so it works whether or not the
Worker is running. The connection state and the last error are live data:
status asks the running Worker for them over its local socket. When no Worker
answers, status prints "unknown" for them.

--json prints the same facts as JSON, with a daemon object (instance, version,
start time, process id) from the running Worker; "version" stays the version of
this command. --wait waits up to 30 seconds for the live
connection status and prints a short startup summary.` + accessHelp(deps),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runWorkerStatus(cmd, deps, asJSON, wait)
		},
	}
	cmd.Flags().BoolVar(&wait, "wait", false, "wait up to 30 seconds for live status and show the startup summary")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the status as JSON")
	cmd.MarkFlagsMutuallyExclusive("json", "wait")
	addNamedSettingFlags(cmd, config.Default, config.KeyStateDir, config.KeyTmuxSocket, config.KeyServer)
	return cmd
}

// accessHelp is the help of the section "Who can access this Worker", which
// the status has only with deps.access.
func accessHelp(deps workerStatusDeps) string {
	if deps.access == nil {
		return ""
	}
	return `

"Who can access this Worker" lists, from the access map the running Worker
holds for its connection, the Workers that can reach it with their rules, the
people with their actions and their API keys, and the serial and time of the
map. "minion worker access log" prints how the map changed.`
}

func runWorkerStatus(cmd *cobra.Command, deps workerStatusDeps, asJSON, wait bool) error {
	flags := changedFlags{cmd: cmd, reg: config.Default}
	if wait {
		deps.sessions = nil
		report, err := waitForWorkerStatus(cmdContext(cmd), func(ctx context.Context) (agent.StatusReport, error) {
			return deps.report(ctx, flags)
		})
		report.WriteStartupSummary(cmd.OutOrStdout(), nil)
		return err
	}
	report, err := deps.report(cmd.Context(), flags)
	if err != nil {
		return err
	}
	if asJSON {
		return report.WriteJSON(cmd.OutOrStdout())
	}
	return report.WriteText(cmd.OutOrStdout())
}

func (deps workerStatusDeps) report(ctx context.Context, flags config.FlagSource) (agent.StatusReport, error) {
	res := &config.Resolver{
		Role:      config.ScopeWorker,
		Flags:     flags,
		LookupEnv: deps.lookupEnv,
	}
	if deps.loadConfig != nil {
		file, err := loadConfigFile(res, deps.loadConfig)
		if err != nil {
			return agent.StatusReport{}, err
		}
		res.File = file
	}
	core, err := config.ResolveWorkerCore(res)
	if err != nil {
		return agent.StatusReport{}, err
	}
	hub, err := config.ResolveWorkerHub(res)
	if err != nil {
		return agent.StatusReport{}, err
	}
	in := agent.StatusInputs{
		Version:     deps.version(),
		Name:        core.Name,
		HubURL:      hub.Server,
		TmuxSocket:  core.TmuxSocket,
		PreviewOnly: core.PreviewOnly,
		Platform:    runtime.GOOS,
		Live:        deps.live(core.StateDir),
		StateDir:    core.StateDir,
		NewSessions: allowNewSessionsText(res, core.StateDir),
		Usage:       func(instance string) json.RawMessage { return storedUsage(core.StateDir, instance) },
	}
	if deps.sessions != nil {
		var s agent.StatusSessions
		if core.Managed != (config.ManagedHost{}) {
			// The managed tmux binary and flags apply here as well.
			s = tmuxSessions(core.TmuxSocket, tmux.OptionsFor(core.Managed)...)
		} else {
			s = deps.sessions(core.TmuxSocket)
		}
		if s != nil {
			in.Sessions = s
		}
	}

	// Without a database nothing was ever stored: the Worker never started.
	// Opening one here would create the state directory.
	var problems []string
	registrationSaved := false
	enr := agent.NewEnrollments(nil, core.StateDir)
	in.Keys = enr
	if _, err := os.Stat(filepath.Join(core.StateDir, store.DBFile)); err == nil {
		st, err := store.OpenReadOnlyContext(ctx, core.StateDir)
		if err != nil {
			problems = append(problems, fmt.Sprintf("cannot open the Worker state in %s: %v", core.StateDir, err))
		} else {
			defer func() { _ = st.Close() }()
			enr = agent.NewEnrollments(st, core.StateDir)
			in.Enrollment, in.Keys, in.Share = enr, enr, st
			if rec, ok, err := enr.RecoverHub(ctx, res); err != nil {
				problems = append(problems, fmt.Sprintf("cannot read the pending join: %v", err))
			} else if ok {
				in.HubURL = rec.URL
			}
			if _, ok, err := enr.LoadRegisterResume(ctx); err != nil {
				problems = append(problems, fmt.Sprintf("cannot read the registration: %v", err))
			} else {
				registrationSaved = ok
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		problems = append(problems, fmt.Sprintf("cannot look at the Worker state in %s: %v", core.StateDir, err))
	}

	// The LocalSystem service of an older release is a way to SYSTEM until it
	// is removed.
	query := deps.windowsService
	if query == nil {
		query = service.QueryWindowsService
	}
	if st, err := query(); err != nil {
		problems = append(problems, service.LegacyQueryFailure(err))
	} else if msg := service.LegacyServiceWarning(st); msg != "" {
		problems = append(problems, msg)
	}

	report := agent.BuildStatus(ctx, in)
	report.RegistrationSaved = registrationSaved
	if deps.access != nil {
		var problem string
		report.Access, problem = accessOf(ctx, deps.access, core.StateDir, report.Connection.Live)
		if problem != "" {
			report.Problems = append(report.Problems, problem)
		}
	}
	report.Problems = append(problems, report.Problems...)
	return report, nil
}

// addNamedSettingFlags adds the flags of the named settings only. Commands
// that do not use every Worker setting use it instead of addSettingFlags, so
// that a flag is never accepted and then ignored.
func addNamedSettingFlags(cmd *cobra.Command, reg *config.Registry, keys ...string) {
	for _, key := range keys {
		s, ok := reg.Lookup(key)
		if !ok || !s.HasFlag() || cmd.Flags().Lookup(s.FlagName()) != nil {
			continue
		}
		help := s.Help
		if help == "" {
			help = s.Key
		}
		cmd.Flags().String(s.FlagName(), "", fmt.Sprintf("%s (env %s)", help, s.EnvName()))
	}
}

// allowNewSessionsText is allow_new_sessions as the next start enforces it.
func allowNewSessionsText(res *config.Resolver, stateDir string) string {
	if config.ResolveAllowNewSessions(res, filepath.Join(stateDir, workerConfigName)) {
		return config.AllowNewSessionsOn
	}
	return config.AllowNewSessionsOff
}

// storedUsage returns the usage-meters document stored for the profile in
// stateDir, read through the verified reader: from the profile's private
// presence directory (the newest instance that has one) or, for a root Worker
// whose instance is known, from the public directory. Nil when there is none.
func storedUsage(stateDir, instance string) json.RawMessage {
	// Only the selected profile: no scan of the account's service registrations.
	r := presence.Reader{
		UID: os.Geteuid(), PublicRoot: presence.PublicRootFor(runtime.GOOS),
		PrivateDirs: []string{filepath.Join(stateDir, presence.PrivateDirName)},
	}
	for _, res := range r.Scan() {
		if res.Status == presence.StatusUnavailable || res.Candidate.Source != presence.SourcePrivate {
			continue
		}
		if instance != "" && res.Candidate.Instance != instance {
			continue
		}
		if raw, err := r.ReadUsage(res.Candidate); err == nil {
			return raw
		}
	}
	if instance != "" && presence.ValidInstance(instance) && r.PublicRoot != "" {
		c := presence.Candidate{Source: presence.SourcePublic, Dir: r.PublicRoot, Instance: instance}
		if res := r.Check(c); res.Status != presence.StatusUnavailable {
			if raw, err := r.ReadUsage(c); err == nil {
				return raw
			}
		}
	}
	return nil
}
