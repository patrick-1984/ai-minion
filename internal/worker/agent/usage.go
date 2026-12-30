package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

type usageRegistration interface {
	UsageGrantID(context.Context, string) (string, error)
	NativeUsage(context.Context, *ops.UsageReport, int64) error
}

// The narrow host interface makes a screen capture or keystroke impossible
// from the metrics projection.
type usageSessionHost interface {
	ListSessions(context.Context) ([]term.Session, error)
}

// A host with this metadata-only listing can identify the live profile
// behind a quota request independently of console sharing and input.
type usageProfileHost interface {
	ListUsageSessions(context.Context) ([]term.Session, error)
}

func (e *Executor) registerUsage(reg usageRegistration) {
	cache := usageInventoryCache{activeProfiles: e.activeUsageProfiles}
	e.Handle(ops.OpWorkerUsage, func(ctx context.Context, rq Request) (any, error) {
		_, a, err := prepare[ops.WorkerUsageArgs](rq)
		if err != nil {
			return nil, err
		}
		if a.WorkerID == "" || a.WorkerID != e.policy.WorkerID() {
			return nil, apiErr(proto.CodeForbidden, "", "usage requires this registered Worker's id")
		}
		grant, err := reg.UsageGrantID(ctx, a.WorkerID)
		if err != nil {
			return nil, internalErr("read usage registration", err)
		}
		if grant == "" {
			return nil, apiErr(proto.CodeForbidden, "", "usage monitoring is not enabled for this approved enrollment")
		}
		var r ops.UsageReport
		var quotaScopes map[string]string
		if a.Monitor != nil {
			owner := e.policy.OwnerID()
			origin := rq.Origin
			if owner == "" || rq.TargetWorkerID != a.WorkerID || origin == nil || origin.Kind != proto.OriginWorker ||
				origin.SourceWorkerID != a.WorkerID || origin.SourceWorkerOwnerID != owner || origin.Grant || origin.Validate() != nil {
				return nil, apiErr(proto.CodeForbidden, "", "only the Hub account collector can inspect a monitor")
			}
			probe, stop := context.WithTimeout(ctx, 8*time.Second)
			status, verified := e.inspectMonitor(probe, a.WorkerID, *a.Monitor)
			stop()
			if e.policy.OwnerID() != owner {
				return nil, apiErr(proto.CodeForbidden, "", "the usage enrollment changed")
			}
			r = ops.UsageReport{Version: ops.UsageVersion, ObservedAt: time.Now().UnixMilli(), MonitorStatus: status, MonitorVerified: verified}
		} else if a.AccountID != "" {
			if rq.Origin == nil || rq.Origin.Kind != proto.OriginWorker || rq.Origin.SourceWorkerID != a.WorkerID || rq.Origin.Grant {
				return nil, apiErr(proto.CodeForbidden, "", "only the Hub account collector can request a native limit refresh")
			}
			probe, stop := context.WithTimeout(ctx, 8*time.Second)
			var account ops.UsageAccount
			var queryErr error
			if a.ClaudeQuota {
				if rq.TargetWorkerID != a.WorkerID || rq.Origin.SourceWorkerOwnerID != e.policy.OwnerID() || rq.Origin.Validate() != nil {
					stop()
					return nil, apiErr(proto.CodeForbidden, "", "the Claude quota lease needs the current Worker enrollment")
				}
				account, queryErr = cache.claudeLimits(probe, grant, a.AccountID)
			} else {
				var managed bool
				account, queryErr, managed = e.codexMonitorLimits(probe, a.AccountID)
				if !managed {
					account, queryErr = cache.codexLimits(probe, grant, a.AccountID)
				}
			}
			stop()
			r = ops.UsageReport{Version: ops.UsageVersion, ObservedAt: time.Now().UnixMilli(), Probe: &ops.UsageProbe{Status: "ready"}}
			if queryErr == nil {
				r.Accounts = []ops.UsageAccount{account}
			} else {
				r.Probe.Status = "unavailable"
				var failure nativeFailure
				if errors.As(queryErr, &failure) {
					r.Probe.Status = failure.status
					r.Probe.RetryAfterSeconds = failure.retryAfter
				}
			}
		} else {
			// The inventory is refreshed first and the sessions are listed
			// after it: a forced refresh then never ends with a session list
			// that is older than the timestamp it carries.
			var scan ops.UsageReport
			refresh := cache.identityChanged(grant)
			if a.Inventory || refresh {
				if scan, err = cache.get(ctx, grant, a.Fresh || refresh); err != nil {
					return nil, err
				}
			}
			quotaScopes = make(map[string]string)
			r, err = usageSnapshotWithQuotaScopes(ctx, e.host, cache.profileAccounts(grant), quotaScopes, e.codexMonitorSummary)
			if err != nil {
				return nil, err
			}
			if a.Inventory || refresh {
				r.Inventory, r.Accounts, r.InventoryAt = scan.Inventory, mergeUsageAccounts(scan.Accounts, r.Accounts), scan.InventoryAt
			}
		}
		if a.AccountID == "" && a.Monitor == nil {
			if scoped, ok := reg.(interface {
				NativeUsageWith(context.Context, *ops.UsageReport, int64, store.NativeUsageRead) error
			}); ok {
				err = scoped.NativeUsageWith(ctx, &r, a.AfterEvent, store.NativeUsageRead{ClaudeScopes: quotaScopes, NoProcessAccess: !processAccessReadable()})
			} else {
				err = reg.NativeUsage(ctx, &r, a.AfterEvent)
			}
			if err != nil {
				return nil, internalErr("read local usage metadata", err)
			}
		}
		// An owner change or reset while a slow inventory was running cancels it.
		current, err := reg.UsageGrantID(ctx, a.WorkerID)
		if err != nil {
			return nil, internalErr("check usage registration", err)
		}
		if current == "" || current != grant {
			return nil, apiErr(proto.CodeForbidden, "", "the usage enrollment changed")
		}
		if err := fitUsageReport(&r, time.Now()); err != nil {
			return nil, apiErr(proto.CodeConflict, "", "usage report exceeds a collection bound")
		}
		return r, nil
	})
}

// usageDetector classifies the panes of the usage snapshot (tests replace it).
var usageDetector = agentdetect.New()

// usageProcTimeout bounds the one process-table query of a usage snapshot
// (tests shorten it).
var usageProcTimeout = agentdetect.SnapshotTimeout

// usageHarnessProvider names the vendor of a harness that has exactly one.
var usageHarnessProvider = map[string]string{"claude": "Anthropic", "codex": "OpenAI"}

func usageSnapshot(ctx context.Context, host usageSessionHost) (ops.UsageReport, error) {
	return usageSnapshotWithProfiles(ctx, host, nil)
}

type codexMonitorSummaryFunc func(context.Context, term.Session, term.PaneRef) (ops.UsageAccount, string, bool)

func usageSnapshotWithProfiles(ctx context.Context, host usageSessionHost, profiles usageAccountProfiles, dedicated ...codexMonitorSummaryFunc) (ops.UsageReport, error) {
	return usageSnapshotWithQuotaScopes(ctx, host, profiles, nil, dedicated...)
}

func usageSnapshotWithQuotaScopes(ctx context.Context, host usageSessionHost, profiles usageAccountProfiles,
	quotaScopes map[string]string, dedicated ...codexMonitorSummaryFunc) (ops.UsageReport, error) {
	list := host.ListSessions
	if h, ok := host.(usageProfileHost); ok {
		list = h.ListUsageSessions
	}
	// The report is stamped before the sessions are listed: a pane opened
	// while it is built is then absent from an older snapshot, never from a
	// newer one, so the Hub cannot take a live session for a stopped one.
	now := time.Now().UTC()
	at := now.UnixMilli()
	sessions, err := list(ctx)
	if err != nil {
		return ops.UsageReport{}, apiErr(proto.CodeConflict, "", "session metadata is unavailable")
	}
	r := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: at, Complete: true, Sessions: []ops.UsageSession{}}
	if len(sessions) > 256 {
		return r, apiErr(proto.CodeConflict, "", "session inventory exceeds the supported batch size")
	}
	accounts := map[string]ops.UsageAccount{}
	// One bounded process-table query serves every pane of this snapshot.
	detector := usageDetector.Snapshot(usageProcTimeout)
	monitor, canMonitor := host.(usageMonitorHost)
	canMonitor = canMonitor && monitor.UsageMonitorSupported()
	for _, s := range sessions {
		var started *int64
		if !s.Created.IsZero() && !s.Created.After(now) {
			v := s.Created.UnixMilli()
			started = &v
		}
		row := ops.UsageSession{ID: usageHostSessionID(s), Name: s.Name, ObservedAt: at, StartedAt: started, AuthMode: "unknown", TimeSource: "worker_measured", Source: "session-host"}
		if pane, ok := s.ActivePane(); ok {
			row.Folder = pane.Folder
			if len(dedicated) > 0 {
				if account, binding, ok := dedicated[0](ctx, s, pane.Ref); ok {
					row.Harness, row.Provider, row.AuthMode, row.AccountID = "codex", account.Provider, "subscription", account.ID
					row.MonitorBinding = binding
					accounts[account.ID] = account
					r.Sessions = append(r.Sessions, row)
					continue
				}
			}
			// The classifier also finds an agent started by a wrapper
			// (bash -c 'claude ...; exec bash'), where the pane's current
			// command is the shell. Only the process tree and the command
			// are read, never the screen.
			if c, pid := detector.Locate(ctx, agentdetect.Input{Command: pane.Ref.Command, PID: pane.Ref.PID}); c.ShownIsAgent() {
				row.Harness = c.ShownAgent()
				row.Provider = usageHarnessProvider[row.Harness]
				acc, dir, home, processHome := detectSessionAccessProfile(row.Harness, pid)
				row.AuthMode, row.CustomEndpoint = acc.Mode, acc.Kind == accessCustomEndpoint
				if a, ok := accessAccount(row.Provider, acc, at); ok {
					row.AccountID = a.ID
					accounts[a.ID] = a
				} else if profile := (usageAccountProfile{row.Harness, dir}); acc.Mode == "subscription" {
					binding, ok := profiles[profile]
					if ok && binding.home == home && binding.processHome == processHome && binding.current(profile, now) {
						// Inventory attests the account. Repeating that attestation in
						// snapshots would re-enable polling after an account change.
						row.AccountID = binding.account.ID
					}
				}
				monitorEligible := canMonitor && s.Instance != "" && (row.Harness == "claude" || row.Harness == "codex") && acc.Mode != "api"
				quotaEligible := quotaScopes != nil && row.Harness == "claude" && acc.Mode == "subscription" && row.AccountID != "" && started != nil
				if (monitorEligible || quotaEligible) && pid > 0 && detector.ForegroundPID(ctx, pane.Ref.PID, row.Harness) == pid {
					if process, reason := readMonitorProcess(row.Harness, pid); reason == "" {
						if monitorEligible {
							row.MonitorBinding = process.binding(s, pane.Ref, row.Harness)
							if row.MonitorBinding != "" {
								row.MonitorSeat = process.seat(s, pane.Ref, row.Harness)
								row.MonitorConversation = process.conversation(row.Harness)
							}
						}
						if quotaEligible {
							if scope := process.claudeQuotaScope(pane.Ref.ID, s.Created.Unix()); scope != "" {
								quotaScopes[row.ID] = scope
							}
						}
					}
				}
			}
		}
		r.Sessions = append(r.Sessions, row)
	}
	for _, a := range accounts {
		r.Accounts = append(r.Accounts, a)
	}
	slices.SortFunc(r.Accounts, func(a, b ops.UsageAccount) int { return strings.Compare(a.ID, b.ID) })
	if err := fitUsageReport(&r, time.Now()); err != nil {
		return ops.UsageReport{}, apiErr(proto.CodeConflict, "", "session metadata could not be represented")
	}
	return r, nil
}

// maxUsageAccounts is the wire bound on the accounts of one report.
const maxUsageAccounts = 128

// fitUsageReport makes the report valid by dropping what is optional: an
// account that cannot be represented (or beyond the bound) is left out and a
// bad label is emptied, so that growth or one odd account never invalidates
// the sessions and the rest of the report. Session-derived accounts (few,
// grouped by access kind) come before discovered ones when the bound cuts.
func fitUsageReport(r *ops.UsageReport, now time.Time) error {
	*r = r.DropBadLabels()
	kept := make([]ops.UsageAccount, 0, len(r.Accounts))
	probe := ops.UsageReport{Version: r.Version, ObservedAt: r.ObservedAt}
	for _, a := range r.Accounts {
		probe.Accounts = []ops.UsageAccount{a}
		if probe.Check(now) == nil {
			kept = append(kept, a)
		}
	}
	slices.SortStableFunc(kept, func(a, b ops.UsageAccount) int {
		return b2i(b.Source == "session-host") - b2i(a.Source == "session-host")
	})
	if len(kept) > maxUsageAccounts {
		kept = kept[:maxUsageAccounts]
	}
	slices.SortStableFunc(kept, func(a, b ops.UsageAccount) int {
		if a.ID == b.ID {
			return strings.Compare(a.SourceSessionID, b.SourceSessionID)
		}
		return strings.Compare(a.ID, b.ID)
	})
	r.Accounts = kept
	// Oversized quota detail is dropped, never the whole report.
	*r = r.Sanitize()
	return r.Check(now)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// mergeUsageAccounts keeps every account of both lists once per identity (id
// and source session): a discovered account wins over a session-derived one
// with the same identity, and the session-derived API accounts that no scan
// knows stay.
func mergeUsageAccounts(discovered, fromSessions []ops.UsageAccount) []ops.UsageAccount {
	var out []ops.UsageAccount
	seen := map[string]bool{}
	for _, accounts := range [][]ops.UsageAccount{discovered, fromSessions} {
		for _, a := range accounts {
			key := a.ID + "|" + a.SourceSessionID
			if !seen[key] {
				out = append(out, a)
				seen[key] = true
			}
		}
	}
	return out
}

var usageVersionPattern = regexp.MustCompile(`(?:^|[^0-9])v?([0-9]{1,6}\.[0-9]{1,6}(?:\.[0-9]{1,8})?(?:-[0-9A-Za-z.-]{1,24})?)(?:$|[^0-9])`)

// The Worker executes only known version commands without a shell, in the
// installed executable's directory, with bounded time and output. It never
// sends stdout or a full command line to the Hub.
func usageInventory(ctx context.Context) []ops.UsageHarness {
	out := make([]ops.UsageHarness, 0, 8)
	for _, name := range []string{"claude", "codex", "gemini", "opencode", "aider", "qwen", "cline"} {
		item := ops.UsageHarness{Name: name, Status: "unavailable"}
		path, err := exec.LookPath(name)
		if err == nil && filepath.IsAbs(path) {
			item.Status = "installed"
			probe, cancel := context.WithTimeout(ctx, 2*time.Second)
			cmd := exec.CommandContext(probe, path, "--version")
			cmd.Dir = filepath.Dir(path)
			cmd.WaitDelay = 200 * time.Millisecond
			var buf usageOutput
			cmd.Stdout = &buf
			cmd.Stderr = io.Discard
			probeInGroup(cmd)
			err := cmd.Run()
			endProbeGroup(cmd)
			// A helper the harness left running can hold the output open; the
			// harness itself exited cleanly and its output is complete.
			if err == nil || errors.Is(err, exec.ErrWaitDelay) {
				if match := usageVersionPattern.FindStringSubmatch(string(buf)); len(match) > 1 {
					item.Version = match[1]
				}
			}
			cancel()
		}
		out = append(out, item)
	}
	return out
}

type usageOutput []byte

func (b *usageOutput) Write(p []byte) (int, error) {
	const max = 4096
	if len(p) > max-len(*b) {
		return 0, errors.New("version output exceeds limit")
	}
	*b = append(*b, p...)
	return len(p), nil
}

// The wire format has one exporter field. Report installed only when
// all active Claude profiles have the integration. A successful install
// invalidates the inventory, including this aggregate.
func reportActiveClaudeExporter(inventory []ops.UsageHarness, dirs []string) {
	if len(dirs) == 0 {
		return
	}
	for i, h := range inventory {
		if h.Name != "claude" || h.Status != "installed" {
			continue
		}
		state := ops.UsageExporterInstalled
		for _, dir := range dirs {
			if s := claudeExporterStateIn(dir); s != ops.UsageExporterInstalled {
				state = s
				if issue := ClaudeExporterIssue(); issue != "" {
					state = issue
				}
				break
			}
		}
		inventory[i].Exporter = state
	}
}

func refreshClaudeExporter(inventory []ops.UsageHarness) {
	for i := range inventory {
		if inventory[i].Name == "claude" && inventory[i].Status == "installed" && inventory[i].Exporter == "" {
			inventory[i].Exporter = claudeExporterState()
			return
		}
	}
}

const usageForceInterval = 10 * time.Second

var usageInventoryGeneration atomic.Uint64

// InvalidateUsageInventory makes the next inventory request rescan after a
// local profile change. A scan already running belongs to the old generation.
func InvalidateUsageInventory() { usageInventoryGeneration.Add(1) }

type usageInventoryCache struct {
	activeProfiles func(context.Context) ([]ClaudeUsageProfile, []codexUsageProfile)
	profiles       usageAccountProfiles
	profileRefresh bool
	mu             sync.Mutex
	running        chan struct{}
	grant          string
	report         ops.UsageReport
	until          time.Time
	generation     uint64
	nextForced     time.Time
	commits        uint64 // scans that finished and were kept
	// claudeReader is the profile directory the next quota read of an
	// account begins with, when several profiles hold it (claudeLimits).
	claudeReader map[string]string
}

// identityChanged discovers credential file replacement without reading
// the credentials. Unavailable proofs clear the session binding until the
// bounded inventory refresh can verify the account again.
func (c *usageInventoryCache) identityChanged(grant string) bool {
	now := time.Now()
	c.mu.Lock()
	due := c.grant == grant && now.After(c.nextForced)
	refresh := c.profileRefresh
	profiles := c.profiles
	c.mu.Unlock()
	if !due {
		return false
	}
	if refresh {
		return true
	}
	for profile, binding := range profiles {
		if !binding.ambient && !binding.current(profile, now) {
			return true
		}
	}
	return false
}

func (c *usageInventoryCache) profileAccounts(grant string) usageAccountProfiles {
	c.mu.Lock()
	defer c.mu.Unlock()
	// An exporter change invalidates inventory, not account routing.
	// Keep the last mapping until the next scan for this enrollment.
	// The Codex reader verifies the account ID again before querying limits.
	if grant != "" && c.grant == grant {
		// A scan replaces this map atomically. Readers never mutate it.
		return c.profiles
	}
	return nil
}

// A confirmed login change invalidates this profile's session attribution.
// Keep other profiles usable and never let a late response evict a newer scan.
func (c *usageInventoryCache) codexLimits(ctx context.Context, grant, accountID string) (ops.UsageAccount, error) {
	c.mu.Lock()
	revision := c.commits
	dir, home := "", ""
	if c.grant == grant {
		dir = c.profiles.codexProfile(accountID)
		home = c.profiles[usageAccountProfile{"codex", dir}].home
	}
	c.mu.Unlock()
	account, err := codexAccount(ctx, dir, home, accountID)
	var failure nativeFailure
	var status nativeAuthStatus
	loginChanged := errors.As(err, &failure) && failure.status == "account_changed" || errors.As(err, &status)
	if !loginChanged {
		return account, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.grant == grant && c.commits == revision {
		for k, v := range c.profiles {
			if k.harness == "codex" && v.account.ID == accountID && (v.ambient && dir == "" || !v.ambient && k.dir == dir) {
				c.profiles = maps.Clone(c.profiles)
				delete(c.profiles, k)
				c.until = time.Time{}
				c.profileRefresh = true
				break
			}
		}
	}
	return account, err
}

func (c *usageInventoryCache) get(ctx context.Context, grant string, fresh bool) (ops.UsageReport, error) {
	c.mu.Lock()
	seen := c.commits
	c.mu.Unlock()
	for {
		c.mu.Lock()
		now := time.Now()
		if c.commits != seen {
			fresh = false // a scan finished since this request: it satisfies it
		}
		generation := usageInventoryGeneration.Load()
		force := fresh && !now.Before(c.nextForced)
		done := c.running
		valid := c.grant == grant && c.generation == generation && now.Before(c.until)
		if valid && !force && (!fresh || done == nil) {
			out := c.report
			// Order reports by when they saw the cached inventory, before
			// reading the profile outside the lock.
			out.ObservedAt = now.UnixMilli()
			out.Inventory = slices.Clone(out.Inventory)
			out.Accounts = slices.Clone(out.Accounts)
			c.mu.Unlock()
			refreshClaudeExporter(out.Inventory)
			return out, nil
		}
		// A manual request can share a scan already in progress; if that scan
		// is cancelled, the request scans on its own.
		if done != nil {
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				return ops.UsageReport{}, ctx.Err()
			case <-done:
				continue
			}
		}
		c.running = make(chan struct{})
		c.mu.Unlock()
		harnesses := usageInventory(ctx)
		hubPublic, _, _ := strings.Cut(grant, ":")
		accounts, profiles := discoverUsageAccounts(ctx, harnesses, hubPublic, c.activeProfiles)
		at := time.Now()
		ms := at.UnixMilli()
		markClaudeReaders(accounts, profiles, at)
		out := ops.UsageReport{Inventory: harnesses, Accounts: accounts, InventoryAt: &ms}
		c.mu.Lock()
		if ctx.Err() == nil {
			c.grant, c.generation, c.until, c.report = grant, generation, at.Add(5*time.Minute), out
			c.profiles = profiles
			c.profileRefresh = false
			c.commits++
			if force { // a cancelled scan spends no cooldown
				c.nextForced = at.Add(usageForceInterval)
			}
		}
		close(c.running)
		c.running = nil
		c.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return ops.UsageReport{}, err
		}
	}
}

var claudeExporterIssue atomic.Value // string

// SetClaudeExporterIssue records why the automatic exporter install did not
// happen ("off", "overridden", "conflict", or "" for none); the harness scan
// reports it.
func SetClaudeExporterIssue(state string) { claudeExporterIssue.Store(state) }

// ClaudeManagedSettingsFile is the machine-wide Claude Code settings file that
// outranks user settings (a variable so that tests can point it elsewhere).
var ClaudeManagedSettingsFile = claudeManagedSettingsPath()

// ClaudeExporterIssue returns the recorded install outcome (see
// SetClaudeExporterIssue).
func ClaudeExporterIssue() string { s, _ := claudeExporterIssue.Load().(string); return s }

func claudeManagedSettingsPath() string {
	switch runtime.GOOS {
	case "darwin":
		return "/Library/Application Support/ClaudeCode/managed-settings.json"
	case "windows":
		programFiles := os.Getenv("ProgramFiles")
		if programFiles == "" {
			programFiles = `C:\Program Files`
		}
		return filepath.Join(programFiles, "ClaudeCode", "managed-settings.json")
	}
	return "/etc/claude-code/managed-settings.json"
}

// ClaudeManagedOverrides reports whether the managed settings at path (the
// file and the drop-in files of the managed-settings.d directory beside it,
// Claude Code's documented locations on each OS) define a status line or
// control hooks, which user settings cannot override. It fails closed: a
// managed file or directory that exists but cannot be read within bounds, is
// not a regular file or cannot be parsed counts as an override, because its
// policy is unknown. A pipe in its place never stalls the caller.
func ClaudeManagedOverrides(path string) bool {
	files := []string{path}
	entries, err := os.ReadDir(filepath.Join(filepath.Dir(path), "managed-settings.d"))
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return true
	default:
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".json") && !strings.HasPrefix(e.Name(), ".") && !e.IsDir() {
				files = append(files, filepath.Join(filepath.Dir(path), "managed-settings.d", e.Name()))
			}
		}
	}
	for _, f := range files {
		if _, err := os.Stat(f); errors.Is(err, os.ErrNotExist) {
			continue
		}
		raw, ok := readProfileFile(f)
		if !ok {
			return true
		}
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &m) != nil {
			return true
		}
		for _, k := range []string{"statusLine", "disableAllHooks", "allowManagedHooksOnly"} {
			if _, ok := m[k]; ok {
				return true
			}
		}
	}
	return false
}

// ClaudeProfileDirs returns the Claude Code profile directories this Worker
// knows: the default one and CLAUDE_CONFIG_DIR.
func ClaudeProfileDirs() []string {
	var dirs []string
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".claude"))
	}
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); filepath.IsAbs(d) && !slices.Contains(dirs, d) {
		dirs = append(dirs, d)
	}
	return dirs
}

// claudeExporterState reports the exporter state of the default Claude profile
// (CLAUDE_CONFIG_DIR or ~/.claude): installed, absent, overridden (hooks
// disabled or managed settings win), off or conflict. Only the state leaves
// the Worker.
func claudeExporterState() string {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ops.UsageExporterAbsent
		}
		dir = filepath.Join(home, ".claude")
	}
	state := claudeExporterStateIn(dir)
	if state != ops.UsageExporterInstalled {
		if issue, _ := claudeExporterIssue.Load().(string); issue != "" {
			return issue
		}
	}
	return state
}
func claudeExporterStateIn(dir string) string {
	raw, ok := readProfileFile(filepath.Join(dir, "settings.json"))
	if !ok {
		return ops.UsageExporterAbsent
	}
	var s struct {
		StatusLine struct {
			Command string `json:"command"`
		} `json:"statusLine"`
		DisableAllHooks bool `json:"disableAllHooks"`
	}
	if json.Unmarshal(raw, &s) != nil || !strings.Contains(s.StatusLine.Command, "_claude-export") {
		return ops.UsageExporterAbsent
	}
	if s.DisableAllHooks || ClaudeManagedOverrides(ClaudeManagedSettingsFile) {
		return ops.UsageExporterOverridden
	}
	return ops.UsageExporterInstalled
}

// maxUsageLabel is the longest account label the Worker sends. It is the
// bound older Hubs (v0.19) accept; a longer login falls back to an opaque
// label instead of being cut.
const maxUsageLabel = 96

// accessAccount is the grouping row for sessions that use an API key or a
// custom endpoint: one per provider and access kind (see
// store.AggregateAPIAccount).
func accessAccount(provider string, acc sessionAccess, at int64) (ops.UsageAccount, bool) {
	if acc.Mode != "api" || provider == "" {
		return ops.UsageAccount{}, false
	}
	return store.AggregateAPIAccount(provider, acc.Kind == accessCustomEndpoint, at), true
}
