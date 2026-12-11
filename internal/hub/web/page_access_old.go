package web

// The pages of Minion control (Access > Minion control, v0.9.0) and of the v0.8
// session control (Administration > Session control). Since v0.34.1 every
// reach between Workers is a grant and both pages are gone: their addresses
// lead to the sections of the Access page (the switch People and API keys is
// on its Workers).

import "net/http"

const (
	pathMinionControl       = "/access/control"
	pathAdminSessionControl = "/admin/session-control"
)

func init() {
	RegisterRoute(Route{Pattern: "GET " + pathMinionControl, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectToAccess(w, r, nil, "workers")
	})})
	RegisterRoute(Route{Pattern: "GET " + pathAdminSessionControl, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectToAccess(w, r, nil, "grants")
	})})
}
