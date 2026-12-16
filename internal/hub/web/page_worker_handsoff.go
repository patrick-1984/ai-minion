package web

// The Hands-off panel of the Worker detail page (DESIGN-15 item 1): one
// button asks an Android Worker to show "Make this device hands-off" on the
// device (device_handsoff, decided like Install: the Worker's owner or an
// administrator). On the device the person installs the Minion controller and
// makes it the device owner with only the taps Android requires; nothing is
// erased and no PC is needed. Afterwards installs need nobody at the device. The result
// says what reached the device, never more.

import (
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"sync"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

const pathWorkerHandsoffPattern = "/w/{worker}/handsoff"

// WorkerHandsoffPath is the Hands-off panel of a Worker: GET renders it,
// POST (CSRF-checked) asks the device to show the screen.
func WorkerHandsoffPath(worker string) string {
	return "/w/" + url.PathEscape(worker) + "/handsoff"
}

// workerOffersHandsoff reports whether w can show Make this device hands-off.
func workerOffersHandsoff(w ops.WorkerInfo) bool {
	return w.OS == "android" && proto.HasFeature(w.Features, proto.FeatureAndroidControllerV1) &&
		slices.Contains(w.Ops, ops.OpDeviceHandsoff)
}

// WorkerHandsoffView is what the "worker_handsoff_panel" fragment sees.
type WorkerHandsoffView struct {
	Show     bool
	WorkerID string
	Worker   string
	URL      string
	Error    string
	Results  []ActionResult
}

var workerHandsoffTemplates = sync.OnceValue(func() *template.Template {
	return template.Must(template.ParseFS(templateFiles, "templates/worker_handsoff.html"))
})

func workerHandsoffView(t target) WorkerHandsoffView {
	v := WorkerHandsoffView{Show: t.operate && workerOffersHandsoff(t.worker), WorkerID: t.worker.ID, Worker: t.worker.Name,
		URL: WorkerHandsoffPath(t.worker.ID)}
	if v.Worker == "" {
		v.Worker = t.worker.ID
	}
	if v.Show && !t.worker.Online {
		v.Error = "The worker is offline; the device shows the screen once it is connected and you press the button again."
	}
	return v
}

func handleWorkerHandsoffGet(w http.ResponseWriter, r *http.Request, t target) {
	writeFragmentTemplate(w, workerHandsoffTemplates(), "worker_handsoff_panel", workerHandsoffView(t))
}

func handleWorkerHandsoffPost(w http.ResponseWriter, r *http.Request, t target) {
	v := workerHandsoffView(t)
	ar := ActionResult{Label: "Hands-off", Kind: "info"}
	switch {
	case !t.operate:
		ar.Kind, ar.Summary = "danger", "Only the owner of this worker, or an administrator, can do this."
	case !workerOffersHandsoff(t.worker):
		ar.Kind, ar.Summary = "danger", "This worker's Minion app is too old for this; update the app first."
	default:
		var res ops.DeviceHandsoffResult
		if err := t.c.CallOp(r, ops.OpDeviceHandsoff, ops.DeviceHandsoffArgs{WorkerID: t.worker.ID}, &res); err != nil {
			ar.Kind, ar.Summary = "danger", failureText(err)
		} else {
			ar.Summary = res.Message
			if res.Delivery == ops.HandsoffNotificationUnavailable || res.Delivery == ops.HandsoffRequested {
				ar.Kind = "warning"
			}
		}
	}
	v.Results = []ActionResult{ar}
	writeFragmentTemplate(w, workerHandsoffTemplates(), "worker_handsoff_panel", v)
}

func init() {
	RegisterRoute(Route{Pattern: "GET " + pathWorkerHandsoffPattern, Handler: sessionRoute(handleWorkerHandsoffGet)})
	RegisterRoute(Route{Pattern: "POST " + pathWorkerHandsoffPattern, Handler: sessionRoute(handleWorkerHandsoffPost)})
}
