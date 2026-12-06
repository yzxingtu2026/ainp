// Package einoadapter is the only boundary allowed to import Eino packages.
// Callers use platform types so Eino 0.x API changes stay inside this package.
package einoadapter

import (
	"context"
	"encoding/json"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
)

// ChatModelFactory creates a model for one of the three supported protocols.
// Model resolution, credentials and capability checks remain with the existing runtime.
type ChatModelFactory interface {
	New(context.Context, ChatModelConfig) (ChatModel, error)
}

type ChatModelConfig struct {
	// Model is resolved by the existing runtime before construction. Its Protocol
	// must be one of the three registered chat protocols in aimodel.
	Model *aimodel.ResolvedModel
	// ModelAlias is the tenant alias selected by the resolver.
	ModelAlias string
}

// InvocationRecorder persists the same model invocation fact used by the
// legacy runtime. The Eino adapter owns callback timing, not database access.
type InvocationRecorder interface {
	StartEinoInvocation(context.Context, InvocationStart) (InvocationRecord, error)
}

type InvocationStart struct {
	ProviderID    string
	DeploymentID  string
	RemoteModelID string
	ModelAlias    string
	Mode          string
	Metadata      map[string]string
}

type InvocationRecord interface {
	Finish(context.Context, InvocationResult) error
}

type InvocationResult struct {
	Usage             *aimodelruntime.Usage
	FinishReason      aimodelruntime.FinishReason
	ErrorCategory     aimodelruntime.ErrorCategory
	SafeSummary       string
	ProviderRequestID string
	FirstTokenAt      *time.Time
}

type invocationMetadataKey struct{}

type invocationMetadata struct {
	alias    string
	metadata map[string]string
}

// WithInvocationMetadata supplies the trusted run association to an Eino ADK
// call. The model alias still comes from the resolved factory configuration.
func WithInvocationMetadata(ctx context.Context, alias string, metadata map[string]string) context.Context {
	return context.WithValue(ctx, invocationMetadataKey{}, invocationMetadata{alias: alias, metadata: metadata})
}

func InvocationMetadata(ctx context.Context) (string, map[string]string) {
	v, _ := ctx.Value(invocationMetadataKey{}).(invocationMetadata)
	return v.alias, v.metadata
}

// ChatModel uses the platform's canonical request and response types. The Eino
// message conversion and eino-ext constructors belong behind this interface.
type ChatModel interface {
	Generate(context.Context, aimodelruntime.GenerateRequest) (*aimodelruntime.GenerateResponse, error)
	Stream(context.Context, aimodelruntime.GenerateRequest) (aimodelruntime.EventStream, error)
}

type AgentFactory interface {
	New(context.Context, AgentConfig) (Agent, error)
}

type AgentConfig struct {
	Name        string
	Instruction string
	Model       ChatModel
}

// Agent is an opaque handle. Only einoadapter may unwrap it to an Eino Agent.
type Agent interface {
	Name() string
}

type RunnerFactory interface {
	New(context.Context, RunnerConfig) (Runner, error)
}

type RunnerConfig struct {
	Agent           Agent
	CheckPointStore CheckPointStore
}

type Runner interface {
	Run(context.Context, RunInput) (AgentEventStream, error)
	Resume(context.Context, string, ResumeInput) (AgentEventStream, error)
}

type RunInput struct {
	Messages []aimodelruntime.Message
}

type ResumeInput struct {
	// Targets contains the interrupt addresses and approved resume data.
	Targets map[string]any
}

type AgentEventStream interface {
	Recv(context.Context) (AgentEvent, error)
	Close() error
}

// AgentEvent holds an ADK event without exposing Eino in any exported API.
// The adapter consumes its output stream and applies the existing safety and
// persistence rules before emitting a RunEvent.
type AgentEvent struct {
	raw *adk.AgentEvent
}

// SessionStore holds canonical conversation messages, scoped to a tenant and
// owner. Eino v0.9.23 does not expose a persistent ADK Session Store contract.
type SessionStore interface {
	Load(context.Context, SessionKey) ([]aimodelruntime.Message, uint64, error)
	Append(context.Context, SessionKey, uint64, []aimodelruntime.Message) (uint64, error)
}

type SessionKey struct {
	TenantID       string
	PrincipalID    string
	ConversationID string
}

// CheckPointStore matches Eino ADK's checkpoint persistence methods while
// keeping the Eino type out of callers' signatures.
type CheckPointStore interface {
	Get(context.Context, string) ([]byte, bool, error)
	Set(context.Context, string, []byte) error
}

// CheckPointDeleter is optional; implementations can use it for cleanup.
type CheckPointDeleter interface {
	Delete(context.Context, string) error
}

var _ adk.CheckPointStore = (CheckPointStore)(nil)
var _ adk.CheckPointDeleter = (CheckPointDeleter)(nil)

// AgentEventAdapter projects ADK events into the existing run event envelope.
// It must preserve run.delta and step/run event names, and only emit safe data.
type AgentEventAdapter interface {
	Adapt(context.Context, AgentEvent) ([]RunEvent, error)
}

type RunEvent struct {
	Type    string
	StepID  *string
	Payload json.RawMessage
}
