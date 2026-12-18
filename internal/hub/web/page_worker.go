package web

// The Worker detail page (Story 5.7): /workers/<id>. A Worker name in any list is a link
// to this page, so that the Worker is an entity with its own view, as a session is. The
// page is a guarded READ: it shows nothing the lists would not, and decides nothing.
//
//   - The Worker is addressed by its canonical id. A display name is not unique (two owners
//     may have a Worker of the same name) and never addresses a Worker here.
//   - Everything shown comes from the same authorised snapshot as the Workers and Sessions
//     lists (the Hub's own REST read as the signed-in user, in the scope of the request:
//     Mine, or All users for an administrator who acts as themselves). A Worker that is not
//     in that snapshot, because it does not exist, belongs to someone else, or belongs to
//     someone else's scope, is the same plain 404 as an unknown id: nothing leaks, and an
//     old cookie, another account or another scope cannot read it.
//   - The New session button is the existing route (POST /w/<id>/sessions, the same CSRF
//     and operation checks) and is offered only when this person may operate the Worker
//     (an administrator, or its owner; never while acting as someone else who is not) and
//     the Worker is online. The page hides what the API would refuse; the API still decides.
//   - The sessions table is the sessions list, narrowed to this Worker, with the same row
//     behaviour: the session name, or anywhere else in the row, opens the session inspector.
//   - Nothing is invented: no host name, version, uptime or capability that the Hub does not
//     report. The page lists the name, the owner (when the scope shows owners), the kind, the
//     status, the protocol the Worker negotiated and its sessions.
//   - "Who can access this Worker" (epic E4, change map item W10; shown to the owner and
//     administrators): the Workers, people and API keys of the access map the Hub would send
//     the Worker now and what each may do, and the serial of the map the Worker
//     acknowledged (worker_access_get).
//
// The page updates live through its own stream (/live/workers/<id>), which renders the same
// fragment from a fresh snapshot of the stream's own request, so a Worker that goes offline,
// a session that appears and a Worker that leaves the list show without a reload.

import (
	"bytes"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// Paths of the Worker detail page.
const (
	pathWorkerPattern     = "/workers/{worker}"
	pathLiveWorkerPattern = "/live/workers/{worker}"
)

// WorkerPath returns the path of the detail page of a Worker, by canonical id. With all set
// the link keeps the All users scope, without which an administrator would land in Mine,
// where another owner's Worker is (correctly) not found.
func WorkerPath(id string, all bool) string {
	return scopedLink("/workers/"+url.PathEscape(id), all)
}

// WorkerView is what the "worker_results" fragment sees: one Worker and its sessions.
type WorkerView struct {
	Worker WorkerRow
	// Sessions are the Worker's sessions of the snapshot, with the same fields as the
	// session list (HideWorker is set).
	Sessions []SessionRow
	// ShowOwner is true in the All users scope (the session table then has an Owner column).
	ShowOwner bool
	// OnWorker tells the session table that every row is of this Worker.
	OnWorker bool
	// ShowKeep adds the Keep column to the session table (see [DashboardView]).
	ShowKeep bool
	// Operate is whether this person may operate the Worker (the New session button).
	Operate bool
	// Gone is set when the Worker is not in the snapshot (it left the list while the page
	// was open): the fragment then says so instead of showing stale facts.
	Gone         bool
	Notice       string
	SessionsText string
	// SessionsURL is the session list narrowed to this Worker, in the same scope.
	SessionsURL string
	// Checked is when the Hub read this status; RefreshURL the post of Refresh.
	Checked    template.HTML
	RefreshURL string
}

// WorkerPage is what worker.html sees as .Data.
type WorkerPage struct {
	WorkerView
	Scope     string
	CanFilter bool
	MineURL   string
	AllURL    string
	// ListURL is the Workers list in the same scope; LiveURL the stream of this page.
	ListURL string
	LiveURL string
	// ShareURL is the share panel of the Worker (Story 4.15); empty when this person
	// may not operate the Worker, so the page offers nothing the API would refuse.
	ShareURL string
	// AccessURL is the read-only Access panel of the Worker; set with ShareURL.
	AccessURL string
	// DebugURL is the Debug panel of the Worker (v0.10.0); empty when this
	// person may not operate the Worker.
	DebugURL string
	// WorkURL is the Work panel of the Worker (AND-09: Resume work while work
	// is paused on the device); empty when this person may not operate it.
	WorkURL string
	// DiagURL is the Diagnostics panel (connection, device, read-only
	// journal); empty when this person may not operate the Worker.
	DiagURL string
	// RenameURL is the post of the Rename form (worker_rename); empty when
	// this person may not operate the Worker (the owner and admins may).
	RenameURL string
	// MaxName bounds the name field of the Rename form.
	MaxName int
	// HiddenURL is the Hidden sessions panel of the Worker (v0.23.0); empty
	// when this person may not operate the Worker.
	HiddenURL string
	// AppUpdateURL is the App updates panel (v0.24.0): set for an
	// administrator on the page of an Android Worker.
	AppUpdateURL string
	// UnattendedURL is the Unattended panel (contract C1): set for a person
	// who may operate an Android Worker, or one that is unattended while
	// offline; only an administrator can change it.
	UnattendedURL string
	// DeviceURL is the Device control panel (on-device adb); the panel
	// renders nothing for a Worker that is not Android. Empty when this person
	// may not operate the Worker.
	DeviceURL string
	// AppsURL is the "Install an app from Minion files" panel (app_install,
	// v0.25.0): set when this person may operate an Android Worker that
	// announced app.install.v1.
	AppsURL string
	// PackagesURL is the "Managed packages" panel (device_packages through
	// the controller, AND-12/AND-35): set when this person may operate an
	// Android Worker that relays to its controller.
	PackagesURL string
	// HandsoffURL is the "Hands-off" panel (device_handsoff, DESIGN-15):
	// set when this person may operate an Android Worker that offers it.
	HandsoffURL string
	// AccessMap is the section "Who can access this Worker"; nil when this
	// person may not operate the Worker.
	AccessMap *WorkerMapView
	// Name is the heading (the Worker's name; the id when it has none).
	Name    string
	Context string
}

// WorkerMapView is the section "Who can access this Worker" (epic E4, change
// map item W10, proposal P9), read only, from worker_access_get.
type WorkerMapView struct {
	// Error says why the map could not be read.
	Error string
	// NoMap is set for a Worker that is not approved: it gets no map.
	NoMap bool
	// Acked is the serial of the map the Worker acknowledged on its current
	// connection; empty when it holds none.
	Acked string
	// Self is what the Worker's own identity may do on itself; PreviewOnly
	// is the Hub's preview-only restriction.
	Self        string
	PreviewOnly bool
	Peers       []WorkerMapPeer
	Users       []WorkerMapUser
	Keys        []WorkerMapKey
	// You are the effective rights of the person looking, on this Worker
	// (AND-23): one line per kind of action, separately.
	You []string
	// Can is what callers can do on this Worker now: create, view, type,
	// upload and install, each with the side (Hub or device) that owns a
	// refusal (AND-25).
	Can []string
	// KeyWorker is the Worker an automation key would reach (one Hub
	// delegation action, AND-23): a new API key for this Worker with read,
	// file and app install actions, shown once.
	KeyWorker, KeyName, KeysURL string
}

// WorkerMapPeer is a Worker of the map with its rules, one line each.
type WorkerMapPeer struct {
	Name, ID string
	Rules    []string
}

// WorkerMapUser is a person of the map and what the person may do.
type WorkerMapUser struct{ Name, ID, Actions string }

// WorkerMapKey is a live API key of the map: what it may do, its person and,
// for a bound key, the Worker that holds it.
type WorkerMapKey struct{ Name, ID, User, Actions, HeldBy string }

// workerAccessMap reads the section "Who can access this Worker". A failure
// is shown in the section; the rest of the page does not depend on it.
func workerAccessMap(r *http.Request, id, name string) *WorkerMapView {
	c, err := sessionCaller()
	if err != nil {
		return &WorkerMapView{Error: "This page is not connected to the Hub yet."}
	}
	var res ops.WorkerAccessGetResult
	if err := c.CallOp(r, ops.OpWorkerAccessGet, ops.WorkerAccessGetArgs{WorkerID: id}, &res); err != nil {
		return &WorkerMapView{Error: "Could not read who can access this Worker: " + failureText(err)}
	}
	v := newWorkerMapView(res)
	if _, _, ok := requestUser(r); ok && res.Map != nil {
		// D9: the Hub's own decision per action for this person on this
		// Worker (the People and API keys switch included), not the map's
		// maximum.
		var rights ops.WorkerRightsGetResult
		if err := c.CallOp(r, ops.OpWorkerRightsGet, ops.WorkerRightsGetArgs{WorkerID: id}, &rights); err != nil {
			v.You = []string{"Could not read your rights here: " + failureText(err)}
		} else {
			v.You = yourRights(rights)
		}
		v.KeyWorker, v.KeysURL = id, pathAPIKeys
		v.KeyName = "automation"
		if name != "" {
			v.KeyName = name + " automation"
		}
		if len(v.KeyName) > ops.MaxAPIKeyNameLen {
			v.KeyName = v.KeyName[:ops.MaxAPIKeyNameLen]
		}
	}
	return v
}

// workerCapabilities says what callers can do on the Worker w now, one line
// each for create, view, type, upload and install, and which side owns a
// refusal (AND-25): the Hub (its preview-only restriction, its hidden-sessions
// policy) or the device (its own preview_only and allow_new_sessions). A
// device restriction is as the Worker reported it when it connected.
func workerCapabilities(w WorkerRow, hubPreview bool) []string {
	preview := ""
	switch {
	case hubPreview:
		preview = "refused: the Hub made this Worker preview only (Access, preview only)"
	case w.LocalPreviewOnly:
		preview = "refused: this device is set to preview only (its own setting preview_only)"
	}
	create := "allowed"
	switch {
	case preview != "":
		create = preview
	case w.NewSessionsOff:
		create = "refused by this device (allow_new_sessions is off); existing sessions keep working"
	case w.NewSessionRefused != "":
		create = "refused by the Hub's hidden-sessions policy (see Hidden sessions)"
	}
	typing := "allowed in shared sessions"
	upload, download := fileEffectLine(w, ops.FileEffectReceive), fileEffectLine(w, ops.FileEffectSend)
	if preview != "" {
		typing, upload = preview, preview
	}
	out := []string{
		"Create sessions: " + create,
		"View sessions: the sessions this device shares (change them under Sharing)",
		"Type in sessions: " + typing,
		"Upload files: " + upload,
		"Download files: " + download,
	}
	if w.Android {
		install := "allowed"
		switch {
		case preview != "":
			install = preview
		case !w.InstallsApps && w.Online:
			install = "not offered by this device's Minion app (update it)"
		}
		out = append(out, "Install apps: "+install)
	}
	return out
}

// fileEffectLine is the effective state of one file effect on the Worker w
// (receive: an upload to it, send: a download from it) and the layer that
// refuses it (gate finding 24): the Hub-wide file_transfer_policy, the Hub's
// setting for this Worker, then the device's own file_transfer switch.
func fileEffectLine(w WorkerRow, effect string) string {
	hub := ""
	if w.HubFiles != nil {
		hub = w.HubFiles.Receive
		if effect == ops.FileEffectSend {
			hub = w.HubFiles.Send
		}
	}
	switch hub {
	case ops.FileRuleHubOff:
		return "refused by the Hub's file transfer policy (Settings, file_transfer_policy)"
	case ops.FileRuleWorkerOff:
		return "refused by the Hub's file transfer setting for this Worker"
	}
	if w.LocalFileTransfer != "" && !ops.WorkerFileModeAllows(w.LocalFileTransfer, effect) {
		return "refused by this device (its file_transfer setting is " + w.LocalFileTransfer + ")"
	}
	switch {
	case hub == ops.FileRuleAdminsOnly:
		return "administrators only (the Hub's file transfer policy)"
	case hub == ops.FileRuleAllowed && w.LocalFileTransfer != "":
		return "allowed"
	case hub == ops.FileRuleAllowed:
		return "allowed by the Hub (the device's own setting is not known while it is offline)"
	}
	return "allowed unless the Hub's or the device's file transfer setting refuses it"
}

// yourRights is what the person uid may do on the Worker of the map, one
// line per kind of action (AND-23: read, write and install stay separate).
func yourRights(res ops.WorkerRightsGetResult) []string {
	right := map[ops.Action]ops.WorkerRight{}
	for _, r := range res.Rights {
		right[r.Action] = r
	}
	say := func(label string, act ops.Action) string {
		r := right[act]
		if r.Allowed {
			return label + " yes"
		}
		if r.Reason == "" {
			return label + " no"
		}
		return label + " no (" + r.Reason + ")"
	}
	out := []string{
		"Sessions: " + say("view", ops.ActionRead) + "; " + say("type", ops.ActionOperate),
		"Files: " + say("list and pull", ops.ActionFileRead) + "; " + say("push", ops.ActionFileWrite),
		"Apps: " + say("install", ops.ActionAppInstall),
	}
	if res.KeyExpiresAt != nil {
		out = append(out, "Your API key expires "+time.Time(*res.KeyExpiresAt).UTC().Format("2006-01-02 15:04")+" UTC")
	}
	for _, g := range res.Grants {
		line := "Grant " + g.ID + ": " + g.Level
		if g.TargetSession != "" {
			line += " on session " + g.TargetSession
		}
		if g.ExpiresAt != nil {
			line += ", expires " + time.Time(*g.ExpiresAt).UTC().Format("2006-01-02 15:04") + " UTC"
		}
		out = append(out, line)
	}
	return out
}

// newWorkerMapView lays out the result of worker_access_get, in the order of
// the map.
func newWorkerMapView(res ops.WorkerAccessGetResult) *WorkerMapView {
	m := res.Map
	if m == nil {
		return &WorkerMapView{NoMap: true}
	}
	v := &WorkerMapView{Self: ops.ActionsText(m.Self.WorkerActions), PreviewOnly: m.Self.PreviewOnly}
	if res.AckedSerial != nil {
		v.Acked = strconv.FormatUint(*res.AckedSerial, 10)
	}
	label := func(name, id string) string {
		if name == "" {
			return id
		}
		return name
	}
	workers := map[string]string{m.WorkerID: "this Worker"}
	for _, p := range m.Peers {
		if p.WorkerID != m.WorkerID {
			workers[p.WorkerID] = label(p.Name, p.WorkerID)
		}
		row := WorkerMapPeer{Name: label(p.Name, p.WorkerID), ID: p.WorkerID}
		for _, rule := range p.Rules {
			row.Rules = append(row.Rules, rule.Text())
		}
		v.Peers = append(v.Peers, row)
	}
	for _, u := range m.Users {
		v.Users = append(v.Users, WorkerMapUser{Name: label(u.Name, u.UserID), ID: u.UserID, Actions: ops.ActionsText(u.Actions)})
		for _, k := range u.Keys {
			row := WorkerMapKey{Name: label(k.Name, k.KeyID), ID: k.KeyID, User: label(u.Name, u.UserID), Actions: ops.ActionsText(k.Actions)}
			if k.WorkerID != "" {
				row.HeldBy = label(workers[k.WorkerID], k.WorkerID)
			}
			v.Keys = append(v.Keys, row)
		}
	}
	return v
}

// EmptyReason tells why the Worker lists no session: "failed" (its listing
// failed when it connected and no list arrived since; the Hub learns of a
// later failure only at the next connection), "waiting" (connected,
// its first list has not arrived), "none" (its list is empty) or "" (offline,
// or an older Hub that does not say).
func (v WorkerView) EmptyReason() string {
	w := v.Worker
	switch {
	case !w.Online || len(v.Sessions) > 0:
		return ""
	case w.SessionsSynced:
		return "none"
	case w.SessionsListError != "":
		return "failed"
	}
	return "waiting"
}

// EmptyTitle is the heading of the empty session list.
func (v WorkerView) EmptyTitle() string {
	switch v.EmptyReason() {
	case "failed":
		return "Listing the sessions failed (as of the last connection)"
	case "waiting":
		return "Waiting for the first session list"
	case "none":
		return "No visible sessions on this worker"
	}
	return "No sessions on this worker"
}

// Crumbs implements [Crumbed]: a Worker lives below the Workers list.
func (p WorkerPage) Crumbs() []Crumb {
	return []Crumb{{Label: "Control center", Path: "/"}, {Label: "Workers", Path: p.ListURL}, {Label: p.Name}}
}

// newWorkerView builds the fragment data of one snapshot. It never invents: a Worker that the
// snapshot does not list is Gone.
func newWorkerView(d Dashboard, all bool, id string, operate bool) WorkerView {
	v := newDashboardView(d, all)
	out := WorkerView{ShowOwner: all, OnWorker: true, Notice: d.Notice, Checked: checkedTime(nil, "Never"), RefreshURL: WorkerRefreshPath(id)}
	i := slices.IndexFunc(v.Workers, func(w WorkerRow) bool { return w.ID == id })
	if i < 0 {
		out.Gone = true
		return out
	}
	out.Worker = v.Workers[i]
	out.Worker.Sessions = nil
	if out.Worker.Online && !out.Worker.Pending && out.Worker.SessionsSynced {
		// The Hub's copy follows the connected Worker's events: current now.
		now := refreshNow().UnixMilli()
		out.Checked = checkedTime(&now, "Never")
	}
	// The action addresses the Worker by its canonical id (a name is not unique); the route resolves an id like a name.
	out.Worker.NewURL = NewSessionPath(id)
	for _, x := range v.Sessions {
		if x.WorkerID == id {
			x.HideWorker = true
			out.Sessions = append(out.Sessions, x)
			out.ShowKeep = out.ShowKeep || x.CanKeep || x.Keep
		}
	}
	for i := range out.Sessions {
		out.Sessions[i].ShowKeep = out.ShowKeep
	}
	out.Operate = operate && out.Worker.Online && !out.Worker.Pending
	if !operate {
		// The approval buttons are offered to whoever may operate the Worker.
		out.Worker.ApproveURL, out.Worker.RemoveURL = "", ""
	} else {
		// "Forget this Worker" (A22): any Worker, approved or not.
		out.Worker.RemoveURL = WorkerRemovePath(id)
	}
	out.SessionsText = countText(len(out.Sessions), len(out.Sessions), "session", "sessions")
	out.SessionsURL = out.Worker.SessionsURL
	return out
}

// workerOperate is whether the request's user may operate the Worker: the base permission of
// AD-11, as the session page computes it (an administrator operates every Worker, the owner
// the own ones; while an administrator acts as another user the API treats the session as
// that user, so the page does too). A failure is "no": the button is only a convenience.
func workerOperate(r *http.Request, id string) bool {
	c, err := sessionCaller()
	if err != nil {
		return false
	}
	uid, admin, ok := requestUser(r)
	if !ok {
		return false
	}
	var res ops.WorkersListResult
	if err := c.CallOp(r, ops.OpWorkersList, ops.WorkersListArgs{All: admin}, &res); err != nil {
		return false
	}
	for _, w := range res.Workers {
		if w.ID == id {
			return admin || w.OwnerID == uid
		}
	}
	return false
}

func workerData(get func() LiveSource) func(*http.Request) (any, error) {
	return func(r *http.Request) (any, error) {
		src := get()
		if src == nil {
			return nil, &StatusError{Code: http.StatusServiceUnavailable, Message: "This page is not connected to the Hub yet."}
		}
		all, canFilter := dashboardScope(r)
		d, err := src.Snapshot(r, all)
		if err != nil {
			return nil, pageError(err)
		}
		id := r.PathValue("worker")
		operate := workerOperate(r, id)
		v := newWorkerView(d, all, id, operate)
		if v.Gone && slices.ContainsFunc(d.Desktops, func(x DesktopRow) bool { return x.ID == id }) {
			// A desktop Worker has its own view on RDP Desktops.
			return nil, &StatusError{Code: http.StatusSeeOther, Location: DesktopWorkerPath(id)}
		}
		if v.Gone {
			return nil, ErrNotFound() // the same answer for an unknown id, another owner's Worker and another scope
		}
		own := "/workers/" + url.PathEscape(id)
		p := WorkerPage{WorkerView: v, Scope: scopeMine, CanFilter: canFilter, MineURL: own, AllURL: own + "?scope=all",
			ListURL: scopedLink(pathWorkers, all), LiveURL: "/live/workers/" + url.PathEscape(id), Name: v.Worker.Name, Context: principalContext(r)}
		if p.Name == "" {
			p.Name = id
		}
		if operate {
			p.ShareURL = SharePath(id)
			p.AccessURL = WorkerAccessPath(id)
			p.DebugURL = DebugPath(id)
			p.WorkURL = WorkPath(id)
			p.DiagURL = DiagPath(id)
			p.RenameURL = WorkerRenamePath(id)
			p.MaxName = ops.MaxWorkerNameLen
			p.HiddenURL = WorkerHiddenPath(id)
			p.DeviceURL = WorkerDevicePath(id)
			if v.Worker.InstallsApps {
				p.AppsURL = WorkerAppsPath(id)
			}
			if v.Worker.ManagesPackages {
				p.PackagesURL = WorkerPackagesPath(id)
			}
			if v.Worker.OffersHandsoff {
				p.HandsoffURL = WorkerHandsoffPath(id)
			}
		}
		if operate {
			p.AccessMap = workerAccessMap(r, id, v.Worker.Name)
			if p.AccessMap.Error == "" && !p.AccessMap.NoMap {
				p.AccessMap.Can = workerCapabilities(v.Worker, p.AccessMap.PreviewOnly)
			}
		}
		if v.Worker.Android && (operate || isAdminRequest(r)) {
			// AND-37: the owner sees the effective policy too; only an
			// administrator changes it.
			p.AppUpdateURL = WorkerAppUpdatePath(id)
		}
		if operate && !v.Worker.Pending && (v.Worker.Android || v.Worker.Unattended) {
			p.UnattendedURL = WorkerUnattendedPath(id)
		}
		if all {
			p.Scope = scopeAll
			p.LiveURL += "?scope=all"
		}
		return p, nil
	}
}

// renderWorkerFragment renders the fragment of one snapshot for the live stream.
func renderWorkerFragment(v WorkerView) (string, error) {
	var buf bytes.Buffer
	if err := fragmentTemplates.ExecuteTemplate(&buf, "worker_results", v); err != nil {
		return "", fmt.Errorf("web: render the worker fragment: %w", err)
	}
	return buf.String(), nil
}

func workerLiveHandler(get func() LiveSource, log *slog.Logger) *liveHandler {
	h := registeredLiveHandler(get, log)
	h.render = func(d Dashboard, all bool, r *http.Request) (string, error) {
		id := r.PathValue("worker")
		return renderWorkerFragment(newWorkerView(d, all, id, workerOperate(r, id)))
	}
	return h
}

// registerWorkerPage adds the Worker detail page and its stream to reg.
func registerWorkerPage(reg *Registry, get func() LiveSource, log *slog.Logger) error {
	if err := reg.RegisterPage(Page{Pattern: pathWorkerPattern, Title: "Worker", Template: "worker.html", Inspector: true, Data: workerData(get)}); err != nil {
		return err
	}
	return reg.RegisterRoute(Route{Pattern: "GET " + pathLiveWorkerPattern, Handler: workerLiveHandler(get, log)})
}

// sameSessionNames reports whether the Hub's copy lists exactly the sessions
// the Worker just reported. Without a copy to compare it says no.
func sameSessionNames(r *http.Request, id string, fresh []ops.SessionInfo) bool {
	src := currentLiveSource()
	if src == nil {
		return false
	}
	d, err := src.Snapshot(r, true)
	if err != nil {
		return false
	}
	have := map[string]bool{}
	for _, x := range d.Sessions {
		if x.WorkerID == id {
			have[x.Name] = true
		}
	}
	if len(have) != len(fresh) {
		return false
	}
	for _, x := range fresh {
		if !have[x.Name] {
			return false
		}
	}
	return true
}

// WorkerRefreshPath is the post of the Refresh button of the Worker page.
func WorkerRefreshPath(id string) string { return "/workers/" + url.PathEscape(id) + "/refresh" }

// handleWorkerRefresh re-reads the Worker's status from the Worker itself (its
// session list) and answers with the new "Last checked". At most one refresh
// per Worker per refreshEvery.
func handleWorkerRefresh(w http.ResponseWriter, r *http.Request, c OpCaller, _ pageUser) {
	id := r.PathValue("worker")
	var list ops.WorkersListResult
	if err := c.CallOp(r, ops.OpWorkersList, ops.WorkersListArgs{All: true}, &list); err != nil {
		writeResultError(w, failureText(err))
		return
	}
	i := slices.IndexFunc(list.Workers, func(wk ops.WorkerInfo) bool { return wk.ID == id })
	if i < 0 {
		// Only a visible Worker touches the shared limiter or learns of its use.
		writeResultError(w, "That Worker is not available to refresh.")
		return
	}
	known := list.Workers[i]
	if !known.Online || known.Pending {
		writeResultError(w, "That Worker is offline or waiting for approval, so there is nothing to refresh.")
		return
	}
	name := known.Name
	if name == "" {
		name = id
	}
	if !workerRefresh.allow(id) {
		writeResultInfo(w, "Checked less than "+strconv.Itoa(int(refreshEvery/time.Second))+" seconds ago. Showing the latest status.")
		return
	}
	var sessions ops.SessionsListResult
	err := c.CallOp(r, ops.OpSessionsList, struct {
		WorkerID string `json:"worker_id"`
	}{id}, &sessions)
	if err != nil {
		workerRefresh.forget(id) // a failed attempt does not use the cooldown
		writeResultError(w, "Could not refresh "+name+": "+failureText(err)+".")
		return
	}
	// The page shows the Hub's own copy of the session list. When the Worker
	// answers but the Hub has no confirmed list, the page is behind: say so
	// and keep the old "Last checked" instead of claiming a new check.
	if !known.SessionsSynced || known.SessionsListError != "" {
		writeResultInfo(w, name+" listed "+countText(len(sessions.Sessions), len(sessions.Sessions), "session", "sessions")+", but the Hub has not received that list yet, so this page may show older rows. Reload in a moment.")
		return
	}
	// "Last checked" describes the rows on screen: advance it only when the
	// Hub's own copy lists the sessions the Worker just reported.
	if !sameSessionNames(r, id, sessions.Sessions) {
		writeResultInfo(w, name+" listed "+countText(len(sessions.Sessions), len(sessions.Sessions), "session", "sessions")+", which differs from the rows on this page. The page is behind; reload in a moment.")
		return
	}
	now := refreshNow().UnixMilli()
	w.Header().Set("HX-Retarget", "#worker-checked")
	w.Header().Set("HX-Reswap", "outerHTML")
	writeFragment(w, []byte(`<span id="worker-checked">`+string(checkedTime(&now, "Never"))+`</span>`))
}
