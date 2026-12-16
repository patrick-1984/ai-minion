package cli

// minion worker access log: the log of the access maps of this Worker (epic
// E4, change map item C14, proposal P2). The running Worker keeps one row for
// every map it applied that changed who can access it, and one for every map
// it refused, with the Hub's signature of each; the command prints the newest
// rows, newest first.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

func init() {
	Register(func(root *cobra.Command) {
		w := workerCommand(root)
		w.AddCommand(newWorkerAccessCmd(os.LookupEnv, func(ctx context.Context, stateDir, op string, args any) (json.RawMessage, error) {
			return workerLocalBackend(stateDir).Call(ctx, op, args)
		}))
	})
}

// newWorkerAccessCmd returns "minion worker access" with its command log.
// call asks the running Worker of the state directory over its local socket:
// the Worker of a Claude app installation listens on the socket of its
// installation (workerLocalBackend), so --state-dir selects it, as for
// "minion worker status".
func newWorkerAccessCmd(lookupEnv func(string) (string, bool), call func(ctx context.Context, stateDir, op string, args any) (json.RawMessage, error)) *cobra.Command {
	access := &cobra.Command{
		Use:   "access",
		Short: "Who can access this Worker: the log of its access maps",
		Long: "Who can access this Worker. \"minion worker status\" shows the access map the running Worker holds;\n" +
			"\"minion worker access log\" prints how it changed.",
		Args: cobra.NoArgs,
	}
	logCmd := &cobra.Command{
		Use:   "log",
		Short: "Print the log of the access maps of this Worker",
		Long: "Print the log of the access maps of the running Worker, newest first: every map that changed who can\n" +
			"access the Worker, with what changed, and every map the Worker refused, with why. Each row has the time,\n" +
			"the serial of the map, its SHA-256, the Hub's signature over it and the serial of the Hub certificate.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			res := &config.Resolver{Role: config.ScopeWorker, Registry: config.Default, Flags: changedFlags{cmd: cmd, reg: config.Default}, LookupEnv: lookupEnv}
			dir, err := res.Resolve(config.KeyStateDir)
			if err != nil {
				return err
			}
			stateDir := ""
			if dir.Value != "" {
				if stateDir, err = filepath.Abs(dir.Value); err != nil {
					return err
				}
			}
			cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			raw, err := call(cctx, stateDir, agent.OpLocalAccess, nil)
			var pe *proto.Error
			switch {
			case errors.Is(err, client.ErrWorkerNotRunning):
				return errors.New("no Worker is running for this user; start it with: minion worker start")
			case errors.As(err, &pe) && pe.Code == proto.CodeUnsupportedOp:
				return errors.New("the running Worker keeps no log of access maps (it is older than this command)")
			case err != nil:
				return fmt.Errorf("the Worker did not answer: %w", err)
			}
			var reply agent.AccessReply
			if err := json.Unmarshal(raw, &reply); err != nil {
				return fmt.Errorf("the Worker sent a log that cannot be read: %w", err)
			}
			if dir.Source != config.SourceDefault && reply.StateDir != "" && !sameDir(reply.StateDir, stateDir) {
				// Without an explicit state directory the running Worker's
				// own log is the one that is meant.
				return fmt.Errorf("the running Worker uses the state directory %s, not %s", reply.StateDir, stateDir)
			}
			if reply.LogError != "" {
				return fmt.Errorf("the Worker cannot read its log of access maps: %s", reply.LogError)
			}
			rows := reply.Log
			if len(rows) >= agent.AccessLogRows && reply.StateDir != "" {
				// The answer holds the newest rows only: every row the
				// Worker keeps is read from its state, read only.
				if all, err := readAccessLog(ctx, reply.StateDir); err == nil && len(all) > len(rows) {
					rows = all
				}
			}
			return writeAccessLog(cmd.OutOrStdout(), rows)
		},
	}
	addNamedSettingFlags(logCmd, config.Default, config.KeyStateDir)
	access.AddCommand(logCmd)
	return access
}

// readAccessLog reads every row of the policy log kept in the Worker state
// stateDir, newest first, without changing it.
func readAccessLog(ctx context.Context, stateDir string) ([]agent.AccessLogEntry, error) {
	st, err := store.OpenReadOnlyContext(ctx, stateDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = st.Close() }()
	rows, err := st.ListPolicyLog(ctx, 0)
	if err != nil {
		return nil, err
	}
	return agent.AccessLogEntries(rows), nil
}

// writeAccessLog prints the rows of the policy log for a person: a line with
// the time, the verdict and the serial, the summary, and the hash, signature
// and certificate serial when the row has them.
func writeAccessLog(w io.Writer, rows []agent.AccessLogEntry) error {
	if len(rows) == 0 {
		return writef(w, "No access map has been logged on this Worker yet.\n")
	}
	var b strings.Builder
	for _, r := range rows {
		head := r.At.Time().Format(time.RFC3339) + "  " + r.Verdict
		if r.Serial != 0 {
			head += fmt.Sprintf("  serial %d", r.Serial)
		}
		fmt.Fprintf(&b, "%s\n", proto.SafeText(head, 200))
		// The summary holds labels of the Hub: one line, no control characters.
		fmt.Fprintf(&b, "  %s\n", proto.SafeText(r.Summary, 1100))
		if r.MapSHA256 != "" || len(r.Sig) > 0 {
			sha, sig := "none", "none"
			if r.MapSHA256 != "" {
				sha = proto.SafeText(r.MapSHA256, 80)
			}
			if len(r.Sig) > 0 {
				sig = identity.EncodeB64(r.Sig)
			}
			fmt.Fprintf(&b, "  map sha256 %s, Hub signature %s, certificate serial %d\n", sha, sig, r.CertSerial)
		}
	}
	if len(rows) == agent.AccessLogRows {
		fmt.Fprintf(&b, "Showing the newest %d rows; the Worker keeps the newest %d.\n", agent.AccessLogRows, store.PolicyLogCap)
	}
	_, err := io.WriteString(w, b.String())
	return err
}
