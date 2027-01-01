package scenarios

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Servers of desktop MCP operations that cannot start: a command that does
// not exist and a local port nothing listens on, each given 1 s.
const (
	mcpStdio = `{"command":"/nonexistent/mcp-server","args":["-y","s"],"env":{"A":"1"},` +
		`"cwd":"/nonexistent","startupTimeoutSec":1}`
	mcpHTTP = `{"transport":"http","url":"http://localhost:9/mcp","httpMode":"sse",` +
		`"headers":{"Authorization":"Bearer x"},"startupTimeoutSec":1}`
)

// mcpFingerprint is what the fingerprint of a configuration looks like.
var mcpFingerprint = `"` + strings.Repeat("0a", 32) + `"`

// McpOpsParsed are desktop MCP operations (op_json) the 1.14 desktop parses;
// McpOpsUnparsed are ones it answers as frames it does not understand. The
// unit tests of internal/pkg/frames use the same lists.
var (
	McpOpsParsed = []string{
		`{"kind":"load_and_list","servers":{"a":` + mcpStdio + `,"b":` + mcpHTTP + `},` +
			`"serverIdentifiers":["a","b"],"reconcile":true}`,
		`{"kind":"load_and_list","servers":{},"serverIdentifiers":[]}`,
		`{"kind":"call_tool","serverIdentifier":"a","server":` + mcpStdio +
			`,"toolName":"t","args":{"x":[1,{"y":null}]},"toolCallId":"c"}`,
		`{"kind":"call_tool","serverIdentifier":"a","server":` + server(mcpStdio, "transport", `"stdio"`) + `,"toolName":"t","args":{}}`,
		readResource(mcpHTTP),
		`{"kind":"read_resource","serverIdentifier":"a","server":` + server(mcpHTTP, "url", `" https://127.0.0.1:9/x "`) +
			`,"uri":"u","extra":1}`,
		readResource(server(mcpHTTP, "url", `"http://[::1]:9/"`)),
		readResource(server(mcpHTTP, "url", `"HTTP://LocalHost:9/"`)),
		readResource(server(mcpStdio, "unknown", `true`)),
		// Since 1.14.
		`{"kind":"load_and_list","servers":{},"serverIdentifiers":[],"cachedOnly":true,"toolCallId":"c","configFingerprints":{"a":` +
			mcpFingerprint + `}}`,
		`{"kind":"call_tool","serverIdentifier":"a","configFingerprint":` + mcpFingerprint + `,"toolName":"t","args":{}}`,
		`{"kind":"read_resource","serverIdentifier":"a","configFingerprint":` + mcpFingerprint + `,"uri":"u","toolCallId":""}`,
		readResource(server(mcpHTTP, "headerSecretKeys", `["Authorization"]`)),
		// Since 1.17.
		`{"kind":"load_and_list","servers":{},"serverIdentifiers":[],"perServerSoftBudgetMs":1,"allowCachedFallback":false}`,
		`{"kind":"load_and_list","servers":{},"serverIdentifiers":[],"perServerSoftBudgetMs":6e4,"allowCachedFallback":true}`,
	}
	McpOpsUnparsed = []string{
		readResource(server(mcpHTTP, "url", `"http://example.com/"`)),
		readResource(server(mcpHTTP, "url", `"http://user@localhost:9/"`)),
		readResource(server(mcpHTTP, "url", `"ftp://localhost/"`)),
		readResource(server(mcpHTTP, "httpMode", `"ws"`)),
		readResource(server(mcpStdio, "transport", `"tcp"`)),
		readResource(server(mcpStdio, "command", `""`)),
		readResource(server(mcpStdio, "cwd", `null`)),
		readResource(server(mcpStdio, "startupTimeoutSec", `0`)),
		readResource(server(mcpStdio, "startupTimeoutSec", `121`)),
		readResource(server(mcpStdio, "args", list(129, func(int) string { return `"a"` }))),
		readResource(server(mcpStdio, "env", record(129))),
		readResource(server(mcpHTTP, "headers", record(65))),
		`{"kind":"read_resource","serverIdentifier":"","server":` + mcpStdio + `,"uri":"u"}`,
		`{"kind":"read_resource","serverIdentifier":"a","server":` + mcpStdio + `,"uri":""}`,
		`{"kind":"read_resource","serverIdentifier":"` + strings.Repeat("a", 256) + `","server":` + mcpStdio + `,"uri":"u"}`,
		`{"kind":"call_tool","serverIdentifier":"a","server":` + mcpStdio + `,"toolName":"t"}`,
		`{"kind":"call_tool","serverIdentifier":"a","server":` + mcpStdio + `,"toolName":"t","args":[]}`,
		`{"kind":"call_tool","serverIdentifier":"a","server":` + mcpStdio +
			`,"toolName":"t","args":{},"toolCallId":"` + strings.Repeat("c", 256) + `"}`,
		`{"kind":"load_and_list","servers":` + servers(17) + `,"serverIdentifiers":[]}`,
		`{"kind":"load_and_list","servers":{"":` + mcpStdio + `},"serverIdentifiers":[]}`,
		`{"kind":"load_and_list","servers":{"a":` + mcpStdio + `},"serverIdentifiers":` + list(17, func(int) string { return `"a"` }) + `}`,
		`{"kind":"load_and_list","servers":{"a":` + mcpStdio + `},"serverIdentifiers":["a"],"reconcile":"yes"}`,
		`{"kind":"load_and_list","servers":{"a":` + mcpStdio + `}}`,
		`{"kind":"load_and_list","servers":{},"serverIdentifiers":[],"cachedOnly":1}`,
		`{"kind":"load_and_list","servers":{},"serverIdentifiers":[],"toolCallId":null}`,
		`{"kind":"load_and_list","servers":{},"serverIdentifiers":[],"configFingerprints":{"a":"0a"}}`,
		`{"kind":"load_and_list","servers":{},"serverIdentifiers":[],"perServerSoftBudgetMs":0}`,
		`{"kind":"load_and_list","servers":{},"serverIdentifiers":[],"perServerSoftBudgetMs":1.5}`,
		`{"kind":"load_and_list","servers":{},"serverIdentifiers":[],"perServerSoftBudgetMs":60001}`,
		`{"kind":"load_and_list","servers":{},"serverIdentifiers":[],"perServerSoftBudgetMs":null}`,
		`{"kind":"load_and_list","servers":{},"serverIdentifiers":[],"allowCachedFallback":1}`,
		`{"kind":"call_tool","serverIdentifier":"a","server":` + mcpStdio + `,"configFingerprint":` +
			mcpFingerprint + `,"toolName":"t","args":{}}`,
		`{"kind":"call_tool","serverIdentifier":"a","server":null,"configFingerprint":` + mcpFingerprint + `,"toolName":"t","args":{}}`,
		`{"kind":"read_resource","serverIdentifier":"a","configFingerprint":"` + strings.Repeat("0A", 32) + `","uri":"u"}`,
		readResource(server(mcpHTTP, "headerSecretKeys", list(65, func(int) string { return `"a"` }))),
		readResource(server(mcpStdio, "envSecretKeys", `[""]`)),
		readResource(server(mcpStdio, "sandboxPolicy", `{"mode":"some"}`)),
		readResource(server(mcpStdio, "sandboxPolicy", `{"mode":"allowlist","allow":[1]}`)),
		`{"kind":"list"}`, `{}`, `[]`, `null`, `"load_and_list"`, ``, `{`, `not json`,
	}
)

func readResource(server string) string {
	return `{"kind":"read_resource","serverIdentifier":"a","server":` + server + `,"uri":"u"}`
}

// server returns the server s with field set to the JSON value.
func server(s, field, value string) string {
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		panic(err)
	}
	m[field] = json.RawMessage(value)
	b, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func list(n int, item func(int) string) string {
	items := make([]string, n)
	for i := range items {
		items[i] = item(i)
	}
	return "[" + strings.Join(items, ",") + "]"
}

// record is an object of n strings.
func record(n int) string {
	items := make([]string, n)
	for i := range items {
		items[i] = fmt.Sprintf(`"K%d":"v"`, i)
	}
	return "{" + strings.Join(items, ",") + "}"
}

// servers is an object of n servers.
func servers(n int) string {
	items := make([]string, n)
	for i := range items {
		items[i] = fmt.Sprintf(`"s%d":%s`, i, mcpStdio)
	}
	return "{" + strings.Join(items, ",") + "}"
}
