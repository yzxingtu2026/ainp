package aitool

// PermissionMode is the user's confirmation policy for a single Agent Run.
type PermissionMode string

const (
	PermissionAsk  PermissionMode = "ask"
	PermissionAuto PermissionMode = "auto"
	PermissionFull PermissionMode = "full"
)

func (m PermissionMode) Valid() bool {
	return m == PermissionAsk || m == PermissionAuto || m == PermissionFull
}

// Confirmation reports whether to ask and whether the mode approved an
// otherwise gated invocation. Critical tools are rejected before this decision.
// InteractiveOnly is a caller-kind gate enforced at projection/access time; it
// must not force confirmation once the user opted into full access.
func (m PermissionMode) Confirmation(d Definition) (ask, autoApproved bool) {
	gated := d.RequiresConfirmation || d.Risk == RiskHigh || d.SideEffect == SideEffectWrite ||
		d.SideEffect == SideEffectExternal || d.SideEffect == SideEffectPaid || d.SideEffect == SideEffectDestructive
	if d.AlwaysConfirm && gated {
		return true, false
	}
	switch m {
	case PermissionAuto:
		ask = d.SideEffect == SideEffectDestructive
	case PermissionFull:
		ask = false
	default:
		ask = gated
	}
	return ask, gated && !ask
}
