import { describe, expect, it } from 'vitest';
import { panelConfigSchema, validDraft } from '@/views/ai/workflow-editor/catalog';
import { panelConfigFixture } from './panel-config-fixture';

const node = (graph: ReturnType<typeof panelConfigFixture>['graph'], id: string) =>
  graph.nodes.find(item => item.id === id)!;

describe('panel config schema identity hiding', () => {
  it('hides action_id, arguments and mapping for action nodes while keeping config values valid', () => {
    const { catalog, graph } = panelConfigFixture();
    const schema = panelConfigSchema(node(graph, 'echo'), catalog);
    expect(Object.keys(schema.properties ?? {})).toEqual([]);
    expect(schema.required ?? []).toEqual([]);
    expect(node(graph, 'echo').config).toEqual({
      action_id: 'demo.echo',
      arguments: { text: '原值' },
      mapping: { text: '$input/msg' }
    });
    expect(validDraft(graph, catalog)).toBe(true);
  });
  it('always hides the connector identity triple, with or without a resolved capability', () => {
    const { catalog, graph } = panelConfigFixture();
    const unresolved = panelConfigSchema(node(graph, 'call'), catalog);
    expect(Object.keys(unresolved.properties ?? {})).toEqual(['arguments', 'mapping']);
    expect(unresolved.required ?? []).toEqual([]);
    const resolved: typeof catalog = {
      ...catalog,
      previews: {
        merchant: [
          {
            name: 'lookup',
            description: '查询',
            input_schema: { type: 'object', properties: { id: { type: 'string' } } },
            risk: 'low',
            fingerprint: 'abc',
            side_effect: 'external'
          }
        ]
      }
    };
    const schema = panelConfigSchema(node(graph, 'call'), resolved);
    expect(Object.keys(schema.properties ?? {})).toEqual([]);
    expect(node(graph, 'call').config.connector_code).toBe('merchant');
  });
  it('hides agent identity fields and keeps the JSON fallback out of identity keys', () => {
    const { catalog, graph } = panelConfigFixture();
    const schema = panelConfigSchema(node(graph, 'bot'), catalog);
    expect(Object.keys(schema.properties ?? {})).toEqual([]);
    const config = node(graph, 'bot').config;
    expect(Object.keys(config.arguments as Record<string, unknown>)).toEqual(['message']);
    expect(config.agent_code).toBe('helper');
    expect(config.agent_version).toBe(2);
  });
});

describe('action-bound extension nodes', () => {
  it('projects the bound action input schema so arguments leave the generic panel', () => {
    const { catalog, graph } = panelConfigFixture();
    const schema = panelConfigSchema(node(graph, 'read'), catalog);
    expect(Object.keys(schema.properties ?? {})).toEqual(['waive_confirmation']);
    expect(validDraft(graph, catalog)).toBe(true);
  });
  it('accepts literal, templated and mapped page URLs but rejects missing or non-http addresses', () => {
    const { catalog, graph } = panelConfigFixture();
    const read = node(graph, 'read');
    read.config = { mapping: { url: '$input/msg' } };
    expect(validDraft(graph, catalog)).toBe(true);
    read.config = { arguments: { url: 'https://example.com/${$input/msg}' } };
    expect(validDraft(graph, catalog)).toBe(true);
    read.config = { arguments: { url: 'ftp://example.com' } };
    expect(validDraft(graph, catalog)).toBe(false);
    read.config = { arguments: { mode: 'article' } };
    expect(validDraft(graph, catalog)).toBe(false);
    read.config = { mapping: { url: '$input/gone' } };
    expect(validDraft(graph, catalog)).toBe(false);
  });
});
