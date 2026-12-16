package cli

// `minion device packages list|hide|unhide|disable|enable` and `minion device
// power` (AND-12): managed package operations of an Android Worker through
// its enrolled controller (device owner), authorized and signed by the Hub,
// for the Worker's owner or an administrator (or an API key whose scope
// names app_install). The result names the backend that acted, the effective
// outcome and whether the Hub verified the controller's signed result.
//
// Exit status: 0 ok; 3 refused or unsupported; 1 failed or an error; 2
// usage.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func init() {
	Register(func(root *cobra.Command) {
		addDeviceCommands(root, defaultOpsDeps())
	})
}

func addDeviceCommands(root *cobra.Command, deps opsDeps) {
	device := &cobra.Command{
		Use:   "device",
		Short: "Manage the packages and read the power state of a managed Android Worker",
		Long: "Manage the packages of an Android Worker through its enrolled controller (a fully managed device " +
			"enrolled with the Hub's provisioning QR code), and read its power state. The Hub authorizes and signs " +
			"every operation; it works with shared sessions and needs no debugging. A session cannot run these.\n\n" +
			"Exit status: 0 ok; 3 refused or unsupported; 1 failed or error; 2 usage.",
		Args: noArgs, SilenceUsage: true, SilenceErrors: true,
	}
	packages := &cobra.Command{
		Use:   "packages",
		Short: "List, hide, unhide, disable or enable packages of a managed Android Worker",
		Args:  noArgs, SilenceUsage: true, SilenceErrors: true,
	}
	for _, c := range []struct{ action, short string }{
		{ops.DevicePackagesList, "List the installed packages with their version, hidden and enabled state"},
		{ops.DevicePackagesHide, "Hide a package (device owner): it stays installed but cannot run or be seen"},
		{ops.DevicePackagesUnhide, "Show a hidden package again"},
		{ops.DevicePackagesDisable, "Disable a package where a backend supports it (no backend does yet: unsupported, with the reason)"},
		{ops.DevicePackagesEnable, "Enable a disabled package where a backend supports it (no backend does yet: unsupported, with the reason)"},
	} {
		packages.AddCommand(newDeviceCmd(deps, c.action, c.short))
	}
	device.AddCommand(packages, newDeviceCmd(deps, ops.DevicePackagesPower, "Read the battery, charging, power save and idle state"))
	root.AddCommand(device)
}

func newDeviceCmd(deps opsDeps, action, short string) *cobra.Command {
	use := action
	if ops.DevicePackageActionNeedsPackage(action) {
		use += " <package>"
	}
	cmd := &cobra.Command{
		Use: use, Short: short, Args: cobra.MaximumNArgs(1), SilenceUsage: true, SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			a := ops.DevicePackagesArgs{Action: action}
			if ops.DevicePackageActionNeedsPackage(action) {
				if len(args) != 1 {
					return usagef("the package name is required, for example org.example.app")
				}
				a.Package = strings.TrimSpace(args[0])
			} else if len(args) != 0 {
				return usagef("%s takes no package", action)
			}
			if v, _ := cmd.Flags().GetString("target"); strings.TrimSpace(v) == "" {
				return usagef("--target <android-worker> is required")
			}
			op, _ := ops.Lookup(ops.OpDevicePackages)
			backend, _, err := pickBackend(cmd, deps, op)
			if err != nil {
				return err
			}
			if a.WorkerID, err = appsWorker(cmd, backend); err != nil {
				return err
			}
			if err := a.Validate(); err != nil {
				return usagef("%v", err)
			}
			raw, _ := json.Marshal(a)
			out, err := backend.Call(filesCtx(cmd), ops.OpDevicePackages, json.RawMessage(raw))
			if err != nil {
				return failure(cmd, printer{w: cmd.OutOrStdout()}, op, "", err)
			}
			var res ops.DevicePackagesResult
			if err := json.Unmarshal(out, &res); err != nil {
				return errors.New("the result of device_packages cannot be read")
			}
			return printDeviceResult(cmd, res)
		},
	}
	appsCommonFlags(cmd)
	return cmd
}

// deviceExitCode is the exit status of a result.
func deviceExitCode(res ops.DevicePackagesResult) int {
	switch res.Outcome {
	case ops.DevicePackagesOK:
		if res.Verified {
			return ExitOK
		}
		return ExitError
	case ops.DevicePackagesRefused, ops.DevicePackagesUnsupported:
		return 3
	}
	return ExitError
}

func printDeviceResult(cmd *cobra.Command, res ops.DevicePackagesResult) error {
	code := deviceExitCode(res)
	if asJSON, _ := cmd.Flags().GetBool(flagJSON); asJSON {
		res.Controller = nil
		b, _ := json.Marshal(res)
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(b))
	} else {
		w := cmd.OutOrStdout()
		line := "outcome: " + safeText(res.Outcome)
		if res.Backend != "" {
			line += " (backend " + safeText(res.Backend) + ")"
		}
		if res.Outcome == ops.DevicePackagesOK && !res.Verified {
			line += " (not verified)"
		}
		_, _ = fmt.Fprintln(w, line)
		if res.Reason != "" || res.ReasonCode != "" {
			_, _ = fmt.Fprintf(w, "reason: %s %s\n", safeText(res.ReasonCode), safeText(res.Reason))
		}
		if e := res.Effective; e != nil {
			_, _ = fmt.Fprintf(w, "%s: %s\n", safeText(e.Package), packageState(*e))
		}
		for _, p := range res.Packages {
			_, _ = fmt.Fprintf(w, "%s %s %s\n", safeText(p.Package), safeText(p.VersionName), packageState(p))
		}
		if res.Truncated {
			_, _ = fmt.Fprintln(w, "(the list is truncated)")
		}
		if p := res.Power; p != nil {
			_, _ = fmt.Fprintln(w, powerLine(*p))
		}
	}
	if code != ExitOK {
		return &exitCodeError{code}
	}
	return nil
}

func packageState(p ops.DevicePackage) string {
	// The controller's own classification first (Gate B #15): a package
	// uninstalled with its data kept is not installed, whatever its flags say.
	if p.State == "retained_uninstalled" {
		return "not installed (data retained)"
	}
	var parts []string
	if p.State == "hidden" && p.Hidden == nil {
		parts = append(parts, "hidden")
	}
	if p.Hidden != nil {
		parts = append(parts, map[bool]string{true: "hidden", false: "visible"}[*p.Hidden])
	}
	if p.Enabled != nil {
		parts = append(parts, map[bool]string{true: "enabled", false: "disabled"}[*p.Enabled])
	}
	if p.System {
		parts = append(parts, "system")
	}
	if len(parts) == 0 {
		return "state unknown"
	}
	return strings.Join(parts, ", ")
}

func powerLine(p ops.DevicePower) string {
	var parts []string
	if p.BatteryPercent != nil {
		parts = append(parts, fmt.Sprintf("battery %d%%", *p.BatteryPercent))
	}
	for _, f := range []struct {
		v        *bool
		yes, not string
	}{{p.Charging, "charging", "on battery"}, {p.PowerSave, "power save on", "power save off"},
		{p.DeviceIdle, "idle", "not idle"}, {p.Interactive, "screen on", "screen off"}} {
		if f.v != nil {
			parts = append(parts, map[bool]string{true: f.yes, false: f.not}[*f.v])
		}
	}
	if len(parts) == 0 {
		return "power: unknown"
	}
	return "power: " + strings.Join(parts, ", ")
}
