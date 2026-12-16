package workers

// The dedicated-device provisioning QR code (plan "One-time setup and
// authority" item 2): an administrator makes one on Add worker; a new
// Android device scans it in its setup wizard (fully managed device
// enrollment). A device that is already set up becomes hands-off from the
// Minion app instead (controller_handsoff, app_jobs_controller.go). Android downloads the controller from the verified source the
// code names, checks its digest and signer and makes it device owner; the
// controller then downloads the signed Worker APK the code names, checks it,
// installs it and joins it to this Hub with the code's single-use invitation
// code (approved at once, owned by the administrator), and binds its own key
// with the code's single-use binding secret (app_jobs_controller.go). No
// second approval and nothing to type.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/controllerauth"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/version"
)

// The controller package (android/controller) and its device admin receiver.
const (
	ControllerPackage   = "cc.nasz.minion.controller"
	ControllerComponent = ControllerPackage + "/.AdminReceiver"
	// ProvisioningValidity is how long a provisioning QR code works.
	ProvisioningValidity = 24 * time.Hour
)

// Keys of the admin extras bundle the controller reads (ProvisioningExtras.kt).
const (
	ExtraHub          = "minion.hub"
	ExtraCode         = "minion.code"
	ExtraHubRoot      = "minion.hub_root"
	ExtraBinding      = "minion.binding"
	ExtraWorkerURL    = "minion.worker_url"
	ExtraWorkerSHA256 = "minion.worker_sha256"
	ExtraSignerSHA256 = "minion.signer_sha256"
	ExtraTag          = "minion.tag"
)

// ProvisioningInput is what goes into one provisioning QR code.
type ProvisioningInput struct {
	HubURL  string
	Code    string
	HubRoot ed25519.PublicKey
	Binding string
	Sources version.AndroidSources
	// SignerSHA256 is the release certificate's SHA-256 (hex).
	SignerSHA256 string
}

func b64url(hexDigest string) (string, error) {
	b, err := hex.DecodeString(hexDigest)
	if err != nil || len(b) != 32 {
		return "", errors.New("not a SHA-256 digest")
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// ProvisioningQRText is the JSON text of the provisioning QR code that
// Android's setup wizard reads (fully managed device enrollment).
func ProvisioningQRText(in ProvisioningInput) (string, error) {
	if identity.ValidateJoinHubURL(in.HubURL) != nil || in.Code == "" || len(in.HubRoot) != ed25519.PublicKeySize ||
		in.Binding == "" || !strings.HasPrefix(in.Sources.ControllerURL, "https://") ||
		!strings.HasPrefix(in.Sources.WorkerURL, "https://") || !controllerauth.ValidDigest(in.Sources.WorkerSHA256) {
		return "", errors.New("the provisioning code needs a Hub address, a code, the Hub root, a binding and https sources")
	}
	pkg, err := b64url(in.Sources.ControllerSHA256)
	if err != nil {
		return "", err
	}
	sig, err := b64url(in.SignerSHA256)
	if err != nil {
		return "", err
	}
	doc := map[string]any{
		"android.app.extra.PROVISIONING_DEVICE_ADMIN_COMPONENT_NAME":            ControllerComponent,
		"android.app.extra.PROVISIONING_DEVICE_ADMIN_PACKAGE_DOWNLOAD_LOCATION": in.Sources.ControllerURL,
		"android.app.extra.PROVISIONING_DEVICE_ADMIN_PACKAGE_CHECKSUM":          pkg,
		"android.app.extra.PROVISIONING_DEVICE_ADMIN_SIGNATURE_CHECKSUM":        sig,
		"android.app.extra.PROVISIONING_LEAVE_ALL_SYSTEM_APPS_ENABLED":          true,
		"android.app.extra.PROVISIONING_ADMIN_EXTRAS_BUNDLE": map[string]string{
			ExtraHub:          strings.TrimRight(in.HubURL, "/"),
			ExtraCode:         in.Code,
			ExtraHubRoot:      base64.StdEncoding.EncodeToString(in.HubRoot),
			ExtraBinding:      in.Binding,
			ExtraWorkerURL:    in.Sources.WorkerURL,
			ExtraWorkerSHA256: in.Sources.WorkerSHA256,
			ExtraSignerSHA256: in.SignerSHA256,
			ExtraTag:          in.Sources.Tag,
		},
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// codeMaker makes invitation codes; *Invitations implements it.
type codeMaker interface {
	CreateCode(ctx context.Context, caller InvitationCaller, a CodeCreateArgs) (CodeCreated, error)
}

// bindingStore stores the bindings; *store.Store implements it.
type bindingStore interface {
	CreateControllerBinding(ctx context.Context, r store.ControllerBindingRow) error
}

// ControllerProvisioner makes provisioning QR codes.
type ControllerProvisioner struct {
	Codes   codeMaker
	Store   bindingStore
	Root    func() (ed25519.PublicKey, error)
	Sources func(ctx context.Context) (version.AndroidSources, error)
	Now     func() time.Time
}

// ControllerProvisioning is one made provisioning QR code.
type ControllerProvisioning struct {
	QRText    string
	BindingID string
	ExpiresAt time.Time
	PairingID string
	Sources   version.AndroidSources
}

// ErrProvisioningAdmin: only an administrator makes a provisioning code.
var ErrProvisioningAdmin = errors.New("only an administrator can make a provisioning code for a dedicated device")

// Provision makes one provisioning QR code for hubURL as caller (an
// administrator): the verified sources first (nothing is made without them),
// then a single-use invitation code that approves the Worker at once and the
// single-use binding for the controller key.
func (p *ControllerProvisioner) Provision(ctx context.Context, caller InvitationCaller, hubURL string) (ControllerProvisioning, error) {
	if !caller.Admin || caller.ActingAs != "" {
		return ControllerProvisioning{}, ErrProvisioningAdmin
	}
	if p.Codes == nil || p.Store == nil || p.Root == nil || p.Sources == nil {
		return ControllerProvisioning{}, errors.New("this Hub cannot make provisioning codes")
	}
	if identity.ValidateJoinHubURL(hubURL) != nil {
		return ControllerProvisioning{}, errors.New("the Hub does not know the address devices use to reach it (set MINION_PUBLIC_URL)")
	}
	src, err := p.Sources(ctx)
	if err != nil {
		return ControllerProvisioning{}, err
	}
	root, err := p.Root()
	if err != nil {
		return ControllerProvisioning{}, err
	}
	now := time.Now
	if p.Now != nil {
		now = p.Now
	}
	code, err := p.Codes.CreateCode(ctx, caller, CodeCreateArgs{Label: "Dedicated Android device", Validity: ProvisioningValidity,
		ApproveAtOnce: true, MaxUses: 1})
	if err != nil {
		return ControllerProvisioning{}, err
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return ControllerProvisioning{}, err
	}
	binding := base64.RawURLEncoding.EncodeToString(secret)
	expires := code.ExpiresAt
	if expires.IsZero() {
		expires = now().Add(ProvisioningValidity)
	}
	id := ops.NewUUIDv7()
	if err := p.Store.CreateControllerBinding(ctx, store.ControllerBindingRow{ID: id, SecretHash: controllerauth.HashBinding(binding),
		OwnerID: caller.UserID, CreatedBy: caller.Actor, CreatedAt: now(), ExpiresAt: expires}); err != nil {
		return ControllerProvisioning{}, err
	}
	text, err := ProvisioningQRText(ProvisioningInput{HubURL: hubURL, Code: code.Code.String(), HubRoot: root, Binding: binding,
		Sources: src, SignerSHA256: version.AndroidSigningCertSHA256})
	if err != nil {
		return ControllerProvisioning{}, err
	}
	return ControllerProvisioning{QRText: text, BindingID: id, ExpiresAt: expires, PairingID: code.PairingID, Sources: src}, nil
}
