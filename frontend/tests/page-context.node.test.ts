import assert from 'node:assert/strict';
import test from 'node:test';
import {
  capturePageContext,
  preparePageContextRun,
  registerPageContextProvider
} from '../src/composables/page-context';

test('fallback sends only versioned route identity for downstream pages', () => {
  const route = { name: 'example_orders', meta: { backendMenuId: 'example.orders' } };
  assert.deepEqual(capturePageContext(route), {
    schema_version: '1.0',
    page_type: 'example.orders',
    route_name: 'example_orders',
    mode: 'list'
  });
  assert.equal(capturePageContext({ name: 'home' })?.page_type, 'home');
  assert.equal(capturePageContext({ name: 'invalid/route' }), undefined);
});

test('dedicated providers keep priority and old feedback stays bound to its owner', () => {
  const envelope: Api.AI.PageContextEnvelope = {
    schema_version: '1.0',
    page_type: 'workflow.editor',
    route_name: 'ai_workflow-editor',
    mode: 'edit',
    resource_refs: [{ resource_type: 'workflow', resource_id: '42', revision: '2' }]
  };
  let prepares = 0;
  let captures = 0;
  const remove = registerPageContextProvider(
    () => {
      captures += 1;
      return envelope;
    },
    () => {
      prepares += 1;
      return () => {};
    }
  );
  try {
    const snapshot = capturePageContext({ name: envelope.route_name })!;
    assert.deepEqual(snapshot, envelope);
    snapshot.resource_refs![0].revision = 'mutated';
    assert.equal(envelope.resource_refs![0].revision, '2');
    const fallback = capturePageContext({ name: 'example_orders' });
    assert.equal(fallback?.page_type, 'example.orders');
    assert.equal(preparePageContextRun(fallback, false), undefined);
    assert.equal(prepares, 0);
    const owned = capturePageContext();
    const previousCaptures = captures;
    assert.equal(typeof preparePageContextRun(owned, false), 'function');
    assert.equal(captures, previousCaptures);
    assert.equal(prepares, 1);
  } finally {
    remove();
  }
  assert.equal(capturePageContext(), undefined);
});
