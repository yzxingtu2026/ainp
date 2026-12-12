import assert from 'node:assert/strict';
import { test } from 'node:test';
import { buildSettingUpdatePayload } from '../../src/views/system/settings/secret-state';
import { executionPolicy } from './execution-policy-fixture';

test('saving a hidden deletion switch preserves its stored boolean for the server policy', () => {
  const values = { allow_write: false, allow_destructive: true };
  const payload = buildSettingUpdatePayload(executionPolicy, values, {}, new Set());
  assert.deepEqual(payload.values, values);
  assert.equal(payload.hasSecretFields, false);
});
