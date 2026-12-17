package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aiagentruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/fixture"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
)

func TestAgentTurnStopsBeforeThirdIdenticalToolCall(t *testing.T) {
	var repetition aiagentruntime.ToolCallRepetition
	var executions, persisted int
	tool := aimodelruntime.ToolDefinition{Name: "lookup", Parameters: json.RawMessage(`{"type":"object"}`)}
	for i, args := range []string{`{"a":1,"b":2}`, `{ "b":2, "a":1 }`, `{"a":1,"b":2}`} {
		_, err := einoadapter.RunAgentTurn(context.Background(), fixture.NewScriptedTurnModel(tool.Name, args), aimodelruntime.GenerateRequest{}, []aimodelruntime.ToolDefinition{tool}, einoadapter.MiddlewareConfig{ContextWindowTokens: 100000}, einoadapter.TurnCallbacks{
			ToolCallRepetition: &repetition,
			AfterModel:         func(context.Context, aimodelruntime.GenerateResponse) error { persisted++; return nil },
			ExecuteTool:        func(context.Context, aimodelruntime.OutputItem) error { executions++; return nil },
		})
		if i < 2 && err != nil {
			t.Fatal(err)
		}
		if i == 2 {
			category, _ := aiagentruntime.ClassifyTurnError(err)
			decision := aiagentruntime.DecideTerminal(aiagentruntime.TerminalDecisionInput{ErrorCategory: category, CanUseModel: true})
			if category != "repetitive_tool_call" || decision.TerminalReason != category || decision.Mode != aiagentruntime.FinalizationTemplate {
				t.Fatalf("third turn: %v / %+v", err, decision)
			}
		}
	}
	if executions != 2 || persisted != 2 {
		t.Fatalf("executed %d calls, persisted %d batches", executions, persisted)
	}
}

func TestAgentTurnRepetitionTracksOnlyConsecutiveMatches(t *testing.T) {
	var repetition aiagentruntime.ToolCallRepetition
	for _, call := range []struct{ name, args string }{
		{"a", "{}"}, {"a", "{}"}, {"b", "{}"}, {"a", "{}"}, {"a", `{"id":9007199254740992}`}, {"a", `{"id":9007199254740992}`}, {"a", `{"id":9007199254740993}`},
	} {
		if err := repetition.Check([]aimodelruntime.OutputItem{{Type: aimodelruntime.PartToolCall, ToolName: call.name, Arguments: json.RawMessage(call.args)}}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAgentTurnInternalErrorPrivateDiagnostic(t *testing.T) {
	cause := errors.New(`adapter state missing: postgres://db:dsn-secret@db/prod Authorization: Bearer header-secret "api_key":"key-secret" password='password secret'`)
	category, basis := aiagentruntime.ClassifyTurnError(fmt.Errorf("turn: %w", cause))
	decision := aiagentruntime.DecideTerminal(aiagentruntime.TerminalDecisionInput{ErrorCategory: category, CanUseModel: true})
	if category != "turn_internal_error" || basis != "unclassified_turn_error" || decision.UserMessageKey != "ai.run.terminal.unknown" || decision.Mode != aiagentruntime.FinalizationTemplate {
		t.Fatalf("internal error classified as %+v / %s", decision, basis)
	}
	if runtime.GOOS != "linux" {
		t.Skip("Linux diagnostic file permissions")
	}
	path := filepath.Join(t.TempDir(), "turn-errors.jsonl")
	t.Setenv("AINP_TURN_ERROR_LOG", path)
	write := func() string {
		return logging.PrivateError(context.Background(), "agent turn failed", cause, "classification_basis", basis, "error_category", category)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	if write() != "unavailable" {
		t.Fatal("accepted readable group log")
	}
	if os.Geteuid() != 0 {
		if err := os.Chmod(path, 0600); err != nil {
			t.Fatal(err)
		}
		if write() != "unavailable" {
			t.Fatal("accepted non-root file")
		}
		return
	}
	if err := os.Chmod(path, 0620); err != nil {
		t.Fatal(err)
	}
	if write() != "written" {
		t.Fatal("private sink unavailable")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var entry map[string]any
	if err := json.Unmarshal(b, &entry); err != nil {
		t.Fatal(err)
	}
	if entry["classification_basis"] != basis || entry["error_category"] != category || !strings.Contains(entry["cause"].(string), "adapter state missing") {
		t.Fatal("missing original cause or classification")
	}
	for _, secret := range []string{"dsn-secret", "header-secret", "key-secret", "password secret"} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("diagnostic leaked credential %q", secret)
		}
	}
}
