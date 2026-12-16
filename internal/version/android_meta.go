package version

// The Hub's view of an Android release (AND-04): the signed metadata of the
// APK of one release, verified exactly as a Worker verifies it before it
// stages the APK, but without downloading the APK itself. The Hub uses it to
// choose the Android build it sends; the Worker still verifies everything
// again when it stages the APK.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
)

// AndroidAPKComponent is the artifact key of the APK in the signed
// components of a release manifest.
const AndroidAPKComponent = "android-apk"

// AndroidInstallerAsset is the ADB install script of a full release, listed
// with its digest in the signed release manifest.
const AndroidInstallerAsset = "android.sh"

// AndroidMeta is the verified metadata of the APK of one release.
type AndroidMeta struct {
	// Tag is the release the APK is downloaded from ("vX.Y.Z[-rc.N]" or
	// "android-vX.Y.Z"): the exact tag a Worker is sent.
	Tag string
	// Build is the Android build the APK holds: the signed
	// components.android of a full release (the release itself when the
	// manifest has no components), the version of an APK-only release.
	Build SemVer
	// VersionCode is the Android versionCode of Build.
	VersionCode int64
	// Carried is true when Build is older than the version of Tag: the
	// release carried the APK of an earlier build forward under its own name.
	Carried bool
	// APKOnly is true for an "android-v" release; Base is then the full
	// release whose signed manifest gave the protocol range.
	APKOnly bool
	Base    string
	// Asset is the APK file name in Tag, SHA256 its digest from the signed
	// checksums.txt and Size its listed length.
	Asset  string
	SHA256 string
	Size   int64
	// Range is the protocol range of the release (of Base for APK-only).
	Range ProtoRange
	// ChecksumsSHA256 is the digest of the signed checksums.txt of Tag.
	ChecksumsSHA256 string
	// InstallerSHA256 is the digest of android.sh in the signed manifest of
	// a full release that has the script as an asset; empty otherwise.
	InstallerSHA256 string
}

// VerifiedAndroid verifies the signed metadata of the APK of the release tag
// in releases (the list the caller fetched): both signatures of a full
// release, or the checksums of an APK-only release and the manifest of its
// base. It downloads only the small signed files, never the APK.
func (u *Updater) VerifiedAndroid(ctx context.Context, releases []Release, tag string) (AndroidMeta, error) {
	var res AndroidMeta
	if u.Verifier == nil || u.Source == nil {
		return res, errors.New("update: no source or verifier configured")
	}
	v, apkOnly, err := ParseReleaseTag(tag)
	if err != nil {
		return res, err
	}
	rel, ok := findRelease(releases, tag)
	if !ok {
		return res, fmt.Errorf("%s is not published (missing or still a draft)", tag)
	}
	res = AndroidMeta{Tag: tag, Build: v, APKOnly: apkOnly, Asset: APKAssetName(v)}
	asset, ok := rel.Asset(res.Asset)
	if !ok {
		return res, fmt.Errorf("release %s has no asset %s", tag, res.Asset)
	}
	res.Size = asset.Size
	if err := u.Cache.Prepare(); err != nil {
		return res, err
	}
	verifier, err := u.Verifier(ctx, false)
	if err != nil {
		return res, err
	}
	var sumsRaw []byte
	var sums Checksums
	if apkOnly {
		base, ok := apkBase(releases, v)
		if !ok {
			return res, fmt.Errorf("%s has no full release v%d.%d.* at or below it to take the protocol range from", tag, v.Major, v.Minor)
		}
		res.Base = base.Tag
		bm, err := u.fetchMetadata(ctx, verifier, base)
		if err != nil {
			return res, fmt.Errorf("base release %s: %w", base.Tag, err)
		}
		if res.Range, err = bm.manifest.Range(); err != nil {
			return res, fmt.Errorf("base release %s: %w", base.Tag, err)
		}
		var bundle []byte
		for _, f := range []struct {
			name string
			dst  *[]byte
		}{{ChecksumsAsset, &sumsRaw}, {BundleName(ChecksumsAsset), &bundle}} {
			a, ok := rel.Asset(f.name)
			if !ok {
				return res, fmt.Errorf("release %s has no %s; it cannot be verified", tag, f.name)
			}
			if *f.dst, err = u.readAsset(ctx, a, maxManifestSize); err != nil {
				return res, err
			}
		}
		if err := verifier.VerifyBlob(sumsRaw, bundle, tag); err != nil {
			return res, fmt.Errorf("%s: %w", ChecksumsAsset, err)
		}
		if sums, err = ParseChecksums(sumsRaw); err != nil {
			return res, err
		}
	} else {
		meta, err := u.fetchMetadata(ctx, verifier, rel)
		if err != nil {
			return res, err
		}
		if res.Range, err = meta.manifest.Range(); err != nil {
			return res, err
		}
		sumsRaw, sums = meta.checksumsRaw, meta.checksums
		if md, listed := meta.manifest.Digest(res.Asset); listed && md != sums[res.Asset] {
			return res, fmt.Errorf("%w: release manifest and checksums.txt disagree about %s", ErrChecksum, res.Asset)
		}
		// The signed build of the APK (components "android-apk", legacy
		// "android"; the release itself without components), as the Worker
		// reads it when it stages the APK.
		build, err := meta.manifest.ComponentBuild(AndroidAPKComponent)
		if err != nil {
			return res, err
		}
		res.Build, res.Carried = build, build.Compare(v) != 0
		if sum, ok := meta.manifest.Digest(AndroidInstallerAsset); ok {
			if _, ok := rel.Asset(AndroidInstallerAsset); ok {
				res.InstallerSHA256 = sum
			}
		}
	}
	want, ok := sums[res.Asset]
	if !ok {
		return res, fmt.Errorf("release %s lists no %s in its signed checksums", tag, res.Asset)
	}
	res.SHA256 = want
	if res.VersionCode, err = APKVersionCode(res.Build); err != nil {
		return res, err
	}
	c := sha256.Sum256(sumsRaw)
	res.ChecksumsSHA256 = hex.EncodeToString(c[:])
	return res, nil
}
