// Package mcpfixture is a small MCP server for tests. A test binary that
// calls Main first in its TestMain serves as a stdio server when it is
// started with Env.
package mcpfixture

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Env names the mode of a stdio server: "serve", "fail" (exits with a
// message on stderr), "hang" (never answers), "hang-if" (the same
// once the file FIXTURE_HANG exists, else serves) or "child" (serves and leaves a
// child process that outlives its parent's exit).
const Env = "GROKBOT_TEST_MCP"

// Main runs the stdio server and exits if the process is meant to be one.
func Main() {
	mode := os.Getenv(Env)
	if mode == "" {
		return
	}
	if _, err := os.Stat(os.Getenv("FIXTURE_HANG")); mode == "hang-if" && err == nil { //nolint:gosec // own file
		mode = "hang"
	}
	switch mode {
	case "fail":
		fmt.Fprintln(os.Stderr, "fixture: cannot start with", os.Getenv("FIXTURE_TOKEN"))
		os.Exit(3)
	case "hang":
		for { // select {} is a deadlock without cgo, which the runtime ends
			time.Sleep(time.Hour)
		}
	case "child":
		child := exec.CommandContext(context.Background(), "sleep", "60")
		child.Stderr = os.Stderr // holds the pipe open
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		pid := fmt.Append(nil, child.Process.Pid)
		if err := os.WriteFile(os.Getenv("FIXTURE_CHILD"), pid, 0o600); err != nil { //nolint:gosec // own file
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if err := New().Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

type input struct {
	Text string `json:"text,omitempty"`
}

// New returns a server with the tools echo, env, pid, fail, image, huge,
// block, crash, structured and grow (adds the tool "grown"), and the resources
// memo://note and memo://token.
func New() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}
	text := func(name string, answer func(string) string) {
		mcp.AddTool(s, &mcp.Tool{Name: name, Description: "The tool " + name, Annotations: readOnly},
			func(_ context.Context, _ *mcp.CallToolRequest, in input) (*mcp.CallToolResult, any, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: answer(in.Text)}}}, nil, nil
			})
	}
	text("echo", func(s string) string { return "echo: " + s })
	text("env", os.Getenv)
	text("pid", func(string) string { return fmt.Sprint(os.Getpid()) })
	text("huge", func(string) string { return strings.Repeat("x", 8<<20) })
	text("crash", func(string) string {
		os.Exit(4)
		return ""
	})
	text("grow", func(string) string {
		text("grown", func(string) string { return "" })
		return "grown"
	})
	mcp.AddTool(s, &mcp.Tool{Name: "fail"}, func(context.Context, *mcp.CallToolRequest, input) (*mcp.CallToolResult, any, error) {
		return nil, nil, errors.New("the tool failed")
	})
	mcp.AddTool(s, &mcp.Tool{Name: "image"}, func(context.Context, *mcp.CallToolRequest, input) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.ImageContent{Data: []byte("png"), MIMEType: "image/png"}}}, nil, nil
	})
	mcp.AddTool(s, &mcp.Tool{Name: "block"}, func(ctx context.Context, _ *mcp.CallToolRequest, _ input) (*mcp.CallToolResult, any, error) {
		select {
		case <-ctx.Done():
		case <-time.After(time.Minute):
		}
		return nil, nil, ctx.Err()
	})
	mcp.AddTool(s, &mcp.Tool{Name: "structured"},
		func(_ context.Context, _ *mcp.CallToolRequest, in input) (*mcp.CallToolResult, map[string][]string, error) {
			return nil, map[string][]string{"values": {"plain", os.Getenv(in.Text)}}, nil
		})
	s.AddResource(&mcp.Resource{URI: "memo://token", Name: "token"},
		func(_ context.Context, r *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			token := &mcp.ResourceContents{URI: r.Params.URI, Text: "token=" + os.Getenv("FIXTURE_TOKEN")}
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{token}}, nil
		})
	s.AddResource(&mcp.Resource{URI: "memo://note", Name: "note"},
		func(_ context.Context, r *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{
				{URI: r.Params.URI, MIMEType: "text/plain", Text: "a note"},
				{URI: r.Params.URI, MIMEType: "application/octet-stream", Blob: []byte{1, 2, 3}},
			}}, nil
		})
	return s
}
