package tests

import (
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
)

// InteractiveOnly gates caller kind (interactive tenant session), not confirmation.
// Full access must not prompt for interactive-only writes; AlwaysConfirm stays
// hard-gated in every mode so publish / run / test executions still ask.
func TestPermissionModeInteractiveOnlyIsNotAlwaysConfirm(t *testing.T) {
	interactiveWrite := aitool.Definition{ID: "action:demo.apply", SideEffect: aitool.SideEffectWrite, Risk: aitool.RiskLow, InteractiveOnly: true}
	for _, tc := range []struct {
		mode aitool.PermissionMode
		ask  bool
		auto bool
	}{
		{aitool.PermissionAsk, true, false},
		{aitool.PermissionAuto, false, true},
		{aitool.PermissionFull, false, true},
	} {
		ask, auto := tc.mode.Confirmation(interactiveWrite)
		if ask != tc.ask || auto != tc.auto {
			t.Fatalf("interactive write mode=%s ask=%v auto=%v", tc.mode, ask, auto)
		}
	}
	always := interactiveWrite
	always.ID = "action:demo.publish"
	always.AlwaysConfirm = true
	for _, mode := range []aitool.PermissionMode{aitool.PermissionAsk, aitool.PermissionAuto, aitool.PermissionFull} {
		if ask, auto := mode.Confirmation(always); !ask || auto {
			t.Fatalf("always-confirm mode=%s ask=%v auto=%v", mode, ask, auto)
		}
	}
	read := aitool.Definition{ID: "action:demo.get", SideEffect: aitool.SideEffectRead, Risk: aitool.RiskLow, InteractiveOnly: true}
	if ask, auto := aitool.PermissionFull.Confirmation(read); ask || auto {
		t.Fatal("ungated read must not ask or auto-approve")
	}
}
