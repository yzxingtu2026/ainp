import { expect, it } from 'vitest';
import { draftTopologyValid } from '../../src/utils/workflow/draft-run';
import { readyDraft } from './draft-run.fixture';

it('rejects incomplete drafts while accepting executable saved graphs', () => {
  expect(draftTopologyValid(readyDraft)).toBe(true);
  expect(draftTopologyValid({ ...readyDraft, edges: [] })).toBe(false);
  expect(draftTopologyValid({ ...readyDraft, nodes: readyDraft.nodes.slice(1), edges: [] })).toBe(false);
  expect(draftTopologyValid({ ...readyDraft, edges: [...readyDraft.edges, { source: 'step', target: 'step' }] })).toBe(
    false
  );
});
