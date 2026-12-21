// The registry is authoritative for both execution and discovery. Keep the
// provider's order for display, never use it to break ties.
export function selectedTypes(types: Api.AI.ProviderType[], protocols: string[] = []) {
  return protocols.flatMap(protocol => types.filter(type => type.protocol === protocol));
}

export function executionTypes(types: Api.AI.ProviderType[], modelType: string) {
  return types.filter(type => type.model_types.includes(modelType));
}

export function preferredProtocol(types: Api.AI.ProviderType[], explicit?: string): string | null {
  if (explicit && types.some(type => type.protocol === explicit)) return explicit;
  if (types.some(type => type.protocol === 'openai_compatible')) return 'openai_compatible';
  return types.length === 1 ? types[0].protocol : null;
}

export function protocolOptions(types: Api.AI.ProviderType[]) {
  return types.map(type => ({ label: type.name, value: type.protocol }));
}

export function providerConfig(types: Api.AI.ProviderType[], config: Record<string, unknown> = {}) {
  const keys = new Set(types.flatMap(type => type.config_schema?.map(field => field.key) || []));
  return Object.fromEntries(Object.entries(config).filter(([key]) => keys.has(key)));
}

export function audioCapabilities(kind: string) {
  if (kind !== 'speech' && kind !== 'audio') return null;
  return {
    input_modalities: ['text'],
    output_modalities: ['audio'],
    features: [kind === 'speech' ? 'speech_synthesis' : 'audio_generation'],
    structured_output_strategies: []
  };
}
