package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/hubid/hubidtest"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/testutil/hubstore"
)

// TestRegistrationModuleServesSelfRegistration starts the Hub from its own
// modules: the registration requests and the registration policy are
// served, the list of the provider of the settings comes from
// MINION_OIDC_REGISTRATION_DOMAINS and cannot be changed on the panel, the
// list of a provider that is not configured is refused, a stored list is
// audited, and the menu "Registration requests" is served.
func TestRegistrationModuleServesSelfRegistration(t *testing.T) {
	const adminPW = "registration-module-pw-1"
	t.Setenv("MINION_ADMIN_USERNAME", "root")
	t.Setenv("MINION_ADMIN_PASSWORD", adminPW)
	t.Setenv("MINION_OIDC_ISSUER", "https://idp.example")
	t.Setenv("MINION_OIDC_CLIENT_ID", "minion-hub")
	t.Setenv("MINION_OIDC_REGISTRATION_DOMAINS", "Example.com")
	t.Setenv("MINION_OIDC_TIMEOUT", "1s") // the providers cannot be reached
	data := hubstore.Dir(t)
	hubidtest.Provision(t, data)
	h := startHub(t, &Config{DataDir: data}, DefaultRegistry.Clone())
	hc := newHubClient(t, h, "https")
	code, body, csrf := hc.login("root", adminPW)
	if code != 200 || csrf == "" {
		t.Fatalf("login = %d %s", code, body)
	}
	hdr := map[string]string{session.CSRFHeader: csrf}
	errCode := func(body string) proto.Code {
		var env struct {
			Error struct {
				Code proto.Code `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal([]byte(body), &env)
		return env.Error.Code
	}

	code, body, _ = hc.do("POST", "/api/v1/ops/registration_request_list", map[string]string{}, hdr)
	var list ops.RegistrationRequestListResult
	if code != 200 || json.Unmarshal([]byte(body), &list) != nil || len(list.Requests) != 0 {
		t.Errorf("registration_request_list = %d %s", code, body)
	}

	code, body, _ = hc.do("POST", "/api/v1/ops/oidc_registration_policy_list", map[string]string{}, hdr)
	var pol ops.OIDCRegistrationPolicyListResult
	if code != 200 || json.Unmarshal([]byte(body), &pol) != nil || len(pol.Policies) != 1 || pol.Policies[0].ProviderID != "default" ||
		strings.Join(pol.Policies[0].Domains, ",") != "example.com" || pol.Policies[0].DeviceLogin {
		t.Errorf("oidc_registration_policy_list = %d %s", code, body)
	}
	set := func(provider string, domains ...string) (int, string) {
		code, body, _ := hc.do("POST", "/api/v1/ops/oidc_registration_policy_set",
			map[string]any{"request_id": ops.NewUUIDv7(), "provider_id": provider, "domains": domains}, hdr)
		return code, body
	}
	if _, body := set("default", "other.example"); errCode(body) != proto.CodeConflict || !strings.Contains(body, "MINION_OIDC_REGISTRATION_DOMAINS") {
		t.Errorf("the list of the provider of the settings = %s", body)
	}
	if _, body := set("corp", "example.com"); errCode(body) != proto.CodeNotFound {
		t.Errorf("the list of a provider that is not configured = %s", body)
	}

	// A panel provider: its stored list, with its audit row.
	code, body, _ = hc.do("POST", "/api/v1/ops/oidc_provider_set", map[string]any{"request_id": ops.NewUUIDv7(), "id": "corp", "name": "Corp",
		"issuer": "https://corp.example", "client_id": "minion-hub", "enabled": true}, hdr)
	if code != 200 {
		t.Fatalf("oidc_provider_set = %d %s", code, body)
	}
	if code, body := set("corp", "Corp.example", "@example.org"); code != 200 {
		t.Fatalf("oidc_registration_policy_set = %d %s", code, body)
	}
	_, body, _ = hc.do("POST", "/api/v1/ops/oidc_registration_policy_list", map[string]string{}, hdr)
	if !strings.Contains(body, `{"provider_id":"corp","domains":["corp.example","example.org"]}`) {
		t.Errorf("the stored list = %s", body)
	}
	_, body, _ = hc.do("POST", "/api/v1/ops/audit_list", map[string]any{"action": AuditActionRegistrationPolicySet}, hdr)
	if !strings.Contains(body, `"target":"corp"`) {
		t.Errorf("audit = %s", body)
	}

	if code, body, _ := hc.do("GET", "/registrations", nil, nil); code != 200 || !strings.Contains(body, "Registration requests") {
		t.Errorf("GET /registrations = %d", code)
	}

	// The settings take a whole number from 1: another value is refused
	// when it is saved, not when a Worker registers.
	for _, key := range []string{"registration_pending_days", "registration_max_open_per_identity"} {
		code, body, _ := hc.do("POST", "/api/v1/ops/settings_set", map[string]any{"request_id": ops.NewUUIDv7(), "key": key, "value": "0"}, hdr)
		if code == 200 || errCode(body) != proto.CodeInvalidArgument {
			t.Errorf("settings_set %s=0 = %d %s", key, code, body)
		}
		if code, body, _ := hc.do("POST", "/api/v1/ops/settings_set", map[string]any{"request_id": ops.NewUUIDv7(), "key": key, "value": "30"}, hdr); code != 200 {
			t.Errorf("settings_set %s=30 = %d %s", key, code, body)
		}
	}
}
