package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
)

// McpOptions name a local MCP server.
type McpOptions struct {
	Name          string
	ClientVersion string
}

// McpAddOptions configure App.AddMcp.
type McpAddOptions struct {
	Server        entity.Connector
	ClientVersion string
}

func newMcpCommand(a App, clientVersion *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Manage the MCP servers of this computer that Grok Bot can use",
		Long: `Manages the MCP servers that run on this computer and whose tools Grok Bot
can use through the tunnel. They are kept in ~/.grok/bot-tunnel/mcp.json;
a running tunnel notices every change by itself.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return fmt.Errorf("missing command\n\n%s", cmd.UsageString())
		},
	}
	cmd.AddCommand(
		newMcpAddCommand(a, clientVersion),
		&cobra.Command{
			Use: "list", Short: "List the MCP servers and what they are doing", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error { return a.ListMcp(cmd.Context(), cmd.OutOrStdout()) },
		},
		&cobra.Command{
			Use: "get <name>", Short: "Show one MCP server", Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return a.GetMcp(cmd.Context(), McpOptions{Name: args[0], ClientVersion: *clientVersion}, cmd.OutOrStdout())
			},
		},
		&cobra.Command{
			Use: "remove <name>", Short: "Remove an MCP server", Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return a.RemoveMcp(cmd.Context(), McpOptions{Name: args[0], ClientVersion: *clientVersion}, cmd.OutOrStdout())
			},
		},
	)
	return cmd
}

func newMcpAddCommand(a App, clientVersion *string) *cobra.Command {
	var transport string
	var env, headers []string
	cmd := &cobra.Command{
		Use:   "add <name> [flags] -- <command> [args...]",
		Short: "Add an MCP server",
		Long: `Adds an MCP server that the tunnel starts with a command, or one that already
listens on this computer. Adding it allows the tunnel to run the command.

A remote server does not need the tunnel: add it in Grok Bot itself.`,
		Example: `  grokbot-tunnel mcp add files -- npx -y @modelcontextprotocol/server-filesystem ~/docs
  grokbot-tunnel mcp add github -e GITHUB_TOKEN -- github-mcp-server stdio
  grokbot-tunnel mcp add --transport http notes http://localhost:3000/mcp --header "Authorization: Bearer TOKEN"`,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) < 2 {
				return errors.New("give a name and a command or URL, e.g. grokbot-tunnel mcp add files -- npx -y some-server")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			server, err := mcpServer(transport, env, headers, args)
			if err != nil {
				return err
			}
			return a.AddMcp(cmd.Context(), McpAddOptions{Server: server, ClientVersion: *clientVersion}, cmd.OutOrStdout())
		},
	}
	f := cmd.Flags()
	f.StringVarP(&transport, "transport", "t", "", "stdio, http or sse (default: http for a URL, else stdio)")
	f.StringArrayVarP(&env, "env", "e", nil, "KEY=value for the command; KEY alone takes the value from this shell (repeatable)")
	f.StringArrayVarP(&headers, "header", "H", nil, "\"Name: value\" sent to the URL (repeatable)")
	return cmd
}

// mcpServer builds the server of an add command.
func mcpServer(transport string, env, headers, args []string) (entity.Connector, error) {
	name, target, rest := args[0], args[1], args[2:]
	if transport == "" {
		transport = entity.TransportStdio
		if len(rest) == 0 && (strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://")) {
			transport = entity.TransportHTTP
		}
	}
	c := entity.Connector{Name: name, Transport: transport}
	var err error
	if transport == entity.TransportStdio {
		if len(headers) > 0 {
			return c, errors.New("--header is for a server with a URL")
		}
		c.Command, c.Args = target, rest
		c.Env, err = parseEnv(env)
	} else {
		if len(env) > 0 {
			return c, errors.New("--env is for a server with a command")
		}
		if len(rest) > 0 {
			return c, fmt.Errorf("unexpected argument %q after the URL", rest[0])
		}
		c.URL = target
		c.Headers, err = parseHeaders(headers)
	}
	if err != nil {
		return c, err
	}
	return c, c.Validate()
}

func parseEnv(list []string) (map[string]string, error) {
	out := map[string]string{}
	for _, kv := range list {
		key, value, ok := strings.Cut(kv, "=")
		if !ok {
			if value, ok = os.LookupEnv(key); !ok {
				return nil, fmt.Errorf("--env %s: the variable is not set in this shell; use %s=value", key, key)
			}
		}
		out[key] = value
	}
	return out, nil
}

func parseHeaders(list []string) (map[string]string, error) {
	out := map[string]string{}
	for _, h := range list {
		key, value, ok := strings.Cut(h, ":")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !ok || key == "" || strings.ContainsAny(key, " \t") || strings.ContainsAny(value, "\r\n") {
			return nil, errors.New("--header must be \"Name: value\"") // h could hold a secret
		}
		out[key] = value
	}
	return out, nil
}
