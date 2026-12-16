package releasecheck

import "testing"

const versionPkg = "github.com/patrick-1984/ai-minion/internal/version"

func TestWorkerBuildersPreservePlatformsAndVersionMetadata(t *testing.T) {
	for artifact, targets := range map[string]string{
		"worker-linux":   "linux amd64 arm64 armv7",
		"worker-macos":   "darwin amd64 arm64",
		"worker-windows": "windows amd64 arm64",
	} {
		builder := "scripts/release/build-" + artifact + ".sh"
		mustContain(t, builder, readRepoFile(t, builder), "build_worker_archives "+targets)
	}
	builder := readRepoFile(t, "scripts/release/worker-lib.sh")
	mustContain(t, "native builder", builder, "CGO_ENABLED=0", "goarm=7", "go build -trimpath",
		"release_worker_ldflags", "_preview.zip", "minion.exe", ".tar.gz", "LICENSE README.md",
		"syft ", "spdx-json=$name.sbom.json")
	mustNotContain(t, "native builder", builder, "CGO_ENABLED=1", "MINION_ANDROID_RELEASE")
	mustContain(t, "native version flags", readRepoFile(t, "scripts/release/lib.sh"),
		versionPkg, "-X $package.Version=$MINION_VERSION", "-X $package.Commit=$MINION_COMMIT",
		"-X $package.Date=$MINION_DATE")
}

func TestWorkerPackageRecipe(t *testing.T) {
	builder := readRepoFile(t, "scripts/release/build-worker-packages.sh")
	mustContain(t, "package builder", builder, "for arch in amd64 arm64 armv7;",
		"nfpm package --config deploy/nfpm/nfpm.yaml --packager deb",
		"nfpm package --config deploy/nfpm/nfpm.yaml --packager rpm")
	recipe := readRepoFile(t, "deploy/nfpm/nfpm.yaml")
	mustContain(t, "package recipe", recipe,
		"name: minion", "license: Apache-2.0", "depends:\n  - tmux",
		`src: "${MINION_PACKAGE_BINARY}"`, "dst: /usr/bin/minion",
		"src: minion\n    dst: /usr/bin/mn\n    type: symlink",
		"src: deploy/systemd/minion-worker@.service\n    dst: /usr/lib/systemd/system/minion-worker@.service",
		"postinstall: deploy/nfpm/postinstall.sh", "preremove: deploy/nfpm/preremove.sh",
	)
	for _, f := range []string{"deploy/systemd/minion-worker@.service", "deploy/nfpm/postinstall.sh", "deploy/nfpm/preremove.sh"} {
		readRepoFile(t, f)
	}
}

func TestHubImageBuilderPublishesOnlyTheExactTag(t *testing.T) {
	image := readRepoFile(t, "scripts/release/build-hub-image.sh")
	mustContain(t, "Hub image builder", image, "ko build ./cmd/minion", "--bare", "--sbom=none",
		`--tags "$release_version"`, "--platform linux/amd64,linux/arm64,linux/arm/v7",
		`cosign sign --yes "$image_ref"`, `hub-image.ref`)
	mustNotContain(t, "Hub image builder", image, "--tags latest", "imagetools create", "docker tag")
	ko := readRepoFile(t, ".ko.yaml")
	mustContain(t, ".ko.yaml", ko, "defaultBaseImage: gcr.io/distroless/static-debian12:nonroot",
		"- linux/amd64", "- linux/arm64", "- linux/arm/v7", "- CGO_ENABLED=0", "-trimpath",
		"main: ./cmd/minion", "-X "+versionPkg+".Version=", "-X "+versionPkg+".Commit=",
		"-X "+versionPkg+".Date=",
		`/internal/hub/updates.workerRelease={{ index .Env "MINION_WORKER_RELEASE" }}`,
		`/internal/hub/updates.androidRelease={{ index .Env "MINION_ANDROID_RELEASE" }}`)
}

// The systemd unit is created and owned by this story (A-6); Story 4.11
// validates the unit it generates against this file.
func TestSystemdUnit(t *testing.T) {
	u := readRepoFile(t, "deploy/systemd/minion-worker@.service")
	mustContain(t, "unit", u,
		"[Unit]", "[Service]", "[Install]",
		"User=%i",
		"ExecStart=/usr/bin/minion worker run",
		"Restart=always",
		"KillMode=process", // a restart must not end the tmux sessions
		"WantedBy=multi-user.target",
	)
}
