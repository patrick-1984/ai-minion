// A disposable native harness for subscription maintenance tests. It handles
// only synthetic version, install, account-read, same-session restart and
// conversation clear requests. The fixture never contacts a network or a real profile.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const conversation = "f1643221-937d-4479-a6c5-ec9f3a5cc00b"

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		os.Exit(1)
	}
	profile := os.Getenv("CODEX_HOME")
	scratch := filepath.Base(home) == "home" && strings.HasPrefix(filepath.Base(filepath.Dir(home)), ".minion-codex-probe-") &&
		profile == filepath.Join(filepath.Dir(home), "profile")
	if _, err := os.Stat(filepath.Join(home, ".usage-maintenance-fixture")); err != nil && !scratch {
		os.Exit(1)
	}
	if expected, err := os.ReadFile(filepath.Join(home, "claude-profile.fixture")); err == nil &&
		os.Getenv("CLAUDE_CONFIG_DIR") != string(expected) {
		os.Exit(1)
	}
	v := executableVersion()
	args := os.Args[1:]
	configuredProbe := len(args) >= 10 && args[0] == "--disable" && args[1] == "hooks" &&
		args[2] == "--disable" && args[3] == "plugins" && args[4] == "--disable" && args[5] == "apps" && args[len(args)-1] == "--strict-config"
	fixtureMCPDisabled := false
	if configuredProbe {
		for i := 6; i+1 < len(args)-4; i += 2 {
			if args[i] != "-c" || !strings.HasPrefix(args[i+1], "mcp_servers.") || !strings.HasSuffix(args[i+1], ".enabled=false") {
				os.Exit(5)
			}
			fixtureMCPDisabled = fixtureMCPDisabled || args[i+1] == "mcp_servers.fixture.enabled=false"
		}
		args = args[len(args)-4 : len(args)-1]
		record(home, "configured-probe", v)
	}
	switch {
	case len(args) == 1 && args[0] == "--version":
		fmt.Println("codex-cli", v)
	case len(args) == 2 && args[0] == "auth" && args[1] == "status":
		if _, err := os.Stat(filepath.Join(home, "signed-out.fixture")); err == nil {
			fmt.Println(`{"loggedIn":false,"authMethod":"none"}`)
			os.Exit(1)
		}
		id := "fixture-claude"
		if account, err := os.ReadFile(filepath.Join(home, "claude-account.fixture")); err == nil {
			id = strings.TrimSpace(string(account))
		}
		fmt.Printf(`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","accountId":%q,"email":%q,"subscriptionType":"max"}`+"\n", id, id+"@example.invalid")
	case len(args) == 2 && args[0] == "install":
		installClaude(home, args[1])
	case len(args) == 1 && args[0] == "app-server":
		accountServer(home, v, false, false, false)
	case len(args) == 3 && args[0] == "app-server" && args[1] == "--listen" && args[2] == "stdio://":
		if config, err := os.ReadFile(filepath.Join(profile, "config.toml")); err == nil &&
			strings.Contains(string(config), "[mcp_servers.fixture]") && !fixtureMCPDisabled {
			record(home, "unexpected-extension", v)
			os.Exit(5)
		}
		if _, err := os.Stat(filepath.Join(profile, "hooks.json")); err == nil && !configuredProbe {
			record(home, "unexpected-hook", v)
			os.Exit(5)
		}
		dedicated := profile == filepath.Join(home, "isolated-codex")
		if os.Getenv("CODEX_INTERNAL_APP_SERVER_REMOTE_CONTROL_DISABLED") != "1" || os.Getenv("OPENAI_API_KEY") != "" ||
			!scratch && !dedicated && profile != filepath.Join(home, ".codex") {
			os.Exit(5)
		}
		if dedicated {
			record(home, "app-start", v)
		}
		accountServer(home, v, dedicated, scratch, true)
	case len(args) == 1 && args[0] == "update":
		vendorUpdate(home)
	case filepath.Base(os.Args[0]) == "codex" && fileExists(filepath.Join(home, "codex-tui.fixture")):
		codexConsole(home, profile, v)
	case filepath.Base(os.Args[0]) == "codex":
		fmt.Println("Codex fixture", v)
		_, _ = io.Copy(io.Discard, os.Stdin)
	default:
		claudeConsole(home, v)
	}
}

func executableVersion() string {
	f, err := os.Open("/proc/self/exe")
	if err != nil {
		os.Exit(2)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Seek(-40, io.SeekEnd); err != nil {
		os.Exit(2)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		os.Exit(2)
	}
	_, version, ok := strings.Cut(string(data), "fixture-release=")
	if !ok {
		os.Exit(2)
	}
	return strings.TrimSpace(version)
}

func installClaude(home, version string) {
	data, err := os.ReadFile(filepath.Join(home, "fixture-artifacts", version))
	if err != nil {
		os.Exit(3)
	}
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	path := filepath.Join(dataHome, "claude", "versions", version)
	if err := os.WriteFile(path, data, 0o700); err != nil {
		os.Exit(3)
	}
	launcher := filepath.Join(home, ".local", "bin", "claude")
	if err := os.Symlink(path, launcher+".pending"); err != nil {
		os.Exit(3)
	}
	if err := os.Rename(launcher+".pending", launcher); err != nil {
		os.Exit(3)
	}
	record(home, "install", version)
}

func record(home, event, value string) {
	f, err := os.OpenFile(filepath.Join(home, event+".fixture"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(4)
	}
	_, err = fmt.Fprintln(f, value)
	if f.Close() != nil || err != nil {
		os.Exit(4)
	}
}

func accountServer(home, version string, dedicated, signedOut, stdio bool) {
	scan := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	for scan.Scan() {
		var req struct {
			ID     *int
			Method string
			Params map[string]any
		}
		if json.Unmarshal(scan.Bytes(), &req) != nil {
			os.Exit(5)
		}
		if dedicated {
			record(home, "app-rpc", req.Method)
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{}
		case "initialized":
			continue
		case "account/read":
			if refresh, ok := req.Params["refreshToken"].(bool); !ok || refresh {
				os.Exit(5)
			}
			if dedicated && fileExists(filepath.Join(home, "app-silent.fixture")) {
				// No answer; the process still leaves when its input ends.
				continue
			}
			if dedicated && fileExists(filepath.Join(home, "app-stuck.fixture")) {
				time.Sleep(time.Hour)
			}
			if signedOut {
				result = map[string]any{"requiresOpenaiAuth": true, "account": nil}
				break
			}
			account := "fixture-codex"
			if version == "0.179.1" {
				if _, err := os.Stat(filepath.Join(home, "wrong-account.fixture")); err == nil {
					account = "different-fixture-codex"
				}
			}
			result = map[string]any{"requiresOpenaiAuth": true, "account": map[string]any{
				"accountId": account, "type": "chatgpt", "email": "fixture-codex@example.invalid"}}
		case "account/rateLimits/read":
			result = map[string]any{"rateLimits": map[string]any{"limitId": "codex", "primary": map[string]any{"usedPercent": 21, "windowDurationMins": 300}}}
		default:
			os.Exit(5)
		}
		if req.ID == nil || enc.Encode(map[string]any{"id": *req.ID, "result": result}) != nil {
			os.Exit(5)
		}
		if req.Method == "initialize" && stdio {
			status := "disabled"
			if version == "0.180.0" {
				status = "connecting"
			}
			if enc.Encode(map[string]any{"method": "remoteControl/status/changed", "params": map[string]any{"status": status}}) != nil {
				os.Exit(5)
			}
		}
	}
}

func claudeConsole(home, version string) {
	// A process whose arguments differ from its pane's start command: it
	// replaces itself with a resume of another conversation.
	if other, err := os.ReadFile(filepath.Join(home, "claude-swap.fixture")); err == nil && os.Getenv("FIXTURE_SWAPPED") == "" {
		self, _ := os.Readlink("/proc/self/exe")
		args := []string{os.Args[0]}
		for i := 1; i < len(os.Args); i++ {
			if os.Args[i] == "--resume" || os.Args[i] == "-r" {
				i++
				continue
			}
			args = append(args, os.Args[i])
		}
		_ = syscall.Exec(self, append(args, "--resume", strings.TrimSpace(string(other))), append(os.Environ(), "FIXTURE_SWAPPED=1"))
		os.Exit(6)
	}
	// Like Claude Code, a resume of a conversation that has no transcript
	// under the profile's projects directory for this working directory
	// ends at once (only where a test asks for that check).
	if at := slices.Index(os.Args, "--resume"); at > 0 && at+1 < len(os.Args) && fileExists(filepath.Join(home, "claude-transcripts.fixture")) {
		cwd, _ := os.Getwd()
		name := strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
				return r
			}
			return '-'
		}, cwd)
		profile := os.Getenv("CLAUDE_CONFIG_DIR")
		if profile == "" {
			profile = filepath.Join(home, ".claude")
		}
		if info, err := os.Stat(filepath.Join(profile, "projects", name, os.Args[at+1]+".jsonl")); err != nil || info.Size() == 0 {
			record(home, "claude-not-found", os.Args[at+1])
			fmt.Printf("No conversation found with session ID: %s\r\n", os.Args[at+1])
			os.Exit(1)
		}
	}
	record(home, "claude-start", strings.Join(os.Args[1:], " ")+" @"+version)
	cmd := exec.Command("/usr/bin/stty", "raw", "-echo")
	cmd.Stdin = os.Stdin
	if cmd.Run() != nil {
		os.Exit(6)
	}
	draft, _ := os.ReadFile(filepath.Join(home, "draft.fixture"))
	// The suggestion for the next prompt is dimmed behind the caret and gives
	// way to the first typed character. Tab makes it a draft: the same text,
	// not dimmed, with the caret still before it.
	suggestion, _ := os.ReadFile(filepath.Join(home, "suggestion.fixture"))
	behind := ""
	mode := "⏵⏵ auto mode on"
	if row, err := os.ReadFile(filepath.Join(home, "mode-row.fixture")); err == nil {
		// The person chose this mode in the session; a newer start has the
		// mode of its command line or of the settings.
		mode = string(row)
		if version != "2.1.321" {
			settings, _ := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
			at := slices.Index(os.Args, "--permission-mode")
			auto := at > 0 && at+1 < len(os.Args) && os.Args[at+1] == "auto"
			if auto || at < 0 && strings.Contains(string(settings), `"defaultMode":"auto"`) {
				mode = "⏵⏵ auto mode on"
			}
			record(home, "new-mode", mode)
		}
	}
	paint := func() {
		line := strings.Repeat("─", 65)
		if _, err := os.Stat(filepath.Join(home, "layout-2135.fixture")); err == nil {
			// The 2.1.35x layout: offer above a labelled upper rule, a
			// no-break-space prompt with a visible caret, status and mode rows.
			offer := ""
			if _, err := os.Stat(filepath.Join(home, "offer.fixture")); err == nil && version == "2.1.321" {
				offer = "          ✔ Update installed · /restart to apply"
			}
			// The status row names the model and effort of the session.
			status := "  Opus 5.5 medium · project"
			if row, err := os.ReadFile(filepath.Join(home, "status-row.fixture")); err == nil {
				status = string(row)
			}
			editor := string(draft) + behind
			if editor == "" && len(suggestion) > 0 {
				editor = "\x1b[2m" + string(suggestion) + "\x1b[0m"
			}
			fmt.Printf("\x1b[2J\x1b[HClaude fixture %s\r\n%s\r\n%s fixture ─\r\n❯\u00a0%s\r\n%s\r\n%s\r\n  %s (shift+tab to cycle)",
				version, offer, strings.Repeat("─", 55), editor, line, status, mode)
			fmt.Printf("\x1b[4;%dH", 3+len(draft))
			return
		}
		fmt.Printf("\x1b[2J\x1b[HClaude fixture %s\r\n%s\r\n❯ %s\r\n%s\r\n  ? for shortcuts", version, line, draft, line)
		if _, err := os.Stat(filepath.Join(home, "offer.fixture")); err == nil && version == "2.1.321" {
			fmt.Print("\r\n  Update ready · Run /restart to apply the update")
		}
		fmt.Printf("\x1b[3;%dH", 3+len(draft))
	}
	paint()
	reader := bufio.NewReader(os.Stdin)
	for {
		b, err := reader.ReadByte()
		if err != nil {
			return
		}
		switch b {
		case '\r':
		case '\t':
			if len(draft) == 0 && len(suggestion) > 0 {
				behind, suggestion = string(suggestion), nil
			}
			paint()
			continue
		case 0x7f:
			if len(draft) > 0 {
				draft = draft[:len(draft)-1]
			}
			paint()
			continue
		default:
			draft = append(draft, b)
			paint()
			continue
		}
		draft = append(draft, behind...)
		if string(draft) == "/clear" {
			// The native command starts a new conversation in the same
			// process and leaves an empty editor.
			record(home, "clear", string(draft))
			draft = nil
			paint()
			continue
		}
		record(home, "restart", string(draft))
		if string(draft) == "/exit" && fileExists(filepath.Join(home, "exit-ignored.fixture")) {
			// The exit command does nothing.
			draft = nil
			paint()
			continue
		}
		if string(draft) != "/restart" {
			// Any other command line ends the fixture, as /exit ends
			// Claude Code: the terminal goes back to whatever started it.
			restore := exec.Command("/usr/bin/stty", "sane")
			restore.Stdin = os.Stdin
			_ = restore.Run()
			return
		}
		if _, err := os.Stat(filepath.Join(home, "restart-ignored.fixture")); err == nil {
			// The restart neither happens in place nor leaves.
			draft = nil
			paint()
			continue
		}
		if _, err := os.Stat(filepath.Join(home, "restart-exits.fixture")); err == nil {
			// The restart leaves Claude; its launcher would start it again.
			restore := exec.Command("/usr/bin/stty", "sane")
			restore.Stdin = os.Stdin
			_ = restore.Run()
			return
		}
		launcher := filepath.Join(home, ".local", "bin", "claude")
		id := conversation
		if _, err := os.Stat(filepath.Join(home, "wrong-resume.fixture")); err == nil {
			id = "ebcf1a65-b9f8-4656-8ca0-646e581ff55b"
		}
		args := []string{launcher, "--resume", id}
		if _, err := os.Stat(filepath.Join(home, "lost-model.fixture")); os.IsNotExist(err) {
			for i := 1; i < len(os.Args); i++ {
				switch os.Args[i] {
				case "--continue", "-c":
				case "--resume", "-r", "--permission-mode":
					i++
				default:
					args = append(args, os.Args[i])
				}
			}
		}
		// The restarted process names the permission mode of the session and
		// has variables of Claude Code's own (measured with 2.1.358).
		started := "auto"
		if !fileExists(filepath.Join(home, "layout-2135.fixture")) {
			started = "default"
		} else if strings.Contains(mode, "manual") {
			started = "manual"
		}
		args = append(args, "--permission-mode", started)
		env := append(os.Environ(), "CLAUDE_CODE_ENTRYPOINT=cli", fmt.Sprintf("CLAUDE_CODE_OWN_RESTART=%d", os.Getpid()),
			"CLAUDE_CODE_RELAUNCH_TERMINAL_SIZE=200x50", "CLAUDE_CODE_RELAUNCH_RESUME_HINT_FLAGS=--model opus")
		if syscall.Exec(launcher, args, env) != nil {
			os.Exit(6)
		}
	}
}

// vendorUpdate stands in for "codex update" and "claude update": it installs
// the version named in <launcher>-update.fixture beside the running release
// (a new standalone release with its selector switched, a replaced npm
// package or a new native Claude version) the way the vendors' updaters do.
// It records its environment keys and refuses an open input.
func vendorUpdate(home string) {
	var keys []string
	for _, e := range os.Environ() {
		k, _, _ := strings.Cut(e, "=")
		keys = append(keys, k)
	}
	slices.Sort(keys)
	record(home, "update-env", strings.Join(keys, ","))
	if in, _ := io.ReadAll(os.Stdin); len(in) != 0 {
		os.Exit(9)
	}
	exists := func(name string) bool { _, err := os.Stat(filepath.Join(home, name)); return err == nil }
	if exists("update-hang.fixture") {
		time.Sleep(time.Hour)
	}
	if exists("update-fail.fixture") {
		record(home, "update", "failed")
		os.Exit(7)
	}
	name := filepath.Base(os.Args[0])
	if name == "codex.js" {
		name = "codex"
	}
	target, err := os.ReadFile(filepath.Join(home, name+"-update.fixture"))
	if err != nil {
		record(home, "update", "current")
		return
	}
	version := strings.TrimSpace(string(target))
	self, err := os.ReadFile("/proc/self/exe")
	exe, linkErr := os.Readlink("/proc/self/exe")
	if err != nil || linkErr != nil {
		os.Exit(3)
	}
	marker := "\nfixture-" + "release="
	cut := strings.LastIndex(string(self), marker)
	if cut < 0 {
		os.Exit(3)
	}
	data := []byte(string(self[:cut]) + marker + version + "\n")
	replace := func(path string, content []byte, perm os.FileMode) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			os.Exit(3)
		}
		temp := path + ".update"
		if os.WriteFile(temp, content, perm) != nil || os.Rename(temp, path) != nil {
			os.Exit(3)
		}
	}
	switch {
	case name == "claude":
		dataHome := os.Getenv("XDG_DATA_HOME")
		if dataHome == "" {
			dataHome = filepath.Join(home, ".local", "share")
		}
		path := filepath.Join(dataHome, "claude", "versions", version)
		replace(path, data, 0o700)
		launcher := filepath.Join(home, ".local", "bin", "claude")
		_ = os.Remove(launcher + ".pending")
		if os.Symlink(path, launcher+".pending") != nil || os.Rename(launcher+".pending", launcher) != nil {
			os.Exit(3)
		}
	case strings.Contains(exe, "/node_modules/@openai/codex/"):
		pkg, _, _ := strings.Cut(exe, "/node_modules/@openai/codex/")
		pkg += "/node_modules/@openai/codex"
		_ = filepath.WalkDir(pkg, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() && (d.Name() == "codex" || d.Name() == "codex.js") {
				replace(path, data, 0o700)
			}
			return nil
		})
		replace(filepath.Join(pkg, "package.json"), []byte(fmt.Sprintf(`{"name":"@openai/codex","version":%q,"bin":{"codex":"bin/codex.js"}}`, version)), 0o600)
	default:
		release := filepath.Dir(filepath.Dir(exe))
		root := filepath.Dir(filepath.Dir(release))
		_, triple, _ := strings.Cut(filepath.Base(release), "-")
		dir := filepath.Join(root, "releases", version+"-"+triple)
		replace(filepath.Join(dir, "bin", "codex"), data, 0o700)
		replace(filepath.Join(dir, "bin", "codex-code-mode-host"), []byte("helper"), 0o700)
		replace(filepath.Join(dir, "codex-path", "rg"), []byte("search"), 0o700)
		replace(filepath.Join(dir, "codex-resources", "bwrap"), []byte("sandbox helper"), 0o700)
		replace(filepath.Join(dir, "codex-package.json"), []byte(fmt.Sprintf(`{"layoutVersion":1,"version":%q,"target":%q,"variant":"codex","entrypoint":"bin/codex","resourcesDir":"codex-resources","pathDir":"codex-path"}`, version, triple)), 0o600)
		_ = os.Remove(filepath.Join(root, ".current.update"))
		if os.Symlink(dir, filepath.Join(root, ".current.update")) != nil || os.Rename(filepath.Join(root, ".current.update"), filepath.Join(root, "current")) != nil {
			os.Exit(3)
		}
		replace(filepath.Join(root, "auto-update-version"), []byte(filepath.Base(dir)+"\n"), 0o600)
	}
	record(home, "update", version)
}

func fileExists(path string) bool { _, err := os.Stat(path); return err == nil }

// codexConsole stands in for the interactive Codex editor: an empty prompt
// row with a dimmed placeholder and the cursor right after the prompt. It
// records its start, keeps the conversation's rollout file open and leaves
// on /quit.
//
// Like Codex 0.178 and 0.179 it reads keys that arrive in one burst as
// pasted text: an Enter within codexPasteBurst of the key before it is a
// line break in the editor and submits nothing. Only an Enter that arrives
// by itself submits.
func codexConsole(home, profile, version string) {
	cmd := exec.Command("/usr/bin/stty", "raw", "-echo")
	cmd.Stdin = os.Stdin
	if cmd.Run() != nil {
		os.Exit(6)
	}
	restore := func() {
		cmd := exec.Command("/usr/bin/stty", "sane")
		cmd.Stdin = os.Stdin
		_ = cmd.Run()
	}
	record(home, "codex-start", strings.Join(os.Args[1:], " ")+" @"+version)
	id := conversation
	if at := slices.Index(os.Args, "resume"); at > 0 {
		for _, arg := range os.Args[at+1:] {
			if len(arg) == 36 && strings.Count(arg, "-") == 4 {
				id = arg
			}
		}
	}
	// After /new, /clear or /resume the process holds another conversation
	// than its arguments name.
	if held, err := os.ReadFile(filepath.Join(home, "codex-held.fixture")); err == nil {
		id = strings.TrimSpace(string(held))
	}
	// A process whose arguments differ from what its pane's start command
	// says: it replaces itself with a resume of another conversation.
	if other, err := os.ReadFile(filepath.Join(home, "codex-swap.fixture")); err == nil && os.Getenv("FIXTURE_SWAPPED") == "" {
		self, _ := os.Readlink("/proc/self/exe")
		_ = syscall.Exec(self, []string{os.Args[0], "resume", strings.TrimSpace(string(other))}, append(os.Environ(), "FIXTURE_SWAPPED=1"))
		os.Exit(6)
	}
	if profile == "" {
		profile = filepath.Join(home, ".codex")
	}
	if fileExists(filepath.Join(home, "codex-no-rollout.fixture")) {
		// A conversation that is not recorded yet: no rollout file.
		profile = filepath.Join(home, "unrecorded")
	}
	rollout := filepath.Join(profile, "sessions", "2026", "12", "18", "rollout-2026-12-18T00-00-00-"+id+".jsonl")
	if os.MkdirAll(filepath.Dir(rollout), 0o700) != nil {
		os.Exit(6)
	}
	keep, err := os.OpenFile(rollout, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(6)
	}
	defer func() { _ = keep.Close() }()
	const codexPasteBurst = 100 * time.Millisecond
	var screen sync.Mutex
	var draft []byte
	var unsettled time.Time
	paint := func() {
		screen.Lock()
		defer screen.Unlock()
		text := "Ask Codex to do anything"
		if raw, err := os.ReadFile(filepath.Join(home, "codex-placeholder.fixture")); err == nil {
			text = string(raw)
		}
		text = "\x1b[2m" + text + "\x1b[0m"
		lines := strings.Split(string(draft), "\n")
		if len(draft) > 0 {
			text = strings.Join(lines, "\r\n  ")
		}
		if time.Now().Before(unsettled) {
			// The row is still being redrawn: not the typed text yet.
			text += "▌"
		}
		// With exactly the exit command in the editor, Codex shows its own
		// command row for it right above the editor.
		popup := ""
		if string(draft) == "/quit" {
			popup = "› /quit  exit Codex"
		}
		if fileExists(filepath.Join(home, "codex-no-rule.fixture")) {
			// The layout without rules: the editor, an empty row, the status
			// row and, while the editor is empty, the hint.
			hint := ""
			if len(draft) == 0 {
				hint = "  ? for shortcuts"
			}
			fmt.Printf("\x1b[2J\x1b[HCodex fixture %s\r\n%s\r\n› %s\r\n\r\n  GPT-6.3 fixture medium · ~\r\n%s", version, popup, text, hint)
			fmt.Printf("\x1b[%d;%dH", 2+len(lines), 3+len(lines[len(lines)-1]))
			return
		}
		// The layout with rules: the command row, a rule, the editor, a rule.
		rule := strings.Repeat("─", 65)
		fmt.Printf("\x1b[2J\x1b[HCodex fixture %s\r\n%s\r\n%s\r\n› %s\r\n%s\r\n  ⏎ send   ⌃J newline   ⌃C quit", version, popup, rule, text, rule)
		fmt.Printf("\x1b[%d;%dH", 3+len(lines), 3+len(lines[len(lines)-1]))
	}
	paint()
	reader := bufio.NewReader(os.Stdin)
	var last time.Time
	for {
		b, err := reader.ReadByte()
		if err != nil {
			restore()
			return
		}
		burst := time.Since(last) < codexPasteBurst
		last = time.Now()
		if b == '\r' && burst {
			// Part of a paste: a line break, nothing is submitted.
			screen.Lock()
			draft = append(draft, '\n')
			screen.Unlock()
			paint()
			continue
		}
		if b != '\r' && b != 0x7f && string(draft)+string(b) == "/quit" && fileExists(filepath.Join(home, "codex-quit-unsettled.fixture")) {
			// The editor row takes a moment to show exactly the command.
			screen.Lock()
			unsettled = time.Now().Add(900 * time.Millisecond)
			screen.Unlock()
			time.AfterFunc(950*time.Millisecond, paint)
		}
		if b == 0x7f {
			if len(draft) > 0 {
				draft = draft[:len(draft)-1]
			}
			paint()
			continue
		}
		if b != '\r' {
			draft = append(draft, b)
			paint()
			continue
		}
		if string(draft) == "/quit" && fileExists(filepath.Join(home, "codex-paste-quit.fixture")) {
			// The Enter arrives as part of a paste: a line break in the
			// draft, as after the one burst of Worker v0.35.35.
			screen.Lock()
			draft = append(draft, '\n')
			screen.Unlock()
			paint()
			continue
		}
		if string(draft) == "/quit" && fileExists(filepath.Join(home, "codex-swallow-quit.fixture")) {
			// The Enter is lost: the command alone stays a draft.
			continue
		}
		if string(draft) == "/quit" && fileExists(filepath.Join(home, "codex-ignore-quit.fixture")) {
			record(home, "quit", version)
			draft = nil
			paint()
			continue
		}
		if string(draft) == "/quit" {
			record(home, "quit", version)
			fmt.Print("\x1b[2J\x1b[H")
			restore()
			return
		}
		record(home, "prompt", string(draft))
		draft = nil
		paint()
	}
}
