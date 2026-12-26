package cli

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
)

func TestMcpAdd(t *testing.T) {
	t.Setenv("FROM_SHELL", "shell value")
	for name, tc := range map[string]struct {
		args []string
		want entity.Connector
	}{
		"command with its own flags": {
			[]string{"files", "-e", "A=b=c", "--env", "FROM_SHELL", "--", "npx", "-y", "server", "--env", "x"},
			entity.Connector{
				Name: "files", Transport: "stdio", Command: "npx", Args: []string{"-y", "server", "--env", "x"},
				Env: map[string]string{"A": "b=c", "FROM_SHELL": "shell value"},
			},
		},
		"URL": {
			[]string{"notes", "http://localhost:3000/mcp", "-H", "Authorization: Bearer a:b"},
			entity.Connector{
				Name: "notes", Transport: "http", URL: "http://localhost:3000/mcp",
				Headers: map[string]string{"Authorization": "Bearer a:b"},
			},
		},
		"SSE": {
			[]string{"--transport", "sse", "notes", "http://127.0.0.1:3000/sse"},
			entity.Connector{Name: "notes", Transport: "sse", URL: "http://127.0.0.1:3000/sse", Headers: map[string]string{}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := &recorder{}
			require.NoError(t, Execute(context.Background(), append([]string{"mcp", "add"}, tc.args...), r))
			assert.Equal(t, tc.want, r.added.Server)
			assert.NotEmpty(t, r.added.ClientVersion)
		})
	}
}

// What cannot work is refused before anything is saved or sent.
func TestMcpAddRefused(t *testing.T) {
	for want, args := range map[string][]string{
		"give a name and a command":        {"files"},
		"--header is for a server with a":  {"files", "-H", "A: b", "--", "server"},
		"--env is for a server with a":     {"notes", "-e", "A=b", "http://localhost/mcp"},
		"unexpected argument \"x\"":        {"notes", "-t", "http", "http://localhost/mcp", "x"},
		"NOT_SET: the variable is not set": {"files", "-e", "NOT_SET", "--", "server"},
		"--header must be":                 {"notes", "http://localhost/mcp", "-H", "secret-without-a-name"},
		"is not this computer":             {"notes", "https://example.com/mcp"},
		"unknown transport":                {"notes", "-t", "ws", "ws://localhost/mcp"},
		"does not accept slashes":          {"a/b", "--", "server"},
	} {
		r := &recorder{}
		err := Execute(context.Background(), append([]string{"mcp", "add"}, args...), r)
		require.ErrorContains(t, err, want)
		assert.NotContains(t, err.Error(), "secret-without")
		assert.Empty(t, r.calls)
	}
}

func TestMcpAndStatusCommands(t *testing.T) {
	r := &recorder{}
	for _, args := range [][]string{{"mcp", "list"}, {"mcp", "get", "a"}, {"mcp", "remove", "a"}, {"status"}} {
		require.NoError(t, Execute(context.Background(), args, r))
	}
	assert.Equal(t, []string{"list", "get a", "remove a", "status"}, r.calls)
	require.Error(t, Execute(context.Background(), []string{"mcp"}, r))
	require.Error(t, Execute(context.Background(), []string{"mcp", "remove"}, r))
}
