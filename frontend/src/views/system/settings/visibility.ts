export function normalizeValue(value: unknown) {
  if (Array.isArray(value)) return [...value].map(String).sort();
  return value ?? null;
}

export function fieldVisible(
  fields: Api.Setting.Field[],
  values: Record<string, unknown>,
  key: string,
  allowed?: Set<string>
): boolean {
  const seen = new Map<string, boolean>();
  function visible(name: string): boolean {
    if (seen.has(name)) return seen.get(name)!;
    const field = fields.find(item => item.key === name);
    if (!field || (allowed && !allowed.has(name))) return false;
    const when = field.visible_when;
    if (!when) return true;
    seen.set(name, false);
    const conditions = 'any_of' in when ? when.any_of : [when];
    const result = conditions.some(condition => {
      if (!visible(condition.field)) return false;
      const actual = Object.prototype.hasOwnProperty.call(values, condition.field)
        ? values[condition.field]
        : fields.find(item => item.key === condition.field)?.default;
      const candidates = condition.eq === undefined ? condition.in : [condition.eq];
      return candidates?.some(value => JSON.stringify(normalizeValue(value)) === JSON.stringify(normalizeValue(actual)));
    });
    seen.set(name, result);
    return result;
  }
  return visible(key);
}
