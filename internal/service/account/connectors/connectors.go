// Package connectors lists this computer's local MCP servers as connectors of
// the user's account, so that Grok Bot offers their tools.
//
// Grok Bot refuses a connector with a command, so each is registered under a
// placeholder URL on localhost with this computer as its target. The tunnel
// finds the server by its name; the URL is never opened. The command, the
// arguments and the secrets stay on this computer.
//
// Only rows with this computer's placeholder are ever changed, one at a time:
// SetMcpConfig, which replaces the whole list, is not used.
package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"

	aiserverv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1"
	rpc "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1/aiserverv1connect"
)

const (
	callTimeout = 20 * time.Second
	surface     = aiserverv1.McpServerSurface_MCP_SERVER_SURFACE_GROK_BOT
	// placeholder starts the URL of a registered connector. Port 1 (tcpmux)
	// is not used by anything today, so a client that opens it gets nothing.
	placeholder = "http://localhost:1/grokbot-tunnel/"
)

// RefusedError is Grok Bot's refusal of a connector. Trying again does not
// help.
type RefusedError struct {
	Name    string
	Message string
}

func (e *RefusedError) Error() string {
	return fmt.Sprintf("Grok Bot refused the connector %q: %s", e.Name, e.Message)
}

// Refused reports whether err consists of refusals only, so that trying
// again cannot help.
func Refused(err error) bool {
	if joined, ok := err.(interface{ Unwrap() []error }); ok { //nolint:errorlint // looks at every branch
		for _, e := range joined.Unwrap() {
			if !Refused(e) {
				return false
			}
		}
		return true
	}
	var refused *RefusedError
	return errors.As(err, &refused)
}

// Registry changes the connectors of this computer in the user's account.
type Registry struct {
	Dashboard rpc.DashboardServiceClient
	Tools     rpc.McpToolServiceClient
	MachineID string
}

// row is a connector in the account's configuration.
type row struct {
	ExecutionTarget string `json:"executionTarget"`
	MachineID       string `json:"machineId"`
	Type            string `json:"type"`
	URL             string `json:"url"`
}

// List returns the server IDs of this computer's connectors by name.
func (r *Registry) List(ctx context.Context) (map[string]int64, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	resp, err := r.Dashboard.GetMcpConfig(ctx, connect.NewRequest(&aiserverv1.GetMcpConfigRequest{RedactSecrets: true}))
	if err != nil {
		return nil, fmt.Errorf("list connectors in Grok Bot: %w", err)
	}
	ours := map[string]int64{}
	if resp.Msg.GetConfigJson() == "" {
		return ours, nil
	}
	var config struct {
		Servers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(resp.Msg.GetConfigJson()), &config); err != nil {
		return nil, fmt.Errorf("list connectors in Grok Bot: %w", err)
	}
	for name, raw := range config.Servers {
		var v row
		if json.Unmarshal(raw, &v) != nil || !r.owns(v) {
			continue // a connector of the user or of another computer
		}
		if meta := resp.Msg.GetServerMetadataByName()[name]; meta.GetServerId() != 0 {
			ours[name] = meta.GetServerId()
		}
	}
	return ours, nil
}

// Add registers the server name; one that is registered already is left as
// it is.
func (r *Registry) Add(ctx context.Context, name string) error {
	config, err := json.Marshal(row{ExecutionTarget: "desktop", MachineID: r.MachineID, Type: "http", URL: r.url(name)})
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	resp, err := r.Tools.AddMcpServer(callCtx, connect.NewRequest(&aiserverv1.AddMcpServerRequest{
		Name: name, ServerConfigJson: string(config), Surface: surface,
	}))
	if err != nil {
		return fmt.Errorf("add connector %q to Grok Bot: %w", name, err)
	}
	refused := resp.Msg.GetRefused()
	if refused == nil {
		return nil
	}
	switch refused.GetReason() {
	case aiserverv1.AddMcpServerRefusalReason_ADD_MCP_SERVER_REFUSAL_REASON_NAME_TAKEN,
		aiserverv1.AddMcpServerRefusalReason_ADD_MCP_SERVER_REFUSAL_REASON_URL_TAKEN:
		// Taken by ourselves, if "mcp add" and connect add it together.
		if ours, err := r.List(ctx); err == nil && ours[name] != 0 {
			return nil
		}
	default:
	}
	message := refused.GetMessage()
	if message == "" {
		message = refused.GetReason().String()
	}
	return &RefusedError{Name: name, Message: message}
}

// Remove removes the server name; it is no error if it is not registered or
// if the name belongs to another connector, which stays.
func (r *Registry) Remove(ctx context.Context, name string) error {
	ours, err := r.List(ctx)
	if err != nil {
		return err
	}
	if id, ok := ours[name]; ok {
		return r.remove(ctx, name, id)
	}
	return nil
}

// Sync adds the connectors of names that are missing in the account, and
// removes those of this computer that are not in keep, which includes names.
// It goes on after a failure and returns the failures joined.
func (r *Registry) Sync(ctx context.Context, names, keep []string) error {
	ours, err := r.List(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for _, name := range slices.Sorted(maps.Keys(ours)) {
		if !slices.Contains(keep, name) {
			failed = append(failed, r.remove(ctx, name, ours[name]))
		}
	}
	for _, name := range names {
		if _, ok := ours[name]; !ok {
			failed = append(failed, r.Add(ctx, name))
		}
	}
	return errors.Join(failed...)
}

func (r *Registry) remove(ctx context.Context, name string, id int64) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	_, err := r.Tools.DeleteMcpServer(ctx, connect.NewRequest(&aiserverv1.DeleteMcpServerRequest{ServerId: id, Surface: surface}))
	if err != nil && connect.CodeOf(err) != connect.CodeNotFound {
		return fmt.Errorf("remove connector %q from Grok Bot: %w", name, err)
	}
	return nil
}

// url is the placeholder of the server name. It names the computer because
// Grok Bot keeps URLs unique in the account.
func (r *Registry) url(name string) string {
	return placeholder + url.PathEscape(r.MachineID) + "/" + url.PathEscape(name)
}

// owns reports whether v is one of ours. One that the user renamed in Grok
// Bot is still ours, but no server answers to its new name, so Sync replaces
// it.
func (r *Registry) owns(v row) bool {
	return v.MachineID == r.MachineID && strings.HasPrefix(v.URL, r.url(""))
}
