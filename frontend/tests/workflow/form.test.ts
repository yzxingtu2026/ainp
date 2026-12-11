import { mount } from '@vue/test-utils';
import { NForm, NFormItem, NInput, NInputNumber, NSwitch } from 'naive-ui';
import { describe, expect, it, vi } from 'vitest';
import SchemaForm from '@/views/ai/workflow-editor/schema-form.vue';
import NodeSnapshot from '@/views/ai/workflow-editor/node-snapshot.vue';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));
const global = { components: { NForm, NFormItem, NInput, NInputNumber, NSwitch } };
describe('workflow schema rendering', () => {
  it('renders schema controls, Chinese titles and fallback descriptions and emits exact integer input', async () => {
    const form = mount(SchemaForm, {
      global,
      props: {
        value: {},
        schema: {
          properties: {
            name: { type: 'string', title: '联系人' },
            amount: { type: 'integer', description: 'Item count' },
            flag: { type: 'boolean' },
            mode: { enum: ['a', 'b'] },
            options: { type: 'object' },
            tags: { type: 'array' }
          }
        }
      }
    });
    expect(form.text()).toContain('联系人');
    expect(form.text()).toContain('amount');
    expect(form.text()).toContain('Item count');
    expect(form.findAll('textarea')).toHaveLength(2);
    await form.find('input[inputmode="numeric"]').setValue('9007199254740993');
    expect(form.emitted('change')?.at(-1)).toEqual([{ amount: 9007199254740993n }]);
  });
  it('renders output titles and falls back to the original field key', () => {
    const view = mount(NodeSnapshot, {
      props: {
        record: {
          id: 'r',
          node_id: 'n',
          status: 'succeeded',
          started_at: '',
          input_json: {},
          output_json: { amount: 1, other: 2 }
        },
        output: { properties: { amount: { title: '金额' }, other: { description: 'Legacy output' } } }
      }
    });
    expect(view.text()).toContain('Legacy output');
    expect(view.findAll('dt').map(x => x.text())).toEqual(['金额', 'other']);
  });
});
