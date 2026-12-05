package web

// Tests of the part of Worker self-registration on the Identity & sign-in
// page (epic E2, W7; D13, P7, P20).

import (
	"html"
	"net/url"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// regSettings are the Hub settings of the settings list, with those of
// self-registration.
func regSettings() ops.SettingsListResult {
	return ops.SettingsListResult{Settings: []ops.SettingInfo{
		{Key: "public_url", Env: "MINION_PUBLIC_URL", Source: ops.SettingSourceDefault},
		{Key: config.KeyRegistrationPendingDays, Env: "MINION_REGISTRATION_PENDING_DAYS", Help: "Days a Worker registration request waits for approval",
			Value: "7", Source: ops.SettingSourceDefault, Revision: "r1"},
		{Key: config.KeyRegistrationMaxOpenPerIdentity, Env: "MINION_REGISTRATION_MAX_OPEN_PER_IDENTITY", Help: "Open Worker registration requests",
			Value: "5", Source: ops.SettingSourceEnv, ReadOnly: true},
		{Key: config.KeyRegistrationLocalAccounts, Env: "MINION_REGISTRATION_LOCAL_ACCOUNTS", Help: "Let a local Hub account register a Worker",
			Value: "false", Choices: []string{"true", "false"}, Source: ops.SettingSourceDefault},
	}}
}

// The Identity & sign-in page has the part of self-registration while the
// Hub serves the registration requests (W7), and the Hub takes the
// registration domains there only once the build switch of epic E2 is on: per provider the domains
// allowed to register Workers and whether it announces device login; the
// days a request waits and the open requests per identity, and the local
// accounts only on a Hub without an enabled provider.
func TestRegistrationsMenuSignInSettings(t *testing.T) {
	DefaultRegistry.mu.Lock()
	served := DefaultRegistry.hasPattern("POST " + pathAdminOIDC + "/providers/{id}/registration")
	DefaultRegistry.mu.Unlock()
	if served != proto.RegisterEnabled {
		t.Errorf("switch %v: the registration domains are taken: %v", proto.RegisterEnabled, served)
	}

	reg := NewRegistry()
	must(reg.RegisterPage(Page{Pattern: pathAdminOIDC, Title: "Identity & sign-in", Template: "oidc.html", Data: adminPageData(oidcData),
		Roles: []authz.Role{authz.RoleAdmin}}))
	must(reg.RegisterRoute(Route{Pattern: "POST " + pathAdminSettingsSection, Handler: adminRoute(handleSettingsSection)}))
	registerOIDCRegistration(reg)
	srv := newServer(t, reg)
	policies := ops.OIDCRegistrationPolicyListResult{Policies: []ops.OIDCRegistrationPolicyInfo{
		{ProviderID: "default", Domains: []string{"example.com", "example.org"}, DeviceLogin: true},
	}}
	f := newFakeOps().reply(ops.OpOIDCProviderList, sampleOIDC(false)).reply(ops.OpOIDCRegistrationPolicyList, policies).
		reply(ops.OpSettingsList, regSettings()).reply(ops.OpOIDCRegistrationPolicySet, delivered).reply(ops.OpSettingsSet, delivered)
	connect(t, f)

	// Without the registrations the page has no such part.
	body := mainOf(t, get(t, srv, pathAdminOIDC, "X-Test-Session", adminHeader).Body.String())
	mustNotHave(t, body, "Worker self-registration", "registration-domains")
	if len(f.called(ops.OpOIDCRegistrationPolicyList)) != 0 {
		t.Error("the policy was listed without the registrations")
	}

	t.Cleanup(SetRegistrationPages(&RegistrationPages{Requests: &fakeRegRequests{}}))
	body = mainOf(t, get(t, srv, pathAdminOIDC, "X-Test-Session", adminHeader).Body.String())
	def := between(t, body, `aria-labelledby="p-default"`, `</section>`)
	mustHave(t, def, `<textarea id="default-registration-domains" name="domains" rows="3" spellcheck="false" aria-describedby="default-registration-help">example.com`+"\n"+`example.org</textarea>`,
		`hx-post="/admin/oidc/providers/default/registration"`, "Device login: announced by this provider",
		"allows the device grant for the Hub's application; otherwise the person signs in on the Hub page")
	lab := between(t, body, `aria-labelledby="p-lab"`, `</section>`)
	mustHave(t, lab, `aria-describedby="lab-registration-help"></textarea>`, "Device login: not announced by this provider")
	settings := between(t, body, "data-registration-settings", `</section>`)
	mustHave(t, settings, `hx-post="/admin/settings-section"`, `name="section" value="Worker self-registration"`,
		`id="reg-set-registration_pending_days" name="v.registration_pending_days" value="7"`, `name="rev.registration_pending_days" value="r1"`,
		`id="reg-set-registration_max_open_per_identity" value="5" disabled`, html.EscapeString(EnvLockedText))
	mustNotHave(t, settings, config.KeyRegistrationLocalAccounts, `name="v.registration_max_open_per_identity"`, "public_url")

	// On a Hub without an enabled provider local accounts may register.
	off := sampleOIDC(false)
	for i := range off.Providers {
		off.Providers[i].Enabled = false
	}
	f.reply(ops.OpOIDCProviderList, off)
	settings = between(t, get(t, srv, pathAdminOIDC, "X-Test-Session", adminHeader).Body.String(), "data-registration-settings", `</section>`)
	mustHave(t, settings, `<select id="reg-set-registration_local_accounts" name="v.registration_local_accounts">`)

	// The domains are one per line; an empty field turns registration off.
	rec := post(t, srv, pathAdminOIDC+"/providers/lab/registration", adminHeader, url.Values{"domains": {" example.com \r\n\r\nexample.net\n"}})
	if rec.Header().Get("HX-Refresh") != "true" {
		t.Fatalf("save domains = %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	post(t, srv, pathAdminOIDC+"/providers/lab/registration", adminHeader, url.Values{"domains": {""}})
	calls := f.called(ops.OpOIDCRegistrationPolicySet)
	if len(calls) != 2 || calls[0].Args["provider_id"] != "lab" || calls[0].Args["request_id"] == nil {
		t.Fatalf("set calls = %+v", calls)
	}
	if d, _ := calls[0].Args["domains"].([]any); len(d) != 2 || d[0] != "example.com" || d[1] != "example.net" {
		t.Errorf("domains = %v", calls[0].Args["domains"])
	}
	if d, ok := calls[1].Args["domains"].([]any); !ok || len(d) != 0 {
		t.Errorf("empty domains = %v", calls[1].Args["domains"])
	}
	if rec := post(t, srv, pathAdminOIDC+"/providers/lab/registration", userHeader, url.Values{"domains": {"example.com"}}); len(f.called(ops.OpOIDCRegistrationPolicySet)) != 2 {
		t.Errorf("a user saved domains: %d", rec.Code)
	}

	// The settings are saved as one section.
	post(t, srv, pathAdminSettingsSection, adminHeader, url.Values{"section": {"Worker self-registration"},
		"v." + config.KeyRegistrationPendingDays: {"14"}, "rev." + config.KeyRegistrationPendingDays: {"r1"}})
	set := f.called(ops.OpSettingsSet)
	if len(set) != 1 {
		t.Fatalf("settings_set calls = %+v", set)
	}
	changes, _ := set[0].Args["changes"].([]any)
	if len(changes) != 1 {
		t.Fatalf("changes = %v", set[0].Args)
	}
	if c, _ := changes[0].(map[string]any); c["key"] != config.KeyRegistrationPendingDays || c["value"] != "14" || c["revision"] != "r1" {
		t.Errorf("change = %v", changes[0])
	}
}
