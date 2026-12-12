import type { Values } from './graph';
import { isObject, migrateBranch, writeJson } from './graph';

export const operatorGroups = {
  general: ['eq', 'ne', 'empty', 'not_empty'],
  number: ['gt', 'gte', 'lt', 'lte'],
  text: ['contains', 'not_contains', 'starts_with', 'ends_with'],
  boolean: ['is_true', 'is_false']
} as const;
export type Operator = (typeof operatorGroups)[keyof typeof operatorGroups][number];
export type BranchRule = { left: string; operator: Operator; right?: unknown };
const operators: readonly string[] = Object.values(operatorGroups).flat();
export const ruleLimit = 16;
export const hasRight = (op: Operator) => !['empty', 'not_empty', 'is_true', 'is_false'].includes(op);
export const isOperator = (op: unknown): op is Operator => typeof op === 'string' && operators.includes(op);
export const newRule = (): BranchRule => ({ left: '', operator: 'is_true' });

export function editableRules(config: Values): BranchRule[] {
  const { rules } = migrateBranch(config);
  return Array.isArray(rules) && rules.length
    ? rules.map(rule => {
        if (!isObject(rule)) return newRule();
        return {
          left: typeof rule.left === 'string' ? rule.left : '',
          operator: isOperator(rule.operator) ? rule.operator : 'is_true',
          ...(Object.hasOwn(rule, 'right') ? { right: rule.right } : {})
        };
      })
    : [newRule()];
}

export function validBranch(raw: Values, validPath: (path: unknown) => boolean): boolean {
  const config = migrateBranch(raw);
  if (Object.keys(config).some(key => key !== 'match' && key !== 'rules')) return false;
  if (config.match !== undefined && config.match !== 'all' && config.match !== 'any') return false;
  return (
    Array.isArray(config.rules) &&
    config.rules.length >= 1 &&
    config.rules.length <= ruleLimit &&
    config.rules.every(rule => {
      if (
        !isObject(rule) ||
        !validPath(rule.left) ||
        !isOperator(rule.operator) ||
        Object.keys(rule).some(key => !['left', 'operator', 'right'].includes(key))
      )
        return false;
      if (!hasRight(rule.operator)) return !Object.hasOwn(rule, 'right');
      const right = rule.right;
      if (isObject(right)) return Object.keys(right).length === 1 && validPath(right.path);
      return (
        right === null ||
        typeof right === 'string' ||
        typeof right === 'boolean' ||
        typeof right === 'bigint' ||
        Number.isFinite(right)
      );
    })
  );
}

export function summarizeRule(
  rule: BranchRule,
  pathLabel: (path: string) => string,
  opLabel: (op: Operator) => string
): string {
  if (!isOperator(rule.operator)) return pathLabel(rule.left);
  const parts = [pathLabel(rule.left), opLabel(rule.operator)];
  if (hasRight(rule.operator)) {
    const literal = typeof rule.right === 'string' ? rule.right : writeJson(rule.right);
    parts.push(isObject(rule.right) ? pathLabel(String(rule.right.path ?? '')) : literal);
  }
  return parts.join(' ');
}
