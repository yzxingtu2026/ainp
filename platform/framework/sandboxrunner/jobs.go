package sandboxrunner

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yzxingtu2026/ainp/platform/framework/auth"
)

const (
	ExecTaskType       = "ai.sandbox_exec"
	JobOutputEvent     = "run.sandbox_output"
	JobTerminalEvent   = "run.sandbox_terminal"
	PollPath           = BasePath + "/jobs/poll"
	ClaimPath          = BasePath + "/jobs/claim"
	StreamPath         = BasePath + "/jobs/stream"
	TerminalPath       = BasePath + "/jobs/terminal"
	Queued             = "queued"
	Running            = "running"
	Completed          = "completed"
	Failed             = "failed"
	Cancelled          = "cancelled"
	JobNotFound        = "runner.job_not_found"
	LeaseConflict      = "runner.lease_conflict"
	LeaseExpired       = "runner.lease_expired"
	InvalidSequence    = "runner.invalid_sequence"
	JobTimeout         = "runner.job_timeout"
	RunnerDisconnected = "runner.disconnected"
	ExecutionFailed    = "runner.execution_failed"
	OutputLimit        = "runner.output_limit"
	JobCancelled       = "runner.job_cancelled"
	EnvUnavailable     = "runner.env_unavailable"
)

// Poll advertises IDs only. Secrets are returned exclusively by an atomic claim.
type Poll struct {
	Heartbeat
}
type PollResult struct {
	JobIDs []string `json:"job_ids"`
}
type Claim struct {
	Heartbeat
	JobID string `json:"job_id" validate:"required,uuid"`
}
type Lease struct {
	Claim
	LeaseID string `json:"lease_id" validate:"required,uuid"`
}
type ClaimedJob struct {
	TenantID       string            `json:"tenant_id"`
	UserID         string            `json:"user_id"`
	JobID          string            `json:"job_id"`
	LeaseID        string            `json:"lease_id"`
	LeaseExpiresAt time.Time         `json:"lease_expires_at"`
	Deadline       time.Time         `json:"deadline"`
	Command        string            `json:"command"`
	Workdir        string            `json:"workdir,omitempty"`
	Env            map[string]string `json:"env"`
}

// Chunk is one NDJSON frame. Sequence starts at one and is global across both
// streams; empty data is a lease keepalive. Reconnects resume at the next sequence.
type Chunk struct {
	Lease
	Sequence int64  `json:"sequence" validate:"min=1"`
	Stream   string `json:"stream" validate:"required,oneof=stdout stderr"`
	Data     string `json:"data" validate:"max=32768"`
}
type Terminal struct {
	Lease
	Sequence int64 `json:"sequence" validate:"min=1"`
	ExitCode int   `json:"exit_code"`
}
type StreamAck struct {
	Sequence       int64     `json:"sequence"`
	LeaseExpiresAt time.Time `json:"lease_expires_at"`
}

// Submit is an internal ai-worker contract, never an Action/tool DTO. The caller
// supplies a confirmed tool invocation, not environment values or credentials.
type Submit struct {
	WorkflowRunID string
	NodeRunID     string
	UserID        string // Optional assertion; the persisted owner comes from the validated Run.
	RunnerID      string
	RunID         string
	InvocationID  string
	Command       string
	Workdir       string
	Timeout       time.Duration
}

// ValidWorkdir checks the portable slash-separated path on the wire. The runner
// must also enforce containment when opening the directory on its filesystem.
func ValidWorkdir(dir string) bool {
	if len(dir) > 512 || !utf8.ValidString(dir) || strings.HasPrefix(dir, "/") || strings.ContainsAny(dir, "\\\x00") {
		return false
	}
	if len(dir) >= 2 && dir[1] == ':' && ((dir[0] >= 'a' && dir[0] <= 'z') || (dir[0] >= 'A' && dir[0] <= 'Z')) {
		return false
	}
	return !slices.Contains(strings.Split(dir, "/"), "..")
}

type Receipt struct {
	OwnerType       string     `json:"owner_type"`
	WorkflowRunID   string     `json:"workflow_run_id,omitempty"`
	NodeRunID       string     `json:"node_run_id,omitempty"`
	ID              string     `json:"id"`
	RunnerID        string     `json:"runner_id"`
	RunID           string     `json:"run_id"`
	InvocationID    string     `json:"invocation_id"`
	ConversationID  string     `json:"conversation_id"`
	Status          string     `json:"status"`
	CreatedAt       time.Time  `json:"created_at"`
	StartedAt       *time.Time `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at"`
	Deadline        time.Time  `json:"deadline"`
	Stdout          string     `json:"stdout"`
	Stderr          string     `json:"stderr"`
	ExitCode        *int       `json:"exit_code"`
	FailureCategory string     `json:"failure_category"`
	Summary         string     `json:"summary"`
}

func (r Receipt) IsTerminal() bool {
	return r.Status == Completed || r.Status == Failed || r.Status == Cancelled
}

type Dispatcher interface {
	Create(context.Context, Submit) (Receipt, error)
	GetJob(context.Context, string) (Receipt, error)
	Wait(context.Context, string) (Receipt, error)
	CancelJob(context.Context, string) error
}

// Event identity (JobID, Sequence) is durable and must be deduplicated by the sink.
type Event struct {
	WorkflowRunID   string `json:"workflow_run_id,omitempty"`
	NodeRunID       string `json:"node_run_id,omitempty"`
	JobID           string `json:"job_id"`
	RunID           string `json:"run_id"`
	InvocationID    string `json:"invocation_id"`
	Sequence        int64  `json:"job_sequence"`
	Stream          string `json:"stream,omitempty"`
	Data            string `json:"data,omitempty"`
	Status          string `json:"status,omitempty"`
	Summary         string `json:"summary,omitempty"`
	FailureCategory string `json:"failure_category,omitempty"`
}

// JobOwner is the trusted Run identity returned by the dispatch authorization check.
type JobOwner struct {
	Principal      auth.PrincipalRef
	AuthVersion    uint64
	ActionIDs      []string // Dispatch audit snapshot only. Never authorizes an API call.
	EnvGrantKey    string
	WorkflowDepth  int
	ConversationID string
	UserID         string
}

type RunEvents interface {
	ValidateJob(context.Context, string, string) (JobOwner, error)
	DeliverJobEvent(context.Context, Event) error
}

// JobRecord is the permission-gated operations view. Raw retained content must
// never be included in runtime receipts, tool results or live run events.
type JobRecord struct {
	Receipt
	CommandFull      string `json:"command_full"`
	StdoutFull       string `json:"stdout_full"`
	StderrFull       string `json:"stderr_full"`
	CommandAvailable bool   `json:"command_available"`
	OutputLegacy     bool   `json:"output_legacy"`
	ScriptSource     string `json:"script_source"`
	ScriptLanguage   string `json:"script_language"`
	ScriptKind       string `json:"script_kind"`
	SourceAvailable  bool   `json:"source_available"`
	NodeID           string `json:"node_id"`
	WorkflowID       string `json:"workflow_id"`
	WorkflowName     string `json:"workflow_name"`
	VersionID        string `json:"version_id"`
	TriggerSource    string `json:"trigger_source"`
}

// JobRecordProvider adds provenance and legacy run output using tenant-scoped
// persisted facts. Called exclusively by the operations job-list service.
type JobRecordProvider interface {
	PopulateJobRecord(context.Context, *JobRecord, map[int64]Event) error
}
