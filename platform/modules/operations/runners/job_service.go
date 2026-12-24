package runners

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/credential"
	"github.com/yzxingtu2026/ainp/platform/framework/dblock"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const SandboxEnvSetting = "ai.sandbox_env"
const maxOutputBytes = 1024 * 1024
const summaryBytes = 8192

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type JobOptions struct {
	Tokens         *auth.TokenService
	Principals     *auth.PrincipalRegistry
	Actions        *action.Registry
	APIBase        string
	WorkflowEvents func() protocol.RunEvents
	Config         config.SandboxRunnerConfig
	Cipher         credential.Cipher
	Settings       *setting.Provider
	Registry       *setting.Registry
	Events         func() protocol.RunEvents
}

func (s *Service) ConfigureJobs(options JobOptions) { s.jobs = options }
func (s *Service) events(ownerType string) protocol.RunEvents {
	if ownerType == auth.WorkflowRun {
		if s.jobs.WorkflowEvents == nil {
			return nil
		}
		return s.jobs.WorkflowEvents()
	}
	if ownerType != auth.AgentRun {
		return nil
	}
	if s.jobs.Events == nil {
		return nil
	}
	return s.jobs.Events()
}

type jobPayload struct {
	Scoped  bool              `json:"scoped,omitempty"`
	UserID  string            `json:"user_id"`
	Command string            `json:"command"`
	Workdir string            `json:"workdir,omitempty"`
	Env     map[string]string `json:"env"`
}

func (s *Service) env(ctx context.Context, grantKey string) (map[string]string, error) {
	values := map[string]string{}
	// This release reserves the key and typed reader only. No definition means
	// empty env. A future definition stores variables as JSON in one secret field.
	if s.jobs.Registry == nil {
		return values, nil
	}
	def, ok := s.jobs.Registry.GetDefinition(SandboxEnvSetting)
	if !ok {
		return values, nil
	}
	hasGrants := false
	for _, f := range def.Fields {
		if f.Key == "grants" && (f.Type == setting.FieldTextarea || f.Type == setting.FieldSecret) {
			hasGrants = true
		}
	}
	if !hasGrants {
		return values, nil
	}
	if s.jobs.Settings == nil {
		return nil, jobError(protocol.EnvUnavailable)
	}
	effective, err := s.jobs.Settings.Get(ctx, auth.MustFromContext(ctx).TenantID, SandboxEnvSetting)
	if err != nil {
		return nil, jobError(protocol.EnvUnavailable)
	}
	fieldOK := false
	for _, f := range def.Fields {
		if f.Key == "variables" && f.Type == setting.FieldSecret {
			fieldOK = true
		}
	}
	if !fieldOK {
		return nil, jobError(protocol.EnvUnavailable)
	}
	raw, ok := effective.Values["variables"].(string)
	if !ok && effective.Values["variables"] != nil {
		return nil, jobError(protocol.EnvUnavailable)
	}
	if raw == "" {
		return values, nil
	}
	if len(raw) > 65536 || json.Unmarshal([]byte(raw), &values) != nil || values == nil || len(values) > 64 {
		return nil, jobError(protocol.EnvUnavailable)
	}
	for name, value := range values {
		if !envName.MatchString(name) || len(value) > 8192 || strings.ContainsRune(value, 0) {
			return nil, jobError(protocol.EnvUnavailable)
		}
	}

	// Tenant settings bind secret names to a stable workflow or individual
	// agent run. A graph or tool argument cannot grant itself secret access.
	granted := map[string]string{}
	var grants map[string][]string
	if raw, ok := effective.Values["grants"].(string); ok && raw != "" {
		if json.Unmarshal([]byte(raw), &grants) != nil {
			return nil, jobError(protocol.EnvUnavailable)
		}
	}
	for _, name := range grants[grantKey] {
		value, ok := values[name]
		if !ok || name == "AINP_TOKEN" || name == "AINP_API_BASE_URL" {
			return nil, jobError(protocol.EnvUnavailable)
		}
		granted[name] = value
	}
	return granted, nil
}
func jobError(key string) error {
	code := errs.CodeConflict
	if key == protocol.JobNotFound {
		code = errs.CodeNotFound
	}
	return errs.NewKey(code, key, jobSummary(key))
}
func jobSummary(key string) string {
	switch key {
	case protocol.JobNotFound:
		return "作业不存在或不属于当前租户"
	case protocol.LeaseConflict:
		return "作业已领取或租约不匹配，请勿重复执行"
	case protocol.LeaseExpired:
		return "作业租约已过期，执行结果不再接受，请勿重试命令"
	case protocol.InvalidSequence:
		return "输出序号不连续，请从已确认的下一序号继续回传"
	case protocol.JobTimeout:
		return "沙箱作业已超时，执行结果不确定，未自动重试"
	case protocol.RunnerDisconnected:
		return "运行器已断线或下线，执行结果不确定，未自动重试"
	case protocol.ExecutionFailed:
		return "沙箱命令执行失败，未自动重试"
	case protocol.OutputLimit:
		return "沙箱输出超过上限，已停止接收，未自动重试"
	case protocol.JobCancelled:
		return "沙箱作业已取消，请停止执行，未自动重试"
	case protocol.EnvUnavailable:
		return "租户沙箱环境变量读取失败，请检查加密设置"
	default:
		return "沙箱作业不可用"
	}
}

// The v2 terminal carries only an exit code. An explicit exit can have
// the same value as a Linux signal, so record the convention as a hint.
func executionSummary(lang string, code int) string {
	if code > 128 && code <= 128+64 {
		return fmt.Sprintf(i18n.T(lang, "runner.signal_exit"), code, code-128)
	}
	return fmt.Sprintf(i18n.T(lang, "runner.nonzero_exit"), code)
}

func (s *Service) jobRepo(ctx context.Context) (*tenant.Repository[Job], error) {
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return nil, err
	}
	return tenant.NewTenantRepository[Job](db)
}
func (s *Service) Create(ctx context.Context, req protocol.Submit) (protocol.Receipt, error) {
	ownerType, runID, step, key := auth.AgentRun, req.RunID, req.InvocationID, "invocation_id"
	if req.WorkflowRunID != "" || req.NodeRunID != "" {
		if runID != "" || step != "" || auth.MustFromContext(ctx).WorkflowRunID != req.WorkflowRunID || auth.MustFromContext(ctx).WorkflowNodeRunID != req.NodeRunID {
			return protocol.Receipt{}, errs.New(errs.CodeForbidden, "作业工作流归属不符")
		}
		ownerType, runID, step, key = auth.WorkflowRun, req.WorkflowRunID, req.NodeRunID, "node_run_id"
	}
	if req.Command == "" || len(req.Command) > 65536 || runID == "" || step == "" || req.RunnerID == "" || req.Timeout < 0 {
		return protocol.Receipt{}, errs.New(errs.CodeValidation, "invalid sandbox job")
	}
	if !protocol.ValidWorkdir(req.Workdir) {
		return protocol.Receipt{}, errs.New(errs.CodeValidation, "沙箱工作目录必须是 512 字节以内的相对路径，且不能包含上级目录")
	}
	repo, err := s.jobRepo(ctx)
	if err != nil {
		return protocol.Receipt{}, err
	}
	if req.UserID != "" && req.UserID != auth.MustFromContext(ctx).PrincipalID {
		return protocol.Receipt{}, errs.New(errs.CodeForbidden, "作业用户与当前身份不符")
	}
	sink := s.events(ownerType)
	if sink == nil {
		return protocol.Receipt{}, errors.New("sandbox run events unavailable")
	}
	owner, err := sink.ValidateJob(ctx, runID, step)
	if err != nil {
		return protocol.Receipt{}, err
	}
	if ownerType == auth.WorkflowRun {
		if s.jobs.Tokens == nil {
			return protocol.Receipt{}, auth.ErrAuthorizationInvalid
		}
		root, err := s.jobs.Tokens.ParseFor(auth.WorkflowCredential(ctx), auth.RunAudience)
		if err != nil || root.Run == nil || root.Run.Type != auth.WorkflowRun || root.Run.JobID != "" || root.TenantID != auth.MustFromContext(ctx).TenantID || root.Subject != runID || root.Run.Owner != owner.Principal || root.AuthVersion != owner.AuthVersion {
			return protocol.Receipt{}, auth.ErrAuthorizationInvalid
		}
	}
	// The invocation or node execution is a durable idempotency identity, including after a worker restart.
	existing, err := repo.First(key+" = ?", step)
	if err == nil {
		if bound, _ := existing.binding(); bound != runID || existing.RunnerID != req.RunnerID {
			return protocol.Receipt{}, jobError(protocol.LeaseConflict)
		}
		return existing.Receipt, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return protocol.Receipt{}, err
	}
	online, err := s.OnlineRunners(ctx, auth.MustFromContext(ctx).TenantID)
	if err != nil {
		return protocol.Receipt{}, err
	}
	found := false
	for _, r := range online {
		if r.ID == req.RunnerID {
			found = true
			break
		}
	}
	if !found {
		return protocol.Receipt{}, unavailable()
	}
	env, err := s.env(ctx, owner.EnvGrantKey)
	if err != nil {
		return protocol.Receipt{}, err
	}
	if s.jobs.Cipher == nil {
		return protocol.Receipt{}, jobError(protocol.EnvUnavailable)
	}
	timeout := req.Timeout
	if timeout == 0 {
		timeout = s.jobs.Config.JobDuration()
	}
	timeout = min(timeout, s.jobs.Config.JobDuration())
	now := time.Now().UTC()
	row := Job{Receipt: protocol.Receipt{ID: uuid.NewString(), OwnerType: ownerType, WorkflowRunID: req.WorkflowRunID, NodeRunID: req.NodeRunID, RunnerID: req.RunnerID, RunID: req.RunID, InvocationID: req.InvocationID, ConversationID: owner.ConversationID, Status: protocol.Queued, CreatedAt: now, Deadline: now.Add(timeout)}}
	row.CommandFull, row.StdoutFull, row.StderrFull = []byte(req.Command), []byte{}, []byte{}
	binding := auth.RunBinding{Type: ownerType, Owner: owner.Principal, StepID: step, JobID: row.ID}
	// Audit snapshot only. Every API request projects current permissions anew.
	row.ActionScope = append([]string{}, owner.ActionIDs...)
	env["AINP_TOKEN"], err = s.jobs.Tokens.IssueRun(auth.MustFromContext(ctx).TenantID, runID, binding, owner.AuthVersion, minTime(row.Deadline.Add(15*time.Second), now.Add(time.Hour)))
	if err != nil {
		return protocol.Receipt{}, err
	}
	if s.jobs.APIBase == "" {
		return protocol.Receipt{}, jobError(protocol.EnvUnavailable)
	}
	env["AINP_API_BASE_URL"] = s.jobs.APIBase
	payload, _ := json.Marshal(jobPayload{Scoped: true, UserID: owner.UserID, Command: req.Command, Workdir: req.Workdir, Env: env})
	row.PayloadCipher, err = s.jobs.Cipher.Encrypt(ctx, string(payload), s.jobAAD(ctx, row.ID, "payload"))
	if err != nil {
		return protocol.Receipt{}, jobError(protocol.EnvUnavailable)
	}
	// A competing Create can only return the original row; it cannot enqueue again.
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serialize dispatch with deletion. Recheck after taking the runner lock:
		// the directory result above may predate a heartbeat expiry or revocation.
		if err := dblock.LockForTenant(tx, (Runner{}).TableName(), auth.MustFromContext(ctx).TenantID, req.RunnerID); err != nil {
			return unavailable()
		}
		var node Runner
		if err := tx.Where("id = ?", req.RunnerID).First(&node).Error; err != nil {
			return err
		}
		if node.RevokedAt != nil || node.Status != protocol.Online || !node.LastHeartbeatAt.After(time.Now().Add(-s.ttl)) {
			return unavailable()
		}
		insert := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: key}}, DoNothing: true})
		if ownerType == auth.WorkflowRun {
			insert = insert.Omit("RunID", "InvocationID", "ConversationID")
		} else {
			insert = insert.Omit("WorkflowRunID", "NodeRunID")
		}
		res := insert.Create(&row)
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		recorder, ok := s.auditor.(audit.TransactionalRecorder)
		if !ok {
			return errors.New("run token requires transactional audit")
		}
		return recorder.WithDB(tx).Write(ctx, runAudit(auth.MustFromContext(ctx), runID, binding, "operations.run_token_issued", "success"))
	})
	if err != nil {
		return protocol.Receipt{}, err
	}
	original, err := repo.First(key+" = ?", step)
	if err != nil {
		return protocol.Receipt{}, err
	}
	if bound, _ := original.binding(); bound != runID || original.RunnerID != req.RunnerID {
		return protocol.Receipt{}, jobError(protocol.LeaseConflict)
	}
	return original.Receipt, nil
}
func (s *Service) jobAAD(ctx context.Context, id, field string) []byte {
	return []byte("sandbox_job\x00" + auth.MustFromContext(ctx).TenantID + "\x00" + id + "\x00" + field)
}
func (s *Service) payload(ctx context.Context, row *Job) (jobPayload, error) {
	var payload jobPayload
	if s.jobs.Cipher == nil {
		return payload, jobError(protocol.EnvUnavailable)
	}
	plain, err := s.jobs.Cipher.Decrypt(ctx, row.PayloadCipher, s.jobAAD(ctx, row.ID, "payload"))
	if err != nil {
		return payload, jobError(protocol.EnvUnavailable)
	}
	if err = json.Unmarshal([]byte(plain), &payload); err != nil {
		return payload, jobError(protocol.EnvUnavailable)
	}
	return payload, nil
}
func (s *Service) GetJob(ctx context.Context, id string) (protocol.Receipt, error) {
	var row Job
	err := s.db.WithContext(ctx).Omit("command_full", "stdout_full", "stderr_full").Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return protocol.Receipt{}, jobError(protocol.JobNotFound)
	}
	if err != nil {
		return protocol.Receipt{}, err
	}
	return row.Receipt, nil
}
func (s *Service) Wait(ctx context.Context, id string) (protocol.Receipt, error) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		row, err := s.GetJob(ctx, id)
		if err != nil || row.IsTerminal() {
			return row, err
		}
		select {
		case <-ctx.Done():
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if err := s.CancelJob(cleanup, id); err != nil {
				return protocol.Receipt{}, err
			}
			return s.GetJob(cleanup, id)
		case <-ticker.C:
		}
	}
}
func (s *Service) CancelJob(ctx context.Context, id string) error {
	return s.jobTx(ctx, id, func(tx *gorm.DB, row *Job, now time.Time) error {
		if row.IsTerminal() {
			return nil
		}
		return s.finish(ctx, tx, row, protocol.Cancelled, protocol.JobCancelled, nil, now)
	})
}
func (s *Service) jobTx(ctx context.Context, id string, fn func(*gorm.DB, *Job, time.Time) error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row Job
		// Conditional UPDATE is the row lock, with tenant scope supplied by GuardedDB.
		locked := tx.Model(&Job{}).Where("id = ?", id).UpdateColumn("last_sequence", gorm.Expr("last_sequence"))
		if locked.Error != nil {
			return locked.Error
		}
		if locked.RowsAffected != 1 {
			return jobError(protocol.JobNotFound)
		}
		if err := tx.Omit("stdout_full", "stderr_full").Where("id = ?", id).First(&row).Error; err != nil {
			return err
		}
		return fn(tx, &row, time.Now().UTC())
	})
}
func (s *Service) appendJobEvent(tx *gorm.DB, row *Job, event JobEvent) error {
	row.EventSequence++
	event.ID = uuid.NewString()
	event.JobID = row.ID
	event.Sequence = row.EventSequence
	if err := tx.Create(&event).Error; err != nil {
		return err
	}
	return tx.Model(row).Select("event_sequence").Updates(row).Error
}
func (s *Service) finish(ctx context.Context, tx *gorm.DB, row *Job, status, category string, exit *int, now time.Time) error {
	if err := s.flushOutput(ctx, tx, row); err != nil {
		return err
	}
	row.Status = status
	row.FailureCategory = category
	row.ExitCode = exit
	row.FinishedAt = &now
	row.LeaseExpiresAt = nil
	row.Summary = "沙箱作业已完成"
	if category == protocol.ExecutionFailed && exit != nil {
		row.Summary = executionSummary(i18n.LangZhCN, *exit)
	} else if category != "" {
		row.Summary = jobSummary(category)
	}
	payload, err := s.payload(ctx, row)
	if err != nil {
		return err
	}
	// Preserve commands from jobs queued before the retention migration too.
	if row.CommandFull == nil {
		row.CommandFull = []byte(payload.Command)
	}
	// Keep encrypted payload for live redaction until terminal; destroy it afterwards.
	row.PayloadCipher = ""
	row.PendingCipher = ""
	if err := tx.Model(row).Select("status", "failure_category", "exit_code", "finished_at", "lease_expires_at", "summary", "payload_cipher", "pending_cipher", "command_full").Updates(row).Error; err != nil {
		return err
	}
	if err := s.appendJobEvent(tx, row, JobEvent{Status: row.Status, Summary: row.Summary, FailureCategory: category}); err != nil {
		return err
	}
	recorder, ok := s.auditor.(audit.TransactionalRecorder)
	if !ok {
		return errors.New("sandbox terminal requires transactional audit")
	}
	ac := auth.MustFromContext(ctx)
	result := "success"
	if status == protocol.Failed {
		result = "failure"
	}
	actorType, actorID, client := "runner", row.RunnerID, "sandbox-runner"
	if ac.Client != "sandbox-runner" {
		actorType, actorID, client = "agent", ac.PrincipalID, "agent"
		if ac.IsSystemOperator {
			actorType, client = "system", "ai-worker"
		}
	}
	requestID := ac.RequestID
	if requestID == "" {
		requestID = "sandbox-job:" + row.ID
	}
	rec := audit.Record{TenantID: ac.TenantID, Realm: "tenant", ActorType: actorType, ActorID: actorID, ActionID: "operations.runner_job_terminal", Result: result, Client: client, ResourceType: "sandbox_job", ResourceID: row.ID, RequestID: requestID, AgentRunID: &row.RunID, ToolInvocationID: &row.InvocationID, Summary: "status=" + status + " category=" + category}
	if row.OwnerType == auth.WorkflowRun {
		rec.AgentRunID = nil
		rec.ToolInvocationID = nil
		rec.WorkflowRunID = &row.WorkflowRunID
	}
	writer := recorder.WithDB(tx)
	if payload.Scoped {
		runID, step := row.binding()
		b := auth.RunBinding{Type: row.OwnerType, StepID: step, JobID: row.ID, Owner: auth.PrincipalRef{ID: payload.UserID}}
		if err := writer.Write(ctx, runAudit(ac, runID, b, "operations.run_token_invalidated", "success")); err != nil {
			return err
		}
	}
	return writer.Write(ctx, rec)
}

type JobPageRequest struct {
	pagination.Request
	RunnerID string `json:"runner_id" validate:"required,uuid"`
	Status   string `json:"status,omitempty" validate:"omitempty,oneof=queued running completed failed cancelled"`
}

func (s *Service) Jobs(ctx context.Context, page JobPageRequest) (pagination.Result[protocol.JobRecord], error) {
	if !auth.MustFromContext(ctx).HasPermission("operations.runner_job_list") {
		return pagination.Result[protocol.JobRecord]{}, auth.ErrAuthorizationInvalid
	}
	repo, err := s.jobRepo(ctx)
	if err != nil {
		return pagination.Result[protocol.JobRecord]{}, err
	}
	repo = repo.Where("runner_id = ?", page.RunnerID)
	if page.Status != "" {
		repo = repo.Where("status = ?", page.Status)
	}
	total, err := repo.Count()
	if err != nil {
		return pagination.Result[protocol.JobRecord]{}, err
	}
	page.Normalize()
	rows, err := repo.Order("created_at DESC, id").List(page.Offset(), page.PageSize)
	if err != nil {
		return pagination.Result[protocol.JobRecord]{}, err
	}
	items := make([]protocol.JobRecord, 0, len(rows))
	for _, r := range rows {
		record, err := s.jobRecord(ctx, r)
		if err != nil {
			return pagination.Result[protocol.JobRecord]{}, err
		}
		items = append(items, record)
	}
	return pagination.NewResult(items, total, page.Request), nil
}
