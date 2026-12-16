// Package hubdial is the Android app's Hub address override: a hostname
// that this network's DNS cannot resolve is dialled at a fixed IP address.
//
// Only the dial target changes. The URL, the TLS server name (SNI and the
// certificate name check) and the HTTP Host header stay the hostname, so a
// certificate for the hostname is still required wherever it is checked.
//
// The override is read from [EnvName] ("hostname=address"), which only the
// Android app sets. It takes effect only in a GOOS=android build
// (dial_android.go); every other build compiles [Dial] to the identity
// (dial_other.go), so it behaves exactly as before.
//
// A saved address can go stale (AND-31): after a network change, or after
// repeated failures to reach the saved address, the next dial tries normal
// name resolution of the same hostname first. The URL, the TLS server name
// and the Hub pin stay the same, so the handshake still verifies the very
// same Hub. A dial that reaches a server is never retried elsewhere: only
// unreachable addresses lead to the fallback, never an identity mismatch,
// which instead ends a fallback in use ([Override.IdentityMismatch]).
package hubdial

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// EnvName is the environment variable the Android app sets on every native
// process it starts, as "hostname=address", for example
// "minion.example=192.0.2.10".
const EnvName = "MINION_HUB_DIAL_ADDRESS"

// DialFunc is the signature of net.Dialer.DialContext and
// http.Transport.DialContext.
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// Override dials Host at Addr.
type Override struct {
	// Host is the lower-case hostname, without a trailing dot.
	Host string
	// Addr is the IPv4 or IPv6 address dialled instead of Host.
	Addr netip.Addr

	fb fallback
}

// UnreachableFailures is how many dials in a row that do not reach the saved
// address make the next dial try normal name resolution.
const UnreachableFailures = 2

// fallback is the state of the name-resolution fallback of an override.
type fallback struct {
	mu sync.Mutex
	// failures counts the dials in a row that did not reach the address.
	failures int
	// tryDNS makes the next dial try name resolution first.
	tryDNS bool
	// usingDNS is set while name resolution reaches the Hub.
	usingDNS bool
	// lastErr and lastAt are the last failure of name resolution.
	lastErr string
	lastAt  time.Time
}

// Status is the state of the override for the Worker's status (AND-31).
type Status struct {
	// Active is true when an override is configured; Override is
	// "hostname=address".
	Active   bool   `json:"active"`
	Override string `json:"override,omitempty"`
	// UsingDNS is true while normal name resolution reaches the Hub instead
	// of the saved address.
	UsingDNS bool `json:"using_dns,omitempty"`
	// LastResolutionError is the last failure of the name-resolution
	// fallback, LastResolutionAt its time (RFC 3339, UTC).
	LastResolutionError string `json:"last_resolution_error,omitempty"`
	LastResolutionAt    string `json:"last_resolution_at,omitempty"`
}

// Status reports the override and its fallback.
func (o *Override) Status() Status {
	o.fb.mu.Lock()
	defer o.fb.mu.Unlock()
	st := Status{Active: true, Override: o.String(), UsingDNS: o.fb.usingDNS, LastResolutionError: o.fb.lastErr}
	if !o.fb.lastAt.IsZero() {
		st.LastResolutionAt = o.fb.lastAt.UTC().Format(time.RFC3339)
	}
	return st
}

// NetworkChanged makes the next dial try normal name resolution first: the
// saved address may belong to the previous network.
func (o *Override) NetworkChanged() {
	o.fb.mu.Lock()
	o.fb.tryDNS = true
	o.fb.mu.Unlock()
}

// IdentityMismatch ends a fallback in use: the server that name resolution
// reached did not prove the pinned Hub identity, so the saved address is
// dialled again. It never starts a fallback.
func (o *Override) IdentityMismatch() {
	o.fb.mu.Lock()
	o.fb.usingDNS, o.fb.tryDNS = false, false
	o.fb.mu.Unlock()
}

func (o *Override) wantDNS() bool {
	o.fb.mu.Lock()
	defer o.fb.mu.Unlock()
	return o.fb.tryDNS || o.fb.usingDNS
}

func (o *Override) dnsResult(err error) {
	o.fb.mu.Lock()
	defer o.fb.mu.Unlock()
	o.fb.tryDNS, o.fb.failures = false, 0
	if err == nil {
		o.fb.usingDNS, o.fb.lastErr, o.fb.lastAt = true, "", time.Time{}
		return
	}
	msg := err.Error()
	if len(msg) > 200 {
		msg = msg[:200]
	}
	o.fb.usingDNS, o.fb.lastErr, o.fb.lastAt = false, msg, time.Now()
}

func (o *Override) addrResult(err error) {
	o.fb.mu.Lock()
	defer o.fb.mu.Unlock()
	if err == nil {
		o.fb.failures = 0
		return
	}
	o.fb.failures++
	if o.fb.failures >= UnreachableFailures {
		o.fb.tryDNS = true
	}
}

// Parse reads "hostname=address". An empty value is no override (nil, nil).
func Parse(value string) (*Override, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	host, addr, ok := strings.Cut(value, "=")
	if !ok {
		return nil, fmt.Errorf("%s must be hostname=address, such as hub.example=10.0.0.5", EnvName)
	}
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if err := checkHostname(host); err != nil {
		return nil, fmt.Errorf("%s: %w", EnvName, err)
	}
	ip, err := netip.ParseAddr(strings.Trim(strings.TrimSpace(addr), "[]"))
	if err != nil || ip.Zone() != "" {
		return nil, fmt.Errorf("%s: %q is not an IPv4 or IPv6 address", EnvName, strings.TrimSpace(addr))
	}
	return &Override{Host: host, Addr: ip.Unmap()}, nil
}

// String is the value Parse reads back.
func (o *Override) String() string { return o.Host + "=" + o.Addr.String() }

// Target returns the address to dial for addr ("host:port"): the override's
// address with the same port when the host is the override's hostname, else
// addr unchanged.
func (o *Override) Target(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || !strings.EqualFold(strings.TrimSuffix(host, "."), o.Host) {
		return addr
	}
	return net.JoinHostPort(o.Addr.String(), port)
}

// Wrap returns a dial function that dials the override's address for the
// override's hostname and passes every other address to next unchanged. A
// nil next uses a zero net.Dialer, as http.Transport does.
//
// After a network change or UnreachableFailures failed dials of the address,
// the hostname is first dialled through normal name resolution; while that
// works it is kept, and when it fails its error is kept for the status and
// the saved address is dialled in the same call.
func (o *Override) Wrap(next DialFunc) DialFunc {
	if next == nil {
		next = (&net.Dialer{}).DialContext
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		target := o.Target(addr)
		if target == addr {
			return next(ctx, network, addr)
		}
		if o.wantDNS() {
			c, err := next(ctx, network, addr)
			if ctx.Err() != nil {
				return c, err
			}
			o.dnsResult(err)
			if err == nil {
				return c, nil
			}
		}
		c, err := next(ctx, network, target)
		if ctx.Err() == nil {
			o.addrResult(err)
		}
		return c, err
	}
}

// dialWith is Dial for a parsed override: next unchanged without one, a
// dial that fails with the reason for an invalid one.
func dialWith(o *Override, err error, next DialFunc) DialFunc {
	switch {
	case err != nil:
		return failing(err)
	case o == nil:
		return next
	}
	return o.Wrap(next)
}

// failing reports a bad override on every dial instead of ignoring it, so
// the Worker shows the real cause rather than a DNS error.
func failing(err error) DialFunc {
	return func(context.Context, string, string) (net.Conn, error) { return nil, err }
}

func checkHostname(host string) error {
	if host == "" {
		return errors.New("the hostname is empty")
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return fmt.Errorf("%q is already an address; the override needs the Hub's hostname", host)
	}
	if len(host) > 253 {
		return errors.New("the hostname is longer than 253 characters")
	}
	labels := strings.Split(host, ".")
	for _, l := range labels {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return fmt.Errorf("%q is not a valid hostname", host)
		}
		for i := 0; i < len(l); i++ {
			c := l[i]
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return fmt.Errorf("%q is not a valid hostname", host)
			}
		}
	}
	last := labels[len(labels)-1]
	if strings.Trim(last, "0123456789") == "" {
		return fmt.Errorf("%q is not a valid hostname", host)
	}
	return nil
}
