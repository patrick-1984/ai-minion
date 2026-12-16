package web

// The verified Android APK of Add worker (AND-39): for a standalone
// android-vX.Y.Z release, which has no installer script, Add worker links to
// this Hub URL. Only a signed-in person gets it. The Hub downloads the APK of
// the verified candidate once, keeps it in its data directory (size bounded)
// and streams it only after the bytes match the digest that the release's
// signed checksums list, so the device installs exactly the published APK.

import (
	"context"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/updates"
)

// pathAndroidAPK serves the verified APK of the current standalone candidate.
const pathAndroidAPK = pathAddWorker + "/android-apk"

// AndroidAPKSource returns an open, verified copy of the candidate's APK:
// its bytes have the candidate's signed SHA-256. The caller closes it.
type AndroidAPKSource func(ctx context.Context, c updates.AndroidCandidate) (*os.File, error)

var androidAPKSource atomic.Pointer[AndroidAPKSource]

// SetAndroidAPKSource installs how the Hub gets a verified APK (nil removes it).
func SetAndroidAPKSource(f AndroidAPKSource) {
	if f == nil {
		androidAPKSource.Store(nil)
		return
	}
	androidAPKSource.Store(&f)
}

// standaloneAPK is the verified standalone candidate Add worker offers
// directly, and whether there is one.
func standaloneAPK() (updates.AndroidCandidate, bool) {
	t, ok := androidTarget("", false)
	if !ok || !t.Verified || !t.Candidate.APKOnly || androidAPKSource.Load() == nil {
		return updates.AndroidCandidate{}, false
	}
	return t.Candidate, true
}

func handleAndroidAPK(w http.ResponseWriter, r *http.Request) {
	if _, ok := userOf(r); !ok {
		http.NotFound(w, r)
		return
	}
	c, ok := standaloneAPK()
	src := androidAPKSource.Load()
	if !ok || src == nil {
		http.Error(w, "no verified standalone Android release is offered now", http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	f, err := (*src)(ctx, c)
	if err != nil {
		http.Error(w, "the verified APK is not available: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		http.Error(w, "the verified APK is not available", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	w.Header().Set("Content-Disposition", `attachment; filename="`+c.Asset+`"`)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, c.Asset, fi.ModTime(), f)
}

func init() {
	RegisterRoute(Route{Pattern: "GET " + pathAndroidAPK, Handler: http.HandlerFunc(handleAndroidAPK)})
}
