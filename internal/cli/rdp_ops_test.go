package cli

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

func TestRDPCLIUsesLocalWorkerWithPrivateText(t *testing.T) {
	backend := &fakeOpsBackend{call: answerWith(writeResult(ops.OutcomeDelivered, "", false), nil)}
	deps := testDeps(backend)
	deps.hub = func() (client.Backend, error) { return nil, errors.New("must not try a Hub API key") }
	for _, op := range []string{ops.OpRDPInput, ops.OpRDPClipboardSet} {
		args := []string{op, "--desktop-id", testRequestID}
		if op == ops.OpRDPInput {
			args = append(args, "--layout", "1", "--kind", "text")
		}
		if code, out, errOut := runWith(t, deps, "", append(args, "--text", "private CLI clipboard")...); code != ExitUsage ||
			strings.Contains(out+errOut, "private CLI clipboard") {
			t.Fatalf("literal %s input was not refused privately: code=%d", op, code)
		}
		before := backend.count()
		if code, _, _ := runWith(t, deps, string([]byte{0xff}), append(args, "--text", "-")...); code != ExitUsage || backend.count() != before {
			t.Fatalf("invalid UTF-8 reached %s", op)
		}
		stdin := "fixture caf\u00e9 \u03a9 \U0001f4a1\n\n"
		if code, _, errOut := runWith(t, deps, stdin, append(args, "--text", "-")...); code != ExitOK {
			t.Fatalf("%s stdin: code=%d, %s", op, code, errOut)
		}
		call := backend.last(t)
		if call.Op != op || decodeArgs(t, call.Args)["text"] != stdin || decodeArgs(t, call.Args)["request_id"] != testRequestID {
			t.Fatalf("%s did not forward exact stdin to the local Worker", op)
		}
	}
	if code, _, _ := runWith(t, deps, "", ops.OpRDPManage); code == ExitOK {
		t.Fatal("browser-only RDP management was exposed")
	}
}

func TestRDPCLIClipboardResultQuotingAndPrivateFile(t *testing.T) {
	clipboard := "fixture caf\u00e9 \u03a9 \U0001f4a1\n\x1b]0;fixture\a\u009b31m\u202e"
	raw, _ := json.Marshal(ops.RDPClipboardResult{Text: clipboard})
	backend := &fakeOpsBackend{call: answerWith(raw, nil)}
	deps := testDeps(backend)
	args := []string{ops.OpRDPClipboardGet, "--desktop-id", testRequestID}
	code, out, errOut := runWith(t, deps, "", args...)
	if code != ExitOK || strings.ContainsAny(out, "\x1b\u009b\u202e") {
		t.Fatalf("clipboard terminal output unsafe: code=%d, %q, %q", code, out, errOut)
	}
	var result ops.RDPClipboardResult
	if err := json.Unmarshal([]byte(out), &result); err != nil || result.Text != clipboard {
		t.Fatal("safe clipboard output did not preserve the text")
	}
	path := filepath.Join(t.TempDir(), "clipboard.txt")
	args = append(args, "--output", path)
	if code, out, errOut := runWith(t, deps, "", args...); code != ExitOK || out != "" {
		t.Fatalf("private clipboard file: code=%d, %q, %q", code, out, errOut)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != clipboard {
		t.Fatal("clipboard file did not preserve raw text")
	}
	if st, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		t.Fatalf("clipboard file permissions are not private: %v", err)
	}
	if code, _, _ := runWith(t, deps, "", args...); code == ExitOK {
		t.Fatal("existing clipboard file was replaced")
	}
}

func TestRDPCLIObservationSavesImageWithoutEchoingPixels(t *testing.T) {
	data := []byte{0x89, 'P', 'N', 'G'}
	observation := ops.RDPObserveResult{DesktopID: testRequestID, Layout: 2, Revision: 9,
		Format: "png", Image: base64.StdEncoding.EncodeToString(data)}
	raw, _ := json.Marshal(observation)
	backend := &fakeOpsBackend{call: answerWith(raw, nil)}
	path := filepath.Join(t.TempDir(), "desktop.png")
	code, out, errOut := runWith(t, testDeps(backend), "", ops.OpRDPObserve, "--desktop-id", testRequestID, "--image-file", path)
	if code != ExitOK || strings.Contains(out, observation.Image) || !strings.Contains(out, `"revision":9`) {
		t.Fatalf("unexpected result or duplicated pixels: code=%d, %s, %q", code, errOut, out)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != string(data) {
		t.Fatalf("saved image mismatch: %v", err)
	}
}
