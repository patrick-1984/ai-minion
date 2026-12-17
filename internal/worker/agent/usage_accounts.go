package agent

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

type nativeAuthStatus struct{ mode, status, provider string }

func (n nativeAuthStatus) Error() string { return n.status }

type nativeFailure struct {
	status     string
	retryAfter int64
}

func (e nativeFailure) Error() string { return e.status }

type nativeAccount struct {
	LoggedIn         *bool  `json:"loggedIn"` // Claude Code
	Plan             string `json:"planType"`
	SubscriptionType string `json:"subscriptionType"`
	PlanTier         string `json:"planTier"` // Claude Code, local evidence only
	APIKeySource     string `json:"apiKeySource"`
	APIProvider      string `json:"apiProvider"`
	Endpoint         string `json:"baseUrl"`
	AuthMethod       string `json:"authMethod"` // Claude Code
	Type             string `json:"type"`       // Codex
	AccountID        string `json:"accountId"`
	Email            string `json:"email"`
	OrgID            string `json:"orgId"`
}

type nativeWindow struct {
	Percent *float64 `json:"usedPercent"`
	Minutes *int64   `json:"windowDurationMins"`
	Reset   *int64   `json:"resetsAt"`
}
type nativeLimits struct {
	ID        string        `json:"limitId"`
	Primary   *nativeWindow `json:"primary"`
	Secondary *nativeWindow `json:"secondary"`
}
type codexLimits struct {
	Legacy *nativeLimits           `json:"rateLimits"`
	ByID   map[string]nativeLimits `json:"rateLimitsByLimitId"`
}

// A native login label identifies a provider account independently from its
// local profile and any user-supplied alias.
func nativeEmail(email string) string {
	email = strings.TrimSpace(email)
	user, domain, ok := strings.Cut(email, "@")
	if !ok || user == "" || len(user) > 64 || len(email) > maxUsageLabel || len(domain) > 253 || len(domain) < 3 || !strings.Contains(domain, ".") {
		return ""
	}
	for _, r := range domain {
		if r > 127 || !apiKeyChar(byte(r)) && r != '.' || r == '_' {
			return ""
		}
	}
	for _, r := range user {
		if r <= ' ' || r == '@' || r == '/' || r == 127 {
			return ""
		}
	}
	return user + "@" + strings.ToLower(domain)
}

func nativeLoginLabel(provider, email, digest string) string {
	label := nativeEmail(email)
	if label == "" {
		return provider + " profile " + digest[:10]
	}
	// The digest suffix tells two workspaces of a login apart.
	if suffix := " / " + digest[:6]; len(label)+len(suffix) <= maxUsageLabel {
		label += suffix
	}
	return label
}

func subscriptionAccount(provider string, n nativeAccount, at int64) (ops.UsageAccount, bool) {
	provider = ops.UsageProvider(provider)
	id := n.AccountID
	if id == "" && n.Email != "" {
		id = strings.ToLower(strings.TrimSpace(n.Email))
	}
	if id == "" {
		return ops.UsageAccount{}, false
	}
	digest := ops.UsageID("subscription", provider, id, n.OrgID)
	plan := n.Plan
	if plan == "" {
		plan = n.SubscriptionType
	}
	if provider == "Anthropic" && n.claudeQuotaPlan(plan) == "ultra" {
		plan = "ultra"
	}
	return ops.UsageAccount{Plan: plan, TimeSource: "worker_measured", ID: digest, Provider: provider, Label: nativeLoginLabel(provider, n.Email, digest), NativeLabel: nativeEmail(n.Email), AuthMode: "subscription", Source: "native-account", ObservedAt: at}, true
}

// APIUsageAccount fingerprints a credential explicitly identified by the local
// producer as the credential used for the given endpoint. Neither the URL path
// nor an entire key is returned. The prefix is a display hint only.
func APIUsageAccount(provider, endpoint, key string, domainSecret []byte, at int64) (ops.UsageAccount, error) {
	provider = ops.UsageProvider(provider)
	u, err := url.Parse(endpoint)
	if len(domainSecret) < 32 || err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || key == "" || len(key) > 4096 || len(provider) > 64 || provider == "" || strings.IndexFunc(key, unicode.IsControl) >= 0 {
		return ops.UsageAccount{}, errors.New("invalid API credential metadata")
	}
	host := strings.ToLower(u.Hostname())
	if addr, err := netip.ParseAddr(u.Hostname()); err == nil {
		host = addr.String()
	}
	port := u.Port()
	if u.Scheme == "https" && port == "443" || u.Scheme == "http" && port == "80" {
		port = ""
	}
	switch {
	case port != "":
		u.Host = net.JoinHostPort(host, port)
	case strings.Contains(host, ":"):
		u.Host = "[" + host + "]"
	default:
		u.Host = host
	}
	target := strings.TrimRight(u.String(), "/")
	h := hmac.New(sha256.New, domainSecret)
	h.Write([]byte(ops.UsageID("api-key", provider, target, key)))
	digest := hex.EncodeToString(h.Sum(nil))
	label := "Credential / " + digest[:10]
	// Keep at least 24 characters of a long, printable ASCII credential
	// hidden; suppress the complete prefix for short or non-ASCII keys.
	if len(key) >= 34 && strings.IndexFunc(key, func(c rune) bool { return c <= 32 || c > 126 }) < 0 {
		label = key[:10] + "... / " + digest[:10]
	}
	return ops.UsageAccount{KeyHint: label, ID: digest, Provider: provider, Label: label, AuthMode: "api", Source: "native-api-identity", ObservedAt: at}, nil
}

// NativeAPIUsageAccount uses only keys that fit a known, high-entropy
// provider format. A public Hub-specific salt prevents cross-Hub correlation.
// Weak or unknown formats require the optional privately shared domain seed.
func NativeAPIUsageAccount(provider, endpoint, key, hubPublic string, at int64) (ops.UsageAccount, error) {
	provider = ops.UsageProvider(provider)
	if len(hubPublic) < 32 {
		return ops.UsageAccount{}, errors.New("missing Hub scope")
	}
	validFormat := false
	switch provider {
	case "Anthropic":
		validFormat = strings.HasPrefix(key, "sk-ant-api03-") && len(key) >= 80
	case "OpenAI":
		validFormat = strings.HasPrefix(key, "sk-proj-") && len(key) >= 80
	case "OpenRouter":
		validFormat = strings.HasPrefix(key, "sk-or-v1-") && len(key) == 73
	case "DeepSeek":
		validFormat = strings.HasPrefix(key, "sk-") && len(key) == 35
	}
	seen := map[byte]bool{}
	for i := 3; i < len(key); i++ {
		b := key[i]
		if !apiKeyChar(b) {
			validFormat = false
		}
		seen[b] = true
	}
	if !validFormat || len(seen) < 12 {
		return ops.UsageAccount{}, errors.New("credential needs a private fingerprint seed")
	}
	scope := sha256.Sum256([]byte("minion-public-usage-domain-v1:" + hubPublic))
	return APIUsageAccount(provider, endpoint, key, scope[:], at)
}

func parseCodexWindows(l codexLimits) []ops.UsageWindow {
	limits := l.ByID
	if len(limits) == 0 && l.Legacy != nil {
		key := l.Legacy.ID
		if key == "" {
			key = "codex"
		}
		limits = map[string]nativeLimits{key: *l.Legacy}
	}
	keys := make([]string, 0, len(limits))
	for k := range limits {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []ops.UsageWindow
	for _, k := range keys {
		row := limits[k]
		for i, w := range []*nativeWindow{row.Primary, row.Secondary} {
			if w == nil {
				continue
			}
			scope := k + "." + []string{"primary", "secondary"}[i]
			normalized := ops.UsageWindow{Scope: scope, Period: "rolling", UsedPercent: w.Percent}
			if w.Minutes != nil && *w.Minutes > 0 && *w.Minutes <= 5259600 {
				v := *w.Minutes * 60000
				normalized.DurationMS = &v
			}
			if w.Reset != nil && *w.Reset > 0 && *w.Reset < 253402300800 {
				v := *w.Reset * 1000
				normalized.ResetsAt = &v
			}
			out = append(out, normalized)
		}
	}
	return out
}

type codexStatusPipe struct {
	scanner       *bufio.Scanner
	input         *json.Encoder
	remoteControl func(string)
}

func (p codexStatusPipe) request(id int, method string, params any, result any) error {
	request := map[string]any{"method": method, "id": id}
	if params != nil {
		request["params"] = params
	}
	if err := p.input.Encode(request); err != nil {
		return err
	}
	for range 64 {
		if !p.scanner.Scan() {
			return errors.New("native status unavailable")
		}
		var msg struct {
			ID     *int            `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(p.scanner.Bytes(), &msg); err != nil {
			return errors.New("invalid native status")
		}
		if msg.ID == nil || *msg.ID != id {
			if msg.ID == nil && msg.Method == "remoteControl/status/changed" && p.remoteControl != nil {
				var state struct{ Status string }
				if json.Unmarshal(msg.Params, &state) == nil {
					p.remoteControl(state.Status)
				}
			}
			continue
		}
		if len(msg.Error) > 0 || len(msg.Result) == 0 {
			var failure struct {
				Code int `json:"code"`
				Data struct {
					RetryAfterSeconds int64 `json:"retryAfterSeconds"`
					Status            int   `json:"status"`
				} `json:"data"`
			}
			_ = json.Unmarshal(msg.Error, &failure)
			if failure.Code == 429 || failure.Data.Status == 429 || failure.Data.RetryAfterSeconds > 0 {
				return nativeFailure{"rate_limited", max(0, min(31536000, failure.Data.RetryAfterSeconds))}
			}
			return nativeFailure{"unavailable", 0}
		}
		if result != nil {
			return json.Unmarshal(msg.Result, result)
		}
		return nil
	}
	return errors.New("native response limit reached")
}

func nativeCommand(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
	path, err := exec.LookPath(name)
	if err != nil || !filepath.IsAbs(path) {
		return nil, errors.New("harness unavailable")
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = filepath.Dir(path)
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 250 * time.Millisecond
	return cmd, nil
}

// codexAccount uses an independent native stdio connection. It never opens,
// lists or resumes a thread and does not send the harness a prompt.
func codexAccount(ctx context.Context, profile, home, expected string) (ops.UsageAccount, error) {
	return codexAccountWith(ctx, profile, home, func(p codexStatusPipe) (ops.UsageAccount, error) {
		return readCodexAccount(p, expected, time.Now())
	})
}

func codexAccountWith(ctx context.Context, profile, home string, read func(codexStatusPipe) (ops.UsageAccount, error)) (ops.UsageAccount, error) {
	cmd, err := nativeCommand(ctx, "codex", "app-server")
	if err != nil {
		return ops.UsageAccount{}, err
	}
	if profile != "" {
		if sessionUsageProfile("codex", []string{"CODEX_HOME=" + profile}) != profile {
			return ops.UsageAccount{}, errors.New("the Codex profile is unavailable")
		}
		if !filepath.IsAbs(home) {
			return ops.UsageAccount{}, errors.New("the Codex process home is unavailable")
		}
		cmd.Env = withoutUsageEnv("CODEX_HOME", "HOME", "OPENAI_API_KEY", "OPENAI_BASE_URL", "CODEX_API_KEY")
		cmd.Env = append(cmd.Env, "CODEX_HOME="+profile, "HOME="+home)
	}
	account, err := readCodexAccountCommand(cmd, read)
	if ctx.Err() != nil {
		return ops.UsageAccount{}, ctx.Err()
	}
	return account, err
}

// readCodexAccountCommand owns the probe process and its bounded stdio
// channels. The caller selects the executable, context, and profile.
func readCodexAccountCommand(cmd *exec.Cmd, read func(codexStatusPipe) (ops.UsageAccount, error)) (ops.UsageAccount, error) {
	probeInGroup(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return ops.UsageAccount{}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return ops.UsageAccount{}, err
	}
	if err = cmd.Start(); err != nil {
		return ops.UsageAccount{}, err
	}
	defer func() { _ = stdin.Close(); endProbeGroup(cmd); _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	scan := bufio.NewScanner(io.LimitReader(stdout, 512<<10))
	scan.Buffer(make([]byte, 4096), 128<<10)
	return read(codexStatusPipe{scanner: scan, input: json.NewEncoder(stdin)})
}

func readCodexAccount(p codexStatusPipe, expected string, now time.Time) (ops.UsageAccount, error) {
	return readCodexAccountStatus(p, expected, now, false)
}

func readCodexAccountStatus(p codexStatusPipe, expected string, now time.Time, requireProof bool) (ops.UsageAccount, error) {
	if err := initializeCodexAccountPipe(p); err != nil {
		return ops.UsageAccount{}, err
	}
	return readInitializedCodexAccount(p, 2, expected, now, requireProof)
}

func initializeCodexAccountPipe(p codexStatusPipe) error {
	if err := p.request(1, "initialize", map[string]any{"clientInfo": map[string]string{"name": "minion_usage", "version": "1"}}, nil); err != nil {
		return err
	}
	return p.input.Encode(map[string]string{"method": "initialized"})
}

func readInitializedCodexAccount(p codexStatusPipe, id int, expected string, now time.Time, requireProof bool) (ops.UsageAccount, error) {
	var who struct {
		Account            json.RawMessage `json:"account"`
		RequiresOpenAIAuth *bool           `json:"requiresOpenaiAuth"`
	}
	if err := p.request(id, "account/read", map[string]bool{"refreshToken": false}, &who); err != nil {
		return ops.UsageAccount{}, err
	}
	var account *nativeAccount
	if len(who.Account) != 0 && json.Unmarshal(who.Account, &account) != nil {
		return ops.UsageAccount{}, errors.New("invalid native account")
	}
	if account == nil {
		if requireProof && (who.RequiresOpenAIAuth == nil || !*who.RequiresOpenAIAuth || string(who.Account) != "null") {
			return ops.UsageAccount{}, errors.New("no native authentication evidence")
		}
		return ops.UsageAccount{}, nativeAuthStatus{"unknown", "signed_out", "OpenAI"}
	}
	if who.RequiresOpenAIAuth != nil && !*who.RequiresOpenAIAuth || requireProof && who.RequiresOpenAIAuth == nil {
		return ops.UsageAccount{}, nativeAuthStatus{"unknown", "configured", ""}
	}
	if account.Type != "chatgpt" {
		mode := "unknown"
		if account.Type == "apiKey" || account.Type == "amazonBedrock" {
			mode = "api"
		}
		return ops.UsageAccount{}, nativeAuthStatus{mode, "configured", map[string]string{"amazonBedrock": "Amazon Bedrock", "apiKey": "OpenAI"}[account.Type]}
	}
	a, ok := subscriptionAccount("OpenAI", *account, now.UnixMilli())
	if !ok {
		return a, errors.New("account identity unavailable")
	}
	a.Source = "codex-account"
	if expected != "" {
		if a.ID != expected {
			return ops.UsageAccount{}, nativeFailure{"account_changed", 0}
		}
		var limits codexLimits
		if err := p.request(id+1, "account/rateLimits/read", nil, &limits); err != nil {
			return ops.UsageAccount{}, err
		}
		a.Windows = parseCodexWindows(limits)
		a.Source = "codex-app-server"
	}
	return a, nil
}

type usageAccountProfile struct{ harness, dir string }

// ClaudeUsageProfile records how the pane selects its login. Explicit
// overrides store login metadata inside Dir, while a default profile uses
// metadata beside it in Home. Both modes can share the same settings file.
type ClaudeUsageProfile struct {
	Dir, Home   string
	Ambiguous   bool
	processHome string
}

type codexUsageProfile struct {
	dir, home string
	ambiguous bool
}

type usageProfileAccount struct {
	account     ops.UsageAccount
	ambient     bool
	home        string
	processHome string
	files       profileIdentityFiles
}

const usageProfileMaxAge = 10 * time.Minute

func (b usageProfileAccount) current(profile usageAccountProfile, now time.Time) bool {
	observed := time.UnixMilli(b.account.ObservedAt)
	return !b.ambient && b.account.ObservedAt > 0 && !observed.After(now) &&
		now.Sub(observed) < usageProfileMaxAge && b.files.matches(profileFiles(profile, b.home))
}

type profileIdentityFiles struct {
	first, second os.FileInfo
	valid         bool
}

func profileFiles(profile usageAccountProfile, home string) profileIdentityFiles {
	var first, second string
	switch profile.harness {
	case "claude":
		first = filepath.Join(profile.dir, ".credentials.json")
		second = filepath.Join(profile.dir, ".claude.json")
		if home != "" {
			second = filepath.Join(home, ".claude.json")
		}
	case "codex":
		first = filepath.Join(profile.dir, "auth.json")
		second = filepath.Join(profile.dir, "config.toml")
	}
	read := func(path string) (os.FileInfo, bool) {
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil, true
		}
		return info, err == nil && info.Mode().IsRegular()
	}
	a, ok := read(first)
	b, ok2 := read(second)
	return profileIdentityFiles{first: a, second: b, valid: ok && ok2}
}

func (f profileIdentityFiles) matches(other profileIdentityFiles) bool {
	same := func(a, b os.FileInfo) bool {
		if a == nil || b == nil {
			return a == nil && b == nil
		}
		return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
	}
	return f.valid && other.valid && same(f.first, other.first) && same(f.second, other.second)
}

type usageAccountProfiles map[usageAccountProfile]usageProfileAccount

// Select a profile locally. The app-server rechecks the login in that profile
// before requesting its limits. An unknown ID still uses the default reader
// so the Worker can refresh a known default account before its first scan.
func (profiles usageAccountProfiles) codexProfile(accountID string) string {
	var selected string
	for profile, binding := range profiles {
		if profile.harness != "codex" || binding.account.ID != accountID {
			continue
		}
		if binding.ambient {
			continue
		}
		if selected == "" || profile.dir < selected {
			selected = profile.dir
		}
	}
	return selected
}

func defaultUsageAccountProfile(override, name string) string {
	dir := os.Getenv(override)
	if dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, name)
		}
	}
	if !filepath.IsAbs(dir) {
		return ""
	}
	if canonical, err := filepath.EvalSymlinks(dir); err == nil {
		return canonical
	}
	return filepath.Clean(dir)
}

func discoverUsageAccounts(ctx context.Context, inventory []ops.UsageHarness, hubPublic string, activeProfiles func(context.Context) ([]ClaudeUsageProfile, []codexUsageProfile)) ([]ops.UsageAccount, usageAccountProfiles) {
	var accounts []ops.UsageAccount
	profiles := usageAccountProfiles{}
	defaultDirs := map[string]string{
		"claude": defaultUsageAccountProfile("CLAUDE_CONFIG_DIR", ".claude"),
		"codex":  defaultUsageAccountProfile("CODEX_HOME", ".codex"),
	}
	for i := range inventory {
		h := &inventory[i]
		if h.Status != "installed" || !slices.Contains([]string{"claude", "codex", "opencode"}, h.Name) {
			continue
		}
		h.AuthMode = "unknown"
		h.AccountStatus = "unavailable"
		child, cancel := context.WithTimeout(ctx, 5*time.Second)
		switch h.Name {
		case "codex":
			h.Providers = []string{"OpenAI"}
			if a, err := codexAccount(child, "", "", ""); err == nil {
				accounts = append(accounts, a)
				profiles[usageAccountProfile{h.Name, defaultDirs[h.Name]}] = usageProfileAccount{account: a, ambient: true}
				h.AuthMode = "subscription"
				h.AccountStatus = "configured"
			} else {
				var status nativeAuthStatus
				if errors.As(err, &status) {
					h.AuthMode, h.AccountStatus = status.mode, status.status
					if status.provider != "" {
						h.Providers = []string{status.provider}
					}
				}
			}
		case "opencode":
			cmd, err := nativeCommand(child, "opencode", "auth", "list", "--format", "json")
			if err == nil {
				var raw usageOutput
				cmd.Stdout = &raw
				if cmd.Run() == nil {
					h.AuthMode, h.AccountStatus, h.Providers = openCodeAuth(raw)
				}
			}
		case "claude":
			h.Providers = []string{"Anthropic"}
			if n, ok := readClaudeAuth(child, "", nil); ok {
				switch n.AuthMethod {
				case "claude.ai":
					if n.LoggedIn != nil && !*n.LoggedIn {
						h.AccountStatus = "signed_out"
						break
					}
					h.AuthMode = "subscription"
					h.AccountStatus = "configured"
					if a, ok := subscriptionAccount("Anthropic", n, time.Now().UnixMilli()); ok {
						accounts = append(accounts, a)
						dir := defaultDirs[h.Name]
						binding := usageProfileAccount{account: a, ambient: true}
						if os.Getenv("CLAUDE_CONFIG_DIR") == "" {
							binding.home = filepath.Dir(dir)
						}
						profiles[usageAccountProfile{h.Name, dir}] = binding
					}
				case "api_key", "api_key_helper":
					h.AuthMode = "api"
					h.AccountStatus = "configured"
					if a, ok := claudeNativeKey(n, hubPublic); ok {
						accounts = append(accounts, a)
					}
				case "third_party", "oauth_token":
					h.AccountStatus = "configured"
				case "none":
					h.AccountStatus = "signed_out"
				}
			}
		}
		cancel()
	}
	if activeProfiles == nil {
		return accounts, profiles
	}
	claude, codex := activeProfiles(ctx)
	dirs := make([]string, 0, len(claude))
	for _, profile := range claude {
		dirs = append(dirs, profile.Dir)
	}
	reportActiveClaudeExporter(inventory, dirs)
	isolated := discoverIsolatedUsageAccounts(ctx, inventory, claude, codex, profiles)
	return mergeUsageAccounts(isolated, accounts), profiles
}

func discoverIsolatedUsageAccounts(ctx context.Context, inventory []ops.UsageHarness, claude []ClaudeUsageProfile, codex []codexUsageProfile, profiles usageAccountProfiles) []ops.UsageAccount {
	type candidate struct {
		key    usageAccountProfile
		claude ClaudeUsageProfile
		home   string
	}
	var candidates []candidate
	harnesses := map[string]*ops.UsageHarness{}
	for i := range inventory {
		h := &inventory[i]
		if h.Status != "installed" {
			continue
		}
		harnesses[h.Name] = h
		switch h.Name {
		case "claude":
			for _, profile := range claude {
				key := usageAccountProfile{h.Name, profile.Dir}
				if profile.Ambiguous {
					delete(profiles, key)
					continue
				}
				if binding, ok := profiles[key]; ok && !binding.ambient && binding.home == profile.Home && binding.processHome == profile.processHome {
					continue
				}
				delete(profiles, key)
				candidates = append(candidates, candidate{key: key, claude: profile, home: profile.Home})
			}
		case "codex":
			for _, profile := range codex {
				key := usageAccountProfile{h.Name, profile.dir}
				if profile.ambiguous || !filepath.IsAbs(profile.home) {
					delete(profiles, key)
					continue
				}
				if binding, ok := profiles[key]; ok && !binding.ambient && binding.home == profile.home {
					continue
				}
				delete(profiles, key)
				candidates = append(candidates, candidate{key: key, home: profile.home})
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	results := make([]ops.UsageAccount, len(candidates))
	evidence := make([]profileIdentityFiles, len(candidates))
	slots := make(chan struct{}, 4)
	var group sync.WaitGroup
	for i, profile := range candidates {
		group.Go(func() {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return
			}
			if ctx.Err() != nil {
				return
			}
			before := profileFiles(profile.key, profile.home)
			if !before.valid {
				return
			}
			if profile.key.harness == "claude" {
				results[i], evidence[i] = discoverActiveClaudeAccount(ctx, profile.claude, before)
				return
			}
			probe, stop := context.WithTimeout(ctx, 2*time.Second)
			defer stop()
			results[i], _ = codexAccount(probe, profile.key.dir, profile.home, "")
			if !before.matches(profileFiles(profile.key, profile.home)) {
				results[i] = ops.UsageAccount{}
				return
			}
			evidence[i] = before
		})
	}
	group.Wait()
	var accounts []ops.UsageAccount
	for i, profile := range candidates {
		if account := results[i]; account.ID != "" {
			profiles[profile.key] = usageProfileAccount{account: account, home: profile.home, processHome: profile.claude.processHome, files: evidence[i]}
			accounts = append(accounts, account)
			h := harnesses[profile.key.harness]
			switch h.AuthMode {
			case "api":
				h.AuthMode = "mixed"
			case "unknown":
				h.AuthMode = "subscription"
			}
			h.AccountStatus = "configured"
			if !slices.Contains(h.Providers, account.Provider) {
				h.Providers = append(h.Providers, account.Provider)
			}
		}
	}
	return accounts
}

func discoverActiveClaudeAccount(ctx context.Context, p ClaudeUsageProfile, before profileIdentityFiles) (ops.UsageAccount, profileIdentityFiles) {
	a, ok := p.CurrentSubscription(ctx)
	if !ok || a.AuthMode != "subscription" {
		return ops.UsageAccount{}, profileIdentityFiles{}
	}
	key := usageAccountProfile{"claude", p.Dir}
	after := profileFiles(key, p.Home)
	if before.matches(after) {
		return a, before
	}
	// A native status command can write startup bookkeeping. Recheck the
	// same login once against the new metadata when the credential anchor
	// remains stable. Passive attribution still checks both exact stamps.
	anchored := before
	anchored.second = after.second
	if runtime.GOOS != "linux" || before.first == nil || !anchored.matches(after) {
		return ops.UsageAccount{}, profileIdentityFiles{}
	}
	current, ok := p.CurrentSubscription(ctx)
	if !ok || current.ID != a.ID || !strings.EqualFold(current.NativeLabel, a.NativeLabel) ||
		claudePlanKey(current.Plan) != claudePlanKey(a.Plan) || !after.matches(profileFiles(key, p.Home)) {
		return ops.UsageAccount{}, profileIdentityFiles{}
	}
	return current, after
}

// openCodeAuth recognizes built-in provider IDs from a native connection
// listing. It ignores raw integration URLs, credential IDs, labels and values.
// A generic OAuth connection alone does not prove subscription entitlement.
func openCodeAuth(raw []byte) (string, string, []string) {
	var integrations []struct {
		ID          string `json:"id"`
		Connections []struct {
			Type   string `json:"type"`
			Method string `json:"method"`
		} `json:"connections"`
	}
	if err := json.Unmarshal(raw, &integrations); err != nil {
		return "unknown", "unavailable", nil
	}
	known := map[string]string{"deepseek": "DeepSeek", "openrouter": "OpenRouter", "anthropic": "Anthropic", "openai": "OpenAI", "google": "Google", "opencode-go": "OpenCode Go", "opencode": "OpenCode Zen"}
	modes := map[string]bool{}
	providers := []string{}
	for _, i := range integrations {
		name := known[i.ID]
		if name == "" || len(i.Connections) == 0 {
			continue
		}
		providers = append(providers, name)
		for _, c := range i.Connections {
			if c.Method == "key" || (c.Type == "env" && i.ID == "deepseek") {
				modes["api"] = true
			} else {
				modes["unknown"] = true
			}
		}
	}
	slices.Sort(providers)
	providers = slices.Compact(providers)
	if len(providers) == 0 {
		return "unknown", "unavailable", nil
	}
	mode := "unknown"
	if len(modes) > 1 {
		mode = "mixed"
	} else if modes["api"] {
		mode = "api"
	}
	return mode, "configured", providers
}

func apiKeyChar(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '_' || b == '-'
}

func withoutUsageEnv(names ...string) []string {
	return slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		for _, excluded := range names {
			if name == excluded || runtime.GOOS == "windows" && strings.EqualFold(name, excluded) {
				return true
			}
		}
		return false
	})
}

func readClaudeAuth(ctx context.Context, profileDir string, active *ClaudeUsageProfile) (nativeAccount, bool) {
	var n nativeAccount
	cmd, err := nativeCommand(ctx, "claude", "auth", "status")
	if err != nil {
		return n, false
	}
	if profileDir != "" {
		if !filepath.IsAbs(profileDir) {
			return n, false
		}
		const profileEnv = "CLAUDE_CONFIG_DIR"
		home, err := os.UserHomeDir()
		profile := filepath.Clean(profileDir)
		// The probe answers for the profile's own login: credentials that only
		// this Worker's environment carries are not the profile's and must not
		// turn its subscription into API access.
		ambient := append([]string{profileEnv, "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL"}, claudeProviderEnv...)
		// Claude reads ~/.claude.json for the default profile. An override
		// moves that login metadata into the chosen directory, even if it is
		// ~/.claude. Preserve an override the user already set for this profile.
		switch {
		case active != nil && active.Home != "":
			cmd.Env = append(withoutUsageEnv(append(ambient, "HOME")...), "HOME="+active.Home)
		case active != nil:
			cmd.Env = append(withoutUsageEnv(append(ambient, "HOME")...), profileEnv+"="+profileDir)
			if active.processHome != "" {
				cmd.Env = append(cmd.Env, "HOME="+active.processHome)
			}
		case err == nil && profile == filepath.Join(home, ".claude") && filepath.Clean(os.Getenv(profileEnv)) != profile:
			cmd.Env = withoutUsageEnv(ambient...)
		default:
			cmd.Env = append(withoutUsageEnv(ambient...), profileEnv+"="+profileDir)
		}
	}
	var raw usageOutput
	cmd.Stdout = &raw
	err = cmd.Run()
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return n, false
	}
	ok := decodeClaudeStatus(raw, &n)
	return n, ok
}

func decodeClaudeStatus(raw []byte, n *nativeAccount) bool {
	return json.NewDecoder(bytes.NewReader(raw)).Decode(n) == nil
}

func claudeNativeKey(n nativeAccount, hubPublic string) (ops.UsageAccount, bool) {
	if hubPublic == "" || n.AuthMethod != "api_key" || n.APIKeySource != "ANTHROPIC_API_KEY" {
		return ops.UsageAccount{}, false
	}
	endpoint := n.Endpoint
	if endpoint == "" {
		endpoint = os.Getenv("ANTHROPIC_BASE_URL")
	}
	if endpoint == "" && n.APIProvider == "firstParty" {
		endpoint = "https://api.anthropic.com"
	}
	if endpoint == "" {
		return ops.UsageAccount{}, false
	}
	a, err := NativeAPIUsageAccount("Anthropic", endpoint, os.Getenv("ANTHROPIC_API_KEY"), hubPublic, time.Now().UnixMilli())
	return a, err == nil
}

// CurrentClaudeSubscription resolves the native login (or reports, with an
// AuthMode other than "subscription", that the profile no longer uses one) during manual or
// automatic setup for this specific profile. It is never called per turn or hook.
func CurrentClaudeSubscription(ctx context.Context, profileDir string) (ops.UsageAccount, bool) {
	return currentClaudeSubscription(ctx, profileDir, nil)
}

// CurrentSubscription reads this active profile without substituting the
// Worker's HOME or guessing from competing metadata files on disk.
func (p ClaudeUsageProfile) CurrentSubscription(ctx context.Context) (ops.UsageAccount, bool) {
	if p.Ambiguous || !filepath.IsAbs(p.Dir) {
		return ops.UsageAccount{}, false
	}
	return currentClaudeSubscription(ctx, p.Dir, &p)
}

func currentClaudeSubscription(ctx context.Context, profileDir string, active *ClaudeUsageProfile) (ops.UsageAccount, bool) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	n, ok := readClaudeAuth(ctx, profileDir, active)
	if !ok {
		return ops.UsageAccount{}, false
	}
	if n.AuthMethod != "" && n.AuthMethod != "claude.ai" {
		// A confirmed change of access (a Console key, a helper): the caller
		// must drop a subscription it bound earlier, unlike an unavailable probe.
		return ops.UsageAccount{Provider: "Anthropic", AuthMode: "api"}, true
	}
	if n.AuthMethod != "claude.ai" || n.LoggedIn != nil && !*n.LoggedIn || n.APIProvider != "" && n.APIProvider != "firstParty" {
		return ops.UsageAccount{}, false
	}
	return subscriptionAccount("Anthropic", n, time.Now().UnixMilli())
}
