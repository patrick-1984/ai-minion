package agent

import (
	"testing"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

func TestAdmitNeedsAnExpectationOrADirectlyVerifiedUpgrade(t *testing.T) {
	root, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseHubExpectation(string(fingerprintOfPub(root.Public())))
	if err != nil {
		t.Fatal(err)
	}
	trusted := transport.TLSSeen{KeyHash: [32]byte{1}, Trusted: true}
	for _, tc := range []struct {
		name   string
		expect identity.FingerprintMatcher
		df     transport.DialFacts
		want   bool
	}{
		{"nothing", identity.FingerprintMatcher{}, transport.DialFacts{TLS: transport.TLSSeen{KeyHash: [32]byte{1}}}, false},
		// A trusted verdict alone is not enough: only the direct upgrade counts.
		{"trusted but redirected or proxied", identity.FingerprintMatcher{}, transport.DialFacts{TLS: trusted, Redirected: true}, false},
		{"direct and verified", identity.FingerprintMatcher{}, transport.DialFacts{TLS: trusted, DirectVerified: true}, true},
		{"expected fingerprint", m, transport.DialFacts{TLS: transport.TLSSeen{None: true}}, true},
	} {
		if got := admitTrust(tc.expect, tc.df); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}
