package transport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/patrick-1984/ai-minion/internal/hubdial"
	"github.com/patrick-1984/ai-minion/internal/logx"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

const (
	// ConnectPath is the Hub endpoint a Worker dials (AD-3).
	ConnectPath = "/api/v1/worker/connect"
	// Subprotocol is the WebSocket subprotocol of the Worker connection.
	Subprotocol = "minion.v1"
	// HeaderRegisterCheck is set to "1" on the upgrade answer of a Hub that
	// refuses a hello with the feature register.check before the handshake
	// when self-registration is off (proto.FeatureRegisterCheck). Its absence
	// means that the Hub cannot say so before a registration starts.
	HeaderRegisterCheck = "Minion-Register-Check"

	// wsReadLimit bounds one WebSocket message. The largest legitimate
	// message is a handshake frame (4 + 64 KiB); records are 16 KiB.
	wsReadLimit = 2*proto.HandshakeFrameLimit + 64
)

// ConnectURL turns the Hub URL a Worker was configured with (https, http,
// wss or ws; an optional path prefix for a reverse proxy is kept) into the
// WebSocket URL of the connect endpoint.
func ConnectURL(hubURL string) (string, error) {
	// The input may carry credentials (https://user:secret@host), so no error
	// below formats it: a *url.Error repeats the raw input and some of its
	// inner errors quote parts of it, hence a fixed message for a parse
	// failure, and fixed messages elsewhere.
	u, err := url.Parse(strings.TrimSpace(hubURL))
	if err != nil {
		return "", errors.New("transport: hub url is not a valid URL")
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "wss":
		u.Scheme = "wss"
	case "http", "ws":
		u.Scheme = "ws"
	default:
		return "", errors.New("transport: hub url must use https, http, wss or ws")
	}
	if u.Host == "" {
		return "", errors.New("transport: hub url has no host")
	}
	u.Path = strings.TrimRight(u.Path, "/") + ConnectPath
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	u.User = nil
	return u.String(), nil
}

// dialClient returns the HTTP client of the WSS dial. It accepts any server
// certificate (self-signed, wrong name, expired) on purpose (A-15, AD-6): the
// Hub is authenticated by the handshake inside the channel, never by TLS, so
// the dial needs no CA file and no insecure flag. Those flags belong to plain
// HTTPS calls only.
func dialClient() *http.Client {
	return &http.Client{Transport: &http.Transport{
		Proxy:       http.ProxyFromEnvironment,
		DialContext: hubdial.Dial(nil), // the Android Hub address override; nil elsewhere
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true, //nolint:gosec // trust comes from the AD-6 handshake (A-15)
			NextProtos:         []string{"http/1.1"},
		},
		DisableKeepAlives: true,
	}}
}

// Dial opens the Worker's WebSocket to the Hub (subprotocol minion.v1, binary
// messages) and returns it as a net.Conn on which the AD-6 handshake runs. ctx
// bounds only the dial; closing the returned conn ends the connection.
func Dial(ctx context.Context, hubURL string) (net.Conn, error) {
	conn, _, err := DialInfo(ctx, hubURL)
	return conn, err
}

// DialFacts describe a dial for the debug log: where it went and what the TLS
// peer presented. The certificate is not trusted for anything (A-15); its
// subject, issuer and fingerprint help to see a TLS-intercepting proxy or a
// wrong host.
type DialFacts struct {
	// URL is the WebSocket URL dialled and Proxy the proxy from the
	// environment ("" for none), both as scheme and host only
	// ([logx.SafeURL]): no credential, path or query.
	URL   string
	Proxy string
	// HTTPStatus is the status of the upgrade answer (101 when it worked).
	HTTPStatus int
	// TLS facts; empty for ws://.
	TLSVersion  string
	PeerSubject string
	PeerIssuer  string
	// PeerSHA256 is the SHA-256 of the leaf certificate (hex).
	PeerSHA256  string
	Subprotocol string
	// TLS is what this dial saw of TLS, for display only.
	TLS TLSSeen
	// Redirected is true when the upgrade request was redirected (the
	// answer came from another URL than the one dialled).
	Redirected bool
	// RegisterCheck is true when the upgrade answer carried
	// [HeaderRegisterCheck].
	RegisterCheck bool
	// DirectVerified is true only when the WebSocket upgrade was answered
	// over wss on the TLS connection to the dialled host itself, with no
	// proxy and no redirect, and that certificate verified for the dialled
	// host name against the system roots. It is the only TLS fact a pairing
	// (an admitted pairing request) or the first contact of a registration
	// (mode register) may rely on; everything else is display.
	DirectVerified bool
}

// TLSSeen is what the Worker saw of TLS on its own dial. It is information
// for the operator and is never trusted for anything (A-15): the Hub is
// authenticated by the handshake inside the channel. Name, Issuer and Reason
// are terminal-safe single lines.
type TLSSeen struct {
	// None is true for a plain ws:// or http:// dial.
	None bool
	// KeyHash is the SHA-256 of the leaf certificate's SubjectPublicKeyInfo
	// (the value of an RFC 7469 / curl --pinnedpubkey pin).
	KeyHash [32]byte
	// Name is the first DNS name of the leaf (else its first IP address, else
	// its common name), Issuer
	// the issuer's common name (else the issuer's distinguished name).
	Name, Issuer string
	// SelfSigned is true when the leaf is signed by its own key.
	SelfSigned bool
	// Trusted is the result of an ordinary verification against the system
	// roots for the host name of the address; Reason says why it failed.
	Trusted bool
	Reason  string
	// NotAfter is the end of the leaf's validity.
	NotAfter time.Time
}

// Seen reports whether the dial saw anything (TLS or a plain connection).
func (s TLSSeen) Seen() bool { return s.None || s.KeyHash != [32]byte{} }

// trustTimeout bounds the display-only system verification: on a machine
// that cannot reach a revocation server the platform verifier may block, and
// a timeout must end as "not trusted", never as a failed dial.
const trustTimeout = 3 * time.Second

// trustRoots is the pool of the display-only verification; nil means the
// system roots. Tests set it.
var trustRoots *x509.CertPool

// seeTLS fills a TLSSeen from the state of a finished dial.
func seeTLS(state *tls.ConnectionState, host string) TLSSeen {
	if state == nil {
		return TLSSeen{None: true}
	}
	if len(state.PeerCertificates) == 0 {
		return TLSSeen{Reason: "no certificate"}
	}
	leaf := state.PeerCertificates[0]
	seen := TLSSeen{
		KeyHash:  sha256.Sum256(leaf.RawSubjectPublicKeyInfo),
		NotAfter: leaf.NotAfter,
	}
	name := leaf.Subject.CommonName
	switch {
	case len(leaf.DNSNames) > 0:
		name = leaf.DNSNames[0]
	case len(leaf.IPAddresses) > 0:
		name = leaf.IPAddresses[0].String()
	}
	issuer := leaf.Issuer.CommonName
	if issuer == "" {
		issuer = leaf.Issuer.String()
	}
	seen.Name, seen.Issuer = proto.SafeText(name, 80), proto.SafeText(issuer, 80)
	seen.SelfSigned = bytes.Equal(leaf.RawIssuer, leaf.RawSubject) && leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) == nil
	inter := x509.NewCertPool()
	for _, c := range state.PeerCertificates[1:] {
		inter.AddCert(c)
	}
	done := make(chan error, 1)
	go func() {
		_, err := leaf.Verify(x509.VerifyOptions{DNSName: host, Intermediates: inter, Roots: trustRoots})
		done <- err
	}()
	select {
	case err := <-done:
		seen.Trusted = err == nil
		if err != nil {
			seen.Reason = CertReason(err)
		}
	case <-time.After(trustTimeout):
		seen.Reason = "the verification did not finish in time"
	}
	return seen
}

// CertReason names why a certificate verification failed, in a few plain
// words: an unknown authority, an expired or not yet valid certificate, a
// certificate for other names, or the verifier's own (terminal-safe) text.
func CertReason(err error) string {
	var ua x509.UnknownAuthorityError
	var he x509.HostnameError
	var ci x509.CertificateInvalidError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &ua):
		return "signed by an unknown authority"
	case errors.As(err, &he):
		return "issued for other names (" + proto.SafeText(certNames(he.Certificate), 120) + ")"
	case errors.As(err, &ci):
		switch ci.Reason {
		case x509.Expired:
			return "expired or not yet valid"
		case x509.NotAuthorizedToSign:
			return "signed by a certificate that may not sign"
		case x509.IncompatibleUsage:
			return "not valid for a TLS server"
		}
	}
	return proto.SafeText(err.Error(), 160)
}

func certNames(c *x509.Certificate) string {
	if c == nil {
		return ""
	}
	names := append([]string{}, c.DNSNames...)
	for _, ip := range c.IPAddresses {
		names = append(names, ip.String())
	}
	if len(names) == 0 {
		names = append(names, c.Subject.CommonName)
	}
	return strings.Join(names, ", ")
}

// DialInfo is Dial that also returns the facts of the dial, also when it
// failed after the HTTP answer.
func DialInfo(ctx context.Context, hubURL string) (net.Conn, DialFacts, error) {
	var facts DialFacts
	wsURL, err := ConnectURL(hubURL)
	if err != nil {
		return nil, facts, err
	}
	// Only scheme and host reach a log line: a proxy may carry a credential
	// as its user name, which URL.Redacted would keep.
	facts.URL = logx.SafeURL(wsURL)
	if req, rerr := http.NewRequest(http.MethodGet, strings.Replace(strings.Replace(wsURL, "wss://", "https://", 1), "ws://", "http://", 1), nil); rerr == nil {
		if pu, perr := http.ProxyFromEnvironment(req); perr == nil && pu != nil {
			facts.Proxy = logx.SafeURL(pu.String())
		}
	}
	client := dialClient()
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		facts.Redirected = true
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	c, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPClient:      client,
		Subprotocols:    []string{Subprotocol},
		CompressionMode: websocket.CompressionDisabled,
	})
	if resp != nil {
		facts.HTTPStatus = resp.StatusCode
		facts.RegisterCheck = resp.Header.Get(HeaderRegisterCheck) == "1"
		host := ""
		if u, perr := url.Parse(wsURL); perr == nil {
			host = u.Hostname()
		}
		facts.TLS = seeTLS(resp.TLS, host)
		if resp.TLS != nil {
			facts.TLSVersion = tls.VersionName(resp.TLS.Version)
			if len(resp.TLS.PeerCertificates) > 0 {
				leaf := resp.TLS.PeerCertificates[0]
				sum := sha256.Sum256(leaf.Raw)
				facts.PeerSubject, facts.PeerIssuer = leaf.Subject.String(), leaf.Issuer.String()
				facts.PeerSHA256 = hex.EncodeToString(sum[:])
			}
		}
	}
	if err != nil {
		return nil, facts, fmt.Errorf("transport: dial hub: %w", err)
	}
	if resp != nil && resp.Request != nil {
		facts.DirectVerified = directVerified(facts, wsURL, resp.Request.URL, resp.TLS != nil)
	}
	facts.Subprotocol = c.Subprotocol()
	if c.Subprotocol() != Subprotocol {
		_ = c.Close(websocket.StatusProtocolError, "subprotocol "+Subprotocol+" required")
		return nil, facts, fmt.Errorf("transport: hub did not select subprotocol %s", Subprotocol)
	}
	return wrap(c), facts, nil
}

// ErrNotWorkerConnect is returned by Accept for a request that is not a
// WebSocket upgrade with subprotocol minion.v1; the HTTP response has already
// been written.
var ErrNotWorkerConnect = errors.New("transport: not a minion.v1 websocket request")

// Accept upgrades a request to the Worker WebSocket on the Hub. It requires
// subprotocol minion.v1 and answers everything else itself (400 for a request
// that is no upgrade, a close for a missing subprotocol). Browsers from
// another origin are refused by the library's origin check. The returned
// net.Conn carries binary messages.
func Accept(w http.ResponseWriter, r *http.Request) (net.Conn, error) {
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		Subprotocols:    []string{Subprotocol},
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotWorkerConnect, err)
	}
	if c.Subprotocol() != Subprotocol {
		_ = c.Close(websocket.StatusPolicyViolation, "subprotocol "+Subprotocol+" required")
		return nil, fmt.Errorf("%w: subprotocol %q", ErrNotWorkerConnect, c.Subprotocol())
	}
	return wrap(c), nil
}

// wrap turns the WebSocket into a net.Conn. NetConn itself resets the read
// limit to unlimited, so the limit is set after it has been created.
func wrap(c *websocket.Conn) net.Conn {
	nc := websocket.NetConn(context.Background(), c, websocket.MessageBinary)
	c.SetReadLimit(wsReadLimit)
	return nc
}

// directVerified reports whether the upgrade answer came over TLS from the
// dialled host itself (the library dials the https form of the wss URL), with
// no redirect and no proxy, and its certificate verified for that host.
func directVerified(facts DialFacts, wsURL string, answered *url.URL, tlsAnswer bool) bool {
	u, err := url.Parse(wsURL)
	if err != nil || answered == nil {
		return false
	}
	return !facts.Redirected && facts.Proxy == "" && u.Scheme == "wss" &&
		answered.Scheme == "https" && answered.Host == u.Host && tlsAnswer &&
		!facts.TLS.None && facts.TLS.Trusted
}
