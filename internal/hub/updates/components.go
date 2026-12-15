package updates

import (
	"runtime"

	"github.com/patrick-1984/ai-minion/internal/version"
)

// Only the Hub image build sets these component build tags. Empty values use
// the running Hub version.
var workerRelease, androidRelease string

func hubComponent() string {
	if workerRelease != "" || androidRelease != "" {
		return "hub-image"
	}
	return version.WorkerComponent(runtime.GOOS)
}

// WorkerRelease returns the Worker build tag shipped with this Hub image.
func WorkerRelease(hub string) string {
	if workerRelease != "" {
		return workerRelease
	}
	return hub
}

// AndroidRelease returns the Android build tag shipped with this Hub image.
func AndroidRelease(hub string) string {
	if androidRelease != "" {
		return androidRelease
	}
	return hub
}

// WorkerTarget returns the build to offer for goos, using the last verified
// release that carries this Hub. It does not contact the release host.
func (c *Checker) WorkerTarget(goos string) (string, bool) {
	hub, err := version.ParseVersion(c.Current)
	if err != nil {
		return "", false
	}
	if manifest := c.Latest().components; manifest != nil {
		key := version.WorkerComponent(goos)
		if goos == "android" {
			key = "android-apk"
		}
		if build, err := manifest.ComponentBuild(key); err == nil {
			return build.String(), true
		}
	}
	return BakedWorkerTarget(hub.String(), goos)
}

// BakedWorkerTarget returns the component built with or shipped by the Hub.
func BakedWorkerTarget(hub, goos string) (string, bool) {
	v, err := version.ParseVersion(hub)
	if err != nil {
		return "", false
	}
	tag := WorkerRelease(v.String())
	if goos == "android" {
		tag = AndroidRelease(v.String())
	}
	if build, err := version.ParseVersion(tag); err == nil {
		v = build
	}
	return v.String(), true
}
