package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Names of the core Worker settings (Story 2.7), for callers that look them
// up by key.
const (
	KeyTmuxSocket    = "tmux_socket"
	KeyName          = "name"
	KeyShareExisting = "share_existing"
	KeyPreviewOnly   = "preview_only"
	KeyShareLock     = "share_lock"
	// KeyCallAPIKeyFile names the file of the Worker call key (F-01).
	KeyCallAPIKeyFile = "call_api_key_file"
	// KeyPipeAcceptFrom is the receiver policy for messages from other Workers.
	KeyPipeAcceptFrom = "pipe_accept_from"
	// KeyAllowNewSessions is the local block of new sessions created through
	// Minion: on (default) or off.
	KeyAllowNewSessions = "allow_new_sessions"

	// KeyUsageClaudeExporter turns the automatic install of the Claude Code
	// usage exporter on (auto, the default) or off.
	KeyUsageClaudeExporter = "usage_claude_exporter"
	KeyUsageCodexExporter  = "usage_codex_exporter"
)

// Values of allow_new_sessions.
const (
	AllowNewSessionsOn  = "on"
	AllowNewSessionsOff = "off"
)

// WorkerConfigFile is the file name of the Worker config file inside the
// state directory (AD-16).
const WorkerConfigFile = "config.json"

// Values of share_existing. They match the share modes of the Worker state
// database; the empty value means "not set".
const (
	ShareExistingAll   = "all"
	ShareExistingNone  = "none"
	ShareExistingLater = "later"
)

// MaxNameLength bounds the Worker name, in characters.
const MaxNameLength = 64

func init() { declareWorkerCore(Default) }

// declareWorkerCore declares the settings every Worker run needs. The flags
// are --tmux-socket, --name, --share-existing, --preview-only, --share-lock,
// --call-api-key-path (call_api_key_file) and --pipe-accept-from.
func declareWorkerCore(r *Registry) {
	r.Declare(Setting{
		Key:   KeyTmuxSocket,
		Scope: ScopeWorker,
		Help: "Path of the tmux server socket the Worker drives; the default is the user's default socket " +
			"(<TMUX_TMPDIR or /tmp>/tmux-<uid>/default)",
		DefaultFunc: func() (string, error) { return SystemPathEnv().TmuxSocket() },
	})
	r.Declare(Setting{
		Key:         KeyName,
		Scope:       ScopeWorker,
		Help:        "Display name of this Worker; the default is the host name",
		DefaultFunc: defaultWorkerName,
	})
	r.Declare(Setting{
		Key:   KeyShareExisting,
		Scope: ScopeWorker,
		Help: "Which tmux sessions are shared at start: all, none or later (nothing shared until decided). " +
			"Unset keeps the saved choice",
		Choices: []string{ShareExistingAll, ShareExistingNone, ShareExistingLater},
	})
	r.Declare(Setting{
		Key:     KeyPreviewOnly,
		Scope:   ScopeWorker,
		Help:    "Refuse every write to a session: sessions can be listed and read only (true or false)",
		Default: "false",
		Choices: []string{"true", "false"},
	})
	r.Declare(Setting{
		Key:   KeyShareLock,
		Scope: ScopeWorker,
		Help: "Lock the share selection locally: the Hub can no longer change which sessions are shared " +
			"(share_set is refused); you still change it here (true or false)",
		Default: "false",
		Choices: []string{"true", "false"},
	})
	r.Declare(Setting{
		Key:   KeyCallAPIKeyFile,
		Scope: ScopeWorker,
		// The registry reserves names ending in _FILE for the file form of
		// secrets; the key lives in the file, so this setting is a path.
		Env: "MINION_CALL_API_KEY_PATH",
		Help: "File with the Worker-bound API key (mn_...) that this Worker's local commands and local MCP use for " +
			"calls to other Workers through the Hub. Mode 0600, owned by the Worker's user; read again on every call. " +
			"Unset: this Worker can message only itself",
	})
	r.Declare(Setting{
		Key:   KeyPipeAcceptFrom,
		Scope: ScopeWorker,
		Help: "Which other Workers may send messages (pipe_send, send_text, send_keys, answer, set_task) to sessions of " +
			"this Worker: none (default), owner-workers (Workers of the same owner), or a comma-separated list of " +
			"Worker ids or fingerprints. Messages from the Worker itself are always accepted. Local setting only; " +
			"the Hub cannot change it",
		Default: PipeAcceptNone,
	})
	r.Declare(Setting{
		Key:   KeyAllowNewSessions,
		Scope: ScopeWorker,
		Help: "Allow new sessions created through Minion (on or off). off refuses session_create from every origin (the Hub, " +
			"local commands, mn, MCP) and the Hub cannot lift it; existing sessions keep working. off from the config file " +
			"also holds against an on in the environment. A writable shared terminal can still start programs by typing",
		Default: AllowNewSessionsOn,
		Choices: []string{AllowNewSessionsOn, AllowNewSessionsOff},
	})
	r.Declare(Setting{
		Key:   KeyUsageClaudeExporter,
		Scope: ScopeWorker,
		Help: "Install the Minion status-line exporter in Claude Code settings once usage monitoring is accepted (auto or off). " +
			"Your existing status line keeps working. off leaves Claude Code settings alone",
		Default: "auto",
		Choices: []string{"auto", "off"},
	})
	r.Declare(Setting{
		Key:     KeyUsageCodexExporter,
		Scope:   ScopeWorker,
		Help:    "Configure local Codex lifecycle hooks once usage monitoring is accepted (auto or off). Review the hooks in Codex with /hooks. off disables Minion's Codex lifecycle recording",
		Default: "auto",
		Choices: []string{"auto", "off"},
	})
}

// ResolveAllowNewSessions reports whether new sessions may be created through
// Minion. It reads the config file again at every call, so that a change made
// by `minion worker config set` applies at once, and it fails closed: a value
// that is not "on", from the flag, the environment or the file (a block saved
// in the file is not lifted by an "on" in a service environment), or a config
// file that cannot be read, blocks.
func ResolveAllowNewSessions(res *Resolver, configPath string) bool {
	if res == nil {
		return true
	}
	r := *res
	file, err := LoadFile(configPath)
	if err != nil {
		return false
	}
	r.File = file
	v, err := r.Resolve(KeyAllowNewSessions)
	if err != nil || v.Value != AllowNewSessionsOn {
		return false
	}
	saved, ok, _ := file.Lookup(KeyAllowNewSessions)
	return !ok || saved == AllowNewSessionsOn
}

// Values of pipe_accept_from besides a list of Worker ids and fingerprints.
const (
	PipeAcceptNone         = "none"
	PipeAcceptOwnerWorkers = "owner-workers"
)

// MaxPipeAcceptEntries bounds the list form of pipe_accept_from.
const MaxPipeAcceptEntries = 256

// PipeAcceptFrom is the resolved pipe_accept_from. The zero value is none.
type PipeAcceptFrom struct {
	// OwnerWorkers accepts every Worker whose owner is the owner of this Worker.
	OwnerWorkers bool
	// Allow lists the accepted Workers: ids as written, fingerprints in
	// canonical lowercase. Empty with OwnerWorkers false is none.
	Allow []string
}

// String returns the setting form: none, owner-workers or the list.
func (a PipeAcceptFrom) String() string {
	switch {
	case a.OwnerWorkers:
		return PipeAcceptOwnerWorkers
	case len(a.Allow) == 0:
		return PipeAcceptNone
	}
	return strings.Join(a.Allow, ",")
}

// ParsePipeAcceptFrom parses the value of pipe_accept_from. The empty string
// is none. The error never repeats the value.
func ParsePipeAcceptFrom(v string) (PipeAcceptFrom, error) {
	v = strings.TrimSpace(v)
	switch strings.ToLower(v) {
	case "", PipeAcceptNone:
		return PipeAcceptFrom{}, nil
	case PipeAcceptOwnerWorkers:
		return PipeAcceptFrom{OwnerWorkers: true}, nil
	}
	var out PipeAcceptFrom
	for _, e := range strings.Split(v, ",") {
		e = strings.TrimSpace(e)
		switch {
		case e == "":
			return PipeAcceptFrom{}, fmt.Errorf("the list has an empty entry")
		case strings.EqualFold(e, PipeAcceptNone) || strings.EqualFold(e, PipeAcceptOwnerWorkers):
			return PipeAcceptFrom{}, fmt.Errorf("%s cannot be combined with other entries", PipeAcceptNone+" and "+PipeAcceptOwnerWorkers)
		case len(e) == 52:
			e = strings.ToLower(e)
			if !validFingerprintEntry(e) {
				return PipeAcceptFrom{}, fmt.Errorf("an entry is neither a Worker id nor a fingerprint")
			}
		default:
			if !validWorkerIDEntry(e) {
				return PipeAcceptFrom{}, fmt.Errorf("an entry is neither a Worker id nor a fingerprint")
			}
		}
		if !slices.Contains(out.Allow, e) {
			out.Allow = append(out.Allow, e)
		}
		if len(out.Allow) > MaxPipeAcceptEntries {
			return PipeAcceptFrom{}, fmt.Errorf("the list has more than %d entries", MaxPipeAcceptEntries)
		}
	}
	return out, nil
}

// validFingerprintEntry is the syntactic check of a lowercase fingerprint (AD-5):
// 52 characters of the RFC 4648 base32 alphabet, the last one canonical (the
// 4 unused bits of 256 bits are zero, so it is "a" or "q"). The config package
// may not import internal/identity (AD-1), so the check is repeated here; the
// consumer compares the entry with real fingerprints, so a lookalike never
// matches anything.
func validFingerprintEntry(e string) bool {
	if len(e) != 52 {
		return false
	}
	for _, r := range e {
		if (r < 'a' || r > 'z') && (r < '2' || r > '7') {
			return false
		}
	}
	return e[51] == 'a' || e[51] == 'q'
}

// validWorkerIDEntry accepts the shape of a Worker id, a UUID in the canonical
// 8-4-4-4-12 hexadecimal form, and nothing else.
func validWorkerIDEntry(e string) bool {
	if len(e) != 36 {
		return false
	}
	for i, r := range e {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if r != '-' {
				return false
			}
		case (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F'):
			return false
		}
	}
	return true
}

// defaultWorkerName is the short host name (the part before the first dot),
// cut to MaxNameLength characters, or "minion" when the OS reports none. A
// long host name (CI runners, some cloud hosts) must not stop a Worker that
// was given no name; an explicit name is still validated strictly.
func defaultWorkerName() (string, error) {
	h, err := os.Hostname()
	if err != nil {
		return "minion", nil
	}
	return shortWorkerName(h), nil
}

// shortWorkerName derives the default Worker name from a host name.
func shortWorkerName(host string) string {
	h := strings.TrimSpace(host)
	if i := strings.IndexByte(h, '.'); i > 0 {
		h = h[:i]
	}
	if r := []rune(h); len(r) > MaxNameLength {
		h = string(r[:MaxNameLength])
	}
	h = strings.TrimSpace(h)
	if h == "" {
		return "minion"
	}
	return h
}

// TmuxSocket returns the socket a tmux client without -S and -L uses when it
// is not asked otherwise: <TMUX_TMPDIR or /tmp>/tmux-<uid>/default, as an
// absolute path. tmux does not exist on Windows (ConPTY hosts the sessions
// there), so the result is empty.
func (p PathEnv) TmuxSocket() (string, error) {
	if p.GOOS == "windows" {
		return "", nil
	}
	dir := p.Getenv("TMUX_TMPDIR")
	if dir == "" {
		dir = "/tmp"
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("cannot make TMUX_TMPDIR %q absolute: %w", dir, err)
	}
	return filepath.Join(abs, "tmux-"+strconv.Itoa(p.UID), "default"), nil
}

// WorkerCore is the resolved core configuration of a Worker run. The tmux
// socket is resolved here once and handed to every module (AD-13).
type WorkerCore struct {
	// StateDir is the absolute Worker state directory.
	StateDir string
	// TmuxSocket is the absolute tmux socket path. It is empty on Windows,
	// where sessions are hosted by ConPTY.
	TmuxSocket string
	// Name is the Worker's display name.
	Name string
	// ShareExisting is "all", "none", "later", or "" when no source set it:
	// the saved share selection then stays as it is.
	ShareExisting string
	// PreviewOnly refuses every write to a session.
	PreviewOnly bool
	// ShareLock refuses a change of the share selection from the Hub (share_set).
	ShareLock bool
	// CallAPIKeyFile is the file of the Worker call key; empty when unset. It is
	// the path only: the key is read again on every call.
	CallAPIKeyFile string
	// PipeAcceptFrom is the receiver policy for messages from other Workers.
	PipeAcceptFrom PipeAcceptFrom
	// Managed is the managed host spec: the tmux binary every host factory
	// uses and the Android managed mode.
	Managed ManagedHost
}

// ResolveWorkerCore resolves the core Worker settings with res (a Worker
// resolver) and validates them. A relative path is made absolute against the
// current directory, once, so that nothing later depends on where the process
// changes to.
func ResolveWorkerCore(res *Resolver) (WorkerCore, error) {
	var wc WorkerCore
	get := func(key string) (Resolved, error) { return res.Resolve(key) }

	state, err := get(KeyStateDir)
	if err != nil {
		return wc, err
	}
	if state.Value == "" {
		return wc, fmt.Errorf("setting %q is empty; give a state directory", KeyStateDir)
	}
	if wc.StateDir, err = filepath.Abs(state.Value); err != nil {
		return wc, fmt.Errorf("setting %q: %w", KeyStateDir, err)
	}

	sock, err := get(KeyTmuxSocket)
	if err != nil {
		return wc, err
	}
	if sock.Value == "" && SystemPathEnv().GOOS != "windows" {
		return wc, fmt.Errorf("setting %q is empty; give the path of a tmux socket or leave it unset for the default", KeyTmuxSocket)
	}
	if sock.Value != "" {
		if wc.TmuxSocket, err = filepath.Abs(sock.Value); err != nil {
			return wc, fmt.Errorf("setting %q: %w", KeyTmuxSocket, err)
		}
	}

	name, err := get(KeyName)
	if err != nil {
		return wc, err
	}
	if wc.Name, err = validateWorkerName(name.Value); err != nil {
		return wc, fmt.Errorf("setting %q (%s): %w", KeyName, name.Source, err)
	}

	share, err := get(KeyShareExisting)
	if err != nil {
		return wc, err
	}
	wc.ShareExisting = share.Value

	prev, err := get(KeyPreviewOnly)
	if err != nil {
		return wc, err
	}
	if wc.PreviewOnly, err = strconv.ParseBool(prev.Value); err != nil {
		return wc, fmt.Errorf("setting %q (%s): invalid value %q, expected true or false", KeyPreviewOnly, prev.Source, prev.Value)
	}
	lock, err := get(KeyShareLock)
	if err != nil {
		return wc, err
	}
	if wc.ShareLock, err = strconv.ParseBool(lock.Value); err != nil {
		return wc, fmt.Errorf("setting %q (%s): invalid value %q, expected true or false", KeyShareLock, lock.Source, lock.Value)
	}
	ck, err := get(KeyCallAPIKeyFile)
	if err != nil {
		return wc, err
	}
	if p := strings.TrimSpace(ck.Value); p != "" {
		if wc.CallAPIKeyFile, err = filepath.Abs(p); err != nil {
			return wc, fmt.Errorf("setting %q: %w", KeyCallAPIKeyFile, err)
		}
	}
	acc, err := get(KeyPipeAcceptFrom)
	if err != nil {
		return wc, err
	}
	if wc.PipeAcceptFrom, err = ParsePipeAcceptFrom(acc.Value); err != nil {
		return wc, fmt.Errorf("setting %q (%s): %w", KeyPipeAcceptFrom, acc.Source, err)
	}
	if wc.Managed, err = ResolveManagedHost(res); err != nil {
		return wc, err
	}
	if wc.Managed.Android && sock.Source == SourceDefault {
		return wc, fmt.Errorf("setting %q is android: %q must name the private socket of the managed tmux server", KeyManagedHost, KeyTmuxSocket)
	}
	if wc.Managed.Claude {
		if err := checkClaudeStateDir(state, wc.StateDir, SystemPathEnv()); err != nil {
			return wc, err
		}
		if name.Source == SourceDefault {
			wc.Name = ClaudeWorkerName(wc.Name)
		}
		// The Worker of a Claude app has no terminal, and it calls other
		// Workers as itself only: never with a Worker call key.
		wc.TmuxSocket, wc.CallAPIKeyFile = "", ""
	}
	return wc, nil
}

// ClaudeNameSuffix ends the default name of the Worker of a Claude desktop
// app installation: <short host name>-claude.
const ClaudeNameSuffix = "-claude"

// ClaudeWorkerName is the default name of the Worker of a Claude desktop app
// installation: the short host name host (as the default Worker name) with
// [ClaudeNameSuffix], cut so that the whole name fits [MaxNameLength]. The Hub
// makes it unique per owner at enrolment (-2, -3).
func ClaudeWorkerName(host string) string {
	base := []rune(shortWorkerName(host))
	if max := MaxNameLength - len(ClaudeNameSuffix); len(base) > max {
		base = base[:max]
	}
	return strings.TrimSpace(string(base)) + ClaudeNameSuffix
}

// checkClaudeStateDir refuses the state directory of a Worker in the managed
// mode claude unless it was given explicitly (the extension's manifest names
// it), as an absolute path, and is not the default state directory: a
// default, an inherited relative value or the directory of the normal Worker
// of this user would make the app share the key and the pairing of that
// Worker. The directory of the normal Worker is also refused under another
// name (a symbolic link or a junction to it, gate v3 finding 8): when both
// exist, they are compared as files. Any folder not named as a state folder
// of an installation ([IsClaudeStateDir]) is refused too.
func checkClaudeStateDir(state Resolved, abs string, env PathEnv) error {
	if state.Source == SourceDefault {
		return fmt.Errorf("setting %q is claude: %q must name the state directory of this app installation (the plugin's launcher sets it)", KeyManagedHost, KeyStateDir)
	}
	if !filepath.IsAbs(strings.TrimSpace(state.Value)) {
		return fmt.Errorf("setting %q is claude: %q (%s) must be an absolute path", KeyManagedHost, KeyStateDir, state.Source)
	}
	if def, err := env.StateDir(); err == nil && def != "" {
		same := filepath.Clean(def) == filepath.Clean(abs)
		if !same {
			fa, errA := os.Stat(abs)
			fd, errD := os.Stat(def)
			same = errA == nil && errD == nil && os.SameFile(fa, fd)
		}
		if same {
			return fmt.Errorf("setting %q is claude: %q must not be the state directory of the normal Worker (%s)", KeyManagedHost, KeyStateDir, def)
		}
	}
	// A custom state directory of a normal Worker, inherited from the
	// environment, is not the default one either (drift v3 item 1): the app's
	// folder is the one its manifest names, so only that name is accepted.
	if !IsClaudeStateDir(abs) {
		return fmt.Errorf("setting %q is claude: %q (%s) must be a folder named %s (or %s-<installation>), the state folder of this app installation (the plugin's launcher sets it)", KeyManagedHost, KeyStateDir, state.Source, ClaudeStateDirName, ClaudeStateDirName)
	}
	return nil
}

// ClaudeStateDirName is the name of the state folder of a Claude desktop app
// installation; the extension's manifest puts it in the user's home folder.
// Further installations of the same user have folders of their own next to
// it ([ClaudeInstallationStateDir]).
const ClaudeStateDirName = ".minion-claude-app"

// validateWorkerName trims the name and checks it is a short single line of
// printable characters.
func validateWorkerName(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", fmt.Errorf("the name is empty")
	}
	if utf8.RuneCountInString(v) > MaxNameLength {
		return "", fmt.Errorf("the name is longer than %d characters", MaxNameLength)
	}
	for _, r := range v {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return "", fmt.Errorf("the name holds a control or invalid character")
		}
	}
	return v, nil
}
