package web

// The Managed packages panel of the Worker detail page (AND-12, AND-35;
// gate B finding 18): the typed device_packages operations of an Android
// Worker's enrolled controller. One button is one operation: Power status,
// Show packages, and Hide or Unhide on a listed package. No confirmation
// dialog and no tick: the Hub decides the caller and signs the operation for
// the controller. Disable and enable are not offered: no backend supports
// them (D21; the operation answers unsupported).

import (
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

const pathWorkerPackagesPattern = "/w/{worker}/packages"

// WorkerPackagesPath is the Managed packages panel of a Worker: GET renders
// it, POST (CSRF-checked) runs one operation (form value action, and
// package for hide and unhide).
func WorkerPackagesPath(worker string) string {
	return "/w/" + url.PathEscape(worker) + "/packages"
}

// workerManagesPackages reports whether w relays package operations to its
// controller.
func workerManagesPackages(w ops.WorkerInfo) bool {
	return w.OS == "android" && proto.HasFeature(w.Features, proto.FeatureAndroidControllerV1) &&
		slices.Contains(w.Ops, ops.OpDevicePackages)
}

// WorkerPackagesView is what the "worker_packages_panel" fragment sees.
type WorkerPackagesView struct {
	Show     bool
	WorkerID string
	Worker   string
	URL      string
	Error    string
	Results  []ActionResult
	// Result is the last operation's result (nil before one); Packages its
	// listed packages and Power its power state.
	Result   *ops.DevicePackagesResult
	Packages []ops.DevicePackage
	Power    *ops.DevicePower
}

var workerPackagesTemplates = sync.OnceValue(func() *template.Template {
	return template.Must(template.New("worker_packages.html").Funcs(template.FuncMap{
		"deref": func(b *bool) bool { return b != nil && *b },
		"known": func(b *bool) bool { return b != nil },
		"pct": func(p *int) int {
			if p == nil {
				return -1
			}
			return *p
		},
	}).ParseFS(templateFiles, "templates/worker_packages.html"))
})

func workerPackagesView(t target) WorkerPackagesView {
	v := WorkerPackagesView{Show: t.operate && workerManagesPackages(t.worker), WorkerID: t.worker.ID, Worker: t.worker.Name,
		URL: WorkerPackagesPath(t.worker.ID)}
	if v.Worker == "" {
		v.Worker = t.worker.ID
	}
	if v.Show && !t.worker.Online {
		v.Error = "The worker is offline; package operations run when it is connected."
	}
	return v
}

func handleWorkerPackagesGet(w http.ResponseWriter, r *http.Request, t target) {
	writeFragmentTemplate(w, workerPackagesTemplates(), "worker_packages_panel", workerPackagesView(t))
}

// packageOutcomeText is the summary of a device_packages result.
func packageOutcomeText(res ops.DevicePackagesResult) (kind, text string) {
	what := res.Action
	if res.Package != "" {
		what += " " + res.Package
	}
	switch res.Outcome {
	case ops.DevicePackagesOK:
		return "info", "Done: " + what + "."
	case ops.DevicePackagesRefused:
		return "danger", "Refused: " + what + ": " + orDash(res.Reason)
	case ops.DevicePackagesUnsupported:
		return "warning", "Not supported: " + what + ": " + orDash(res.Reason)
	}
	return "danger", "Failed: " + what + ": " + orDash(res.Reason)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func handleWorkerPackagesPost(w http.ResponseWriter, r *http.Request, t target) {
	v := workerPackagesView(t)
	ar := ActionResult{Label: "Packages", Kind: "info"}
	action, pkg := r.PostFormValue("action"), r.PostFormValue("package")
	// A row's button carries its operation and package ("hide:<package>").
	if pick := r.PostFormValue("pick"); pick != "" {
		action, pkg, _ = strings.Cut(pick, ":")
	}
	args := ops.DevicePackagesArgs{WorkerID: t.worker.ID, Action: action, Package: pkg}
	switch {
	case !t.operate:
		ar.Kind, ar.Summary = "danger", "Only the owner of this worker, or an administrator, can manage its packages."
	case !workerManagesPackages(t.worker):
		ar.Kind, ar.Summary = "danger", "This worker has no device controller that manages packages."
	case action != ops.DevicePackagesList && action != ops.DevicePackagesPower && action != ops.DevicePackagesHide &&
		action != ops.DevicePackagesUnhide, (ops.DevicePackagesArgs{Action: action, Package: pkg}).Validate() != nil:
		ar.Kind, ar.Summary = "danger", "Choose an operation of this panel."
	default:
		var res ops.DevicePackagesResult
		if err := t.c.CallOp(r, ops.OpDevicePackages, args, &res); err != nil {
			ar.Kind, ar.Summary = "danger", failureText(err)
			break
		}
		ar.Kind, ar.Summary = packageOutcomeText(res)
		if res.Outcome == ops.DevicePackagesOK && !res.Verified {
			ar.Kind, ar.Summary = "danger", "Not confirmed: the device controller did not sign this result."
		}
		v.Result, v.Packages, v.Power = &res, res.Packages, res.Power
		if res.Effective != nil && len(v.Packages) == 0 {
			v.Packages = []ops.DevicePackage{*res.Effective}
		}
	}
	v.Results = []ActionResult{ar}
	writeFragmentTemplate(w, workerPackagesTemplates(), "worker_packages_panel", v)
}

func init() {
	RegisterRoute(Route{Pattern: "GET " + pathWorkerPackagesPattern, Handler: sessionRoute(handleWorkerPackagesGet)})
	RegisterRoute(Route{Pattern: "POST " + pathWorkerPackagesPattern, Handler: sessionRoute(handleWorkerPackagesPost)})
}
