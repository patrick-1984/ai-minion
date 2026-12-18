//go:build e2e && linux

package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"image"
	"image/color"
	_ "image/jpeg" // register the formats returned by a desktop observation
	_ "image/png"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func TestRDPDesktopBrowserBoundary(t *testing.T) {
	h := startShareHub(t)
	_, member := (&shareE2E{t: t, ph: h}).user("rdp-user")
	if status, body := h.do(http.MethodGet, "/rdp", nil, h.admin); status != http.StatusOK || !strings.Contains(body, "RDP Desktops") {
		t.Fatalf("administrator RDP page returned HTTP %d", status)
	}
	if status, body := h.do(http.MethodGet, "/rdp", nil, member); status != http.StatusForbidden || strings.Contains(body, `id="rdp-password"`) {
		t.Fatalf("member RDP page returned HTTP %d or exposed its controls", status)
	}
	// No connection or name resolution is possible with this operation.
	args := ops.RDPManageArgs{Action: "disconnect", DesktopID: ops.NewUUIDv7()}
	rdpRefused(t, h, member, ops.OpRDPManage, args, proto.CodeForbidden)
	rdpRefused(t, h, map[string]string{"Cookie": h.admin["Cookie"]}, ops.OpRDPManage, args, proto.CodeForbidden)
	rdpRefused(t, h, nil, ops.OpRDPManage, args, proto.CodeUnauthenticated)
}

type rdpLoopbackFixture struct {
	address, password, fingerprint, security string
	events                                   *lockedBuf
}

func startRDPLoopbackFixture(t *testing.T, scripts, build, state, security string, destination bool) rdpLoopbackFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, filepath.Join(scripts, "prepare.sh"), state, build).Run(); err != nil {
		t.Fatalf("prepare synthetic RDP fixture: %v", err)
	}
	password, err := os.ReadFile(filepath.Join(state, "password"))
	if err != nil || len(bytes.TrimSpace(password)) < 16 {
		t.Fatal("generated fixture password is missing")
	}
	cert, err := os.ReadFile(filepath.Join(state, "first.crt"))
	if err != nil {
		t.Fatal("generated fixture certificate is missing")
	}
	block, _ := pem.Decode(cert)
	if block == nil || block.Type != "CERTIFICATE" {
		t.Fatal("generated fixture certificate is malformed")
	}
	sum := sha256.Sum256(block.Bytes)
	secret := strings.TrimSpace(string(password))
	cmd := exec.Command(filepath.Join(scripts, "serve.sh"), security, state, "0", "first", build)
	role := "0"
	if destination {
		role = "1"
	}
	cmd.Env = append(os.Environ(), "MINION_FIXTURE_GFX=0", "MINION_FIXTURE_NO_CLIPBOARD=0", "MINION_FIXTURE_DESTINATION="+role)
	var events lockedBuf
	cmd.Stdout, cmd.Stderr = &events, &events
	if err := cmd.Start(); err != nil {
		t.Fatalf("start synthetic RDP fixture: %v", err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-done
		if strings.Contains(events.String(), secret) {
			t.Error("the synthetic RDP fixture exposed its password in diagnostics")
		}
	})

	var port int
	waitFor(t, "the synthetic RDP fixture listener", func() bool {
		select {
		case <-done:
			t.Fatal("synthetic RDP fixture exited before announcing its listener")
		default:
		}
		line, _, ok := strings.Cut(events.String(), "\n")
		if ok && strings.HasPrefix(line, "ready ") {
			port, _ = strconv.Atoi(strings.TrimPrefix(line, "ready "))
		}
		return port > 0 && port < 65536
	})
	return rdpLoopbackFixture{address: net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), password: secret, fingerprint: hex.EncodeToString(sum[:]), security: security, events: &events}
}

func rdpRequest[T any](t *testing.T, h *shareHub, headers map[string]string, name string, args any) T {
	t.Helper()
	status, body := h.do(http.MethodPost, "/api/v1/ops/"+name, args, headers)
	var out T
	if status != http.StatusOK {
		code, reason := rdpError(body)
		t.Fatalf("%s: HTTP %d, error %s (%s)", name, status, code, reason)
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("%s returned an invalid success response", name)
	}
	return out
}

func rdpError(body string) (proto.Code, string) {
	var env struct {
		Error struct {
			Code    proto.Code `json:"code"`
			Details struct {
				Reason string `json:"reason"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal([]byte(body), &env)
	return env.Error.Code, env.Error.Details.Reason
}

func rdpRefused(t *testing.T, h *shareHub, headers map[string]string, name string, args any, want proto.Code) {
	t.Helper()
	status, body := h.do(http.MethodPost, "/api/v1/ops/"+name, args, headers)
	code, reason := rdpError(body)
	if status < 400 || code != want {
		t.Fatalf("%s: HTTP %d, error %s (%s), want %s", name, status, code, reason, want)
	}
}

func rdpConnectFixture(t *testing.T, h *shareHub, fixture rdpLoopbackFixture, testRefusal bool) ops.RDPDesktop {
	t.Helper()
	inspectArgs := ops.RDPManageArgs{Action: "inspect", Address: fixture.address}
	inspect := func() ops.RDPManageResult {
		t.Helper()
		result := rdpRequest[ops.RDPManageResult](t, h, h.admin, ops.OpRDPManage, inspectArgs)
		if result.State != "trust_required" || result.Peer == nil ||
			result.Peer.Address != fixture.address || !strings.EqualFold(result.Peer.Fingerprint, fixture.fingerprint) ||
			result.Peer.Security != fixture.security || !ops.ValidUUIDv7(result.Peer.Challenge) {
			t.Fatal("inspection did not return the identity of the synthetic RDP server")
		}
		return result
	}
	peer := inspect().Peer
	args := ops.RDPManageArgs{Action: "connect", Address: fixture.address, Fingerprint: peer.Fingerprint, Challenge: peer.Challenge,
		Username: "fixture", Password: fixture.password, Width: 320, Height: 240}
	if testRefusal {
		status, body := h.do(http.MethodPost, "/api/v1/ops/"+ops.OpRDPManage, args, h.admin)
		if _, reason := rdpError(body); status < 400 || reason != "trust_required" {
			t.Fatalf("connection without certificate approval returned HTTP %d (%s)", status, reason)
		}
		if listed := rdpRequest[ops.RDPListResult](t, h, h.admin, ops.OpRDPList, ops.RDPListArgs{}); len(listed.Desktops) != 0 {
			t.Fatal("unapproved certificate produced an active desktop")
		}
		if strings.Contains(fixture.events.String(), "\nauthenticated\n") {
			t.Fatal("fixture received credentials before certificate approval")
		}
		args.Challenge = inspect().Peer.Challenge
	}
	args.Confirm = true
	connected := rdpRequest[ops.RDPManageResult](t, h, h.admin, ops.OpRDPManage, args)
	if connected.State != "connected" || connected.Desktop == nil || !ops.ValidUUIDv7(connected.Desktop.DesktopID) || !connected.Desktop.Owner {
		t.Fatal("the approved synthetic RDP server did not connect")
	}
	return *connected.Desktop
}

func rdpObserve(t *testing.T, h *shareHub, args ops.RDPObserveArgs) ops.RDPObserveResult {
	t.Helper()
	args.WaitMS = 1000
	return rdpRequest[ops.RDPObserveResult](t, h, h.admin, ops.OpRDPObserve, args)
}

func rdpCursor(args ops.RDPObserveArgs, frame ops.RDPObserveResult) ops.RDPObserveArgs {
	args.Layout, args.Since, args.Baseline = frame.Layout, frame.Revision, frame.Baseline
	return args
}

func rdpDamage(t *testing.T, frame ops.RDPObserveResult, since ops.RDPObserveArgs, x, y int, want color.RGBA) {
	t.Helper()
	if frame.DesktopID != since.DesktopID || frame.Keyframe || frame.Unchanged || frame.Reset || frame.Layout != since.Layout || frame.Revision <= since.Since ||
		frame.Width > 64 || frame.Height > 64 || !image.Pt(x, y).In(image.Rect(frame.X, frame.Y, frame.X+frame.Width, frame.Y+frame.Height)) {
		t.Fatalf("expected bounded damage containing (%d,%d), got (%d,%d %dx%d) keyframe=%v unchanged=%v", x, y, frame.X, frame.Y, frame.Width, frame.Height, frame.Keyframe, frame.Unchanged)
	}
	data, err := base64.StdEncoding.DecodeString(frame.Image)
	if err != nil || len(data) == 0 {
		t.Fatal("the observation returned no decodable graphics")
	}
	bitmap, _, err := image.Decode(bytes.NewReader(data))
	if err != nil || bitmap.Bounds().Dx() != frame.Width || bitmap.Bounds().Dy() != frame.Height {
		t.Fatal("the observation payload did not match the advertised native rectangle")
	}
	if got := color.RGBAModel.Convert(bitmap.At(x-frame.X, y-frame.Y)); got != want {
		t.Fatalf("desktop pixel (%d,%d) = %v, want %v", x, y, got, want)
	}
}

func rdpDelivered(t *testing.T, result ops.WriteResult) {
	t.Helper()
	if result.Outcome != ops.OutcomeDelivered {
		t.Fatalf("RDP write outcome = %s (%s)", result.Outcome, result.Reason)
	}
}

func rdpWorkerCommand(t *testing.T, worker *controller, bin, input string, args ...string) ([]byte, string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, append(args, "--json")...)
	cmd.Env = worker.env("")
	cmd.Stdin = strings.NewReader(input)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return out.Bytes(), stderr.String(), exit.ExitCode()
		}
		t.Fatalf("launch enrolled Worker CLI: %v", err)
	}
	return out.Bytes(), stderr.String(), 0
}

func rdpWorkerSuccess[T any](t *testing.T, worker *controller, bin, input string, args ...string) T {
	t.Helper()
	out, _, code := rdpWorkerCommand(t, worker, bin, input, args...)
	var result T
	if code != 0 {
		t.Fatalf("Worker CLI %s exited %d", args[0], code)
	}
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatalf("Worker CLI %s did not return its JSON result", args[0])
	}
	return result
}

func rdpWorkerRefused(t *testing.T, worker *controller, bin, input string, want proto.Code, args ...string) {
	t.Helper()
	out, stderr, code := rdpWorkerCommand(t, worker, bin, input, args...)
	var rejected ops.WriteResult
	_ = json.Unmarshal(out, &rejected)
	if code == 0 || !strings.Contains(stderr, "Error: "+string(want)+":") &&
		(rejected.Outcome != ops.OutcomeFailedNotSent || rejected.Reason != string(want)) {
		t.Fatalf("Worker CLI %s exit %d, want refusal %s", args[0], code, want)
	}
}

func TestRDPDesktopLoopback(t *testing.T) {
	if os.Getenv("MINION_RDP_E2E") != "1" {
		t.Skip("set MINION_RDP_E2E=1 to build the private loopback RDP fixtures")
	}
	root := t.TempDir()
	scripts, err := filepath.Abs(filepath.Join("..", "rdp"))
	if err != nil {
		t.Fatal(err)
	}
	build := filepath.Join(root, "bin")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, filepath.Join(scripts, "build.sh"), build).CombinedOutput(); err != nil {
		t.Fatalf("build RDP fixture: %v\n%s", err, out)
	}
	first := startRDPLoopbackFixture(t, scripts, build, filepath.Join(root, "first"), "nla", false)
	second := startRDPLoopbackFixture(t, scripts, build, filepath.Join(root, "second"), "tls", true)
	h := startShareHub(t)
	source := rdpConnectFixture(t, h, first, true)
	destination := rdpConnectFixture(t, h, second, false)
	if source.DesktopID == destination.DesktopID {
		t.Fatal("two desktop connections share an identity")
	}
	list := rdpRequest[ops.RDPListResult](t, h, h.admin, ops.OpRDPList, ops.RDPListArgs{})
	if !list.CanConnect || len(list.Desktops) != 2 || len(list.Trusted) != 2 {
		t.Fatal("the owner's browser did not see both active desktops and their trusted identities")
	}
	_, stranger := (&shareE2E{t: t, ph: h}).user("rdp-stranger")
	rdpRefused(t, h, stranger, ops.OpRDPObserve, ops.RDPObserveArgs{DesktopID: source.DesktopID}, proto.CodeForbidden)
	operator, err := h.st.UserByIdentifier(context.Background(), "root")
	if err != nil {
		t.Fatal(err)
	}
	otherSession, err := h.mgr.Create(context.Background(), operator, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	rdpRefused(t, h, asSession(otherSession.Token, otherSession.CSRFToken), ops.OpRDPObserve,
		ops.RDPObserveArgs{DesktopID: source.DesktopID}, proto.CodeNotFound)

	full := ops.RDPObserveArgs{DesktopID: source.DesktopID}
	initial := rdpObserve(t, h, full)
	if !initial.Keyframe || initial.Baseline == "" || initial.ScreenWidth != 320 || initial.ScreenHeight != 240 || initial.Revision <= 0 {
		t.Fatal("first render was not an acknowledged native desktop keyframe")
	}
	cursor := rdpCursor(full, initial)
	if idle := rdpObserve(t, h, cursor); !idle.Unchanged || idle.Image != "" || idle.Revision != initial.Revision {
		t.Fatal("idle desktop retransmitted graphics or changed its revision")
	}
	mouse := ops.RDPInputArgs{DesktopID: source.DesktopID, Layout: initial.Layout, Kind: "click", X: 36, Y: 36, Button: "left",
		WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}}
	rdpDelivered(t, rdpRequest[ops.WriteResult](t, h, h.admin, ops.OpRDPInput, mouse))
	// The browser's two-second writer lease must expire before changing actors.
	nextWriter := time.Now().Add(2 * time.Second)
	rdpDamage(t, rdpObserve(t, h, cursor), cursor, 36, 36, color.RGBA{R: 0xeb, G: 0xa1, B: 0x34, A: 255})

	bin := profileWorkerBinary(t)
	one := startControllerPanes(t, h, operator.ID, "rdp-first-client", "none", "", bin, true, nil)
	two := startControllerPanes(t, h, operator.ID, "rdp-second-client", "none", "", bin, true, nil)
	for _, worker := range []*controller{one, two} {
		peer, ok := h.wsv.Registry().Get(worker.wid)
		if !ok || !peer.HasFeature(proto.FeatureRDPForward) {
			t.Fatal("an enrolled native Worker did not advertise its RDP forwarding capability")
		}
		if list := rdpWorkerSuccess[ops.RDPListResult](t, worker, bin, "", ops.OpRDPList); len(list.Desktops) != 0 || list.CanConnect {
			t.Fatal("unshared enrolled Worker can discover or connect a desktop")
		}
	}
	rdpWorkerRefused(t, one, bin, "", proto.CodeNotFound, ops.OpRDPObserve, "--desktop-id", source.DesktopID)
	grant := func(worker *controller, desktopID, access string, clipboard bool) {
		t.Helper()
		rdpRequest[ops.RDPManageResult](t, h, h.admin, ops.OpRDPManage,
			ops.RDPManageArgs{Action: "share", DesktopID: desktopID, WorkerID: worker.wid, Access: access, Clipboard: clipboard})
	}
	grant(one, source.DesktopID, "control", true)
	grant(two, destination.DesktopID, "view", true)
	if own := rdpWorkerSuccess[ops.RDPListResult](t, one, bin, "", ops.OpRDPList); len(own.Desktops) != 1 || own.Desktops[0].DesktopID != source.DesktopID || !own.Desktops[0].CanControl {
		t.Fatal("first Worker did not receive only its granted control target")
	}
	rdpWorkerRefused(t, two, bin, "", proto.CodeNotFound, ops.OpRDPObserve, "--desktop-id", source.DesktopID)

	crop := ops.RDPObserveArgs{DesktopID: source.DesktopID, Layout: initial.Layout, X: 48, Y: 22, Width: 96, Height: 64}
	focused := rdpObserve(t, h, crop)
	if !focused.Keyframe || focused.X != crop.X || focused.Y != crop.Y || focused.Width != crop.Width || focused.Height != crop.Height || focused.Baseline == initial.Baseline {
		t.Fatal("the focused observer received an image outside its requested bounds or reused the full baseline")
	}
	cropCursor := rdpCursor(crop, focused)
	time.Sleep(time.Until(nextWriter))
	rdpDelivered(t, rdpWorkerSuccess[ops.WriteResult](t, one, bin, "", ops.OpRDPInput, "--desktop-id", source.DesktopID,
		"--layout", strconv.FormatInt(initial.Layout, 10), "--kind", "key", "--key", "KeyA"))
	keyFrame := rdpObserve(t, h, cropCursor)
	rdpDamage(t, keyFrame, cropCursor, 68, 36, color.RGBA{R: 0x15, G: 0xc9, B: 0x73, A: 255})

	// The fixture only confirms an exact Unicode offer. The destination
	// supplies a different independent value after seeing the copied bytes.
	const seeded = "fixture seeded caf\u00e9 \u03a9 \U0001f4a1"
	const offer = "minion wrote caf\u00e9 \u03a9 \U0001f4a1"
	const echoed = "fixture echoed caf\u00e9 \u03a9 \U0001f4a1"
	const beforeCopy = "fixture destination caf\u00e9 \u03a9 \U0001f4a1"
	const transferred = "fixture transferred caf\u00e9 \u03a9 \U0001f4a1"
	waitFor(t, "both remote clipboard channels", func() bool {
		list := rdpRequest[ops.RDPListResult](t, h, h.admin, ops.OpRDPList, ops.RDPListArgs{})
		return len(list.Desktops) == 2 && list.Desktops[0].Clipboard && list.Desktops[1].Clipboard
	})
	read := func(id string) string {
		t.Helper()
		return rdpRequest[ops.RDPClipboardResult](t, h, h.admin, ops.OpRDPClipboardGet, ops.RDPClipboardGetArgs{DesktopID: id}).Text
	}
	if read(source.DesktopID) != seeded || read(destination.DesktopID) != beforeCopy {
		t.Fatal("remote clipboards did not have their independently seeded texts")
	}
	rdpDelivered(t, rdpWorkerSuccess[ops.WriteResult](t, one, bin, offer, ops.OpRDPClipboardSet, "--desktop-id", source.DesktopID, "--text", "-"))
	clipboardCursor := rdpCursor(crop, keyFrame)
	rdpDamage(t, rdpObserve(t, h, clipboardCursor), clipboardCursor, 132, 36, color.RGBA{R: 0x4a, G: 0xbd, B: 0xe6, A: 255})
	if read(source.DesktopID) != echoed {
		t.Fatal("source server did not echo the exact Unicode offer")
	}
	targetCursor := rdpCursor(ops.RDPObserveArgs{DesktopID: destination.DesktopID}, rdpObserve(t, h, ops.RDPObserveArgs{DesktopID: destination.DesktopID}))
	xfer := ops.RDPClipboardCopyArgs{DesktopID: source.DesktopID, ToDesktopID: destination.DesktopID, WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}}
	rdpDelivered(t, rdpRequest[ops.WriteResult](t, h, h.admin, ops.OpRDPClipboardCopy, xfer))
	rdpDamage(t, rdpObserve(t, h, targetCursor), targetCursor, 132, 36, color.RGBA{R: 0x4a, G: 0xbd, B: 0xe6, A: 255})
	if got := rdpWorkerSuccess[ops.RDPClipboardResult](t, two, bin, "", ops.OpRDPClipboardGet, "--desktop-id", destination.DesktopID); got.Text != transferred {
		t.Fatal("destination server did not confirm the exact transfer to the second Worker")
	}

	grant(one, source.DesktopID, "view", false)
	beforeDenied := rdpCursor(crop, rdpObserve(t, h, crop))
	rdpWorkerRefused(t, one, bin, "\u03a9", proto.CodeForbidden, ops.OpRDPInput, "--desktop-id", source.DesktopID,
		"--layout", strconv.FormatInt(initial.Layout, 10), "--kind", "text", "--text", "-")
	rdpWorkerRefused(t, one, bin, "", proto.CodeForbidden, ops.OpRDPClipboardGet, "--desktop-id", source.DesktopID)
	if quiet := rdpObserve(t, h, beforeDenied); !quiet.Unchanged || quiet.Image != "" {
		t.Fatal("a refused write changed the remote desktop")
	}
	grant(one, source.DesktopID, "remove", false)
	rdpWorkerRefused(t, one, bin, "", proto.CodeNotFound, ops.OpRDPObserve, "--desktop-id", source.DesktopID)
	if revoked := rdpWorkerSuccess[ops.RDPListResult](t, one, bin, "", ops.OpRDPList); len(revoked.Desktops) != 0 {
		t.Fatal("revoked Worker still lists the desktop")
	}

	for _, id := range []string{source.DesktopID, destination.DesktopID} {
		rdpRequest[ops.RDPManageResult](t, h, h.admin, ops.OpRDPManage, ops.RDPManageArgs{Action: "disconnect", DesktopID: id})
	}
	rdpWorkerRefused(t, two, bin, "", proto.CodeNotFound, ops.OpRDPObserve, "--desktop-id", destination.DesktopID)
	pinned := rdpRequest[ops.RDPManageResult](t, h, h.admin, ops.OpRDPManage, ops.RDPManageArgs{Action: "inspect", Address: first.address})
	if pinned.State != "ready" || pinned.Peer == nil || !pinned.Peer.Pinned || !strings.EqualFold(pinned.Peer.Fingerprint, first.fingerprint) {
		t.Fatal("the accepted certificate did not survive disconnect")
	}
}

// TestRDPDesktopWorkersLoopback saves the two synthetic desktops as desktop
// Workers, signs each in once, grants each to a different enrolled Worker and
// drives both in parallel. A revoked grant stops its Worker at once while the
// other desktop keeps working; the grant of the other survives a reconnect.
func TestRDPDesktopWorkersLoopback(t *testing.T) {
	if os.Getenv("MINION_RDP_E2E") != "1" {
		t.Skip("set MINION_RDP_E2E=1 to build the private loopback RDP fixtures")
	}
	root := t.TempDir()
	scripts, err := filepath.Abs(filepath.Join("..", "rdp"))
	if err != nil {
		t.Fatal(err)
	}
	build := filepath.Join(root, "bin")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, filepath.Join(scripts, "build.sh"), build).CombinedOutput(); err != nil {
		t.Fatalf("build RDP fixture: %v\n%s", err, out)
	}
	first := startRDPLoopbackFixture(t, scripts, build, filepath.Join(root, "first"), "nla", false)
	second := startRDPLoopbackFixture(t, scripts, build, filepath.Join(root, "second"), "tls", true)
	h := startShareHub(t)
	save := func(f rdpLoopbackFixture) ops.RDPSavedDesktop {
		t.Helper()
		res := rdpRequest[ops.RDPManageResult](t, h, h.admin, ops.OpRDPManage, ops.RDPManageArgs{Action: "save", Address: f.address,
			Username: "fixture", Width: 320, Height: 240, SaveKey: ops.NewUUIDv7()})
		if res.Saved == nil || res.Saved.State != ops.RDPDesktopSignInNeeded || strings.Contains(f.events.String(), "\nauthenticated\n") {
			t.Fatal("saving a desktop Worker connected or did not list it as needing a sign-in")
		}
		return *res.Saved
	}
	signIn := func(s ops.RDPSavedDesktop, f rdpLoopbackFixture) ops.RDPDesktop {
		t.Helper()
		inspect := rdpRequest[ops.RDPManageResult](t, h, h.admin, ops.OpRDPManage, ops.RDPManageArgs{Action: "inspect", DesktopWorkerID: s.WorkerID})
		if inspect.Peer == nil || !strings.EqualFold(inspect.Peer.Fingerprint, f.fingerprint) {
			t.Fatal("the saved desktop review did not return the fixture identity")
		}
		res := rdpRequest[ops.RDPManageResult](t, h, h.admin, ops.OpRDPManage, ops.RDPManageArgs{Action: "connect", DesktopWorkerID: s.WorkerID,
			Address: inspect.Peer.Address, Fingerprint: inspect.Peer.Fingerprint, Challenge: inspect.Peer.Challenge, Password: f.password, Confirm: inspect.State != "ready"})
		if res.State != "connected" || res.Desktop == nil || res.Desktop.WorkerID != s.WorkerID {
			t.Fatal("the saved desktop did not sign in as its desktop Worker")
		}
		return *res.Desktop
	}
	// The first desktop is opened ad hoc and saved while live: its child
	// keeps its private ID behind the new public one.
	adhoc := rdpConnectFixture(t, h, first, false)
	promoted := rdpRequest[ops.RDPManageResult](t, h, h.admin, ops.OpRDPManage, ops.RDPManageArgs{Action: "save", DesktopID: adhoc.DesktopID, SaveKey: ops.NewUUIDv7()})
	if promoted.Saved == nil || promoted.Desktop == nil || promoted.Desktop.DesktopID == adhoc.DesktopID || promoted.Desktop.WorkerID != promoted.Saved.WorkerID {
		t.Fatal("saving the live desktop did not transfer it to its desktop Worker")
	}
	d1, live1 := *promoted.Saved, *promoted.Desktop
	full := ops.RDPObserveArgs{DesktopID: live1.DesktopID}
	before := rdpObserve(t, h, full)
	click := rdpCursor(full, before)
	rdpDelivered(t, rdpRequest[ops.WriteResult](t, h, h.admin, ops.OpRDPInput, ops.RDPInputArgs{DesktopID: live1.DesktopID, Layout: before.Layout,
		Kind: "click", X: 36, Y: 36, Button: "left", WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}}))
	rdpDamage(t, rdpObserve(t, h, click), click, 36, 36, color.RGBA{R: 0xeb, G: 0xa1, B: 0x34, A: 255})
	time.Sleep(2 * time.Second) // the browser's writer hold ends before the Workers write
	d2 := save(second)
	live2 := signIn(d2, second)

	operator, err := h.st.UserByIdentifier(context.Background(), "root")
	if err != nil {
		t.Fatal(err)
	}
	bin := profileWorkerBinary(t)
	one := startControllerPanes(t, h, operator.ID, "rdp-desk-first", "none", "", bin, true, nil)
	two := startControllerPanes(t, h, operator.ID, "rdp-desk-second", "none", "", bin, true, nil)
	grant := func(worker *controller, s ops.RDPSavedDesktop, access string) {
		t.Helper()
		// The Access form sends the enrollment generation it showed.
		var epoch *int64
		for _, x := range rdpRequest[ops.RDPListResult](t, h, h.admin, ops.OpRDPList, ops.RDPListArgs{}).Sources {
			if x.WorkerID == worker.wid {
				e := x.Epoch
				epoch = &e
			}
		}
		rdpRequest[ops.RDPManageResult](t, h, h.admin, ops.OpRDPManage, ops.RDPManageArgs{Action: "grant", DesktopWorkerID: s.WorkerID, WorkerID: worker.wid, Access: access, WorkerEpoch: epoch})
	}
	grant(one, d1, "control")
	grant(two, d2, "control")
	for _, c := range []struct {
		worker *controller
		want   ops.RDPDesktop
	}{{one, live1}, {two, live2}} {
		list := rdpWorkerSuccess[ops.RDPListResult](t, c.worker, bin, "", ops.OpRDPList)
		if len(list.Desktops) != 1 || list.Desktops[0].DesktopID != c.want.DesktopID || list.Desktops[0].WorkerID != c.want.WorkerID || list.Desktops[0].WorkerName == "" {
			t.Fatal("a Worker did not discover exactly its own desktop Worker")
		}
	}
	cursors := map[string]ops.RDPObserveArgs{}
	layouts := map[string]int64{}
	for _, d := range []ops.RDPDesktop{live1, live2} {
		full := ops.RDPObserveArgs{DesktopID: d.DesktopID}
		frame := rdpObserve(t, h, full)
		cursors[d.DesktopID], layouts[d.DesktopID] = rdpCursor(full, frame), frame.Layout
	}
	// Both Workers type at the same time, each into its own desktop.
	errs := make(chan string, 2)
	for _, c := range []struct {
		worker *controller
		d      ops.RDPDesktop
	}{{one, live1}, {two, live2}} {
		go func() {
			out, _, code := rdpWorkerCommand(t, c.worker, bin, "", ops.OpRDPInput, "--desktop-id", c.d.DesktopID,
				"--layout", strconv.FormatInt(layouts[c.d.DesktopID], 10), "--kind", "key", "--key", "KeyA")
			if code != 0 {
				errs <- string(out)
				return
			}
			errs <- ""
		}()
	}
	for range 2 {
		if e := <-errs; e != "" {
			t.Fatalf("parallel input failed: %s", e)
		}
	}
	for _, d := range []ops.RDPDesktop{live1, live2} {
		rdpDamage(t, rdpObserve(t, h, cursors[d.DesktopID]), cursors[d.DesktopID], 68, 36, color.RGBA{R: 0x15, G: 0xc9, B: 0x73, A: 255})
	}
	rdpWorkerRefused(t, one, bin, "", proto.CodeNotFound, ops.OpRDPObserve, "--desktop-id", live2.DesktopID)

	// Revoke the first grant: its Worker is refused, the second keeps working.
	grant(one, d1, "remove")
	rdpWorkerRefused(t, one, bin, "", proto.CodeNotFound, ops.OpRDPObserve, "--desktop-id", live1.DesktopID)
	rdpWorkerSuccess[ops.RDPObserveResult](t, two, bin, "", ops.OpRDPObserve, "--desktop-id", live2.DesktopID, "--metadata-only")

	// The second desktop reconnects under a new desktop ID; its grant stays.
	rdpRequest[ops.RDPManageResult](t, h, h.admin, ops.OpRDPManage, ops.RDPManageArgs{Action: "disconnect", DesktopID: live2.DesktopID})
	again := signIn(d2, second)
	if again.DesktopID == live2.DesktopID {
		t.Fatal("a new sign-in reused the old desktop ID")
	}
	rdpWorkerSuccess[ops.RDPObserveResult](t, two, bin, "", ops.OpRDPObserve, "--desktop-id", again.DesktopID, "--metadata-only")
	rdpRequest[ops.RDPManageResult](t, h, h.admin, ops.OpRDPManage, ops.RDPManageArgs{Action: "delete", DesktopWorkerID: d2.WorkerID})
	rdpWorkerRefused(t, two, bin, "", proto.CodeNotFound, ops.OpRDPObserve, "--desktop-id", again.DesktopID)
}
