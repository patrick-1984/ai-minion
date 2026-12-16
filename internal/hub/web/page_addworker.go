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
	} else if tag := installerTag(); tag != "" {
		if build, ok := componentTarget("android"); ok {
			tag = build
		}
		p.Android = foldBlock("android-install", "Copy the ADB command", androidInstallerLine(tag))
	}
	return p, nil
}

var addWorkerFragments = fragments("addworker.html", "_hosted_join.html", "_invitation_codes.html")

func init() {
	RegisterPage(Page{Pattern: pathAddWorker, Title: "Add worker", Template: "addworker.html", Data: userPageData(addWorkerData)})
	RegisterNav(NavItem{Label: "Add worker", Path: pathAddWorker, Order: onboardingNavOrder - 10, Group: NavGroupAccess, Icon: "i-plus"})
}
