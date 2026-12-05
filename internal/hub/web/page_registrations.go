package web

// The menu "Registration requests" (epic E2, W4, H28; P7, P21). It lists the
// registration requests that wait for approval and that the signed-in user
// may decide (D4): to an admin every request, with the confirmation code,
// Approve with the owner (D3, Q8) and Reject; to another user their own
// requests, with the field for the confirmation code the Worker shows (D5),
// Approve and Reject. A row shows the Worker's name, the account that signed
// in, the source address, the platform, the time and the fingerprint words of
// the Worker key. The decisions are the operations registration_request_approve
// and registration_request_reject, run as the signed-in user; a wrong code
// says how many attempts are left.
//
// The entry of the menu carries the number of these requests as a badge, and
// while requests wait every page of an admin shows the line "N registration
// requests wait for approval", which leads to the menu. For an admin they
// refresh themselves, and so does the list of the menu: the stream
// /live/registrations follows the event registration_request of the Hub's
// event feed, which the Hub sends to admin principals only, and sends the
// badge, the line and the list again after each one. It is no further notice
// channel.
//
// Until the build switch of epic E2 is on, the Hub serves neither the menu,
// its posts nor its stream; without the registrations connected
// ([SetRegistrationPages]) the menu answers not found and no page shows the
// badge or the line.

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Paths of the menu and its event stream.
const (
	pathRegistrations     = "/registrations"
	pathLiveRegistrations = "/live/registrations"
)

// Events of the stream of the menu: the badge, the notice line and the list.
const (
	sseRegistrationBadge  = "registration_badge"
	sseRegistrationNotice = "registration_notice"
	sseRegistrationList   = "registration_list"
)

// registrationsPath is the base of the decisions on a request of the menu.
func registrationsPath(id string) string { return pathRegistrations + "/" + url.PathEscape(id) }

// RegistrationsPage is what registrations.html sees as .Data.
type RegistrationsPage struct {
	// Admin: the user decides as an admin.
	Admin    bool
	Requests []RegisterRequestView
}

// RegistrationsNotice is the count badge of the menu and the notice line of
// an admin, as the layout shows them (H28).
type RegistrationsNotice struct {
	// Count is the number of requests that wait for approval and that the
	// user may decide.
	Count int
	// Admin: the user is an admin; only an admin sees the notice line.
	Admin bool
	// LiveURL is the stream that refreshes the badge, the line and, on the
	// menu, the list; set for an admin only, to whom the Hub sends the event.
	LiveURL string
}

var registrationsFragments = fragments("registrations.html", "_registrations.html")

// registrationsConnected reports whether the Hub serves the registration
// requests: the Hub module connected them with [SetRegistrationPages].
func registrationsConnected() bool {
	p := registrationPages.Load()
	return p != nil && p.Requests != nil
}

func registrationsData(r *http.Request, c OpCaller, u pageUser) (any, error) {
	if !registrationsConnected() {
		return nil, ErrNotFound()
	}
	views, err := registrationViews(r, c, u, registrationsPath)
	if err != nil {
		return nil, err
	}
	return RegistrationsPage{Admin: u.Admin, Requests: views}, nil
}

// registrationCount is the number of requests that wait for approval and that
// the user of r may decide, read with the list operation as that user.
func registrationCount(r *http.Request, c OpCaller) (int, error) {
	var res ops.RegistrationRequestListResult
	if err := c.CallOp(r, ops.OpRegistrationRequestList, ops.RegistrationRequestListArgs{}, &res); err != nil {
		return 0, err
	}
	return len(res.Requests), nil
}

// registrationsNotice returns the badge and the notice line of a page render
// of a signed-in user, or nil when this Server has no menu, the Hub does not
// serve the registration requests, or the count cannot be read.
func (s *Server) registrationsNotice(r *http.Request) *RegistrationsNotice {
	if !s.hasPage(pathRegistrations) || !registrationsConnected() {
		return nil
	}
	u, ok := userOf(r)
	if !ok {
		return nil
	}
	c, err := adminCaller()
	if err != nil {
		return nil
	}
	n, err := registrationCount(r, c)
	if err != nil {
		return nil
	}
	v := &RegistrationsNotice{Count: n, Admin: u.Admin}
	if u.Admin {
		v.LiveURL = pathLiveRegistrations
		if r.URL.Path == pathRegistrations {
			v.LiveURL += "?list=1"
		}
	}
	return v
}

func handleRegistrationApprove(w http.ResponseWriter, r *http.Request, c OpCaller, _ pageUser) {
	if text, ok := approveRegistration(r, c); !ok {
		writeResultError(w, text)
		return
	}
	done(w, r, registrationApprovedText, ops.WriteResult{})
}

func handleRegistrationReject(w http.ResponseWriter, r *http.Request, c OpCaller, _ pageUser) {
	args := ops.RegistrationRequestRejectArgs{WriteArgs: newWriteArgs(), ID: r.PathValue("id")}
	writeOp(w, r, c, ops.OpRegistrationRequestReject, args, registrationRejectedText)
}

// registrationChanges follows the event registration_request of the Hub's
// event feed as the user of r.
func registrationChanges(ctx context.Context, r *http.Request) (<-chan struct{}, error) {
	if p := registrationPages.Load(); p != nil && p.Changes != nil {
		return p.Changes(ctx, r)
	}
	b := adminOps.Load()
	if b == nil {
		return nil, errors.New("web: the registration requests have no event feed")
	}
	hc, ok := b.c.(*HandlerCaller)
	if !ok {
		return nil, errors.New("web: the registration requests have no event feed")
	}
	return hc.eventChanges(ctx, r, apiEventsPath, func(ev string) bool { return ev == workers.EventRegistrationRequest })
}

// registrationMessages renders the events of the stream for the user of r:
// the badge, the notice line and, with list, the list of the menu. The data
// of an event is never empty, so that the browser swaps it in also when
// nothing waits.
func registrationMessages(r *http.Request, c OpCaller, u pageUser, list bool) ([]Message, error) {
	var (
		views []RegisterRequestView
		n     int
		err   error
	)
	if list {
		views, err = registrationViews(r, c, u, registrationsPath)
		n = len(views)
	} else {
		n, err = registrationCount(r, c)
	}
	if err != nil {
		return nil, err
	}
	type part struct {
		event, name string
		data        any
	}
	t := registrationsFragments()
	v := RegistrationsNotice{Count: n, Admin: u.Admin}
	parts := []part{{sseRegistrationBadge, "registrations_badge_count", v}, {sseRegistrationNotice, "registrations_notice_line", v}}
	if list {
		parts = append(parts, part{sseRegistrationList, "registrations_list", RegistrationsPage{Admin: u.Admin, Requests: views}})
	}
	out := make([]Message, 0, len(parts))
	for _, p := range parts {
		var buf bytes.Buffer
		if err := t.ExecuteTemplate(&buf, p.name, p.data); err != nil {
			return nil, err
		}
		out = append(out, Message{Event: p.event, Data: buf.String()})
	}
	return out, nil
}

// handleRegistrationsLive streams the badge (event registration_badge), the
// notice line (registration_notice) and, with list=1, the list of the menu
// (registration_list) of the signed-in user: once on connect, then after
// every registration_request of the event feed, each only when it changed.
// The stream ends with the feed (access lost, sign-out, the Hub stops) and
// the browser connects again.
func handleRegistrationsLive(w http.ResponseWriter, r *http.Request) {
	u, ok := userOf(r)
	if !ok || !registrationsConnected() {
		http.NotFound(w, r)
		return
	}
	c, err := adminCaller()
	if err != nil {
		http.Error(w, "the registration requests are not connected to the Hub yet", http.StatusServiceUnavailable)
		return
	}
	if err := absorbRequestBody(w, r, defaultLiveBodyTimeout); err != nil {
		http.Error(w, "the request body could not be read", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// Subscribe before the first render: a change in between is rendered
	// twice at worst, never lost.
	changes, err := registrationChanges(ctx, r)
	if err != nil {
		var oe *OpError
		if errors.As(err, &oe) && oe.Status >= 400 && oe.Status < 600 {
			http.Error(w, oe.Message, oe.Status)
			return
		}
		http.Error(w, "the live feed is not available", http.StatusBadGateway)
		return
	}
	out, err := NewSSE(w)
	if err != nil {
		return
	}
	out.SetWriteTimeout(defaultLiveWriteTimeout)
	defer out.Finish()

	// The pump turns the feed into one pending signal, and interrupts a
	// blocked write when the feed ends.
	sig := make(chan struct{}, 1)
	ended := make(chan struct{})
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-changes:
				if !ok {
					close(ended)
					out.Interrupt()
					return
				}
				select {
				case sig <- struct{}{}:
				default:
				}
			}
		}
	}()

	if out.Retry(liveRetry) != nil {
		return
	}
	list := r.URL.Query().Get("list") == "1"
	last := map[string]string{}
	push := func() bool {
		msgs, err := registrationMessages(r.WithContext(ctx), c, u, list)
		if err != nil {
			return false
		}
		for _, m := range msgs {
			if last[m.Event] == m.Data {
				continue
			}
			last[m.Event] = m.Data
			if out.Send(m) != nil {
				return false
			}
		}
		return true
	}
	if !push() {
		return
	}
	beat := time.NewTicker(defaultLiveHeartbeat)
	defer beat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ended:
			return
		case <-beat.C:
			if out.Comment("keep-alive") != nil {
				return
			}
		case <-sig:
			if !push() {
				return
			}
		}
	}
}

// registerRegistrationsMenu adds the menu, its entry, its posts and its
// stream to reg.
func registerRegistrationsMenu(reg *Registry) {
	must(reg.RegisterPage(Page{Pattern: pathRegistrations, Title: "Registration requests", Template: "registrations.html",
		Data: userPageData(registrationsData)}))
	must(reg.RegisterNav(NavItem{Label: "Registration requests", Path: pathRegistrations, Order: onboardingNavOrder + 5,
		Group: NavGroupAccess, Icon: "i-check"}))
	must(reg.RegisterRoute(Route{Pattern: "POST " + pathRegistrations + "/{id}/approve", Handler: userRoute(handleRegistrationApprove)}))
	must(reg.RegisterRoute(Route{Pattern: "POST " + pathRegistrations + "/{id}/reject", Handler: userRoute(handleRegistrationReject)}))
	must(reg.RegisterRoute(Route{Pattern: "GET " + pathLiveRegistrations, Handler: http.HandlerFunc(handleRegistrationsLive)}))
}

func init() {
	// Until the build switch of epic E2 is on, the Hub serves no menu.
	if proto.RegisterEnabled {
		registerRegistrationsMenu(DefaultRegistry)
	}
}
