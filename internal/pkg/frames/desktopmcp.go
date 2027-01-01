package frames

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"net/url"
	"slices"
	"strings"
	"unicode/utf16"

	aiserverv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1"
)

// ErrNoDesktopMcpHost answers a desktop MCP operation (local connectors,
// since 1.9) in the desktop's words for a computer without a desktop MCP
// host: an executor that was given none.
//
//nolint:revive,staticcheck // user-facing sentence
var ErrNoDesktopMcpHost = errors.New("Desktop MCP host is not available on this computer.")

// desktopMcpResult is the result of a desktop MCP operation that failed, as
// the desktop serializes it in result_json.
func desktopMcpResult(err error) *aiserverv1.GrokBotUserComputerDesktopMcpResult {
	return &aiserverv1.GrokBotUserComputerDesktopMcpResult{ResultJson: jsonStringify(struct {
		Kind  string `json:"kind"`
		Error string `json:"error"`
	}{"error", err.Error()})}
}

// DesktopMcpResult answers a desktop MCP operation with result, which is
// encoded as JSON.
func DesktopMcpResult(requestID string, result any) *aiserverv1.GrokBotUserComputerResponseFrame {
	return &aiserverv1.GrokBotUserComputerResponseFrame{
		RequestId: requestID,
		Frame: &aiserverv1.GrokBotUserComputerResponseFrame_DesktopMcpResult{
			DesktopMcpResult: &aiserverv1.GrokBotUserComputerDesktopMcpResult{ResultJson: jsonStringify(result)},
		},
	}
}

// Kinds of a DesktopMcpOp.
const (
	McpLoadAndList  = "load_and_list"
	McpCallTool     = "call_tool"
	McpReadResource = "read_resource"
)

// DesktopMcpOp is a parsed desktop MCP operation. The configurations and
// fingerprints of servers it carries are checked but not kept: the tunnel
// runs only the servers of its own configuration, by their names.
type DesktopMcpOp struct {
	Kind string `json:"kind"`
	// Servers of a load_and_list.
	Servers    []string `json:"serverIdentifiers"`
	CachedOnly bool     `json:"cachedOnly"`
	// SoftBudgetMs bounds how long a load_and_list waits for its servers,
	// 0 if it does not (since 1.17). JSON may write the integer as 1e3.
	SoftBudgetMs float64 `json:"perServerSoftBudgetMs"`
	// CachedFallback asks for the tools known from before for a server that
	// does not answer within the budget.
	CachedFallback bool `json:"allowCachedFallback"`
	// Server of the other kinds.
	Server string          `json:"serverIdentifier"`
	Tool   string          `json:"toolName"`
	Args   json.RawMessage `json:"args"`
	URI    string          `json:"uri"`
}

// ParseDesktopMcpOp parses opJSON, reporting whether it is an operation that
// the desktop would run.
func ParseDesktopMcpOp(opJSON string) (DesktopMcpOp, bool) {
	var op DesktopMcpOp
	if !desktopMcpOp(opJSON) || json.Unmarshal([]byte(opJSON), &op) != nil {
		return DesktopMcpOp{}, false
	}
	if op.Kind == McpLoadAndList && len(op.Servers) == 0 {
		// Without identifiers the desktop lists all servers of the operation.
		var all struct {
			Servers map[string]json.RawMessage `json:"servers"`
		}
		if json.Unmarshal([]byte(opJSON), &all) != nil {
			return DesktopMcpOp{}, false
		}
		op.Servers = slices.Sorted(maps.Keys(all.Servers))
	}
	return op, true
}

// jsonStringify encodes v like JavaScript's JSON.stringify: without escaping
// <, > and &, or U+2028 and U+2029.
func jsonStringify(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return ""
	}
	return strings.NewReplacer(`\u2028`, "\u2028", `\u2029`, "\u2029").Replace(strings.TrimSuffix(b.String(), "\n"))
}

// Limits of a desktop MCP operation (Og and the schemas of BSt).
const (
	maxMcpServers  = 16
	maxMcpName     = 255
	maxMcpArgs     = 128
	maxMcpEnv      = 128
	maxMcpHeaders  = 64
	maxMcpKey      = 256
	maxMcpValue    = 16384
	maxMcpCommand  = 1024
	maxMcpArg      = 4096
	maxMcpURL      = 2048
	maxMcpURI      = 4096
	maxMcpTimeoutS = 120
	maxMcpBudgetMs = 60000
	maxMcpHosts    = 256 // a sandbox policy allows
	maxMcpHost     = 512
)

// mcpLocalHosts are the hosts a desktop HTTP connector may use (_gt).
var mcpLocalHosts = map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true, "[::1]": true}

// desktopMcpOp reports whether the desktop parses opJSON as a desktop MCP
// operation (jB): load_and_list, call_tool or read_resource with valid
// servers; since 1.14 the latter two may name their server by the
// fingerprint of its configuration instead. Anything else is a frame it does
// not understand (ErrUnknownFrame).
func desktopMcpOp(opJSON string) bool {
	op, ok := object(json.RawMessage(opJSON))
	if !ok {
		return false
	}
	var kind string
	if json.Unmarshal(op["kind"], &kind) != nil || !optional(op, "toolCallId", isMcpName) {
		return false
	}
	switch kind {
	case McpLoadAndList:
		return loadAndList(op)
	case McpCallTool:
		_, args := object(op["args"])
		return mcpTarget(op) && stringIn(op["toolName"], 1, maxMcpName) && args
	case McpReadResource:
		return mcpTarget(op) && stringIn(op["uri"], 1, maxMcpURI)
	}
	return false
}

// mcpTarget reports whether op names its server, by its configuration or the
// fingerprint of that, not both.
func mcpTarget(op map[string]json.RawMessage) bool {
	if !stringIn(op["serverIdentifier"], 1, maxMcpName) {
		return false
	}
	if fingerprint, ok := op["configFingerprint"]; ok {
		_, server := op["server"]
		return !server && isFingerprint(fingerprint)
	}
	return mcpServer(op["server"])
}

// loadAndList reports whether op is a valid load_and_list operation: at
// most 16 named servers and 16 server identifiers.
func loadAndList(op map[string]json.RawMessage) bool {
	servers, ok := object(op["servers"])
	if !ok || len(servers) > maxMcpServers {
		return false
	}
	for name, s := range servers {
		if !lengthIn(name, 1, maxMcpName) || !mcpServer(s) {
			return false
		}
	}
	return stringArray(op["serverIdentifiers"], maxMcpServers, 1, maxMcpName) && optional(op, "reconcile", isBool) &&
		optional(op, "cachedOnly", isBool) && optional(op, "configFingerprints", fingerprints) &&
		optional(op, "perServerSoftBudgetMs", isBudget) && optional(op, "allowCachedFallback", isBool)
}

// fingerprints reports whether raw is an object of fingerprints by server
// name.
func fingerprints(raw json.RawMessage) bool {
	m, ok := object(raw)
	if !ok {
		return false
	}
	for name, f := range m {
		if !lengthIn(name, 1, maxMcpName) || !isFingerprint(f) {
			return false
		}
	}
	return true
}

// mcpServer reports whether raw is a server the desktop accepts: an HTTP
// server on a local host or a server it starts (stdio), each within the
// limits (JQ and HTe).
func mcpServer(raw json.RawMessage) bool {
	s, ok := object(raw)
	if !ok || !optional(s, "startupTimeoutSec", isTimeout) {
		return false
	}
	t, present := s["transport"]
	var transport string
	switch {
	case !present:
		return stdioServer(s)
	case json.Unmarshal(t, &transport) != nil:
		return false
	case transport == "http":
		return httpServer(s)
	case transport == "stdio":
		return stdioServer(s)
	}
	return false
}

func httpServer(s map[string]json.RawMessage) bool {
	var link string
	return stringIn(s["url"], 1, maxMcpURL) && json.Unmarshal(s["url"], &link) == nil && localURL(link) &&
		optional(s, "httpMode", func(raw json.RawMessage) bool {
			var mode string
			return json.Unmarshal(raw, &mode) == nil && (mode == "http" || mode == "sse")
		}) &&
		optional(s, "headers", func(raw json.RawMessage) bool { return stringRecord(raw, maxMcpHeaders) }) &&
		optional(s, "headerSecretKeys", func(raw json.RawMessage) bool { return stringArray(raw, maxMcpHeaders, 1, maxMcpKey) })
}

func stdioServer(s map[string]json.RawMessage) bool {
	return stringIn(s["command"], 1, maxMcpCommand) &&
		optional(s, "args", func(raw json.RawMessage) bool { return stringArray(raw, maxMcpArgs, 0, maxMcpArg) }) &&
		optional(s, "env", func(raw json.RawMessage) bool { return stringRecord(raw, maxMcpEnv) }) &&
		optional(s, "cwd", func(raw json.RawMessage) bool { return stringIn(raw, 0, maxMcpCommand) }) &&
		optional(s, "envSecretKeys", func(raw json.RawMessage) bool { return stringArray(raw, maxMcpEnv, 1, maxMcpKey) }) &&
		optional(s, "sandboxPolicy", sandboxPolicy)
}

// sandboxPolicy reports whether raw is a policy for the sandbox of a server
// (Qj, since 1.14).
func sandboxPolicy(raw json.RawMessage) bool {
	p, ok := object(raw)
	var mode string
	if !ok || json.Unmarshal(p["mode"], &mode) != nil {
		return false
	}
	switch mode {
	case "deny_all", "allow_all", "no_sandbox":
		return true
	case "allowlist":
		return optional(p, "allow", func(raw json.RawMessage) bool { return stringArray(raw, maxMcpHosts, 0, maxMcpHost) })
	}
	return false
}

// stringArray reports whether raw is an array of at most n strings of low
// to high UTF-16 units.
func stringArray(raw json.RawMessage, n, low, high int) bool {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || items == nil || len(items) > n {
		return false
	}
	for _, item := range items {
		if !stringIn(item, low, high) {
			return false
		}
	}
	return true
}

// localURL reports whether link is an http or https URL without user
// information on a local host (Iy).
func localURL(link string) bool {
	link = strings.TrimSpace(link)
	u, err := url.Parse(link)
	if link == "" || err != nil || u.Opaque != "" || u.User != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "http" || scheme == "https") && mcpLocalHosts[strings.ToLower(u.Hostname())]
}

// stringRecord reports whether raw is an object of at most n strings, keys
// of at most maxMcpKey and values of at most maxMcpValue UTF-16 units.
func stringRecord(raw json.RawMessage, n int) bool {
	m, ok := object(raw)
	if !ok || len(m) > n {
		return false
	}
	for k, v := range m {
		if !lengthIn(k, 0, maxMcpKey) || !stringIn(v, 0, maxMcpValue) {
			return false
		}
	}
	return true
}

// object decodes raw as a JSON object; null and other values are not.
func object(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return nil, false
	}
	return m, true
}

// optional reports whether key is absent from m or valid. Like zod's
// optional, null is not absent.
func optional(m map[string]json.RawMessage, key string, valid func(json.RawMessage) bool) bool {
	raw, present := m[key]
	return !present || valid(raw)
}

// stringIn reports whether raw is a string of min to max UTF-16 units, as
// JavaScript counts them.
func stringIn(raw json.RawMessage, low, high int) bool {
	var s *string
	return json.Unmarshal(raw, &s) == nil && s != nil && lengthIn(*s, low, high)
}

func lengthIn(s string, low, high int) bool {
	n := len(utf16.Encode([]rune(s)))
	return n >= low && n <= high
}

func isMcpName(raw json.RawMessage) bool { return stringIn(raw, 0, maxMcpName) }

// isFingerprint reports whether raw is a SHA-256 in lower-case hexadecimal
// (VB).
func isFingerprint(raw json.RawMessage) bool {
	var s string
	return json.Unmarshal(raw, &s) == nil && len(s) == 64 && strings.Trim(s, "0123456789abcdef") == ""
}

func isBool(raw json.RawMessage) bool {
	var b *bool
	return json.Unmarshal(raw, &b) == nil && b != nil
}

func isTimeout(raw json.RawMessage) bool {
	var n *float64
	return json.Unmarshal(raw, &n) == nil && n != nil && *n > 0 && *n <= maxMcpTimeoutS
}

func isBudget(raw json.RawMessage) bool {
	var n *float64
	return json.Unmarshal(raw, &n) == nil && n != nil && *n > 0 && *n <= maxMcpBudgetMs && *n == math.Trunc(*n)
}
