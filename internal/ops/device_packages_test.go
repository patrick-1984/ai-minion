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
	if f := need(OpAppInstall, AppInstallArgs{Path: "a.apk", Unattended: true}); !slices.Contains(f, proto.FeatureAndroidControllerV1) {
		t.Fatalf("unattended app_install needs %v", f)
	}
	if f := need(OpAppInstall, AppInstallArgs{Path: "a.apk"}); slices.Contains(f, proto.FeatureAndroidControllerV1) {
		t.Fatalf("plain app_install needs %v", f)
	}
}
