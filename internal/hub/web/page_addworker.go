package web

// The "Add worker" page (Story 6.7, epic E1). It offers "Invite with a code"
// and the one-time key for a small device (_invitation_codes.html), and the
// install command of the Android app. The form that took the pairing code a
// Worker showed was retired with the pairing code (epic E6).

import (
	"net/http"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// AddWorkerPage is what addworker.html sees as .Data.
type AddWorkerPage struct {
	MaxName         int
	UsageDisclosure string
	// TTLs are the validity choices of "One-time key for a small device".
	TTLs []Choice
	// AdminTTL is true when the choices go beyond one week (an admin).
	AdminTTL bool
	Android  FoldBlock
	// AndroidAPK is the verified APK of a standalone android-vX.Y.Z release,
	// offered as a direct download on the device itself (AND-39); nil
	// otherwise. The ADB command stays as an optional way.
	AndroidAPK *AndroidAPKLink
	// Validities are the validity choices of "Invite with a code" and MaxUses
	// the most machines one code may admit; Admin offers the kind, "approve
	// at once", unlimited and a typed validity.
	Validities []Choice
	MaxUses    int
	Admin      bool
}

func addWorkerData(_ *http.Request, _ OpCaller, u pageUser) (any, error) {
	warmInstaller()
	p := AddWorkerPage{
		MaxName: ops.MaxWorkerNameLen, TTLs: keyTTLChoices(u.Admin), AdminTTL: u.Admin,
		UsageDisclosure: ops.UsageDisclosure,
		Validities:      codeValidityChoices(u.Admin), MaxUses: maxCodeUses(u.Admin), Admin: u.Admin,
	}
	if t, ok := androidTarget("", false); ok && t.Verified {
		// The newest verified Android build in the Hub's channel (AND-39),
		// which can be newer than the Hub's own release.
		p.Android = foldBlock("android-install", "Copy the ADB command", androidCandidateLine(t.Candidate))
		if c, ok := standaloneAPK(); ok {
			// Served by this Hub, verified against the signed digest.
			p.AndroidAPK = &AndroidAPKLink{URL: pathAndroidAPK, Asset: c.Asset, Build: c.Build, SHA256: c.SHA256}
		}
	} else if tag := installerTag(); tag != "" {
		if build, ok := componentTarget("android"); ok {
			tag = build
		}
		p.Android = foldBlock("android-install", "Copy the ADB command", androidInstallerLine(tag))
	}
	return p, nil
}

// AndroidAPKLink is a verified APK to download directly from this Hub: its
// URL, its release asset name and the SHA-256 the release's signed
// checksums list for it.
type AndroidAPKLink struct {
	URL, Asset, Build, SHA256 string
}

var addWorkerFragments = fragments("addworker.html", "_hosted_join.html", "_invitation_codes.html")

func init() {
	RegisterPage(Page{Pattern: pathAddWorker, Title: "Add worker", Template: "addworker.html", Data: userPageData(addWorkerData)})
	RegisterNav(NavItem{Label: "Add worker", Path: pathAddWorker, Order: onboardingNavOrder - 10, Group: NavGroupAccess, Icon: "i-plus"})
}
