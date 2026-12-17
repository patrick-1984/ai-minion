package rdpclient

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"image"
	"image/color"
	"math/big"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func TestDescribeSelfSignedPeer(t *testing.T) {
	now := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fixture desktop"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	chain := []*x509.Certificate{leaf}
	peer := describePeer(chain, "127.0.0.1", "nla", now)
	if peer.Verified || peer.Problem != "self_signed" || peer.Subject != template.Subject.CommonName ||
		len(peer.Fingerprint) != 64 || peer.NotBefore != template.NotBefore.UnixMilli() || peer.Security != "nla" {
		t.Fatalf("unexpected peer description: %+v", peer)
	}
	if other := describePeer(chain, "other.test", "nla", now); !other.NameMismatch || !other.SelfSigned || other.Verified {
		t.Fatal("certificate exception hides an address mismatch")
	}
	if got := describePeer(chain, "127.0.0.1", "tls", now.Add(2*time.Hour)).Problem; got != "expired" {
		t.Fatalf("expired peer classification = %q", got)
	}
	if got := describePeer(chain, "127.0.0.1", "tls", now.Add(-2*time.Hour)).Problem; got != "not_yet_valid" {
		t.Fatalf("future peer classification = %q", got)
	}
}

func TestRDPFramebufferBoundsAndOpacity(t *testing.T) {
	source := image.NewRGBA(image.Rect(0, 0, 320, 240))
	source.SetRGBA(3, 3, color.RGBA{R: 160, G: 44, B: 18})
	var frame *image.RGBA
	var damage image.Rectangle
	c := &Client{paint: func(got *image.RGBA, changed image.Rectangle) { frame, damage = got, changed }}
	c.publishPixels(source, image.Rect(2, 2, 4, 4))
	if damage != source.Bounds() || frame.RGBAAt(3, 3) != (color.RGBA{R: 160, G: 44, B: 18, A: 255}) ||
		frame.RGBAAt(20, 20).A != 255 {
		t.Fatalf("initial frame has wrong bounds or pixels: %v", damage)
	}
	source.SetRGBA(0, 0, color.RGBA{R: 12})
	c.publishPixels(source, image.Rect(-1, -1, 4, 4))
	if damage != image.Rect(0, 0, 1, 1) {
		t.Fatalf("expected the only pixel whose color changed within the bounds: %v", damage)
	}
	damage = image.Rectangle{}
	c.publishPixels(source, source.Bounds())
	if !damage.Empty() {
		t.Fatalf("identical redraw published damage: %v", damage)
	}
	large := &image.RGBA{Rect: image.Rect(0, 0, maxWidth+1, 400)}
	c.publishPixels(large, large.Bounds())
	if c.failure != errProtocol || frame.Bounds() != source.Bounds() {
		t.Fatal("oversized framebuffer was accepted")
	}
}

func TestRDPKeyMappings(t *testing.T) {
	for name, want := range map[string]scanCode{
		"KeyA": {0x1e, false}, "KeyZ": {0x2c, false}, "Digit0": {0x0b, false}, "Digit9": {0x0a, false},
		"Numpad0": {0x52, false}, "Numpad9": {0x49, false}, "ArrowLeft": {0x4b, true},
		"NumpadEnter": {0x1c, true}, "ControlRight": {0x1d, true}, "F12": {0x58, false},
	} {
		got, ok := keyScan(name)
		if !ok || got != want {
			t.Errorf("key %s = %+v (%v), want %+v", name, got, ok, want)
		}
	}
	for _, key := range []string{"Keya", "Key[", "Digit:", "NumpadX", "F13", ""} {
		if _, ok := keyScan(key); ok {
			t.Errorf("invalid key accepted: %q", key)
		}
	}
}

func TestRDPNumericRouteKeepsCertificateEndpoint(t *testing.T) {
	for _, tc := range []struct{ endpoint, dial, host, route string }{
		{"fixture.invalid:3389", "127.0.0.1:3389", "fixture.invalid", "127.0.0.1:3389"},
		{"fixture.invalid:3389", "[::1]:3389", "fixture.invalid", "[::1]:3389"},
		{"fixture.invalid:3389", "", "fixture.invalid", "fixture.invalid:3389"},
		{"fixture.invalid:3389", "other.invalid:3389", "", ""},
		{"fixture.invalid:3389", "127.0.0.1:3390", "", ""},
		{"fixture.invalid:3389", "127.0.0.1", "", ""},
	} {
		host, route, err := checkedRoute(tc.endpoint, tc.dial)
		if tc.route == "" {
			if err != errInputInvalid {
				t.Errorf("invalid route %q accepted: %v", tc.dial, err)
			}
		} else if err != nil || host != tc.host || route != tc.route {
			t.Errorf("route for %q and %q = %q, %q, %v", tc.endpoint, tc.dial, host, route, err)
		}
	}
}

func TestLoopbackDesktop(t *testing.T) {
	address := os.Getenv("MINION_RDP_FIXTURE_ADDR")
	if address == "" {
		t.Skip("requires an isolated loopback RDP fixture")
	}
	host, err := endpointHost(address)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		t.Fatal("test fixture must be a loopback address")
	}
	passwordBytes, err := os.ReadFile(os.Getenv("MINION_RDP_FIXTURE_PASSWORD_FILE"))
	if err != nil {
		t.Fatal("could not read fixture credentials")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	peer, err := Inspect(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	if peer.Problem != "self_signed" || peer.Fingerprint == "" || peer.Security != os.Getenv("MINION_RDP_FIXTURE_SECURITY") {
		t.Fatalf("unexpected fixture identity: %+v", peer)
	}
	_, port, _ := net.SplitHostPort(address)
	endpoint := net.JoinHostPort("identity.invalid", port)
	routed, err := InspectAt(ctx, endpoint, address)
	if err != nil || routed.Fingerprint != peer.Fingerprint {
		t.Fatalf("numeric route did not reach the TLS peer: %v", err)
	}
	cfg := Config{
		Address: endpoint, DialAddress: address, Username: "fixture", Password: strings.TrimRight(string(passwordBytes), "\r\n"),
		Fingerprint: strings.Repeat("0", 64), Width: 320, Height: 240, RequireNLA: peer.Security == "nla",
	}
	if previous := os.Getenv("MINION_RDP_FIXTURE_PREVIOUS_CERT_FILE"); previous != "" {
		data, err := os.ReadFile(previous)
		if err != nil {
			t.Fatal("could not read the previous fixture certificate")
		}
		certificate, _ := pem.Decode(data)
		if certificate == nil || certificate.Type != "CERTIFICATE" {
			t.Fatal("the previous fixture certificate is invalid")
		}
		digest := sha256.Sum256(certificate.Bytes)
		cfg.Fingerprint = hex.EncodeToString(digest[:])
		if cfg.Fingerprint == peer.Fingerprint {
			t.Fatal("fixture did not replace its previous certificate")
		}
	}
	password := cfg.Password
	cfg.Password = ""
	prompts := 0
	cfg.PasswordPrompt = func() (string, error) {
		prompts++
		return password, nil
	}
	if unexpected, err := Open(ctx, cfg, nil); ErrorCode(err) != "certificate_changed" {
		if unexpected != nil {
			unexpected.Close()
		}
		t.Fatalf("wrong pin should stop connection, got %v", err)
	}
	if prompts != 0 {
		t.Fatal("password requested before the certificate matched")
	}
	cfg.Fingerprint = peer.Fingerprint
	var frame *image.RGBA
	var damage image.Rectangle
	client, err := Open(ctx, cfg, func(painted *image.RGBA, changed image.Rectangle) {
		frame, damage = painted, changed
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if prompts != 1 {
		t.Fatal("expected exactly one password request for the matching peer")
	}
	if frame == nil || frame.Bounds() != image.Rect(0, 0, 320, 240) || damage.Empty() {
		t.Fatal("connection became ready without desktop pixels")
	}
	wait := func(label string, check func() bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for !check() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", label)
			}
			if err := client.Pump(15 * time.Millisecond); err != nil {
				t.Fatalf("%s: %v", label, err)
			}
		}
	}
	wait("successful logon", func() bool { return client.State().Authenticated })
	if os.Getenv("MINION_FIXTURE_NO_CLIPBOARD") != "" {
		if client.State().Clipboard {
			t.Fatal("disabled clipboard advertised as available")
		}
		if _, err := client.ReadClipboard(); err != errClipboardUnavailable {
			t.Fatalf("disabled clipboard read: %v", err)
		}
		if result := client.WriteClipboard("fixture probe"); result.Outcome != ops.OutcomeFailedNotSent || result.Reason != "clipboard_unavailable" {
			t.Fatalf("disabled clipboard write: %+v", result)
		}
	} else {
		wait("clipboard channel", func() bool { return client.State().Clipboard })
		if text, err := client.ReadClipboard(); err != nil || text != "fixture seeded caf\u00e9 \u03a9 \U0001f4a1" {
			t.Fatalf("failed to retrieve fixture clipboard: %v", err)
		}
	}
	checkPatch := func(label string, x int, want color.RGBA) {
		t.Helper()
		wait(label, func() bool { return frame.RGBAAt(x, 36) == want })
		if damage != image.Rect(x-4, 32, x+12, 48) {
			t.Fatalf("%s expected bounded damage, got %v", label, damage)
		}
	}
	click := client.Input(ops.RDPInputArgs{Kind: "click", Button: "left", X: 36, Y: 36})
	if click.Outcome != ops.OutcomeDelivered {
		t.Fatalf("pointer click failed: %+v", click)
	}
	checkPatch("pointer click", 36, color.RGBA{0xeb, 0xa1, 0x34, 255})
	key := client.Input(ops.RDPInputArgs{Kind: "key", Key: "KeyA"})
	if key.Outcome != ops.OutcomeDelivered {
		t.Fatalf("scancode failed: %+v", key)
	}
	checkPatch("physical key", 68, color.RGBA{0x15, 0xc9, 0x73, 255})
	if os.Getenv("MINION_RDP_FIXTURE_CLIP_STATES") != "" {
		for range 2 {
			if value, err := client.ReadClipboard(); value != "" || err != errTimeout {
				t.Fatalf("no-text clipboard reached the caller as old text or success: %v", err)
			}
		}
	}
	text := client.Input(ops.RDPInputArgs{Kind: "text", Text: "\u03a9\U0001f4a1"})
	if text.Outcome != ops.OutcomeDelivered {
		t.Fatalf("Unicode text failed: %+v", text)
	}
	wait("Unicode text", func() bool {
		return frame.RGBAAt(100, 36) == (color.RGBA{0xca, 0x56, 0xdd, 255}) &&
			frame.RGBAAt(164, 36) == (color.RGBA{0xee, 0x63, 0x63, 255})
	})
	if os.Getenv("MINION_RDP_FIXTURE_CLIP_STATES") != "" {
		if client.protocol.OnClipboard != nil || client.protocol.OnClipboardData != nil || !client.drainClipboard {
			t.Fatal("an old request remained subscribed to clipboard changes")
		}
		if value, err := client.ReadClipboard(); value != "fixture changed caf\u00e9 \u03a9 \U0001f4a1" || err != nil {
			t.Fatalf("new explicit clipboard request did not retrieve the new offer: %v", err)
		}
	}
	if os.Getenv("MINION_RDP_FIXTURE_EXTENDED_POINTER") != "" {
		for _, event := range []struct {
			label string
			args  ops.RDPInputArgs
			check int
			color color.RGBA
		}{
			{"wheel up", ops.RDPInputArgs{Kind: "wheel", X: 180, Y: 36, Delta: 1}, 180, color.RGBA{0x7d, 0x5b, 0xbe, 255}},
			{"wheel down", ops.RDPInputArgs{Kind: "wheel", X: 196, Y: 36, Delta: -1}, 196, color.RGBA{0x59, 0xbc, 0x8d, 255}},
			{"drag press", ops.RDPInputArgs{Kind: "down", X: 200, Y: 36, Button: "left"}, 0, color.RGBA{}},
			{"drag move", ops.RDPInputArgs{Kind: "move", X: 212, Y: 36}, 0, color.RGBA{}},
			{"drag release", ops.RDPInputArgs{Kind: "up", X: 212, Y: 36, Button: "left"}, 212, color.RGBA{0xea, 0x91, 0xc8, 255}},
		} {
			if result := client.Input(event.args); result.Outcome != ops.OutcomeDelivered {
				t.Fatalf("%s failed: %+v", event.label, result)
			}
			if event.check != 0 {
				checkPatch(event.label, event.check, event.color)
			}
		}
	}
	if os.Getenv("MINION_FIXTURE_NO_CLIPBOARD") == "" {
		clip := client.WriteClipboard("minion wrote caf\u00e9 \u03a9 \U0001f4a1")
		if clip.Outcome != ops.OutcomeDelivered || clip.Note != "Clipboard offered." {
			t.Fatalf("clipboard offer failed: %+v", clip)
		}
		checkPatch("remote clipboard consumption", 132, color.RGBA{0x4a, 0xbd, 0xe6, 255})
		if got, err := client.ReadClipboard(); err != nil || got != "fixture echoed caf\u00e9 \u03a9 \U0001f4a1" {
			t.Fatalf("remote clipboard echo request failed: %v", err)
		}
	}
	cancel()
	if err := client.Pump(time.Millisecond); ErrorCode(err) != "disconnected" {
		t.Fatalf("cancellation did not disconnect: %v", err)
	}
}

func TestRDPAggregateGraphicsBudget(t *testing.T) {
	c := &Client{}
	g := newGraphics(c)
	g.ResetGraphics(320, 240)
	g.CreateSurface(1, 320, 240)
	rect := image.Rect(0, 0, 20, 20)
	g.SurfaceToCache(1, rect, 1)
	g.SurfaceToCache(1, rect, 1)
	g.StoreGlyph(1, 1, rect)
	if g.pixels != 320*240+800 {
		t.Fatal("slots counted incorrectly")
	}
	g.EvictCache(1)
	g.DeleteSurface(1)
	if g.pixels != 400 {
		t.Fatal("failed to reclaim released slots")
	}
	g.ResetGraphics(320, 240)
	if g.pixels != 400 {
		t.Fatal("lost retained glyph accounting")
	}
	g.pixels = surfacePixels - 5
	g.CreateSurface(2, 320, 240)
	if c.failure == nil || len(g.surfaces) != 0 {
		t.Fatal("allocated beyond the aggregate budget")
	}
	other := &Client{}
	h := newGraphics(other)
	h.CreateSurface(1, 320, 240)
	if other.failure != nil || len(h.surfaces) != 1 {
		t.Fatal("failure spread to a different desktop")
	}
}
