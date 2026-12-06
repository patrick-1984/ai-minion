package web

// Tests of the page /register of a pre-registration (epic E3, W9; G7).

import (
	"context"
	"html"
	"net/http"
	"net/netip"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/oidc"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// preRegPages connects the page /register to providers and returns the
// server of a registry that has the page and one other page.
func preRegPages(t *testing.T, providers []proto.RegisterProvider) *Server {
	t.Helper()
	t.Cleanup(SetRegistrationPages(&RegistrationPages{Requests: &fakeRegRequests{}, Limiter: regLimiter{},
		ClientIP: func(*http.Request) netip.Addr { return netip.MustParseAddr("192.0.2.1") },
		PreRegisterProviders: func(context.Context) ([]proto.RegisterProvider, error) {
			return providers, nil
		},
	}))
	reg := NewRegistry()
	registerPreRegisterPage(reg)
	if err := reg.RegisterPage(Page{Pattern: "/workers", Title: "Workers", Template: "probe.html"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.RegisterNav(NavItem{Label: "Workers", Path: "/workers"}); err != nil {
		t.Fatal(err)
	}
	return newServer(t, reg)
}

// The page offers a field for the name of the machine and the sign-in with
// the purpose preregister at each provider through which Workers may
// register, to a visitor with or without a session, and shows nothing else
// of the Hub.
func TestPreRegistrationPage(t *testing.T) {
	srv := preRegPages(t, []proto.RegisterProvider{{ID: "corp", Name: "Corp ID"}})
	for _, who := range []string{"", adminHeader} {
		var hdr []string
		if who != "" {
			hdr = []string{"X-Test-Session", who}
		}
		rec := get(t, srv, pathRegister, hdr...)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET as %q = %d", who, rec.Code)
		}
		body := mainOf(t, rec.Body.String())
		mustHave(t, body, `name="purpose" value="`+oidc.PurposePreRegister+`"`, `name="name"`, `method="get"`,
			`formaction="`+html.EscapeString(oidc.LoginPath("corp"))+`"`, "Sign in and get a code")
	}
	anon := get(t, srv, pathRegister).Body.String()
	mustNotHave(t, anon, `id="site-nav"`, `href="/workers"`, "data-hub-identity")

	// Several providers: one button each, with its name.
	srv = preRegPages(t, []proto.RegisterProvider{{ID: "corp", Name: "Corp ID"}, {ID: "lab", Name: "Lab ID"}})
	body := mainOf(t, get(t, srv, pathRegister).Body.String())
	mustHave(t, body, "Sign in with Corp ID and get a code", "Sign in with Lab ID and get a code",
		`formaction="`+html.EscapeString(oidc.LoginPath("lab"))+`"`)

	// No provider through which Workers may register: nothing to start.
	srv = preRegPages(t, nil)
	body = mainOf(t, get(t, srv, pathRegister).Body.String())
	mustHave(t, body, "data-preregister-off")
	mustNotHave(t, body, "data-preregister-form")

	// Without the pre-registration of the Hub module the page is not found.
	SetRegistrationPages(&RegistrationPages{Requests: &fakeRegRequests{}})
	if rec := get(t, srv, pathRegister); rec.Code != http.StatusNotFound {
		t.Errorf("without the pre-registration = %d", rec.Code)
	}
}

// The Hub serves the page /register only once the build switch of epic E3 is
// on.
func TestPreRegistrationPageBuildSwitch(t *testing.T) {
	DefaultRegistry.mu.Lock()
	served := DefaultRegistry.hasPattern("GET " + pathRegister)
	DefaultRegistry.mu.Unlock()
	if served != proto.PreRegisterEnabled {
		t.Errorf("switch %v: the page /register is served: %v", proto.PreRegisterEnabled, served)
	}
}
