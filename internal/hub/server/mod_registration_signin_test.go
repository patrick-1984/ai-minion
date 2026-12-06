package server

import (
	"context"
	"errors"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/oidc"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

type fixedOIDCConfigs []oidc.Config

func (f fixedOIDCConfigs) OIDCProviders(context.Context) ([]oidc.Config, error) { return f, nil }

// A sign-in is filed with the domains of its provider only while the
// provider is enabled with the issuer and the client that verified the
// identity: a provider replaced under the same id during the sign-in gives
// no domains.
func TestRegistrationSignInDomainsNeedTheVerifyingProvider(t *testing.T) {
	used := oidc.Config{ID: oidc.DefaultProviderID, Name: "IdP", Issuer: "https://idp.example", ClientID: "minion-hub"}
	settings := func() (config.HubRegistration, error) {
		return config.HubRegistration{DefaultProviderDomainsSet: true, DefaultProviderDomains: []string{"example.com"}}, nil
	}
	for _, tc := range []struct {
		name string
		now  oidc.Config
		want int
	}{
		{"same provider", used, 1},
		{"other issuer", oidc.Config{ID: used.ID, Name: used.Name, Issuer: "https://other.example", ClientID: used.ClientID}, 0},
		{"other client", oidc.Config{ID: used.ID, Name: used.Name, Issuer: used.Issuer, ClientID: "other"}, 0},
		{"turned off", oidc.Config{ID: used.ID, Name: used.Name, Issuer: used.Issuer, ClientID: used.ClientID, Disabled: true}, 0},
		{"other CA file", oidc.Config{ID: used.ID, Name: used.Name, Issuer: used.Issuer, ClientID: used.ClientID, CAFile: "/etc/ca.pem"}, 0},
		{"TLS check off", oidc.Config{ID: used.ID, Name: used.Name, Issuer: used.Issuer, ClientID: used.ClientID, InsecureSkipVerify: true}, 0},
	} {
		pol := &registrationPolicy{oidc: &oidc.Service{Configs: fixedOIDCConfigs{tc.now}}, settings: settings}
		got, err := pol.signInDomains(context.Background(), used)
		if err != nil || len(got) != tc.want {
			t.Errorf("%s: domains = %v, %v; want %d", tc.name, got, err, tc.want)
		}
	}
}

// TestRegistrationRecheck: the check made while the request is filed refuses
// a domain no longer allowed and a provider changed since the sign-in.
func TestRegistrationRecheck(t *testing.T) {
	used := oidc.Config{ID: oidc.DefaultProviderID, Name: "IdP", Issuer: "https://idp.example", ClientID: "minion-hub"}
	domains := []string{"example.com"}
	pol := &registrationPolicy{oidc: &oidc.Service{Configs: fixedOIDCConfigs{used}}, settings: func() (config.HubRegistration, error) {
		return config.HubRegistration{DefaultProviderDomainsSet: true, DefaultProviderDomains: domains}, nil
	}}
	ctx := context.Background()
	if err := pol.recheck(used, "alice@example.com")(ctx); err != nil {
		t.Fatalf("allowed: %v", err)
	}
	var refused *workers.SignInRefusedError
	if err := pol.recheck(used, "alice@other.example")(ctx); !errors.As(err, &refused) || refused.Reason != proto.SignInRefusedDomain {
		t.Errorf("other domain: %v", err)
	}
	domains = nil
	if err := pol.recheck(used, "alice@example.com")(ctx); !errors.As(err, &refused) {
		t.Errorf("domain removed: %v", err)
	}
	domains = []string{"example.com"}
	insecure := used
	insecure.InsecureSkipVerify = true
	if err := pol.recheck(insecure, "alice@example.com")(ctx); !errors.As(err, &refused) {
		t.Errorf("provider changed: %v", err)
	}
}
