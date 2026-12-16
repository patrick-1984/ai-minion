package workers

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/controllerauth"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/version"
)

type fakeProvCodes struct {
	made []CodeCreateArgs
}

func (f *fakeProvCodes) CreateCode(_ context.Context, _ InvitationCaller, a CodeCreateArgs) (CodeCreated, error) {
	f.made = append(f.made, a)
	return CodeCreated{ID: "i-1", PairingID: "ABCD", Code: identity.NewPairingCode(), ExpiresAt: time.Now().Add(a.Validity),
		ApproveAtOnce: a.ApproveAtOnce, MaxUses: 1}, nil
}

type fakeBindings struct{ rows []store.ControllerBindingRow }

func (f *fakeBindings) CreateControllerBinding(_ context.Context, r store.ControllerBindingRow) error {
	f.rows = append(f.rows, r)
	return nil
}

// Plan item 2: an administrator's provisioning QR code names the verified
// controller source (download address, package digest, release signer) and
// carries the enrollment binding: the Hub, a single-use invitation code that
// approves at once, the Hub root and the single-use binding secret, whose
// hash alone the Hub stores, with the verified Worker source.
func TestProvisioningQRCode(t *testing.T) {
	root, _, _ := ed25519.GenerateKey(rand.Reader)
	codes, bindings := &fakeProvCodes{}, &fakeBindings{}
	src := version.AndroidSources{Tag: "v0.36.0", WorkerURL: "https://example.com/w.apk", WorkerSHA256: strings.Repeat("a", 64),
		ControllerURL: "https://example.com/c.apk", ControllerSHA256: strings.Repeat("b", 64)}
	p := &ControllerProvisioner{Codes: codes, Store: bindings, Root: func() (ed25519.PublicKey, error) { return root, nil },
		Sources: func(context.Context) (version.AndroidSources, error) { return src, nil }}
	admin := InvitationCaller{UserID: "u-admin", Actor: "u-admin", Admin: true}
	if _, err := p.Provision(context.Background(), InvitationCaller{UserID: "u-bob", Actor: "u-bob"}, "https://hub.example.com"); !errors.Is(err, ErrProvisioningAdmin) {
		t.Fatalf("non-admin: %v", err)
	}
	got, err := p.Provision(context.Background(), admin, "https://hub.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if len(codes.made) != 1 || !codes.made[0].ApproveAtOnce || codes.made[0].MaxUses != 1 || codes.made[0].Validity != ProvisioningValidity {
		t.Fatalf("code = %+v", codes.made)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(got.QRText), &doc); err != nil {
		t.Fatal(err)
	}
	pkg, _ := base64.RawURLEncoding.DecodeString(doc["android.app.extra.PROVISIONING_DEVICE_ADMIN_PACKAGE_CHECKSUM"].(string))
	sig, _ := base64.RawURLEncoding.DecodeString(doc["android.app.extra.PROVISIONING_DEVICE_ADMIN_SIGNATURE_CHECKSUM"].(string))
	if doc["android.app.extra.PROVISIONING_DEVICE_ADMIN_COMPONENT_NAME"] != "cc.nasz.minion.controller/.AdminReceiver" ||
		doc["android.app.extra.PROVISIONING_DEVICE_ADMIN_PACKAGE_DOWNLOAD_LOCATION"] != src.ControllerURL ||
		strings.Repeat("bb", 32) != hexOf(pkg) || version.AndroidSigningCertSHA256 != hexOf(sig) {
		t.Fatalf("doc = %v", doc)
	}
	extras := doc["android.app.extra.PROVISIONING_ADMIN_EXTRAS_BUNDLE"].(map[string]any)
	if extras[ExtraHub] != "https://hub.example.com" || extras[ExtraWorkerURL] != src.WorkerURL || extras[ExtraWorkerSHA256] != src.WorkerSHA256 ||
		extras[ExtraHubRoot] != base64.StdEncoding.EncodeToString(root) || extras[ExtraCode] == "" || extras[ExtraSignerSHA256] != version.AndroidSigningCertSHA256 {
		t.Fatalf("extras = %v", extras)
	}
	secret, _ := extras[ExtraBinding].(string)
	if len(bindings.rows) != 1 || bindings.rows[0].SecretHash != controllerauth.HashBinding(secret) || bindings.rows[0].OwnerID != "u-admin" ||
		strings.Contains(bindings.rows[0].SecretHash, secret) || got.BindingID != bindings.rows[0].ID {
		t.Fatalf("binding = %+v", bindings.rows)
	}
	// The whole code fits a QR code.
	if len(got.QRText) > 2000 {
		t.Fatalf("the QR text is %d bytes", len(got.QRText))
	}
	// Without verified sources nothing is made.
	p.Sources = func(context.Context) (version.AndroidSources, error) {
		return version.AndroidSources{}, errors.New("no controller APK")
	}
	if _, err := p.Provision(context.Background(), admin, "https://hub.example.com"); err == nil || len(codes.made) != 1 || len(bindings.rows) != 1 {
		t.Fatalf("without sources: %v, %d codes, %d bindings", err, len(codes.made), len(bindings.rows))
	}
}

func hexOf(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, 2*len(b))
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&15])
	}
	return string(out)
}
