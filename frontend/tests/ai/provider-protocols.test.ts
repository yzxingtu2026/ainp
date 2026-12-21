import { describe, expect, it } from 'vitest';
import { executionTypes, preferredProtocol, providerConfig, selectedTypes } from '@/views/ai/models/protocols';

function type(protocol: string, model_types: string[], key?: string): Api.AI.ProviderType {
  return {
    protocol,
    name: protocol,
    model_types,
    model_discovery: !model_types.includes('video'),
    config_schema: key ? [{ key, type: 'string', required: false }] : null
  };
}

const registry = [
  type('openai', ['chat', 'image', 'embedding']),
  type('anthropic', ['chat']),
  type('ark_video', ['video'], 'video_profile'),
  type('openai_compatible', ['chat', 'image', 'embedding'], 'models_path'),
  type('openrouter_image', ['image'])
];

describe('model provider protocol selection', () => {
  it('keeps explicit pins and never guesses between unrelated protocols', () => {
    const available = selectedTypes(registry, ['ark_video', 'openai', 'openai_compatible', 'openrouter_image']);
    expect(preferredProtocol(executionTypes(available, 'image'))).toBe('openai_compatible');
    expect(preferredProtocol(executionTypes(available, 'image'), 'openrouter_image')).toBe('openrouter_image');
    expect(preferredProtocol(executionTypes(available, 'video'), 'openai')).toBe('ark_video');
    expect(preferredProtocol(executionTypes(registry.slice(0, 2), 'chat'))).toBeNull();
    expect(preferredProtocol(executionTypes(registry.slice(0, 2), 'video'))).toBeNull();
  });

  it('preserves configuration from retained protocols only', () => {
    const config = { models_path: '/models', video_profile: 'ark' };
    expect(providerConfig(registry, config)).toEqual(config);
    expect(providerConfig(selectedTypes(registry, ['ark_video']), config)).toEqual({ video_profile: 'ark' });
    expect(providerConfig(selectedTypes(registry, ['openai']), config)).toEqual({});
  });
});
