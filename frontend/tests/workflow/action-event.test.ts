import { mount } from '@vue/test-utils';
import { NAlert, NButton, NForm, NFormItem, NInput, NInputNumber, NSelect, NSpace, NSwitch, NTree } from 'naive-ui';
import { describe, expect, it, vi } from 'vitest';
import ActionEventPanel from '@/views/ai/workflow-editor/action-event-panel.vue';
import AppSelect from '@/components/common/app-select.vue';
import { describe as describeNode, upstream, validDraft } from '@/views/ai/workflow-editor/catalog';
import type { Catalog } from '@/service/api/workflows';
import type { Graph, Values } from '@/utils/workflow/graph';
import {
  defaultMapping,
  deriveEventOutput,
  eventCandidates,
  eventPaths,
  scannableEventConfig,
  validEventConfig,
  validEventPath
} from '@/utils/workflow/action-event';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));

const triggerSchema = {
  type: 'object',
  required: ['action_id'],
  properties: {
    action_id: { type: 'string' },
    filters: { type: 'object' },
    mapping: { type: 'object' },
    allow_workflow: { type: 'boolean' }
  }
};
const catalog: Catalog = {
  node_types: [
    {
      id: 'trigger.action_event',
      title: '动作事件',
      category: 'trigger',
      config_schema: triggerSchema,
      output_schema: { type: 'object' }
    },
    {
      id: 'action',
      title: '执行动作',
      category: 'action',
      config_schema: { type: 'object', required: ['action_id'], properties: { action_id: { type: 'string' } } },
      output_schema: { type: 'object' }
    }
  ],
  actions: [
    {
      action_id: 'workflow.create',
      name: '创建工作流',
      capability: 'workflow',
      workflow_candidate: true,
      input_schema: { properties: { code: { type: 'string', title: '编码' } } },
      output_schema: {
        properties: { id: { type: 'string' }, revision: { type: 'integer' }, nested: { type: 'object' } }
      },
      event_trigger_candidate: true,
      event_fields: { resource: true, input: ['code'], output: ['id', 'revision', 'a/b~c'] }
    },
    {
      action_id: 'workflow.get',
      name: '读取工作流',
      capability: 'workflow',
      workflow_candidate: true,
      input_schema: null,
      output_schema: null
    }
  ]
};
const source = catalog.actions[0];

describe('action event helpers', () => {
  it('filters candidates by event_trigger_candidate', () => {
    expect(eventCandidates(catalog).map(action => action.action_id)).toEqual(['workflow.create']);
  });
  it('generates escaped legal paths from event fields plus resource references', () => {
    const values = eventPaths(source).map(option => option.value);
    expect(values).toContain('$input');
    expect(values).toContain('$input/input/code');
    expect(values).toContain('$input/output/id');
    expect(values).toContain('$input/output/a~1b~0c');
    expect(values).toContain('$input/resource_id');
    expect(values).toContain('$input/resource_type');
  });
  it('aligns path validation with the server validPath rules', () => {
    expect(validEventPath('$input')).toBe(true);
    expect(validEventPath('$input/output/id')).toBe(true);
    expect(validEventPath('$input/')).toBe(false);
    expect(validEventPath('$input//id')).toBe(false);
    expect(validEventPath('$nodes/start/id')).toBe(false);
    expect(validEventPath('input/id')).toBe(false);
    expect(validEventPath('$input/' + 'x'.repeat(510))).toBe(false);
    expect(validEventPath(42)).toBe(false);
  });
  it('builds the default mapping, renaming reserved names and reporting counts', () => {
    expect(defaultMapping(source)).toEqual({
      mapping: {
        resource_id: '$input/resource_id',
        resource_type: '$input/resource_type',
        record: '$input/output/id',
        revision: '$input/output/revision',
        'a/b~c': '$input/output/a~1b~0c'
      },
      renamed: 1,
      skipped: 0
    });
    const unsafe = {
      ...source,
      event_fields: { input: [], output: ['id', 'record', 'doc_id', 'access_token', 'password', 'revision'] }
    };
    expect(defaultMapping(unsafe)).toEqual({
      mapping: {
        record: '$input/output/id',
        doc_ref: '$input/output/doc_id',
        access_token_value: '$input/output/access_token',
        revision: '$input/output/revision'
      },
      renamed: 3,
      skipped: 2
    });
  });
  it('reserves room for declared resources when default outputs collide or exceed the row limit', () => {
    const fields = ['resource_type', ...Array.from({ length: 64 }, (_, i) => 'field' + i)];
    const action = { ...source, event_fields: { resource: true, output: fields } };
    const { mapping, skipped } = defaultMapping(action);
    expect(Object.keys(mapping)).toHaveLength(64);
    expect(mapping.resource_type).toBe('$input/resource_type');
    expect(mapping.resource_id).toBe('$input/resource_id');
    expect(skipped).toBe(3);
    expect(validEventConfig({ action_id: action.action_id, mapping }, catalog)).toBe(true);
  });
  it('derives trigger output properties from mapping keys with best-effort types', () => {
    const output = deriveEventOutput(
      {
        action_id: 'workflow.create',
        mapping: {
          id: '$input/output/id',
          code: '$input/input/code',
          ref: '$input/resource_id',
          nested: '$input/output/nested',
          custom: '$input/output/unknown'
        }
      },
      catalog
    );
    expect(output.type).toBe('object');
    expect(output.properties?.id).toEqual({ type: 'string' });
    expect(output.properties?.code).toEqual({ type: 'string', title: '编码' });
    expect(output.properties?.ref).toEqual({ type: 'string' });
    expect(output.properties?.nested).toEqual({});
    expect(output.properties?.custom).toEqual({});
    expect(deriveEventOutput({ action_id: 'workflow.create' }, catalog).properties).toEqual({});
  });
  it('validates trigger configs against candidates, paths, keys and size limits', () => {
    expect(validEventConfig({ action_id: 'workflow.create' }, catalog)).toBe(true);
    expect(validEventConfig({ action_id: 'workflow.create', mapping: {} }, catalog)).toBe(true);
    expect(validEventConfig({ action_id: 'workflow.get' }, catalog)).toBe(false);
    expect(validEventConfig({ action_id: 'workflow.create', mapping: { bad: '$nodes/start/id' } }, catalog)).toBe(
      false
    );
    expect(validEventConfig({ action_id: 'workflow.create', mapping: { '': '$input' } }, catalog)).toBe(false);
    expect(validEventConfig({ action_id: 'workflow.create', filters: { '$input//x': 1 } }, catalog)).toBe(false);
    expect(
      validEventConfig({ action_id: 'workflow.create', filters: { '$input/input/code': 'x'.repeat(1024) } }, catalog)
    ).toBe(false);
  });
  it('treats event paths and compare values as data, not config keys or environment references', () => {
    expect(
      validEventConfig({ action_id: 'workflow.create', filters: { '$input/resource_id': 'record-1' } }, catalog)
    ).toBe(true);
    expect(
      validEventConfig(
        { action_id: 'workflow.create', filters: { '$input/input/code': 'https://example.org/x' } },
        catalog
      )
    ).toBe(true);
    expect(
      validEventConfig(
        { action_id: 'workflow.create', filters: { '$input/output/id': 'dd81ca63-e48a-4127-b0d1-802286214e36' } },
        catalog
      )
    ).toBe(true);
    expect(
      scannableEventConfig({
        action_id: 'workflow.create',
        filters: { '$input/resource_id': 'x' },
        mapping: { a: '$input' }
      })
    ).toEqual({
      action_id: 'workflow.create'
    });
  });
  it('type-checks compare values against event field types and validates reference mappings independently of their destination name', () => {
    expect(validEventConfig({ action_id: 'workflow.create', filters: { '$input/output/revision': 2 } }, catalog)).toBe(
      true
    );
    expect(
      validEventConfig({ action_id: 'workflow.create', filters: { '$input/output/revision': 'abc' } }, catalog)
    ).toBe(false);
    expect(
      validEventConfig({ action_id: 'workflow.create', filters: { '$input/output/revision': 1.5 } }, catalog)
    ).toBe(false);
    expect(validEventConfig({ action_id: 'workflow.create', filters: { '$input/input/code': 3 } }, catalog)).toBe(
      false
    );
    expect(
      validEventConfig({ action_id: 'workflow.create', mapping: { resource_id: '$input/resource_id' } }, catalog)
    ).toBe(true);
    expect(validEventConfig({ action_id: 'workflow.create', mapping: { resource_id: 'literal' } }, catalog)).toBe(
      false
    );
    expect(validEventConfig({ action_id: 'workflow.create', mapping: { record: '$input/output/id' } }, catalog)).toBe(
      true
    );
  });
});

describe('catalog integration', () => {
  const graph: Graph = {
    schema_version: 1,
    nodes: [
      {
        id: 'start',
        type: 'trigger.action_event',
        config: { action_id: 'workflow.create', mapping: { doc: '$input/output/id', code: '$input/input/code' } },
        position: { x: 0, y: 0 }
      },
      { id: 'next', type: 'action', config: { action_id: 'workflow.get' }, position: { x: 1, y: 0 } }
    ],
    edges: [{ source: 'start', target: 'next' }]
  };
  it('enumerates mapping keys as downstream binding paths and reacts to mapping changes', () => {
    const values = upstream(graph, 'next', catalog).map(option => option.value);
    expect(values).toContain('$nodes/start/doc');
    expect(values).toContain('$nodes/start/code');
    const changed: Graph = {
      ...graph,
      nodes: [
        {
          ...graph.nodes[0],
          config: { action_id: 'workflow.create', mapping: { revision: '$input/output/revision' } }
        },
        graph.nodes[1]
      ]
    };
    const next = upstream(changed, 'next', catalog).map(option => option.value);
    expect(next).toContain('$nodes/start/revision');
    expect(next).not.toContain('$nodes/start/doc');
  });
  it('keeps the generic output schema for other node types', () => {
    expect(describeNode(graph.nodes[1], catalog).output).toEqual({ type: 'object' });
  });
  it('blocks invalid trigger drafts and accepts valid ones', () => {
    expect(validDraft(graph, catalog)).toBe(true);
    const resourceFilter: Graph = {
      ...graph,
      nodes: [
        {
          ...graph.nodes[0],
          config: { action_id: 'workflow.create', filters: { '$input/resource_id': 'https://example.org/record' } }
        },
        graph.nodes[1]
      ]
    };
    expect(validDraft(resourceFilter, catalog)).toBe(true);
    const stale: Graph = {
      ...graph,
      nodes: [{ ...graph.nodes[0], config: { action_id: 'workflow.get' } }, graph.nodes[1]]
    };
    expect(validDraft(stale, catalog)).toBe(false);
    const badPath: Graph = {
      ...graph,
      nodes: [
        { ...graph.nodes[0], config: { action_id: 'workflow.create', mapping: { doc: '$nodes/next/id' } } },
        graph.nodes[1]
      ]
    };
    expect(validDraft(badPath, catalog)).toBe(false);
  });
});

describe('action event panel', () => {
  const global = {
    components: { NAlert, NButton, NForm, NFormItem, NInput, NInputNumber, NSpace, NSwitch, NTree }
  };
  function mountPanel(value: Values, disabled = false) {
    return mount(ActionEventPanel, { global, props: { schema: triggerSchema, value, catalog, disabled } });
  }
  function buttons(wrapper: ReturnType<typeof mountPanel>, text: string) {
    return wrapper.findAllComponents(NButton).filter(button => button.text() === text);
  }
  it('offers only candidates with name and id, and flags stale actions with a reselect entry', async () => {
    const wrapper = mountPanel({ action_id: 'workflow.create' });
    const select = wrapper.findAllComponents(AppSelect)[0];
    expect(select.props('options')).toEqual([{ label: '创建工作流 · workflow.create', value: 'workflow.create' }]);
    await select.vm.$emit('update:value', 'workflow.create');
    expect(wrapper.emitted('change')).toBeUndefined();
    const stale = mountPanel({ action_id: 'workflow.retired' });
    expect(stale.findComponent(NFormItem).props('validationStatus')).toBe('error');
    expect(stale.findComponent(NFormItem).props('feedback')).toBe('workflow.eventSourceInvalid');
    expect(stale.findAllComponents(AppSelect)[0].props('options')).toContainEqual({
      label: 'workflow.retired',
      value: 'workflow.retired',
      disabled: true
    });
  });
  it('shows the event field tree for the selected action', () => {
    const wrapper = mountPanel({ action_id: 'workflow.create' });
    const tree = wrapper.findComponent(NTree).props('data') as { key: string; children: { key: string }[] }[];
    expect(tree.map(node => node.key)).toEqual(['$input/input', '$input/output', 'resource']);
    expect(tree[1].children.map(node => node.key)).toContain('$input/output/a~1b~0c');
    expect(mountPanel({}).findComponent(NTree).exists()).toBe(false);
  });
  it('edits structured filter rows with typed values and flags illegal paths', async () => {
    const wrapper = mountPanel({ action_id: 'workflow.create', filters: { '$input/input/code': 'orders' } });
    const pathSelect = wrapper.findAllComponents(AppSelect)[1];
    expect(pathSelect.props('value')).toBe('$input/input/code');
    const valueInput = wrapper.findAllComponents(NInput).find(input => input.props('value') === 'orders');
    expect(valueInput).toBeTruthy();
    await valueInput!.vm.$emit('update:value', 'draft');
    expect(wrapper.emitted('change')?.at(-1)).toEqual([
      { action_id: 'workflow.create', filters: { '$input/input/code': 'draft' } }
    ]);
    await wrapper.setProps({ value: wrapper.emitted('change')!.at(-1)![0] as Values });
    await buttons(wrapper, 'workflow.eventAddFilter')[0].trigger('click');
    const selects = wrapper.findAllComponents(AppSelect);
    await selects[2].vm.$emit('update:value', '$input/output/id');
    expect(wrapper.emitted('change')?.at(-1)).toEqual([
      { action_id: 'workflow.create', filters: { '$input/input/code': 'draft', '$input/output/id': '' } }
    ]);
    await selects[2].vm.$emit('update:value', '$nodes/start/id');
    expect(wrapper.text()).toContain('workflow.eventPathInvalid');
    const removes = buttons(wrapper, 'common.delete');
    await removes[1].trigger('click');
    expect(wrapper.emitted('change')?.at(-1)).toEqual([
      { action_id: 'workflow.create', filters: { '$input/input/code': 'draft' } }
    ]);
    await buttons(wrapper, 'common.delete')[0].trigger('click');
    expect(wrapper.emitted('change')?.at(-1)).toEqual([{ action_id: 'workflow.create' }]);
  });
  it('warns on empty mapping and applies the explicit default mapping', async () => {
    const wrapper = mountPanel({ action_id: 'workflow.create' });
    expect(wrapper.findComponent(NAlert).text()).toContain('workflow.eventMappingEmpty');
    await buttons(wrapper, 'workflow.eventDefaultMapping')[0].trigger('click');
    const emitted = wrapper.emitted('change')?.at(-1)?.[0] as Values;
    expect(emitted.mapping).toEqual(defaultMapping(source).mapping);
    await wrapper.setProps({ value: emitted });
    expect(wrapper.findComponent(NAlert).exists()).toBe(false);
    expect(
      wrapper.findAllComponents(NInput).filter(input => input.props('placeholder') === 'workflow.eventMappingKey')
    ).toHaveLength(5);
    expect(wrapper.text()).toContain('workflow.eventDefaultMappingNotice');
  });
  it('explains an empty default and preserves the manual mapping for an action without resources', async () => {
    const wrapper = mountPanel({ action_id: source.action_id, mapping: { payload: '$input' } });
    const noFields = { ...source, event_fields: {} };
    await wrapper.setProps({ catalog: { ...catalog, actions: [noFields] } });
    expect(eventPaths(noFields).map(path => path.value)).not.toContain('$input/resource_id');
    expect(
      wrapper
        .findComponent(NTree)
        .props('data')
        ?.map(node => node.key)
    ).not.toContain('resource');
    const info = vi.fn();
    vi.stubGlobal('$message', { info });
    try {
      await buttons(wrapper, 'workflow.eventDefaultMapping')[0].trigger('click');
      expect(info).toHaveBeenCalledWith('workflow.eventNoDefaultMapping');
      expect(wrapper.emitted('change')).toBeUndefined();
    } finally {
      vi.unstubAllGlobals();
    }
  });
  it('adds, renames and removes mapping rows and flags duplicate keys', async () => {
    const wrapper = mountPanel({ action_id: 'workflow.create', mapping: { doc: '$input/output/id' } });
    await buttons(wrapper, 'workflow.eventAddMapping')[0].trigger('click');
    const keyInputs = wrapper
      .findAllComponents(NInput)
      .filter(input => input.props('placeholder') === 'workflow.eventMappingKey');
    await keyInputs[1].vm.$emit('update:value', 'ref');
    const pathSelects = wrapper.findAllComponents(AppSelect);
    await pathSelects[2].vm.$emit('update:value', '$input/resource_id');
    expect(wrapper.emitted('change')?.at(-1)).toEqual([
      { action_id: 'workflow.create', mapping: { doc: '$input/output/id', ref: '$input/resource_id' } }
    ]);
    await keyInputs[1].vm.$emit('update:value', 'doc');
    expect(wrapper.text()).toContain('workflow.eventKeyDuplicate');
    await buttons(wrapper, 'common.delete')[1].trigger('click');
    expect(wrapper.emitted('change')?.at(-1)).toEqual([
      { action_id: 'workflow.create', mapping: { doc: '$input/output/id' } }
    ]);
  });
  it('accepts resource-reference mapping keys and filter paths', () => {
    const wrapper = mountPanel({
      action_id: 'workflow.create',
      mapping: { resource_id: '$input/resource_id' },
      filters: { '$input/resource_id': 'x' }
    });
    expect(wrapper.text()).not.toContain('workflow.eventKeyForbidden');
    expect(wrapper.text()).not.toContain('workflow.eventPathInvalid');
    expect(wrapper.text()).not.toContain('workflow.eventValueInvalid');
  });
  it('clears filters and mapping when the source action changes', async () => {
    const extended: Catalog = {
      ...catalog,
      actions: [
        ...catalog.actions,
        { ...source, action_id: 'workflow.update', name: '更新工作流', event_fields: { input: [], output: ['title'] } }
      ]
    };
    const wrapper = mount(ActionEventPanel, {
      global,
      props: {
        schema: triggerSchema,
        value: {
          action_id: 'workflow.create',
          filters: { '$input/input/code': 'orders' },
          mapping: { doc: '$input/output/id' }
        },
        catalog: extended
      }
    });
    await wrapper.findAllComponents(AppSelect)[0].vm.$emit('update:value', 'workflow.update');
    expect(wrapper.emitted('change')?.at(-1)).toEqual([{ action_id: 'workflow.update' }]);
    await wrapper.setProps({ value: wrapper.emitted('change')!.at(-1)![0] as Values });
    expect(
      wrapper.findAllComponents(NInput).filter(input => input.props('placeholder') === 'workflow.eventMappingKey')
    ).toHaveLength(0);
  });
  it('resets the compare value when the path switches to another field type', async () => {
    const wrapper = mountPanel({ action_id: 'workflow.create', filters: { '$input/input/code': 'orders' } });
    await wrapper.findAllComponents(AppSelect)[1].vm.$emit('update:value', '$input/output/revision');
    expect(wrapper.emitted('change')?.at(-1)).toEqual([
      { action_id: 'workflow.create', filters: { '$input/output/revision': 0 } }
    ]);
  });
  it('keeps the last parseable value and flags invalid JSON or type-mismatched text', async () => {
    const wrapper = mountPanel({ action_id: 'workflow.create', filters: { '$input/output/revision': 2 } });
    const integerInput = wrapper.findAllComponents(NInput).find(input => input.props('value') === '2');
    expect(integerInput).toBeTruthy();
    await integerInput!.vm.$emit('update:value', 'abc');
    expect(wrapper.emitted('change')?.at(-1)).toEqual([
      { action_id: 'workflow.create', filters: { '$input/output/revision': 'abc' } }
    ]);
    expect(wrapper.text()).toContain('workflow.eventValueInvalid');
    expect(validEventConfig(wrapper.emitted('change')!.at(-1)![0] as Values, catalog)).toBe(false);
    await integerInput!.vm.$emit('update:value', '3');
    expect(wrapper.emitted('change')?.at(-1)).toEqual([
      { action_id: 'workflow.create', filters: { '$input/output/revision': 3 } }
    ]);
    expect(wrapper.text()).not.toContain('workflow.eventValueInvalid');
  });
  it('requires a source path once a mapping key is set and blocks the draft', async () => {
    const wrapper = mountPanel({ action_id: 'workflow.create' });
    await buttons(wrapper, 'workflow.eventAddMapping')[0].trigger('click');
    const keyInput = wrapper
      .findAllComponents(NInput)
      .find(input => input.props('placeholder') === 'workflow.eventMappingKey');
    await keyInput!.vm.$emit('update:value', 'ref');
    expect(wrapper.emitted('change')?.at(-1)).toEqual([{ action_id: 'workflow.create', mapping: { ref: '' } }]);
    expect(wrapper.text()).toContain('workflow.eventMappingPathRequired');
    expect(validEventConfig(wrapper.emitted('change')!.at(-1)![0] as Values, catalog)).toBe(false);
  });
  // 挂载 32 行 filter + 64 行 mapping 的重型面板，CI 慢机上超过默认 5s
  it('caps filter rows at 32 and mapping rows at 64', async () => {
    const filters = Object.fromEntries(Array.from({ length: 32 }, (_, index) => ['$input/input/f' + index, 'x']));
    const wrapper = mountPanel({ action_id: 'workflow.create', filters });
    expect(buttons(wrapper, 'workflow.eventAddFilter')[0].props('disabled')).toBe(true);
    const mapping = Object.fromEntries(Array.from({ length: 64 }, (_, index) => ['k' + index, '$input/output/id']));
    const full = mountPanel({ action_id: 'workflow.create', mapping });
    expect(buttons(full, 'workflow.eventAddMapping')[0].props('disabled')).toBe(true);
  }, 20000);
  it('preserves unknown config keys, toggles allow_workflow and resyncs rows on external changes', async () => {
    const wrapper = mountPanel({ action_id: 'workflow.create', custom_flag: true });
    await wrapper.findComponent(NSwitch).vm.$emit('update:value', true);
    expect(wrapper.emitted('change')?.at(-1)).toEqual([
      { action_id: 'workflow.create', custom_flag: true, allow_workflow: true }
    ]);
    await wrapper.setProps({ value: { action_id: 'workflow.create', mapping: { code: '$input/input/code' } } });
    const keyInputs = wrapper
      .findAllComponents(NInput)
      .filter(input => input.props('placeholder') === 'workflow.eventMappingKey');
    expect(keyInputs.map(input => input.props('value'))).toEqual(['code']);
  });
  it('disables editing in readonly mode', () => {
    const wrapper = mountPanel(
      {
        action_id: 'workflow.create',
        filters: { '$input/input/code': 'orders' },
        mapping: { doc: '$input/output/id' }
      },
      true
    );
    expect(wrapper.findAllComponents(AppSelect).every(select => select.findComponent(NSelect).props('disabled'))).toBe(
      true
    );
    expect(wrapper.findAllComponents(NInput).every(input => input.props('disabled'))).toBe(true);
    expect(wrapper.findAllComponents(NSwitch).every(item => item.props('disabled'))).toBe(true);
    expect(buttons(wrapper, 'workflow.eventAddMapping')[0].props('disabled')).toBe(true);
    expect(buttons(wrapper, 'workflow.eventDefaultMapping')[0].props('disabled')).toBe(true);
  });
});
