package web

// W3 (v0.11.0 trust ceremony): the Hub fingerprint as six words in the answer
// of a one-time key (M12b), on the identity page, and on the pending Worker
// row with its confirm texts (M12c). The block of the Add worker page (M12a)
// went with the pairing code form (epic E6).

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

func trustFingerprint(t *testing.T) identity.Fingerprint {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	fp, err := identity.FingerprintOf(pub)
	if err != nil {
		t.Fatal(err)
	}
	return fp
}

// TestRetirementAddWorkerPageHasNoPairingCodeForm (epic E6, item W12): the
// Add worker page no longer takes the pairing code a Worker shows, nor offers
// "minion worker pair" or "minion worker join"; it still has the one-time key
// form for a small device, and a post of a pairing code finds no form.
func TestRetirementAddWorkerPageHasNoPairingCodeForm(t *testing.T) {
	fp := trustFingerprint(t)
	connect(t, newFakeOps())
	SetPublicURL(func(*http.Request) string { return "https://hub.example.com" })
	t.Cleanup(func() { SetPublicURL(nil) })
	release := SetHubFingerprint(func() string { return fp.String() })
	t.Cleanup(release)
	body := mainOf(t, onbGet(t, onbUser(t), pathAddWorker).Body.String())
	mustHave(t, body, "data-small-device-key", `hx-post="/workers/add/key"`)
	mustNotHave(t, body, "Pairing code", "Pair with a code", "minion worker pair", "minion worker join", `hx-post="/workers/add"`,
		`name="code"`, "data-hub-fingerprint", "Give the Worker this Hub's fingerprint")
	if rec := onbPost(t, onbUser(t), pathAddWorker, url.Values{"code": {"MN-7K2M-Q9XP"}}); rec.Code == http.StatusOK {
		t.Errorf("a post of a pairing code = %d %q, want no form behind it", rec.Code, rec.Body)
	}
}

// The one-time key of a small device names the Hub fingerprint it is bound to.
func TestInvitationCreatedNamesTheHubWords(t *testing.T) {
	fp := trustFingerprint(t)
	key, err := identity.NewInviteKey(fp)
	if err != nil {
		t.Fatal(err)
	}
	connect(t, newFakeOps())
	withKeys(t, &fixedKey{key: key.String()})
	rec := onbPost(t, onbUser(t), pathAddWorkerKey, url.Values{"ttl": {"1w"}})
	mustHave(t, rec.Body.String(), "data-hub-words", "The key is bound to Hub fingerprint", fp.Words())
}

// fixedKey is a key service that makes the one key it holds.
type fixedKey struct {
	memInvites
	key string
}

func (k *fixedKey) Create(_ context.Context, _ workers.InvitationCaller, a ops.InvitationCreateArgs) (ops.InvitationCreateResult, error) {
	return ops.InvitationCreateResult{ID: onbInviteID, Key: k.key, Mode: a.Mode, Kind: ops.KindPrivate, TTL: a.TTL, CreatedAt: onbTime, ExpiresAt: &onbWeek}, nil
}

func TestIdentityPageShowsTheWordsAndTheOperationalKeyNote(t *testing.T) {
	fp := trustFingerprint(t)
	_, body := serveIdentityPage(t, identityStatus(func(s *ops.HubIdentityStatusResult) {
		s.RootFingerprint, s.RootFingerprintWords = fp.String(), fp.Words()
	}), adminHeader)
	mustHave(t, body, "Hub fingerprint (root key)", `class="fp-words">`+fp.Words()+`<`, "<code>"+fp.String()+"</code>",
		"changes at every re-issue; do not compare it", "minion hub identity --words")
}

func TestPendingWorkerRowShowsTheWordsAndTheConfirmTexts(t *testing.T) {
	fp := trustFingerprint(t)
	w := wPending
	w.Fingerprint, w.FingerprintWords = fp.String(), fp.Words()
	v := newDashboardView(Dashboard{Workers: []WorkerRow{wPrivate, w}}, false)
	var buf bytes.Buffer
	if err := fragmentTemplates.ExecuteTemplate(&buf, "workers_results", v); err != nil {
		t.Fatal(err)
	}
	body := buf.String()
	mustHave(t, body, `class="fp-words">`+fp.Words()+`<`, "<code>"+fp.String()+"</code>",
		"Approve worker stolen-box with fingerprint "+fp.Words()+" from 203.0.113.77? The Worker console shows its fingerprint in a box: compare all six words.",
		"Remove worker stolen-box ("+fp.Words()+")?", "compare all six words of the fingerprint",
		`name="fingerprint" value="`+fp.String()+`"`)
	if strings.Count(body, fp.Words()) < 3 {
		t.Errorf("the words appear %d times", strings.Count(body, fp.Words()))
	}
}

// Every signed-in page shows the Hub's words in the top bar, just before the
// theme switch (A52), so a Worker pinned to another key stands out.
func TestTopBarShowsTheHubWords(t *testing.T) {
	fp := trustFingerprint(t)
	connect(t, newFakeOps())
	release := SetHubFingerprint(func() string { return fp.String() })
	t.Cleanup(release)
	body := onbGet(t, onbUser(t), pathAddWorker).Body.String()
	mustHave(t, body, `data-hub-identity`, `<span class="fp-words">`+fp.Words()+`</span></button>`, `popovertarget="hub-id-pop"`, fp.String())
	if i, j := strings.Index(body, "data-hub-identity"), strings.Index(body, `data-theme-choice="system"`); i < 0 || j < 0 || i > j {
		t.Fatalf("the Hub words are not before the theme switch (%d, %d)", i, j)
	}
}

// A55: the Hub key words are compared by eye, so no rule may cut, shorten or
// hide them (no ellipsis, no width cap, no display:none) at any width.
func TestHubKeyWordsAreNeverCutOrHidden(t *testing.T) {
	css, err := staticFiles.ReadFile("static/minion.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range strings.Split(string(css), "}") {
		// The innermost selector: a rule inside @media follows the
		// brace of the media query.
		i := strings.LastIndex(rule, "{")
		if i < 0 {
			continue
		}
		sel := rule[:i]
		if j := strings.LastIndex(sel, "{"); j >= 0 {
			sel = sel[j+1:]
		}
		if !strings.Contains(sel, "hub-id") && !strings.Contains(sel, "fp-words") {
			continue
		}
		body := strings.Join(strings.Fields(rule[i:]), "")
		for _, bad := range []string{"text-overflow", "display:none", "visibility:hidden", "overflow:hidden", "overflow-x:auto", "overflow-x:hidden", "white-space:nowrap", "-webkit-line-clamp"} {
			if strings.Contains(body, bad) {
				t.Errorf("rule %q has %q: the Hub key words must stay complete", strings.TrimSpace(sel), bad)
			}
		}
	}
}
