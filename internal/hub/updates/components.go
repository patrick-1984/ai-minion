package updates

// workerRelease and androidRelease are the component build tags set by the
// Hub image build. Empty values use the running Hub version.
var workerRelease, androidRelease string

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
