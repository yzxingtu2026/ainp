import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import StatusTag from '@/components/common/status-tag.vue';
import { STATUS_KINDS, codeSetItemKind, codeSetSemanticKind, statusKindOf } from '@/components/common/status-tag';
import type { StatusKind } from '@/components/common/status-tag';
import { renderStatusTag, useStatusTag } from '@/hooks/common/status-tag';

vi.mock('@/locales', () => ({ $t: (key: string) => key.split('.').pop() }));

const TypedStatusTag = StatusTag as unknown as new () => {
  $props: { kind: StatusKind; label?: string; i18nKey?: string; dot?: boolean; size?: string; icon?: string };
};

function mountTag(props: Record<string, unknown> = {}) {
  return mount(TypedStatusTag, {
    props: { kind: 'success', label: '已启用', ...props },
    global: { stubs: { Icon: true } }
  });
}

describe('StatusTag rendering', () => {
  it('renders a dot and text together (dual channel) by default', () => {
    const wrapper = mountTag();
    expect(wrapper.find('.status-tag__dot').exists()).toBe(true);
    expect(wrapper.find('.status-tag__label').text()).toBe('已启用');
  });

  it('hides the dot when dot=false but keeps the text', () => {
    const wrapper = mountTag({ dot: false });
    expect(wrapper.find('.status-tag__dot').exists()).toBe(false);
    expect(wrapper.find('.status-tag__label').text()).toBe('已启用');
  });

  it('applies the kind modifier class for every kind', () => {
    for (const kind of STATUS_KINDS) {
      const wrapper = mountTag({ kind });
      expect(wrapper.find(`.status-tag--${kind}`).exists()).toBe(true);
    }
  });

  it('defaults to small size and supports size pass-through', () => {
    expect(mountTag().find('.status-tag--small').exists()).toBe(true);
    expect(mountTag({ size: 'tiny' }).find('.status-tag--tiny').exists()).toBe(true);
    expect(mountTag({ size: 'medium' }).find('.status-tag--medium').exists()).toBe(true);
    expect(mountTag({ size: 'large' }).find('.status-tag--large').exists()).toBe(true);
  });

  it('defines CSS metrics for every size variant', () => {
    const source = readFileSync(
      path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../src/components/common/status-tag.vue'),
      'utf8'
    );
    for (const size of ['tiny', 'small', 'medium', 'large']) {
      expect(source).toMatch(new RegExp(`\\.status-tag--${size}\\s*\\{[^}]*height:`));
    }
  });

  it('resolves i18nKey through $t when label is absent', () => {
    const wrapper = mountTag({ label: undefined, i18nKey: 'page.account.enabled' });
    expect(wrapper.find('.status-tag__label').text()).toBe('enabled');
  });

  it('prefers an explicit label over i18nKey', () => {
    const wrapper = mountTag({ label: '自定义', i18nKey: 'page.account.enabled' });
    expect(wrapper.find('.status-tag__label').text()).toBe('自定义');
  });

  it('renders a default slot over the computed label', () => {
    const wrapper = mount(TypedStatusTag, {
      props: { kind: 'info', label: 'fallback' },
      slots: { default: '插槽文本' },
      global: { stubs: { Icon: true } }
    });
    expect(wrapper.find('.status-tag__label').text()).toBe('插槽文本');
  });

  it('does not expose color/bordered/type props', () => {
    const wrapper = mountTag();
    const root = wrapper.find('.status-tag');
    expect(root.attributes('type')).toBeUndefined();
    expect(root.attributes('bordered')).toBeUndefined();
    expect(root.attributes('color')).toBeUndefined();
  });
});

describe('statusKindOf baseline mapping', () => {
  it('maps the baseline semantic table', () => {
    expect(statusKindOf('activation', 'enabled')).toBe('success');
    expect(statusKindOf('activation', 'disabled')).toBe('neutral');
    expect(statusKindOf('presence', 'online')).toBe('success');
    expect(statusKindOf('presence', 'offline')).toBe('neutral');
    expect(statusKindOf('health', 'healthy')).toBe('success');
    expect(statusKindOf('health', 'unhealthy')).toBe('danger');
    expect(statusKindOf('run', 'running')).toBe('processing');
    expect(statusKindOf('run', 'succeeded')).toBe('success');
    expect(statusKindOf('run', 'failed')).toBe('danger');
    expect(statusKindOf('run', 'cancelled')).toBe('neutral');
    expect(statusKindOf('risk', 'high')).toBe('danger');
    expect(statusKindOf('risk', 'medium')).toBe('warning');
    expect(statusKindOf('source', 'builtin')).toBe('info');
    expect(statusKindOf('source', 'custom')).toBe('neutral');
    expect(statusKindOf('delivery', 'delivered')).toBe('success');
    expect(statusKindOf('delivery', 'pending')).toBe('warning');
    expect(statusKindOf('logLevel', 'error')).toBe('danger');
    expect(statusKindOf('auditResult', 'success')).toBe('success');
    expect(statusKindOf('auditResult', 'failure')).toBe('danger');
  });

  it('falls back to neutral for unknown values', () => {
    expect(statusKindOf('activation', 'mystery')).toBe('neutral');
    expect(statusKindOf('activation', null)).toBe('neutral');
    expect(statusKindOf('activation', undefined)).toBe('neutral');
    expect(statusKindOf('activation', 'toString')).toBe('neutral');
    expect(statusKindOf('activation', 'constructor')).toBe('neutral');
    expect(statusKindOf('activation', '__proto__')).toBe('neutral');
  });
});

describe('CodeSet adapter mapping', () => {
  it('maps backend semantics to kinds', () => {
    expect(codeSetSemanticKind('success')).toBe('success');
    expect(codeSetSemanticKind('warning')).toBe('warning');
    expect(codeSetSemanticKind('danger')).toBe('danger');
    expect(codeSetSemanticKind('info')).toBe('info');
    expect(codeSetSemanticKind('default')).toBe('neutral');
    expect(codeSetSemanticKind('muted')).toBe('neutral');
    expect(codeSetSemanticKind(undefined)).toBe('neutral');
  });

  it('renders in-progress values as processing regardless of semantic', () => {
    expect(codeSetItemKind({ value: 'running', semantic: 'info' })).toBe('processing');
    expect(codeSetItemKind({ value: 'processing', semantic: 'info' })).toBe('processing');
    expect(codeSetItemKind({ value: 'published', semantic: 'success' })).toBe('success');
    expect(codeSetItemKind(undefined)).toBe('neutral');
  });
});

describe('column helpers', () => {
  it('renderStatusTag resolves kind and label per row', () => {
    const render = renderStatusTag<{ status: string }>(
      row => statusKindOf('activation', row.status),
      row => row.status
    );
    const wrapper = mount({ render: () => render({ status: 'enabled' }) }, { global: { stubs: { Icon: true } } });
    expect(wrapper.find('.status-tag--success').exists()).toBe(true);
    expect(wrapper.find('.status-tag__label').text()).toBe('enabled');
  });

  it('useStatusTag binds a domain', () => {
    const { kindOf, renderTag } = useStatusTag('presence');
    expect(kindOf('online')).toBe('success');
    expect(kindOf('offline')).toBe('neutral');
    const wrapper = mount({ render: () => renderTag('online', '在线') }, { global: { stubs: { Icon: true } } });
    expect(wrapper.find('.status-tag--success').exists()).toBe(true);
    expect(wrapper.find('.status-tag__label').text()).toBe('在线');
  });
});

describe('semantic palette AA contrast', () => {
  const cssPath = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../src/styles/css/status-tag.css');
  const css = readFileSync(cssPath, 'utf8');

  function block(selector: string): string {
    const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    const match = css.match(new RegExp(`${escaped}\\s*\\{`));
    if (!match) throw new Error(`missing rule ${selector}`);
    const open = css.indexOf('{', match.index);
    const close = css.indexOf('}', open);
    return css.slice(open + 1, close);
  }

  function triplet(source: string, name: string): [number, number, number] {
    const match = source.match(new RegExp(`${name}:\\s*([\\d.]+)\\s+([\\d.]+)\\s+([\\d.]+)`));
    if (!match) throw new Error(`missing token ${name}`);
    return [Number(match[1]), Number(match[2]), Number(match[3])];
  }

  function alpha(source: string): number {
    const match = source.match(/--status-tag-tint-alpha:\s*([\d.]+)/);
    if (!match) throw new Error('missing tint alpha');
    return Number(match[1]);
  }

  function luminance([r, g, b]: [number, number, number]): number {
    const channel = (value: number) => {
      const c = value / 255;
      return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
    };
    return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b);
  }

  function contrast(fg: [number, number, number], bg: [number, number, number]): number {
    const l1 = luminance(fg);
    const l2 = luminance(bg);
    return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
  }

  function blend(fg: [number, number, number], bg: [number, number, number], a: number): [number, number, number] {
    return [
      Math.round(fg[0] * a + bg[0] * (1 - a)),
      Math.round(fg[1] * a + bg[1] * (1 - a)),
      Math.round(fg[2] * a + bg[2] * (1 - a))
    ];
  }

  const schemes: { name: string; selector: string; container: [number, number, number] }[] = [
    { name: 'light', selector: ':root', container: [255, 255, 255] },
    { name: 'dark', selector: 'html.dark', container: [28, 28, 28] }
  ];

  for (const scheme of schemes) {
    it(`meets WCAG AA (>= 4.5:1) for every kind in ${scheme.name} mode`, () => {
      const source = block(scheme.selector);
      const tintAlpha = alpha(source);
      for (const kind of STATUS_KINDS) {
        const base = triplet(source, `--status-tag-${kind}-color`);
        const text = triplet(source, `--status-tag-${kind}-text-color`);
        const background = blend(base, scheme.container, tintAlpha);
        const ratio = contrast(text, background);
        expect(ratio, `${scheme.name}/${kind} contrast ${ratio.toFixed(2)}`).toBeGreaterThanOrEqual(4.5);
      }
    });
  }

  it('keeps the kind set frozen', () => {
    expect([...STATUS_KINDS].sort()).toEqual(['danger', 'info', 'neutral', 'processing', 'success', 'warning']);
  });
});
