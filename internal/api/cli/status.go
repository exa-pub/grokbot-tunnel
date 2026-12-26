package cli

import "github.com/spf13/cobra"

func newStatusCommand(a App) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the account, the connection and the local MCP servers",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.Status(cmd.Context(), cmd.OutOrStdout())
		},
	}
}
