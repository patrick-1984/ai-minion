package version

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// manifestSchema is the only release-manifest.json schema this updater reads.
const manifestSchema = 1

// Manifest is release-manifest.json (Story 9.1): the release version, the
// protocol range of the release and the digest of every artifact. It is
// signed like checksums.txt.
type Manifest struct {
	Schema        int                `json:"schema"`
	Version       string             `json:"version"`
	ProtocolRange manifestRange      `json:"protocol_range"`
	Artifacts     []ManifestArtifact `json:"artifacts"`
	// Image is the container image of the release, pinned by digest (v0.9.0;
	// absent in older manifests). Because the manifest is signed by the
	// release workflow, a Hub can pull exactly this image without verifying
	// an image signature itself.
	Image *ManifestImage `json:"image,omitempty"`
	// Components are the build tags of the release's components ("hub",
	// "worker", "android", "tray"; v0.35.0, absent in older manifests). In a
	// component release a component that was not rebuilt keeps the tag of the
	// release it was built in: its renamed, carried artifact holds exactly
	// those bytes. See [Manifest.ComponentTag].
	Components map[string]string `json:"components,omitempty"`
}

// ComponentAndroid is the Android app in [Manifest.Components].
const ComponentAndroid = "android"

// ComponentTag returns the build tag of a component: its signed entry in
// Components, or the release version when the manifest has no components at
// all (a release before component releases built everything itself). A
// component map that lacks the component is an error: its build is unknown,
// and the release version would be wrong for a carried artifact.
func (m Manifest) ComponentTag(name string) (string, error) {
	if m.Components == nil {
		return m.Version, nil
	}
	if t, ok := m.Components[name]; ok {
		return t, nil
	}
	return "", fmt.Errorf("release manifest of %s names no %s build in its components", m.Version, name)
}

// ManifestImage is the image of a release: repository and index digest.
type ManifestImage struct {
	Repository string `json:"repository"`
	Digest     string `json:"digest"`
}

// Ref is "repository@digest".
func (i ManifestImage) Ref() string { return i.Repository + "@" + i.Digest }

var (
	imageDigestRE = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	imageRepoRE   = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?:\.[a-z0-9-]+)*(?::[0-9]+)?(?:/[a-z0-9]+(?:[._-][a-z0-9]+)*)+$`)
)

type manifestRange struct {
	Min string `json:"min"`
	Max string `json:"max"`
}

// ManifestArtifact is one artifact digest of the manifest.
type ManifestArtifact struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

// maxManifestSize bounds the manifest and checksums downloads; both are a few
// kilobytes.
const maxManifestSize = 1 << 20

// ParseManifest parses and validates a release manifest. wantTag is the
// release tag it must describe.
func ParseManifest(data []byte, wantTag string) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("release manifest: %w", err)
	}
	if m.Schema != manifestSchema {
		return Manifest{}, fmt.Errorf("release manifest: unsupported schema %d (this minion reads schema %d); update minion by hand", m.Schema, manifestSchema)
	}
	if m.Version != wantTag {
		return Manifest{}, fmt.Errorf("release manifest describes %q, not the release %q", m.Version, wantTag)
	}
	if _, err := m.Range(); err != nil {
		return Manifest{}, fmt.Errorf("release manifest: %w", err)
	}
	for _, a := range m.Artifacts {
		if err := validArtifact(a.Name, a.SHA256); err != nil {
			return Manifest{}, fmt.Errorf("release manifest: %w", err)
		}
	}
	if err := m.validComponents(); err != nil {
		return Manifest{}, fmt.Errorf("release manifest: %w", err)
	}
	if m.Image != nil && (!imageDigestRE.MatchString(m.Image.Digest) || !imageRepoRE.MatchString(m.Image.Repository)) {
		return Manifest{}, fmt.Errorf("release manifest: invalid image %q@%q", m.Image.Repository, m.Image.Digest)
	}
	return m, nil
}

// validComponents checks every component build tag: a canonical release tag
// "vX.Y.Z[-rc.N]" that is not newer than the release itself.
func (m Manifest) validComponents() error {
	if m.Components == nil {
		return nil
	}
	rel, err := ParseVersion(m.Version)
	if err != nil {
		return err
	}
	for name, tag := range m.Components {
		v, err := ParseVersion(tag)
		if err != nil || v.String() != tag {
			return fmt.Errorf("component %q has an invalid build tag %q", name, tag)
		}
		if v.Compare(rel) > 0 {
			return fmt.Errorf("component %q has the build tag %s, newer than the release %s", name, tag, m.Version)
		}
	}
	return nil
}

// Range returns the protocol range the release supports.
func (m Manifest) Range() (ProtoRange, error) {
	min, err := ParseProtoVersion(m.ProtocolRange.Min)
	if err != nil {
		return ProtoRange{}, err
	}
	max, err := ParseProtoVersion(m.ProtocolRange.Max)
	if err != nil {
		return ProtoRange{}, err
	}
	r := ProtoRange{Min: min, Max: max}
	return r, r.Validate()
}

// Digest returns the lower-case hex SHA-256 recorded for an artifact.
func (m Manifest) Digest(name string) (string, bool) {
	for _, a := range m.Artifacts {
		if a.Name == name {
			return a.SHA256, true
		}
	}
	return "", false
}

func validArtifact(name, sha string) error {
	if name == "" || strings.ContainsAny(name, "/\\") || name == "." || name == ".." {
		return fmt.Errorf("artifact name %q is not a plain file name", name)
	}
	if b, err := hex.DecodeString(sha); err != nil || len(b) != 32 || sha != strings.ToLower(sha) {
		return fmt.Errorf("artifact %q has an invalid sha256", name)
	}
	return nil
}

// Checksums maps an artifact name to its lower-case hex SHA-256, as listed in
// checksums.txt.
type Checksums map[string]string

// ParseChecksums parses checksums.txt: lines "<sha256>  <name>" (two spaces,
// or a space and "*"). A malformed line, or two different digests for one
// name, is an error, so a tampered list cannot be half-read.
func ParseChecksums(data []byte) (Checksums, error) {
	out := Checksums{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if len(line) < 67 || (line[64] != ' ') || (line[65] != ' ' && line[65] != '*') {
			return nil, fmt.Errorf("checksums.txt line %d is malformed", n)
		}
		sha, name := line[:64], line[66:]
		if err := validArtifact(name, sha); err != nil {
			return nil, fmt.Errorf("checksums.txt line %d: %w", n, err)
		}
		if prev, dup := out[name]; dup && prev != sha {
			return nil, fmt.Errorf("checksums.txt lists %q twice with different digests", name)
		}
		out[name] = sha
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("checksums.txt: %w", err)
	}
	if len(out) == 0 {
		return nil, errors.New("checksums.txt is empty")
	}
	return out, nil
}

// ArchiveName returns the name of the release archive for a platform, as
// goreleaser names it (Story 9.1): minion_<version>_<os>_<arch>[v<arm>], with
// "_preview" on Windows, as .tar.gz or (Windows) .zip. version is the release
// tag with or without the leading "v".
func ArchiveName(tag, goos, goarch, goarm string) string {
	arch := goarch
	if goarch == "arm" && goarm != "" {
		arch += "v" + goarm
	}
	name := fmt.Sprintf("minion_%s_%s_%s", strings.TrimPrefix(tag, "v"), goos, arch)
	if goos == "windows" {
		return name + "_preview.zip"
	}
	return name + ".tar.gz"
}
