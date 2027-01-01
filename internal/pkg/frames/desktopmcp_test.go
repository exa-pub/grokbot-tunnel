package frames_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	aiserverv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1"
	"github.com/exa-pub/grokbot-tunnel/internal/pkg/frames"
	"github.com/exa-pub/grokbot-tunnel/tests/compare/scenarios"
)

func desktopMcpOp(opJSON string) *request {
	return &request{RequestId: "d", Frame: &aiserverv1.GrokBotUserComputerRequestFrame_DesktopMcpOp{
		DesktopMcpOp: &aiserverv1.GrokBotUserComputerDesktopMcpOp{OpJson: opJSON},
	}}
}

// A desktop MCP operation is one the desktop parses exactly when its daemon
// does: the lists are those of the scenarios dispatch/desktop-mcp and
// dispatch/desktop-mcp-parsed, which compare it with the desktop's (zTe).
// Anything else is a frame it does not understand.
func TestDesktopMcpOps(t *testing.T) {
	for _, op := range scenarios.McpOpsParsed {
		assert.False(t, frames.Unrecognized(desktopMcpOp(op)), "%.200s", op)
	}
	for _, op := range scenarios.McpOpsUnparsed {
		assert.True(t, frames.Unrecognized(desktopMcpOp(op)), "%.200s", op)
	}
}

// A desktop MCP operation is answered with a result in the desktop's JSON:
// its kind and the error, nothing escaped that JSON.stringify keeps.
func TestRejectDesktopMcpOp(t *testing.T) {
	var got []*response
	sink := func(f *response) error { got = append(got, f); return nil }
	require.NoError(t, frames.Reject(desktopMcpOp(`{}`), frames.ErrNoDesktopMcpHost, sink))
	require.NoError(t, frames.CanceledBeforeStart(desktopMcpOp(`{}`), sink))
	require.Len(t, got, 2)
	// The text itself, not only its JSON value: the desktop escapes nothing.
	//nolint:testifylint // exact text
	assert.Equal(t, `{"kind":"error","error":"Desktop MCP host is not available on this computer."}`, got[0].GetDesktopMcpResult().GetResultJson())
	//nolint:testifylint,misspell // exact text; desktop text
	assert.Equal(t, `{"kind":"error","error":"Cancelled before it started on the user's computer."}`, got[1].GetDesktopMcpResult().GetResultJson())
	assert.True(t, frames.Final(got[0]))
	assert.True(t, frames.Closes(got[0]))
}

// ParseDesktopMcpOp accepts what the desktop parses and keeps the names and
// arguments, but not the configuration Grok Bot sent along.
func TestParseDesktopMcpOp(t *testing.T) {
	for _, op := range scenarios.McpOpsUnparsed {
		_, ok := frames.ParseDesktopMcpOp(op)
		assert.False(t, ok, "%.200s", op)
	}
	op, ok := frames.ParseDesktopMcpOp(`{"kind":"load_and_list","servers":{"user-a":{"command":"x"}},"serverIdentifiers":["user-a"],"cachedOnly":true}`)
	require.True(t, ok)
	assert.Equal(t, frames.DesktopMcpOp{Kind: frames.McpLoadAndList, Servers: []string{"user-a"}, CachedOnly: true}, op)
	op, ok = frames.ParseDesktopMcpOp(`{"kind":"load_and_list","servers":{"b":{"command":"x"},"a":{"command":"x"}},"serverIdentifiers":[],` +
		`"perServerSoftBudgetMs":5e3,"allowCachedFallback":true}`)
	require.True(t, ok)
	assert.Equal(t, frames.DesktopMcpOp{
		Kind: frames.McpLoadAndList, Servers: []string{"a", "b"}, SoftBudgetMs: 5000, CachedFallback: true,
	}, op, "without identifiers, all servers")
	op, ok = frames.ParseDesktopMcpOp(
		`{"kind":"call_tool","serverIdentifier":"user-a","server":{"command":"x"},"toolName":"t","args":{"n":12345678901234567890}}`)
	require.True(t, ok)
	assert.Equal(t, "user-a", op.Server)
	assert.Equal(t, "t", op.Tool)
	assert.Equal(t, `{"n":12345678901234567890}`, string(op.Args), "a large number must not lose digits") //nolint:testifylint // exact text
}

// A result is encoded like JSON.stringify does.
func TestDesktopMcpResult(t *testing.T) {
	f := frames.DesktopMcpResult("d", map[string]string{"text": "<a&b>\u2028"})
	assert.Equal(t, "d", f.GetRequestId())
	assert.Equal(t, "{\"text\":\"<a&b>\u2028\"}", f.GetDesktopMcpResult().GetResultJson()) //nolint:testifylint // exact text
	assert.True(t, frames.Final(f))
}
