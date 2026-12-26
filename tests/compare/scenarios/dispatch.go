package scenarios

import (
	"fmt"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/agent/v1"
	aiserverv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1"
	. "github.com/exa-pub/grokbot-tunnel/tests/compare/scenario" //nolint:revive,staticcheck // scenarios read as a list of steps
)

// execs is a scenario of exec requests given as JSON, each a request of its
// own.
func execs(id, about string, messages ...string) Scenario {
	s := Scenario{ID: id, About: about}
	for i, m := range messages {
		s.Steps = append(s.Steps, Do(ExecJSON("r"+string(rune('1'+i)), m)))
	}
	return s
}

func frame(id string, f *aiserverv1.GrokBotUserComputerRequestFrame) Frame {
	f.RequestId = id
	return f
}

func messagesOp(id, opJSON string) Frame {
	return frame(id, &aiserverv1.GrokBotUserComputerRequestFrame{Frame: &aiserverv1.GrokBotUserComputerRequestFrame_MessagesOp{
		MessagesOp: &aiserverv1.GrokBotUserComputerMessagesOp{OpJson: opJSON},
	}})
}

// desktopMcpOps is a request for each operation, with IDs prefix1, prefix2, ….
func desktopMcpOps(prefix string, ops []string) []Step {
	steps := make([]Step, len(ops))
	for i, op := range ops {
		steps[i] = Do(desktopMcpOp(fmt.Sprintf("%s%d", prefix, i+1), op))
	}
	return steps
}

func desktopMcpOp(id, opJSON string) Frame {
	return frame(id, &aiserverv1.GrokBotUserComputerRequestFrame{Frame: &aiserverv1.GrokBotUserComputerRequestFrame_DesktopMcpOp{
		DesktopMcpOp: &aiserverv1.GrokBotUserComputerDesktopMcpOp{OpJson: opJSON, AuthorizedByStanding: true},
	}})
}

// unknownFrame is a frame of a kind this version of the protocol does not
// have: field 99 of the oneof's message.
func unknownFrame(id string) Frame {
	f := &aiserverv1.GrokBotUserComputerRequestFrame{RequestId: id}
	f.ProtoReflect().SetUnknown(protowire.AppendBytes(protowire.AppendTag(nil, 99, protowire.BytesType), []byte("x")))
	return f
}

var dispatch = []Scenario{
	execs("dispatch/unsupported", "exec messages the computer has no handler for",
		`{"id":1,"grepArgs":{"pattern":"x"}}`, `{"id":1,"writeArgs":{"path":"a.txt","fileText":"x"}}`,
		`{"id":1,"deleteArgs":{"path":"a.txt"}}`,
		`{"id":1}`, `{}`),
	execs("dispatch/invalid", "exec messages that are not valid",
		`{`, ``, `[]`, `"text"`, `{"id":"x","shellStreamArgs":{"command":"echo a"}}`, `{"id":1,"shellStreamArgs":"echo a"}`,
		`{"id":1,"shellStreamArgs":{"command":5}}`, `{"id":1,"readArgs":{"path":"a","limit":-1}}`),
	execs("dispatch/unknown-fields", "fields and enum values this version does not know",
		`{"id":1,"futureField":true,"shellStreamArgs":{"command":"echo a","futureArg":{"x":1}}}`,
		`{"id":1,"shellStreamArgs":{"command":"echo b","timeoutBehavior":"TIMEOUT_BEHAVIOR_FUTURE"}}`,
		`{"id":1,"shellStreamArgs":{"command":"echo c","timeoutBehavior":7}}`,
		`{"id":1,"shell_stream_args":{"command":"echo d"}}`),
	execs("dispatch/ids", "the IDs of an exec message come back in its answers",
		`{"id":900,"execId":"exec-abc","shellStreamArgs":{"command":"echo a"}}`,
		`{"id":0,"shellStreamArgs":{"command":"echo b"}}`,
		`{"id":4294967295,"execId":"","readArgs":{"path":"missing"}}`,
		`{"execId":"only-exec-id","lsArgs":{"path":"missing"}}`),
	{
		ID: "dispatch/other-frames", About: "frames a Linux computer does not serve",
		Steps: []Step{
			Do(frame("r1", &aiserverv1.GrokBotUserComputerRequestFrame{Frame: &aiserverv1.GrokBotUserComputerRequestFrame_MessagesOp{
				MessagesOp: &aiserverv1.GrokBotUserComputerMessagesOp{OpJson: `{"op":"list"}`},
			}})),
			Do(frame("r2", &aiserverv1.GrokBotUserComputerRequestFrame{Frame: &aiserverv1.GrokBotUserComputerRequestFrame_LocalTool{
				LocalTool: &aiserverv1.GrokBotUserComputerLocalToolCall{ToolId: "computer_use", InputJson: `{}`},
			}})),
			Do(frame("r3", &aiserverv1.GrokBotUserComputerRequestFrame{Frame: &aiserverv1.GrokBotUserComputerRequestFrame_PutFileToUrl{
				PutFileToUrl: &aiserverv1.GrokBotUserComputerPutFileToUrl{Path: "a.txt", Url: "http://127.0.0.1:9/put"},
			}})),
			Do(frame("r4", &aiserverv1.GrokBotUserComputerRequestFrame{Frame: &aiserverv1.GrokBotUserComputerRequestFrame_GetFileFromUrl{
				GetFileFromUrl: &aiserverv1.GrokBotUserComputerGetFileFromUrl{Path: "b.txt", Url: "http://127.0.0.1:9/get", SizeBytes: 1},
			}})),
			// Operations the desktop can parse: a Linux computer has no
			// Messages to run them on.
			Do(messagesOp("r5", `{"kind":"check-permissions"}`)),
			Do(messagesOp("r6", `{"kind":"find-chats","limit":1}`)),
			Do(messagesOp("r7", `{"kind":"send","text":"hi","to":"+10000000000"}`)),
			Do(frame("r8", &aiserverv1.GrokBotUserComputerRequestFrame{Frame: &aiserverv1.GrokBotUserComputerRequestFrame_LocalTool{
				LocalTool: &aiserverv1.GrokBotUserComputerLocalToolCall{ToolId: "", InputJson: `not json`},
			}})),
		},
		Files: []File{Text("a.txt", "x")},
		Watch: []string{"b.txt"},
	},
	{
		// Since 1.9: operations on local MCP connectors that the desktop does
		// not parse, answered alike as frames it does not understand.
		ID: "dispatch/desktop-mcp", About: "desktop MCP operations that do not parse",
		Steps: desktopMcpOps("u", McpOpsUnparsed),
	},
	{
		// Operations the desktop parses and runs on its desktop MCP host;
		// grokbot-tunnel ignores the servers sent along (known-diffs.json). The servers cannot start.
		ID: "dispatch/desktop-mcp-parsed", About: "desktop MCP operations that parse",
		Steps: desktopMcpOps("p", McpOpsParsed),
	},
	{
		// A Messages send with an approval and one for a draft card, on a
		// computer whose Messages are off.
		ID: "dispatch/messages-variants", About: "Messages operations with an approval or for a draft card",
		Steps: []Step{
			Do(frame("r1", &aiserverv1.GrokBotUserComputerRequestFrame{Frame: &aiserverv1.GrokBotUserComputerRequestFrame_MessagesOp{
				MessagesOp: &aiserverv1.GrokBotUserComputerMessagesOp{
					OpJson: `{"kind":"send","text":"hi","to":"+10000000000"}`, ApprovalId: proto.String("approval-1"),
				},
			}})),
			Do(frame("r2", &aiserverv1.GrokBotUserComputerRequestFrame{Frame: &aiserverv1.GrokBotUserComputerRequestFrame_MessagesOp{
				MessagesOp: &aiserverv1.GrokBotUserComputerMessagesOp{
					OpJson: `{"kind":"send","text":"hi","to":"+10000000000"}`, DraftCard: proto.Bool(true),
				},
			}})),
			Do(frame("r3", &aiserverv1.GrokBotUserComputerRequestFrame{Frame: &aiserverv1.GrokBotUserComputerRequestFrame_MessagesOp{
				MessagesOp: &aiserverv1.GrokBotUserComputerMessagesOp{OpJson: `{"kind":"find-chats"}`, DraftCard: proto.Bool(true)},
			}})),
			// Since 1.15 the server may say so of any approved send.
			Do(frame("r4", &aiserverv1.GrokBotUserComputerRequestFrame{Frame: &aiserverv1.GrokBotUserComputerRequestFrame_MessagesOp{
				MessagesOp: &aiserverv1.GrokBotUserComputerMessagesOp{
					OpJson:     `{"kind":"send","text":"hi","to":"+10000000000"}`,
					ApprovalId: proto.String("approval-1"), AuthorizedByApproval: true,
				},
			}})),
		},
	},
	{
		ID: "dispatch/empty-frames", About: "frames without a request or of an unknown kind",
		Steps: []Step{
			Send(frame("r1", &aiserverv1.GrokBotUserComputerRequestFrame{})),
			Send(unknownFrame("r2")),
			Send(frame("r3", &aiserverv1.GrokBotUserComputerRequestFrame{Frame: &aiserverv1.GrokBotUserComputerRequestFrame_RetireApproval{
				RetireApproval: &aiserverv1.GrokBotUserComputerRetireApproval{ApprovalId: "approval-1"},
			}})),
			Send(Cancel("r-never-sent")),
			Do(Shell("r5", "echo still-alive")),
		},
	},
	{
		ID: "dispatch/duplicate-id", About: "two requests with one request ID",
		Steps: []Step{Do(Shell("r1", "echo first")), Do(Shell("r1", "echo second"))},
	},
	{
		// Since 1.15 the frame also ends shell commands: only those that run
		// for one of its conversations.
		ID: "dispatch/stop-computer-use", Rules: anyExecID, About: "the use of the computer is stopped for a conversation",
		Steps: []Step{
			Send(
				In("c1", Shell("r1", "echo start; sleep 47; echo late")),
				In("c2", Shell("r2", "sleep 4; echo other")),
				Shell("r3", "sleep 4; echo none"),
			),
			Sleep(2 * time.Second),
			Send(StopComputerUse("s1", "c1", "")),
			Await("r1", "r2", "r3"),
			Do(In("c1", Shell("r4", "pgrep -f 'sleep 4[7]' >/dev/null; echo rc=$?"))),
		},
	},
	{
		// A request in the background has been answered: its command runs on.
		ID: "dispatch/stop-computer-use-background", About: "background commands of a conversation the use of the computer is stopped for",
		Steps: []Step{
			Do(In("c1", Background("r1", &agentv1.BackgroundShellSpawnArgs{Command: "sleep 3; echo alive > spawned.txt"}))),
			Do(In("c1", ShellArgs("r2", &agentv1.ShellArgs{
				Command: "sleep 3; echo alive > moved.txt", Timeout: 1000,
				TimeoutBehavior: agentv1.TimeoutBehavior_TIMEOUT_BEHAVIOR_BACKGROUND,
			}))),
			Send(StopComputerUse("s1", "c1")),
			Sleep(4 * time.Second),
			Do(In("c1", Shell("r3", "echo ok"))),
		},
		Watch: []string{"spawned.txt", "moved.txt"},
	},
}
