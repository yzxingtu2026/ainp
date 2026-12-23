package setting

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/revision"
)

// StoredValue is the persisted tenant override for one definition.
type StoredValue struct {
	SchemaVersion int
	Revision      int64
	Values        map[string]any
	UpdatedBy     string
}

// ValueStore loads and mutates tenant setting overrides.
type ValueStore interface {
	Get(ctx context.Context, tenantID, settingKey string) (*StoredValue, error)
	Put(ctx context.Context, tenantID, settingKey string, expectedRevision int64, schemaVersion int, values map[string]any, updatedBy string) (*StoredValue, error)
	Delete(ctx context.Context, tenantID, settingKey string, expectedRevision int64) error
}

// ErrRevisionConflict indicates optimistic lock failure.
// Aliased from the public revision package for backward compatibility.
var ErrRevisionConflict = revision.ErrRevisionConflict

// ErrSchemaVersionMismatch indicates stored schema no longer matches code definition.
var ErrSchemaVersionMismatch = fmt.Errorf("setting schema version mismatch")

// Effective is the merged view for one definition.
type Effective struct {
	Definition    Definition
	Values        map[string]any
	Revision      int64
	SchemaVersion int
	Source        string // "default" | "tenant"
}

// Provider merges code defaults with tenant overrides.
type Provider struct {
	registry *Registry
	store    ValueStore
	cipher   SecretCipher
	mu       sync.RWMutex
	cache    map[string]cacheEntry // key: tenantID + "\x00" + settingKey
	version  map[string]uint64
}

// CacheTTL bounds stale reads when cross-process invalidation is delayed.
const CacheTTL = 3 * time.Second

type cacheEntry struct {
	value     *Effective
	expiresAt time.Time
}

func NewProvider(registry *Registry, store ValueStore, ciphers ...SecretCipher) *Provider {
	provider := &Provider{
		registry: registry,
		store:    store,
		cache:    make(map[string]cacheEntry),
		version:  make(map[string]uint64),
	}
	if len(ciphers) > 0 {
		provider.cipher = ciphers[0]
	}
	return provider
}

func cacheKey(tenantID, settingKey string) string {
	return tenantID + "\x00" + settingKey
}

func (p *Provider) Invalidate(tenantID, settingKey string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := cacheKey(tenantID, settingKey)
	delete(p.cache, key)
	p.version[key]++
}

func (p *Provider) SecretCipher() SecretCipher { return p.cipher }

func (p *Provider) Get(ctx context.Context, tenantID, settingKey string) (*Effective, error) {
	return p.get(ctx, tenantID, settingKey, true)
}

// GetFresh reads committed settings without the process cache for execution-time policy checks.
func (p *Provider) GetFresh(ctx context.Context, tenantID, settingKey string) (*Effective, error) {
	return p.get(ctx, tenantID, settingKey, false)
}

// FreshSelect reads a single registered selector for policy projection without
// decrypting any secrets. Older overrides inherit an absent selector's default.
func (p *Provider) FreshSelect(ctx context.Context, tenantID, settingKey, fieldKey string) (string, error) {
	def, err := p.tenantDefinition(tenantID, settingKey)
	if err != nil {
		return "", err
	}
	for _, field := range def.Fields {
		if field.Key != fieldKey || field.Type != FieldSelect {
			continue
		}
		stored, err := p.store.Get(ctx, tenantID, settingKey)
		if err != nil {
			return "", err
		}
		value := field.Default
		if stored != nil {
			if stored.SchemaVersion != def.SchemaVersion {
				return "", ErrSchemaVersionMismatch
			}
			if v, ok := stored.Values[fieldKey]; ok {
				value = v
			}
		}
		if str, ok := value.(string); ok && optionAllowed(field.Options, str) {
			return str, nil
		}
		break
	}
	return "", fmt.Errorf("invalid setting selector: %s.%s", settingKey, fieldKey)
}

func (p *Provider) tenantDefinition(tenantID, settingKey string) (Definition, error) {
	if tenantID == "" {
		return Definition{}, fmt.Errorf("tenant id required")
	}
	def, ok := p.registry.GetDefinition(settingKey)
	if !ok {
		return Definition{}, fmt.Errorf("setting not found: %s", settingKey)
	}
	if def.Scope != ScopeTenant {
		return Definition{}, fmt.Errorf("setting scope %q is not supported by tenant provider: %s", def.Scope, settingKey)
	}
	return def, nil
}

func (p *Provider) get(ctx context.Context, tenantID, settingKey string, useCache bool) (*Effective, error) {
	def, err := p.tenantDefinition(tenantID, settingKey)
	if err != nil {
		return nil, err
	}
	if !useCache {
		return p.load(ctx, tenantID, def)
	}
	key := cacheKey(tenantID, settingKey)
	p.mu.RLock()
	version := p.version[key]
	if cached, ok := p.cache[key]; ok && time.Now().Before(cached.expiresAt) {
		cp := *cached.value
		cp.Values = cloneMap(cached.value.Values)
		p.mu.RUnlock()
		return &cp, nil
	}
	p.mu.RUnlock()

	eff, err := p.load(ctx, tenantID, def)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	if p.version[key] == version {
		p.cache[key] = cacheEntry{value: &Effective{
			Definition: eff.Definition, Values: cloneMap(eff.Values), Revision: eff.Revision,
			SchemaVersion: eff.SchemaVersion, Source: eff.Source,
		}, expiresAt: time.Now().Add(CacheTTL)}
	}
	p.mu.Unlock()
	return eff, nil
}

func (p *Provider) load(ctx context.Context, tenantID string, def Definition) (*Effective, error) {
	stored, err := p.store.Get(ctx, tenantID, def.Key)
	if err != nil {
		return nil, err
	}
	eff := &Effective{Definition: def, SchemaVersion: def.SchemaVersion}
	if stored == nil {
		eff.Values = DefaultValues(def)
		eff.Revision = 0
		eff.Source = "default"
	} else {
		if stored.SchemaVersion != def.SchemaVersion {
			return nil, ErrSchemaVersionMismatch
		}
		// Overrides written before a field existed inherit its default, so
		// adding a required field never invalidates older tenant records.
		eff.Values = DefaultValues(def)
		for k, v := range cloneMap(stored.Values) {
			eff.Values[k] = v
		}
		for _, field := range def.Fields {
			if field.Type != FieldSecret {
				continue
			}
			raw, exists := eff.Values[field.Key]
			if !exists || raw == nil || raw == "" {
				continue
			}
			ciphertext, ok := raw.(string)
			if !ok || p.cipher == nil {
				return nil, ErrSecretUnavailable
			}
			plaintext, decryptErr := p.cipher.Decrypt(ctx, ciphertext, SecretAAD(tenantID, def.Key, field.Key, stored.SchemaVersion))
			if decryptErr != nil || plaintext == "" {
				return nil, ErrSecretUnavailable
			}
			eff.Values[field.Key] = plaintext
		}
		eff.Revision = stored.Revision
		eff.SchemaVersion = stored.SchemaVersion
		eff.Source = "tenant"
	}
	return eff, nil
}

func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = cloneJSONValue(v)
	}
	return out
}
