package ops

import (
	"reflect"
	"regexp"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Managed package operations of an Android Worker (AND-12, AND-14): list the
// installed packages, hide and unhide one, disable and enable one where a
// backend supports it, and report the power state, through the Android
// controller that holds device owner (android/controller). The Hub signs
// every operation for the Worker's enrolled controller when it routes it
// (proto/controller.go), so only the Hub's decision runs it: a session on the
// device (its terminals run as the Minion app) can neither invoke the
// controller nor read its keys. Unlike the legacy on-device adb bridge
// (adb_*) it works on a shared Worker and needs no debugging.
//
// It needs the action app_install (an administrator and the Worker's owner
// hold it, an API key only when its scope names it) and a person or a key at
// the Hub: a session of another Worker is refused, even with apps_install.
const OpDevicePackages = "device_packages"

// The actions of device_packages.
const (
	DevicePackagesList    = "list"
	DevicePackagesHide    = "hide"
	DevicePackagesUnhide  = "unhide"
	DevicePackagesDisable = "disable"
	DevicePackagesEnable  = "enable"
	DevicePackagesPower   = "power"
)

// The backends of a device_packages result.
const (
	// DeviceBackendOwner is the controller's device owner authority
	// (DevicePolicyManager).
	DeviceBackendOwner = "device_owner"
)

// Outcomes of a device_packages result.
const (
	DevicePackagesOK          = "ok"
	DevicePackagesRefused     = "refused"
	DevicePackagesUnsupported = "unsupported"
	DevicePackagesFailed      = "failed"
)

// Reason codes of a device_packages result.
const (
	DeviceReasonNoController   = "controller_not_enrolled"
	DeviceReasonUnreachable    = "controller_unreachable"
	DeviceReasonNotOwner       = "controller_not_device_owner"
	DeviceReasonProtected      = "protected_package"
	DeviceReasonNotInstalled   = "not_installed"
	DeviceReasonBackend        = "unsupported_by_backend"
	DeviceReasonAuthorization  = "authorization_refused"
	DeviceReasonUnverified     = "result_unverified"
	DeviceReasonSessionCaller  = "session_caller"
	DeviceReasonPlatform       = "platform_refused"
	DeviceReasonNoHubSigner    = "hub_cannot_sign"
	DeviceReasonControllerBusy = "controller_busy"
)

// DevicePackagesMaxListed bounds the packages one list returns.
const DevicePackagesMaxListed = 2000

var devicePackageName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)

// DevicePackagesArgs are the arguments of device_packages.
type DevicePackagesArgs struct {
	// WorkerID names the Android Worker; required through the Hub.
	WorkerID string `json:"worker_id,omitempty"`
	// Action is list, hide, unhide, disable, enable or power.
	Action string `json:"action"`
	// Package names the package of hide, unhide, disable and enable.
	Package string `json:"package,omitempty"`
	// OpID names the operation; the Hub sets one when it is empty.
	OpID string `json:"op_id,omitempty"`
	// Authorization is the Hub's signed authorization for the Worker's
	// controller. The Hub sets it when it routes the op; a caller's value is
	// replaced.
	Authorization *proto.ControllerAuthorization `json:"authorization,omitempty"`
}

// DevicePackageActionNeedsPackage reports whether action names a package.
func DevicePackageActionNeedsPackage(action string) bool {
	switch action {
	case DevicePackagesHide, DevicePackagesUnhide, DevicePackagesDisable, DevicePackagesEnable:
		return true
	}
	return false
}

// ValidDevicePackageName reports whether s is an Android package name.
func ValidDevicePackageName(s string) bool { return len(s) <= 255 && devicePackageName.MatchString(s) }

// Validate checks the Worker id, the action and the package.
func (a DevicePackagesArgs) Validate() error {
	if a.WorkerID != "" && !ValidUUIDv7(a.WorkerID) {
		return invalid("worker_id", "must be a UUIDv7")
	}
	switch a.Action {
	case DevicePackagesList, DevicePackagesPower:
		if a.Package != "" {
			return invalid("package", "is not taken by %s", a.Action)
		}
	case DevicePackagesHide, DevicePackagesUnhide, DevicePackagesDisable, DevicePackagesEnable:
		if !ValidDevicePackageName(a.Package) {
			return invalid("package", "must be an Android package name such as org.example.app")
		}
	default:
		return invalid("action", "must be list, hide, unhide, disable, enable or power")
	}
	if a.OpID != "" && !ValidUUIDv7(a.OpID) {
		return invalid("op_id", "must be a UUIDv7")
	}
	return nil
}

// DevicePackage is one installed package as the controller reads it.
type DevicePackage struct {
	Package     string `json:"package"`
	VersionCode int64  `json:"version_code,omitempty"`
	VersionName string `json:"version_name,omitempty"`
	// Hidden is the device owner's hidden state; Enabled the package
	// manager's enabled state; both absent when unknown.
	Hidden  *bool `json:"hidden,omitempty"`
	Enabled *bool `json:"enabled,omitempty"`
	System  bool  `json:"system,omitempty"`
	// State is installed, hidden (by the device owner) or
	// retained_uninstalled (removed, data kept; Gate B #15).
	State string `json:"state,omitempty"`
}

// DevicePower is the power state the controller reads.
type DevicePower struct {
	BatteryPercent *int  `json:"battery_percent,omitempty"`
	Charging       *bool `json:"charging,omitempty"`
	PowerSave      *bool `json:"power_save,omitempty"`
	DeviceIdle     *bool `json:"device_idle,omitempty"`
	Interactive    *bool `json:"interactive,omitempty"`
}

// DevicePackagesResult is the result of device_packages: the backend that
// acted, the effective outcome with its reason, the package's state after
// it (hide, unhide, disable, enable), the list or the power state.
type DevicePackagesResult struct {
	OpID    string `json:"op_id"`
	Action  string `json:"action"`
	Package string `json:"package,omitempty"`
	// Backend is device_owner, or "" when nothing acted.
	Backend    string `json:"backend,omitempty"`
	Outcome    string `json:"outcome"`
	ReasonCode string `json:"reason_code,omitempty"`
	Reason     string `json:"reason,omitempty"`
	// Effective is the package's state read after the action.
	Effective *DevicePackage  `json:"effective,omitempty"`
	Packages  []DevicePackage `json:"packages,omitempty"`
	Truncated bool            `json:"truncated,omitempty"`
	Power     *DevicePower    `json:"power,omitempty"`
	// Verified says that the Hub verified the controller's signed result
	// against the enrolled key; an outcome that is not verified is never
	// claimed as done (Outcome is then failed with result_unverified).
	Verified bool `json:"verified"`
	// Controller is the controller's signed result as the Worker relayed
	// it.
	Controller *proto.ControllerSigned `json:"controller,omitempty"`
	// Canonical is the complete result exactly as the controller wrote it
	// (Gate B #7): JSON bytes of every member above except verified,
	// canonical and controller. The controller's signed result carries their
	// SHA-256 (result_sha256); the Hub believes only these bytes
	// (controllerauth.CanonicalResultDigest).
	Canonical []byte `json:"canonical,omitempty"`
}

func init() {
	Register(Op{
		Name: OpDevicePackages,
		Summary: "List, hide, unhide, disable or enable packages, or read the power state, of an Android Worker through its " +
			"enrolled controller (device owner), authorized by the Hub; works with shared sessions, never from a session.",
		Scope: ScopeWorker, Actions: MustActionSet(ActionAppInstall), Mutates: true,
		Args: reflect.TypeFor[DevicePackagesArgs](), Result: reflect.TypeFor[DevicePackagesResult](),
	})
}

// DevicePackagesAuditDetail is the detail of the Hub's audit row of a
// device_packages call (gate B finding 16): the action, the package, the
// backend, the reason code of an outcome other than ok and whether the
// controller's result was verified. Every value is one word of the audit
// grammar and the whole stays within appInstallAuditBudget.
func DevicePackagesAuditDetail(r DevicePackagesResult) string {
	word := func(s string, n int) string {
		out := make([]rune, 0, n)
		for _, c := range s {
			if len(out) == n {
				break
			}
			switch {
			case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '.', c == '-':
				out = append(out, c)
			default:
				out = append(out, '_')
			}
		}
		if len(out) == 0 {
			return "none"
		}
		return string(out)
	}
	d := "action=" + word(r.Action, 16)
	if r.Package != "" {
		d += " package=" + word(r.Package, 100)
	}
	if r.Backend != "" {
		d += " backend=" + word(r.Backend, 16)
	}
	if r.Outcome != DevicePackagesOK && r.ReasonCode != "" {
		d += " reason_code=" + word(r.ReasonCode, 32)
	}
	if r.Verified {
		return d + " verified=true"
	}
	return d + " verified=false"
}

// DevicePackagesAuditOutcome is the audit outcome of a device_packages
// result: success for a verified ok, else refused, unsupported or failed (an
// unverified ok, or no outcome, is failed).
func DevicePackagesAuditOutcome(r DevicePackagesResult, success string) string {
	switch r.Outcome {
	case DevicePackagesOK:
		if r.Verified {
			return success
		}
	case DevicePackagesRefused, DevicePackagesUnsupported:
		return r.Outcome
	}
	return DevicePackagesFailed
}
