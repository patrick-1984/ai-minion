package main

import (
	"archive/zip"
	"bytes"
	"debug/macho"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// tinyBinaries cross-builds a small program for the three targets of the
// bundle.
func tinyBinaries(t *testing.T) (amd64, arm64, win string) {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	if err := os.WriteFile(src, []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	build := func(goos, goarch, out string) string {
		p := filepath.Join(dir, out)
		cmd := exec.Command("go", "build", "-o", p, src)
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0", "GOFLAGS=")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go build %s/%s: %v\n%s", goos, goarch, err, b)
		}
		return p
	}
	return build("darwin", "amd64", "a"), build("darwin", "arm64", "b"), build("windows", "amd64", "c.exe")
}

func repoFile(name ...string) string { return filepath.Join(append([]string{"..", ".."}, name...)...) }

func TestBundle(t *testing.T) {
	amd64, arm64, win := tinyBinaries(t)
	o := Options{Version: "v0.26.1", DarwinAMD64: amd64, DarwinARM64: arm64, WindowsAMD64: win,
		Manifest: repoFile("deploy", "mcpb", "manifest.json"), Icon: repoFile("deploy", "mcpb", "icon.png"), OutDir: t.TempDir()}
	path, err := Build(o)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != "minion-claude-desktop-0.26.1.mcpb" {
		t.Fatalf("bundle %s", path)
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = zr.Close() }()
	files := map[string][]byte{}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		files[f.Name] = b
		exec := f.Mode().Perm()&0o100 != 0
		if want := f.Name == DarwinPath || f.Name == WindowsPath; exec != want {
			t.Errorf("%s: mode %v", f.Name, f.Mode())
		}
		if !f.Modified.Equal(modTime) {
			t.Errorf("%s: time %v", f.Name, f.Modified)
		}
	}
	if strings.Join(names, ",") != strings.Join([]string{ManifestPath, IconPath, DarwinPath, WindowsPath}, ",") {
		t.Fatalf("bundle files %v", names)
	}
	var m map[string]any
	if err := json.Unmarshal(files[ManifestPath], &m); err != nil || m["version"] != "0.26.1" || m["name"] != "minion" {
		t.Fatalf("manifest %s, %v", files[ManifestPath], err)
	}
	fat, err := macho.NewFatFile(bytes.NewReader(files[DarwinPath]))
	if err != nil {
		t.Fatalf("the macOS binary is not universal: %v", err)
	}
	want := map[macho.Cpu]string{macho.CpuAmd64: amd64, macho.CpuArm64: arm64}
	if len(fat.Arches) != 2 {
		t.Fatalf("%d slices", len(fat.Arches))
	}
	for _, a := range fat.Arches {
		in, err := os.ReadFile(want[a.Cpu])
		if err != nil {
			t.Fatalf("slice for %s: %v", a.Cpu, err)
		}
		if a.Offset%(1<<fatAlign) != 0 || a.Size != uint32(len(in)) || a.Align != fatAlign ||
			!bytes.Equal(files[DarwinPath][a.Offset:a.Offset+a.Size], in) {
			t.Errorf("slice %s: offset %d size %d align %d", a.Cpu, a.Offset, a.Size, a.Align)
		}
		delete(want, a.Cpu)
	}
	if len(want) != 0 {
		t.Fatalf("missing slices %v", want)
	}
	if winIn, _ := os.ReadFile(win); !bytes.Equal(files[WindowsPath], winIn) {
		t.Fatal("the Windows binary changed")
	}
	// The same inputs give the same bundle.
	first, _ := os.ReadFile(path)
	if _, err := Build(o); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(path); !bytes.Equal(first, again) {
		t.Fatal("the bundle is not reproducible")
	}
	// A binary for the wrong system or CPU is refused.
	for _, bad := range []Options{
		{DarwinAMD64: arm64, DarwinARM64: arm64, WindowsAMD64: win},
		{DarwinAMD64: amd64, DarwinARM64: arm64, WindowsAMD64: amd64},
	} {
		bad.Version, bad.Manifest, bad.Icon, bad.OutDir = o.Version, o.Manifest, o.Icon, t.TempDir()
		if _, err := Build(bad); err == nil {
			t.Errorf("a wrong binary was packed: %+v", bad)
		}
	}
}

// The manifest of the repository is the one of the design: the binary entry
// point of both systems, the mode claude with its own state folder, the Hub
// address as the one setting, and no key that Claude Desktop would refuse.
func TestRepositoryManifest(t *testing.T) {
	tmpl, err := os.ReadFile(repoFile("deploy", "mcpb", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := Manifest(tmpl, "0.26.1")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Version string `json:"version"`
		Server  struct {
			MCPConfig struct {
				Args []string          `json:"args"`
				Env  map[string]string `json:"env"`
			} `json:"mcp_config"`
		} `json:"server"`
		UserConfig map[string]map[string]any `json:"user_config"`
	}
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	env := m.Server.MCPConfig.Env
	if m.Version != "0.26.1" || strings.Join(m.Server.MCPConfig.Args, " ") != "mcp --allow-writes" ||
		env["MINION_SERVER"] != "${user_config.hub_url}" || env["MINION_STATE_DIR"] != "${HOME}${/}.minion-claude-app" || len(env) != 3 {
		t.Fatalf("manifest %s", out)
	}
	if len(m.UserConfig) != 1 || m.UserConfig["hub_url"]["type"] != "string" || m.UserConfig["hub_url"]["sensitive"] != nil {
		t.Fatalf("user_config %v", m.UserConfig)
	}
	if strings.Contains(string(out), `<`) || strings.Contains(string(out), `&`) {
		t.Fatalf("escaped manifest %s", out)
	}
	for name, edit := range map[string]func(map[string]any){
		"unknown key":    func(m map[string]any) { m["hub"] = "x" },
		"other entry":    func(m map[string]any) { m["server"].(map[string]any)["entry_point"] = "server/minion-darwin" },
		"no claude mode": func(m map[string]any) { delete(m["server"].(map[string]any)["mcp_config"].(map[string]any)["env"].(map[string]any), "MINION_MANAGED_HOST") },
		"one platform":   func(m map[string]any) { m["compatibility"] = map[string]any{"platforms": []string{"darwin"}} },
	} {
		var mm map[string]any
		_ = json.Unmarshal(tmpl, &mm)
		edit(mm)
		b, _ := json.Marshal(mm)
		if _, err := Manifest(b, "0.26.1"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestManifestVersion(t *testing.T) {
	for in, want := range map[string]string{"v0.26.1": "0.26.1", "0.26.1": "0.26.1", "v0.27.0-rc.1": "0.27.0-rc.1", "dev": "0.0.0-dev"} {
		if got, err := ManifestVersion(in); err != nil || got != want {
			t.Errorf("ManifestVersion(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "v1", "latest", "v0.26"} {
		if _, err := ManifestVersion(bad); err == nil {
			t.Errorf("ManifestVersion(%q) accepted", bad)
		}
	}
}
