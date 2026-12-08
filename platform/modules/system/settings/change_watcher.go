package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	"gorm.io/gorm"
)

// Each process reads the committed outbox fact independently. Normal outbox
// handlers are claimed by one dispatcher and therefore cannot broadcast cache
// invalidation to every API instance and worker.
type ChangeWatcher struct {
	db       *gorm.DB
	provider *setting.Provider
	seen     map[string]time.Time
}

const changePollInterval = time.Second
const changeReplayWindow = 30 * time.Second

func NewChangeWatcher(db *gorm.DB, provider *setting.Provider) *ChangeWatcher {
	return &ChangeWatcher{db: db, provider: provider, seen: make(map[string]time.Time)}
}

func (w *ChangeWatcher) Start(ctx context.Context) {
	if w == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(changePollInterval)
		defer ticker.Stop()
		for {
			if err := w.poll(ctx); err != nil {
				logging.Error(ctx, "setting change replay failed", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (w *ChangeWatcher) poll(ctx context.Context) error {
	now := time.Now().UTC()
	var events []outbox.Event
	if err := w.db.WithContext(ctx).Model(&outbox.Event{}).
		Where("event_type = ? AND created_at >= ?", SettingChangedEvent, now.Add(-changeReplayWindow)).
		Order("created_at, id").Find(&events).Error; err != nil {
		return err
	}
	for _, event := range events {
		if _, ok := w.seen[event.ID]; ok {
			continue
		}
		var payload settingChangedPayload
		if err := json.Unmarshal(event.PayloadJSON, &payload); err != nil {
			return fmt.Errorf("decode setting change event %s: %w", event.ID, err)
		}
		if event.TenantID == "" || payload.Key == "" || (payload.Operation != setting.ChangeUpdated && payload.Operation != setting.ChangeReset) {
			return fmt.Errorf("invalid setting change event %s", event.ID)
		}
		w.provider.Invalidate(event.TenantID, payload.Key)
		w.seen[event.ID] = event.CreatedAt
	}
	for id, created := range w.seen {
		if created.Before(now.Add(-changeReplayWindow)) {
			delete(w.seen, id)
		}
	}
	return nil
}
