import { strict as assert } from 'node:assert';
import { spawnSync } from 'node:child_process';
import { test } from 'node:test';
import { nodeScript } from '../../src/views/ai/runners/node-script';

test('node script parses in bash and rejects malformed credentials', () => {
  const script = nodeScript("https://tenant.example/ainp/team's-api");
  assert.equal(spawnSync('bash', ['-n'], { input: script }).status, 0);
  assert.match(script, /flock -n/);
  assert.match(script, /read -rsp/);
  assert.match(script, /^# .*--labels "cuda12\.4\.1,playwright"/m);
  assert.match(script, /^exec ainp-sandbox-runner$/m);
  assert.throws(() => nodeScript('https://tenant.example', 'bad input'));
  assert.throws(() => nodeScript('file:///tmp'));
});
