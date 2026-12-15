package web

// Scan to join (v0.35.0): the QR code of an invitation code and the one flow
// from scanning to approving.
//
// Every answer that shows a code (Create the code on Add worker, Show code on
// Invitations with a password, and the answer page of a new sign-in at the
// identity provider) shows it as a QR code too: "<Hub address>/join#code=
// <code>", drawn by the Hub as inline SVG. The code is in the fragment, so a
// browser that opens the address never sends it; the Android app reads the
// QR with its own scanner and joins with the address and the code. A click
// shows the QR large in a dialog.
//
// Under the QR a wait panel lists the devices that enrolled with this code,
// polled while the page is visible (onboarding.js): a pending one with its
// name, platform, source address and the six words of its key, and Approve
// and Reject; one approved, or approved at once by the code, as joined. The
// page moves to a device that appears by itself. Approve and Reject answer in
// place, without the reload of the Workers page, so that the QR of a code
// with uses left stays on the screen.
//
// The panel shows only what the signed-in user's own invitation_list and
// workers_list return: a Worker the user may not read is never listed.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/qr"
)

// Paths of the scan-to-join pages.
const (
	// pathJoin is the page a camera app opens for the QR code of a code; the
	// code itself is in the fragment, which the browser never sends.
	pathJoin = "/join"
	// joinFragment starts the fragment that holds the code.
	joinFragment = "#code="
	// maxJoinQRText is the longest text the Hub draws as a QR code (bytes).
	maxJoinQRText = 512
)

// invitationDevicesPath is the polled wait panel of the invitation id.
func invitationDevicesPath(id string) string {
	return pathInvitations + "/" + url.PathEscape(id) + "/devices"
}

// joinQRText is the text of the QR code that joins a device with code at the
// Hub server, or "" when it would be longer than [maxJoinQRText].
func joinQRText(server, code string) string {
	t := strings.TrimRight(server, "/") + pathJoin + joinFragment + code
	if server == "" || code == "" || len(t) > maxJoinQRText {
		return ""
	}
	return t
}

// InviteQR is the QR block of a code an answer shows: the code as a QR code,
// its large view, and the wait panel of the devices that use it. It holds the
// code; it is rendered only in the answer that shows the code.
type InviteQR struct {
	// ID is the invitation's id (not a secret), PairingID its first four
	// characters as the Invitations page lists it.
	ID, PairingID string
	Code          string
	// SVG is the QR code drawn by the Hub (inline, black on white).
	SVG template.HTML
	// AtOnce: the code approves a Worker at once (known when the code is
	// made; the wait panel says it for the other answers).
	AtOnce bool
	// Wait is the first render of the wait panel.
	Wait InviteDevices
}

// newInviteQR returns the QR block of the code of invitation id, or nil when
// the Hub knows no address a Worker can use or the text is too long for a QR
// code. server is the address of [usableHubURL].
func newInviteQR(server, id, pairingID, code string, atOnce bool) *InviteQR {
	text := joinQRText(server, code)
	if text == "" || !ops.ValidUUIDv7(id) {
		return nil
	}
	c, err := qr.Encode(text)
	if err != nil {
		return nil
	}
	return &InviteQR{
		ID: id, PairingID: pairingID, Code: code, AtOnce: atOnce,
		// The SVG has no script, style or link, and escapes its label.
		SVG:  template.HTML(c.SVG("QR code of the invitation code " + pairingID + ": scan it with the Minion app")), //nolint:gosec // drawn by internal/qr, see above
		Wait: InviteDevices{ID: id, URL: invitationDevicesPath(id), Waiting: true, AtOnce: atOnce},
	}
}

// InviteDevices is the wait panel of one invitation: what invite_devices
// renders and the poll answers.
type InviteDevices struct {
	ID string
	// URL is the address the panel polls, with the version of this render;
	// "" when nothing can change any more and the panel no longer polls.
	URL string
	// Waiting: the code can still enroll a device; Left of MaxUses are left.
	Waiting       bool
	Left, MaxUses int
	// AtOnce: the code approves a Worker at once.
	AtOnce bool
	// Ended says why the code enrolls no more devices: used up, expired,
	// revoked or no longer listed; "" while it waits or before it is known.
	Ended string
	// Devices are the Workers that enrolled with the code, in the order they
	// enrolled, so that a new one is appended and nothing moves.
	Devices []InviteDevice
	// Pending counts the Devices that wait for approval.
	Pending int
}

// DeviceIDs lists the ids of the devices, for the script that moves the page
// to a new one.
func (d InviteDevices) DeviceIDs() string {
	ids := make([]string, len(d.Devices))
	for i, w := range d.Devices {
		ids[i] = w.ID
	}
	return strings.Join(ids, " ")
}

// InviteDevice is one Worker that enrolled with the code.
type InviteDevice struct {
	ID, Name string
	// Platform is the OS and architecture the connected Worker reported, ""
	// before it connected.
	Platform string
	// From is the address it enrolled from.
	From string
	// Words and Fingerprint are its key's fingerprint as six words and as
	// 52 characters.
	Words, Fingerprint string
	Pending, AtOnce    bool
	// ApproveURL and RejectURL are the posts of the panel; WorkerURL the
	// Worker's page.
	ApproveURL, RejectURL, WorkerURL string
}

// inviteDevicePath is a post of the wait panel on one of its devices.
func inviteDevicePath(id, worker, action string) string {
	return invitationDevicesPath(id) + "/" + url.PathEscape(worker) + "/" + action
}

// inviteDevices reads the wait panel of invitation id as the signed-in user:
// the code from invitation_list, the Workers that enrolled with it from
// workers_list (an admin's list of every user's Workers: a device of the code
// that an admin reassigned stays in the panel).
func inviteDevices(r *http.Request, c OpCaller, u pageUser, id string) (InviteDevices, error) {
	out := InviteDevices{ID: id}
	var codes ops.InvitationCodeListResult
	if err := c.CallOp(r, ops.OpInvitationList, ops.InvitationCodeListArgs{}, &codes); err != nil {
		return out, err
	}
	var code *ops.InvitationCodeInfo
	for i := range codes.Invitations {
		if codes.Invitations[i].ID == id {
			code = &codes.Invitations[i]
			break
		}
	}
	if code == nil {
		out.Ended = "This invitation is no longer listed."
		return out, nil
	}
	out.AtOnce, out.MaxUses = code.ApproveAtOnce, code.MaxUses
	var list ops.WorkersListResult
	if err := c.CallOp(r, ops.OpWorkersList, ops.WorkersListArgs{All: u.Admin}, &list); err != nil {
		return out, err
	}
	var mine []ops.WorkerInfo
	for _, w := range list.Workers {
		if w.InvitationID == id {
			mine = append(mine, w)
		}
	}
	sort.SliceStable(mine, func(i, j int) bool {
		a, b := mine[i].EnrolledAt, mine[j].EnrolledAt
		switch {
		case a == nil || b == nil:
			return a == nil && b != nil
		case !a.Time().Equal(b.Time()):
			return a.Time().Before(b.Time())
		}
		return mine[i].ID < mine[j].ID
	})
	for _, w := range mine {
		d := InviteDevice{
			ID: w.ID, Name: w.Name, From: w.EnrollAddr, Words: w.FingerprintWords, Fingerprint: w.Fingerprint,
			Pending: w.Pending, AtOnce: w.ApprovedAtOnce, WorkerURL: WorkerPath(w.ID, w.OwnerID != u.ID),
			ApproveURL: inviteDevicePath(id, w.ID, "approve"), RejectURL: inviteDevicePath(id, w.ID, "reject"),
		}
		if w.OS != "" {
			d.Platform = w.OS
			if w.Arch != "" {
				d.Platform += "/" + w.Arch
			}
		}
		if d.Pending {
			out.Pending++
		}
		out.Devices = append(out.Devices, d)
	}
	switch code.State {
	case ops.InvitationActive:
		if code.Uses < code.MaxUses {
			out.Waiting, out.Left = true, code.MaxUses-code.Uses
		} else {
			out.Ended = "This code is used up."
		}
	case ops.InvitationUsed:
		out.Ended = "This code is used up."
	case ops.InvitationExpired:
		out.Ended = "This code has expired."
	case ops.InvitationRevoked:
		out.Ended = "This code was revoked."
	default:
		out.Ended = "This code can no longer be used."
	}
	return out, nil
}

// handleInvitationDevices answers the poll of a wait panel: the panel again
// when it changed since the version v the page has, else 204 No Content
// (htmx then keeps the element as it is). The panel polls on while the code
// can enroll a device or a device that used it waits for approval.
func handleInvitationDevices(w http.ResponseWriter, r *http.Request, c OpCaller, u pageUser) {
	id := r.PathValue("id")
	if !ops.ValidUUIDv7(id) {
		http.NotFound(w, r)
		return
	}
	d, err := inviteDevices(r, c, u, id)
	if err != nil {
		// Not a 2xx: htmx keeps the panel, and the page polls again later.
		http.Error(w, failureText(err), http.StatusServiceUnavailable)
		return
	}
	t := invitationFragments()
	var inner bytes.Buffer
	if err := t.ExecuteTemplate(&inner, "invite_devices_body", d); err != nil {
		http.Error(w, "the answer could not be rendered", http.StatusInternalServerError)
		return
	}
	sum := sha256.Sum256(inner.Bytes())
	version := hex.EncodeToString(sum[:8])
	if r.URL.Query().Get("v") == version {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if d.Waiting || d.Pending > 0 {
		d.URL = invitationDevicesPath(id) + "?v=" + version
	}
	writeFragmentTemplate(w, t, "invite_devices", d)
}

// inviteDeviceRead returns the device worker of invitation id as the signed-in
// user reads it now, or false when it is not one of the code's devices.
func inviteDeviceRead(r *http.Request, c OpCaller, u pageUser, id, worker string) (InviteDevice, bool, error) {
	d, err := inviteDevices(r, c, u, id)
	if err != nil {
		return InviteDevice{}, false, err
	}
	for _, x := range d.Devices {
		if x.ID == worker {
			return x, true, nil
		}
	}
	return InviteDevice{}, false, nil
}

// inviteAnswer ends a post of the wait panel: a status line in the panel's
// result area, and the event that makes the panel poll at once. The page is
// not reloaded: the QR of a code with uses left stays.
func inviteAnswer(w http.ResponseWriter, text string, ok bool) {
	if !ok {
		writeResultError(w, text)
		return
	}
	var buf bytes.Buffer
	_ = template.Must(template.New("ok").Parse(`<p class="notice notice-info" role="status">{{.}}</p>`)).Execute(&buf, text)
	w.Header().Set("HX-Trigger", "invite-poll-now")
	writeFragment(w, buf.Bytes())
}

// handleInviteApprove approves a device of the wait panel: worker_approve as
// the signed-in user with the fingerprint the panel showed.
func handleInviteApprove(w http.ResponseWriter, r *http.Request, c OpCaller, u pageUser) {
	id, worker := r.PathValue("id"), r.PathValue("worker")
	if !ops.ValidUUIDv7(id) || !ops.ValidUUIDv7(worker) {
		writeResultError(w, "That is not a device of this invitation.")
		return
	}
	d, ok, err := inviteDeviceRead(r, c, u, id, worker)
	switch {
	case err != nil:
		writeResultError(w, failureText(err))
		return
	case !ok:
		writeResultError(w, "That is not a device of this invitation, or it was removed.")
		return
	case !d.Pending:
		inviteAnswer(w, d.Name+" is already approved.", true)
		return
	}
	args := ops.WorkerApproveArgs{WriteArgs: newWriteArgs(), WorkerID: worker, Fingerprint: r.PostFormValue("fingerprint")}
	var res ops.WriteResult
	if err := c.CallOp(r, ops.OpWorkerApprove, args, &res); err != nil {
		writeResultError(w, failureText(err))
		return
	}
	if res.Outcome != "" && res.Outcome != ops.OutcomeDelivered {
		writeResultError(w, "The change was not applied"+reasonSuffix(res.Reason)+".")
		return
	}
	inviteAnswer(w, d.Name+" is approved. It reconnects within moments and then receives operations.", true)
}

// handleInviteReject removes a device of the wait panel that still waits for
// approval: it reads the device again first, and the removal itself
// (only_pending) refuses one that was approved meanwhile, in its transaction
// (its own page removes such a Worker on purpose).
func handleInviteReject(w http.ResponseWriter, r *http.Request, c OpCaller, u pageUser) {
	id, worker := r.PathValue("id"), r.PathValue("worker")
	if !ops.ValidUUIDv7(id) || !ops.ValidUUIDv7(worker) {
		writeResultError(w, "That is not a device of this invitation.")
		return
	}
	d, ok, err := inviteDeviceRead(r, c, u, id, worker)
	switch {
	case err != nil:
		writeResultError(w, failureText(err))
		return
	case !ok:
		writeResultError(w, "That is not a device of this invitation, or it was removed.")
		return
	case !d.Pending:
		writeResultError(w, d.Name+" was approved meanwhile, so it was not rejected. Remove it on its Worker page if you mean to.")
		return
	}
	// only_pending: the Hub checks again, in the removal itself, that the
	// device still waits for approval.
	args := ops.WorkerRemoveArgs{WriteArgs: newWriteArgs(), WorkerID: worker, OnlyPending: true}
	var res ops.WriteResult
	if err := c.CallOp(r, ops.OpWorkerRemove, args, &res); err != nil {
		writeResultError(w, failureText(err))
		return
	}
	if res.Outcome != "" && res.Outcome != ops.OutcomeDelivered {
		writeResultError(w, "The change was not applied"+reasonSuffix(res.Reason)+".")
		return
	}
	inviteAnswer(w, d.Name+" is rejected and removed. It cannot connect again with its key.", true)
}

// RevealPanel renders the QR block of a code that the answer page of a new
// sign-in at the identity provider shows (internal/hub/auth/oidc): the same
// block as the other answers, with the warning when the code approves at
// once, or "" when the Hub knows no address a Worker can use. The page loads
// the scripts and the CSRF header it needs.
func RevealPanel(r *http.Request, invitationID, code string, atOnce bool) template.HTML {
	pc, err := identity.ParsePairingCode(code)
	if err != nil {
		return ""
	}
	q := newInviteQR(usableHubURL(r), invitationID, pc.PairingID(), pc.String(), atOnce)
	if q == nil {
		return ""
	}
	// The page has no icon sprite of its own: the panel's icons come with it.
	var buf bytes.Buffer
	t := invitationFragments()
	if err := t.ExecuteTemplate(&buf, "icons", nil); err != nil {
		return ""
	}
	if err := t.ExecuteTemplate(&buf, "invite_qr", q); err != nil {
		return ""
	}
	return template.HTML(buf.String()) //nolint:gosec // rendered by html/template
}

// JoinPage is what join.html sees: nothing, the page is the same for
// everyone.
type JoinPage struct{}

func init() {
	RegisterRoute(Route{Pattern: "GET " + pathInvitations + "/{id}/devices", Handler: userRoute(handleInvitationDevices)})
	RegisterRoute(Route{Pattern: "POST " + pathInvitations + "/{id}/devices/{worker}/approve", Handler: userRoute(handleInviteApprove)})
	RegisterRoute(Route{Pattern: "POST " + pathInvitations + "/{id}/devices/{worker}/reject", Handler: userRoute(handleInviteReject)})
	RegisterPage(Page{Pattern: pathJoin, Title: "Join a Hub", Template: "join.html", Public: true,
		Data: func(*http.Request) (any, error) { return JoinPage{}, nil }})
}
