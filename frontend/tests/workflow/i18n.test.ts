import { describe, expect, it } from 'vitest';
import { $t, setLocale } from '@/locales';

describe('workflow binding locale messages', () => {
  it('compiles the literal @ shortcut in binding guidance and placeholders', () => {
    for (const locale of ['zh-CN', 'en-US'] as const) {
      setLocale(locale);
      expect(() => $t('workflow.pathGuidance')).not.toThrow();
      expect(() => $t('workflow.literalPlaceholder')).not.toThrow();
      expect($t('workflow.pathGuidance')).toContain('@');
      expect($t('workflow.literalPlaceholder')).toContain('@');
    }
  });
});
