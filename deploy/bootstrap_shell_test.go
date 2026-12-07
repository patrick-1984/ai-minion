//go:build !windows

// Package deploy holds the deployment files; this test runs the shell harness of
// bootstrap.sh so that CI exercises the artifact-trust regressions (a forged or
// tampered cache is refused, the executed bytes come from a proven archive).
package deploy

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestBootstrapShellHarness(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	for _, tool := range []string{"sh", "curl", "tar", "awk", "sha256sum"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
	if _, err := exec.LookPath("busybox"); err != nil {
		if _, err := exec.LookPath("python3"); err != nil {
			t.Skip("neither busybox nor python3 is installed to serve the fake release")
		}
	}
	out, err := exec.Command("sh", "bootstrap_test.sh").CombinedOutput()
	if err != nil {
		t.Fatalf("bootstrap_test.sh failed: %v\n%s", err, out)
	}
}

// TestInstallShellHarness runs the tests of install.sh, the one-line installer.
func TestInstallShellHarness(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	for _, tool := range []string{"sh", "curl", "tar", "awk", "sed"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
	out, err := exec.Command("sh", "install_test.sh").CombinedOutput()
	if err != nil {
		t.Fatalf("install_test.sh failed: %v\n%s", err, out)
	}
}

// TestDeviceInstallShellHarness verifies asset selection and write boundaries
// without requiring an Android device or an ESP32.
func TestDeviceInstallShellHarness(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	for _, tool := range []string{"sh", "curl", "sha256sum", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
	out, err := exec.Command("sh", "device_install_test.sh").CombinedOutput()
	if err != nil {
		t.Fatalf("device_install_test.sh failed: %v\n%s", err, out)
	}
}

// install.ps1 -Join is refused as retired (epic E6) before anything is
// downloaded, and MINION_JOIN is not read. No PowerShell runs in this test.
func TestInstallPS1RefusesTheRetiredJoinToken(t *testing.T) {
	b, err := os.ReadFile("install.ps1")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	refuse := strings.Index(s, "if ($Join -or $AcceptUsage) {")
	download := strings.Index(s, "Invoke-RestMethod")
	if refuse < 0 || download < refuse || !strings.Contains(s, "were retired in v0.30.0") {
		t.Fatalf("install.ps1 must refuse -Join before it downloads (%d %d)", refuse, download)
	}
	if strings.Contains(s, "$env:MINION_JOIN") || strings.Contains(s, "--join") {
		t.Fatal("install.ps1 still reads the join token or passes --join on")
	}
}

// install.ps1 puts its install directory first in the user PATH and in the
// PATH of the running PowerShell, also when an older Minion directory (the
// releases\... entry of the retired -Join installer) comes earlier, and keeps
// the other entries in their order. The text is checked always; the process
// PATH block also runs when pwsh is installed.
func TestInstallPS1PutsTheInstallDirFirstOnPath(t *testing.T) {
	b, err := os.ReadFile("install.ps1")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, "($parts + $dir)") || strings.Contains(s, `$env:Path = "$env:Path;$dir"`) {
		t.Fatal("install.ps1 still appends its directory after older PATH entries")
	}
	user := `[Environment]::SetEnvironmentVariable('Path', ((@($dir) + @($parts | Where-Object { $_ -ne $dir })) -join ';'), 'User')`
	if !strings.Contains(s, user) || !strings.Contains(s, "$parts[0] -ne $dir") {
		t.Fatal("install.ps1 must put its directory first in the user PATH")
	}
	start := strings.Index(s, "        $current = @($env:Path")
	if start < 0 {
		t.Fatal("install.ps1 must put its directory first in the PATH of the running PowerShell")
	}
	end := strings.Index(s[start:], "\n        }\n")
	if end < 0 {
		t.Fatal("unexpected layout of the process PATH block")
	}
	block := s[start : start+end+len("\n        }\n")]
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Log("pwsh is not installed: the process PATH block was checked as text only")
		return
	}
	script := `$dir = 'C:\Users\u\AppData\Local\Programs\minion'
$env:Path = 'C:\Users\u\AppData\Local\Programs\minion\releases\v0.29.0-abc;C:\Windows;C:\Users\u\AppData\Local\Programs\minion;C:\tools'
` + block + `Write-Output $env:Path
`
	out, err := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput()
	if err != nil {
		t.Fatalf("pwsh: %v\n%s", err, out)
	}
	want := `C:\Users\u\AppData\Local\Programs\minion;C:\Users\u\AppData\Local\Programs\minion\releases\v0.29.0-abc;C:\Windows;C:\tools`
	if got := strings.TrimSpace(string(out)); got != want {
		t.Fatalf("process PATH = %q, want %q", got, want)
	}
}
