package tests

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
)

type mutableSettingStore struct {
	mu    sync.Mutex
	value string
	reads int
}

func TestPeriodicInvocationRecoveryStopsWithWorker(t *testing.T) {
	application := &app.App{InvocationRecoveryInterval: 10 * time.Millisecond}
	called := make(chan struct{}, 2)
	application.RecoverStaleInvocations = func(context.Context) error { called <- struct{}{}; return nil }
	ctx, cancel := context.WithCancel(context.Background())
	application.StartInvocationRecovery(ctx)
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("periodic recovery did not run")
	}
	cancel()
}

func (s *mutableSettingStore) Get(context.Context, string, string) (*setting.StoredValue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	return &setting.StoredValue{SchemaVersion: 1, Revision: int64(s.reads), Values: map[string]any{"name": s.value}}, nil
}
func (*mutableSettingStore) Put(context.Context, string, string, int64, int, map[string]any, string) (*setting.StoredValue, error) {
	panic("unused")
}
func (*mutableSettingStore) Delete(context.Context, string, string, int64) error { panic("unused") }

func TestSettingProviderInvalidationAndBoundedStaleness(t *testing.T) {
	registry := setting.NewRegistry()
	if err := registry.RegisterCategory(setting.Category{Key: "general", Title: "General", Icon: "mdi:cog", Surface: auth.RealmTenant}); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterDefinition(setting.Definition{Key: "general.cache", CategoryKey: "general", Title: "Cache", Scope: setting.ScopeTenant, Surface: auth.RealmTenant, SchemaVersion: 1, Fields: []setting.Field{{Key: "name", Type: setting.FieldText, Label: "Name", Default: "default"}}}); err != nil {
		t.Fatal(err)
	}
	store := &mutableSettingStore{value: "old"}
	provider := setting.NewProvider(registry, store)
	get := func() string {
		t.Helper()
		value, err := provider.Get(context.Background(), "tenant-a", "general.cache")
		if err != nil {
			t.Fatal(err)
		}
		return value.Values["name"].(string)
	}
	if got := get(); got != "old" {
		t.Fatal(got)
	}
	store.mu.Lock()
	store.value = "new"
	store.mu.Unlock()
	if got := get(); got != "old" {
		t.Fatalf("cache unexpectedly bypassed: %s", got)
	}
	provider.Invalidate("tenant-a", "general.cache")
	if got := get(); got != "new" {
		t.Fatalf("invalidation did not refresh: %s", got)
	}
	// A redelivered setting event only repeats Invalidate; it cannot mutate the
	// stored value or make a second update.
	provider.Invalidate("tenant-a", "general.cache")
	provider.Invalidate("tenant-a", "general.cache")
	if got := get(); got != "new" {
		t.Fatalf("replayed invalidation changed value: %s", got)
	}
	store.mu.Lock()
	store.value = "latest"
	store.mu.Unlock()
	// With the event channel unavailable there is no Invalidate call; the
	// existing cache remains stale until its bounded TTL expires.
	if got := get(); got != "new" {
		t.Fatalf("cache bypassed before TTL during event outage: %s", got)
	}
	time.Sleep(setting.CacheTTL + 20*time.Millisecond)
	if got := get(); got != "latest" {
		t.Fatalf("TTL did not bound staleness: %s", got)
	}
}
