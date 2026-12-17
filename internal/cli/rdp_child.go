package cli

import (
	"github.com/patrick-1984/ai-minion/internal/desktop"
	"github.com/spf13/cobra"
)

func init() {
	Register(func(root *cobra.Command) {
		root.AddCommand(&cobra.Command{
			Use: desktop.WorkerCommand, Hidden: true, Args: noArgsRedacted,
			Short: "Serve one private desktop connection on inherited pipes.",
			Run: func(cmd *cobra.Command, _ []string) {
				desktop.ServeChild(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout())
			},
		})
	})
}
