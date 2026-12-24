package action

import (
	"context"
	"errors"

	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"gorm.io/gorm"
)

type transactionAuditKey struct{}
type transactionAudit struct {
	write     func(*gorm.DB) error
	committed bool
}

func (r *Registry) withTransactionAudit(ctx context.Context, a Action, perm string) context.Context {
	state := &transactionAudit{}
	state.write = func(tx *gorm.DB) error {
		recorder, ok := r.auditor.(audit.TransactionalRecorder)
		if !a.Meta.ShouldAudit() || !ok {
			return errors.New("action requires transactional audit")
		}
		return recorder.WithDB(tx).Write(ctx, actionAuditRecord(ctx, a, perm, "success", nil, false))
	}
	return context.WithValue(ctx, transactionAuditKey{}, state)
}

func transactionAuditCommitted(ctx context.Context) bool {
	state, _ := ctx.Value(transactionAuditKey{}).(*transactionAudit)
	return state != nil && state.committed
}

// AuditedTransaction commits a mutation and its Action success audit together.
// Call once, as the final operation of an audited Action, with a tenant-scoped
// database outside any existing transaction. Failure audits remain the Registry's
// responsibility; no success is recorded if the mutation, audit or commit fails.
func AuditedTransaction(ctx context.Context, db *gorm.DB, fn func(*gorm.DB) error) error {
	state, _ := ctx.Value(transactionAuditKey{}).(*transactionAudit)
	if state == nil || state.committed {
		return errors.New("audited transaction requires an active Action invocation")
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := fn(tx); err != nil {
			return err
		}
		return state.write(tx)
	})
	if err == nil {
		state.committed = true
	}
	return err
}
