package ops

import (
	"encoding/json"
	"reflect"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Names of the registration policy operations (epic E2, C1): which e-mail
// domains may register Workers through an OIDC provider.
const (
	OpOIDCRegistrationPolicyList = "oidc_registration_policy_list"
	OpOIDCRegistrationPolicySet  = "oidc_registration_policy_set"
)

// OIDCRegistrationPolicyInfo is the registration policy of one provider: the
// e-mail domains whose addresses, verified by the provider, may register a
// Worker. An empty list turns self-registration through the provider off.
type OIDCRegistrationPolicyInfo struct {
	ProviderID string   `json:"provider_id"`
	Domains    []string `json:"domains"`
	// DeviceLogin is true when the provider announces device login: its
	// discovery document names a device authorization endpoint. A Worker
	// then signs in at the provider's device page, provided the provider
	// allows the device grant for the Hub's application; otherwise, and
	// without the endpoint, the person signs in on the Hub page.
	DeviceLogin bool `json:"device_login,omitempty"`
}

// OIDCRegistrationPolicyListArgs are the arguments of
// oidc_registration_policy_list (none).
type OIDCRegistrationPolicyListArgs struct{}

// OIDCRegistrationPolicyListResult is the result of
// oidc_registration_policy_list. A provider without an entry allows nothing.
type OIDCRegistrationPolicyListResult struct {
	Policies []OIDCRegistrationPolicyInfo `json:"policies"`
}

// MarshalJSON writes policies and domains as empty arrays instead of null.
func (r OIDCRegistrationPolicyListResult) MarshalJSON() ([]byte, error) {
	type plain OIDCRegistrationPolicyListResult
	if r.Policies == nil {
		r.Policies = []OIDCRegistrationPolicyInfo{}
	}
	for i := range r.Policies {
		if r.Policies[i].Domains == nil {
			r.Policies[i].Domains = []string{}
		}
	}
	return json.Marshal(plain(r))
}

// OIDCRegistrationPolicySetArgs are the arguments of
// oidc_registration_policy_set. It replaces the whole list of the provider;
// an empty list turns self-registration through it off.
type OIDCRegistrationPolicySetArgs struct {
	WriteArgs
	ProviderID string   `json:"provider_id"`
	Domains    []string `json:"domains"`
}

// Validate checks the request id, the provider id and the domains, with the
// rules of the linking allow-list.
func (a OIDCRegistrationPolicySetArgs) Validate() error {
	if err := a.WriteArgs.Validate(); err != nil {
		return err
	}
	if !oidcProviderID.MatchString(a.ProviderID) {
		return invalid("provider_id", "must be a provider id")
	}
	if len(a.Domains) > MaxLinkDomains {
		return invalid("domains", "must have at most %d entries", MaxLinkDomains)
	}
	for _, d := range a.Domains {
		if err := ValidateLinkDomain("domains", d); err != nil {
			return err
		}
	}
	return nil
}

// RegistrationPolicyOps returns the declarations of
// oidc_registration_policy_list and oidc_registration_policy_set. They are
// for admins: the accepted action is manage, as for the linking policy.
func RegistrationPolicyOps() []Op {
	manage := MustActionSet(ActionManage)
	return []Op{
		{
			Name: OpOIDCRegistrationPolicyList, Summary: "List the e-mail domains that may register Workers through each OIDC provider.",
			Scope: ScopeHub, Actions: manage,
			Args: reflect.TypeFor[OIDCRegistrationPolicyListArgs](), Result: reflect.TypeFor[OIDCRegistrationPolicyListResult](),
		},
		{
			Name: OpOIDCRegistrationPolicySet, Summary: "Set the e-mail domains that may register Workers through an OIDC provider; an empty list turns self-registration through it off.",
			Scope: ScopeHub, Actions: manage, Write: true,
			Guards: []Guard{guardOIDCProviderExists},
			Args:   reflect.TypeFor[OIDCRegistrationPolicySetArgs](), Result: reflect.TypeFor[WriteResult](),
		},
	}
}

func init() {
	if !proto.RegisterEnabled {
		return
	}
	for _, op := range RegistrationPolicyOps() {
		Register(op)
	}
}
