import assert from 'node:assert/strict';
import { test } from 'node:test';
import { panelConfigSchema, validDraft } from '../../src/views/ai/workflow-editor/catalog';
import { panelConfigFixture } from './panel-config-fixture';

test('identity config keys stay hidden in panels while config values keep the draft valid', () => {
  const { catalog, graph } = panelConfigFixture();
  const byId = (id: string) => graph.nodes.find(item => item.id === id)!;
  assert.deepEqual(Object.keys(panelConfigSchema(byId('echo'), catalog).properties ?? {}), []);
  assert.deepEqual(Object.keys(panelConfigSchema(byId('call'), catalog).properties ?? {}), ['arguments', 'mapping']);
  assert.deepEqual(Object.keys(panelConfigSchema(byId('bot'), catalog).properties ?? {}), []);
  assert.equal(byId('echo').config.action_id, 'demo.echo');
  assert.equal(byId('call').config.fingerprint, 'abc');
  assert.equal(byId('bot').config.agent_code, 'helper');
  assert.equal(validDraft(graph, catalog), true);
});
