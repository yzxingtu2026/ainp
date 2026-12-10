// Package sandboxrunner defines the governance and job protocol shared with tenant runners.
package sandboxrunner

import "context"

const (
	ProtocolVersion = 1
	BasePath        = "/api/v1/sandbox-runners"
	DeclarePath     = BasePath + "/declare"
	HeartbeatPath   = BasePath + "/heartbeat"

	VersionMismatch = "runner.version_mismatch"
	InvalidToken    = "runner.invalid_token"
	RevokedToken    = "runner.revoked_token"
	TenantMismatch  = "runner.tenant_mismatch"
	NodeUnavailable = "runner.node_unavailable"

	Online  = "online"
	Offline = "offline"
)

// TenantID is optional corroboration. The authenticated credential establishes ownership.
type Handshake struct {
	ProtocolVersion int    `json:"protocol_version"`
	TenantID        string `json:"tenant_id,omitempty" validate:"omitempty,max=64"`
}
type Declare struct {
	Handshake
	Name     string   `json:"name" validate:"required,max=128"`
	Capacity int      `json:"capacity" validate:"min=1,max=65535"`
	Labels   []string `json:"labels,omitempty" validate:"max=32,dive,required,max=64"`
}
type Heartbeat struct {
	Handshake
	RunnerID string `json:"runner_id" validate:"required,uuid"`
}
type Acknowledgement struct {
	RunnerID        string `json:"runner_id"`
	ProtocolVersion int    `json:"protocol_version"`
}

type OnlineRunner struct {
	ID       string
	Name     string
	Capacity int
	Labels   []string
}

// Directory is the tenant-scoped query contract used by platform consumers.
type Directory interface {
	OnlineRunners(context.Context, string) ([]OnlineRunner, error)
}
