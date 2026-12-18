package web

import (
	"net/http"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRDPPage(t *testing.T) {
	s := newServer(t, DefaultRegistry)
	for _, tc := range []struct {
		name, session string
		status        int
	}{
		{"anonymous", "", http.StatusSeeOther},
		{"member", "member:user", http.StatusForbidden},
		{"administrator", "administrator:admin", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := get(t, s, pathRDP, "X-Test-Session", tc.session)
			if r.Code != tc.status {
				t.Fatalf("GET %s = %d, want %d", pathRDP, r.Code, tc.status)
			}
			if tc.status != http.StatusOK {
				mustNotHave(t, r.Body.String(), `id="rdp-password"`, `href="/rdp"`)
				return
			}
			mustHave(t, r.Body.String(), `<h1>RDP Desktops</h1>`, `href="/rdp" aria-current="page"`,
				`content="csrf-administrator"`, `id="rdp-password" type="password" autocomplete="off"`,
				`src="/static/rdp-screen.js"`, `src="/static/rdp.js"`, `href="/static/rdp.css"`,
				`id="rdp-trust-previous"`, `id="rdp-clip-text"`, `id="rdp-screen"`, `Focus region`,
				`id="rdp-save-worker"`, `Save as Worker`, `never the password`, `id="rdp-save-live"`, `id="rdp-saved-list"`,
				`id="rdp-signin-password" type="password" autocomplete="off"`, `id="rdp-access-level"`, `Clipboard access is off unless you choose it`)
			mustNotHave(t, r.Body.String(), `name="password"`, `name="username"`, `name="clipboard"`)
			mustHave(t, r.Header().Get("Content-Security-Policy"), "script-src 'self'", "img-src 'self' data:", "frame-ancestors 'none'")
			if got := r.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
		})
	}
}

func TestRDPScripts(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	script, _ := filepath.Abs(filepath.Join("testdata", "rdp_test.js"))
	out, err := exec.Command(node, script).CombinedOutput()
	if err != nil {
		t.Fatalf("RDP scripts: %v\n%s", err, out)
	}
}
