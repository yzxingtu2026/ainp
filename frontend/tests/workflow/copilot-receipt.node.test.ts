import assert from 'node:assert/strict';
import test from 'node:test';
import { workflowReceipt } from '../../src/utils/workflow/copilot-receipt';

test('only completed workflow mutations open or refresh a canvas', () => {
  const data = { code: 'shop', edit_path: '/ai/workflows/shop/edit', revision: 2, dry_run: false };
  const tool = 'action__workflow_apply';
  const success = { status: 'completed', data };
  assert.equal(workflowReceipt(tool, success)?.revision, 2);
  for (const status of ['queued', 'failed', 'cancelled', 'confirmation_required']) {
    assert.equal(workflowReceipt(tool, { ...success, status }), undefined);
  }
  for (const error_category of ['confirmation_rejected', 'confirmation_cancelled', 'deferred_for_confirmation']) {
    assert.equal(workflowReceipt(tool, { status: 'failed', error_category, data }), undefined);
  }
  for (const changed of [{ dry_run: true }, { revision: -1 }, { edit_path: 'https://other.invalid' }]) {
    assert.equal(workflowReceipt(tool, { ...success, data: { ...data, ...changed } }), undefined);
  }
  assert.equal(workflowReceipt('action__other', success), undefined);
});
