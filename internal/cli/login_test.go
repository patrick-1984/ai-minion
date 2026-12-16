package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// loginHub is a Hub over TLS with the endpoints of the CLI sign-in, the
// revocation of a login key by itself and workers_list.
type loginHub struct {
	srv    *httptest.Server
	caFile string

	mu sync.Mutex
	// providers, when set, are offered to a start without a provider.
	providers []api.CLISignInProvider
	// hubPage offers the Hub page beside the providers, and a start with
	// it shows page instead of view.
	hubPage bool
	page    api.CLISignInView
	// view is the sign-in of a start; pending are the sign-ins of the polls
	// before the decision.
	view    api.CLISignInView
	pending []api.CLISignInView
	// refuse, when set, is the message of a refusal instead of a key.
	refuse string
	// keys are the valid login keys with their ids.
	keys map[string]string
	// starts, polls (of the current sign-in) and revokes are what came.
	starts    []api.CLISignInStartArgs
	authAuth  []string
	signIns   int
	polls     int
	revokes   []loginRevoke
	listAuths []string
}

type loginRevoke struct{ Key, ID string }

func newLoginHub(t *testing.T) *loginHub {
	t.Helper()
	h := &loginHub{keys: map[string]string{}}
	h.srv = httptest.NewTLSServer(http.HandlerFunc(h.serve))
	t.Cleanup(h.srv.Close)
	h.caFile = filepath.Join(t.TempDir(), "ca.pem")
	mustWrite(t, h.caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: h.srv.Certificate().Raw}))
	h.view = api.CLISignInView{Method: api.CLISignInPage, URL: h.srv.URL + "/login/cli/s", Code: "K7QF-9XTM",
		ExpiresAt: ops.Timestamp(time.Now().Add(15 * time.Minute))}
	return h
}

func loginJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func loginError(w http.ResponseWriter, status int, code proto.Code, msg string) {
	loginJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": msg}})
}

func (h *loginHub) serve(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	switch r.URL.Path {
	case api.CLISignInStartPath:
		var args api.CLISignInStartArgs
		_ = json.Unmarshal(raw, &args)
		h.starts = append(h.starts, args)
		h.authAuth = append(h.authAuth, r.Header.Get("Authorization"))
		if len(h.providers) > 0 && args.ProviderID == "" && (!h.hubPage || !args.HubPage) {
			loginJSON(w, 200, api.CLISignInStartResult{State: api.CLISignInChooseProvider, Providers: h.providers, HubPage: h.hubPage})
			return
		}
		h.signIns++
		h.polls = 0
		view := h.view
		if args.HubPage {
			view = h.page
		}
		loginJSON(w, 200, api.CLISignInStartResult{State: api.CLISignInPending, ID: fmt.Sprintf("s%d", h.signIns),
			Secret: fmt.Sprintf("secret-%d", h.signIns), Interval: 1, SignIn: &view})
	case api.CLISignInPollPath:
		var args api.CLISignInPollArgs
		_ = json.Unmarshal(raw, &args)
		h.authAuth = append(h.authAuth, r.Header.Get("Authorization"))
		if args.ID != fmt.Sprintf("s%d", h.signIns) || args.Secret != fmt.Sprintf("secret-%d", h.signIns) {
			loginError(w, 404, proto.CodeNotFound, "no such sign-in: it ended or expired; sign in again")
			return
		}
		h.polls++
		switch {
		case h.polls <= len(h.pending):
			view := h.pending[h.polls-1]
			loginJSON(w, 200, api.CLISignInPollResult{State: api.CLISignInPending, SignIn: &view, Interval: 1})
		case h.refuse != "":
			loginJSON(w, 200, api.CLISignInPollResult{State: api.CLISignInRefused, Reason: "no_role", Message: h.refuse})
		default:
			key, id := identity.NewAPIKey().String(), ops.NewUUIDv7()
			h.keys[key] = id
			loginJSON(w, 200, api.CLISignInPollResult{State: api.CLISignInSignedIn, Key: key, KeyID: id, Username: "alice"})
		}
	case "/api/v1/ops/" + ops.OpAPIKeyRevoke:
		id, ok := h.keys[bearer]
		if !ok {
			loginError(w, 401, proto.CodeUnauthenticated, "invalid API key")
			return
		}
		var args ops.APIKeyRevokeArgs
		_ = json.Unmarshal(raw, &args)
		h.revokes = append(h.revokes, loginRevoke{Key: bearer, ID: args.ID})
		if args.ID != id {
			loginError(w, 403, proto.CodeForbidden, "not allowed")
			return
		}
		delete(h.keys, bearer)
		loginJSON(w, 200, ops.WriteResult{Outcome: ops.OutcomeDelivered})
	case "/api/v1/ops/" + ops.OpWorkersList:
		h.listAuths = append(h.listAuths, bearer)
		if _, ok := h.keys[bearer]; !ok {
			loginError(w, 401, proto.CodeUnauthenticated, "invalid API key")
			return
		}
		loginJSON(w, 200, map[string]any{"workers": []any{}})
	default:
		loginError(w, 404, proto.CodeNotFound, "no such API route")
	}
}

func (h *loginHub) state() (revokes []loginRevoke, keys int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]loginRevoke(nil), h.revokes...), len(h.keys)
}

func (h *loginHub) valid(key string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.keys[key]
	return ok
}

// env is the environment of a command line that trusts the Hub's CA.
func (h *loginHub) env() map[string]string { return map[string]string{"MINION_HUB_CA": h.caFile} }

// loginTestDeps are the seams of a command line whose login file is file.
func loginTestDeps(file string, env map[string]string) loginDeps {
	return loginDeps{
		file: func() (string, error) { return file, nil },
		settings: func(cmd *cobra.Command, hubURL string) (config.ClientHub, error) {
			return resolveHubSettingsWith(withHubURL{flags: hubFlags{fs: cmd.Flags()}, url: hubURL}, envFrom(env), nil, "")
		},
		hostname: func() (string, error) { return "laptop", nil },
		tty:      func() (io.ReadWriteCloser, error) { return nil, errors.New("no terminal") },
		newID:    ops.NewUUIDv7,
		now:      time.Now,
		poll:     time.Millisecond,
	}
}

func runLoginCmd(deps loginDeps, args ...string) (code int, stdout, stderr string) {
	root := &cobra.Command{Use: "minion", SilenceUsage: true, SilenceErrors: true}
	root.AddCommand(newLoginCmd(deps), newLogoutCmd(deps))
	var out, errb bytes.Buffer
	code = execute(context.Background(), root, args, &out, &errb)
	return code, out.String(), errb.String()
}

func readSignIn(t *testing.T, path string) client.Login {
	t.Helper()
	l, err := client.ReadLogin(path)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// minion login signs in on the Hub page, writes the login key and the Hub
// into a private file and never prints the key; the start and the polls
// carry no key, and the device label is the host name.
func TestLoginWritesAPrivateFileAndNeverPrintsTheKey(t *testing.T) {
	h := newLoginHub(t)
	h.pending = []api.CLISignInView{h.view}
	file := filepath.Join(t.TempDir(), "minion", "login.json")
	code, out, errs := runLoginCmd(loginTestDeps(file, h.env()), "login", "--server", h.srv.URL)
	if code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errs)
	}
	l := readSignIn(t, file)
	if !h.valid(l.Key) || l.HubURL != h.srv.URL || !ops.ValidUUIDv7(l.KeyID) {
		t.Fatalf("login file = %v", l)
	}
	if strings.Contains(out+errs, l.Key) || strings.Contains(out+errs, identity.APIKey(l.Key).Hint()) {
		t.Fatalf("the key was printed: %q %q", out, errs)
	}
	if err := identity.CheckPrivate(file); err != nil {
		t.Fatalf("the login file is not private: %v", err)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %v, %v", fi.Mode(), err)
		}
	}
	for _, want := range []string{h.view.URL, h.view.Code, "Signed in to " + h.srv.URL + " as alice", file} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if strings.Count(out, h.view.Code) != 1 {
		t.Errorf("the same sign-in was shown more than once:\n%s", out)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.starts) != 1 || h.starts[0].DeviceLabel != "laptop" || h.starts[0].ProviderID != "" {
		t.Errorf("starts = %+v", h.starts)
	}
	for _, a := range h.authAuth {
		if a != "" {
			t.Errorf("a sign-in request carried Authorization %q", a)
		}
	}
}

// Without MINION_HUB_URL and MINION_API_KEY_FILE the commands use the
// sign-in of minion login; with them, they do as before. The sign-in needs
// verified TLS.
func TestLoginClientUsesTheFile(t *testing.T) {
	h := newLoginHub(t)
	file := filepath.Join(t.TempDir(), "login.json")
	if code, out, errs := runLoginCmd(loginTestDeps(file, h.env()), "login", "--server", h.srv.URL); code != 0 {
		t.Fatalf("login: exit %d, %q %q", code, out, errs)
	}
	key := readSignIn(t, file).Key

	local := localAnswers(`{"workers":[]}`)
	deps := testDeps(local)
	env := h.env()
	deps.hubSettings = func(cmd *cobra.Command) (config.ClientHub, error) {
		return resolveHubSettingsWith(hubFlags{fs: cmd.Flags()}, envFrom(env), nil, file)
	}
	if code, out, errs := runWith(t, deps, "", "workers_list"); code != 0 || local.count() != 0 {
		t.Fatalf("workers_list: exit %d, %q %q, local calls %d", code, out, errs, local.count())
	}
	h.mu.Lock()
	auths := append([]string(nil), h.listAuths...)
	h.mu.Unlock()
	if len(auths) != 1 || auths[0] != key {
		t.Fatalf("workers_list reached the Hub with %d requests, the login key: %v", len(auths), len(auths) == 1 && auths[0] == key)
	}

	// MINION_HUB_URL and MINION_API_KEY_FILE win over the sign-in.
	keyFile := filepath.Join(t.TempDir(), "api.key")
	mustWrite(t, keyFile, []byte(identity.NewAPIKey().String()+"\n"))
	cfg, err := resolveHubSettingsWith(hubFlags{}, envFrom(map[string]string{
		"MINION_HUB_URL": "https://hub.example", "MINION_API_KEY_FILE": keyFile,
	}), nil, file)
	if err != nil || cfg.LoginFile != "" || cfg.URL != "https://hub.example" || cfg.APIKeyFile != keyFile {
		t.Fatalf("settings with a Hub configured = %+v, %v", cfg, err)
	}
	// The insecure switch is refused for the sign-in.
	if _, err := resolveHubSettingsWith(hubFlags{}, envFrom(map[string]string{"MINION_HUB_INSECURE": "true"}), nil, file); !errors.Is(err, errLoginInsecure) {
		t.Fatalf("insecure sign-in: %v", err)
	}
	// Without a sign-in nothing is configured.
	if cfg, err := resolveHubSettingsWith(hubFlags{}, envFrom(nil), nil, filepath.Join(t.TempDir(), "none.json")); err != nil || cfg.Configured() {
		t.Fatalf("settings without a sign-in = %+v, %v", cfg, err)
	}
}

// minion logout revokes the login key at the Hub, with the key itself, and
// deletes the file; the command line is then not signed in.
func TestLoginLogoutRevokesAndDeletesTheFile(t *testing.T) {
	h := newLoginHub(t)
	file := filepath.Join(t.TempDir(), "login.json")
	deps := loginTestDeps(file, h.env())
	if code, out, errs := runLoginCmd(deps, "login", "--server", h.srv.URL); code != 0 {
		t.Fatalf("login: exit %d, %q %q", code, out, errs)
	}
	l := readSignIn(t, file)
	code, out, errs := runLoginCmd(deps, "logout")
	if code != 0 || !strings.Contains(out, "Signed out of "+h.srv.URL+".") {
		t.Fatalf("logout: exit %d, %q %q", code, out, errs)
	}
	revokes, keys := h.state()
	if len(revokes) != 1 || revokes[0] != (loginRevoke{Key: l.Key, ID: l.KeyID}) || keys != 0 {
		t.Fatalf("revokes = %d, valid keys %d", len(revokes), keys)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the login file is still there: %v", err)
	}
	if code, out, _ := runLoginCmd(deps, "logout"); code != 0 || !strings.Contains(out, "not signed in") {
		t.Fatalf("second logout: exit %d, %q", code, out)
	}
}

// A second minion login on the same command line signs out the key of its
// own file, and no other: the key of another machine with the same device
// label stays valid.
func TestLoginAgainSignsOutTheKeyOfItsOwnFileAndNoOther(t *testing.T) {
	h := newLoginHub(t)
	fileA := filepath.Join(t.TempDir(), "login.json")
	fileB := filepath.Join(t.TempDir(), "login.json")
	depsA, depsB := loginTestDeps(fileA, h.env()), loginTestDeps(fileB, h.env())
	for _, d := range []loginDeps{depsA, depsB} {
		if code, out, errs := runLoginCmd(d, "login", "--server", h.srv.URL); code != 0 {
			t.Fatalf("login: exit %d, %q %q", code, out, errs)
		}
	}
	firstA, b := readSignIn(t, fileA), readSignIn(t, fileB)
	if code, out, errs := runLoginCmd(depsA, "login", "--server", h.srv.URL); code != 0 {
		t.Fatalf("second login: exit %d, %q %q", code, out, errs)
	}
	secondA := readSignIn(t, fileA)
	revokes, keys := h.state()
	if len(revokes) != 1 || revokes[0] != (loginRevoke{Key: firstA.Key, ID: firstA.KeyID}) {
		t.Fatalf("revokes = %d (want only the first key of this command line)", len(revokes))
	}
	if h.valid(firstA.Key) || !h.valid(secondA.Key) || !h.valid(b.Key) || keys != 2 {
		t.Fatalf("valid keys: first %v, second %v, other machine %v, total %d", h.valid(firstA.Key), h.valid(secondA.Key), h.valid(b.Key), keys)
	}
	if got := readSignIn(t, fileB); got.Key != b.Key {
		t.Fatal("the login file of the other machine changed")
	}
}

// A key that the Hub no longer accepts may be revoked, or belong to a user
// without access at the moment, whose key works again once access is back:
// the revocation is not confirmed, logout fails and keeps the file (v0.33.1,
// e4 followups 9). A Hub that cannot be reached keeps it too.
func TestLoginLogoutOfAKeyTheHubEnded(t *testing.T) {
	h := newLoginHub(t)
	file := filepath.Join(t.TempDir(), "login.json")
	deps := loginTestDeps(file, h.env())
	if code, out, errs := runLoginCmd(deps, "login", "--server", h.srv.URL); code != 0 {
		t.Fatalf("login: exit %d, %q %q", code, out, errs)
	}
	h.mu.Lock()
	inert := h.keys
	h.keys = map[string]string{} // the user lost access (or an admin revoked the key)
	h.mu.Unlock()
	code, out, errs := runLoginCmd(deps, "logout")
	if code == 0 || !strings.Contains(errs, "did not confirm the revocation") || !strings.Contains(errs, "is kept") {
		t.Fatalf("logout: exit %d, %q %q", code, out, errs)
	}
	if _, err := client.ReadLogin(file); err != nil {
		t.Fatalf("the login file is gone: %v", err)
	}
	h.mu.Lock()
	h.keys = inert // access is back
	h.mu.Unlock()
	if code, out, errs := runLoginCmd(deps, "logout"); code != 0 || !strings.Contains(out, "Signed out of") {
		t.Fatalf("logout once access is back: exit %d, %q %q", code, out, errs)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the login file is still there: %v", err)
	}
	if _, keys := h.state(); keys != 0 {
		t.Fatalf("valid keys = %d after logout", keys)
	}

	if code, out, errs := runLoginCmd(deps, "login", "--server", h.srv.URL); code != 0 {
		t.Fatalf("login: exit %d, %q %q", code, out, errs)
	}
	h.srv.Close()
	code, _, errs = runLoginCmd(deps, "logout")
	if code == 0 || !strings.Contains(errs, "is kept") {
		t.Fatalf("logout without the Hub: exit %d, %q", code, errs)
	}
	if _, err := client.ReadLogin(file); err != nil {
		t.Fatalf("the login file is gone: %v", err)
	}
}

// A refused sign-in writes nothing and says why; a sign-in that cannot be
// saved is revoked again, so that no key stays valid that nobody holds.
func TestLoginRefusedOrNotSaved(t *testing.T) {
	h := newLoginHub(t)
	h.refuse = "No role of this account gives access to the Hub."
	file := filepath.Join(t.TempDir(), "login.json")
	code, _, errs := runLoginCmd(loginTestDeps(file, h.env()), "login", "--server", h.srv.URL)
	if code == 0 || !strings.Contains(errs, "refused: "+h.refuse) {
		t.Fatalf("refused: exit %d, %q", code, errs)
	}
	if _, err := client.ReadLogin(file); !errors.Is(err, client.ErrNotSignedIn) {
		t.Fatalf("a refused sign-in wrote %v", err)
	}

	h.mu.Lock()
	h.refuse = ""
	h.mu.Unlock()
	blocker := filepath.Join(t.TempDir(), "not-a-folder")
	mustWrite(t, blocker, []byte("x"))
	code, _, errs = runLoginCmd(loginTestDeps(filepath.Join(blocker, "login.json"), h.env()), "login", "--server", h.srv.URL)
	revokes, keys := h.state()
	if code == 0 || !strings.Contains(errs, "undone") || len(revokes) != 1 || keys != 0 {
		t.Fatalf("unsaved sign-in: exit %d, %q, revokes %d, valid keys %d", code, errs, len(revokes), keys)
	}
}

// The provider's device sign-in shows its address and code; when it fails,
// the Hub page follows. With several providers the person chooses one.
func TestLoginDeviceSignInFallbackAndProviderChoice(t *testing.T) {
	h := newLoginHub(t)
	h.providers = []api.CLISignInProvider{{ID: "a", Name: "Staff"}, {ID: "b", Name: "Guests"}}
	page := h.view
	page.DeviceFailed = true
	h.view = api.CLISignInView{Method: api.CLISignInDevice, VerificationURI: "https://idp.example/device", UserCode: "WDJB-MJHT",
		ExpiresAt: ops.Timestamp(time.Now().Add(10 * time.Minute))}
	h.pending = []api.CLISignInView{h.view, page}
	file := filepath.Join(t.TempDir(), "login.json")
	deps := loginTestDeps(file, h.env())
	var asked bytes.Buffer
	deps.tty = func() (io.ReadWriteCloser, error) {
		return fakeTTY{Reader: strings.NewReader("7\n2\n"), Writer: &asked}, nil
	}
	code, out, errs := runLoginCmd(deps, "login", "--server", h.srv.URL)
	if code != 0 {
		t.Fatalf("exit %d, %q %q", code, out, errs)
	}
	if !strings.Contains(asked.String(), "2  Guests") || !strings.Contains(asked.String(), "Type a number from 1 to 2") {
		t.Errorf("the choice asked:\n%s", asked.String())
	}
	h.mu.Lock()
	starts := append([]api.CLISignInStartArgs(nil), h.starts...)
	h.mu.Unlock()
	if len(starts) != 2 || starts[1].ProviderID != "b" {
		t.Fatalf("starts = %+v", starts)
	}
	device := strings.Index(out, "https://idp.example/device")
	fallback := strings.Index(out, "did not work; sign in on a Hub page instead")
	if device < 0 || !strings.Contains(out, "WDJB-MJHT") || fallback < device || !strings.Contains(out[fallback:], page.Code) {
		t.Fatalf("stdout:\n%s", out)
	}
}

// A Hub with several providers that offers its Hub page as a choice: the
// menu lists it after the providers, and choosing it starts the Hub page
// sign-in; with no terminal the command takes the Hub page at once instead of
// exiting. An older Hub without the choice keeps today's menu and the exit
// without a terminal.
func TestLoginProviderChoiceOffersTheHubPage(t *testing.T) {
	newHub := func(t *testing.T, hubPage bool) *loginHub {
		h := newLoginHub(t)
		h.providers = []api.CLISignInProvider{{ID: "a", Name: "Staff"}, {ID: "b", Name: "Guests"}}
		h.hubPage, h.page = hubPage, h.view
		h.view = api.CLISignInView{Method: api.CLISignInDevice, VerificationURI: "https://idp.example/device", UserCode: "WDJB-MJHT",
			ExpiresAt: ops.Timestamp(time.Now().Add(10 * time.Minute))}
		return h
	}
	starts := func(h *loginHub) []api.CLISignInStartArgs {
		h.mu.Lock()
		defer h.mu.Unlock()
		return append([]api.CLISignInStartArgs(nil), h.starts...)
	}
	t.Run("chosen in the menu", func(t *testing.T) {
		h := newHub(t, true)
		deps := loginTestDeps(filepath.Join(t.TempDir(), "login.json"), h.env())
		var asked bytes.Buffer
		deps.tty = func() (io.ReadWriteCloser, error) {
			return fakeTTY{Reader: strings.NewReader("4\n3\n"), Writer: &asked}, nil
		}
		code, out, errs := runLoginCmd(deps, "login", "--server", h.srv.URL)
		if code != 0 {
			t.Fatalf("exit %d, %q %q", code, out, errs)
		}
		if !strings.Contains(asked.String(), "3  Hub account (confirm on a Hub page)") || !strings.Contains(asked.String(), "Type a number from 1 to 3") {
			t.Errorf("the choice asked:\n%s", asked.String())
		}
		if s := starts(h); len(s) != 2 || !s[1].HubPage || s[1].ProviderID != "" {
			t.Fatalf("starts = %+v", s)
		}
		if !strings.Contains(out, h.page.URL) || !strings.Contains(out, h.page.Code) || strings.Contains(out, "WDJB-MJHT") {
			t.Fatalf("stdout:\n%s", out)
		}
	})
	t.Run("no terminal", func(t *testing.T) {
		h := newHub(t, true)
		code, out, errs := runLoginCmd(loginTestDeps(filepath.Join(t.TempDir(), "login.json"), h.env()), "login", "--server", h.srv.URL)
		if code != 0 {
			t.Fatalf("exit %d, %q %q", code, out, errs)
		}
		if s := starts(h); len(s) != 2 || !s[1].HubPage {
			t.Fatalf("starts = %+v", s)
		}
		if !strings.Contains(out, "(Staff, Guests); without a terminal to choose one on, this sign-in uses the Hub page") ||
			!strings.Contains(out, h.page.URL) || !strings.Contains(out, h.page.Code) {
			t.Fatalf("stdout:\n%s", out)
		}
	})
	t.Run("older Hub, no terminal", func(t *testing.T) {
		h := newHub(t, false)
		code, out, errs := runLoginCmd(loginTestDeps(filepath.Join(t.TempDir(), "login.json"), h.env()), "login", "--server", h.srv.URL)
		if code == 0 || !strings.Contains(errs, "there is no terminal to choose one on") {
			t.Fatalf("exit %d, %q %q", code, out, errs)
		}
		if s := starts(h); len(s) != 1 {
			t.Fatalf("starts = %+v", s)
		}
	})
}

// E-4: beside the device sign-in, a Hub that offers the Hub page as the
// alternative gets one passive line with its address and code, so that a
// person with a local Hub account need not wait for the device sign-in to
// time out; an older Hub without it shows the device sign-in alone.
func TestLoginDeviceSignInShowsTheHubPageAlternative(t *testing.T) {
	const line = "Hub account without the identity provider? Open "
	device := api.CLISignInView{Method: api.CLISignInDevice, VerificationURI: "https://idp.example/device", UserCode: "WDJB-MJHT",
		ExpiresAt: ops.Timestamp(time.Now().Add(10 * time.Minute))}
	for _, tc := range []struct {
		name string
		alt  bool
	}{{"new Hub", true}, {"older Hub", false}} {
		t.Run(tc.name, func(t *testing.T) {
			h := newLoginHub(t)
			page := h.view
			h.view = device
			if tc.alt {
				h.view.PageURL, h.view.PageCode = page.URL, page.Code
			}
			h.pending = []api.CLISignInView{h.view, h.view}
			code, out, errs := runLoginCmd(loginTestDeps(filepath.Join(t.TempDir(), "login.json"), h.env()), "login", "--server", h.srv.URL)
			if code != 0 {
				t.Fatalf("exit %d, %q %q", code, out, errs)
			}
			want := line + page.URL + " in a browser signed in to the Hub and enter the code " + page.Code + " there."
			if got := strings.Count(out, line); tc.alt && (got != 1 || !strings.Contains(out, want)) || !tc.alt && got != 0 {
				t.Fatalf("stdout:\n%s", out)
			}
			if !strings.Contains(out, "WDJB-MJHT") {
				t.Fatalf("the device sign-in is missing:\n%s", out)
			}
		})
	}
}

// minion login needs verified TLS: no plain http, no insecure switch; and a
// Hub without the CLI sign-in says that it must be updated.
func TestLoginNeedsVerifiedTLSAndAHubThatOffersIt(t *testing.T) {
	h := newLoginHub(t)
	file := filepath.Join(t.TempDir(), "login.json")
	env := h.env()
	env["MINION_HUB_INSECURE"] = "true"
	if code, _, errs := runLoginCmd(loginTestDeps(file, env), "login", "--server", h.srv.URL); code == 0 || !strings.Contains(errs, "verified TLS") {
		t.Fatalf("insecure: exit %d, %q", code, errs)
	}
	if code, _, errs := runLoginCmd(loginTestDeps(file, h.env()), "login", "--server", "http://127.0.0.1:1"); code == 0 || !strings.Contains(errs, "https://") {
		t.Fatalf("plain http: exit %d, %q", code, errs)
	}
	if code, _, errs := runLoginCmd(loginTestDeps(file, h.env()), "login"); code == 0 || !strings.Contains(errs, "--server") {
		t.Fatalf("no server: exit %d, %q", code, errs)
	}
	h.mu.Lock()
	starts := len(h.starts)
	h.mu.Unlock()
	if starts != 0 {
		t.Fatalf("%d sign-ins were started", starts)
	}

	old := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		loginError(w, 404, proto.CodeNotFound, "no such API route")
	}))
	defer old.Close()
	caFile := filepath.Join(t.TempDir(), "old-ca.pem")
	mustWrite(t, caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: old.Certificate().Raw}))
	code, _, errs := runLoginCmd(loginTestDeps(file, map[string]string{"MINION_HUB_CA": caFile}), "login", "--server", old.URL)
	if code == 0 || !strings.Contains(errs, "must be updated") {
		t.Fatalf("old Hub: exit %d, %q", code, errs)
	}
}

// The commands exist.
func TestLoginCommandsExist(t *testing.T) {
	root := NewRoot()
	for _, name := range []string{"login", "logout"} {
		cmd, _, err := root.Find([]string{name})
		if err != nil || cmd == root || cmd.Name() != name {
			t.Errorf("command %s does not exist", name)
		}
	}
}

// The device label is the host name as one line of a key name.
func TestLoginDeviceLabel(t *testing.T) {
	long := strings.Repeat("\u00e9", 70)
	for host, want := range map[string]string{
		"laptop.example": "laptop.example", "  ": "minion", "a\tb\nc": "a b c", long: strings.Repeat("\u00e9", 32),
	} {
		got := deviceLabel(func() (string, error) { return host, nil })
		if got != want || len(got) > ops.MaxAPIKeyNameLen || proto.SafeText(got, ops.MaxAPIKeyNameLen) != got {
			t.Errorf("deviceLabel(%q) = %q, want %q", host, got, want)
		}
	}
	if got := deviceLabel(func() (string, error) { return "", errors.New("no name") }); got != "minion" {
		t.Errorf("deviceLabel without a host name = %q", got)
	}
}
