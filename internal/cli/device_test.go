package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func runDevice(t *testing.T, deps opsDeps, args ...string) (string, error) {
	t.Helper()
	root := &cobra.Command{Use: "minion", SilenceUsage: true, SilenceErrors: true}
	addDeviceCommands(root, deps)
	addAppsCommands(root, deps)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

// AND-12: device packages hide sends one device_packages with the action and
// the package; a verified ok exits 0 and names the backend and the effective
// state; an unverified ok is not claimed; unsupported exits 3.
func TestDevicePackagesCommand(t *testing.T) {
	id := ops.NewUUIDv7()
	hidden := true
	res := ops.DevicePackagesResult{Action: "hide", Package: "org.example.notepad", Backend: ops.DeviceBackendOwner,
		Outcome: ops.DevicePackagesOK, Verified: true, Effective: &ops.DevicePackage{Package: "org.example.notepad", Hidden: &hidden}}
	b := &fakeOpsBackend{call: func(string, json.RawMessage) (json.RawMessage, error) { return json.Marshal(res) }}
	out, err := runDevice(t, appsDeps(b), "device", "packages", "hide", "org.example.notepad", "--target", id)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	c := b.last(t)
	var a ops.DevicePackagesArgs
	if c.Op != ops.OpDevicePackages || json.Unmarshal(c.Args, &a) != nil || a.WorkerID != id || a.Action != "hide" ||
		a.Package != "org.example.notepad" || a.Authorization != nil {
		t.Fatalf("call = %s %s", c.Op, c.Args)
	}
	for _, want := range []string{"outcome: ok (backend device_owner)", "org.example.notepad: hidden"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	res.Verified = false
	if _, err := runDevice(t, appsDeps(b), "device", "packages", "hide", "org.example.notepad", "--target", id); exitCodeOf(err) != ExitError {
		t.Fatalf("unverified exit = %v", err)
	}
	res = ops.DevicePackagesResult{Action: "disable", Outcome: ops.DevicePackagesUnsupported, ReasonCode: ops.DeviceReasonBackend}
	if _, err := runDevice(t, appsDeps(b), "device", "packages", "disable", "org.example.notepad", "--target", id); exitCodeOf(err) != 3 {
		t.Fatalf("unsupported exit = %v", err)
	}
	var ue *usageError
	if _, err := runDevice(t, appsDeps(b), "device", "packages", "hide", "--target", id); !errors.As(err, &ue) {
		t.Fatalf("missing package = %v", err)
	}
	if _, err := runDevice(t, appsDeps(b), "device", "packages", "hide", "notepad", "--target", id); !errors.As(err, &ue) {
		t.Fatalf("bad package = %v", err)
	}
	res = ops.DevicePackagesResult{Action: "power", Outcome: ops.DevicePackagesOK, Verified: true}
	if out, err := runDevice(t, appsDeps(b), "device", "power", "--target", id); err != nil || !strings.Contains(out, "outcome: ok") {
		t.Fatalf("power = %v\n%s", err, out)
	}
}

// D11: apps install --unattended asks for an install through the controller.
func TestAppsInstallUnattended(t *testing.T) {
	id := ops.NewUUIDv7()
	b := &fakeOpsBackend{call: func(string, json.RawMessage) (json.RawMessage, error) {
		return json.Marshal(ops.AppInstallResult{Outcome: ops.AppInstallInstalling})
	}}
	sum := strings.Repeat("ab", 32)
	if out, err := runDevice(t, appsDeps(b), "apps", "install", "--target", id, "n.apk", "--unattended", "--sha256", sum); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var a ops.AppInstallArgs
	if c := b.last(t); json.Unmarshal(c.Args, &a) != nil || a.Intent != ops.AppInstallUnattendedPrefix+ops.AppInstallIntentInstall || !a.IsUnattended() ||
		a.Path != "" || a.AllowNew || a.UnattendedPath != "n.apk" || a.SHA256 != sum || a.Validate() != nil {
		t.Fatalf("args = %s", c.Args)
	}
}

// Re-check B residual 15: the CLI shows the controller's package state; a
// retained-uninstalled record never reads as visible or enabled.
func TestDevicePackageStateText(t *testing.T) {
	yes, no := true, false
	if got := packageState(ops.DevicePackage{State: "retained_uninstalled", Hidden: &no, Enabled: &yes}); got != "not installed (data retained)" {
		t.Fatalf("retained = %q", got)
	}
	if got := packageState(ops.DevicePackage{State: "hidden", Hidden: &yes, Enabled: &yes}); got != "hidden, enabled" {
		t.Fatalf("hidden = %q", got)
	}
	if got := packageState(ops.DevicePackage{State: "hidden"}); got != "hidden" {
		t.Fatalf("hidden without flags = %q", got)
	}
}

// Recheck residual 03: without --sha256 the CLI asks the Worker for the
// file's digest first and installs bound to it.
func TestAppsInstallAsksForTheDigest(t *testing.T) {
	id := ops.NewUUIDv7()
	sum := strings.Repeat("cd", 32)
	b := &fakeOpsBackend{call: func(op string, args json.RawMessage) (json.RawMessage, error) {
		if op == ops.OpAppInstallStatus {
			var a ops.AppInstallStatusArgs
			if json.Unmarshal(args, &a) != nil || a.Hash != "dir/n.apk" || a.WorkerID != id {
				t.Errorf("status args = %s", args)
			}
			return json.Marshal(ops.AppInstallStatus{Hashed: &ops.AppInstallFile{Path: a.Hash, Size: 3, SHA256: sum}})
		}
		return json.Marshal(ops.AppInstallResult{Outcome: ops.AppInstallInstalling})
	}}
	if out, err := runDevice(t, appsDeps(b), "apps", "install", "--target", id, "dir/n.apk", "--unattended"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var a ops.AppInstallArgs
	if c := b.last(t); c.Op != ops.OpAppInstall || json.Unmarshal(c.Args, &a) != nil || a.SHA256 != sum || a.APKPath() != "dir/n.apk" {
		t.Fatalf("install args = %s", c.Args)
	}
}
