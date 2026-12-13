import { mount } from '@vue/test-utils';
import { NInput, NInputNumber } from 'naive-ui';
import { nextTick } from 'vue';
import { describe, expect, it, vi } from 'vitest';
import SourceCascade from '@/views/ai/workflow-editor/source-cascade.vue';
import type { PickerOption } from '@/views/ai/workflow-editor/labels';

vi.mock('@/locales', () => ({
  $t: (key: string, params?: Record<string, unknown>) => (key === 'workflow.arrayItem' ? `第 ${params?.index} 项` : key)
}));
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));

const options: PickerOption[] = [
  { key: '$input', label: '运行输入', type: 'object' },
  {
    key: '$nodes/n-54f39989',
    label: '附件列表',
    type: 'object',
    children: [
      {
        key: '$nodes/n-54f39989/data',
        label: '数据',
        type: 'object',
        children: [{ key: '$nodes/n-54f39989/data/name', label: '名称', type: 'string' }]
      },
      { key: '$nodes/n-54f39989/total', label: '总数', type: 'number' }
    ]
  }
];
const global = { components: { NInput, NInputNumber } };
const arrayOptions: PickerOption[] = [
  { key: '$input', label: '运行输入', type: 'object' },
  {
    key: '$nodes/n-list',
    label: '账号列表',
    type: 'object',
    children: [
      {
        key: '$nodes/n-list/data_items',
        label: '数据项',
        type: 'array',
        children: [
          {
            key: '$nodes/n-list/data_items/0',
            label: '第 1 项',
            type: 'object',
            arrayBase: '$nodes/n-list/data_items',
            children: [{ key: '$nodes/n-list/data_items/0/id', label: 'ID', type: 'string' }]
          }
        ]
      }
    ]
  }
];

describe('source cascade', () => {
  it('shows display names per level and never leaks raw paths or ids into the DOM', async () => {
    const cascade = mount(SourceCascade, { global, props: { options } });
    expect(cascade.findAll('.cascade-column')).toHaveLength(1);
    expect(cascade.findAll('.cascade-label').map(el => el.text())).toEqual(['运行输入', '附件列表']);
    await cascade.findAll('.cascade-expand')[0].trigger('click');
    expect(cascade.findAll('.cascade-column')).toHaveLength(2);
    expect(cascade.findAll('.cascade-column')[1].text()).toContain('数据');
    expect(cascade.findAll('.cascade-column')[1].text()).toContain('总数');
    await cascade.findAll('.cascade-expand')[1].trigger('click');
    expect(cascade.findAll('.cascade-column')).toHaveLength(3);
    expect(cascade.findAll('.cascade-column')[2].text()).toContain('名称');
    expect(cascade.html()).not.toMatch(/\$nodes|\$input|n-54f39989/);
  });
  it('emits the raw path only through the select event', async () => {
    const cascade = mount(SourceCascade, { global, props: { options } });
    await cascade.findAll('.cascade-label')[1].trigger('click');
    expect(cascade.emitted('select')?.at(-1)).toEqual(['$nodes/n-54f39989']);
  });
  it('filters by node or field name with human-readable result chains', async () => {
    const cascade = mount(SourceCascade, { global, props: { options } });
    await cascade.get('.cascade-search input').setValue('名称');
    const results = cascade.findAll('.cascade-results .cascade-label');
    expect(results.map(el => el.text())).toEqual(['附件列表 · 数据 · 名称']);
    expect(cascade.html()).not.toMatch(/\$nodes|\$input|n-54f39989/);
    await results[0].trigger('click');
    expect(cascade.emitted('select')?.at(-1)).toEqual(['$nodes/n-54f39989/data/name']);
    await cascade.get('.cascade-search input').setValue('附件');
    expect(cascade.findAll('.cascade-results .cascade-label').map(el => el.text())).toEqual([
      '附件列表',
      '附件列表 · 数据',
      '附件列表 · 数据 · 名称',
      '附件列表 · 总数'
    ]);
    await cascade.get('.cascade-search input').setValue('不存在');
    expect(cascade.text()).toContain('workflow.sourceNoMatch');
  });
  it('shows the connect-upstream empty state and closes on Esc', async () => {
    const cascade = mount(SourceCascade, { global, props: { options: [options[0]] } });
    expect(cascade.text()).toContain('workflow.sourceEmpty');
    await cascade.trigger('keydown.esc');
    expect(cascade.emitted('close')).toHaveLength(1);
  });
  it('expands array elements with an index input and rebases deeper paths when the index changes', async () => {
    const cascade = mount(SourceCascade, { global, props: { options: arrayOptions } });
    await cascade.findAll('.cascade-expand')[0].trigger('click');
    await cascade.findAll('.cascade-expand')[1].trigger('click');
    expect(cascade.findAll('.cascade-column')).toHaveLength(3);
    expect(cascade.findAll('.cascade-column')[2].text()).toContain('第 1 项');
    await cascade.findAll('.cascade-expand')[2].trigger('click');
    expect(cascade.findAll('.cascade-column')[3].text()).toContain('ID');
    await cascade.findAll('.cascade-column')[3].findAll('.cascade-label')[0].trigger('click');
    expect(cascade.emitted('select')?.at(-1)).toEqual(['$nodes/n-list/data_items/0/id']);
    await cascade.get('.cascade-index input').setValue('2');
    expect(cascade.findAll('.cascade-column')[2].text()).toContain('第 3 项');
    expect(cascade.findAll('.cascade-column')).toHaveLength(4);
    await cascade.findAll('.cascade-column')[3].findAll('.cascade-label')[0].trigger('click');
    expect(cascade.emitted('select')?.at(-1)).toEqual(['$nodes/n-list/data_items/2/id']);
    expect(cascade.html()).not.toMatch(/\$nodes|\$input|n-list|data_items/);
  });
  it('searches array element chains with the chosen index in user language', async () => {
    const cascade = mount(SourceCascade, { global, props: { options: arrayOptions } });
    await cascade.findAll('.cascade-expand')[0].trigger('click');
    await cascade.findAll('.cascade-expand')[1].trigger('click');
    await cascade.get('.cascade-index input').setValue('4');
    await cascade.get('.cascade-search input').setValue('ID');
    const results = cascade.findAll('.cascade-results .cascade-label');
    expect(results.map(el => el.text())).toEqual(['账号列表 · 数据项 · 第 5 项 · ID']);
    await results[0].trigger('click');
    expect(cascade.emitted('select')?.at(-1)).toEqual(['$nodes/n-list/data_items/4/id']);
  });
  it('titles rows with readable label chains and smooth-scrolls new columns into view', async () => {
    const scrollTo = vi.fn();
    const original = Element.prototype.scrollTo;
    Element.prototype.scrollTo = scrollTo;
    try {
      const cascade = mount(SourceCascade, { global, props: { options } });
      expect(cascade.findAll('.cascade-label').map(el => el.attributes('title'))).toEqual(['运行输入', '附件列表']);
      await cascade.findAll('.cascade-expand')[0].trigger('click');
      await nextTick();
      await nextTick();
      expect(scrollTo).toHaveBeenCalledWith(expect.objectContaining({ behavior: 'smooth' }));
      expect(
        cascade
          .findAll('.cascade-column')[1]
          .findAll('.cascade-label')
          .map(el => el.attributes('title'))
      ).toEqual(['附件列表 · 数据', '附件列表 · 总数']);
      await cascade.findAll('.cascade-expand')[1].trigger('click');
      await nextTick();
      await nextTick();
      expect(cascade.findAll('.cascade-column')[2].get('.cascade-label').attributes('title')).toBe(
        '附件列表 · 数据 · 名称'
      );
      expect(scrollTo).toHaveBeenCalledTimes(2);
      await cascade.get('.cascade-search input').setValue('名称');
      expect(cascade.get('.cascade-results .cascade-label').attributes('title')).toBe('附件列表 · 数据 · 名称');
      expect(cascade.html()).not.toMatch(/\$nodes|\$input|n-54f39989/);
    } finally {
      Element.prototype.scrollTo = original;
    }
  });
});
