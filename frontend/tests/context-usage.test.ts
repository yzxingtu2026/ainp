import { describe, expect, it } from 'vitest';
import { latestContextTokens } from '../src/components/ai/context-usage';

describe('latestContextTokens', () => {
  it('uses the newest completed context assembly and ignores missing or invalid estimates', () => {
    const step = (type: string, status: string, estimated_tokens?: number) =>
      ({ type, status, output_summary: { estimated_tokens } }) as unknown as Api.AI.AgentStep;
    expect(
      latestContextTokens([
        step('context_assemble', 'completed', 2600),
        step('model', 'completed', 9000),
        step('context_assemble', 'failed', 3000),
        step('context_assemble', 'completed', Number.NaN)
      ])
    ).toBe(2600);
    expect(latestContextTokens([])).toBe(0);
  });
});
