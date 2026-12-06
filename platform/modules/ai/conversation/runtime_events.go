package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// runEventPipe distributes events within this process. Persisted events remain
// the source of truth for replay; pending deltas bridge the short batch window.
type runEventPipe struct {
	mu       sync.Mutex
	next     uint64
	pending  []AgentRunEvent
	staged   int
	barrier  chan struct{}
	subs     map[chan AgentRunEvent]struct{}
	stop     chan struct{}
	done     chan struct{}
	flushErr error
	terminal bool
}

func (s *AgentRuntimeService) eventPipe(runID string) *runEventPipe {
	s.eventPipesMu.Lock()
	defer s.eventPipesMu.Unlock()
	if s.eventPipes == nil {
		s.eventPipes = make(map[string]*runEventPipe)
	}
	if p := s.eventPipes[runID]; p != nil {
		return p
	}
	p := &runEventPipe{subs: make(map[chan AgentRunEvent]struct{})}
	s.eventPipes[runID] = p
	return p
}

func (s *AgentRuntimeService) releaseEventPipe(runID string, p *runEventPipe) {
	s.eventPipesMu.Lock()
	defer s.eventPipesMu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if s.eventPipes[runID] == p && p.terminal && len(p.subs) == 0 && len(p.pending) == 0 && p.stop == nil && p.barrier == nil {
		delete(s.eventPipes, runID)
	}
}

func (p *runEventPipe) publishLocked(event AgentRunEvent) {
	for sub := range p.subs {
		select {
		case sub <- event:
		default:
			// A slow client reconnects with its last cursor and replays the batch.
			close(sub)
			delete(p.subs, sub)
		}
	}
}

func (s *AgentRuntimeService) startDeltaStream(ctx context.Context, run *AgentRun) error {
	p := s.eventPipe(run.ID)
	// Use the same row lock as appendEvent so sequence allocation cannot race a
	// state transition. This query occurs once per model turn, not per token.
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked AgentRun
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id=?", run.ID).First(&locked).Error; e != nil {
			return e
		}
		var last uint64
		if e := tx.Model(&AgentRunEvent{}).Where("run_id=?", run.ID).Select("COALESCE(MAX(sequence),0)").Scan(&last).Error; e != nil {
			return e
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.next < last {
			p.next = last
		}
		if p.stop == nil {
			p.stop, p.done = make(chan struct{}), make(chan struct{})
			go s.flushDeltaLoop(context.WithoutCancel(ctx), run, p, p.stop, p.done)
		}
		return p.flushErr
	})
	return err
}

func (s *AgentRuntimeService) emitDelta(ctx context.Context, run *AgentRun, delta string) error {
	return s.emitTextDelta(ctx, run, "run.delta", delta)
}

func (s *AgentRuntimeService) emitReasoningDelta(ctx context.Context, run *AgentRun, delta string) error {
	return s.emitTextDelta(ctx, run, "run.reasoning_delta", delta)
}

// Compaction events use the same persisted cursor and subscriber path as run deltas.
func (s *AgentRuntimeService) emitCompactionEvent(ctx context.Context, run *AgentRun, step *AgentStep, kind string, payload any) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return s.appendEvent(ctx, tx, run, kind, &step.ID, payload)
	})
}

func (s *AgentRuntimeService) emitTextDelta(ctx context.Context, run *AgentRun, kind, delta string) error {
	if delta == "" {
		return nil
	}
	p := s.eventPipe(run.ID)
	for {
		p.mu.Lock()
		if p.barrier == nil {
			break
		}
		barrier := p.barrier
		p.mu.Unlock()
		select {
		case <-barrier:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	defer p.mu.Unlock()
	if p.flushErr != nil {
		return p.flushErr
	}
	p.next++
	body, _ := json.Marshal(map[string]any{"delta": delta})
	event := AgentRunEvent{ID: uuid.NewString(), TenantID: run.TenantID, RunID: run.ID, Sequence: p.next, Type: kind, Payload: body, CreatedAt: time.Now().UTC()}
	p.pending = append(p.pending, event)
	p.publishLocked(event)
	return nil
}

func (s *AgentRuntimeService) flushDeltaLoop(ctx context.Context, run *AgentRun, p *runEventPipe, stop, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			p.mu.Lock()
			needed := len(p.pending) > 0 && p.barrier == nil
			p.mu.Unlock()
			if !needed {
				continue
			}
			flushCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := s.flushDeltas(flushCtx, run)
			cancel()
			if err != nil {
				p.mu.Lock()
				p.flushErr = err
				p.mu.Unlock()
				return
			}
		}
	}
}

func (s *AgentRuntimeService) endDeltaStream(ctx context.Context, run *AgentRun) error {
	p := s.eventPipe(run.ID)
	p.mu.Lock()
	stop, done := p.stop, p.done
	p.stop = nil
	p.done = nil
	p.mu.Unlock()
	if stop != nil {
		close(stop)
		<-done
	}
	flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.flushDeltas(flushCtx, run); err != nil {
		return err
	}
	p.mu.Lock()
	err := p.flushErr
	p.mu.Unlock()
	s.releaseEventPipe(run.ID, p)
	return err
}

func (s *AgentRuntimeService) flushDeltas(ctx context.Context, run *AgentRun) error {
	p := s.eventPipe(run.ID)
	lockedPipe := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked AgentRun
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id=?", run.ID).First(&locked).Error; e != nil {
			return e
		}
		p.mu.Lock()
		if p.barrier != nil {
			p.mu.Unlock()
			return nil
		}
		if len(p.pending) == 0 {
			p.mu.Unlock()
			return nil
		}
		lockedPipe = true
		if e := tx.CreateInBatches(p.pending, 128).Error; e != nil {
			return e
		}
		return nil
	})
	if lockedPipe {
		if err == nil {
			p.pending = nil
		}
		p.mu.Unlock()
	}
	return err
}

func (s *AgentRuntimeService) publishCommittedEvent(ctx context.Context, event AgentRunEvent) {
	go func() {
		readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		var committed AgentRunEvent
		// The row lock waits for the writer's transaction to commit or roll back.
		err := s.db.WithContext(readCtx).Transaction(func(tx *gorm.DB) error {
			var run AgentRun
			if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id=?", event.RunID).First(&run).Error; e != nil {
				return e
			}
			return tx.Where("id=?", event.ID).First(&committed).Error
		})
		p := s.eventPipe(event.RunID)
		p.mu.Lock()
		if p.barrier != nil {
			if err == nil && p.staged > 0 {
				p.pending = p.pending[p.staged:]
			}
			p.staged = 0
			close(p.barrier)
			p.barrier = nil
		}
		if err == nil {
			p.publishLocked(committed)
			if isRunStreamEnd(committed.Type) {
				p.terminal = true
			}
		}
		p.mu.Unlock()
		s.releaseEventPipe(event.RunID, p)
	}()
}

func isRunStreamEnd(kind string) bool {
	switch kind {
	case "run.completed", "run.failed", "run.cancelled", "run.waiting_confirmation", "run.paused":
		return true
	}
	return false
}

func (s *AgentRuntimeService) replayRunEvents(ctx context.Context, runID string, after uint64, send func(AgentRunEvent) error) (uint64, bool, error) {
	cursor := after
	for {
		var rows []AgentRunEvent
		if err := s.db.WithContext(ctx).Where("run_id=? AND sequence>?", runID, cursor).Order("sequence ASC").Limit(200).Find(&rows).Error; err != nil {
			return cursor, false, err
		}
		for _, event := range rows {
			if err := send(event); err != nil {
				return cursor, false, err
			}
			cursor = event.Sequence
			if isRunStreamEnd(event.Type) {
				return cursor, true, nil
			}
		}
		if len(rows) < 200 {
			return cursor, false, nil
		}
	}
}

var errRunStreamClosed = errors.New("run stream closed")

func (s *AgentRuntimeService) addRunSubscriber(runID string) (chan AgentRunEvent, []AgentRunEvent, func()) {
	p := s.eventPipe(runID)
	ch := make(chan AgentRunEvent, 1024)
	p.mu.Lock()
	p.subs[ch] = struct{}{}
	backlog := append([]AgentRunEvent(nil), p.pending...)
	p.mu.Unlock()
	return ch, backlog, func() {
		p.mu.Lock()
		if _, ok := p.subs[ch]; ok {
			delete(p.subs, ch)
			close(ch)
		}
		p.mu.Unlock()
		s.releaseEventPipe(runID, p)
	}
}
