package cli

import (
	"github.com/spf13/cobra"
)

func newLoginCommand(a App, clientVersion *string) *cobra.Command {
	var opts LoginOptions
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Sign in through the browser",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts.ClientVersion = *clientVersion
			return a.Login(cmd.Context(), opts, cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVar(&opts.NoBrowser, "no-browser", false, "print login URL without opening browser")
	cmd.Flags().StringVar(&opts.TeamID, "team", "", "selected team ID")
	return cmd
}

func newLogoutCommand(a App, clientVersion *string) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Sign out and stop the service",
		Long: `Ends the login of this computer: removes the saved tokens, ends the session
in Grok Bot and stops the service. The service stays installed, and the
computer and its MCP servers stay in Grok Bot, so that a later login continues
with them.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.Logout(cmd.Context(), *clientVersion, cmd.OutOrStdout())
		},
	}
}
