//go:build linux && !android

package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/keep"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

// claudeRegistered reads the conversation a Claude Code process holds now
// from Claude Code's own session registry in that process's profile
// (<profile>/sessions/<pid>.json). Claude Code rewrites the entry when its
// clear command starts another conversation, and leaves entries of dead
// processes behind. The entry counts only when it is a regular file of the
// Worker's user in an owned sessions directory, names this pid and this
// process's start time, and carries a canonical conversation id.
func claudeRegistered(p monitorProcess) (keep.ClaudeSession, bool) {
	if p.pid <= 0 || p.birth == "" || !filepath.IsAbs(p.profile) {
		return keep.ClaudeSession{}, false
	}
	dir := filepath.Join(filepath.Clean(p.profile), "sessions")
	if !ownedMaintenanceDir(dir) {
		return keep.ClaudeSession{}, false
	}
	path := filepath.Join(dir, strconv.Itoa(p.pid)+".json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 64<<10 {
		return keep.ClaudeSession{}, false
	}
	if owner, ok := info.Sys().(*syscall.Stat_t); !ok || int(owner.Uid) != os.Geteuid() || info.Mode().Perm()&0o022 != 0 {
		return keep.ClaudeSession{}, false
	}
	raw, ok := readProfileFile(path)
	if !ok {
		return keep.ClaudeSession{}, false
	}
	entry, ok := keep.ParseClaudeSession(raw)
	// The birth ends in the start time the registry records.
	_, started, cut := cutLast(p.birth, ":")
	if !ok || !cut || entry.PID != p.pid || entry.ProcStart != started || agentdetect.ProcessBirth(p.pid) != p.birth {
		return keep.ClaudeSession{}, false
	}
	return entry, true
}

func cutLast(s, sep string) (string, string, bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

// claudeRestartTarget is the conversation a guarded restart is for.
type claudeRestartTarget struct {
	// conversation is its grant-scoped digest, as in the lifecycle evidence.
	conversation string
	// respawn is the plain conversation id tmux has to resume when the
	// pane's start command names another one (after Claude Code's clear
	// command); empty when the start command already resumes it.
	respawn string
	// unobserved: no lifecycle evidence, the id is the registry's.
	unobserved bool
}

// claudeRestartConversation decides which conversation the process holds and
// whether its activity allows a restart. With lifecycle evidence today's
// rules apply, and Claude Code's own registry must name the same
// conversation when it can be read. For a session left alone (leftAlone: an
// old enough process, no lifecycle event for restartAloneAfter, no work
// left open by an older one) the registry alone names the conversation. A
// registry entry that does not call the session idle refuses on both paths.
// A wait code of ops.UsageMaintenanceWaitReasons tells why not; ok is false
// then.
func (m *usageMaintenanceRun) claudeRestartConversation(ctx context.Context, current monitorSession, wrapped paneRespawn, isWrapped bool) (claudeRestartTarget, string, bool) {
	now := time.Now()
	evidence, found, err := m.state.MonitorHarnessState(ctx, current.session.Name, current.pane.ID, "claude", current.session.Created.Unix(), now)
	if err != nil {
		return claudeRestartTarget{}, "", false
	}
	registered, known := claudeRegistered(current.process)
	digest := func(id string) string { return ops.UsageID("claude-state-session", m.grant, id) }
	var target claudeRestartTarget
	if known && registered.Status != "idle" && (registered.Status != "" || !found) {
		// Claude Code itself does not call the session idle. A record
		// without a status (another Claude Code version) refuses only when
		// it stands in for lifecycle evidence.
		return claudeRestartTarget{}, "wait_activity", false
	}
	if found {
		if monitorIdleEvidence(current, evidence, true, now) != "" || evidence.NativeID == "" || evidence.ProcessBirth != current.process.birth {
			return claudeRestartTarget{}, "wait_activity", false
		}
		if known && digest(registered.SessionID) != evidence.NativeID {
			// The hooks and the registry disagree: one of them is behind.
			return claudeRestartTarget{}, "wait_conversation", false
		}
		target.conversation = evidence.NativeID
	} else {
		held := ""
		if known {
			held = digest(registered.SessionID)
		}
		if wait := m.leftAlone(ctx, current, "claude", held, now); wait != "" {
			return claudeRestartTarget{}, wait, false
		}
		if !known {
			return claudeRestartTarget{}, "wait_conversation", false
		}
		target.conversation, target.unobserved = digest(registered.SessionID), true
	}
	if isWrapped && target.conversation != digest(wrapped.id) {
		// The process holds another conversation than its start command
		// names. tmux can resume it only by its plain id, with a start
		// command that names it instead.
		host, hostOK := current.starts.(paneReplaceHost)
		if _, ok := wrapped.resuming("claude", registered.SessionID, claudeResumeOf); !known || !hostOK || !ok ||
			!host.UsageMonitorInputSupported() || digest(registered.SessionID) != target.conversation {
			return claudeRestartTarget{}, "wait_conversation", false
		}
		target.respawn = registered.SessionID
	}
	return target, "", true
}

// claudeUnobservedResume confirms a restart that began without lifecycle
// evidence when the restarted process recorded none either (its exporter is
// silent): the registry entry of the new process, written by the release
// the restart was for, names the conversation of the receipt. The caller has
// verified the process, its launch arguments and its screen.
//
// Any lifecycle event since the restart began that does not project to a
// state (a session end, for example) refuses: only complete silence lets
// the registry stand in.
func (m *usageMaintenanceRun) claudeUnobservedResume(ctx context.Context, current monitorSession) bool {
	r := m.receipt
	quiet, ok := m.state.(interface {
		MonitorHarnessQuiet(context.Context, string, string, string, int64, time.Time) (bool, error)
	})
	if !r.Unobserved || !ok {
		return false
	}
	if silent, err := quiet.MonitorHarnessQuiet(ctx, current.session.Name, current.pane.ID, "claude", current.session.Created.Unix(),
		time.Unix(0, r.StartedAt)); err != nil || !silent {
		return false
	}
	registered, known := claudeRegistered(current.process)
	return known && registered.Version == r.Available &&
		ops.UsageID("claude-state-session", m.grant, registered.SessionID) == r.Conversation
}

// ordinaryInput reports whether the session allows ordinary input: the
// access map alone never opens an unshared console for a restart that has
// no lifecycle evidence.
func (m *usageMaintenanceRun) ordinaryInput(ctx context.Context, current monitorSession) bool {
	return m.executor.checkPolicy(ctx, ops.Target{SessionName: current.session.Name}, true) == nil
}

// paneReplaceHost respawns a pane with another start command under the
// guards of RespawnUsageMonitor.
type paneReplaceHost interface {
	paneRespawnHost
	UsageMonitorInputSupported() bool
	RespawnUsageMonitorAs(context.Context, term.PaneRef, string, string, string, string, []string) error
}

// startMarker is an inert marker command at the very start of a start
// script: ":" with plain words, closed by ";" (workbench panes name the
// harness and the conversation they restored there).
var startMarker = regexp.MustCompile(`^: (?:[A-Za-z0-9._-]+ )*[A-Za-z0-9._-]+;`)

// resuming returns the start command, as the words tmux has to run, that
// differs from this pane's own only in the conversation it resumes. Exactly
// two places may name the old id and are changed: a word of the inert
// marker at the very start of the script, and the value of the harness
// invocation's resume argument. Everything else stays byte for byte. An old
// id anywhere else (a path, another argument, a second marker) refuses: it
// is not known what that occurrence means. Both ids must be canonical
// UUIDs, the new script must still run the harness exactly once resuming
// exactly id, and it must be passable to tmux literally. With the id the
// pane already resumes it returns nil: tmux runs the start command as it is.
func (p paneRespawn) resuming(command, id string, resumeOf func([]string) (string, bool)) ([]string, bool) {
	return p.restarting(command, id, claudeStartOptions{}, resumeOf)
}

// claudeStartOptions are the model and the effort a session uses, as the
// options of the CLI: what Claude Code's own /restart adds to its command
// line, and what a start by tmux has to name to keep them. version is the
// model's version as the status row shows it ("5.5"); empty when not known.
type claudeStartOptions struct{ model, version, effort string }

// modelFor is the model a new command line names in place of current, the one
// the earlier line named ("" for none). A person follows a family by its
// alias, and so does the new line. An explicit id stays while the session
// uses exactly that model; when the session has moved to another version of
// the family, the line names that version instead.
func (o claudeStartOptions) modelFor(current string) string {
	digits, pinned := strings.CutPrefix(strings.ToLower(current), "claude-"+o.model+"-")
	if !pinned || !claudeMaintenanceModel.MatchString(current) {
		return o.model
	}
	if o.version == "" {
		return current
	}
	shown := strings.ReplaceAll(o.version, ".", "-")
	if dated, ok := strings.CutPrefix(digits, shown); ok && (dated == "" || claudeModelDate.MatchString(dated)) {
		return current
	}
	return "claude-" + o.model + "-" + shown
}

// claudeModelDate is the release date at the end of a full model id.
var claudeModelDate = regexp.MustCompile(`^-[0-9]{8}$`)

// claudeStatusRow is Claude Code's status row under the editor: the model
// family, its version, the effort, then " · " and the session's name. A
// marker for another context size, an unknown family or a missing effort
// does not match.
var claudeStatusRow = regexp.MustCompile(`^(Haiku|Sonnet|Opus|Fable) ([0-9]+(?:\.[0-9]+)*) (auto|low|medium|high|xhigh|max|ultracode) · \S`)

// claudeStatusOptions reads the model and the effort of the session from the
// status row, the row directly above the permission-mode row under the
// editor. ok is false when the screen has no such row or it reads otherwise.
func claudeStatusOptions(screen ops.Screen, composerRow int) (claudeStartOptions, bool) {
	for i := composerRow + 3; i < len(screen.Lines); i++ {
		line := strings.TrimSpace(screen.Lines[i])
		if !strings.HasPrefix(line, "⏸ manual mode on") && !strings.HasPrefix(line, "⏵⏵ auto mode on") && !strings.HasPrefix(line, "⏵⏵ accept edits on") {
			continue
		}
		m := claudeStatusRow.FindStringSubmatch(strings.TrimSpace(screen.Lines[i-1]))
		if m == nil {
			return claudeStartOptions{}, false
		}
		return claudeStartOptions{model: strings.ToLower(m[1]), version: m[2], effort: m[3]}, true
	}
	return claudeStartOptions{}, false
}

// restarting is resuming for a start that must also name the model and the
// effort of the session (options; zero leaves them as the script has them).
// When the script's invocation names exactly these values already, nothing
// is added. Otherwise the values it names are taken out (an earlier restart
// wrote them there, or a launcher's default; the person has chosen others in
// the session since, which Claude Code's own /restart would keep as well) and
// " --model <alias> --effort <level>" is inserted directly after its resume
// id. Nothing else changes: the words of the invocation are then exactly the
// earlier ones with those four after the resume argument. A model id pinned
// in the script stays while the session uses that model (modelFor).
// It returns nil when the pane's own start command already does all of it.
func (p paneRespawn) restarting(command, id string, options claudeStartOptions, resumeOf func([]string) (string, bool)) ([]string, bool) {
	if id == p.id && options == (claudeStartOptions{}) {
		return nil, true
	}
	canonical := func(s string) bool {
		entry, ok := keep.ParseClaudeSession([]byte(`{"pid":1,"procStart":"1","sessionId":"` + s + `"}`))
		return ok && entry.SessionID == s
	}
	if !canonical(id) || !canonical(p.id) || p.script == "" || p.argv0 == "" {
		return nil, false
	}
	if !startResumesOnly(p.script, command, p.id, resumeOf) {
		return nil, false
	}
	head := startMarker.FindString(p.script)
	rest := p.script[len(head):]
	if head != "" && id != p.id {
		words := strings.Fields(strings.TrimSuffix(strings.TrimPrefix(head, ": "), ";"))
		named := 0
		for i, w := range words {
			if w == p.id {
				named++
				words[i] = id
			}
		}
		// At most one whole word; never as a part of another word.
		if named > 1 || strings.Count(head, p.id) != named {
			return nil, false
		}
		head = ": " + strings.Join(words, " ") + ";"
	}
	// Past the marker the old id occurs once. The parsed invocation of the
	// changed script resumes id only if that occurrence was the value of
	// its resume argument: any other single occurrence leaves the invocation
	// on the old conversation and is refused here.
	if strings.Count(rest, p.id) != 1 {
		return nil, false
	}
	script := head + strings.Replace(rest, p.id, id, 1)
	if id != p.id && strings.Contains(script, p.id) || !startResumesOnly(script, command, id, resumeOf) {
		return nil, false
	}
	if options != (claudeStartOptions{}) {
		before, ok := startInvocation(script, command)
		launch, parsed := parseClaudeMaintenanceArgs(before)
		if !ok || !parsed || !claudeMaintenanceModel.MatchString(options.model) || !slices.Contains(claudeLaunchEfforts, options.effort) {
			return nil, false
		}
		options.model = options.modelFor(launch.model)
		if launch.model != options.model || launch.effort != options.effort {
			head, rest = script[:len(head)], script[len(head):]
			kept := before
			for _, old := range [][2]string{{"--model", launch.model}, {"--effort", launch.effort}} {
				// The person chose another model or effort since: the
				// session's own values replace the ones of the script.
				if old[1] == "" {
					continue
				}
				var dropped bool
				if rest, kept, dropped = dropStartOption(rest, kept, old[0], old[1]); !dropped {
					return nil, false
				}
			}
			at := strings.Index(rest, id) + len(id)
			script = head + rest[:at] + " --model " + options.model + " --effort " + options.effort + rest[at:]
			// The four words stand right after the resume argument of the
			// one invocation, which is otherwise word for word the same.
			after, ok := startInvocation(script, command)
			i := slices.IndexFunc(kept, func(w string) bool { return w == id || strings.HasSuffix(w, "="+id) })
			if !ok || i < 1 || !slices.Equal(after, slices.Concat(kept[:i+1], []string{"--model", options.model, "--effort", options.effort}, kept[i+1:])) ||
				!startResumesOnly(script, command, id, resumeOf) {
				return nil, false
			}
		}
		if script == p.script {
			return nil, true
		}
	}
	words := []string{script}
	if p.asWords {
		words = []string{p.argv0, "-c", script}
	}
	// tmux takes each word in single quotes: see quoteCommandArg.
	if slices.ContainsFunc(words, func(w string) bool {
		return w == "" || strings.ContainsAny(w, "'\x00\n\r") || strings.ContainsFunc(w, func(r rune) bool { return r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0 })
	}) {
		return nil, false
	}
	return words, true
}

// dropStartOption takes one option with its value out of a start script and
// out of the words of its invocation. Both forms ("--model x", "--model=x")
// must stand in the script literally, unquoted, exactly once and as whole
// words; anything else is refused. The caller compares the invocation of the
// changed script with the returned words.
func dropStartOption(script string, words []string, flag, value string) (string, []string, bool) {
	at := slices.Index(words, flag)
	drop, text := 2, " "+flag+" "+value
	if at < 0 {
		at = slices.Index(words, flag+"="+value)
		drop, text = 1, " "+flag+"="+value
	}
	if at < 0 || drop == 2 && (at+1 >= len(words) || words[at+1] != value) || strings.Count(script, text) != 1 {
		return "", nil, false
	}
	before, after, _ := strings.Cut(script, text)
	if after != "" && !strings.ContainsAny(after[:1], " \t\n;&|)'\"") {
		return "", nil, false
	}
	return before + after, slices.Concat(words[:at], words[at+drop:]), true
}

// invocationMode is the permission mode a start of these words (the one Claude
// Code invocation of a start, command first) will have, by the names of
// claudePermissionMode: their --permission-mode, or else the default mode the
// settings configure (permissions.defaultMode) in the files this maintenance
// reads and validates: the profile's settings, the project's, and the
// settings the words pass. Settings that name different defaults, a file that
// cannot be read and a mode this maintenance does not restart into (bypass,
// don't ask, plan) are unknown. No configured mode at all is "" and known.
func (m claudeMaintenanceProcess) invocationMode(words []string) (string, bool) {
	if len(words) == 0 {
		return "", false
	}
	launch, ok := parseClaudeMaintenanceArgs(append([]string{"claude"}, words[1:]...))
	if !ok {
		return "", false
	}
	return m.launchMode(launch)
}

// launchMode is invocationMode for parsed options.
func (m claudeMaintenanceProcess) launchMode(launch claudeMaintenanceArgs) (string, bool) {
	screen := map[string]string{"default": "default", "manual": "manual", "acceptEdits": "accept-edits", "auto": "auto"}
	if launch.permissionMode != "" {
		mode, ok := screen[launch.permissionMode]
		return mode, ok
	}
	var documents [][]byte
	paths := []string{filepath.Join(m.profile, "settings.json"), filepath.Join(m.profile, "settings.local.json")}
	for _, project := range claudeProjectDirs(m.cwd) {
		paths = append(paths, filepath.Join(project, ".claude", "settings.json"), filepath.Join(project, ".claude", "settings.local.json"))
	}
	for _, path := range paths {
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			continue
		}
		data, ok := readProfileFile(path)
		if !ok {
			return "", false
		}
		documents = append(documents, data)
	}
	if launch.settings != "" {
		data, ok := claudeStartupSettings(launch.settings)
		if !ok {
			return "", false
		}
		documents = append(documents, []byte(data))
	}
	configured := ""
	for _, data := range documents {
		var settings struct {
			Permissions struct {
				DefaultMode *string `json:"defaultMode"`
			} `json:"permissions"`
		}
		if json.Unmarshal(data, &settings) != nil {
			return "", false
		}
		if settings.Permissions.DefaultMode == nil {
			continue
		}
		mode, ok := screen[*settings.Permissions.DefaultMode]
		if !ok || configured != "" && !sameClaudeMode(configured, mode) {
			return "", false
		}
		configured = mode
	}
	// Nothing configured in the script or these files: the mode comes from
	// where this session got its own at its start (the launcher, managed
	// settings). That is known as "not named here": "" and true.
	return configured, true
}

// startsInMode reports whether a start of these words, the script's one Claude
// Code invocation, gives the session the mode on the screen and never a more
// permissive one.
//
// The program the words name may be a launcher that adds options of its own.
// They show only in the command line of a process it started. Claude Code's
// own /restart always writes the mode of that moment into the new command
// line, so a process whose command line names no mode was started by the
// launcher, which then adds none. When the command line names a mode that the
// words do not, either of the two may have written it, and a launcher's own
// option may be hidden behind it: only the most permissive mode this
// maintenance accepts is certain then.
func (m claudeMaintenanceProcess) startsInMode(words []string, mode string) bool {
	gives := func(started string, known bool) bool {
		if known && started == "" {
			// Neither the options nor the settings name a mode. The session
			// then starts as its launcher makes every session start; a
			// person who lowered the mode since must not get that back.
			return mode == "auto"
		}
		return known && sameClaudeMode(started, mode)
	}
	if !gives(m.invocationMode(words)) {
		return false
	}
	named, ok := parseClaudeMaintenanceArgs(append([]string{"claude"}, words[1:]...))
	switch {
	case !ok:
		return false
	case named.permissionMode != "":
		return true
	case m.launch.permissionMode != "":
		return mode == "auto"
	}
	return gives(m.launchMode(m.launch))
}
