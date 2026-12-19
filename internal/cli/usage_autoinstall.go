package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// usageAutoInstallEvery is how often a running Worker looks again, which also
// covers a profile that appears after the start.
const usageAutoInstallEvery = 10 * time.Minute

// usageAutoInstallPending is how often it looks while the Worker is not yet
// enrolled or usage monitoring is not yet accepted, so a newly joined Worker
// reports usage within a minute instead of after the first long interval.
const usageAutoInstallPending = 30 * time.Second

// autoInstallClaudeExporter installs the Claude Code usage exporter in every
// Claude profile the Worker knows, once usage monitoring is accepted. It
// reuses installClaudeUsage, which is idempotent, keeps the previous status
// line and refuses a setup it cannot keep. A profile under managed settings is
// never touched. The outcome is reported through the harness scan. It reports
// pending when a profile waits for enrollment or for the usage consent.
func autoInstallClaudeExporter(ctx context.Context, res *config.Resolver, stateDir string, lookup func(string) (string, bool), active ...agent.ClaudeUsageProfile) (pending bool) {
	// Fail closed: only a policy that resolved to "auto" allows an edit. An
	// invalid or unreadable policy does nothing and reports a conflict.
	if res == nil {
		agent.SetClaudeExporterIssue(ops.UsageExporterConflict)
		return false
	}
	v, err := res.Resolve(config.KeyUsageClaudeExporter)
	switch {
	case err != nil:
		agent.SetClaudeExporterIssue(ops.UsageExporterConflict)
		return false
	case v.Value != "auto":
		agent.SetClaudeExporterIssue(ops.UsageExporterOff)
		return false
	}
	agent.SetClaudeExporterIssue("")
	if agent.ClaudeManagedOverrides(agent.ClaudeManagedSettingsFile) {
		agent.SetClaudeExporterIssue(ops.UsageExporterOverridden)
		return false
	}
	binary, err := os.Executable()
	if err != nil {
		return false
	}
	shell, powerShell, err := claudeUsageShell(lookup)
	if err != nil {
		return false
	}
	activeByDir := make(map[string]agent.ClaudeUsageProfile, len(active))
	activeDirs := make([]string, 0, len(active))
	for _, profile := range active {
		activeByDir[profile.Dir] = profile
		activeDirs = append(activeDirs, profile.Dir)
	}
	for _, dir := range existingUsageDirs(agent.ClaudeProfileDirs(), activeDirs) {
		if ctx.Err() != nil {
			return pending
		}
		if activeByDir[dir].Ambiguous {
			continue
		}
		discover := agent.CurrentClaudeSubscription
		integration := claudeUsageIntegration{Version: 1, Binary: binary, StateDir: stateDir, Shell: shell, PowerShell: powerShell}
		if profile, ok := activeByDir[dir]; ok {
			discover = func(ctx context.Context, _ string) (ops.UsageAccount, bool) {
				return profile.CurrentSubscription(ctx)
			}
			integration.AutoProfileMode = claudeProfileOverride
			if profile.Home != "" {
				integration.AutoProfileMode = claudeProfileHome
			}
		}
		_, err := installClaudeUsage(ctx, dir, integration, discover)
		switch {
		case errors.Is(err, errClaudeNotEnrolled), errors.Is(err, errClaudeNotAccepted):
			pending = true
		case err == nil:
			claudeExporterConflicts.Delete(dir)
		case ctx.Err() != nil:
		case errors.Is(err, errClaudeHooksDisabled), errors.Is(err, errClaudeManaged):
			agent.SetClaudeExporterIssue(ops.UsageExporterOverridden)
		default:
			agent.SetClaudeExporterIssue(ops.UsageExporterConflict)
			noteClaudeExporterConflict(dir, claudeExporterConflictCode(err))
		}
	}
	return pending
}

// Keep the configured profiles first. An absent default profile must not
// prevent integration into a running session's existing profile.
func existingUsageDirs(configured, active []string) []string {
	var dirs []string
	for _, candidates := range [][]string{configured, active} {
		for _, dir := range candidates {
			if !filepath.IsAbs(dir) {
				continue
			}
			dir = filepath.Clean(dir)
			if slices.Contains(dirs, dir) {
				continue
			}
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				dirs = append(dirs, dir)
			}
		}
	}
	return dirs
}

type usageProfileLookup func(context.Context) ([]agent.ClaudeUsageProfile, []string)

// Avoid querying tmux for the installer until this enrollment allows
// profile edits. Both installers independently recheck before writing.
func exporterProfiles(ctx context.Context, stateDir string, discover usageProfileLookup) ([]agent.ClaudeUsageProfile, []string) {
	st, err := store.OpenContext(ctx, stateDir)
	if err != nil {
		return nil, nil
	}
	defer func() { _ = st.Close() }()
	enrollment, err := st.LoadEnrollment(ctx)
	if err != nil {
		return nil, nil
	}
	if ok, err := st.UsageRegistration(ctx, enrollment.WorkerID); err != nil || !ok {
		return nil, nil
	}
	if grant, err := st.UsageGrantID(ctx, enrollment.WorkerID); err != nil || grant == "" {
		return nil, nil
	}
	return discover(ctx)
}

// Check for newly active Linux profiles every 30 seconds. Only repeat
// the expensive native probes on change, pending acceptance or the normal
// ten-minute refresh. Never retain a list of profiles across Worker runs.
func runUsageAutoInstall(ctx context.Context, resolver func() *config.Resolver, stateDir string, lookup func(string) (string, bool), discover usageProfileLookup) {
	var lastClaude []agent.ClaudeUsageProfile
	var lastCodex []string
	var next time.Time
	for ctx.Err() == nil {
		var claude []agent.ClaudeUsageProfile
		var codex []string
		if discover != nil {
			claude, codex = exporterProfiles(ctx, stateDir, discover)
		}
		wait := usageAutoInstallEvery
		if !time.Now().Before(next) || !slices.Equal(lastClaude, claude) || !slices.Equal(lastCodex, codex) {
			res := resolver()
			claudePending := autoInstallClaudeExporter(ctx, res, stateDir, lookup, claude...)
			codexPending := autoInstallCodexExporter(ctx, res, stateDir, lookup, codex...)
			if claudePending || codexPending {
				wait = usageAutoInstallPending
			}
			lastClaude, lastCodex = claude, codex
			next = time.Now().Add(wait)
		}
		if runtime.GOOS == "linux" {
			wait = usageAutoInstallPending
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// claudeExporterConflicts remembers the last refusal reported per profile, so
// a conflict that stays is logged once and not at every pass.
var claudeExporterConflicts sync.Map

// claudeExporterConflictCode names why the installer left a profile alone,
// as one of a fixed set of codes: the error text may quote settings content
// and is not logged.
func claudeExporterConflictCode(err error) string {
	text := ""
	if err != nil {
		text = err.Error()
	}
	switch {
	case errors.Is(err, errClaudeSettingsChanged), errors.Is(err, errClaudeSettingsConflict):
		return "settings_changed_meanwhile"
	case strings.Contains(text, "different Minion setup"):
		return "other_minion_setup"
	case strings.Contains(text, "status line changed since integration"):
		return "status_line_changed"
	case strings.Contains(text, "settings cannot be verified"):
		return "unverified_exporter"
	case strings.Contains(text, "JSON object"), strings.Contains(text, "read Claude Code settings"):
		return "settings_unreadable"
	case strings.Contains(text, "file size"):
		return "settings_too_large"
	}
	return "other"
}

// noteClaudeExporterConflict logs that the automatic installer left a
// Claude Code profile alone, with the reason code only: no profile path and
// no error text. Until it is resolved that profile's status line and hooks
// may record nothing.
func noteClaudeExporterConflict(dir, code string) {
	if last, ok := claudeExporterConflicts.Swap(dir, code); ok && last == code {
		return
	}
	claudeInstallNotice("the Claude Code usage exporter was not installed or refreshed in a profile; its usage and session activity may be missing",
		"reason", code)
}
