package web

// Dedicated Android device (plan "One-time setup and authority" item 2): an
// administrator's one action on Add worker makes the provisioning QR code of
// a fully managed device (workers.ControllerProvisioner). The answer shows
// the code to scan in Android's setup wizard, what it installs and until
// when it works; nothing else is asked.

import (
	"context"
	"html/template"
	"net/http"
	"sync/atomic"

	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/qr"
)

// AndroidReleaseTag is the full release whose signed Android APKs (the
// Worker and the controller) a provisioning QR code names: the release this
// Hub build serves, "" for a development build.
func AndroidReleaseTag() string { return installerTag() }

// pathAddWorkerDedicated is the post that makes a provisioning QR code.
const pathAddWorkerDedicated = pathAddWorker + "/dedicated-android"

// ControllerProvisioner makes provisioning QR codes;
// *workers.ControllerProvisioner implements it.
type ControllerProvisioner interface {
	Provision(ctx context.Context, caller workers.InvitationCaller, hubURL string) (workers.ControllerProvisioning, error)
}

type provisionerBox struct{ p ControllerProvisioner }

var controllerProvisioner atomic.Pointer[provisionerBox]

// SetControllerProvisioner connects the Add worker page to the provisioning
// service (nil disconnects it). The returned function disconnects p again
// while it is still the connected service.
func SetControllerProvisioner(p ControllerProvisioner) (release func()) {
	if p == nil {
		controllerProvisioner.Store(nil)
		return func() {}
	}
	b := &provisionerBox{p: p}
	controllerProvisioner.Store(b)
	return func() { controllerProvisioner.CompareAndSwap(b, nil) }
}

// dedicatedCreated is what the dedicated_created fragment renders.
type dedicatedCreated struct {
	SVG              template.HTML
	Text             string
	Expires          string
	Tag              string
	ControllerSHA256 string
	WorkerSHA256     string
	PairingID        string
}

func handleAddWorkerDedicated(w http.ResponseWriter, r *http.Request, _ OpCaller, u pageUser) {
	b := controllerProvisioner.Load()
	caller, ok := keyCaller(r)
	if b == nil || !ok {
		writeResultError(w, "This Hub cannot make provisioning codes.")
		return
	}
	if !u.Admin || caller.ActingAs != "" {
		writeResultError(w, workers.ErrProvisioningAdmin.Error()+".")
		return
	}
	server := usableHubURL(r)
	if server == "" {
		writeResultError(w, noHubAddressText)
		return
	}
	res, err := b.p.Provision(r.Context(), caller, server)
	if err != nil {
		// An administrator's page: the reason is shown (the release check's
		// own words, never a credential).
		writeResultError(w, "No provisioning code was made: "+proto.SafeText(err.Error(), 300))
		return
	}
	c, err := qr.Encode(res.QRText)
	if err != nil {
		writeResultError(w, "The provisioning code is too long for a QR code.")
		return
	}
	expires := ops.Timestamp(res.ExpiresAt)
	writeFragmentTemplate(w, addWorkerFragments(), "dedicated_created", dedicatedCreated{
		// The SVG has no script, style or link, and escapes its label.
		SVG:  template.HTML(c.SVG("Provisioning QR code of a dedicated Android device")), //nolint:gosec // drawn by internal/qr
		Text: res.QRText, Expires: formatTime(&expires, "never"), Tag: res.Sources.Tag,
		ControllerSHA256: res.Sources.ControllerSHA256, WorkerSHA256: res.Sources.WorkerSHA256, PairingID: res.PairingID,
	})
}

func init() {
	RegisterRoute(Route{Pattern: "POST " + pathAddWorkerDedicated, Handler: userRoute(handleAddWorkerDedicated)})
}
