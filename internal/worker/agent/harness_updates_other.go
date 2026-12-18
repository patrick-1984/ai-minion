//go:build !linux || android

package agent

import "context"

// The scheduled vendor updates run on Linux Workers only.
func harnessUpdatesSupported() bool { return false }

func findHarnessInstallations(context.Context) []harnessInstallation { return nil }

func runHarnessUpdater(context.Context, harnessInstallation) harnessUpdaterRun {
	return harnessUpdaterRun{}
}

func harnessLauncherVersion(context.Context, harnessInstallation) string { return "" }
