package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// The login file of `minion login` holds the Hub, the key id and the key,
// private to this user; a file that is missing means "not signed in", and
// one that cannot be used never shows its content.
func TestLoginFileIsPrivateAndChecked(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "minion", "login.json")
	if _, err := ReadLogin(path); !errors.Is(err, ErrNotSignedIn) {
		t.Fatalf("missing file: %v", err)
	}
	in := Login{HubURL: "HTTPS://hub.example:8443/minion/", KeyID: ops.NewUUIDv7(), Key: identity.NewAPIKey().String()}
	if err := WriteLogin(path, in); err != nil {
		t.Fatal(err)
	}
	if err := identity.CheckPrivate(path); err != nil {
		t.Fatalf("the login file is not private: %v", err)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %v, %v", fi.Mode(), err)
		}
	}
	got, err := ReadLogin(path)
	if err != nil || got.HubURL != "https://hub.example:8443/minion" || got.KeyID != in.KeyID || got.Key != in.Key {
		t.Fatalf("read = %v, %v", got, err)
	}
	for _, s := range []string{got.String(), got.GoString()} {
		if strings.Contains(s, in.Key) {
			t.Errorf("the printed sign-in holds the key: %s", s)
		}
	}
	if err := WriteLogin(path, Login{HubURL: "http://127.0.0.1:8080", KeyID: in.KeyID, Key: in.Key}); err == nil {
		t.Error("a sign-in over plain http was written")
	}

	bad := filepath.Join(dir, "bad.json")
	if err := identity.WritePrivate(bad, []byte(`{"hub_url":"https://hub.example","key_id":"x","key":"`+in.Key+`"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadLogin(bad); !errors.Is(err, ErrLoginFile) || strings.Contains(err.Error(), in.Key) {
		t.Fatalf("a file without a key id: %v", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadLogin(path); !errors.Is(err, ErrLoginFile) || strings.Contains(err.Error(), in.Key) {
			t.Fatalf("a login file others can read: %v", err)
		}
	}
	if err := RemoveLogin(path); err != nil {
		t.Fatal(err)
	}
	if err := RemoveLogin(path); err != nil {
		t.Fatalf("removing a missing login file: %v", err)
	}
}

// The client reads the login key from the login file for each call, and
// sends it only to the Hub of that sign-in.
func TestLoginKeyGoesOnlyToTheHubOfTheSignIn(t *testing.T) {
	var auth atomic.Value
	f := newHubFixture(t, func(_ *hubFixture, w http.ResponseWriter, r *http.Request) {
		auth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"workers":[]}`)
	})
	path := filepath.Join(t.TempDir(), "login.json")
	login := Login{HubURL: f.srv.URL, KeyID: ops.NewUUIDv7(), Key: identity.NewAPIKey().String()}
	if err := WriteLogin(path, login); err != nil {
		t.Fatal(err)
	}
	b, kind, err := Select(HubConfig{URL: f.srv.URL, LoginFile: path, CAFile: f.caFile}, nil)
	if err != nil || kind != KindHub {
		t.Fatalf("select = %v, %v", kind, err)
	}
	if _, err := b.Call(context.Background(), ops.OpWorkersList, nil); err != nil {
		t.Fatal(err)
	}
	if got := auth.Load(); got != "Bearer "+login.Key {
		t.Fatalf("Authorization = %v", got)
	}

	// A sign-in to another Hub since: its key never goes to this one.
	other := login
	other.HubURL, other.Key = "https://other.example", identity.NewAPIKey().String()
	if err := WriteLogin(path, other); err != nil {
		t.Fatal(err)
	}
	hits := f.hits.Load()
	if _, err := b.Call(context.Background(), ops.OpWorkersList, nil); !errors.Is(err, ErrLoginFile) || f.hits.Load() != hits {
		t.Fatalf("call after a sign-in to another Hub: %v (requests %d -> %d)", err, hits, f.hits.Load())
	}
	if _, err := NewHub(HubConfig{URL: f.srv.URL, LoginFile: path, CAFile: f.caFile}); !errors.Is(err, ErrLoginFile) {
		t.Fatalf("NewHub with the sign-in of another Hub: %v", err)
	}
}

// SignOut revokes the login key with the key itself, and PostAuth sends no
// key at all.
func TestLoginSignOutAndPostAuth(t *testing.T) {
	login := Login{KeyID: ops.NewUUIDv7(), Key: identity.NewAPIKey().String()}
	var revokeAuth, authAuth atomic.Value
	f := newHubFixture(t, func(_ *hubFixture, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/ops/apikey_revoke":
			revokeAuth.Store(r.Header.Get("Authorization"))
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), `"id":"`+login.KeyID+`"`) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":{"code":"invalid_argument","message":"wrong id"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"outcome":"delivered"}`)
		case "/api/v1/auth/cli/start":
			authAuth.Store(r.Header.Get("Authorization"))
			_, _ = io.WriteString(w, `{"state":"pending","id":"s1"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"no such API route"}}`)
		}
	})
	login.HubURL = f.srv.URL
	b, err := NewHubSignIn(HubConfig{URL: f.srv.URL, CAFile: f.caFile})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, err := b.Call(context.Background(), ops.OpWorkersList, nil); !errors.Is(err, ErrAPIKeyMissing) {
		t.Fatalf("a call of the sign-in backend: %v", err)
	}
	var res struct{ State, ID string }
	if err := b.PostAuth(context.Background(), "/api/v1/auth/cli/start", map[string]string{"device_label": "laptop"}, &res); err != nil ||
		res.State != "pending" || res.ID != "s1" {
		t.Fatalf("start = %+v, %v", res, err)
	}
	if got := authAuth.Load(); got != "" {
		t.Fatalf("PostAuth sent Authorization %q", got)
	}
	if err := b.PostAuth(context.Background(), "/api/v1/auth/cli/nothing", struct{}{}, &res); proto.CodeOf(err) != proto.CodeNotFound {
		t.Fatalf("unknown route: %v", err)
	}
	if err := b.SignOut(context.Background(), login, ops.NewUUIDv7()); err != nil {
		t.Fatal(err)
	}
	if got := revokeAuth.Load(); got != "Bearer "+login.Key {
		t.Fatalf("revoke Authorization = %v", got)
	}
	other := login
	other.HubURL = "https://other.example"
	if err := b.SignOut(context.Background(), other, ops.NewUUIDv7()); !errors.Is(err, ErrLoginFile) {
		t.Fatalf("sign-out of another Hub's sign-in: %v", err)
	}
}

// Without a Hub the local backend's failure says how to use one: once the
// build switch of `minion login` is on, by signing in first.
func TestLoginNoHubAdvice(t *testing.T) {
	if got := strings.Contains(UseHubAdvice(), "minion login"); got != proto.CLILoginEnabled {
		t.Fatalf("switch %v: advice %q", proto.CLILoginEnabled, UseHubAdvice())
	}
	err := hint(ErrWorkerNotRunning)
	if !errors.Is(err, ErrNoBackend) || !strings.Contains(err.Error(), UseHubAdvice()) {
		t.Fatalf("hint = %v", err)
	}
}
