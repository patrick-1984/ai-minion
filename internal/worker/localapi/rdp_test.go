package localapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func TestDesktopLocalSocketOmitsContentFromDiagnostics(t *testing.T) {
	const input = "synthetic clipboard input"
	const response = "synthetic desktop output"
	var log bytes.Buffer
	exec := ExecutorFunc(func(_ context.Context, rq Request, _ func(json.RawMessage)) (json.RawMessage, error) {
		op, _ := SplitOp(rq.Op)
		switch op {
		case ops.OpRDPObserve:
			return json.Marshal(ops.RDPObserveResult{Image: response})
		case ops.OpRDPClipboardSet:
			return nil, errors.New(input)
		default:
			return nil, errors.New("unexpected operation")
		}
	})
	socket := startServer(t, exec, func(cfg *Config) {
		cfg.Logger = slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})

	read := socket.dial(t)
	wireOp := QualifiedOp(ops.OpRDPObserve, ops.LocalRequiredFeatures(ops.OpRDPObserve, nil))
	sendRequest(t, read, request(wireOp, ops.RDPObserveArgs{DesktopID: ops.NewUUIDv7()}))
	frames := readAll(t, read)
	if len(frames) != 1 || !bytes.Contains(frames[0], []byte(response)) {
		t.Fatal("desktop result was not sent on the local socket")
	}
	write := socket.dial(t)
	wireOp = QualifiedOp(ops.OpRDPClipboardSet, ops.LocalRequiredFeatures(ops.OpRDPClipboardSet, nil))
	sendRequest(t, write, request(wireOp, ops.RDPClipboardSetArgs{
		WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, DesktopID: ops.NewUUIDv7(), Text: input,
	}))
	frames = readAll(t, write)
	if len(frames) != 1 || bytes.Contains(frames[0], []byte(input)) {
		t.Fatal("local failure exposed the underlying clipboard error")
	}
	var fault proto.ErrorFrame
	if err := json.Unmarshal(frames[0], &fault); err != nil || fault.Code != proto.CodeInternal {
		t.Fatal("unexpected local failure response")
	}
	for _, marker := range []string{input, response} {
		if strings.Contains(log.String(), marker) {
			t.Fatal("desktop material entered local socket diagnostics")
		}
	}
}
