// Read only committed Action results. The editor fetches its own authorized version.
export function workflowReceipt(tool: string, result: unknown) {
  const action = tool.replace(/^action__workflow_/, '').replace(/^action:workflow\./, '');
  if (action === tool || !['create', 'apply', 'publish', 'set_enabled', 'run_get'].includes(action)) return;
  const receipt = result as Partial<Api.AI.ToolResult> | null;
  if (receipt?.status !== 'completed' || receipt.truncated) return;
  const data = receipt.data as Record<string, unknown> | undefined;
  if (!data || typeof data.code !== 'string' || !/^[a-z0-9][a-z0-9_.-]{0,127}$/i.test(data.code)) return;
  const path = `/ai/workflows/${data.code}/edit`;
  if (data.edit_path !== path || (action === 'apply' && data.dry_run !== false)) return;
  if (action === 'run_get') {
    if (typeof data.run_id !== 'string' || !/^[0-9a-f-]{36}$/i.test(data.run_id)) return;
    return { code: data.code, path: path + '?tab=runs&run=' + data.run_id, revision: 0 };
  }
  if (typeof data.revision !== 'number' || !Number.isSafeInteger(data.revision) || data.revision <= 0) return;
  const counts = data.summary as Record<string, number> | undefined;
  const changes =
    action === 'apply' &&
    counts &&
    ['added', 'updated', 'removed', 'connected', 'disconnected'].every(
      key => Number.isSafeInteger(counts[key]) && counts[key] >= 0
    )
      ? {
          added: counts.added,
          updated: counts.updated,
          removed: counts.removed,
          connected: counts.connected,
          disconnected: counts.disconnected
        }
      : undefined;
  return { code: data.code, path, revision: data.revision, changes };
}
