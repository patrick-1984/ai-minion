package config

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Hub settings of Worker self-registration (epic E2, C1). The list of e-mail
// domains that may register Workers is kept per OIDC provider in the Hub
// database (oidc_registration_policy_set); only its environment form for the
// provider of the MINION_OIDC_* settings is read here.
const (
	// KeyRegistrationPendingDays is how many days a registration request
	// waits for approval before it expires (D13): any whole number from 1.
	KeyRegistrationPendingDays = "registration_pending_days"
	// DefaultRegistrationPendingDays is the default of
	// KeyRegistrationPendingDays.
	DefaultRegistrationPendingDays = 7

	// KeyRegistrationMaxOpenPerIdentity is how many open registration
	// requests one identity may hold at a time (P7): any whole number from 1.
	KeyRegistrationMaxOpenPerIdentity = "registration_max_open_per_identity"
	// DefaultRegistrationMaxOpenPerIdentity is the default of
	// KeyRegistrationMaxOpenPerIdentity.
	DefaultRegistrationMaxOpenPerIdentity = 5

	// KeyRegistrationLocalAccounts lets a local Hub account register a Worker
	// on a Hub without an OIDC provider (P20). Off by default.
	KeyRegistrationLocalAccounts = "registration_local_accounts"

	// EnvOIDCRegistrationDomains is the environment form of the list of
	// e-mail domains that may register Workers through the provider of the
	// MINION_OIDC_* settings (the provider "default"): comma separated. It
	// is not declared in the registry, because the panel form of the list is
	// the per-provider list in the Hub database. When the variable is set
	// and not blank it is the list of that provider, before the stored one,
	// as the environment comes before the panel for every Hub setting.
	EnvOIDCRegistrationDomains = "MINION_OIDC_REGISTRATION_DOMAINS"
)

const msPerDay = int64(24 * 60 * 60 * 1000)

func init() { declareHubRegistration(Default) }

// declareHubRegistration declares the Hub settings of Worker
// self-registration.
func declareHubRegistration(r *Registry) {
	r.Declare(Setting{Key: KeyRegistrationPendingDays, Scope: ScopeHub,
		Default: strconv.Itoa(DefaultRegistrationPendingDays),
		Help:    "Days a Worker registration request waits for approval before it expires (a whole number from 1)"})
	r.Declare(Setting{Key: KeyRegistrationMaxOpenPerIdentity, Scope: ScopeHub,
		Default: strconv.Itoa(DefaultRegistrationMaxOpenPerIdentity),
		Help:    "Open Worker registration requests one signed-in identity may hold at a time (a whole number from 1)"})
	r.Declare(Setting{Key: KeyRegistrationLocalAccounts, Scope: ScopeHub, Default: "false", Choices: []string{"true", "false"},
		Help: "On a Hub without an OIDC provider, let a local Hub account register a Worker"})
}

// HubRegistration holds the resolved Hub settings of Worker
// self-registration.
type HubRegistration struct {
	// PendingDays is registration_pending_days.
	PendingDays int
	// MaxOpenPerIdentity is registration_max_open_per_identity.
	MaxOpenPerIdentity int
	// LocalAccounts is registration_local_accounts.
	LocalAccounts bool
	// DefaultProviderDomains is the list of MINION_OIDC_REGISTRATION_DOMAINS,
	// normalised (lower case, without a leading "@"), when
	// DefaultProviderDomainsSet is true.
	DefaultProviderDomains []string
	// DefaultProviderDomainsSet is true when the environment gives the list
	// of the provider "default"; the stored list of that provider then does
	// not apply.
	DefaultProviderDomainsSet bool
}

// MaxRegistrationDeadlineMS is the latest deadline of a registration request:
// 9999-12-31T23:59:59.999Z in unix milliseconds, the last instant the API's
// timestamps can carry.
const MaxRegistrationDeadlineMS = int64(253402300799999)

// PendingDeadline returns the deadline of a request that starts waiting for
// approval at nowMS (unix milliseconds): PendingDays later. A number of days
// that reaches past [MaxRegistrationDeadlineMS] gives that time instead.
func (h HubRegistration) PendingDeadline(nowMS int64) int64 {
	days := int64(h.PendingDays)
	if nowMS >= MaxRegistrationDeadlineMS || days > (MaxRegistrationDeadlineMS-nowMS)/msPerDay {
		return MaxRegistrationDeadlineMS
	}
	return nowMS + days*msPerDay
}

// ParseRegistrationPendingDays parses registration_pending_days: a whole
// number of days from 1, without an upper limit.
func ParseRegistrationPendingDays(v string) (int, error) {
	return parseWholeFromOne(KeyRegistrationPendingDays, v)
}

// ParseRegistrationMaxOpenPerIdentity parses
// registration_max_open_per_identity: a whole number from 1, without an
// upper limit.
func ParseRegistrationMaxOpenPerIdentity(v string) (int, error) {
	return parseWholeFromOne(KeyRegistrationMaxOpenPerIdentity, v)
}

// parseWholeFromOne parses a whole number from 1. A number beyond the range of
// int (which depends on the platform) is the largest int: every value from 1
// is accepted on every platform. Only a string of decimal digits is clamped
// so: strconv.Atoi can report the range before it reads the rest.
func parseWholeFromOne(key, v string) (int, error) {
	t := strings.TrimSpace(v)
	n, err := strconv.Atoi(t)
	var ne *strconv.NumError
	if errors.As(err, &ne) && errors.Is(ne.Err, strconv.ErrRange) && n == math.MaxInt && decimalDigits(strings.TrimPrefix(t, "+")) {
		err = nil
	}
	if err != nil || n < 1 {
		return 0, fmt.Errorf("config: %s must be a whole number from 1, got %q", key, v)
	}
	return n, nil
}

// decimalDigits reports whether s is a non-empty string of the digits 0-9.
func decimalDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// registrationDomain matches a host name in lower case: dot separated labels
// of letters, digits and hyphens that neither start nor end with a hyphen.
var registrationDomain = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// ParseRegistrationDomains parses the comma-separated list of
// MINION_OIDC_REGISTRATION_DOMAINS. Every entry is trimmed, lower-cased and
// loses a leading "@"; it must then be a domain name such as example.com
// (no wildcard, no user part). Empty entries are dropped, and so are
// duplicates.
func ParseRegistrationDomains(v string) ([]string, error) {
	var out []string
	for _, d := range SplitList(v, ",") {
		d = strings.ToLower(strings.TrimPrefix(d, "@"))
		if len(d) > 253 || !registrationDomain.MatchString(d) {
			return nil, fmt.Errorf("config: %s: %q is not a domain name such as example.com (no wildcard, no user part)", EnvOIDCRegistrationDomains, d)
		}
		if !contains(out, d) {
			out = append(out, d)
		}
	}
	return out, nil
}

// ResolveHubRegistration resolves the Hub settings of Worker
// self-registration through r (a Hub-role resolver). An invalid environment
// or panel value is an error.
func ResolveHubRegistration(r *Resolver) (HubRegistration, error) {
	if r.Role != ScopeHub {
		return HubRegistration{}, fmt.Errorf("config: ResolveHubRegistration needs a %q resolver, got %q", ScopeHub, r.Role)
	}
	var h HubRegistration
	for _, f := range []struct {
		key   string
		parse func(string) (int, error)
		dst   *int
	}{
		{KeyRegistrationPendingDays, ParseRegistrationPendingDays, &h.PendingDays},
		{KeyRegistrationMaxOpenPerIdentity, ParseRegistrationMaxOpenPerIdentity, &h.MaxOpenPerIdentity},
	} {
		res, err := r.Resolve(f.key)
		if err != nil {
			return HubRegistration{}, err
		}
		if *f.dst, err = f.parse(res.Value); err != nil {
			return HubRegistration{}, fmt.Errorf("%w (from %s)", err, res.Source)
		}
	}
	local, err := r.Resolve(KeyRegistrationLocalAccounts)
	if err != nil {
		return HubRegistration{}, err
	}
	h.LocalAccounts = local.Value == "true"
	if v, ok := r.lookupEnv(EnvOIDCRegistrationDomains); ok && strings.TrimSpace(v) != "" {
		if h.DefaultProviderDomains, err = ParseRegistrationDomains(v); err != nil {
			return HubRegistration{}, err
		}
		h.DefaultProviderDomainsSet = true
	}
	return h, nil
}
