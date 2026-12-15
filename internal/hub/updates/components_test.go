package updates

import "testing"

func TestComponentReleases(t *testing.T) {
	worker, android := workerRelease, androidRelease
	t.Cleanup(func() { workerRelease, androidRelease = worker, android })
	const hub = "v0.35.1"
	workerRelease, androidRelease = "", ""
	if WorkerRelease(hub) != hub || AndroidRelease(hub) != hub {
		t.Fatal("an empty component tag must use the Hub version")
	}
	workerRelease, androidRelease = "v0.35.0", "v0.35.1"
	if WorkerRelease(hub) != workerRelease || AndroidRelease("dev") != androidRelease {
		t.Fatal("component versions must use their injected tags")
	}
}
