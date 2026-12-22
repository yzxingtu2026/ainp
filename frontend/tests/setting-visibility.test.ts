import { describe, expect, it } from 'vitest';
import { fieldVisible } from '@/views/system/settings/visibility';

function field(key: string, value: string | boolean, condition?: Api.Setting.VisibleWhen): Api.Setting.Field {
  return { key, type: 'select', label: key, default: value, required: false, visible_when: condition };
}

describe('setting visibility', () => {
  const fields = [
    field('enabled', true),
    field('provider', 'bocha', { field: 'enabled', eq: true }),
    field('read_provider', 'builtin', { field: 'enabled', eq: true }),
    field('key', '', {
      any_of: [
        { field: 'provider', eq: 'aliyun' },
        { field: 'read_provider', in: ['aliyun'] }
      ]
    })
  ];
  it('shows the shared key for either provider and respects hidden ancestors', () => {
    expect(fieldVisible(fields, {}, 'key')).toBe(false);
    for (const values of [
      { provider: 'aliyun' },
      { read_provider: 'aliyun' },
      { provider: 'aliyun', read_provider: 'aliyun' }
    ]) {
      expect(fieldVisible(fields, values, 'key')).toBe(true);
      expect(fieldVisible(fields, { ...values, enabled: false }, 'key')).toBe(false);
    }
  });
  it('rejects a cycle and still evaluates independent alternatives', () => {
    const cycle = field('enabled', true, { field: 'key', eq: '' });
    expect(fieldVisible([cycle, ...fields.slice(1)], { provider: 'aliyun' }, 'key')).toBe(false);
    expect(fieldVisible([cycle, fields[1], field('read_provider', 'aliyun'), fields[3]], {}, 'key')).toBe(true);
  });
});
