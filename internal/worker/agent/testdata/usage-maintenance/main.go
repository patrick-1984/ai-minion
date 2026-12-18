// A disposable native harness for subscription maintenance tests. It handles
// only synthetic version, install, account-read, same-session restart and
// conversation clear requests. The fixture never contacts a network or a real profile.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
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
	cmd := exec.Command("/usr/bin/stty", "raw", "-echo")
	cmd.Stdin = os.Stdin
	if cmd.Run() != nil {
		os.Exit(6)
	}
	draft, _ := os.ReadFile(filepath.Join(home, "draft.fixture"))
	paint := func() {
		line := strings.Repeat("─", 65)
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
		if b != '\r' {
			draft = append(draft, b)
			paint()
			continue
		}
		if string(draft) == "/clear" {
			// The native command starts a new conversation in the same
			// process and leaves an empty editor.
			record(home, "clear", string(draft))
			draft = nil
			paint()
			continue
		}
		record(home, "restart", string(draft))
		if string(draft) != "/restart" {
			return
		}
		launcher := filepath.Join(home, ".local", "bin", "claude")
		id := conversation
		if _, err := os.Stat(filepath.Join(home, "wrong-resume.fixture")); err == nil {
			id = "ebcf1a65-b9f8-4656-8ca0-646e581ff55b"
		}
		args := []string{launcher, "--resume", id}
		if _, err := os.Stat(filepath.Join(home, "lost-model.fixture")); os.IsNotExist(err) {
			for _, arg := range os.Args[1:] {
				if arg != "--continue" && arg != "-c" {
					args = append(args, arg)
				}
			}
		}
		if syscall.Exec(launcher, args, os.Environ()) != nil {
			os.Exit(6)
		}
	}
}
