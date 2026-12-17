package rdpclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gen2brain/rdp/tpkt"
	"github.com/gen2brain/rdp/x224"
)

var (
	errCertificateChanged   = errors.New("certificate_changed")
	errAuthenticationFailed = errors.New("authentication_failed")
	errUnavailable          = errors.New("unavailable")
	errDisconnected         = errors.New("disconnected")
	errTimeout              = errors.New("timeout")
	errClipboardUnavailable = errors.New("clipboard_unavailable")
	errClipboardTooLarge    = errors.New("clipboard_too_large")
	errUnsupported          = errors.New("unsupported")
	errProtocol             = errors.New("protocol")
	errInputInvalid         = errors.New("input_invalid")
)

// ErrorCode converts driver errors into stable, content-free status codes.
func ErrorCode(err error) string {
	if err == nil {
		return ""
	}
	for _, code := range []error{
		errCertificateChanged, errAuthenticationFailed, errUnavailable, errDisconnected,
		errTimeout, errClipboardUnavailable, errClipboardTooLarge, errUnsupported,
		errProtocol, errInputInvalid,
	} {
		if errors.Is(err, code) {
			return code.Error()
		}
	}
	return errProtocol.Error()
}

// Peer describes the identity presented on a credentials-free inspection.
// Certificate times are Unix milliseconds. Verified indicates normal PKI trust.
type Peer struct {
	Fingerprint  string
	Subject      string
	Issuer       string
	NotBefore    int64
	NotAfter     int64
	Verified     bool
	Problem      string
	NameMismatch bool
	SelfSigned   bool
	Security     string
}

func endpointHost(address string) (string, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || host == "" || len(host) > 253 || !utf8.ValidString(host) ||
		strings.ContainsAny(host, "/\\") || strings.IndexFunc(host, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) >= 0 {
		return "", errInputInvalid
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return "", errInputInvalid
	}
	return host, nil
}

// checkedRoute validates the optional, already-resolved TCP route without
// replacing the certificate identity with that numeric address.
func checkedRoute(address, dialAddress string) (host, route string, err error) {
	host, err = endpointHost(address)
	if err != nil {
		return "", "", err
	}
	if dialAddress == "" {
		return host, address, nil
	}
	dialHost, dialPort, err := net.SplitHostPort(dialAddress)
	_, expectedPort, _ := net.SplitHostPort(address)
	if err != nil || net.ParseIP(dialHost) == nil || dialPort != expectedPort {
		return "", "", errInputInvalid
	}
	return host, dialAddress, nil
}

func securityMode(protocol uint32) (string, error) {
	switch protocol {
	case x224.ProtocolHybrid:
		return "nla", nil
	case x224.ProtocolSSL:
		return "tls", nil
	default:
		return "", errUnsupported
	}
}

// Inspect negotiates RDP and TLS to read the server certificate. It closes the
// connection before session authentication and sends no account credentials.
func Inspect(ctx context.Context, address string) (Peer, error) {
	return InspectAt(ctx, address, "")
}

// InspectAt reads the certificate by dialing an already resolved IP and port.
// Hostname verification still uses the configured endpoint name in address.
func InspectAt(ctx context.Context, address, dialAddress string) (Peer, error) {
	host, route, err := checkedRoute(address, dialAddress)
	if err != nil {
		return Peer{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", route)
	if err != nil {
		return Peer{}, networkCode(ctx, err, errUnavailable)
	}
	defer func() { _ = conn.Close() }()
	stopClose := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopClose()

	neg := x224.New(tpkt.New(conn))
	if err := neg.Connect(x224.ProtocolHybrid | x224.ProtocolSSL); err != nil {
		if errors.Is(err, x224.ErrStandardRDPSecurity) {
			return Peer{}, errUnsupported
		}
		return Peer{}, networkCode(ctx, err, errProtocol)
	}
	security, err := securityMode(neg.SelectedProtocol)
	if err != nil {
		return Peer{}, err
	}
	// Match the protocol client's TLS version and SNI behavior. The socket is
	// usable only for inspection, and the real session enforces the pin again.
	tlsConn := tls.Client(conn, &tls.Config{
		InsecureSkipVerify: true,
		MinVersion:         tls.VersionTLS12,
		MaxVersion:         tls.VersionTLS12,
	})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		return Peer{}, networkCode(ctx, err, errProtocol)
	}
	chain := tlsConn.ConnectionState().PeerCertificates
	if len(chain) == 0 {
		return Peer{}, errProtocol
	}
	return describePeer(chain, host, security, time.Now()), nil
}

func describePeer(chain []*x509.Certificate, host, security string, now time.Time) Peer {
	leaf := chain[0]
	fingerprint := sha256.Sum256(leaf.Raw)
	peer := Peer{
		Fingerprint: hex.EncodeToString(fingerprint[:]),
		Subject:     certificateText(leaf.Subject.CommonName, leaf.Subject.String()),
		Issuer:      certificateText(leaf.Issuer.CommonName, leaf.Issuer.String()),
		NotBefore:   leaf.NotBefore.UnixMilli(),
		NotAfter:    leaf.NotAfter.UnixMilli(),
		Security:    security,
	}
	intermediates := x509.NewCertPool()
	for _, certificate := range chain[1:] {
		intermediates.AddCert(certificate)
	}
	_, err := leaf.Verify(x509.VerifyOptions{
		DNSName:       host,
		Intermediates: intermediates,
		CurrentTime:   now,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	peer.Verified = err == nil
	peer.NameMismatch = leaf.VerifyHostname(host) != nil
	peer.SelfSigned = bytes.Equal(leaf.RawSubject, leaf.RawIssuer) &&
		leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) == nil
	switch {
	case peer.Verified:
	case now.Before(leaf.NotBefore):
		peer.Problem = "not_yet_valid"
	case now.After(leaf.NotAfter):
		peer.Problem = "expired"
	case peer.SelfSigned:
		peer.Problem = "self_signed"
	case peer.NameMismatch:
		peer.Problem = "name_mismatch"
	default:
		peer.Problem = "untrusted"
	}
	return peer
}

func certificateText(preferred, fallback string) string {
	if preferred == "" {
		preferred = fallback
	}
	var text strings.Builder
	for _, r := range preferred {
		if !unicode.IsPrint(r) {
			r = '\ufffd'
		}
		if text.Len()+utf8.RuneLen(r) > 256 {
			break
		}
		text.WriteRune(r)
	}
	return text.String()
}

func networkCode(ctx context.Context, err, fallback error) error {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
		return errTimeout
	case errors.Is(ctx.Err(), context.Canceled), errors.Is(err, net.ErrClosed):
		return errDisconnected
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return errTimeout
	}
	return fallback
}
