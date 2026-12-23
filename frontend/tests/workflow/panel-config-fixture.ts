import type { Catalog } from '@/service/api/workflows';
import type { Graph } from '@/utils/workflow/graph';

export function panelConfigFixture(): { catalog: Catalog; graph: Graph } {
  const catalog: Catalog = {
    node_types: [
      {
        id: 'trigger.manual',
        title: '手动触发',
        category: 'trigger',
        config_schema: { type: 'object' },
        output_schema: { type: 'object', properties: { msg: { type: 'string' } } }
      },
      {
        id: 'action',
        title: '执行动作',
        category: 'action',
        config_schema: {
          type: 'object',
          required: ['action_id'],
          properties: { action_id: { type: 'string' }, arguments: { type: 'object' }, mapping: { type: 'object' } }
        },
        output_schema: { type: 'object' }
      },
      {
        id: 'connector.call',
        title: '调用连接器',
        category: 'action',
        config_schema: {
          type: 'object',
          required: ['connector_code', 'capability', 'fingerprint'],
          properties: {
            connector_code: { type: 'string' },
            capability: { type: 'string' },
            fingerprint: { type: 'string' },
            arguments: { type: 'object' },
            mapping: { type: 'object' }
          }
        },
        output_schema: { type: 'object' }
      },
      {
        id: 'agent',
        title: '智能体',
        category: 'ai',
        config_schema: {
          type: 'object',
          required: ['agent_code'],
          properties: {
            agent_code: { type: 'string' },
            agent_version: { type: 'integer' },
            arguments: { type: 'object', properties: { message: { type: 'string' } } },
            mapping: { type: 'object' }
          }
        },
        output_schema: { type: 'object' }
      },
      {
        id: 'ai.web_read',
        title: '阅读网页',
        category: 'action',
        config_schema: {
          type: 'object',
          properties: {
            waive_confirmation: { type: 'boolean' },
            arguments: {
              type: 'object',
              properties: {
                url: { type: 'string', maxLength: 4096 },
                mode: { type: 'string', enum: ['article', 'full'] }
              }
            },
            mapping: { type: 'object' }
          }
        },
        input_schema: {
          type: 'object',
          required: ['url'],
          properties: {
            url: { type: 'string', title: '网页地址', maxLength: 4096 },
            mode: { type: 'string', title: '阅读模式', enum: ['article', 'full'] }
          }
        },
        output_schema: { type: 'object', properties: { markdown: { type: 'string' } } }
      }
    ],
    actions: [
      {
        action_id: 'demo.echo',
        name: '回声',
        capability: 'demo',
        workflow_candidate: true,
        input_schema: { type: 'object', properties: { text: { type: 'string', title: '文本' } } },
        output_schema: { type: 'object' }
      }
    ]
  };
  const graph: Graph = {
    schema_version: 1,
    nodes: [
      {
        id: 'start',
        type: 'trigger.manual',
        config: { input_schema: { type: 'object', properties: { msg: { type: 'string', title: '消息' } } } },
        position: { x: 0, y: 0 }
      },
      {
        id: 'echo',
        type: 'action',
        config: { action_id: 'demo.echo', arguments: { text: '原值' }, mapping: { text: '$input/msg' } },
        position: { x: 200, y: 0 }
      },
      {
        id: 'call',
        type: 'connector.call',
        config: { connector_code: 'merchant', capability: 'lookup', fingerprint: 'abc', arguments: {}, mapping: {} },
        position: { x: 400, y: 0 }
      },
      {
        id: 'bot',
        type: 'agent',
        config: { agent_code: 'helper', agent_version: 2, arguments: { message: '你好' } },
        position: { x: 600, y: 0 }
      },
      {
        id: 'read',
        type: 'ai.web_read',
        config: { arguments: { url: 'https://example.com/docs', mode: 'article' } },
        position: { x: 800, y: 0 }
      }
    ],
    edges: [
      { source: 'start', target: 'echo' },
      { source: 'start', target: 'read' }
    ]
  };
  return { catalog, graph };
}
