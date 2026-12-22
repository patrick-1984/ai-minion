package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/filexfer"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// TestFilesPullRefusesADestinationOutsideTheFolderBeforeTheNetwork: --to ../x
// is refused with path_outside_root and no backend is even chosen (FR-4).
func TestFilesPullRefusesADestinationOutsideTheFolderBeforeTheNetwork(t *testing.T) {
	deps := opsDeps{
		local: func() client.Backend { t.Fatal("the local Worker was asked"); return nil },
		hub:   func() (client.Backend, error) { t.Fatal("the Hub was asked"); return nil, nil },
		hubSettings: func(*cobra.Command) (config.ClientHub, error) {
			t.Fatal("the Hub settings were read")
			return config.ClientHub{}, nil
		},
	}
	for _, use := range []string{"pull", ops.OpFilePull} {
		cmd := newFilesPull(deps, use, false)
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"--target", ops.NewUUIDv7() + ":s", "--path", "a.txt", "--to", "../x"})
		err := cmd.Execute()
		if err == nil || !strings.HasPrefix(err.Error(), "path_outside_root") {
			t.Fatalf("%s: err %v, want path_outside_root", use, err)
		}
	}
}

// TestFilesCommandsReplaceTheDerivedOnes: the generic commands of the file
// ops are not derived; files ls|pull|push and the hidden aliases are there.
func TestFilesCommandsReplaceTheDerivedOnes(t *testing.T) {
	root := &cobra.Command{Use: "minion"}
	addOpCommands(root, opsDeps{}, ops.All())
	for _, name := range []string{ops.OpFileList, ops.OpFilePull, ops.OpFilePush} {
		if c, _, err := root.Find([]string{name}); err == nil && c != root {
			t.Errorf("%s has a derived command", name)
		}
	}
	if c, _, err := root.Find([]string{ops.OpFileTransfersList}); err != nil || c == root {
		t.Errorf("file_transfers_list has no command")
	}
	addFilesCommands(root, opsDeps{})
	for _, args := range [][]string{{"files", "ls"}, {"files", "pull"}, {"files", "push"}, {ops.OpFilePull}} {
		if c, _, err := root.Find(args); err != nil || c == root {
			t.Errorf("%v: no command", args)
		}
	}
	if c, _, _ := root.Find([]string{"files", "pull"}); c.Flags().Lookup("overwrite") == nil || c.Flags().Lookup("to") == nil {
		t.Error("files pull lacks --overwrite or --to")
	}
}

// TestFilesTargetNamesAWorker: a target without a Worker is a usage error.
func TestFilesTargetNamesAWorker(t *testing.T) {
	cmd := newFilesPush(opsDeps{}, "push", false)
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"--target", "s", "a.txt"})
	var ue *usageError
	if err := cmd.Execute(); err == nil || !asUsage(err, &ue) {
		t.Fatalf("err %v, want a usage error", err)
	}
}

func asUsage(err error, ue **usageError) bool {
	u, ok := err.(*usageError)
	*ue = u
	return ok
}

// The Worker id alone selects Minion files through the Hub and through a
// local daemon. worker:session keeps the session form.
func TestFilesWorkerTarget(t *testing.T) {
	w := ops.NewUUIDv7()
	hub := &stubBackend{out: map[string]string{ops.OpFileList: `{"root":"Minion files","entries":[]}`}}
	deps := opsDeps{hub: func() (client.Backend, error) { return hub, nil }}
	run := func(cmd *cobra.Command, args ...string) error {
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		return cmd.Execute()
	}
	if err := run(newFilesLs(deps, "ls", false), "--target", w); err != nil {
		t.Fatalf("files ls --target WORKER: %v", err)
	}
	if got := hub.argsOf(ops.OpFileList); !strings.Contains(got, `"area":"minion_files"`) || strings.Contains(got, `"session_name":"`+w) || !strings.Contains(got, w) {
		t.Fatalf("args = %s", got)
	}
	if err := run(newFilesLs(deps, "ls", false), "--target", w+":work"); err != nil {
		t.Fatal(err)
	}
	if got := hub.argsOf(ops.OpFileList); strings.Contains(got, "area") || !strings.Contains(got, `"session_name":"work"`) {
		t.Fatalf("session form args = %s", got)
	}
	daemon := &stubBackend{out: map[string]string{
		ops.OpFileList: `{"root":"Minion files","entries":[]}`,
		ops.OpFilePush: `{"outcome":"delivered"}`,
		ops.OpFilePull: `{"outcome":"delivered"}`,
	}}
	local := opsDeps{local: func() client.Backend { return daemon },
		hubSettings: func(*cobra.Command) (config.ClientHub, error) { return config.ClientHub{}, nil }}
	for _, tt := range []struct {
		op   string
		cmd  *cobra.Command
		args []string
	}{
		{ops.OpFileList, newFilesLs(local, "ls", false), nil},
		{ops.OpFilePull, newFilesPull(local, "pull", false), []string{"a.txt"}},
		{ops.OpFilePush, newFilesPush(local, "push", false), []string{"a.txt"}},
	} {
		t.Run(tt.op, func(t *testing.T) {
			if err := run(tt.cmd, append([]string{"--target", w}, tt.args...)...); err != nil {
				t.Fatalf("local Worker scope: %v", err)
			}
			var sent struct {
				Target ops.Target `json:"target"`
				Area   string     `json:"area"`
			}
			if raw := daemon.argsOf(tt.op); json.Unmarshal([]byte(raw), &sent) != nil ||
				sent.Target != (ops.Target{WorkerID: w}) || sent.Area != ops.FileAreaMinionFiles {
				t.Fatalf("local args = %s", raw)
			}
			if !strings.Contains(tt.cmd.Flags().Lookup("target").Usage, "Minion files") {
				t.Errorf("--target help: %q", tt.cmd.Flags().Lookup("target").Usage)
			}
		})
	}
}

// Gate 18: the exact upload command of ACTION-PLAN.md,
// `minion files push --target "$W" ./notepad.apk`, passes the local checks and
// reaches the Hub's admission with the file's name as source and destination
// (the Worker-scoped Minion files folder).
func TestFilesPushPlanCommandWithDotSlash(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notepad.apk"), []byte("PK\x03\x04 apk"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	prev := filexfer.DefaultResolveMode()
	filexfer.SetDefaultResolveMode(filexfer.ResolveWalk)
	t.Cleanup(func() { filexfer.SetDefaultResolveMode(prev) })
	w := ops.NewUUIDv7()
	hub := &refusingBackend{}
	deps := opsDeps{hub: func() (client.Backend, error) { return hub, nil }}
	cmd := newFilesPush(deps, "push", false)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--target", w, "./notepad.apk"})
	err := cmd.Execute()
	if err == nil || strings.Contains(err.Error(), "path_outside_root") {
		t.Fatalf("err = %v", err)
	}
	a := hub.pushArgs
	if a == nil || a.Path != "notepad.apk" || a.As != "notepad.apk" || a.Area != ops.FileAreaMinionFiles || a.Target.WorkerID != w ||
		a.Kind != ops.FileKindFile || len(a.SHA256) != 64 {
		t.Fatalf("admission args = %+v", a)
	}
	if trimDotSlash("././a/b.apk") != "a/b.apk" || trimDotSlash("../x") != "../x" {
		t.Error("trimDotSlash")
	}
}

// refusingBackend records the file_push admission and refuses it.
type refusingBackend struct{ pushArgs *ops.FilePushArgs }

func (b *refusingBackend) Call(_ context.Context, op string, args any) (json.RawMessage, error) {
	if a, ok := args.(ops.FilePushArgs); ok && op == ops.OpFilePush {
		b.pushArgs = &a
	}
	return nil, proto.NewError(proto.CodeForbidden, "stop here")
}

func (b *refusingBackend) Stream(ctx context.Context, op string, args any, _ func(json.RawMessage) error) (json.RawMessage, error) {
	return b.Call(ctx, op, args)
}
