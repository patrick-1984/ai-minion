package config

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestRegistrationStoreSettingsDeclared: the three Hub settings of
// self-registration with their defaults (D13, P7, P20); the domain list of
// the settings provider is read from the environment only.
func TestRegistrationStoreSettingsDeclared(t *testing.T) {
	for key, want := range map[string]struct{ env, def string }{
		KeyRegistrationPendingDays:        {"MINION_REGISTRATION_PENDING_DAYS", "7"},
		KeyRegistrationMaxOpenPerIdentity: {"MINION_REGISTRATION_MAX_OPEN_PER_IDENTITY", "5"},
		KeyRegistrationLocalAccounts:      {"MINION_REGISTRATION_LOCAL_ACCOUNTS", "false"},
	} {
		s, ok := Default.Lookup(key)
		if !ok {
			t.Errorf("setting %s not declared", key)
			continue
		}
		if s.Scope != ScopeHub || s.EnvName() != want.env || s.Default != want.def || s.Secret || s.Help == "" {
			t.Errorf("%s: %+v", key, s)
		}
	}
	for _, s := range Default.ForScope(ScopeHub) {
		if s.EnvName() == EnvOIDCRegistrationDomains {
			t.Errorf("%s is declared as %s", EnvOIDCRegistrationDomains, s.Key)
		}
	}
}

func TestRegistrationStoreSettingsDefaults(t *testing.T) {
	h, err := ResolveHubRegistration(hubEnv(map[string]string{}))
	if err != nil {
		t.Fatal(err)
	}
	if want := (HubRegistration{PendingDays: 7, MaxOpenPerIdentity: 5}); !reflect.DeepEqual(h, want) {
		t.Fatalf("got %+v, want %+v", h, want)
	}
}

// TestRegistrationStoreSettingsWholeNumbers: both numbers take any whole
// number from 1, without an upper limit, and nothing else; a number beyond the
// range of int is the largest int on every platform.
func TestRegistrationStoreSettingsWholeNumbers(t *testing.T) {
	for _, env := range []string{"MINION_REGISTRATION_PENDING_DAYS", "MINION_REGISTRATION_MAX_OPEN_PER_IDENTITY"} {
		for in, want := range map[string]int{"1": 1, " 30 ": 30, "100000": 100000, "9223372036854775807": math.MaxInt,
			"9223372036854775808": math.MaxInt, "99999999999999999999999": math.MaxInt} {
			h, err := ResolveHubRegistration(hubEnv(map[string]string{env: in}))
			got := h.PendingDays
			if env == "MINION_REGISTRATION_MAX_OPEN_PER_IDENTITY" {
				got = h.MaxOpenPerIdentity
			}
			if err != nil || got != want {
				t.Errorf("%s=%q: %d, %v", env, in, got, err)
			}
		}
		for _, bad := range []string{"0", "-1", "1.5", "abc", "7d", "-9223372036854775809", "99999999999999999999999days",
			"99999999999999999999999.5", "9223372036854775808x", "99999999999999999999999 1"} {
			if _, err := ResolveHubRegistration(hubEnv(map[string]string{env: bad})); err == nil {
				t.Errorf("%s=%q was accepted", env, bad)
			}
		}
	}
	r := hubEnv(map[string]string{})
	r.Panel = MapSource{KeyRegistrationPendingDays: "0"}
	if _, err := ResolveHubRegistration(r); err == nil || !strings.Contains(err.Error(), KeyRegistrationPendingDays) {
		t.Errorf("panel value 0: %v", err)
	}
	r.Panel = MapSource{KeyRegistrationPendingDays: "14", KeyRegistrationMaxOpenPerIdentity: "2", KeyRegistrationLocalAccounts: "true"}
	if h, err := ResolveHubRegistration(r); err != nil || h.PendingDays != 14 || h.MaxOpenPerIdentity != 2 || !h.LocalAccounts {
		t.Errorf("panel values: %+v, %v", h, err)
	}
	if _, err := ResolveHubRegistration(hubEnv(map[string]string{"MINION_REGISTRATION_LOCAL_ACCOUNTS": "yes"})); err == nil {
		t.Error("registration_local_accounts=yes was accepted")
	}
}

// TestRegistrationStoreSettingsDeadline: a request waits the configured
// number of days; a number that reaches past the last time the API can carry
// (9999-12-31) gives that time instead of wrapping around.
func TestRegistrationStoreSettingsDeadline(t *testing.T) {
	const now = int64(1_700_000_000_000)
	if got := (HubRegistration{PendingDays: 7}).PendingDeadline(now); got != now+7*24*60*60*1000 {
		t.Errorf("7 days: %d", got)
	}
	if got := time.UnixMilli(MaxRegistrationDeadlineMS).UTC(); got != time.Date(9999, 12, 31, 23, 59, 59, 999e6, time.UTC) {
		t.Errorf("the largest deadline is %s", got)
	}
	for _, days := range []int{math.MaxInt, math.MaxInt / 2, 3_000_000} {
		if got := (HubRegistration{PendingDays: days}).PendingDeadline(now); got != MaxRegistrationDeadlineMS {
			t.Errorf("%d days: %d", days, got)
		}
	}
}

// TestRegistrationStoreSettingsDomainList: MINION_OIDC_REGISTRATION_DOMAINS
// is the list of the settings provider when it is set and not blank; its
// entries are normalised and must be domain names.
func TestRegistrationStoreSettingsDomainList(t *testing.T) {
	for _, in := range []string{"", "  "} {
		h, err := ResolveHubRegistration(hubEnv(map[string]string{EnvOIDCRegistrationDomains: in}))
		if err != nil || h.DefaultProviderDomainsSet || h.DefaultProviderDomains != nil {
			t.Errorf("%q: %+v, %v", in, h, err)
		}
	}
	h, err := ResolveHubRegistration(hubEnv(map[string]string{EnvOIDCRegistrationDomains: " Example.COM, @corp.example,,example.com "}))
	if err != nil || !h.DefaultProviderDomainsSet || !reflect.DeepEqual(h.DefaultProviderDomains, []string{"example.com", "corp.example"}) {
		t.Errorf("list: %+v, %v", h, err)
	}
	// A list of separators only is set and empty: registration through the
	// settings provider is off.
	if h, err := ResolveHubRegistration(hubEnv(map[string]string{EnvOIDCRegistrationDomains: ","})); err != nil || !h.DefaultProviderDomainsSet || len(h.DefaultProviderDomains) != 0 {
		t.Errorf("empty list: %+v, %v", h, err)
	}
	for _, bad := range []string{"*.example.com", "alice@example.com", "example .com", "-example.com", "example.com/x", strings.Repeat("a", 64) + ".example"} {
		if _, err := ResolveHubRegistration(hubEnv(map[string]string{EnvOIDCRegistrationDomains: "example.org," + bad})); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if _, err := ResolveHubRegistration(&Resolver{Role: ScopeWorker}); err == nil {
		t.Error("a Worker resolver was accepted")
	}
}
