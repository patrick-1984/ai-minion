package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

func TestRDPToolsRequireLocalWorkerAndExplicitWrites(t *testing.T) {
	for name, cfg := range map[string]Config{
		"read-only":       {Backend: newFake()},
		"terminal rules":  {Backend: newFake(), AllowWrites: true},
		"explicit writes": {Backend: newFake(), AllowWrites: true, AllowDesktopWrites: true},
		"Hub REST key":    {Backend: &client.HubBackend{}, AllowWrites: true, AllowDesktopWrites: true},
	} {
		t.Run(name, func(t *testing.T) {
			srv, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			names := srv.ToolNames()
			if slices.Contains(names, ops.OpRDPManage) {
				t.Fatal("desktop management exposed to MCP")
			}
			for _, op := range []string{ops.OpRDPList, ops.OpRDPObserve} {
				if slices.Contains(names, op) != (name != "Hub REST key") {
					t.Errorf("unexpected %s exposure", op)
				}
			}
			for _, op := range []string{ops.OpRDPInput, ops.OpRDPClipboardGet, ops.OpRDPClipboardSet, ops.OpRDPClipboardCopy} {
				if slices.Contains(names, op) != (name == "explicit writes") {
					t.Errorf("unexpected %s exposure", op)
				}
			}
		})
	}
}

func TestRDPObservationReturnsImageAndSeparateMetadata(t *testing.T) {
	backend := newFake()
	var pixels bytes.Buffer
	if err := png.Encode(&pixels, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	encoded := base64.StdEncoding.EncodeToString(pixels.Bytes())
	id := ops.NewUUIDv7()
	backend.results[ops.OpRDPObserve], _ = json.Marshal(ops.RDPObserveResult{
		DesktopID: id, Layout: 2, Revision: 3, PixelWidth: 2, PixelHeight: 2, Format: "png", Image: encoded,
	})
	cs := connect(t, Config{Backend: backend})
	result, err := cs.CallTool(context.Background(), &sdk.CallToolParams{
		Name: ops.OpRDPObserve, Arguments: map[string]any{"desktop_id": id},
	})
	if err != nil || result.IsError || len(result.Content) != 2 {
		t.Fatalf("unexpected observation: %v, %#v", err, result)
	}
	metadata := result.Content[0].(*sdk.TextContent).Text
	structured, _ := json.Marshal(result.StructuredContent)
	if strings.Contains(metadata, encoded) || strings.Contains(string(structured), encoded) || !strings.Contains(metadata, `"revision":3`) {
		t.Fatalf("metadata contains duplicate pixels or lacks the revision: %s", metadata)
	}
	image, ok := result.Content[1].(*sdk.ImageContent)
	if !ok || image.MIMEType != "image/png" || string(image.Data) != pixels.String() {
		t.Fatalf("missing desktop image: %#v", result.Content[1])
	}
}

func TestRDPClipboardToModelIsOneExplicitUntrustedValue(t *testing.T) {
	r := desktopClipboard(json.RawMessage(`{"text":"private-marker","other":"ignored"}`))
	data, err := json.Marshal(r)
	if err != nil || r.IsError || r.StructuredContent != nil || bytes.Count(data, []byte("private-marker")) != 1 || bytes.Contains(data, []byte("ignored")) || !bytes.Contains(data, []byte("Untrusted")) {
		t.Fatal("duplicated or mislabeled clipboard result")
	}
	large, _ := json.Marshal(ops.RDPClipboardResult{Text: strings.Repeat("private-marker", 16384)})
	r = desktopClipboard(large)
	data, _ = json.Marshal(r)
	if !r.IsError || bytes.Contains(data, []byte("private-marker")) {
		t.Fatal("invalid clipboard reply echoed")
	}
}
