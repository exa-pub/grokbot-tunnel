package entity

import "time"

// Statuses of a local MCP server, in the protocol's words.
const (
	ConnectorLoading   = "loading"
	ConnectorConnected = "connected"
	ConnectorError     = "error"
)

// ConnectorState is what a local MCP server is doing.
type ConnectorState struct {
	Name   string `json:"name"`
	Status string `json:"status"` // one of the Connector* values
	Detail string `json:"detail,omitempty"`
	Tools  int    `json:"tools"`
}

// TunnelStatus is what a running connect tells other processes about
// itself. It is current only while the process PID holds the instance lock.
type TunnelStatus struct {
	PID int `json:"pid"`
	// Connected says whether Grok Bot accepts the computer now, and Since
	// when that last changed.
	Connected bool      `json:"connected"`
	Since     time.Time `json:"since"`
	Root      string    `json:"root"`
	// Permission is the local mode; it has no effect if ServerManaged is
	// set, and Grok Bot decides instead.
	Permission    Mode             `json:"permission"`
	ServerManaged bool             `json:"server_managed"`
	Connectors    []ConnectorState `json:"connectors"`
}
