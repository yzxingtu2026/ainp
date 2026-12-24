import { getRgb } from '@sa/color';

/** WCAG 相对亮度（sRGB） */
export function getRelativeLuminance(color: string): number {
  const { r, g, b } = getRgb(color);
  const channel = (value: number) => {
    const c = value / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b);
}

/** WCAG 对比度（1 ~ 21） */
export function getContrastRatio(first: string, second: string): number {
  const l1 = getRelativeLuminance(first);
  const l2 = getRelativeLuminance(second);
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
}

/** 前景色按 alpha 叠加到背景色，返回 rgb() 字符串 */
export function blendColor(foreground: string, background: string, alpha: number): string {
  const fg = getRgb(foreground);
  const bg = getRgb(background);
  const mix = (a: number, b: number) => Math.round(a * alpha + b * (1 - alpha));
  return `rgb(${mix(fg.r, bg.r)}, ${mix(fg.g, bg.g)}, ${mix(fg.b, bg.b)})`;
}
