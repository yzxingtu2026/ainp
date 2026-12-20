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

func TestAgentTurnRepetitionWrapsUpInsteadOfStopping(t *testing.T) {
	repetition := aiagentruntime.NewToolCallRepetition(3)
	var executions, persisted int
	tool := aimodelruntime.ToolDefinition{Name: "lookup", Parameters: json.RawMessage(`{"type":"object"}`)}
	for i, args := range []string{`{"a":1,"b":2}`, `{ "b":2, "a":1 }`, `{"a":1,"b":2}`} {
		_, err := einoadapter.RunAgentTurn(context.Background(), fixture.NewScriptedTurnModel(tool.Name, args), aimodelruntime.GenerateRequest{}, []aimodelruntime.ToolDefinition{tool}, einoadapter.MiddlewareConfig{ContextWindowTokens: 100000}, einoadapter.TurnCallbacks{
			ToolCallRepetition: repetition,
			AfterModel:         func(context.Context, aimodelruntime.GenerateResponse) error { persisted++; return nil },
			ExecuteTool:        func(context.Context, aimodelruntime.OutputItem) error { executions++; return nil },
		})
		if err != nil {
			t.Fatalf("turn %d must not hard-stop: %v", i, err)
		}
		if repetition.WrapUp() != (i == 2) {
			t.Fatalf("turn %d wrap-up=%v", i, repetition.WrapUp())
		}
	}
	if executions != 3 || persisted != 3 {
		t.Fatalf("executed %d calls, persisted %d batches", executions, persisted)
	}
}

func TestAgentTurnRepetitionDefaultThresholdIsFive(t *testing.T) {
	repetition := aiagentruntime.NewToolCallRepetition(0)
	call := []aimodelruntime.OutputItem{{Type: aimodelruntime.PartToolCall, ToolName: "lookup", Arguments: json.RawMessage(`{"a":1}`)}}
	for i := 0; i < 4; i++ {
		if repetition.Check(call) || repetition.WrapUp() {
			t.Fatalf("crossed early at %d", i+1)
		}
	}
	if !repetition.Check(call) || !repetition.WrapUp() {
		t.Fatal("fifth identical call must raise wrap-up")
	}
}

func TestAgentTurnRepetitionTracksOnlyConsecutiveMatches(t *testing.T) {
	repetition := aiagentruntime.NewToolCallRepetition(0)
	for _, call := range []struct{ name, args string }{
		{"a", "{}"}, {"a", "{}"}, {"b", "{}"}, {"a", "{}"}, {"a", `{"id":9007199254740992}`}, {"a", `{"id":9007199254740992}`}, {"a", `{"id":9007199254740993}`},
	} {
		if repetition.Check([]aimodelruntime.OutputItem{{Type: aimodelruntime.PartToolCall, ToolName: call.name, Arguments: json.RawMessage(call.args)}}) {
			t.Fatalf("non-consecutive sequence crossed at %s", call.name)
		}
	}
	if repetition.WrapUp() {
		t.Fatal("interrupted repeats must not raise wrap-up")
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
