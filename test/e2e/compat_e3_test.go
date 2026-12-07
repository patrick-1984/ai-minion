//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/oidc"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	wagent "github.com/patrick-1984/ai-minion/internal/worker/agent"
)

// TestCompatE3 holds the rows of the compatibility table for epic E3
// (pre-registration; G11), against the Hub built from its own modules, the
// fake identity provider of TestCompatE2 and the real Worker of this
// release:
//
//   - a person without a Hub account opens the page /register in a browser
//     without a Hub session, signs in at the provider and gets a code and the
//     command that uses it;
//   - a Worker of E1 (its hello announces enroll.code and not register) is
//     refused that code before it is claimed, with client_update_required,
//     and an invitation code still enrolls it. The exchange runs with this
//     release's decoder: a released v0.27.x Worker does not know that code
//     and, because the Hub is not authenticated yet, shows only "the peer
//     answered with an error code this client does not know" (v0.27.2
//     internal/transport/handshake.go, unauthenticatedPeerError); a v0.28.x
//     Worker knows it and shows its own text. The guide says both (pairing.md,
//     pre-registration). What this test proves for every E1 Worker is that
//     the code is refused before the claim and stays usable;
//   - the code stays usable: a Worker of this release uses it and shows the
//     account and the confirmation code, the request waits under
//     Registration requests, an admin approves it, the Worker is welcomed and
//     then connects as every enrolled Worker does.
func TestCompatE3(t *testing.T) {
	idp := newE2IdP(t)
	h := startE2Hub(t, idp)
	code := h.preRegister(t, "build-box")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	_, err := e1CodeExchange(ctx, t, h, code)
	var pe *proto.Error
	if !errors.As(err, &pe) || pe.Code != proto.CodeClientUpdateRequired {
		t.Fatalf("a Worker of E1 with a pre-registration code: %v", err)
	}
	out, err := e1CodeExchange(ctx, t, h, h.invitationCode(t))
	if err != nil || out.Registration != nil || out.Welcome.WorkerID == "" || !out.Welcome.Pending {
		t.Fatalf("a Worker of E1 with an invitation code: %+v %v", out, err)
	}

	st, dir := e2WorkerState(t)
	enr := wagent.NewEnrollments(st, dir)
	ce, err := wagent.NewCodeEnroller(wagent.CodeEnrollerConfig{Enrollment: enr, HubURL: h.url(), Name: "build-box", Attempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ce.Enroll(ctx, code)
	if err != nil || res.Registration == nil {
		t.Fatalf("a Worker of this release with the pre-registration code: %+v %v", res, err)
	}
	if v := *res.Registration; v.State != proto.RegisterAwaitingApproval || v.Account != "alice@example.com" || v.ConfirmationCode == "" {
		t.Fatalf("the request shown = %+v", v)
	}
	// The Worker service continues the registration from its record, against
	// the Hub key the code exchange authenticated.
	w := runE2Registration(t, h, enr, identity.FingerprintMatcher{})
	w.until(t, func(v wagent.RegistrationView) bool {
		return v.State == proto.RegisterAwaitingApproval && v.Account == "alice@example.com"
	})
	h.approve(t, w)
	w.registered(t, h)
}

var (
	preRegCode    = regexp.MustCompile(`data-preregister-code>([^<]+)<`)
	preRegCommand = regexp.MustCompile(`data-preregister-command>([^<]+)<`)
)

// preRegister pre-registers a machine with the name name as alice's browser
// does, without a Hub session: the page /register, the click on its link
// (the page as the Referer), the Hub's OIDC login with the purpose
// preregister, the provider, the callback. It returns the code the answer
// shows once, with the command that uses it.
func (h *e2Hub) preRegister(t *testing.T, name string) identity.PairingCode {
	t.Helper()
	browser := e2Visitor(t)
	resp, err := browser.Get(h.url() + oidc.PreRegisterPagePath)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	start := oidc.PreRegisterStartPath(oidc.DefaultProviderID)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(page), `href="`+html.EscapeString(start)+`"`) {
		t.Fatalf("GET %s = %d %s", oidc.PreRegisterPagePath, resp.StatusCode, page)
	}
	req, err := http.NewRequest(http.MethodGet, h.url()+start+"&name="+url.QueryEscape(name), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Referer", h.url()+oidc.PreRegisterPagePath)
	resp, err = browser.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	c, cmd := preRegCode.FindSubmatch(body), preRegCommand.FindSubmatch(body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "Signed in as alice@example.com.") || c == nil || cmd == nil {
		t.Fatalf("the pre-registration = %d %s", resp.StatusCode, body)
	}
	if got, want := html.UnescapeString(string(cmd[1])), "minion worker up --server "+h.url()+" --code "+string(c[1]); got != want {
		t.Fatalf("the command = %q, want %q", got, want)
	}
	code, err := identity.ParsePairingCode(string(c[1]))
	if err != nil {
		t.Fatal(err)
	}
	return code
}

// invitationCode is an invitation code of the admin for one machine.
func (h *e2Hub) invitationCode(t *testing.T) identity.PairingCode {
	t.Helper()
	status, body := h.op(t, ops.OpInvitationCreate, ops.InvitationCodeCreateArgs{})
	var created ops.InvitationCodeCreateResult
	if status != http.StatusOK || json.Unmarshal(body, &created) != nil {
		t.Fatalf("invitation_create = %d %s", status, body)
	}
	code, err := identity.ParsePairingCode(created.Code)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

// e1CodeExchange runs one code exchange as a Worker of E1 runs it, with a
// new Worker key: the hello of the enroll_code mode announces enroll.code and
// not register.
func e1CodeExchange(ctx context.Context, t *testing.T, h *e2Hub, code identity.PairingCode) (*wagent.CodeOutcome, error) {
	t.Helper()
	return wagent.NewCodeDialer().Enroll(ctx, wagent.CodeParams{
		HubURL: h.url(), Key: newWorkerKey(t), Name: "e1-box", Features: []string{proto.FeatureEnrollCode}, Code: code,
	})
}
