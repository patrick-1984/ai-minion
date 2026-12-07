package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/oidc"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/testutil/hubstore"
)

// The Hub serves the CLI sign-in endpoints.
func TestCLISignInServed(t *testing.T) {
	t.Setenv("MINION_ADMIN_USERNAME", "root")
	t.Setenv("MINION_ADMIN_PASSWORD", "cli-switch-pw-1")
	h := startHub(t, &Config{DataDir: hubstore.Dir(t)}, DefaultRegistry.Clone())
	hc := newHubClient(t, h, "https")
	code, body, _ := hc.do("POST", api.CLISignInStartPath, map[string]string{"device_label": "laptop"}, nil)
	if code != http.StatusOK {
		t.Fatalf("start = %d %s", code, body)
	}
}

// TestCLISignInHub signs command lines in on a Hub with local accounts and
// no identity provider (Worker registration is off): the Hub page method,
// the login key that works with the REST API, is listed with its device
// label and no expiry, a second sign-in with the same label that leaves the
// first key valid, a key that revokes itself and no other, and an admin's
// revoke that ends a key.
func TestCLISignInHub(t *testing.T) {
	const adminPW = "cli-sign-in-pw-1"
	t.Setenv("MINION_ADMIN_USERNAME", "root")
	t.Setenv("MINION_ADMIN_PASSWORD", adminPW)
	var (
		svc *api.CLISignIns
		st  *store.Store
	)
	reg := DefaultRegistry.Clone()
	// The module of the CLI sign-in is replaced by one that keeps its
	// service for the test.
	delete(reg.modules, "auth_cli")
	if err := reg.Register("auth_cli_on", authCLIModuleOrder, func(_ context.Context, env *Env) error {
		var err error
		if st, err = Require[*store.Store](env); err != nil {
			return err
		}
		svc, err = startAuthCLI(env)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	h := startHub(t, &Config{DataDir: hubstore.Dir(t)}, reg)
	hc := newHubClient(t, h, "https")
	code, body, csrf := hc.login("root", adminPW)
	if code != 200 || csrf == "" {
		t.Fatalf("login = %d %s", code, body)
	}
	root, err := st.UserByIdentifier(context.Background(), "root")
	if err != nil {
		t.Fatal(err)
	}
	confirmer := httptest.NewRequest(http.MethodPost, "/login/cli/x/confirm", nil)

	signIn := func(label string) string {
		t.Helper()
		var start api.CLISignInStartResult
		code, body, _ := hc.do("POST", api.CLISignInStartPath, map[string]string{"device_label": label}, nil)
		if code != 200 || json.Unmarshal([]byte(body), &start) != nil || start.SignIn == nil || start.SignIn.Method != api.CLISignInPage ||
			!strings.HasSuffix(start.SignIn.URL, api.CLILoginPagePath(start.ID)) {
			t.Fatalf("start = %d %s", code, body)
		}
		if err := svc.Confirm(confirmer, start.ID, start.SignIn.Code,
			api.CLIUser{ID: root.ID, Username: root.Username, CredentialVersion: root.CredentialVersion}); err != nil {
			t.Fatal(err)
		}
		var poll api.CLISignInPollResult
		code, body, _ = hc.do("POST", api.CLISignInPollPath, map[string]string{"id": start.ID, "secret": start.Secret}, nil)
		if code != 200 || json.Unmarshal([]byte(body), &poll) != nil || poll.State != api.CLISignInSignedIn || poll.Username != "root" {
			t.Fatalf("poll = %d %s", code, body)
		}
		return poll.Key
	}
	bearer := func(key string) map[string]string { return map[string]string{"Authorization": "Bearer " + key} }
	works := func(key string) bool {
		code, _, _ := hc.do("POST", "/api/v1/ops/workers_list", map[string]any{}, bearer(key))
		return code == http.StatusOK
	}

	first, second := signIn("laptop"), signIn("laptop")
	if first == second || !works(first) || !works(second) {
		t.Fatal("two sign-ins with one device label did not give two working keys")
	}
	hdr := map[string]string{session.CSRFHeader: csrf}
	var list ops.APIKeyListResult
	code, body, _ = hc.do("POST", "/api/v1/ops/apikey_list", map[string]any{}, hdr)
	if code != 200 || json.Unmarshal([]byte(body), &list) != nil || len(list.Keys) != 2 {
		t.Fatalf("apikey_list = %d %s", code, body)
	}
	for _, k := range list.Keys {
		if k.Origin != ops.APIKeyOriginLogin || k.DeviceLabel != "laptop" || k.ExpiresAt != nil {
			t.Errorf("listed login key = %+v", k)
		}
	}
	firstID, secondID := list.Keys[1].ID, list.Keys[0].ID // newest first

	revoke := func(id string, headers map[string]string) int {
		code, _, _ := hc.do("POST", "/api/v1/ops/apikey_revoke", map[string]any{"request_id": ops.NewUUIDv7(), "id": id}, headers)
		return code
	}
	if code := revoke(secondID, bearer(first)); code == http.StatusOK || !works(second) {
		t.Fatalf("a login key revoked another key: %d", code)
	}
	if code := revoke(firstID, bearer(first)); code != http.StatusOK || works(first) || !works(second) {
		t.Fatalf("a login key revoking itself = %d", code)
	}
	if code := revoke(secondID, hdr); code != http.StatusOK || works(second) {
		t.Fatalf("the admin's revoke = %d", code)
	}
}

// The CLI sign-in offers the identity providers of the browser login,
// whatever their Worker-registration domains.
func TestCLISignInProvidersIgnoreRegistration(t *testing.T) {
	hub := cliSignInHub{oidc: &oidc.Service{Configs: fixedOIDCConfigs{
		{ID: oidc.DefaultProviderID, Name: "IdP", Issuer: "https://idp.example", ClientID: "minion-hub"},
		{ID: "off", Name: "Off", Issuer: "https://off.example", ClientID: "minion-hub", Disabled: true},
		{ID: "broken", Name: "Broken", Issuer: "not a url", ClientID: "minion-hub"},
	}}}
	got, err := hub.Providers(context.Background())
	if err != nil || len(got) != 1 || got[0] != (api.CLISignInProvider{ID: oidc.DefaultProviderID, Name: "IdP"}) {
		t.Fatalf("providers = %+v, %v", got, err)
	}
}

// A device sign-in of an account that has to change its password first is
// refused: the browser would send it to the password change before it could
// confirm anything (v0.33.1, e4 followups 8).
func TestCLISignInDeviceLoginNeedsPasswordChange(t *testing.T) {
	u := store.UserRow{ID: "u1", Username: "alice", CredentialVersion: 3, MustChangePassword: true}
	_, err := deviceLoginUser(u)
	var refused *api.CLISignInRefusedError
	if !errors.As(err, &refused) || refused.Reason != api.CLIRefusedFailed || !strings.Contains(refused.Message, "change its password") {
		t.Fatalf("an account that must change its password: %v", err)
	}
	u.MustChangePassword = false
	got, err := deviceLoginUser(u)
	if err != nil || got != (api.CLIUser{ID: "u1", Username: "alice", CredentialVersion: 3}) {
		t.Fatalf("an ordinary account = %+v, %v", got, err)
	}
}
