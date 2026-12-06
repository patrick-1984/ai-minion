package web

// The page of a command line sign-in (epic E8, W13; H36). When `minion
// login` cannot use the device sign-in of an identity provider, or the Hub
// has none, the command line shows the address /login/cli/{id} and a code. The
// page needs a Hub session: a visitor without one signs in to the Hub first
// and comes back. It shows the device label and the source address of the
// waiting command line, a field for the code it shows, "Sign in this command
// line" and "Not mine". A confirmed sign-in signs the command line in as the
// user of the session; "Not mine" ends it. A session in which an admin acts
// as another user signs nothing in: a login key belongs to the person who
// signed in. Until the build switch of epic E8 is on, the Hub does not serve
// the page.

import (
	"errors"
	"net/http"
	"sync/atomic"

	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/httpbody"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// pathCLILogin is the prefix of the pages of command line sign-ins.
const pathCLILogin = "/login/cli"

// maxCLILoginFormBytes bounds the forms of the page.
const maxCLILoginFormBytes = 4 << 10

// CLILogins is the CLI sign-in as the page uses it; *api.CLISignIns
// implements it.
type CLILogins interface {
	// Waiting returns the device label and the source address of the command
	// line whose sign-in with the id waits on this page.
	Waiting(id string) (label, addr string, ok bool)
	// Confirm signs that command line in as u when code is the one it shows.
	Confirm(r *http.Request, id, code string, u api.CLIUser) error
	// Decline ends that sign-in.
	Decline(id string) error
}

var _ CLILogins = (*api.CLISignIns)(nil)

// CLILoginPages connects the page to the CLI sign-in.
type CLILoginPages struct {
	Logins CLILogins
}

var cliLoginPages atomic.Pointer[CLILoginPages]

// SetCLILoginPages connects the page (the Hub module passes the CLI sign-in).
// nil disconnects it; without it the page answers not found. The returned
// function disconnects p again, but only while it is still the connected one.
func SetCLILoginPages(p *CLILoginPages) (release func()) {
	if p == nil {
		cliLoginPages.Store(nil)
		return func() {}
	}
	cliLoginPages.Store(p)
	return func() { cliLoginPages.CompareAndSwap(p, nil) }
}

// Sentences of the page.
const (
	cliLoginGoneText  = "This command line sign-in no longer waits. Run minion login again on the command line."
	cliLoginActAsText = "A command line signs in as the person who signs it in. Stop acting as another user first."
)

// CLILoginView is what cli_login.html sees as .Data.
type CLILoginView struct {
	// Device is the device label, SourceAddress the client address of the
	// waiting command line.
	Device, SourceAddress string
	// Username is the Hub user the command line signs in as.
	Username string
	// ConfirmURL and DeclineURL are the posts of the two answers.
	ConfirmURL, DeclineURL string
}

// cliLoginOf returns the connected page and the sign-in id of r, or nil.
func cliLoginOf(r *http.Request) (*CLILoginPages, string) {
	id := r.PathValue("id")
	p := cliLoginPages.Load()
	if p == nil || p.Logins == nil || !ops.ValidUUIDv7(id) {
		return nil, ""
	}
	return p, id
}

func cliLoginPageData(r *http.Request) (any, error) {
	p, id := cliLoginOf(r)
	sess, ok := session.FromContext(r.Context())
	if p == nil || !ok {
		return nil, ErrNotFound()
	}
	if sess.ActAs != nil {
		return nil, &StatusError{Code: http.StatusForbidden, Message: cliLoginActAsText}
	}
	label, addr, waiting := p.Logins.Waiting(id)
	if !waiting {
		return nil, &StatusError{Code: http.StatusNotFound, Message: cliLoginGoneText}
	}
	base := api.CLILoginPagePath(id)
	return CLILoginView{Device: label, SourceAddress: addr, Username: sess.Username,
		ConfirmURL: base + "/confirm", DeclineURL: base + "/decline"}, nil
}

var cliLoginFragments = fragments("cli_login.html")

// cliLoginForm reads the form of a post of the page and returns the session
// that answers; it writes the refusal and returns false when there is none.
func cliLoginForm(w http.ResponseWriter, r *http.Request) (*CLILoginPages, string, *session.Session, bool) {
	p, id := cliLoginOf(r)
	sess, ok := session.FromContext(r.Context())
	if p == nil || !ok {
		http.NotFound(w, r)
		return nil, "", nil, false
	}
	if sess.ActAs != nil {
		writeResultError(w, cliLoginActAsText)
		return nil, "", nil, false
	}
	httpbody.Arm(w, r, adminFormBodyTimeout)
	r.Body = http.MaxBytesReader(w, r.Body, maxCLILoginFormBytes)
	if err := r.ParseForm(); err != nil || httpbody.Drain(r) != nil {
		writeResultError(w, "The form could not be read.")
		return nil, "", nil, false
	}
	return p, id, sess, true
}

// cliLoginAnswered replaces the controls with the outcome.
func cliLoginAnswered(w http.ResponseWriter, text string) {
	h := w.Header()
	h.Set("HX-Retarget", "#cli-login-answer")
	h.Set("HX-Reswap", "innerHTML")
	writeFragmentTemplate(w, cliLoginFragments(), "cli_login_answered", text)
}

func handleCLILoginConfirm(w http.ResponseWriter, r *http.Request) {
	p, id, sess, ok := cliLoginForm(w, r)
	if !ok {
		return
	}
	err := p.Logins.Confirm(r, id, r.PostFormValue("code"),
		api.CLIUser{ID: sess.UserID, Username: sess.Username, CredentialVersion: sess.CredentialVersion})
	var ae *api.Error
	switch {
	case err == nil:
		cliLoginAnswered(w, "Signed in. The command line continues within moments.")
	case errors.Is(err, api.ErrCLICodeWrong):
		writeResultError(w, "The code does not match the one the command line shows.")
	case errors.Is(err, api.ErrCLISignInGone):
		writeResultError(w, cliLoginGoneText)
	case errors.As(err, &ae) && ae.Code == proto.CodeRateLimited:
		writeResultError(w, "Too many attempts. Wait a moment and try again.")
	default:
		writeResultError(w, "The sign-in could not be completed. Nothing was changed.")
	}
}

func handleCLILoginDecline(w http.ResponseWriter, r *http.Request) {
	p, id, _, ok := cliLoginForm(w, r)
	if !ok {
		return
	}
	if err := p.Logins.Decline(id); err != nil {
		writeResultError(w, cliLoginGoneText)
		return
	}
	cliLoginAnswered(w, "The sign-in was declined. The command line is not signed in.")
}

// registerCLILoginPage adds the page and its posts to reg. They need a Hub
// session.
func registerCLILoginPage(reg *Registry) {
	must(reg.RegisterPage(Page{Pattern: pathCLILogin + "/{id}", Title: "Sign in a command line", Template: "cli_login.html",
		Data: cliLoginPageData}))
	must(reg.RegisterRoute(Route{Pattern: "POST " + pathCLILogin + "/{id}/confirm", Handler: http.HandlerFunc(handleCLILoginConfirm)}))
	must(reg.RegisterRoute(Route{Pattern: "POST " + pathCLILogin + "/{id}/decline", Handler: http.HandlerFunc(handleCLILoginDecline)}))
}

func init() {
	// Until the build switch of epic E8 is on, the Hub serves no page of a
	// command line sign-in.
	if proto.CLILoginEnabled {
		registerCLILoginPage(DefaultRegistry)
	}
}
