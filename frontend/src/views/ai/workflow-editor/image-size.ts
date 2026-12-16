import type { GenerationModel, ImagePixelLimits, ImageSizing } from '@/service/api/workflows';
import type { Values } from '@/utils/workflow/graph';

export function newImageArguments(models: GenerationModel[]): Values {
  const model = models.find(item => item.default && item.kind === 'image');
  const args: Values = {};
  for (const key of ['size', 'aspect_ratio']) {
    const value = model?.parameters[key]?.default;
    if (typeof value === 'string') args[key] = value;
  }
  return args;
}

export function dimensions(value: string) {
  if (value.length > 32 || !/^[1-9]\d*[x*][1-9]\d*$/.test(value)) return null;
  const [width, height] = value.split(/[x*]/).map(BigInt);
  let a = width;
  let b = height;
  while (b) [a, b] = [b, a % b];
  return { width, height, pixels: width * height, ratio: String(width / a) + ':' + String(height / a) };
}

export function sizeIssue(value: string, limits: ImagePixelLimits): App.I18n.I18nKey | null {
  const d = dimensions(value);
  if (!d) return 'workflow.imageInteger';
  const { width, height, pixels } = d;
  if (width < (limits.min_width ?? 1) || (limits.max_width && width > limits.max_width))
    return 'workflow.imageWidthLimit';
  if (height < (limits.min_height ?? 1) || (limits.max_height && height > limits.max_height))
    return 'workflow.imageHeightLimit';
  if (limits.step && (width % BigInt(limits.step) || height % BigInt(limits.step))) return 'workflow.imageStepLimit';
  if (pixels < (limits.min_pixels ?? 1) || (limits.max_pixels && pixels > limits.max_pixels))
    return 'workflow.imagePixelLimit';
  if (limits.max_aspect && (width > height * BigInt(limits.max_aspect) || height > width * BigInt(limits.max_aspect)))
    return 'workflow.imageRatioLimit';
  return null;
}

export function acceptsSize(value: string, sizing: ImageSizing) {
  return sizing.native?.includes(value) || (sizing.custom && !sizeIssue(value, sizing.limits));
}
