package web

// Administration pages, part 3: OIDC providers and their role rules (Story
// 6.8, R38, R42, R96, UX-DR8). The provider that the environment or the
// settings describe is shown read-only; panel providers can be edited. While
// TLS verification is off for an enabled provider, a warning that cannot be
// dismissed stays on the page.
//
// While the Hub serves the registration requests (epic E2, W7), the page also
// has the part of Worker self-registration: per provider the e-mail domains
// allowed to register Workers (empty: off; oidc_registration_policy_set) and
// one line that says whether the provider announces device login; and the
// Hub settings of self-registration, saved as one section through
// settings_set (the days a request waits, the open requests per identity and,
// on a Hub without an enabled provider, whether local accounts may register).

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// OIDCLockedText is the text of a provider that the environment or the
// settings page own; it is the message of the API conflict (R72).
const OIDCLockedText = "set by environment variable or the settings page"

// InsecureTLSWarning is the permanent warning of the page.
const InsecureTLSWarning = "TLS certificate verification is switched off for an OIDC provider. " +
	"Anyone who can intercept the connection to the identity provider can forge sign-ins, including admin sign-ins. " +
	"Use a CA file instead and turn this off."

// OIDCPage is what oidc.html sees as .Data.
type OIDCPage struct {
	Providers []OIDCRow
	// InsecureTLS is true while an enabled provider skips TLS verification.
	InsecureTLS bool
	// InsecureTLSWarning is the text of the permanent warning.
	InsecureTLSWarning string
	// NewProvider holds the defaults of the "add a provider" form.
	NewProvider OIDCRow
	// Registration is the part of Worker self-registration; nil while the
	// Hub serves no registration requests.
	Registration *OIDCRegistration
}

// OIDCRegistration is the part of the page about Worker self-registration.
type OIDCRegistration struct {
	// Settings are the Hub settings of self-registration: the days a request
	// waits (D13), the open requests per identity (P7) and, on a Hub without
	// an enabled OIDC provider, whether local accounts may register (P20).
	Settings []SettingRow
}

// OIDCRow is one provider as the page shows it.
type OIDCRow struct {
	ops.OIDCProviderInfo
	// AdminLines and UserLines are the role rule values, one per line, for the
	// textareas.
	AdminLines string
	UserLines  string
	// Editable is false for the provider of the environment or the settings.
	Editable bool
	// LockedText is why the provider is read-only.
	LockedText string
	// Prefix makes the ids of the form fields unique on the page.
	Prefix string
	// RegistrationDomains are the e-mail domains that may register Workers
	// through the provider, one per line (empty: none), and DeviceLogin
	// tells whether the provider announces device login; the page shows
	// them with its Registration part.
	RegistrationDomains string
	DeviceLogin         bool
}

func oidcRows(res ops.OIDCProviderListResult) OIDCPage {
	page := OIDCPage{InsecureTLS: res.InsecureTLS, InsecureTLSWarning: InsecureTLSWarning,
		NewProvider: OIDCRow{Editable: true, Prefix: "new", OIDCProviderInfo: ops.OIDCProviderInfo{Enabled: true}}}
	for _, p := range res.Providers {
		row := OIDCRow{
			OIDCProviderInfo: p,
			AdminLines:       strings.Join(p.AdminValues, "\n"),
			UserLines:        strings.Join(p.UserValues, "\n"),
			Editable:         !p.ReadOnly,
			Prefix:           "p-" + p.ID,
		}
		if p.ReadOnly {
			row.LockedText = OIDCLockedText
		}
		page.Providers = append(page.Providers, row)
		if p.TLSInsecureSkipVerify && p.Enabled {
			page.InsecureTLS = true
		}
	}
	return page
}

func oidcData(r *http.Request, c OpCaller) (any, error) {
	var res ops.OIDCProviderListResult
	if err := c.CallOp(r, ops.OpOIDCProviderList, ops.OIDCProviderListArgs{}, &res); err != nil {
		return nil, err
	}
	page := oidcRows(res)
	if registrationsConnected() {
		if err := oidcRegistration(r, c, &page); err != nil {
			return nil, err
		}
	}
	return page, nil
}

// oidcRegistration adds the part of Worker self-registration to page: the
// registration domains and the device login of each provider, and the Hub
// settings of self-registration.
func oidcRegistration(r *http.Request, c OpCaller, page *OIDCPage) error {
	var pol ops.OIDCRegistrationPolicyListResult
	if err := c.CallOp(r, ops.OpOIDCRegistrationPolicyList, ops.OIDCRegistrationPolicyListArgs{}, &pol); err != nil {
		return err
	}
	byID := map[string]ops.OIDCRegistrationPolicyInfo{}
	for _, p := range pol.Policies {
		byID[p.ProviderID] = p
	}
	enabled := false
	for i := range page.Providers {
		p := byID[page.Providers[i].ID]
		page.Providers[i].RegistrationDomains = strings.Join(p.Domains, "\n")
		page.Providers[i].DeviceLogin = p.DeviceLogin
		enabled = enabled || page.Providers[i].Enabled
	}
	var set ops.SettingsListResult
	if err := c.CallOp(r, ops.OpSettingsList, ops.SettingsListArgs{}, &set); err != nil {
		return err
	}
	keys := []string{config.KeyRegistrationPendingDays, config.KeyRegistrationMaxOpenPerIdentity}
	if !enabled {
		keys = append(keys, config.KeyRegistrationLocalAccounts)
	}
	rows := settingRows(set.Settings)
	reg := &OIDCRegistration{}
	for _, k := range keys {
		for _, row := range rows {
			if row.Key == k {
				reg.Settings = append(reg.Settings, row)
			}
		}
	}
	page.Registration = reg
	return nil
}

// handleOIDCRegistrationDomains replaces the e-mail domains that may register
// Workers through a provider, one per line; an empty field turns
// self-registration through it off.
func handleOIDCRegistrationDomains(w http.ResponseWriter, r *http.Request, c OpCaller) {
	id := r.PathValue("id")
	args := ops.OIDCRegistrationPolicySetArgs{WriteArgs: newWriteArgs(), ProviderID: id, Domains: formLines(r.PostFormValue("domains"))}
	writeOp(w, r, c, ops.OpOIDCRegistrationPolicySet, args, "The registration domains of "+id+" are saved.")
}

// registerOIDCRegistration adds the post of the registration domains to reg.
func registerOIDCRegistration(reg *Registry) {
	must(reg.RegisterRoute(Route{Pattern: "POST " + pathAdminOIDC + "/providers/{id}/registration", Handler: adminRoute(handleOIDCRegistrationDomains)}))
}

// formLines splits a textarea into its non-empty trimmed lines.
func formLines(s string) []string {
	out := []string{}
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// handleOIDCSave creates or replaces a panel provider. An empty client secret
// keeps the stored one. The form always shows the "enabled" and the insecure-TLS
// checkboxes, so an absent field means unchecked.
func handleOIDCSave(w http.ResponseWriter, r *http.Request, c OpCaller) {
	enabled := r.PostFormValue("enabled") != ""
	id := strings.TrimSpace(r.PostFormValue("id"))
	args := ops.OIDCProviderSetArgs{
		WriteArgs:             newWriteArgs(),
		ID:                    id,
		Name:                  strings.TrimSpace(r.PostFormValue("name")),
		Issuer:                strings.TrimSpace(r.PostFormValue("issuer")),
		ClientID:              strings.TrimSpace(r.PostFormValue("client_id")),
		ClientSecret:          r.PostFormValue("client_secret"),
		RoleClaim:             strings.TrimSpace(r.PostFormValue("role_claim")),
		Scopes:                strings.TrimSpace(r.PostFormValue("scopes")),
		CAFile:                strings.TrimSpace(r.PostFormValue("ca_file")),
		TLSInsecureSkipVerify: r.PostFormValue("tls_insecure_skip_verify") != "",
		Enabled:               &enabled,
	}
	writeOp(w, r, c, ops.OpOIDCProviderSet, args, "The provider "+id+" is saved.")
}

func handleOIDCDelete(w http.ResponseWriter, r *http.Request, c OpCaller) {
	id := r.PathValue("id")
	args := ops.OIDCProviderSetArgs{WriteArgs: newWriteArgs(), ID: id, Delete: true}
	writeOp(w, r, c, ops.OpOIDCProviderSet, args, "The provider "+id+" is deleted.")
}

// handleOIDCRoles replaces both role rules of a provider: the claim values
// that give the admin role and the ones that give the user role. Both rules are
// validated with the operation's own checks before the first one is written,
// so a bad value in the second field cannot leave the first one changed. If a
// write still fails after the first one was applied, the message says so.
func handleOIDCRoles(w http.ResponseWriter, r *http.Request, c OpCaller) {
	id := r.PathValue("id")
	var calls []ops.RoleRuleSetArgs
	for _, rule := range []struct{ role, field string }{
		{ops.RoleAdmin, "admin_values"}, {ops.RoleUser, "user_values"},
	} {
		args := ops.RoleRuleSetArgs{WriteArgs: newWriteArgs(), ProviderID: id, Role: rule.role, Values: formLines(r.PostFormValue(rule.field))}
		if err := args.Validate(); err != nil {
			writeResultError(w, fmt.Sprintf("Nothing was saved. The %s values are not valid: at most %d lines, each at most %d bytes of plain text.",
				rule.role, ops.MaxRoleRuleValues, ops.MaxRoleRuleValueLen))
			return
		}
		calls = append(calls, args)
	}
	var last ops.WriteResult
	for i, args := range calls {
		var res ops.WriteResult
		if err := c.CallOp(r, ops.OpRoleRuleSet, args, &res); err != nil {
			text := failureText(err)
			if i > 0 {
				text = "The " + calls[0].Role + " rule is saved, but the " + args.Role + " rule is not: " + text
			}
			writeResultError(w, text)
			return
		}
		last.Warnings = append(last.Warnings, res.Warnings...)
	}
	done(w, r, "The role rules of "+id+" are saved.", last)
}

func init() {
	RegisterPage(Page{Pattern: pathAdminOIDC, Title: "Identity & sign-in", Template: "oidc.html", Data: adminPageData(oidcData)})
	RegisterNav(NavItem{Label: "Identity & sign-in", Path: pathAdminOIDC, Order: adminNavOrder + 20, Roles: []authz.Role{authz.RoleAdmin}, Group: NavGroupAdmin, Icon: "i-shield"})
	for _, rt := range []struct {
		pattern string
		fn      func(http.ResponseWriter, *http.Request, OpCaller)
	}{
		{"POST " + pathAdminOIDC + "/providers", handleOIDCSave},
		{"POST " + pathAdminOIDC + "/providers/{id}/delete", handleOIDCDelete},
		{"POST " + pathAdminOIDC + "/providers/{id}/roles", handleOIDCRoles},
	} {
		RegisterRoute(Route{Pattern: rt.pattern, Handler: adminRoute(rt.fn)})
	}
	// Until the build switch of epic E2 is on, the Hub takes no registration
	// domains here.
	if proto.RegisterEnabled {
		registerOIDCRegistration(DefaultRegistry)
	}
}
