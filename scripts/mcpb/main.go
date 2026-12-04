// Command mcpb packs the Minion extension of the Claude desktop app: one
// .mcpb bundle (https://github.com/modelcontextprotocol/mcpb) for macOS and
// Windows (docs/guides/claude-desktop.md).
//
// The bundle holds the manifest of deploy/mcpb/manifest.json with the release
// version, the icon, the normal minion binary for macOS as one universal
// Mach-O (amd64 and arm64, joined here; the manifest has no CPU key) and the
// Windows amd64 binary (Windows on Arm runs it emulated). The app starts
// "minion mcp" from it with the manifest's environment, which makes it the
// Worker of that app installation. File times are fixed, so the same inputs
// give the same bundle.
//
// Usage:
//
//	go run ./scripts/mcpb -version <X.Y.Z> -darwin-amd64 <path> -darwin-arm64 <path> -windows-amd64 <path> [-out dist/mcpb]
//
// scripts/mcpb-package.sh builds the binaries with the release flags and runs
// it; the release workflow validates the manifest with the pinned MCPB tool.
package main

import (
	"archive/zip"
	"bytes"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// modTime is the time of every file in a bundle: fixed, so that a bundle
// depends on its inputs only.
var modTime = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

func main() {
	var o Options
	flag.StringVar(&o.Version, "version", "", "release version, with or without the leading v (dev packs 0.0.0-dev)")
	flag.StringVar(&o.DarwinAMD64, "darwin-amd64", "", "minion binary for darwin/amd64")
	flag.StringVar(&o.DarwinARM64, "darwin-arm64", "", "minion binary for darwin/arm64")
	flag.StringVar(&o.WindowsAMD64, "windows-amd64", "", "minion.exe for windows/amd64")
	flag.StringVar(&o.Manifest, "manifest", filepath.Join("deploy", "mcpb", "manifest.json"), "manifest template")
	flag.StringVar(&o.Icon, "icon", filepath.Join("deploy", "mcpb", "icon.png"), "icon (PNG, 512x512)")
	flag.StringVar(&o.OutDir, "out", filepath.Join("dist", "mcpb"), "directory of the bundle")
	flag.Parse()
	path, err := Build(o)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mcpb:", err)
		os.Exit(1)
	}
	fmt.Println(path)
}

// Options are the inputs of [Build].
type Options struct {
	Version                                string
	DarwinAMD64, DarwinARM64, WindowsAMD64 string
	Manifest, Icon, OutDir                 string
}

// Paths of the files inside the bundle (review finding 11: the binary entry
// point names the program without a system suffix; the app adds .exe for
// Windows).
const (
	ManifestPath = "manifest.json"
	IconPath     = "icon.png"
	DarwinPath   = "server/minion"
	WindowsPath  = "server/minion.exe"
)

// BundleName is the file name of the bundle of a version.
func BundleName(version string) string { return "minion-claude-desktop-" + version + ".mcpb" }

// semverRE is the version form the MCPB manifest needs.
var semverRE = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$`)

// ManifestVersion is the manifest version of a release version: without the
// leading v; "dev" (a local build) is 0.0.0-dev.
func ManifestVersion(v string) (string, error) {
	if v == "dev" {
		return "0.0.0-dev", nil
	}
	v = strings.TrimPrefix(v, "v")
	if !semverRE.MatchString(v) {
		return "", fmt.Errorf("version %q is not X.Y.Z", v)
	}
	return v, nil
}

// manifestKeys are the top-level keys of an MCPB manifest 0.3 that the
// template may use. Claude Desktop refuses a manifest with an unknown key.
var manifestKeys = []string{
	"manifest_version", "name", "display_name", "version", "description", "long_description", "author", "repository",
	"homepage", "documentation", "support", "icon", "screenshots", "server", "tools", "tools_generated", "prompts",
	"prompts_generated", "keywords", "license", "privacy_policies", "compatibility", "user_config", "_meta",
}

// Manifest returns the manifest of the template with the version set, after
// checking the template: only known keys, the binary entry point and the
// commands of both systems, the managed mode claude and its own state folder.
func Manifest(template []byte, version string) ([]byte, error) {
	var m map[string]any
	if err := json.Unmarshal(template, &m); err != nil {
		return nil, fmt.Errorf("manifest template: %w", err)
	}
	for k := range m {
		if !slices.Contains(manifestKeys, k) {
			return nil, fmt.Errorf("manifest template: unknown top-level key %q", k)
		}
	}
	var t struct {
		ManifestVersion string `json:"manifest_version"`
		Name            string `json:"name"`
		Icon            string `json:"icon"`
		Server          struct {
			Type       string `json:"type"`
			EntryPoint string `json:"entry_point"`
			MCPConfig  struct {
				Command   string            `json:"command"`
				Args      []string          `json:"args"`
				Env       map[string]string `json:"env"`
				Overrides map[string]struct {
					Command string `json:"command"`
				} `json:"platform_overrides"`
			} `json:"mcp_config"`
		} `json:"server"`
		Compatibility struct {
			Platforms []string `json:"platforms"`
		} `json:"compatibility"`
	}
	if err := json.Unmarshal(template, &t); err != nil {
		return nil, fmt.Errorf("manifest template: %w", err)
	}
	c := t.Server.MCPConfig
	switch {
	case t.ManifestVersion != "0.3" || t.Name != "minion" || t.Icon != IconPath:
		return nil, errors.New("manifest template: manifest_version 0.3, name minion and the icon are required")
	case t.Server.Type != "binary" || t.Server.EntryPoint != DarwinPath || c.Command != "${__dirname}/"+DarwinPath:
		return nil, errors.New("manifest template: the server must be the binary " + DarwinPath)
	case c.Overrides["win32"].Command != "${__dirname}/"+WindowsPath:
		return nil, errors.New("manifest template: the win32 command must be " + WindowsPath)
	case c.Env["MINION_MANAGED_HOST"] != "claude" || !strings.HasSuffix(c.Env["MINION_STATE_DIR"], ".minion-claude-app"):
		return nil, errors.New("manifest template: the server must run in the mode claude with its own state folder")
	case !slices.Equal(c.Args[:min(len(c.Args), 1)], []string{"mcp"}):
		return nil, errors.New("manifest template: the server must run minion mcp")
	case !slices.Equal(t.Compatibility.Platforms, []string{"darwin", "win32"}):
		return nil, errors.New("manifest template: the platforms must be darwin and win32")
	}
	m["version"] = version
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Build writes the bundle of o and returns its path.
func Build(o Options) (string, error) {
	version, err := ManifestVersion(o.Version)
	if err != nil {
		return "", err
	}
	if o.DarwinAMD64 == "" || o.DarwinARM64 == "" || o.WindowsAMD64 == "" {
		return "", errors.New("-darwin-amd64, -darwin-arm64 and -windows-amd64 are required")
	}
	tmpl, err := os.ReadFile(o.Manifest)
	if err != nil {
		return "", err
	}
	manifest, err := Manifest(tmpl, version)
	if err != nil {
		return "", err
	}
	icon, err := os.ReadFile(o.Icon)
	if err != nil {
		return "", err
	}
	if !bytes.HasPrefix(icon, []byte("\x89PNG\r\n\x1a\n")) {
		return "", errors.New("the icon is not a PNG")
	}
	amd64, err := os.ReadFile(o.DarwinAMD64)
	if err != nil {
		return "", err
	}
	arm64, err := os.ReadFile(o.DarwinARM64)
	if err != nil {
		return "", err
	}
	darwin, err := Universal(amd64, arm64)
	if err != nil {
		return "", err
	}
	windows, err := os.ReadFile(o.WindowsAMD64)
	if err != nil {
		return "", err
	}
	if err := checkWindows(windows); err != nil {
		return "", err
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range []struct {
		name string
		mode os.FileMode
		data []byte
	}{
		{ManifestPath, 0o644, manifest},
		{IconPath, 0o644, icon},
		{DarwinPath, 0o755, darwin},
		{WindowsPath, 0o755, windows},
	} {
		h := &zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: modTime}
		h.SetMode(f.mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			return "", err
		}
		if _, err := io.Copy(w, bytes.NewReader(f.data)); err != nil {
			return "", err
		}
	}
	if err := zw.Close(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(o.OutDir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(o.OutDir, BundleName(version))
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// checkWindows refuses anything but a Windows amd64 executable.
func checkWindows(b []byte) error {
	f, err := pe.NewFile(bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("the Windows binary: %w", err)
	}
	defer func() { _ = f.Close() }()
	if f.Machine != pe.IMAGE_FILE_MACHINE_AMD64 {
		return fmt.Errorf("the Windows binary is for machine %#x, not amd64", f.Machine)
	}
	return nil
}

// fatAlign is the alignment of every slice in the universal binary: 2^14,
// the page size of arm64 macOS (lipo uses the same for both slices).
const fatAlign = 14

// Universal joins a darwin/amd64 and a darwin/arm64 Mach-O into one universal
// (fat) Mach-O, as lipo -create does: a big-endian fat header, one entry per
// slice, and the slices unchanged (their code signatures included) at
// offsets aligned to 2^14.
func Universal(amd64, arm64 []byte) ([]byte, error) {
	type slice struct {
		data []byte
		cpu  macho.Cpu
		sub  uint32
	}
	var parts []slice
	for _, s := range []struct {
		data []byte
		want macho.Cpu
	}{{amd64, macho.CpuAmd64}, {arm64, macho.CpuArm64}} {
		f, err := macho.NewFile(bytes.NewReader(s.data))
		if err != nil {
			return nil, fmt.Errorf("the macOS binary for %s: %w", s.want, err)
		}
		cpu, sub := f.Cpu, f.SubCpu
		_ = f.Close()
		if cpu != s.want {
			return nil, fmt.Errorf("the macOS binary for %s is for %s", s.want, cpu)
		}
		parts = append(parts, slice{s.data, cpu, sub})
	}
	const align = 1 << fatAlign
	header := 8 + 20*len(parts)
	var out bytes.Buffer
	be := binary.BigEndian
	_ = binary.Write(&out, be, uint32(macho.MagicFat))
	_ = binary.Write(&out, be, uint32(len(parts)))
	offset := uint64(align)
	if uint64(header) > offset {
		return nil, errors.New("the fat header does not fit")
	}
	offsets := make([]uint64, len(parts))
	for i, s := range parts {
		offsets[i] = offset
		if offset+uint64(len(s.data)) > 1<<32-1 {
			return nil, errors.New("the universal binary is larger than 4 GiB")
		}
		_ = binary.Write(&out, be, []uint32{uint32(s.cpu), s.sub, uint32(offset), uint32(len(s.data)), fatAlign})
		offset = (offset + uint64(len(s.data)) + align - 1) / align * align
	}
	for i, s := range parts {
		out.Write(make([]byte, int(offsets[i])-out.Len()))
		out.Write(s.data)
	}
	return out.Bytes(), nil
}
