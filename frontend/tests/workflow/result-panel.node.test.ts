import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  accordion,
  defaultExpanded,
  expansionTransition,
  panelSource,
  panelState
} from '../../src/utils/workflow/result-panel';
import type { NodeRun } from '../../src/service/api/workflows';

const row = (status: string, id = 'nr'): NodeRun =>
  ({ id, node_id: 'n1', status, started_at: '2026-12-12T00:00:00Z', input_json: {}, output_json: {} }) as NodeRun;

test('three states: no run hides, a run collapses, expansion and input open the body', () => {
  assert.equal(panelState({}), 'hidden');
  assert.equal(panelState({ record: null, skipped: false }), 'hidden');
  assert.equal(panelState({ record: row('succeeded') }), 'collapsed');
  assert.equal(panelState({ skipped: true }), 'collapsed');
  assert.equal(panelState({ record: row('succeeded'), expanded: true }), 'expanded');
  assert.equal(panelState({ input: true }), 'expanded');
  assert.equal(panelState({ pending: true }), 'collapsed');
  assert.equal(panelState({ pending: true, expanded: true }), 'expanded');
});

test('failed runs expand by default while success and skip stay collapsed', () => {
  assert.equal(defaultExpanded('failed'), true);
  assert.equal(defaultExpanded('succeeded'), false);
  assert.equal(defaultExpanded('cancelled'), false);
  assert.equal(defaultExpanded('skipped'), false);
  assert.equal(defaultExpanded(undefined), false);
});

test('accordion keeps at most one expanded panel and toggles the open one closed', () => {
  assert.equal(accordion('', 'a'), 'a');
  assert.equal(accordion('a', 'b'), 'b');
  assert.equal(accordion('a', 'a'), '');
});

test('expansion transitions fire only on terminal changes and keep manual choices otherwise', () => {
  assert.equal(expansionTransition(undefined, row('failed')), 'expand');
  assert.equal(expansionTransition(row('running'), row('failed')), 'expand');
  assert.equal(expansionTransition(row('running'), row('succeeded')), 'collapse');
  assert.equal(expansionTransition(row('running'), row('cancelled')), 'collapse');
  assert.equal(expansionTransition(undefined, row('running')), null);
  assert.equal(expansionTransition(row('failed'), row('failed')), null);
  assert.equal(expansionTransition(row('succeeded', 'old'), row('succeeded', 'new')), 'collapse');
  assert.equal(expansionTransition(row('succeeded'), undefined), null);
});

test('source tags map debug, draft and published runs', () => {
  assert.equal(panelSource('node_debug'), 'debug');
  assert.equal(panelSource('draft_debug'), 'draft');
  assert.equal(panelSource('manual'), 'published');
  assert.equal(panelSource(undefined), '');
});
