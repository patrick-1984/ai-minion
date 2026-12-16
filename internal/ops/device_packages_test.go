package ops

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// AND-12: the arguments of device_packages; AND-05 (D11): an unattended
// app_install and every device_packages need a Worker that relays to the
// controller, so an older Worker never turns them into something else.
func TestDevicePackagesArgsAndFeatures(t *testing.T) {
	w := NewUUIDv7()
	for _, a := range []DevicePackagesArgs{
		{WorkerID: w, Action: DevicePackagesList},
		{WorkerID: w, Action: DevicePackagesPower},
		{WorkerID: w, Action: DevicePackagesHide, Package: "org.example.app"},
		{WorkerID: w, Action: DevicePackagesEnable, Package: "org.example.app", OpID: NewUUIDv7()},
	} {
		if err := a.Validate(); err != nil {
			t.Errorf("%+v: %v", a, err)
		}
	}
	for _, a := range []DevicePackagesArgs{
		{WorkerID: w, Action: "uninstall", Package: "org.example.app"},
		{WorkerID: w, Action: DevicePackagesHide},
		{WorkerID: w, Action: DevicePackagesHide, Package: "notepad"},
		{WorkerID: w, Action: DevicePackagesHide, Package: "org.example.app; rm -rf"},
		{WorkerID: w, Action: DevicePackagesList, Package: "org.example.app"},
		{WorkerID: "x", Action: DevicePackagesList},
		{WorkerID: w, Action: DevicePackagesList, OpID: "1"},
	} {
		if err := a.Validate(); err == nil {
			t.Errorf("%+v was accepted", a)
		}
	}
	need := func(op string, v any) []string {
		raw, _ := json.Marshal(v)
		return RequiredFeatures(op, raw)
	}
	if f := need(OpDevicePackages, DevicePackagesArgs{Action: "list"}); !slices.Contains(f, proto.FeatureAndroidControllerV1) {
		t.Fatalf("device_packages needs %v", f)
	}
	if f := need(OpAppInstall, AppInstallArgs{Path: "a.apk", Intent: AppInstallIntentInstall}.Unattended()); !slices.Contains(f, proto.FeatureAndroidControllerV1) {
		t.Fatalf("unattended app_install needs %v", f)
	}
	if f := need(OpAppInstall, AppInstallArgs{Path: "a.apk"}); slices.Contains(f, proto.FeatureAndroidControllerV1) {
		t.Fatalf("plain app_install needs %v", f)
	}
}

// legacyV0352AppInstallArgs is app_install's arguments type exactly as
// v0.35.2 decoded it (git show v0.35.2:internal/ops/apps.go): no intent and
// no unattended_path; unknown members are ignored by its REST dispatcher
// (api.decodeArgs), its forwarding daemon (agent.decodeAppArgs, plain
// json.Unmarshal) and its master lane, and each calls Validate.
type legacyV0352AppInstallArgs struct {
	WorkerID string `json:"worker_id,omitempty"`
	Path     string `json:"path"`
	AllowNew bool   `json:"allow_new,omitempty"`
}

// Validate is v0.35.2's AppInstallArgs.Validate.
func (a legacyV0352AppInstallArgs) Validate() error {
	if a.WorkerID != "" && !ValidUUIDv7(a.WorkerID) {
		return invalid("worker_id", "must be a UUIDv7")
	}
	return ValidAppInstallPath(a.Path)
}

// Gate B finding 1 (D19): an explicitly unattended install is refused by
// every older intermediary, never forwarded as an interactive install.
// v0.35.2 knows no intent and ignores unknown members, so the request has no
// path for it (and no allow_new); v0.35.3 refuses the unattended intent.
func TestUnattendedRefusedByOlderIntermediaries(t *testing.T) {
	w := NewUUIDv7()
	for _, intent := range []string{AppInstallIntentInstall, AppInstallIntentUpdateOnly, AppInstallIntentReinstall} {
		a := AppInstallArgsFor(w, "dir/a.apk", intent).Unattended()
		a.SubmissionID = "sub1"
		if err := a.Validate(); err != nil || !a.IsUnattended() || a.EffectiveIntent() != intent || a.APKPath() != "dir/a.apk" {
			t.Fatalf("%s: args = %+v, %v", intent, a, err)
		}
		raw, _ := json.Marshal(a)
		// The v0.35.2 REST dispatcher and forwarding daemon: decode into the
		// old type (unknown members dropped), then Validate.
		var old legacyV0352AppInstallArgs
		if err := json.Unmarshal(raw, &old); err != nil {
			t.Fatal(err)
		}
		if old.AllowNew {
			t.Fatalf("%s: a v0.35.2 decoder reads allow_new=true from %s", intent, raw)
		}
		if err := old.Validate(); err == nil {
			t.Fatalf("%s: a v0.35.2 decoder accepts %s (it would forward an interactive install)", intent, raw)
		}
		// v0.35.3 accepted only these intents.
		v0353 := map[string]bool{"": true, AppInstallIntentInstall: true, AppInstallIntentUpdateOnly: true, AppInstallIntentReinstall: true}
		if v0353[a.Intent] {
			t.Fatalf("a v0.35.3 decoder would accept intent %s", a.Intent)
		}
		// The current decoder reads the same request back.
		var back AppInstallArgs
		if err := json.Unmarshal(raw, &back); err != nil || back.Validate() != nil || back.APKPath() != "dir/a.apk" || !back.IsUnattended() {
			t.Fatalf("round trip = %+v", back)
		}
	}
	bad := []AppInstallArgs{
		{Path: "a.apk", Intent: AppInstallUnattendedPrefix},
		{Path: "a.apk", Intent: AppInstallUnattendedPrefix + AppInstallIntentInstall},
		{UnattendedPath: "a.apk", Intent: AppInstallUnattendedPrefix + AppInstallIntentInstall, AllowNew: true},
		{UnattendedPath: "a.apk", Intent: AppInstallIntentInstall},
		{UnattendedPath: "../a.apk", Intent: AppInstallUnattendedPrefix + AppInstallIntentInstall},
		{Intent: AppInstallUnattendedPrefix + AppInstallIntentInstall},
	}
	for _, a := range bad {
		if a.Validate() == nil {
			t.Fatalf("accepted %+v", a)
		}
	}
	// A plain install keeps its v1 form for older peers.
	if a := AppInstallArgsFor(w, "a.apk", AppInstallIntentInstall); a.Path != "a.apk" || !a.AllowNew || a.APKPath() != "a.apk" {
		t.Fatalf("plain = %+v", a)
	}
}
