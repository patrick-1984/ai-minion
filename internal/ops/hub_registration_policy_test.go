package ops

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// TestRegistrationStorePolicyOps: the registration policy operations of the
// table of 5.5 are for admins (manage) and have only KEEP guards.
func TestRegistrationStorePolicyOps(t *testing.T) {
	r := NewRegistry()
	for _, op := range RegistrationPolicyOps() {
		r.Register(op)
	}
	want := map[string]struct {
		args, result reflect.Type
		write        bool
	}{
		OpOIDCRegistrationPolicyList: {reflect.TypeFor[OIDCRegistrationPolicyListArgs](), reflect.TypeFor[OIDCRegistrationPolicyListResult](), false},
		OpOIDCRegistrationPolicySet:  {reflect.TypeFor[OIDCRegistrationPolicySetArgs](), reflect.TypeFor[WriteResult](), true},
	}
	all := r.All()
	if len(all) != len(want) {
		t.Fatalf("ops = %d", len(all))
	}
	for _, op := range all {
		w, ok := want[op.Name]
		if !ok {
			t.Errorf("unexpected op %s", op.Name)
			continue
		}
		if op.Scope != ScopeHub || op.Actions.String() != "manage" || op.Write != w.write || op.Args != w.args ||
			op.Result != w.result || op.Summary == "" {
			t.Errorf("%s = %+v", op.Name, op)
		}
		for _, g := range op.Guards {
			if g.Class != GuardKeep {
				t.Errorf("%s: guard %s is %s", op.Name, g.Name, g.Class)
			}
		}
	}
}

// TestRegistrationStorePolicyOpsFollowTheBuildSwitch: the Default catalog
// holds the operations only while the build switch of epic E2 is on.
func TestRegistrationStorePolicyOpsFollowTheBuildSwitch(t *testing.T) {
	for _, name := range []string{OpOIDCRegistrationPolicyList, OpOIDCRegistrationPolicySet} {
		if _, ok := Lookup(name); ok != proto.RegisterEnabled {
			t.Errorf("switch %v: %s in the catalog %v", proto.RegisterEnabled, name, ok)
		}
	}
}

// TestRegistrationStorePolicyOpsDomainList: the domains follow the rules of
// the linking allow-list; an empty list is allowed (registration off).
func TestRegistrationStorePolicyOpsDomainList(t *testing.T) {
	w := WriteArgs{RequestID: rid}
	ok := func(domains ...string) OIDCRegistrationPolicySetArgs {
		return OIDCRegistrationPolicySetArgs{WriteArgs: w, ProviderID: "acme", Domains: domains}
	}
	for _, d := range []string{"example.com", "@Example.COM", "corp.example.co.uk", " example.com "} {
		if err := ok(d).Validate(); err != nil {
			t.Errorf("domain %q: %v", d, err)
		}
	}
	for _, d := range []string{"", "*.example.com", "user@example.com", "-a.example", "exa mple.com", strings.Repeat("a", 64) + ".example"} {
		invalidOn(t, ok(d).Validate(), "domains")
	}
	tooMany := make([]string, MaxLinkDomains+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("d%d.example", i)
	}
	invalidOn(t, ok(tooMany...).Validate(), "domains")
	invalidOn(t, OIDCRegistrationPolicySetArgs{ProviderID: "acme"}.Validate(), "request_id")
	invalidOn(t, OIDCRegistrationPolicySetArgs{WriteArgs: w, ProviderID: "Bad Id"}.Validate(), "provider_id")
	if err := ok().Validate(); err != nil {
		t.Errorf("empty list: %v", err)
	}
	b, err := json.Marshal(OIDCRegistrationPolicyListResult{Policies: []OIDCRegistrationPolicyInfo{{ProviderID: "acme"}}})
	if err != nil || string(b) != `{"policies":[{"provider_id":"acme","domains":[]}]}` {
		t.Errorf("list = %s, %v", b, err)
	}
	if b, err = json.Marshal(OIDCRegistrationPolicyListResult{}); err != nil || string(b) != `{"policies":[]}` {
		t.Errorf("empty list = %s, %v", b, err)
	}
}
