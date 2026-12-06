//go:build linux && !android

package agent

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// TestCallSignMasterLane: a call of the master lane on a connection whose
// welcome states call_sign_v1 carries the proof of the session of the lease
// over the operation of the envelope and the bytes of its arguments, as the
// frame carries them.
func TestCallSignMasterLane(t *testing.T) {
	b, h := masterAppFixture(t, HubWelcome{MasterSessionV1: true, AppInstallV1: true, FilesV1: true, CallSignV1: true},
		ops.AppInstallResult{Outcome: ops.AppInstallInstalled, Package: "org.example.app"})
	key := signKey(t)
	b.current.link.key = key
	other := ops.NewUUIDv7()

	var res ops.AppInstallResult
	if handled, err := b.appCall(t.Context(), "boss", os.Getpid(), ops.OpAppInstall, ops.AppInstallArgs{WorkerID: other, Path: "x.apk"}, &res); !handled || err != nil {
		t.Fatalf("appCall = %v, %v", handled, err)
	}
	var list json.RawMessage
	if handled, err := b.fileCall(t.Context(), "boss", os.Getpid(), ops.OpFileList,
		ops.FileListArgs{Target: ops.Target{WorkerID: other, SessionName: "b"}}, &list); !handled || err != nil {
		t.Fatalf("fileCall = %v, %v", handled, err)
	}
	for i, op := range []string{ops.OpAppInstall, ops.OpFileList} {
		req := h.requestAt(i)
		var args proto.MasterCallArgs
		var p proto.CallerProof
		if json.Unmarshal(req["args"], &args) != nil || args.Operation != op || json.Unmarshal(req["caller"], &p) != nil {
			t.Fatalf("%s: the Hub got %v", op, req)
		}
		nonce, sig, err := p.Decode()
		if err != nil {
			t.Fatal(err)
		}
		data, err := proto.CallProofData("worker", other, op, "boss", args.Arguments, nonce)
		if err != nil {
			t.Fatal(err)
		}
		if err := identity.Verify(key.Public(), identity.PurposeCallProof, data, sig); err != nil {
			t.Fatalf("%s: the proof does not verify: %v", op, err)
		}
	}
}
