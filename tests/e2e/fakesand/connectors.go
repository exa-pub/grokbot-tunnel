package fakesand

import (
	"context"
	"encoding/json"
	"maps"
	"net/url"

	"connectrpc.com/connect"

	aiserverv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1"
)

// Methods for Fail.
const (
	AddMcp    = "AddMcpServer"
	DeleteMcp = "DeleteMcpServer"
	ListMcp   = "GetMcpConfig"
)

// connector is a row of the account's MCP configuration.
type connector struct {
	id     int64
	config string
}

// SetConnector puts a connector in the account, as if the user added it.
func (s *Server) SetConnector(name, configJSON string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setConnector(name, configJSON)
}

// Connectors returns the configurations of the account's connectors by name.
func (s *Server) Connectors() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	for name, c := range s.connectors {
		out[name] = c.config
	}
	return out
}

// McpOp returns a desktop MCP operation that Grok Bot approved.
func McpOp(requestID, opJSON string) *aiserverv1.GrokBotUserComputerRequestFrame {
	op := &aiserverv1.GrokBotUserComputerDesktopMcpOp{OpJson: opJSON, AuthorizedByStanding: true}
	return &aiserverv1.GrokBotUserComputerRequestFrame{
		RequestId: requestID, Frame: &aiserverv1.GrokBotUserComputerRequestFrame_DesktopMcpOp{DesktopMcpOp: op},
	}
}

// GetMcpConfig lists the connectors.
func (s *Server) GetMcpConfig(
	_ context.Context, r *connect.Request[aiserverv1.GetMcpConfigRequest],
) (*connect.Response[aiserverv1.GetMcpConfigResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.failure(ListMcp); err != nil {
		return nil, err
	}
	if !r.Msg.GetRedactSecrets() {
		s.t.Error("fakesand: the connectors were asked for with their secrets")
	}
	servers := map[string]json.RawMessage{}
	metadata := map[string]*aiserverv1.McpServerMetadata{}
	for name, c := range s.connectors {
		servers[name] = json.RawMessage(c.config)
		metadata[name] = &aiserverv1.McpServerMetadata{ServerId: c.id}
	}
	config, err := json.Marshal(map[string]any{"mcpServers": servers})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&aiserverv1.GetMcpConfigResponse{ConfigJson: string(config), ServerMetadataByName: metadata}), nil
}

// AddMcpServer adds a connector by the rules seen of the backend: no
// commands, and names and URLs only once.
func (s *Server) AddMcpServer(
	_ context.Context, r *connect.Request[aiserverv1.AddMcpServerRequest],
) (*connect.Response[aiserverv1.AddMcpServerResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.failure(AddMcp); err != nil {
		return nil, err
	}
	link := connectorURL(r.Msg.GetServerConfigJson())
	if u, err := url.Parse(link); err != nil || u.Host == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, nil)
	}
	if r.Msg.GetSurface() != aiserverv1.McpServerSurface_MCP_SERVER_SURFACE_GROK_BOT {
		s.t.Errorf("fakesand: connector added for %v", r.Msg.GetSurface())
	}
	refuse := func(reason aiserverv1.AddMcpServerRefusalReason, message string) *connect.Response[aiserverv1.AddMcpServerResponse] {
		return connect.NewResponse(&aiserverv1.AddMcpServerResponse{Result: &aiserverv1.AddMcpServerResponse_Refused{
			Refused: &aiserverv1.AddMcpServerRefused{Reason: reason, Message: message},
		}})
	}
	if _, taken := s.connectors[r.Msg.GetName()]; taken {
		return refuse(aiserverv1.AddMcpServerRefusalReason_ADD_MCP_SERVER_REFUSAL_REASON_NAME_TAKEN, "name taken"), nil
	}
	for c := range maps.Values(s.connectors) {
		if connectorURL(c.config) == link {
			return refuse(aiserverv1.AddMcpServerRefusalReason_ADD_MCP_SERVER_REFUSAL_REASON_URL_TAKEN, "URL taken"), nil
		}
	}
	id := s.setConnector(r.Msg.GetName(), r.Msg.GetServerConfigJson())
	return connect.NewResponse(&aiserverv1.AddMcpServerResponse{Result: &aiserverv1.AddMcpServerResponse_Added{
		Added: &aiserverv1.AddMcpServerAdded{ServerId: id, Name: r.Msg.GetName()},
	}}), nil
}

// DeleteMcpServer deletes a connector by its ID.
func (s *Server) DeleteMcpServer(
	_ context.Context, r *connect.Request[aiserverv1.DeleteMcpServerRequest],
) (*connect.Response[aiserverv1.DeleteMcpServerResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.failure(DeleteMcp); err != nil {
		return nil, err
	}
	for name, c := range s.connectors {
		if c.id == r.Msg.GetServerId() {
			delete(s.connectors, name)
			s.signal()
			return connect.NewResponse(&aiserverv1.DeleteMcpServerResponse{}), nil
		}
	}
	return nil, connect.NewError(connect.CodeNotFound, nil)
}

// setConnector stores a connector; s.mu must be held.
func (s *Server) setConnector(name, config string) int64 {
	if s.connectors == nil {
		s.connectors = map[string]connector{}
	}
	s.lastID++
	s.connectors[name] = connector{id: s.lastID, config: config}
	s.signal()
	return s.lastID
}

func connectorURL(config string) string {
	var v struct {
		URL string `json:"url"`
	}
	if json.Unmarshal([]byte(config), &v) != nil {
		return ""
	}
	return v.URL
}
