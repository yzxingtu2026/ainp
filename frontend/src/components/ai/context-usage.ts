/** The latest completed assembly is the same estimate shown in the Run detail. */
export function latestContextTokens(steps: Api.AI.AgentStep[]): number {
  for (let index = steps.length - 1; index >= 0; index -= 1) {
    const step = steps[index];
    const value =
      step.type === 'context_assemble' && step.status === 'completed' && step.output_summary?.estimated_tokens;
    if (typeof value === 'number' && Number.isFinite(value) && value >= 0) return value;
  }
  return 0;
}
