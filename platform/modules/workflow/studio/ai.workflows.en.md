---
menu_id: ai.workflows
version: 1.3.0
locale: en
use_cases:
  - Find tenant workflows
  - Inspect a draft and its available outputs
  - Create and edit a workflow draft
  - Configure sandbox script input and output
permission_refs:
  - workflow.list
---
# Workflows

Look up a workflow by code. Use `workflow.inspect` to get the current draft revision, node IDs and edges. Search with `workflow.catalog_search`, then request the node configuration with `workflow.catalog_describe`. Check permissions and cost before planning execution. Create a disabled draft with `workflow.create` only for a new workflow.

Preview ordered `workflow.apply` operations with the current revision and `dry_run=true`. Connect nodes as well as binding fields. Resolve preflight errors before saving. On conflict, inspect again. Use the new revision with `workflow.validate` before testing or publishing. Validation does not grant permission or run the workflow.

## Sandbox scripts

Choose `type=script`, set `language` to `python` or `node` and provide `source`. Optional `runner_name` and all case-sensitive `labels` must match one online runner. Check `workflow.script_execute` and the explicit `sandbox.nodes` grant. The assistant maintains node grants on insert or removal and cannot edit `sandbox.actions`.

Set `arguments` to an object such as `{"a":"${$input/a}","b":"${$nodes/prev/b}"}`. A single template preserves the JSON type. Interpolate scalars in text. A top-level `mapping` overrides the same argument. Use `set_binding` with `mode=template` for a single reference. Source code is literal.

Import the helper explicitly. The exports `arguments` and `input` refer to the same resolved object parsed from `AINP_INPUT_JSON`. Call `emit` once to write JSON to stdout.

```python
from ainp_io import arguments, input, emit
emit({"total": arguments["a"] + arguments["b"]})
```

```js
const { arguments: args, input, emit } = require('ainp_io')
emit({total: args.a + args.b})
```

Keep the redacted receipt within **8 KiB**. With `output_schema={"type":"object","properties":{"total":{"type":"integer"}},"required":["total"]}`, the platform fails the node if stdout is invalid or the object violates the schema. Bind `$nodes/calc/total` directly. Without a declaration any JSON or plain text is accepted. Existing scripts can still read the environment and print their result directly.
