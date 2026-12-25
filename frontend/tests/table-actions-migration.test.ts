import { readFileSync, readdirSync } from 'node:fs';
import { join, relative, resolve } from 'node:path';
import process from 'node:process';
import { describe, expect, it } from 'vitest';

const frontendRoot = resolve(process.cwd());
const viewsRoot = join(frontendRoot, 'src', 'views');

const migratedPages = [
  'ai/runners/index.vue',
  'ai/providers/index.vue',
  'ai/models/index.vue',
  'ai/knowledge/index.vue',
  'ai/workflows/index.vue',
  'system/attachments/index.vue',
  'system/accounts/index.vue',
  'system/roles/index.vue',
  'system/notification-templates/index.vue',
  'operations/notification-deliveries/index.vue',
  'operations/jobs/index.vue',
  'operations/outbox/index.vue',
  'operations/logs/index.vue',
  'operations/audit-logs/index.vue'
];

function listSourceFiles(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap(entry => {
    const fullPath = join(dir, entry.name);
    if (entry.isDirectory()) return listSourceFiles(fullPath);
    if (!/\.(vue|ts|tsx)$/.test(entry.name) || /\.test\./.test(entry.name)) return [];
    return [fullPath];
  });
}

describe('table actions migration (#391)', () => {
  it.each(migratedPages)('%s renders its action column through useTableActions', page => {
    const source = readFileSync(join(viewsRoot, page), 'utf8');
    expect(source).toContain("import { useTableActions } from '@/hooks/common/table-actions';");
    expect(source).toMatch(/useTableActions</);
    expect(source).toMatch(/\w+Actions\.column/);
  });

  it('keeps the accounts identity table on the shared factory too', () => {
    const source = readFileSync(join(viewsRoot, 'system/accounts/index.vue'), 'utf8');
    expect(source).toMatch(/identityActions\.column/);
  });

  it('has no handwritten action column left in any view', () => {
    const offenders = listSourceFiles(viewsRoot).filter(file =>
      /key:\s*['"]actions?['"]/.test(readFileSync(file, 'utf8'))
    );
    expect(offenders.map(file => relative(frontendRoot, file))).toEqual([]);
  });
});
