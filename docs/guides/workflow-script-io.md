# 工作流沙箱脚本输入输出 / Workflow sandbox script I/O

本条目可导入工作流助手的知识库。仅适用于已授权的工作流 `script` 节点。先查 `workflow.catalog_describe` 的 script 配置和 `workflow.inspect` 返回的可达来源。不要把变量写进脚本源码，也不要假设 Python 有全局 `arguments`。

This entry is for authorized workflow script nodes. Check `workflow.catalog_describe` and inspect reachable sources before editing. Keep source literal and import the helper explicitly.

## 参数和输出 / Input and output

`arguments` 中单一模板保留 JSON 类型，字符串可混排标量。同名顶层 `mapping` 优先。下例需输入 `a` 和可达上游 `prev` 的 `b`。例如 12 与 4 得到 16。

A single template preserves its JSON type. Mix scalar references with text. Top-level `mapping` overrides the same argument. This example adds input `a` to field `b` from upstream node `prev`.

```json
{
  "arguments": {"a": "${$input/a}", "b": "${$nodes/prev/b}", "label": "a=${$input/a}"},
  "output_schema": {"type":"object","properties":{"total":{"type":"integer"}},"required":["total"],"additionalProperties":false}
}
```

Python

```python
from ainp_io import arguments, input, emit
emit({"total": arguments["a"] + arguments["b"]})
```

Node.js

```js
const { arguments: args, input, emit } = require('ainp_io')
emit({ total: args.a + args.b })
```

`arguments` 与 `input` 都指向从 `AINP_INPUT_JSON` 解析的完整入参对象。使用一次 `emit(obj)` 向 stdout 输出 JSON，含换行不超过 **8 KiB**，日志写 stderr。平台按可选的对象 `output_schema` 校验脱敏回执，失败时检查必填字段、类型、额外日志和截断。节点 ID 为 calc 时，下游直接绑定 `$nodes/calc/total`。未声明时保留自由 JSON 或文本。仍可自行解析环境变量并打印结果。

`arguments` and `input` point to the same resolved object parsed from `AINP_INPUT_JSON`. Call `emit(obj)` once for JSON stdout. Keep the receipt within **8 KiB** including the newline. Send diagnostics to stderr. The platform checks redacted stdout against the optional object `output_schema`. On failure check required fields, types, extra logs and truncation. Bind `$nodes/calc/total` directly when the node ID is calc. With no schema, JSON and plain text both work. Reading the environment and printing directly remain supported.
