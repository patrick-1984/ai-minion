//go:build linux && !android

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
)

func init() {
	Register(func(root *cobra.Command) {
		workerCommand(root).AddCommand(newWorkerCodexMonitorCmd(client.Local()))
	})
}

func newWorkerCodexMonitorCmd(backend client.Backend) *cobra.Command {
	return &cobra.Command{
		Use:   "codex-monitor",
		Short: "Open a dedicated Codex subscription monitor in this tmux pane",
		Long:  "Open a dedicated Codex subscription monitor in this tmux pane. The Worker uses this process's HOME and CODEX_HOME. Press Ctrl-C to return to the shell.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer cancel()
			_, err := backend.Stream(ctx, agent.OpLocalCodexMonitor, nil, func(raw json.RawMessage) error {
				var state struct{ Status string }
				if json.Unmarshal(raw, &state) == nil && state.Status == "ready" {
					_, err := fmt.Fprintln(cmd.OutOrStdout(), "Dedicated Codex subscription monitor. Press Ctrl-C to return to the shell.")
					return err
				}
				return nil
			})
			if errors.Is(err, context.Canceled) && ctx.Err() != nil {
				return nil
			}
			return err
		},
	}
}
