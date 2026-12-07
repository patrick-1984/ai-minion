package web

// Tests of the page /register of a pre-registration (epic E3, W9; G7).

import (
	"context"
	"html"
	"net/http"
	"net/netip"
	"os/exec"
	"path/filepath"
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
		mustHave(t, body, `name="name"`, `href="`+html.EscapeString(oidc.PreRegisterStartPath("corp"))+`"`, "Sign in and get a code")
		mustNotHave(t, body, "<form")
	}
	anon := get(t, srv, pathRegister).Body.String()
	mustNotHave(t, anon, `id="site-nav"`, `href="/workers"`, "data-hub-identity")

	// Several providers: one button each, with its name.
	srv = preRegPages(t, []proto.RegisterProvider{{ID: "corp", Name: "Corp ID"}, {ID: "lab", Name: "Lab ID"}})
	body := mainOf(t, get(t, srv, pathRegister).Body.String())
	mustHave(t, body, "Sign in with Corp ID and get a code", "Sign in with Lab ID and get a code",
		`href="`+html.EscapeString(oidc.PreRegisterStartPath("lab"))+`"`)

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

// The Hub serves the page /register.
func TestPreRegistrationPageServed(t *testing.T) {
	DefaultRegistry.mu.Lock()
	served := DefaultRegistry.hasPattern("GET " + pathRegister)
	DefaultRegistry.mu.Unlock()
	if !served {
		t.Error("the page /register is not served")
	}
}

// TestPreRegistrationLinksCarryTheName runs the real ui-extras.js against a
// DOM stub: the name typed for the machine is in every sign-in link as it is
// typed, so that a link opened in a new tab carries it too.
func TestPreRegistrationLinksCarryTheName(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	script, err := filepath.Abs(filepath.Join("testdata", "preregister_links_test.js"))
	if err != nil {
		t.Fatal(err)
	}
	extras, err := filepath.Abs(filepath.Join("static", "ui-extras.js"))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, script, extras).CombinedOutput(); err != nil {
		t.Fatalf("ui-extras.js: %v\n%s", err, out)
	}
}
