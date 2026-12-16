package agent

// Make this device hands-off (DESIGN-15 item 1): an existing Android device
// becomes fully managed by the Minion controller without a reset and without
// a PC. The Minion app runs the screen; the Worker carries two things over
// its authenticated Hub connection, through files in <state>/controller as
// for the enrollment (app_controller.go):
//
//   - handsoff.json (app) asks the Hub for what the device needs
//     (app_job_v1 controller_handsoff): a one-time enrollment code bound to
//     this Worker, the Hub root and the signed controller APK of the Hub's
//     release. The Worker writes the answer to handsoff-code.json and
//     downloads the controller APK to controller.apk (its digest checked; the
//     app checks package and signer before it installs it). An older Hub
//     refuses the kind: the answer says to update the Hub, before anything
//     changes on the device.
//   - device_handsoff (the Hub's button) writes handsoff-open.json; the app
//     opens the screen or posts its notification and acknowledges what
//     reached the person in handsoff-open-ack.json, which is the answer.
//
// Every process of the app's user can write these files; the Hub verifies
// the controller's signed enrollment and the controller verifies the Hub's
// signed confirmation, so a changed file can only make the setup fail.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Files of Make this device hands-off in <state>/controller.
const (
	handsoffRequestFile = "handsoff.json"
	handsoffCodeFile    = "handsoff-code.json"
	handsoffAPKFile     = "controller.apk"
	handsoffOpenFile    = "handsoff-open.json"
	handsoffOpenAckFile = "handsoff-open-ack.json"
)

// Limits of Make this device hands-off.
const (
	handsoffAPKMax   = 200 << 20
	handsoffDownload = 5 * time.Minute
	handsoffAckWait  = 6 * time.Second
	handsoffAckPoll  = 200 * time.Millisecond
)

// handsoffRequest is handsoff.json, written by the app.
type handsoffRequest struct {
	Schema int    `json:"schema"`
	ID     string `json:"id"`
}

// handsoffCode is handsoff-code.json, written by the Worker: the Hub's
// answer to the app's request ID.
type handsoffCode struct {
	Schema    int    `json:"schema"`
	RequestID string `json:"request_id"`
	// Result is ok, refused (the Hub said no, Code and Reason say why),
	// unsupported (the Hub is too old) or failed (try again).
	Result           string `json:"result"`
	Code             string `json:"code,omitempty"`
	Reason           string `json:"reason,omitempty"`
	Binding          string `json:"binding,omitempty"`
	HubRoot          []byte `json:"hub_root,omitempty"`
	ExpiresAtMS      int64  `json:"expires_at_ms,omitempty"`
	ControllerTag    string `json:"controller_tag,omitempty"`
	ControllerSHA256 string `json:"controller_sha256,omitempty"`
	// APK is the downloaded controller APK (a file name in the same
	// folder), "" when there is none; APKError says why not.
	APK      string    `json:"apk,omitempty"`
	APKError string    `json:"apk_error,omitempty"`
	At       time.Time `json:"at"`
}

// handsoffOpen is handsoff-open.json (Worker) and handsoff-open-ack.json
// (app, with Delivery).
type handsoffOpen struct {
	Schema   int       `json:"schema"`
	ID       string    `json:"id"`
	Delivery string    `json:"delivery,omitempty"`
	At       time.Time `json:"at"`
}

// handsoffTransport is the transport of the controller APK download (nil:
// the default); tests replace it.
var handsoffTransport http.RoundTripper

// handsoffIDRE is the shape of a request id of the app.
var handsoffIDRE = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

func readSmallJSON(path string, v any) bool {
	b, err := os.ReadFile(path)
	return err == nil && len(b) <= 64<<10 && json.Unmarshal(b, v) == nil
}

// handsoffAsync answers the app's request for the one-time code once per
// request id.
func (a *appInstaller) handsoffAsync(hub AppHub) {
	if a.ctlHandsoffAsking.Load() || time.Now().UnixMilli() < a.ctlHandsoffAfter.Load() {
		return
	}
	dir := a.ctlDir()
	var rq handsoffRequest
	if !readSmallJSON(filepath.Join(dir, handsoffRequestFile), &rq) || rq.Schema != 1 || !handsoffIDRE.MatchString(rq.ID) {
		return
	}
	var prev handsoffCode
	if readSmallJSON(filepath.Join(dir, handsoffCodeFile), &prev) && prev.RequestID == rq.ID {
		return
	}
	if hub == nil {
		// Not connected, or a Hub without the controller: an older Hub
		// connected now is told apart from no connection.
		if h := a.hubForJobs(); h != nil {
			if _, up := h.Welcome(); up {
				_ = writeJSONFile(dir, handsoffCodeFile, handsoffCode{Schema: 1, RequestID: rq.ID, Result: "unsupported",
					Reason: "this Hub cannot make a device hands-off yet; update the Hub, then try again", At: time.Now().UTC()})
			}
		}
		return
	}
	a.ctlHandsoffAsking.Store(true)
	go func() {
		defer a.ctlHandsoffAsking.Store(false)
		out := a.askHandsoff(hub, rq.ID)
		if out.Result == "failed" {
			a.ctlHandsoffAfter.Store(time.Now().Add(controllerRetry).UnixMilli())
		}
		_ = writeJSONFile(dir, handsoffCodeFile, out)
	}()
}

// askHandsoff asks the Hub and downloads the controller APK it names.
func (a *appInstaller) askHandsoff(hub AppHub, id string) handsoffCode {
	out := handsoffCode{Schema: 1, RequestID: id, At: time.Now().UTC()}
	var ans proto.AppJobAnswer
	ctx, cancel := context.WithTimeout(withoutCallKey(a.backgroundCtx()), appInstallReportTimeout)
	err := hub.Do(ctx, proto.OpAppJobV1, proto.AppJobArgs{Kind: proto.AppJobControllerHandsoff}, &ans)
	cancel()
	var pe *proto.Error
	switch {
	case errors.As(err, &pe) && pe.Code == proto.CodeInvalidArgument:
		// A Hub that does not know the kind.
		out.Result, out.Reason = "unsupported", "this Hub cannot make a device hands-off yet; update the Hub, then try again"
		return out
	case err != nil:
		out.Result, out.Reason = "failed", "the Hub did not answer; Minion tries again"
		return out
	case !ans.Allowed || ans.Handsoff == nil:
		out.Result, out.Code = "refused", proto.SafeText(ans.Code, 64)
		out.Reason = proto.SafeText(orText(ans.Reason, "the Hub refused"), 240)
		return out
	}
	h := ans.Handsoff
	out.Result, out.Binding, out.HubRoot, out.ExpiresAtMS = "ok", h.Binding, h.HubRoot, h.ExpiresAtMS
	out.ControllerTag, out.ControllerSHA256 = h.ControllerTag, strings.ToLower(h.ControllerSHA256)
	if h.ControllerURL == "" {
		out.APKError = "the Hub cannot name the controller APK (its update check is off); install minion-android-controller from the release page"
		return out
	}
	dctx, dcancel := context.WithTimeout(a.backgroundCtx(), handsoffDownload)
	defer dcancel()
	if err := downloadVerified(dctx, h.ControllerURL, out.ControllerSHA256, filepath.Join(a.ctlDir(), handsoffAPKFile)); err != nil {
		out.APKError = proto.SafeText("the controller APK could not be downloaded: "+err.Error(), 240)
		return out
	}
	out.APK = handsoffAPKFile
	return out
}

// downloadVerified downloads url (https only) to dst when its SHA-256 is
// want (lower-case hex); dst is left only when it matches.
func downloadVerified(ctx context.Context, url, want, dst string) error {
	if !strings.HasPrefix(url, "https://") || len(want) != 64 {
		return errors.New("no https address or digest")
	}
	// The file is there already (an earlier request).
	if f, err := os.Open(dst); err == nil {
		h := sha256.New()
		_, cerr := io.Copy(h, io.LimitReader(f, handsoffAPKMax+1))
		_ = f.Close()
		if cerr == nil && hex.EncodeToString(h.Sum(nil)) == want {
			return nil
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Transport: handsoffTransport, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" || len(via) > 5 {
			return errors.New("redirect outside https")
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the release host answered %d", resp.StatusCode)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp := dst + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, handsoffAPKMax+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
	case n > handsoffAPKMax:
		err = errors.New("the APK is too large")
	case hex.EncodeToString(h.Sum(nil)) != want:
		err = errors.New("the APK does not have the digest of the signed release")
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// handleDeviceHandsoff is device_handsoff: the Hub asks the device to show
// Make this device hands-off; the answer is what the app reported.
func (a *appInstaller) handleDeviceHandsoff(ctx context.Context, rq Request) (any, error) {
	_, args, err := prepare[ops.DeviceHandsoffArgs](rq)
	if err != nil {
		return nil, err
	}
	if rq.TargetWorkerID != "" && args.WorkerID != "" && args.WorkerID != rq.TargetWorkerID {
		return nil, apiErr(proto.CodeForbidden, "", "worker_id names another Worker")
	}
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, internalErr("make a request id", err)
	}
	id := hex.EncodeToString(b[:])
	dir := a.ctlDir()
	if err := writeJSONFile(dir, handsoffOpenFile, handsoffOpen{Schema: 1, ID: id, At: a.clock().UTC()}); err != nil {
		return nil, internalErr("hand the request to the app", err)
	}
	deadline := time.NewTimer(a.timing(a.wait, handsoffAckWait))
	defer deadline.Stop()
	tick := time.NewTicker(handsoffAckPoll)
	defer tick.Stop()
	for {
		var ack handsoffOpen
		if readSmallJSON(filepath.Join(dir, handsoffOpenAckFile), &ack) && ack.ID == id {
			return handsoffResult(ack.Delivery), nil
		}
		select {
		case <-ctx.Done():
			return handsoffResult(ops.HandsoffRequested), nil
		case <-deadline.C:
			return handsoffResult(ops.HandsoffRequested), nil
		case <-tick.C:
		}
	}
}

func handsoffResult(delivery string) ops.DeviceHandsoffResult {
	switch delivery {
	case ops.HandsoffScreenOpened:
		return ops.DeviceHandsoffResult{Delivery: delivery, Message: "The device shows Make this device hands-off; only the taps Android requires remain."}
	case ops.HandsoffNotified:
		return ops.DeviceHandsoffResult{Delivery: delivery, Message: "The device shows a notification: tapping it opens Make this device hands-off."}
	case ops.HandsoffNotificationUnavailable:
		return ops.DeviceHandsoffResult{Delivery: delivery, Message: "Notifications cannot reach anybody on the device; the screen opens when Minion is opened there."}
	case ops.HandsoffReady:
		return ops.DeviceHandsoffResult{Delivery: delivery, Message: "This device is hands-off already: installs need nobody at the device."}
	}
	return ops.DeviceHandsoffResult{Delivery: ops.HandsoffRequested,
		Message: "Sent; the app did not confirm yet. The screen opens when Minion runs or is opened on the device."}
}
