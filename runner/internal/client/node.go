package client

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	p "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/runner/internal/exec"
	"github.com/yzxingtu2026/ainp/runner/internal/workdir"
)

type Node struct {
	Client    *Client
	Name      string
	Labels    []string
	Dirs      workdir.Store
	Limits    exec.Limits
	Heartbeat time.Duration
	Executor  exec.Executor
}

// ParseLabels preserves the first occurrence and case of each declared label.
func ParseLabels(raw string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	var labels []string
	seen := make(map[string]bool)
	for part := range strings.SplitSeq(raw, ",") {
		label := strings.TrimSpace(part)
		if label == "" || !utf8.ValidString(label) || utf8.RuneCountInString(label) > 64 {
			return nil, errors.New("--labels 的每个标签须为 1 至 64 个有效字符")
		}
		if !seen[label] {
			seen[label] = true
			labels = append(labels, label)
			if len(labels) > 32 {
				return nil, errors.New("--labels 最多允许 32 个不同的标签")
			}
		}
	}
	return labels, nil
}

type output func([]byte) (int, error)

func (w output) Write(b []byte) (int, error) { return w(b) }

// Run stops polling on shutdown. A claim already sent is treated as in flight:
// its bounded lease and terminal acknowledgement survive cancellation of poll.
func (n Node) Run(shutdown context.Context) error {
	h := p.Handshake{ProtocolVersion: p.ProtocolVersion}
	var ack p.Acknowledgement
	if err := retry(shutdown, func() error {
		return n.Client.post(shutdown, p.DeclarePath, p.Declare{Handshake: h, Name: n.Name, Capacity: 1, Labels: n.Labels}, &ack)
	}); err != nil {
		return err
	}
	if ack.RunnerID == "" || ack.ProtocolVersion != h.ProtocolVersion {
		return errors.New("声明握手失败，请升级节点")
	}
	hb := p.Heartbeat{Handshake: h, RunnerID: ack.RunnerID}
	logging.Info(shutdown, "节点已注册", "runner_id", hb.RunnerID)
	live, stop := context.WithCancelCause(context.Background())
	poll, cancelPoll := context.WithCancel(shutdown)
	defer cancelPoll()
	heartDone := make(chan struct{})
	go func() {
		err := n.heartbeats(live, hb)
		stop(err)
		cancelPoll()
		close(heartDone)
	}()
	defer func() { stop(nil); <-heartDone }()
	for poll.Err() == nil {
		var jobs p.PollResult
		err := retry(poll, func() error { return n.Client.post(poll, p.PollPath, p.Poll{Heartbeat: hb}, &jobs) })
		if poll.Err() != nil {
			break
		}
		if errors.Is(err, unavailable) {
			// A stale heartbeat after a network outage makes poll unavailable. A
			// fresh authenticated heartbeat revives the node unless it was revoked.
			if err := n.beat(poll, hb); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		for _, id := range jobs.JobIDs {
			if poll.Err() != nil {
				break
			}
			claim := p.Claim{Heartbeat: hb, JobID: id}
			var job p.ClaimedJob
			// A lost claim response has no recoverable lease ID. Never rerun the job.
			err := n.Client.post(live, p.ClaimPath, claim, &job)
			if errors.Is(err, conflict) {
				continue
			}
			if errors.Is(err, retryable) || errors.Is(err, rejected) || errors.Is(err, unavailable) {
				pause(poll, time.Second)
				break
			}
			if err != nil {
				return err
			}
			if err = n.finish(live, claim, job); err != nil {
				logging.Warn(live, "作业交接失败", "job_id", id, "error", err)
				switch {
				case errors.Is(err, conflict), errors.Is(err, sequence), errors.Is(err, rejected), errors.Is(err, context.DeadlineExceeded):
					// This lease cannot be resumed. Never replay the command.
				case errors.Is(err, unavailable):
					if err := n.beat(poll, hb); err != nil {
						return err
					}
				default:
					return err
				}
			}
		}
	}
	return context.Cause(live)
}

func (n Node) heartbeats(ctx context.Context, hb p.Heartbeat) error {
	for pause(ctx, n.Heartbeat) {
		if err := n.beat(ctx, hb); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (n Node) beat(ctx context.Context, hb p.Heartbeat) error {
	var ack p.Acknowledgement
	err := retry(ctx, func() error { return n.Client.post(ctx, p.HeartbeatPath, hb, &ack) })
	if err != nil {
		return err
	}
	if ack.RunnerID != hb.RunnerID || ack.ProtocolVersion != hb.ProtocolVersion {
		return errors.New("心跳握手失败，请升级节点")
	}
	return nil
}

// Request derives the executor's local view from authenticated claim fields.
func (n Node) Request(job p.ClaimedJob) (exec.Request, error) {
	dir, err := n.Dirs.Prepare(job.TenantID, job.UserID, job.Workdir)
	if err != nil {
		return exec.Request{}, err
	}
	return exec.Request{Command: job.Command, Env: job.Env, Workdir: dir, Timeout: time.Until(job.Deadline), Limits: n.Limits}, nil
}

func (n Node) finish(live context.Context, claim p.Claim, job p.ClaimedJob) error {
	if job.JobID != claim.JobID || job.LeaseID == "" || job.Deadline.IsZero() || job.LeaseExpiresAt.IsZero() {
		return errors.New("领取响应缺少租约")
	}
	lease := p.Lease{Claim: claim, LeaseID: job.LeaseID}
	expiry := job.LeaseExpiresAt
	if job.Deadline.Before(expiry) {
		expiry = job.Deadline
	}
	ctx, cancel := context.WithDeadline(live, expiry)
	defer cancel()
	req, err := n.Request(job)
	// os/exec copies stdout and stderr concurrently. Serialize the entire
	// request/ack exchange because both streams share a single lease cursor.
	var streamMu sync.Mutex
	var streamErr error
	var seq int64
	writer := func(stream string) output {
		return func(data []byte) (int, error) {
			streamMu.Lock()
			defer streamMu.Unlock()
			if streamErr != nil {
				return 0, streamErr
			}
			frame := p.Chunk{Lease: lease, Stream: stream, Sequence: seq + 1, Data: string(data)}
			var ack p.StreamAck
			ambiguous := false
			err := retry(ctx, func() error {
				err := n.Client.post(ctx, p.StreamPath, frame, &ack)
				// This node is the only writer for this lease and issues one frame at a time.
				if ambiguous && errors.Is(err, sequence) {
					return nil
				}
				if errors.Is(err, retryable) {
					ambiguous = true
				}
				if err == nil && ack.Sequence != frame.Sequence {
					return sequence
				}
				return err
			})
			if err != nil {
				// Wait may mask a rejected frame with a simultaneous child exit.
				streamErr = err
				cancel()
				return 0, err
			}
			if !ack.LeaseExpiresAt.IsZero() {
				expiry = ack.LeaseExpiresAt
			}
			seq++
			return len(data), nil
		}
	}
	exitCode := 1
	if err == nil {
		exitCode, err = n.Executor.Run(ctx, req, writer("stdout"), writer("stderr"))
		if streamErr != nil {
			return streamErr
		}
		if err != nil {
			return err
		}
	}
	if job.Deadline.Before(expiry) {
		expiry = job.Deadline
	}
	terminal, cancelTerminal := context.WithDeadline(live, expiry)
	defer cancelTerminal()
	frame := p.Terminal{Lease: lease, Sequence: seq + 1, ExitCode: exitCode}
	var ack p.StreamAck
	err = retry(terminal, func() error { return n.Client.post(terminal, p.TerminalPath, frame, &ack) })
	if err == nil && ack.Sequence != frame.Sequence {
		return sequence
	}
	return err
}
