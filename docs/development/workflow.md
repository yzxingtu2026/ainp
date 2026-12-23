# 工作流领域与节点目录

工作流由 Host 为 API 和 Worker 注册。AI 中心下的列表入口是 `/ai/workflows`，隐藏的沉浸式编辑路由是 `/ai/workflows/:code/edit`。运行历史在编辑器中查询，连接器管理预留在列表页。运行由独立 worker 承载，画布可按运行标识轮询。

## 节点名称与描述

图格式 `schema_version: 1` 支持可选节点字段 `name`（最多 80 个字符）与 `description`（最多 500 个字符）。草稿和发布快照保留两者，连线、字段映射和执行仍使用稳定的节点 ID。未命名节点显示目录标题，未填写描述时使用目录中的本地化描述，缺失则留白。

在画布选中节点后，可通过悬浮工具条或右键菜单打开检查器、调试、复制或删除。双击标题可改名，检查器可编辑描述并复制节点 ID。创建副本保留配置字面值与工作流输入映射，清除跨节点字段映射，副本需要重新连线。

## 租户与版本

| 记录 | 约束与用途 |
| --- | --- |
| Workflow | 租户内编码唯一。保存名称、描述、启用标志、修订号及当前发布版本指针。 |
| WorkflowVersion | 同一工作流的版本号递增，最多一个草稿。新建时产生版本 1。发布在同一事务内冻结草稿并切换指针。再次修改图会创建下一版草稿；只改名称、说明或启用标志只更新工作流本身。 |
| WorkflowRun | 关联本租户工作流及确切版本，保存触发来源、触发者和运行快照。 |
| WorkflowNodeRun | 关联本租户运行与画布节点标识，保存节点状态、输入、输出、错误与起止时间。触发来源和触发者来自所属运行。 |

四个模型均登记进 tenant Registry。建库和存量升级复用迁移 `0090_workflow.sql`。复合外键校验版本、工作流和运行的归属。已发布版本的 UPDATE 由数据库拒绝。迁移 `0101_workflow_soft_delete.sql` 将编码唯一性限制在同租户未删除的工作流。列表页的删除操作需要 `workflow.delete` 权限和二次确认。有排队中或运行中的任务时，须先取消或等待结束。删除时在同一事务内停用工作流、递增 revision 并写入 deleted_at。版本、运行和节点运行记录保留，原工作流不可再访问或恢复。复用编码创建的新工作流拥有独立 ID 和历史。

## 图格式契约

`graph_json` 是未来导出文件的主体。版本 1 的例子如下。

```json
{
  "schema_version": 1,
  "nodes": [
    {"id":"start","type":"trigger.manual","config":{},"position":{"x":0,"y":0}},
    {"id":"greet","type":"action","config":{"action_id":"demo.hello","arguments":{"name":"同事"}},"position":{"x":200,"y":0}}
  ],
  "edges": [{"source":"start","target":"greet"}]
}
```

节点 ID 在图内唯一，连线两端必须存在。可选的 `source_handle` 标记分支出口。`position` 的 x、y 可以为零或负数。草稿可以从空的 nodes 和 edges 数组开始。新建未指定图时服务生成版本 1 的空图。

节点配置使用逻辑引用：Action 使用 `action_id`，引用智能体使用 `agent_code` 与 `agent_version`，自定义智能体使用模型别名，凭据使用 `credential_name`。执行时由运行环境解析引用并重新鉴权。图内禁止保存租户或资源的物理主键、明文密钥和环境 URL。内置 HTTP 节点的 url 字段可保存外部服务地址，规则见下文「HTTP 请求节点」。校验会递归检查对象、数组中的引用字段、凭据字段、UUID 和地址；扩展类型仍须用 ConfigSchema 明确限制各字段的用途。节点参数中的大整数按 JSON 数字保留。

可移植性扫描（前端 `utils/workflow/graph.ts` 与后端 `framework/workflow/graph.go` 的 `portable`）的键名拒绝规则（`id`/`*_id`/`ids`/`token` 与凭据类键名）只作用于字面值：`config.mapping` 内取值为 `$nodes/…`/`$input/…` 路径引用的条目属逻辑引用，豁免键名拒绝（路径本身不含租户数据）；字面值拒绝保持不变——`arguments.id` 字面量、嵌套凭据键、UUID/URL 字面量仍拒，`arguments` 内的路径样字符串也不豁免（裸路径按文本处理，模板语法见「智能输入与来源级联」）。动作事件映射键名规则（eventKeyForbidden）语义独立、不受影响。

`schema_version` 单调递增。缺失或未知版本会被拒绝。扩展格式时必须保留已发布版本的读取与校验路径，或提供显式迁移函数；用版本 1 的样例验证历史文件可加载。执行策略、环境凭据、数据库 ID 和运行记录均位于导出图之外。

### 工作流返回值

`workflow.run` 异步返回运行标识和排队状态。调用方用该标识查询 `workflow.run_get`，在状态为 `succeeded` 时读取 `output_json`。图中有 `end` 时，返回值为该节点的映射对象。例如 `{"mapping":{"order":"$input/order","total":"$nodes/quote/total"}}` 返回 `{"order":"A123","total":42}`。结束节点至少需要一条入边，只能引用可达上游或运行输入，并允许其他叶子独立结束。映射为空或所选分支未经过结束节点时，结果为 `{}`。图中没有 `end` 时，继续使用引擎原有的按节点标识组织的输出。逐节点运行记录可通过 `workflow.node_run_list` 查询。

## 节点类型注册

下游模块在 `Register` 阶段调用 `application.WorkflowNodes.RegisterExtension(owner, workflow.NodeType{…}, workflow.Extension{…})`（包路径为 `framework/workflow`），成对提交节点类型与执行器；ID 必须使用 `owner.` 命名空间，两个 Schema 均以对象为根，注册时会编译校验并拒绝外部 Schema 引用。重复 ID、越界命名、缺少执行器或错误 Schema 会中止装配。`List` 提供按 ID 排序的快照，`ValidateConfig` 校验节点输入；`LoadGraph` 校验完整的图文件。零值 `Registry` 的 `Register` 仅用于离线草稿图校验；运行时共享注册表只接受 `RegisterExtension`。完整步骤见[工作流节点扩展](./workflow-node-extension.md)。

| 内置 ID | 配置 |
| --- | --- |
| script | 必填 language（node/python）和 source，arguments 可用模板，mapping 同名覆盖，可选 output_schema |
| http | 必填 method 和 url，可引用租户凭据并映射上游数据 |
| action | 必填 action_id，可选 arguments 对象 |
| end | 可选的唯一结束输出节点，通过 mapping 将字段名映射到运行输入或可达上游 |
| trigger.manual | 空对象 |
| trigger.action_event | 必填 action_id，可配置 filters、mapping、allow_workflow |
| branch | 1–16 条结构化条件，组合方式为全部满足或任一满足；兼容旧布尔路径 |

执行内核支持 trigger.manual、trigger.action_event、action、branch、script 和 http。两种触发器节点都将本次 Run 的输入交给下游节点。

## 管理 Action 与目录

HTTP 入口为 `POST /api/v1/workflows/<动词>`。预览使用编辑权限 workflow.update，其余 Action 的权限码等于 Action ID。所有修改均经平台审计链，支持可选 Idempotency-Key。接口中的启动动作经 AI 工具目录公开，凭据创建标记为 sensitive-credential-boundary，其余管理动作标记为 pending-safety-review。

| Action | 参数与结果 |
| --- | --- |
| workflow.create / get | 以 code 创建或读取，返回工作流及最新编辑版本。创建还需 name。 |
| workflow.update / publish / delete | 传 code 和当前 revision，成功返回新修订号。更新可传名称、说明、启用标志或完整 graph_json。过期修订号产生冲突。 |
| workflow.list / version_list | 使用标准分页结果；版本列表还需 code，按版本号倒序。 |
| workflow.run | 传 code 和可选的 input 对象，启动已启用工作流的当前发布版本，返回含 id 的排队记录。 |
| workflow.run_get / run_cancel | 传 run_id 查看快照或取消未结束的运行。 |
| workflow.run_list / node_run_list | 按 code 查运行历史，按 run_id 查节点历史。只读，数据由执行内核产生。 |
| workflow.node_catalog | 返回 node_types、actions、groups 及仅含名称与标签的在线运行器选项 runners。Action 按 ID 排序，含本地化名称、capability、输入输出 Schema、风险、副作用及确认要求。groups 是统一的分组目录：每项含 id、本地化 title、kind（category/capability）与可选 icon；节点分类经 `workflow.category.*` 词条翻译，能力组解析 Capability 注册的 NameKey 与 Icon，词条或注册缺失时回退原始 ID/兜底文案，不报错。 |

目录在读请求中枚举当前应用的 Action Registry，并逐项检查 realm、主体、客户端和权限。下游注册 Action 即进入目录，裁剪模块不会留下条目。目录可见性与 AI 工具暴露分别由各自契约决定。仅声明 write 或 destructive 副作用的 Action 带有 event_trigger_candidate 标记。存量 Action 未声明的风险与副作用返回空字符串，缺少的 Schema 为 null。

## 中文 title 契约

新工作流 Action 的输入字段以及节点 ConfigSchema 的每个属性均声明中文 title。Go DTO 用 `title:"工作流编码"`，经 `action.InputSchemaFor` 或 `action.SchemaFor` 投影到属性的 JSON Schema title。英文 description 继续用于模型说明。响应 DTO 同样支持 title。目录保留输入输出 Schema 的字段标题；无 title 的存量字段由画布显示字段名，并将 description 作为辅助说明。节点类型、菜单和 Action 的名称由 zh-CN / en 语言包翻译。

## 发布与执行身份

迁移 `0091_workflow_execution.sql` 增加必填 owner_id，清理首次发布前无创建者的开发样例。创建时从认证上下文写入 owner，创建审计的资源标识指向工作流。owner 固定为创建者。发布者需要 workflow.publish 权限，服务还逐个校验创建者当前对动作的访问面与执行权限。草稿可暂存不完整的拓扑，发布要求唯一的无入边触发器、可达的无环图、已注册的可执行类型和有效连线。

原生 Action 节点和绑定 Action 的扩展节点只接受已鉴权、AI 风险已分为 `low` 或 `medium` 的动作。草稿试运行和发布时，公开动作、风险过高或未分级、不支持的副作用分别返回 `workflow.node_public_denied`、`workflow.node_risk_denied`、`workflow.node_side_effect_denied`，`graph_json` 字段明细包含节点标识和原因。商户管理员在「系统设置 → 工作流 → 节点执行策略」管理本租户的执行范围。

| 动作副作用 | 发布与执行条件 |
| --- | --- |
| `read`、`none` | 允许，独立于写入和删除开关 |
| `write` | 「允许工作流执行写入/更新动作」开启，默认开启 |
| `destructive` | 写入与「允许工作流执行删除类动作」同时开启，删除默认关闭 |
| 付费、外部或未识别的副作用 | 拒绝 |

发布、节点的每次执行尝试和实际调用均校验策略。写入或删除读取本租户已提交的设置。管理员关闭开关后，后续对应节点失败并在快照中记录设置项，已经完成的动作保留结果。节点无人值守执行，历史 `waive_confirmation` 可继续载入。连接器的外部调用声明见[连接器契约](./workflow-connectors.md)。

手动触发节点可在 `config.input_schema` 声明工作流输入。根类型为 `object`，`properties` 最多 32 个顶层字段，`required` 按字段名列出。字段名须符合可移植逻辑标识规则，每个字段提供中文 `title`，可选 `description`、同类型的 `default`。支持 string、number、integer、boolean、object 和 array，后两类接受 JSON 值。图格式仍为 v1。

字段可用 `x-ainp-media` 声明为素材字段，取值 `image`、`video`、`audio`、`file`：单项用 `object`，有序多项用 `array`。素材字段没有固定默认值，也不能再声明 `items`/`properties`/`required`；其值固定为 MediaRef（见下）。列表可用 `minItems`/`maxItems`（0–64）声明数量，`x-ainp-max-bytes` 声明单附件字节上限；数量限制同样适用于普通 array。普通 object/array 可用 `properties`/`required`（object）或 `items`（array）声明子字段，嵌套最多 4 层、每层最多 32 个子字段，子字段类型与顶层一致（含素材单项），结构化字段不支持固定默认值。借此可声明结构化分镜数组：`items` 为 object，子字段含画面（string）、运镜（string）、时长（number）与图片引用（`x-ainp-media: image` 的 object），业务用户无需手写附件内部 ID。

入队前服务端先按声明校验必填、类型、数量与 MediaRef 形状，再对每个素材引用按触发者当前身份调用附件服务（`WorkflowInputMediaRef`）核对真实内容类型、固定版本、MIME 与字节大小；跨租户、撤权、删除、未就绪、版本失效、伪造 MIME、超量超大小都在执行前失败。运行开始即固定引用版本，生成节点消费时仍按创建者与触发者双方重新鉴权（见 MediaRef 授权边界）。`file` 指 image/video/audio 之外的任意就绪附件。旧字符串、JSON、数组与无 Schema 输入保持兼容。

编辑器从同一结构派生手动运行表单、`$input` 与触发节点的输出字段。已发布运行与助手读取发布版本，草稿试运行和节点调试读取对应草稿。入队前按字段校验必填项与类型，缺失的可选字段使用默认值，实际生效的输入保存在 Run 快照中。未声明结构时使用自由对象。`workflow.get` 和 `workflow.list` 返回发布版本的 `input_schema`，未发布或未定义时返回 null。助手调用 `workflow.run` 前可先用 `workflow.get` 读取契约。

手动触发时，worker 从持久化 Run 恢复触发账号、会话、授权版本和客户端，再加载 owner 当前权限。每个 Action 节点只获得发布版本中该节点声明的 Action ID 与对应权限。事件触发使用 owner 的身份和授权版本。助手调用 `action:workflow.run` 的确认仍由 Tool Runtime 执行。

### 沙箱运行身份

图的可选 `sandbox` 字段固定可派发节点及其派发所需的 Action。以下片段要求逻辑节点 `inspect` 的触发者具备查询角色列表的权限。

```json
{"sandbox":{"nodes":["inspect"],"actions":["system.role_list"]}}
```

发布时检查 owner 的 `workflow.script_execute` 和清单中每项权限。手动启动同时检查触发者，事件启动检查 owner。运行记录固定 owner 的授权版本。worker 启动带沙箱授权的 Run 时签发一小时内有效的根令牌，仅保存在当前执行上下文。受信执行器调用 `App.SandboxJobs.Create`，将执行上下文的 `WorkflowRunID`、`WorkflowNodeRunID` 分别传给 `Submit.WorkflowRunID`、`Submit.NodeRunID`。服务器验证根令牌、固定版本、节点清单和两级运行状态，再签发独立作业令牌。

脚本用 `AINP_TOKEN` 作为 Bearer 凭据，在 `AINP_API_BASE_URL` 下先 GET `actions` 查询分页目录，再按 `input_schema` 向 `actions/<id>` POST JSON。运行面为 `ainp.run-api`，audience 为 `ainp:run-api`。手动运行按触发用户授权，无人值守触发按写入 `TriggeredBy` 的所有者授权。管理员拥有的工作流由普通用户手动运行时，调用管理员专属动作会收到 403。运行面读写全量投影：满足触发者实时权限的全部动作均可用（含写入与需确认动作，令牌即授权、无逐次确认），包括 `sandbox.actions` 之外的动作；仅排除必须真人交互的 `InteractiveOnly` 动作。作业结束即失效。完整契约和升级回退见[运行令牌与作业归属](sandbox-runner.md#运行令牌与作业归属)。

运行 API 的审计以 Run ID 为 actor_id，actor_type 为 workflow 或 agent，on_behalf_of 记录触发者。原生动作节点保留触发账号与 workflow_run_id。助手触发的节点保留 AgentRunID 和 ToolInvocationID。动作事件携带可信 workflow_run_id 与 workflow_depth，最外层深度为 1，嵌套启动上限为 3。

### 沙箱脚本节点

在画布添加脚本节点后，选择 Node.js 或 Python，在 Monaco 编辑器填写源码。画布将新增的节点 ID 写入图的 `sandbox.nodes`。已有 `sandbox.actions` 对该授权清单中的所有节点生效。使用 API 创建图时须显式列出可派发的节点。

脚本入参沿用动作的模板语法。编辑器在字符串值中键入 `@` 选择工作流输入或上游字段，或直接写 `${$input/a}`、`${$nodes/prev/b}`。对象和数组内的单个模板保留原类型，混排文本只能插入标量，null 插为空串。顶层 `mapping` 优先，被覆盖的默认值不求值。循环内沿用循环作用域。源码、键名、`${HOME}` 和 JSON 中的裸路径字符串保持原文。助手可用 `set_binding` 的 template 模式或 `set_input` 写入模板。

派发前解析得到的入参对象同时作为节点输入快照和 `AINP_INPUT_JSON`。请显式导入零依赖模块，`arguments` 和 `input` 是同一对象，无额外的 arguments 包装层。以下配置片段在运行输入 a=12、上游 b=4 时输出 `{"total":16}`。

```json
{
  "arguments": {"a": "${$input/a}", "b": "${$nodes/prev/b}"},
  "output_schema": {
    "type": "object",
    "properties": {"total": {"type": "integer", "title": "总计"}},
    "required": ["total"],
    "additionalProperties": false
  }
}
```

```python
from ainp_io import arguments, input, emit
emit({"total": arguments["a"] + arguments["b"]})
```

```js
const { arguments: args, input, emit } = require('ainp_io')
emit({total: args.a + args.b})
```

`emit(obj)` 只向标准输出写 JSON。请调用一次，诊断写 stderr。声明 `output_schema` 时根必须为 `type: object`，平台离线编译，不加载外部引用。可从 JSON 对象示例推导必填、禁止额外字段的结构，也可编辑 Schema 原文定义可选字段和约束。平台校验脱敏后的回执，非法 JSON、额外日志或不符合约束都会使节点失败。下游从 `$nodes/calc/total` 直接取值，无 structured 包装。目录中的 total 仅是示例，实际字段以该节点配置为准。详见[可导入的中英文知识库条目](../guides/workflow-script-io.md)。

存量脚本仍可直接读取环境变量并打印结果。Node.js 用 `JSON.parse(process.env.AINP_INPUT_JSON)` 读取对象，Python 用 `json.loads(os.environ["AINP_INPUT_JSON"])`。密钥通过租户设置显式授予该工作流，再由 runner 注入环境。脚本可按 `runner_name` 精确指定名称，也可通过 `labels` 要求同一节点具备多项环境能力。两项都填时同时匹配，按 ID 升序选择第一台符合条件的在线运行器。编辑器从 `workflow.node_catalog` 的 `runners` 获取当前租户的名称和标签，按条件显示匹配数量。可手填尚未上线的环境标签，零匹配不阻止保存。详见[运行器标签路由](sandbox-runner.md#运行器标签路由)。

作业从节点开始计时，`timeout_seconds` 默认取沙箱配置上限。非零退出码、超时或取消会使节点失败。节点使用沙箱回执中的已脱敏标准输出（回执摘要上限 8192 字节）。未声明输出结构时，有效 JSON 保留原类型，其余作为文本传给下游。请将 emit 的 UTF-8 输出（含换行）控制在 8 KiB 内。超限可能截断，本契约不提供全量留存。

**升级与回退**。沿用图版本 1，不改数据库，不重写历史快照。先按[工具链升级](sandbox-runner.md#准备与验证-rootfs)更新全部运行器，再同步升级 API、Worker 和前端。核对旧图中形如 `${$input/a}` 的字符串，升级后它们按工作流模板求值。回退前暂停触发并排空在途任务，切回不依赖模板、辅助模块和 output_schema 的已发布版本，或将整值引用改用 mapping、改用环境变量读写并移除声明，复核下游绑定后重新发布。再回退应用和运行器。

## 字段映射与分支

动作的 `arguments` 提供字面值或模板，`mapping` 为目标顶层字段名到来源路径的对象。同名映射优先，执行时不会读取被覆盖的模板。路径以 `$input`（本次运行的输入对象）或 `$nodes/<节点标识>`（沿控制流可达当前节点的上游输出）起始。后续斜线段依次选取对象属性或数组下标，段内的 `~1`、`~0` 分别表示斜线、波浪号。读取整个对象和 JSON null 均保留原类型，已执行来源的字段缺失或下标越界会使映射失败。分支跳过的上游返回 null，节点快照的 `skipped_sources` 列出实际读取的跳过路径，检查器会在输入旁展示原因。迁移 0100 新增该可空元数据列。

```json
{
  "action_id": "demo.hello",
  "arguments": {"name": "同事"},
  "mapping": {"name": "$input/recipient/name"}
}
```

branch 配置示例：

```json
{"match":"all","rules":[{"left":"$input/amount","operator":"gt","right":100},{"left":"$nodes/order/status","operator":"eq","right":{"path":"$input/expected"}}]}
```

`match` 缺省为 `all`（且），也可为 `any`（或）。左右变量均可引用运行输入或可达上游。`eq/ne` 按 JSON 类型深度比较，数字按值比较。数值运算为 `gt/gte/lt/lte`，文本运算为 `contains/not_contains/starts_with/ends_with`。`empty/not_empty` 将缺失、null、空字符串、空数组及空对象视为空，`is_true/is_false` 严格检查布尔类型。这四个运算符省略右值。其余运算符的右值为 JSON 标量或路径引用。逐条求值，类型不符时记录节点与条件序号。检查器的输入快照包含每条条件的左右值、运算符、结果和整体结果。

历史配置 `{"condition":"$input/ok"}` 继续直接运行，等价于单条 `is_true`。编辑器保存草稿时写入结构化条件。端口显示「满足」和「不满足」，节点输出仍为 JSON 布尔值。两条出边分别设置 source_handle 为 true、false 字符串，且目标必须不同。普通出边可以并行执行。汇合节点等待被选中路径的前驱完成，未选择的路径不产生 NodeRun。Run 的 output_json 以终点节点标识为键保存所有被选择的终点输出。

## 调度、检查点与恢复

业务等待、跨进程恢复和有界循环的隔离验证见[工作流执行架构](./workflow-execution-architecture.md)。其中的暂停状态与恢复代次是后续设计，当前发布版本仍按下述 DAG 契约执行。

启动在同一事务内固定版本、保存输入并写入 workflow.run_requested.v1。Outbox 消费者以 Run ID 为幂等键投递 workflow.execute（default 队列、单次任务一小时、最多五次尝试）。运行状态通过 workflow.run_status 状态机推进，终态和 workflow.run_changed.v1 事件同事务提交。run_get、run_list、node_run_list 提供租户隔离的轮询读取。取消立即记录终态，正在运行的节点收到上下文取消信号。

Eino compose 按 DAG 编译，分支使用 GraphBranch，节点通过 framework/workflow.NodeExecutor 调用。各执行轮次结束后，Eino 将序列化的检查点写入同一 PostgreSQL 的 workflow_runs.checkpoint。Worker 将成功的主图节点输出保存在本次运行的注册表内。解析路径时优先读取直接前驱，再查注册表。重启时从同租户、同一 Run 的成功主图 NodeRun 回填注册表，然后从检查点继续；节点运行由租户、Run 和节点标识唯一确定。若 NodeRun 已成功而检查点尚未写入，恢复时直接使用其输出。Job 的重试序号参与状态及检查点条件更新，过期 worker 无法覆盖新尝试的结果。

action 的 timeout_seconds 默认为 60，可设 1 至 600；retries 默认为 0，可设 0 至 5，表示失败后的额外尝试次数。每次尝试使用稳定的节点与尝试幂等键；Action 应消费 context 取消信号。若进程在外部副作用发生后、成功快照提交前退出，该窗口的重复副作用保护依赖目标 Action 自身的幂等契约。

## 管理后台画布

默认管理后台通过 `workflowPages` 装配列表与编辑器。下游需要同时启用 `ai` 和 `workflow` 并显式装配工作流页面。页面权限来自后端菜单，节点和动作来自当前账号的 `workflow.node_catalog`。画布使用 `@xyflow/vue@2.1.0` 的受控节点与连线模型，扩展节点沿用同一节点插槽和目录 Schema；运行状态、选区和视口都属于显示状态。

编辑器为单行 header（返回、标题、状态胶囊、草稿运行胶囊、画布/运行历史 pill 页签与操作按钮），不再有独立页签行和提示行；最近草稿运行时 header 显示 warning 胶囊，点击切到运行历史。工作区以 flex 撑满视口剩余高度（无固定像素魔数），保存失败/配置校验警告为画布顶部可关闭悬浮条，不占垂直空间。节点面板默认折叠为画布左上角 36px 方形小按钮（向下展开图标），展开为 240px overlay 浮层从左上角向下展开（`wf-panel` 过渡为纵向位移，遵循 prefers-reduced-motion），高度随内容自适应、上限为画布可视区且避开左下角缩放工具条（`max-height: calc(100% - var(--wf-edge-gap) - 100px)`），超出上限时面板内部滚动、搜索框 sticky 置顶；画布容器宽度不变、拖节点入画布不受影响；展开态仅会话内记忆（`palette-state.ts` 的 `paletteOpen`），刷新重置。检查器与配置抽屉挂载在工作区内，为无遮罩悬浮圆角卡片。

编辑器级视觉 design token（圆角/阴影/blur/分类色及 vue-flow CSS 变量覆盖）收敛在 `frontend/src/views/ai/workflow-editor/editor-tokens.scss`，经 scoped `@include` 挂在编辑器根节点，暗色模式由 `.dark` 分支覆盖，不引新 UI 库、不改 Naive UI 全局主题。节点面板、工具栏、Controls、MiniMap、抽屉均为半透明底 + backdrop-blur 的悬浮圆角卡片，与画布边缘留 8-12px 间距；节点卡片为浅边框 + 软阴影 + 分类图标 chip（复用 `node-icons.ts` 图标与分类色），hover 微抬升、选中主题色 ring，运行状态用角标圆点表达（queued/running 呼吸动画，其余静态）；开合/hover/选中过渡统一 150-200ms ease，不做常驻动效。

节点面板按 catalog groups 渲染折叠分组：组头为「图标 + 本地化组名 + 条目数徽标 + 展开箭头」，默认全部折叠；排序固定为 触发器 → 流程控制 → 执行动作 → 其余分组按本地化名称序。前端按 `title` 渲染、`id` 作 key，零硬编码翻译。搜索命中自动展开并高亮，无命中显示空态，清空恢复手动展开态；手动展开态仅会话内记忆（`palette-state.ts`），刷新回到全折叠。内置分类组头与节点条目图标和画布节点同源（`node-icons.ts`），能力组头用注册 Icon，Action 条目继承所属组图标。

分组列表渲染沉淀为共享组件 `palette-groups.vue`（数据源为 index.vue 的 `collectPalette(needle)`，类型在 `palette-state.ts`），节点面板与连接点快捷建节点 popover 复用同一分组/图标/搜索高亮与展开态，popover 侧条目可置灰且不可拖拽。

连线在目标端显示方向箭头：`workflow-edge-markers.vue` 按状态（默认灰蓝 / hover 与选中主题色 / 运行渐变流主题色）共享定义三个 SVG marker，全部边经 `marker-end` 复用，不逐边重复 defs；边 path 目标端沿进入方向回缩 `edgeArrowGap`（`src/utils/workflow/edge-geometry.ts` 的 `arrowTarget` 纯函数），箭头尖端落在连接点圆点外侧不遮盖圆点，中点删除按钮仍按未回缩几何取中点。只读模式仍显示箭头；拖拽预览连接线不带箭头。连接点为 14px 圆点，可编辑且未在连线拖拽中时 hover morph 为 18px 主题色描边 + 加号（150ms 过渡，reduced-motion 降级），点击（非拖拽位移，位移阈值 4px）在 handle 旁弹出 280px 紧凑节点选择 popover（搜索 + 分组列表，Esc/点击外部关闭，aria-label 双语）。选中条目按 `add` 同源逻辑建节点并自动连线：source handle 点击新节点建于右侧 +240px 且保留所点 handle（branch true/false 语义不丢），target handle 点击新节点建于左侧 -240px 连向本节点 input（上游 branch 默认走 true 出口）；合法性统一走 `validConnection`（`src/utils/workflow/quick-connect.ts` 的 `quickConnectEdge`），不合法条目置灰（如 trigger 不能作为下游、end 不能作为上游、branch 出口已占用、end 重复）。新节点创建后选中、offscreen 时 `setCenter` 平移保持缩放（`offscreenCenter`），不自动开抽屉。画布关闭 vue-flow 的 click-to-connect（`connect-on-click=false`），点击 handle 语义统一为快捷建节点，拖拽连线交互不变；只读模式无加号、无 popover。纯函数由 `tests/workflow/edge-geometry.node.test.ts`、`quick-connect.node.test.ts` 覆盖，组件交互见 `edge.test.ts`、`node-handle.test.ts`、`quick-add.test.ts`。

动作面板只展示 `workflow_candidate=true` 的动作，搜索与计数共用此候选集合，空能力组不显示。候选动作须暴露为 AI 工具、风险为 `low` 或 `medium` 且未设置 `Metadata.WorkflowExcluded`，详见[动作元数据](./action-metadata.md#工作流面板候选)。完整 catalog 不裁剪非候选动作；存量草稿、发布版本与节点快照继续据其 Schema 解析，选中非候选动作时抽屉提示「该动作不在推荐目录」，仍可编辑。发布与执行继续遵循各自原有的权限、风险和执行策略，不受候选标记改变。

草稿按 revision 串行保存。冲突时可重新载入服务端版本；离开未发布草稿会提示。运行面板通过 run_get 和分页的 node_run_list 轮询，以运行的 version_id 查询历史输出对应的字段标题。当前运行接口接受开放对象 input，表单使用目录中 workflow.run 的输入属性定义。工作流 API 的 JSON 读写保留超过 JavaScript 安全整数范围的整数；前后端共用 `platform/tests/testdata/workflow/v1.json` 验证。前端执行 `pnpm test:workflow`，后端在 platform 目录执行 `go test ./tests -run TestWorkflowPortableGraph`。

节点参数表单中，array/object 复杂类型由 `schema-value.vue` 提供结构化编辑：有 properties 的对象按子字段递归渲染控件并透传 title/required/help；自由对象用键值行编辑（键名空或重复时标红且不写入）；数组逐项增删与上下移动，空数组与缺省显式区分，可选字段清除后不写入 config。每个复杂字段可在「结构化 / JSON」间切换，JSON 解析失败显式标红、不再把非法文本当字符串保存，合法 JSON 切回结构化时同步进编辑器；schema 含 oneOf/anyOf/allOf/not 组合器时强制 JSON 态并提示。嵌套层级默认展开一层、可折叠。已绑定（mapping 存在）字段仍整体跳过值编辑；自定义 panel 注册节点不受影响。纯逻辑（三态解析、键值行、排序）沉淀在 `src/utils/workflow/schema-value.ts`，由 vitest 组件测试与 tsx node 测试双 runner 覆盖。

### 点选与拖拽参数绑定

画布支持字段级参数绑定，学 Langflow 交互、不学其图语义：所有点选操作编译为现有 edges + `config.mapping`，`schema_version=1`、连线合法性沿用 `validConnection`。从上游卡片输出字段行的端口点拖拽到下游卡片输入字段行或抽屉字段行，松手即绑定：两节点间无可达路径且 `validConnection` 允许时自动创建 default handle 边并与 mapping 同步骤写入；已有可达路径时仅写 mapping；非法目标（自连、触发器目标、branch 出口歧义、end 作为来源、不支持绑定的节点）拒绝并给出中文原因，不产生脏边或脏 mapping。拖拽过程有贝塞尔连线预览，合法目标行高亮、非法目标显示禁止态。卡片「绑定/修复」入口弹出与抽屉一致的来源级联（`source-cascade.vue`），点选与拖拽等价。

绑定 chip 支持解绑（清除该字段 mapping、恢复手动输入，字面值暂存于 `arguments` 不丢失）；上游节点删除、最后一条可达路径断开、上游字段不存在或来源类型与参数类型不匹配时 chip 进入警告态并显示中文原因（类型不匹配仅提示，不阻止保存），提供「修复」（重选来源）与解绑入口，`validDraft` 阻止失效绑定的保存与发布。删除边时若下游存在依赖该边的 mapping，给出中文提示但不阻止删除。绑定、解绑与自动建边作为一步复合操作进入撤销/重做时间线；只读态（无 `workflow.update`）全部绑定操作禁用。纯逻辑沉淀在 `src/views/ai/workflow-editor/binding.ts`（bindPlan / unbindPlan / edgeDependents）、`catalog.ts` 的 bindingIssue 与 `labels.ts`（bindingLabel / bindingDisplay / pickerTree / searchPicker / pickerLabel），由 vitest 与 tsx node 双 runner 覆盖（`tests/workflow/binding.test.ts`、`binding.node.test.ts`），组件交互见 `card-components.test.ts`、`form.test.ts` 与 `source-cascade.test.ts`。

### 智能输入与来源级联

在有来源的字符串输入框中，键入 `@` 或点击「插入变量」打开来源级联。选择字段后，光标处会出现带类型图标的变量标签，例如「循环项 · id」。按退格键可一次删除整个标签，按 Esc 取消选择并保留已输入的 `@`。点击链接图标仍可设置整字段绑定。点击已绑定的字符串标签，或聚焦标签后键入 `@`，再选一个来源，就会把原绑定和新变量依次写入模板，同时移除该字段的 `mapping`。点击 × 单独解绑仍会恢复原来的字面值。

模板沿用 `schema_version=1` 和 HTTP 的 `${path}` 语法。例如将角色描述写成 `由工作流批量更新-测试${$item/id}`，循环项为 `{"id":42}` 时得到「由工作流批量更新-测试42」。编译与执行共用 `platform/framework/workflow/template.go` 的字段清单。

- 动作、沙箱脚本、连接器、智能体、图像和视频节点在 `arguments` 的对象与数组中递归处理字符串值，包括 `message` 和 `prompt`。分支支持 `rules[].right` 文本和旧版 `condition` 的布尔模板。HTTP 仅处理 `url`、`body`、`headers`、`query`。
- 单个表达式占满整个字符串时保留原 JSON 类型，包括对象、数组和 null。部分插值可拼接文本、数字和布尔值。null 或被跳过的上游在部分插值中产生空串，HTTP 仍报错。已执行来源的字段缺失、数组越界或部分插值引用对象、数组都会失败。替换结果只解析一次。
- 主图可引用 `$input` 和沿连线可达的上游。循环体可引用 `$item`、从 0 开始的 `$index` 和体内直接上游。映射、分支左值与右侧路径引用、聚合来源和迭代输出仍按整值路径读取。标识符、脚本源码与手动触发默认值不参与插值。

来源级联（`source-cascade.vue`）一级为「运行输入」+ 所有可达上游节点显示名，二级为输出字段中文 title + 类型图标，三级展开对象子字段；支持按节点名/字段名搜索（结果为「节点名 · 字段名」人读链），无上游时提示「请先连接上游节点」。任何一级不出现 `$nodes`/`$input`/raw ID，原始路径仅存在于 chip tooltip 与选中事件载荷。end 输出映射、branch 条件来源与 script 映射来源统一复用该级联与标签治理（`source-select.vue` / SmartField）。

数组字段在级联中按元素展开：元素行以用户语言显示「第 N 项」（默认第 1 项、下标 0），行内提供非负整数下标输入，修改下标即重基该元素子树路径并重置更深层选择，搜索结果同样使用已选下标；子字段按 `items` schema 继续展开，交互对齐检查器快照树的数组下标展开。`bindingIssue` 对数组段校验非负整数下标并按 `items` schema 继续校验后续字段存在（替换旧的「无 properties 即放行」）；`catalog.ts` 的 `upstream()` 同步展开数组下标 0 路径。绑定 chip 标签与类型按数组段逐段遍历（如「账号列表 · 数据项.第 1 项.ID」），tooltip 保留原始路径；拖拽绑定与 `validConnection`/mapping 机制零改动。纯逻辑沉淀在 `labels.ts`（arrayItemOption / retargetArrayItem / resolveArrayIndexes）。

手输 `${$nodes/…}`，或输入完整裸路径后按回车或移出焦点，字符串输入框会将可解析的引用转为模板标签。仅接受路径的控件仍保存路径。节点段支持唯一的上游显示名或节点 ID，字段段支持字段名、中文 title 与数组下标。无法识别的输入保留在编辑草稿并显示选择引导，已保存模板中的失效来源会显示红色标签。复制节点时清除跨节点模板引用，复制整个循环体时将体内模板引用重定向到副本。

#### 多行提示词编辑

智能输入（`template-input.vue`）提供显式多行模式，由 Schema 标记 `x-ainp-multiline: true` 开启：后端 `framework/action/schema.go` 将 DTO 字符串字段的 `x-ainp-multiline:"true"` struct tag 投影进 JSON Schema，前端 `Schema` 类型同步识别并经 `schema-value.vue` 传入组件。图片和视频的 `arguments.prompt` 与智能体的 `arguments.message` 使用多行变量编辑。智能体的固定指令复用编辑器的 `literal` 模式，禁用变量插入。下游节点（D/E 等）在自己的 DTO 字段加同一 tag 即可复用，无需另维护变量语法。

多行模式下：Enter 插入换行（支持连续空行与缩进），纯文本粘贴保留换行并统一 CRLF/CR 为 LF，自动折行、受控高度（超出滚动）；浏览器产生的 br/div 规范化为 LF 文本；中文输入法组合期间不插换行、不提交，候选确认不误插；组件级撤销/重做（Ctrl/Cmd+Z、Shift+Ctrl/Cmd+Z 或 Ctrl+Y）按序列化原文恢复值与光标。变量标签的 @ 级联、插入变量、整值绑定、转为模板、原子删除与失效引用提示沿用单行语义，作用域仍覆盖 `$input`、可达 `$nodes` 与循环体 `$item`/`$index`。放大编辑按钮打开模态草稿：确认经同一规范化/校验同步原字段，取消丢弃草稿不写原值；只读态仅可查看，禁止写入与确认。

字数提示区分原文与替换后长度：原文按 Unicode 码点计数（与前端 `matches` 的 `maxLength` 单位一致）并附 UTF-8 字节数；样例数据可解析全部引用时追加替换后码点数。计数单位差异：前端 `maxLength` 数码点（`[...str].length`），后端 validator `max=16000` 数 rune，生成入口的 `len(prompt)` 数 UTF-8 字节（中文通常 3 字节），最严约束为字节；提示只展示差异，不改变前后端既有限值。节点调试面板用当前样例输入与上游 mock 输出对模板字段做本地渲染预览（`utils/workflow/template.ts` 的 `renderTemplatePreview`，语义对齐执行：整值表达式保留字符串、部分插值拼接标量、null 转空串），不发请求、不发起付费生成；抽屉的替换后字数取最近运行的样例（`$item` 值无运行样例时仅显示原文长度）。

测试：`tests/workflow/form.test.ts` 多行块（粘贴/回车/IME/撤销重做/放大编辑/只读/字数提示）、`editor.test.ts` 关闭重开与删除节点回归（#242）、`template.node.test.ts` 纯函数；后端 `TestWorkflowTemplateMultilinePrompt`（段落保留与三种输入通道）与 `TestActionSchemaMultilineMarker`（tag 投影）。

内部身份字段恒隐藏于配置面板（`catalog.ts` 的 `panelConfigSchema`）：action 的 `action_id`、connector.call 的 `connector_code/capability/fingerprint`（无论 capability 是否已解析）、agent 的 `agent_code/agent_version`。智能体专用面板通过发布版本选择器同时写入编码与版本号。字段级 JSON 兜底不受影响（身份键不在 `arguments`）。测试见 `tests/workflow/panel-config.test.ts` 与 `panel-config.node.test.ts`。

### 动作事件节点面板

`trigger.action_event` 使用专用配置面板 `action-event-panel.vue`，经 `node-renderers.ts` 的内置面板表注册（`trigger.*` 为引擎保留，下游组合不可注册）；其余节点仍走通用 SchemaForm。来源动作下拉候选 = catalog 中 `event_trigger_candidate=true` 的动作（服务端已按权限过滤），显示名称 + action_id 并支持搜索；存量配置动作失效时显示错误态与重选入口。选中后展示 `event_fields.input/output` 字段树；动作声明 `event_fields.resource=true` 时，树中同时显示 `resource_id`、`resource_type`，条件行与映射行的路径选择器由此生成合法 `$input/...` 路径（含 `~0`/`~1` 转义），也允许手写路径。

条件行按字段类型给比较值控件（JSON 兜底），增删行，空条件 = 不过滤；路径切换到不同类型字段时重置比较值，非法 JSON 或类型不符的比较值行内标红并阻止保存（保留最后一个可解析值）。映射行为「运行输入字段名 + 来源路径」，填写字段名后来源路径必填；「一键默认映射」将来源动作 output 字段同名全映射（显式操作，不自动执行），保留名字段按 `id→record`、`*_id→*_ref`、`*token→*token_value` 改名，无法安全改名的跳过并提示数量；有资源声明时默认映射加入 `resource_id ← $input/resource_id` 和 `resource_type ← $input/resource_type`。没有可用默认项时面板提示原因并保留手工映射。切换来源动作会清空条件与映射。客户端校验与服务端 validateBinding 对齐（路径 ≤512 字节、键 ≤128 字节、比较值 ≤1024 字节、filters ≤32、mapping ≤64，UI 同步限制行数）。

图可移植性扫描对 `trigger.action_event` 的 filters/mapping 豁免：事件条件的键是事件路径、值是比较值，按 `validEventPath` 与字段类型校验，不套用配置保留名或环境地址规则（后端 `ValidateConfig` 走 `portableActionEvent`，前端 `validDraft` 仅扫描其余配置键）；映射键成为触发器输出字段名，只要来源是合法事件引用路径，就可以使用 `resource_id` 等键名。`describe()` 按 `config.mapping` 键派生触发器输出 Schema（类型尽力从事件字段推断，未知为通用值），下游绑定选择器实时枚举映射键；后端 OutputSchema、compile、schema_version 与事件匹配/validateBinding 语义不变。纯逻辑沉淀于 `utils/workflow/action-event.ts`，测试见 `tests/workflow/action-event.test.ts` 与后端 `TestWorkflowActionEventPortableConfig`。
## Action 完成事件

启用工作流调度时，租户内成功执行的 write、destructive 动作在审计后写入 `action.completed`。幂等回放沿用首次执行的事件。Envelope 的 aggregate_id 是规范 Action ID，tenant_id 和 actor_id 来自执行身份。输入摘要和输出引用来自 Action Metadata 的 CompletionFields 白名单，每个字段保留最多 1024 字节的 JSON 标量。目录的 event_trigger_candidate 和 event_fields 给出可绑定动作及其字段。新注册的字段应选择实际请求或成功响应中的安全业务标量。只有每次成功都能提供审计资源 ID 与类型的动作才声明 `CompletionFields.Resource`。例如 `ai.agent_create` 提供 code、name、status、revision 输出以及新智能体的资源引用。已有工作流和示例动作保留原有的投影字段，以便已保存的映射继续解析。

源业务提交与完成事件追加分属两个事务。追加失败会记录告警，成功响应和审计仍有效；此窗口可能遗漏事件。已入库事件按 Outbox 策略重试。独立 worker 从已提交事件恢复租户，按 action_id 匹配事发时已存在、消费时仍启用且配置未变的绑定。工作流须已启用并有发布版本。

### 触发器绑定 API

画布中的 `trigger.action_event` 节点配置 + 发布是唯一用户入口，无需另行创建订阅。发布在工作流父行锁保护的同一事务内，将节点的 action_id、filters、mapping、allow_workflow 同步为唯一且启用的 action_event 绑定；已有绑定保留最早一行的 ID 并覆盖配置，清理其余历史手工绑定。发布不含事件节点的手动工作流时删除全部 action_event 绑定。校验复用绑定规则，按运行期相同的 owner 当前授权（账号、租户、主体、访问面）判断来源动作可执行性，失败返回 graph_json 字段级中文错误，版本、revision 和绑定均回滚。

每次发布刷新绑定 updated_at（即使配置未变），发布前发生的事件不追溯触发。草稿保存不修改绑定，运行期始终使用发布版本。停用工作流保留绑定，匹配期检查工作流 enabled；重新启用恢复订阅。删除工作流时同步停用并保留全部绑定。运行入队与删除通过父行锁串行检查，事件消费者在锁内发现工作流已删除时直接跳过。

下表管理 Action 为兼容 API（无独立管理 UI），手工增删、配置和启停即时生效，但会在下次发布时被画布同步覆盖。get/list 保留用于排查。读取走对应 Action 权限，修改还要求调用者是工作流 owner。所有写操作使用工作流当前 revision，返回新 revision 和 trigger_id。

| Action | 参数 |
| --- | --- |
| workflow.trigger_create | code、revision、kind（action_event）、config、enabled（默认 false） |
| workflow.trigger_update | code、revision、trigger_id、完整 config |
| workflow.trigger_set_enabled | code、revision、trigger_id、enabled |
| workflow.trigger_delete | code、revision、trigger_id |
| workflow.trigger_get / trigger_list | code 加 trigger_id 获取单条，或 code 加标准分页参数列举 |

例如，将演示文档创建事件的输出引用映射到 Run 输入：

```json
{
  "code": "document-review",
  "revision": 2,
  "kind": "action_event",
  "enabled": true,
  "config": {
    "action_id": "demo.doc_create",
    "filters": {"$input/input/title": "待复核"},
    "mapping": {"document_id": "$input/output/id"}
  }
}
```

事件的 `$input` 指向摘要对象。filters 中每个键是已有字段映射语法的路径，所有路径存在且值与声明的 JSON 值相等时才启动。mapping 的键是 Run 输入的顶层字段；缺失映射来源时，绑定处理返回包含路径的错误，由 Outbox 重试并记录失败；本次绑定不会创建运行。消费时固定发布版本、owner 当前授权版本、source_event_id 和 trigger_id。逐节点鉴权复用工作流执行内核。运行记录与入队请求在一个事务提交，租户、事件、绑定的数据库唯一约束保证重复或并发投递只启动一次。删除绑定后运行记录仍保留原始标识。

来自工作流节点的事件默认跳过。绑定设置 `allow_workflow: true` 时从源事件继承深度并加一。外层从 1 开始，第 4 层写入中文失败原因和来源引用，调度到此终止。可用 workflow.run_list / run_get 查看记录。

## HTTP 请求节点

用 `http` 节点把工作流数据发给外部服务。例如，手动触发器 `start` 收到订单号和订单对象后，下面的节点配置将订单同步到对应的外部 API。

```json
{
  "method": "POST",
  "url": "https://orders.example.com/orders/${$nodes/start/number}",
  "headers": {"Accept": "application/json"},
  "query": {"source": "ainp"},
  "body_type": "json",
  "body": "${$nodes/start/order}",
  "credential_name": "orders-api",
  "timeout_seconds": 30,
  "success_min": 200,
  "success_max": 299,
  "retries": 0
}
```

- 方法支持 GET、POST、PUT、PATCH、DELETE、HEAD。请求体可选 `none`（默认）、`json`、`form`（字符串键值对）或 `raw`（文本）。`url`、请求头值、查询值和请求体支持 `${$input/...}` 与 `${$nodes/<可达上游>/...}`。整段表达式保留 JSON 类型，嵌在文本中的表达式接受标量。用 `query` 传查询参数时平台会执行 URL 编码。
- 运行默认以 2xx 为成功，可调整包含两端的状态码区间。超时默认 30 秒，最大 600 秒，涵盖读取响应与所有尝试。重试默认为零，最多额外尝试五次。写操作重试可能再次提交同一订单，外部系统支持幂等键时可通过请求头传递稳定业务标识。
- 节点返回 `status_code`、`headers`、`body`、`duration_ms`。响应头上限 64 KiB，响应体读取上限 1 MiB。JSON 及 `+json` 媒体类型按 JSON 值返回，超限或格式错误时节点失败；其他正文按文本截断，使用凭据时超长文本整体隐去。HEAD 和空响应的正文为空字符串。

### 目标地址和连接检查

共享 worker 和预览 API 均可访问任意公网 HTTP/HTTPS 域名和端口。每次建立连接先检查全部 DNS 结果，再连接选中的 IP，并在发送请求前核对套接字对端。每次重定向执行相同检查，最多跟随三次。请求走直接连接。

| 固定拒绝的地址 | 范围或示例 |
| --- | --- |
| 环回、未指定、链路本地、组播 | IPv4 和 IPv6，包括 IPv4 映射的 IPv6 表示 |
| 私网、共享地址、云平台内部地址 | RFC1918、IPv6 ULA、100.64.0.0/10、169.254.169.254、fd00:ec2::254、168.63.129.16 |
| IPv4 特殊用途 | 当前网络、协议分配段中的非公网地址、文档地址、基准测试、已弃用的 6to4 中继段、保留地址 |
| IPv6 特殊用途 | 全球单播范围以外的地址、Teredo、6to4、文档、基准测试与 ORCHID 段 |

命中时显示「目标为内网地址，外网目标不受限制」。拒绝范围固化在代码中。云租户访问自有内网由后续工单通过租户自有 runner 出口承接。

### 租户凭据和测试预览

凭据管理使用 `workflow.credential_create`、`workflow.credential_list` 和 `workflow.credential_delete`。创建时传 `name`、`origin`（密钥所属服务的协议、主机与端口）、`mode` 和只写的 `value`。模式 `bearer` 注入 Authorization，`header`、`query` 另传 `key` 指定注入位置。密钥按租户加密，列表返回名称、服务源和注入方式。节点仅保存名称，运行时按当前租户解析。密钥只发送给其所属服务；跨源重定向重新检查目标，并去除凭据。

节点输入快照只记录凭据名称。响应中过滤敏感头、敏感 JSON 字段和回显的注入值；错误摘要不包含请求 URL 或上游原文。业务密钥通过凭据管理录入，图中使用逻辑引用。

配置抽屉通过 `POST /api/v1/workflows/http_test` 传入 `config`，可附示例 `input` 及以节点 ID 为键的 `parents`。服务使用当前编辑态配置发送一次真实请求，复用正式运行的凭据、连接检查、超时、响应上限和脱敏规则。权限为 `workflow.update`，平台审计记录操作者与成败。该接口可独立用于尚未发布的图。

## 草稿试运行

编辑器的「试运行」仅向有 workflow.update 权限的编辑账号开放。输入表单与发布运行共用 RunInput / SchemaForm；必须先确认「真实执行动作，可能修改业务数据」警告，再串行保存编辑内容并以当前 revision 调用 workflow.draft_run。此动作不暴露给 AI 工具，不要求已发布或启用；无草稿、revision 冲突、非法拓扑、节点准入或租户策略不满足时拒绝创建 Run。

服务端锁定工作流父记录，读取当前草稿并执行 Validate + Eino Compile 和发布准入预检；运行固定 version_id（草稿行）及独立 graph_snapshot。后续保存或发布不得改变既有试运行的执行图；Worker、检查点恢复、沙箱授权和历史节点 Schema 读取均使用该快照。发布运行继续读取已发布版本，不读取草稿快照。升级前执行迁移 0096；不增加环境变量。

草稿运行 trigger_source 固定为 draft_debug；写入/删除仍受租户节点执行双开关约束，沿用身份重鉴权、审计、超时、取消和任务重试，无逐节点确认。action.completed 仍保留业务完成事实，但匹配触发器前按可信 metadata.workflow_run_id 在当前租户回查运行，草稿来源一律跳过，allow_workflow=true 也不例外，生产运行的深度规则不变。

workflow.run_list 接受可选 trigger_source，服务端先过滤再分页。历史和详情标记「草稿」，与生产运行共用轮询、节点快照和取消入口。画布仅回显与当前已保存图一致的运行，后续编辑立即清除旧状态，避免草稿行 ID 不变导致旧快照误标。

## 单节点调试

节点工具条与检查器的「节点调试」入口要求 `workflow.update`，只读态禁用。入口把节点下方的结果面板展开为输入态（`node-debug.vue` 内嵌表单，不再是弹窗）：默认调用 `workflow.node_run_latest` 预填，也可手动重新预填；无历史时手填。`$input` 复用 RunInput，每个可达上游的模拟输出按其 output_schema 编辑，支持结构化与 JSON 切换。提交前串行保存草稿，携带 revision 防止执行旧配置；调试真实执行，仅提示副作用说明，不弹逐次确认。发起后面板切结果态回显运行进度，终态按「失败展开、成功折叠」收口。

`workflow.node_debug` 接受 `{code, node_id, input, upstream, revision?}`，upstream 只允许目标节点的可达上游 ID。服务锁定工作流记录，读取当前草稿，保存完整 graph_snapshot 和独立 node_debug_snapshot（迁移 0097），再经现有 Outbox → Job 入队。不要求图可编译为完整流程；目标节点仍按现有配置、租户双开关、创建者与触发者权限准入。Worker 只调用目标节点的 nodeRunner，使用保存的模拟上游，不执行其他节点；复用身份重鉴权、审计、幂等、重试、超时与取消。运行来源为 `node_debug`，完成事件与草稿试运行一样永不扇出。

`workflow.node_run_latest` 接受 `{code, node_id}`，权限为同名 Action 权限；在当前租户、当前工作流内按节点开始时间倒序取最近快照，无记录返回 null。结果在节点快照上增加 `run_id`、`trigger_source` 与来源运行的 `run_input`。结果面板轮询 run_get/node_run_list 展示输出、错误和节点起止时间差，历史支持节点调试来源过滤与徽标；这些查询分别使用原有权限。HTTP 预览继续保持原行为。无新增环境变量。

离线验证：`go test ./tests -run 'TestWorkflow(NodeDebug|DraftRun)'`；有 PostgreSQL/Redis 测试夹具时覆盖独立 Worker 的单节点、mock 映射、历史来源和租户隔离，缺失时按约定跳过。前端 `pnpm test:workflow` 包含 Vitest 组件与 tsx 纯逻辑双 runner。

## 节点运行结果吸附面板

`node-result-panel.vue` 渲染在节点卡片正下方、同宽的浮层插槽（`workflow-node.vue` 的 `node-panel-slot`，absolute 定位不改节点尺寸与边几何），z-index 高于边线，接受遮挡下游画布。三态与展开决策沉淀在 `src/utils/workflow/result-panel.ts`：无运行记录不渲染；有记录折叠为徽章条（语义色状态点 + 来源 tag「调试/试运行/发布」+ 耗时 + 150ms 旋转箭头）；展开为 I/O 内容区（最大高度 320px 内滚动，沿用编辑器浮层 token 与滚动条视觉）。失败默认展开、成功/跳过默认折叠（`defaultExpanded`/`expansionTransition`），全画布手风琴同时只展开一个（`accordion`，index.vue 的 `panelNodeId`）。面板只认最近一次运行：live 记录、调试轮询记录与 `node_run_latest` 三者取 started_at 最新；历史经「在检查器查看历史」跳转检查器弹窗。试运行全图每个跑过的节点发折叠徽章条，分支跳过节点显示跳过提示；只读模式面板可见、无调试入口。加载 skeleton、reduced-motion 全降级、静置零常驻动效。

配置抽屉回归纯配置 + 名称/描述（`NodeInspector` 移出抽屉，由面板历史入口以弹窗打开）；调试输入态收进面板，抽屉不再有调试段。

### 媒体字段渲染与纯 URL 查看器适配

快照树（`snapshot-tree.ts`/`snapshot-tree.vue`）对字符串字段自动识别媒体：http(s) URL 命中扩展名白名单（图片 png/jpg/jpeg/gif/webp/bmp/svg；视频 mp4/webm/mov/m4v，query/fragment 不参与判定），或按 Schema 标记、同级 `mime_type` / `mime` / `media_type` 和生成节点类型识别无扩展名的 `url`。优先预览附件，供应商 `original_url` 不自动加载。纯逻辑在 `src/utils/workflow/media.ts`。图片行内懒加载缩略，视频为图标 + 时长占位；加载失败回退普通链接不阻塞树渲染。点击缩略经 `mediaPreviewSource` 适配为 `AttachmentUrlSource {url, name, contentType}`（name 取字段路径用户语言 title），复用公共 `attachment-preview.vue` 内置查看器（图片缩放/拖拽、video 播放），不新建第二套查看器。`useAttachmentPreview.open` 接受 URL 描述符：直接 fetch 成 blob、沿用 50MiB 上限与错误态，响应 content-type 优先、描述符兜底；下载复用 blob。媒体缩略与查看器在面板、检查器与运行详情同一渲染组件生效。不做 URL 内容嗅探/proxy。

附件 ID 媒体：`image.generate`/`video.generate` 输出 `attachment_id`（UUID），`describe` 在其 output schema 的 `attachment_id` 字段打前端派生标记 `x-ainp-media: image|video`（生成节点由后端 Schema 标记，前端兼容旧目录）。快照树对命中该标记或媒体节点自身 `attachment_id` 字段的 UUID 值渲染附件缩略：`fetchAttachment` 去重拉元数据后经 `useAttachmentGridThumbs` 限并发加载 thumb 变体并回收 Object URL，thumb 未就绪显示类型图标占位；点击以附件 ID 打开同一 `attachment-preview.vue` 查看器（preview 事件类型为 `string | AttachmentUrlSource`）。end 映射字段的标记经 `pathSchema` 传递到运行输出 schema，运行详情因此与检查器/吸附面板一致地缩略媒体。

有序图片组：`images` 数组展开后，每个数组项行按返回顺序直接携带缩略与「复制原文件」操作——对象项取其 `attachment_id`（同级 `mime_type`/`revision` 参与判定），早期仅含 ID 的数组项经目录标记的 items schema 识别。项行仍可展开查看 revision、尺寸等字段，子行与项行共用同一附件元数据，不重复拉取。逐张点击缩略即按序打开同一查看器，不新建第二套媒体查看器。

## 节点检查器与运行时间线

结果面板的「在检查器查看历史」打开检查器弹窗（悬浮工具条和右键菜单的「检查器」仍打开配置抽屉）。检查器经 `workflow.node_run_latest` 展示该节点最近一次记录：状态/来源徽标（发布/草稿/节点调试）、起止时间、耗时与错误，输入/输出为 schema 驱动的结构化树；无记录时显示空态与调试引导。检查器内嵌「节点调试」入口（只读或草稿不可用时禁用），点击关闭弹窗并把结果面板展开为输入态；调试运行经运行面板的轮询链路回显：run-panel 的 snapshot 事件携带当前 Run，编辑器据此驱动检查器在运行进行中刷新最近记录。

`NodeSnapshot` 升级为单一结构化组件，在检查器、结果面板与运行详情中复用：输入/输出按 schema 树展示（字段 title/类型/嵌套折叠/复制取值路径/媒体缩略，无 schema 时按值推断），「结构化 | JSON」为节头右侧 segmented 切换（输入/输出节头各一组，共享同一状态），错误置顶，状态/来源/耗时徽标可选（`meta`）；耗时统一经 `run-motion.ts` 的 `motionDuration`（<1000ms 显示 ms，否则 `x.x s`）。纯逻辑沉淀在 `src/views/ai/workflow-editor/snapshot-tree.ts`（snapshotRows）与 `src/utils/workflow/run-timeline.ts`（runTimeline 按 started_at 排序、缺失时间稳定置底）。

视频任务阶段展示以服务端事实为准：`NodeSnapshot` 显示当前阶段（`workflow.video_stage` CodeTag）、视频总耗时与进行中任务的当前阶段耗时，`error_category` 映射为 `workflow.videoError.*` 脱敏文案，`unknown` 阶段额外显示「结果未知」警告，提示稍后刷新确认、勿直接重新提交以免重复付费。「已发生阶段」折叠列表按 `video.history` 逐条渲染阶段、开始/结束时间与阶段耗时，进行中阶段无结束时间；未观测阶段不显示，旧记录无 `history` 时不渲染列表，不推算百分比，终态耗时由服务端冻结。结果面板折叠条与运行详情节点行同样显示当前阶段徽标。纯逻辑在 `src/utils/workflow/video-stage.ts`（videoStageHistory/videoErrorKey）。同步生图节点没有阶段事实，仅展示真实可得的状态与耗时。切换 Run、取消与卸载沿用 generation 守卫与定时器清理，调试轮询在卸载后不再重排，旧响应不覆盖当前选择。

运行历史 tab 为主从双栏运行工作台（`run-panel.vue`）：顶部「手动运行」紧凑卡（标题 + 副标题，未启用/未发布为卡内 warning 提示条，RunInput 能力不变）；下方左列约 340px 运行记录 + 右列自适应运行报告，总宽 1080px 居中，容器 <900px 回落上下堆叠。列表行 = 状态图标（成功绿勾/失败红叉/运行中 spinner/排队灰点）+ 相对化时间（`formatRelativeDayTime`）+ 来源胶囊（手动/草稿试运行/节点调试/助手/动作事件/工作流六种全标）+ 人类可读耗时；UUID 不再出现在列表，整行可点、键盘可达（role/tabindex/Enter/Space）、选中态左侧主题色条；来源筛选并入工具行，刷新为 ghost 图标按钮，空态带引导文案，>20 条保留分页。详情为报告式头部：标题「运行详情」，元信息 = 状态点胶囊 + 来源 tag + 版本 badge（草稿/发布 vN，解析不到回落「已发布」）+ 开始时间 + 耗时；运行 ID 仅留「复制运行 ID」图标按钮（tooltip + toast），界面不直接显示完整 ID；运行中保留取消按钮，失败摘要 Alert 保留。节点时间线行 = 节点类型图标（`node-icons.ts`）+ 状态点 + 耗时，整行 header 可点展开 I/O（chevron 旋转），迭代逐轮时间线行为不变。run 级输出 schema 经 `endOutputSchema`（catalog.ts，end 映射 + pathSchema 派生）传入，媒体缩略生效；无 end/无映射回落无 schema 结构化树。各区块按 `workflow.run`/`run_list`/`run_get`/`node_run_list`/`run_cancel` 现有 hasAuth 条件渲染。视觉套用 `editor-tokens.scss`（圆角 12/软阴影/细描边/150–200ms 微动效），暗色模式同步，内部滚动区走统一 scrollbar mixin。不新增后端接口与轮询/取消/幂等逻辑，无新增环境变量。前端测试见 `tests/workflow/snapshot-tree.test.ts`、`snapshot-tree.node.test.ts`、`node-inspector.test.ts`、`run-panel.test.ts`、`run-history.node.test.ts`、`media-preview.test.ts` 与 `video-stage.node.test.ts`。

### 智能体节点

画布节点类型仍为 `agent`。新建时默认选「自定义智能体」，在画布中直接选择语言模型、编写指令和用户消息。需要复用管理后台配置时，选「引用已有智能体」，从可见的已启用智能体中选择具体发布版本。切换模式保留用户消息、素材、对应绑定和输出配置，清除其他设置，包括未保存的提示词、模型、版本、工具和超时。修改节点不会反写管理后台。

以下自定义示例使用租户已配置的 `analysis` 别名。模型须支持所选推理强度。清空 `tools` 和知识库选择即可完全关闭自定义工具。

```json
{
  "mode": "custom",
  "system_prompt": "你是商品分析助手。\n把事实与建议分段列出。",
  "arguments": {
    "model_alias": "analysis",
    "message": "商品名称：${$input/name}\n说明：${$input/description}"
  },
  "reasoning_effort": "low",
  "temperature": 1,
  "top_p": 1,
  "max_output_tokens": 2048,
  "tools": []
}
```

以下示例引用已发布的第三版。系统指令先按共享解析器合并契约与租户指令，再追加本节点的固定补充指令。最后以 user 消息提交任务。旧 `message_template` 仍会用解析后的消息一次性替换所有 `{{message}}`，替换结果不再解析。

```json
{
  "mode": "reference",
  "agent_code": "storyboard",
  "agent_version": 3,
  "system_prompt": "按时间顺序列出镜头。",
  "message_template": "请处理以下任务：\n{{message}}",
  "mapping": { "message": "$input/request" }
}
```

| 情况 | 发布、调试与执行约定 |
| --- | --- |
| 自定义模型 | 沿用显式 Alias 的 `ai.alias_list` 权限。目录只提供可用的流式文本模型。固定值发布时解析，`mapping.model_alias` 或完整表达式 `${$input/model}` 动态绑定时检查是否有可行组合，执行前按实际值复验。无权、停用、别名为空或参数冲突均报字段错误，无默认回退。 |
| 自定义工具 | 可搜索、增删，工具和知识库均为空时不建 Scope，也不要求模型支持工具。可选工具须能在后台投影。选择只读 Action（如 `action:system.role_list`）只会缩小已有契约下的渐进发现范围。发起人须有对应权限。 |
| 引用版本 | 按本租户的编码和正整数版本号解析 release。私有版本仅所有者可用。模型和生成参数继承版本，面板可补充固定指令、用户消息和本节点的输出约定。服务端在发布或调试时重新计算 `reference_tools`，保留契约必选，新增后台绑定不会进入已固定的集合，撤权后禁止调用。 |
| 共同权限 | 发布按创建者检查，执行加载当前创建者和触发者并取权限交集。工具选择、实时投影和执行均受风险及确认规则限制。写入、外部、付费、破坏性、高风险、需确认、客户端履行和异步等待工具不可用。 |
| 超时 | 显式模式省略 `timeout_seconds` 时不加业务截止，可选正整数秒。无 `mode` 的历史图仍为引用模式，未填沿用 120 秒，已填保留 1–600 秒。用户取消、工作流 Job 一小时保护和单轮模型 300 秒保护均生效。 |

`workflow.node_catalog.agent` 返回 `models`、`releases`、`tools` 和可选的 `knowledge`。切换模型保留已有值并提示冲突。采样温度允许 0 至目录上限，Top P 大于 0 且不超过 1。推理强度按目录的 `efforts` 选择，值为该档所需的最小输出词元数。使用独立思考预留时，温度只能省略或为 1，Top P 只能省略或不低于 0.95。单次输出不得超过部署上限。模型协议、地址、密钥与内部 ID 不写入图。

#### 图片、说明书与知识库

两种模式都在用户消息下面选择图片与文档。可以上传、预览图片或 PDF、替换、移除、上下移动，也可以按位置插入变量。纯文本节点无需填写素材。下例先读取两张商品图，再读取说明书。触发器应把 `photos` 声明为图片列表，把 `manual` 声明为文件。

```json
{
  "mode": "custom",
  "arguments": {
    "model_alias": "analysis",
    "message": "对照说明书比较两个视角，列出可核实的卖点。",
    "references": [
      { "path": "$input/photos/0" },
      { "path": "$input/photos/1" },
      { "path": "$input/manual" }
    ]
  }
}
```

- 固定项使用一期 `MediaRef`。变量支持整组、单项和下标，例如 `$nodes/draw/images`、`$nodes/draw/images/0`、循环体内的 `$item/photo`。整字段 `mapping.references` 优先，列表在原位按顺序展开。动态结果中的路径不会再次执行。
- 每次最多 4 个素材，每个最多 10 MiB。支持 JPEG、PNG、GIF、WebP 和 PDF、DOCX、XLSX、UTF-8 TXT/MD。图片合计最多 20 MiB，模型目录的 `max_images` 为 0 时只支持文本和文档。文档合计最多 10 万字符。模型和供应商可以有更小的单次限制。超限时请先减少素材、压缩图片或选择窗口更大的模型，系统不会静默丢图或截断说明书。
- 知识库默认留空。选择后图中只保存 `knowledge_codes` 逻辑编码数组，最多 16 个。自定义模式需要支持工具的模型。引用模式还要求原智能体具有已启用的检索工具和对应知识库绑定。换版本或切模式清空选择，不修改后台绑定。清空后节点不提供检索工具。
- 输出 `knowledge.status` 的 `not_searched` 表示模型未调用检索，`empty` 表示未命中，`recalled` 表示已命中。`knowledge.sources` 仅含去重的片段引用。未绑定时省略 `knowledge`。库停用、索引失效与访问权限撤销会使节点失败，检查错误后重新选择或清除绑定。
- 正式运行、草稿和单节点调试共用解析与授权。每轮迭代有独立的节点运行和工具范围。素材字节、文档派生文本和检索原文仅用于当前调用，不写入图、消息历史或执行账本。最终模型回答仍是工作流输出，请按业务需要控制输出和历史访问权限。
- 本次沿用图 JSON 和工作流版本保留链接，无数据库迁移或环境变量变更。旧图可直接运行。回退前先停用含新字段的版本，恢复原纯文本版本并排空在途任务，再回退 API 和 Worker。

#### 输入、输出与调试扩展契约

- 输入入口为 `AgentConfig` 的 `arguments`、`mapping` 和 `AgentRequest.ModelRequest`。用户消息支持整值、标量拼接及循环内的 `$item`、`$index`。映射覆盖同名常量。整值对象、数组和数字按 JSON 传到用户文本，空值报错。固定 `system_prompt` 禁止变量表达式及映射。素材经服务端复核后追加到用户消息，知识只通过工具结果返回。
- `AgentOutput` 保留 `text`、`agent_run_id`、`usage.input_tokens`、`usage.output_tokens`。未声明 `output_mode` 的旧图沿用原行为，末轮文本为合法 JSON 时附带 `structured`。新节点默认 `output_mode: "text"`，只将回答作为文本输出。
- 正式运行按 `WorkflowRun.version_id` 取不可变图。草稿与单节点调试按入队时的 `graph_snapshot` 取图，单节点模拟上游存于 `node_debug_snapshot`。循环通过父 NodeRun、子节点标识及下标区分。每个 NodeRun 独立构造请求，入参落 `input_json`，末轮结果落 `output_json`，不读写工作台会话。
- 升级前备份，按迁移入口执行 `ainp-migrate up` 至 0102，再更新 API 和 Worker。无新增生产环境变量。自定义 Run 通过租户复合外键关联工作流节点，`agent_version_id` 为 NULL，记录实际别名。会话和引用 Run 保留原版本。回退须停写并先检查自定义运行历史，参见 [Agent Runtime](ai-agent-runtime.md#工作流智能体运行)。

#### 从示例声明结构化输出

自定义和引用两种模式都可选择「结构化输出」。粘贴 [三分镜示例](../../platform/tests/testdata/workflow/agent-scenes.json)，点击「推导并应用结构」，检查字段树。数值中有小数时推导为 `number`，只有整数时为 `integer`。允许把标量改为 `string`、`boolean`、`integer` 或 `number`。视频时长应保留整数。应用后只保存 `output_mode: "structured"` 和 `output_schema`，示例值不进入版本或模型指令。修改结构后检查下游映射，切回普通文本会移除结构。

[可导入的测试图及完整推导结果](../../platform/tests/testdata/workflow/agent-storyboard.json) 使用测试别名 `fake-chat`、`image-b`、`video-b`。实用前替换为租户有权使用的模型并确认媒体费用。示例中两种媒体节点已设置付费授权，自动化测试使用确定性替身。[变量树与循环项选择](../../platform/tests/testdata/workflow/agent-pickers.png) 为组件测试展开后生成的静态视图。

1. 以 `$nodes/director/structured/scenes` 作为迭代来源。也可整值传递 `$nodes/director/structured` 或直接读取 `$nodes/director/structured/scenes/1/narration`。
2. 在循环体绑定 `$item/image_prompt`、`$item/video_prompt`、`$item/duration` 和 `$item/audio`。整值保留数字、布尔等 JSON 类型，拼接文本只插入标量。循环体仍只允许当前项、序号和体内直接前驱。
3. 结束节点用 `$nodes/loop/durations` 取按原顺序收集的时长。已声明的数组允许返回空列表，此时执行零轮。发布、调试和运行记录按各自固定的图读取结构。

根为非空对象，对象的 `required` 列出全部字段，`additionalProperties` 固定为 `false`。字段不可为 null，数组元素必须同构，禁止默认值、常量和外部引用。示例含空数组时补一个元素，遇到重复键、空对象、null 或类型冲突时按提示位置修正。响应中第二项的时长若为字符串，节点报 `structured.scenes[1].duration：预期 integer，请按声明类型返回非 null 值`。缺字段、重复键、额外字段或非法 JSON 同样终止，未提交成功结果，不自动重调模型。

沿用现有图 JSON 和快照，不新增迁移或生产环境变量。先更新 API 和 Worker，再启用编辑器。回退前停用含新字段的版本并排空在途任务，切回升级前的版本及草稿，旧程序不识别新字段。

### 图片和视频生成节点

`image.generate` 和 `video.generate` 均要求 `waive_confirmation: true` 授权付费生成。提示词由 `arguments.prompt` 或 `mapping.prompt` 提供。未设置 `model_alias` 的旧图继续使用当前租户的默认模型，保留原有授权。显式选择或绑定别名要求 `ai.alias_list`，发布时检查创建者，工作流执行时使用创建者与触发者的实时权限交集。没有该权限时目录不返回模型列表。别名缺失、类型错误、已停用、空字符串、null 或无权限均不会触发显式选择的回退。

`workflow.node_catalog.media_models` 仅提供业务别名、显示名、种类、默认标记、参数和模式。编辑器按这些规则显示选项。切换时保留已有参数和映射，冲突项可清除或改回原模型。可选参数清除时删除键，显式 false 原样发送。数值 0 保留到校验，本期各协议的数量和秒数都不接受显式 0。未提供默认值的字段省略后交由模型决定。凭据、端点、Deployment ID、Metadata、任务超时和供应商私有选项均不可配置。

配置示例使用完整变量绑定，`mapping` 优先于同名常量。发布时检查已知字段和可行组合；执行时用解析出的完整值复核权限和当前能力。下表中示例别名由租户自行配置。

```json
{
  "waive_confirmation": true,
  "arguments": {"prompt": "纸船驶过湖面", "generate_audio": false, "watermark": false},
  "mapping": {"model_alias": "$input/model", "duration": "$input/seconds"}
}
```

| 运行输入 | 实际调用 |
| --- | --- |
| `{"model":"clip-a","seconds":-1}`，clip-a 为方舟 2.5 | 提交 clip-a，智能时长，关闭音频与水印 |
| `{"model":"clip-b","seconds":5}`，clip-b 为百炼 | `generate_audio` 不支持，删除该字段后才能提交 |
| `{"model":"","seconds":5}` 或未知别名 | 提示修正 `model_alias`，不调用默认模型 |

#### 图片比例、清晰度与自定义尺寸

`ProjectGeneration` 依据实际 Deployment、图像适配器和能力交集生成目录。像素协议的 `parameters.size.sizing` 提供 `presets`、`custom`、`limits` 和可选 `native`。预设来自 #275 产品表，由 `framework/aimodelruntime/image_sizing.go` 过滤。前端和 Go 契约测试共用 `platform/tests/testdata/workflow/generation.json`。清晰度表示尺寸档位，不写入 `quality`。

| 比例 | 1K | 1.5K | 2K |
| --- | --- | --- | --- |
| 16:9 | 1536×864 | 2048×1152 | 2560×1440 |
| 9:16 | 864×1536 | 1152×2048 | 1440×2560 |
| 1:1 | 1024×1024 | 1536×1536 | 2048×2048 |
| 4:3 | 1280×960 | 1792×1344 | 2304×1728 |
| 3:4 | 960×1280 | 1344×1792 | 1728×2304 |

- 仅新建节点使用目录给出的初值。默认模型支持时，正方形 1K 写入 `arguments.size = "1024x1024"`。没有合法初值则省略对应字段。清空可选参数也会恢复模型默认，实际计费按供应商规则。
- 像素型协议只发送 `size`。精确命中预设时回显比例和档位，其他宽高进入自定义。历史 `*` 继续识别，发送前规范为 `x`。编辑 1200 和 1600 可查看 3:4 和 192 万像素，点「应用推荐尺寸」后才替换。推荐值和档位均从实际参数推导，图中不保存 UI 模式。
- OpenRouter 从 `limits.image_parameters` 的 `resolution`、`aspect_ratio` 枚举分别投影。原生值原样传输，缺少像素能力时没有自定义入口。仅比例的模型只发送比例。视频仍使用原有 `ratio` 与 `resolution`。
- 打开旧图、复制或切换模型不会补写缺省项。冲突可手动修正或清除。字符串模板和整值绑定继续使用变量选择器，`mapping` 优先。草稿允许暂存未完成的尺寸，发布、单节点调试和试跑检查静态值。动态别名先检查是否存在可用组合，每轮解析完变量后再按实际模型检查，非法值不调用供应商。

像素型部署可在 `limits.image_pixels` 显式设置 `min_width`、`max_width`、`min_height`、`max_height`、`min_pixels`、`max_pixels`、`max_aspect`（长边除以短边上限）、`step`（两边均须为其倍数）。0 或省略表示未声明。没有额外规则时仅检查正整数格式和既有 32 字节上限。像素乘积用精确整数计算。

[火山方舟 Doubao-Seedream-5.5 教程](https://www.volcengine.com/docs/ark/seedream-5-5?lang=zh) 的模型对比和图片生成 size 参数明确列出 `doubao-seedream-5-5-261028`。仅方舟图像配置与该远端版本同时命中时，额外要求总像素在 921,600 到 8,294,400 之间，宽高比在 1:16 到 16:1 之间，均含端点。原生 1K、1.5K、2K 由模型决定比例。指定比例时使用明确宽高。别名和不透明接入点 ID 不用于猜测版本。代理可显式声明 `image_profile=ark` 及部署像素限制。

#### 生成错误与复现

对上述版本输入 900×900（810,000 像素）可复现本地校验失败，1024×1024 可通过。原始历史记录只有 HTTP 400 时无法证明具体原因。适配器保留既有分类和重试决定，仅从有界响应中读取白名单错误码、参数名和格式受限的请求 ID。模型调用和节点记录的 `media_failure` 包含分类、阶段、可用的 HTTP 状态与追踪标识、受控原因和建议。查询按用户语言展示，禁止把供应商消息、提示词、响应体、凭据和下载地址复制到诊断。

可用大小变量在「逐项迭代」内依次传入合法或越界值。失败后在画布、检查器或运行历史查看节点名、模型别名和从 1 开始的轮次。总数取迭代输入长度。展开技术详情查看请求和追踪标识，历史节点已删除时无法定位。升级前记录的诊断为空，应核对原任务状态，尤其是视频提交结果未知时。

升级已有数据库时先执行 `0104_media_failure.sql`，再更新 API 与 worker。两列均允许 NULL，回滚应用可保留列。确需撤销结构时先停用新版本并备份诊断，再执行 `down/0104_media_failure.sql`，会删除新增诊断，保留原错误摘要、视频检查点和计费记录。

#### 图片请求映射与恢复

发布、草稿试运行、单节点调试和迭代体使用同一套参数解析。节点先替换模板、合并整值映射并固定参考图版本，再由 `workflow.NewMediaRequest` 构造 `MediaRequest`。接入新媒体节点的执行器应复用该边界。只有图中的 `waive_confirmation: true` 可以授权生成，运行输入不能设置授权、恢复状态或请求体。工作流在调用时按当前别名重新校验能力，显式不支持的参数会阻止调用。

| 图片节点字段 | ImageGenerateRequest | 绑定与缺省行为 |
| --- | --- | --- |
| `model_alias` | `ModelAlias`、服务端解析的 `Target` | 固定或整值绑定，省略时读取租户默认模型 |
| `prompt` | `Prompt` | 保留换行、空行和缩进。替换后必须非空，最多 16000 字节 |
| `references` | `References[].Data`、`MediaType` | 固定图片、列表或循环项，按顺序读授权原图。省略即文生图 |
| `size`、`aspect_ratio` | `Size`、`AspectRatio` | 支持字符串模板，如 `${$input/width}x1024`。取值按模型目录校验 |
| `n` | `N` | 数量缺省 1。整值绑定保留整数，不接收字符串数字 |
| `output_format`、`background` | `OutputFormat`、`Background` | 高级参数，可选固定枚举或字符串模板，省略沿用适配器默认值 |
| `watermark` | `Watermark` | 高级参数，清除表示未指定，关闭表示显式布尔值 false |

下图使用合成模型目录并排渲染两个编辑器表单，展开高级参数。左侧生成四张分镜，右侧绑定运行输入中的商品图列表。

![工作流图片节点配置示例](images/workflow-image-generation.png)

图片节点先在运行中的 `output_json` 记录供应商实际返回数，再逐张校验并保存。写入受当前 worker 尝试号和运行状态约束。首图沿用原附件 ID，后续按同一节点运行 ID 和从 1 开始的后续序号派生。不同循环项使用各自的节点运行 ID。

| 结果 | 下游和恢复行为 |
| --- | --- |
| 请求 4 张，返回并保存 4 张 | `requested_count=4`、`returned_count=4`、`count=4`，按响应顺序迭代 `images` |
| 请求 4 张，返回并保存 2 张 | 节点成功，显示少返回提示，实际迭代 2 项，不补发请求 |
| 返回空批次或超过请求数量 | 节点失败，不向下游交付 |
| 第 3 张校验或保存失败 | 继续保存第 4 张，节点失败。可在失败快照预览已保存的 1、2、4，错误指出失败序号，不交给下游 |
| worker 恢复 | 重新按稳定 ID 鉴权并读取原图。只有完整覆盖已记录的返回数才能成功。旧节点无返回数时须覆盖全部请求数。缺图、查询失败或结果未知均不重新调用模型 |

无需新增环境变量或数据库迁移。旧版本无法恢复新写入的在途计数，回退前应等待在途工作流结束。

#### 视频任务关联与异常核对

每个 `video.generate` 节点实例只允许一次付费提交。平台任务标识和逻辑提交键均为 `WorkflowNodeRun.id`，由服务端创建。主图按租户、Run、节点定位，迭代体再按父节点运行 ID 和从 0 开始的下标区分。新建 Run 会产生新任务，可能再次收费。重投同一 Job 只核对原任务。

```mermaid
stateDiagram-v2
    [*] --> submitting: 意图已提交到数据库
    submitting --> submitted: 供应商句柄已保存
    submitted --> queued
    submitted --> generating
    queued --> generating
    submitted --> downloading: 首次查询已成功
    queued --> downloading
    generating --> downloading
    downloading --> saving: 文件通过校验
    saving --> completed: 附件核验与节点终态提交
    submitting --> unknown: 响应丢失
    generating --> expired: 供应商明确报告
    generating --> failed: 供应商明确失败
    downloading --> failed: 下载或文件校验失败
    saving --> failed: 无法保存附件
    generating --> cancelled: 取消
    submitted --> unknown: 中断后无法核对
```

图中省略了重复边。任一轮询阶段均可收到失败、取消或过期。取消 Run 会在终态事务中停止在途任务的本地等待。取消不保证供应商停止生成或退费。中断、检查点写入失败或轮询结果不明时，以最后一次持久化的事实为准。恢复只按原 ID 重新鉴权，读取 ready 视频并核对版本、MIME 和大小。能验证时直接完成，缺失、无权或无法确认时提示核对，禁止重新 Submit 或自动接管轮询。明确失败、取消和过期的终态不会被晚到结果覆盖。

| 存储位置 | 记录与保留 |
| --- | --- |
| `workflow_node_runs.video_task` | 可空 JSONB。记录 `task_id`、`deployment_id`、`invocation_id`、`provider_task_id`、`attachment_id`、`attachment_revision`、`stage`、`error_category` 及各阶段起止时间 `history`。随 NodeRun 保留，无独立 TTL。软删除工作流仍保留历史。 |
| `workflow_node_runs.revision` | 视频检查点的并发版本。写入先锁定当前 Run，复核运行状态、Worker 尝试号、节点状态和版本。网络与文件操作在事务外完成。完成阶段、附件版本、节点输出和终态一起提交。 |
| `ai_model_invocations` | 按租户和平台任务 ID 派生 Invocation ID。实际调用前建账，记录模型、部署和供应商任务号 `provider_request_id`。提交意图中的 ID 是预期关联键，不能证明供应商已经接受请求。 |
| `attachments` | 按平台任务 ID 派生原视频 ID。意图中的附件 ID 是预留键，实际可用性由附件服务核验。文件、版本和清理周期遵循既有附件策略。 |

**内部核对**。授权运维人员在受控只读数据库会话中按可信租户、Run 和 NodeRun 绑定参数。先检查 Invocation、供应商任务和附件状态，再与供应商账单核对。句柄写入 NodeRun 前中断时，可由 Invocation 找到已保存的任务号。两处都缺失也不能推断未扣费。禁止将查询结果中的内部标识发到普通前端、日志或公开讨论。

```sql
SELECT n.run_id, n.id, n.parent_run_id, n.item_index, n.video_task->>'stage' AS stage,
       n.video_task->'history' AS history, n.video_task->>'deployment_id' AS deployment_id,
       n.video_task->>'invocation_id' AS invocation_id, i.status AS invocation_status,
       coalesce(n.video_task->>'provider_task_id', nullif(i.provider_request_id, '')) AS provider_task_id,
       a.id AS attachment_id, a.status AS attachment_status, n.video_task->>'attachment_revision' AS revision
FROM workflow_node_runs n
LEFT JOIN ai_model_invocations i ON i.tenant_id = n.tenant_id AND i.mode = 'video'
    AND i.id = n.video_task->>'invocation_id'
LEFT JOIN attachments a ON a.tenant_id = n.tenant_id AND a.id = n.video_task->>'attachment_id'
WHERE n.tenant_id = $1 AND n.run_id = $2 AND n.id = $3 AND n.video_task IS NOT NULL;
```

**详情投影**。`workflow.node_run_list` 和 `workflow.node_run_latest` 在节点上返回可选的 `video`。同时有节点列表权限的调用者可在 `workflow.run_get` 读取 `video_tasks[]`，每项增加 `node_id`、`node_run_id` 和适用的 `parent_run_id`、`item_index`。三个入口的 `video.history` / `video_tasks[].history` 都按发生顺序返回 `{stage, started_at, finished_at?}`；进行中阶段没有 `finished_at`，终态阶段的结束时间与节点 `finished_at` 一致。旧行 `video_task` 为空时不返回 `video`，运行级 `video_tasks` 为空。耗时单位为毫秒，活跃任务按查询时刻计算，终态按完成时间冻结。终态为瞬时事件，当前阶段耗时为 0。示例为脱敏后的节点片段。

```json
{
  "node_id": "clip",
  "item_index": 1,
  "video": {
    "stage": "unknown",
    "history": [
      {"stage": "submitting", "started_at": "2026-12-15T10:12:00Z", "finished_at": "2026-12-15T10:12:02Z"},
      {"stage": "unknown", "started_at": "2026-12-15T10:12:02Z", "finished_at": "2026-12-15T10:12:14Z"}
    ],
    "error_category": "interrupted",
    "started_at": "2026-12-15T10:12:00Z",
    "finished_at": "2026-12-15T10:12:14Z",
    "elapsed_ms": 14000,
    "stage_elapsed_ms": 0
  }
}
```

错误分类包括 `submit_unknown`、`poll_unknown`、`interrupted`、`checkpoint_failed`、`provider_failed`、`expired`、`cancelled`、`download_failed`、`attachment_failed`。展示使用 `workflow.video_stage` 和实际耗时，不推算百分比。阶段记录不包含请求、提示词、原始响应、链接、凭据或媒体字节。已有工作流输入和输出快照继续遵循原有权限和媒体安全检查。

前端按同一契约投影：`video.history` 渲染「已发生阶段」列表（阶段、起止时间、阶段耗时），`error_category` 映射 `workflow.videoError.*` 脱敏文案（未知分类回落通用失败提示），`unknown` 阶段显示「结果未知」警告并引导稍后刷新确认，不诱导重新付费提交。旧行无 `video` 时不显示阶段区块。

**升级与回退**。维护窗口内暂停新提交、排空在途工作并停旧 Worker，备份后用 `ainp-migrate up` 执行 `0103_workflow_video_task.sql`，检查 `status` 后同步升级 API 和 Worker。新安装由 Host 执行同一迁移。新增按租户与 Invocation、租户与 Run 的部分索引和阶段 CHECK。旧行 `video_task` 为空、`revision` 为 0，不推测历史阶段。旧成功记录继续读取原输出，旧在途记录也只核验已有附件。没有新增环境变量。回退先停止接单和 Worker，核对在途任务，优先保留新增列并回退二进制。仅在尚无视频任务记录的隔离回退演练中使用 `platform/migrations/down/0103_workflow_video_task.sql`，有记录时脚本拒绝删列。需要恢复完整旧结构时使用升级前备份，并先核对备份后的所有付费任务，禁止直接重放或手改迁移账本。

#### 生成结果和原文件交付

图和运行记录只保存附件事实。两种生成节点都有 `media`，包含首项的稳定引用与原文件元数据。旧的 `$nodes/draw/attachment_id` 路径继续可用。只有 ID 的历史记录仍能按节点类型预览和重新鉴权，不回填当时未知的版本或尺寸。图片列表可直接传给参考图参数，绑定时去掉展示字段并重新固定有权访问的版本。

| 路径（相对于生成节点） | 来源与单位 |
| --- | --- |
| `attachment_id`、`revision` | 平台原附件 ID 和原文件 SHA-256。图片取第一项。 |
| `media_type`、`mime_type`、`mime` | 素材类别和实际媒体格式。保留引用中的 `mime`，与 `mime_type` 一致。 |
| `file_size` | 保存的原文件字节数。 |
| `width`、`height` | 原图解码头或视频容器的宽高，单位为像素。 |
| `requested_count`、`returned_count` | 仅图片，分别表示请求和供应商实际返回的张数，旧快照可缺省。 |
| `images`、`count` | 仅图片，按生成响应顺序保存。数量取成功保存的列表长度。可迭代 `$nodes/draw/images`，在体内读 `$item/revision`，或直接取 `$nodes/draw/images/0/width`。 |
| `duration`、`fps`、`has_audio` | 仅视频，依次为容器时长（秒）、视频轨平均帧率（帧/秒）、是否含音轨。无法确认时为 null，包括幂等复用时未保留的轨道信息。 |
| `cover` | 仅视频，已有就绪封面时为 `{"id":"<视频附件标识>","variant":"thumb"}`，可直接传给附件下载准备接口。异步生成的封面可在交付时查询 `thumb_available`。 |

结束节点配置 `{"mapping":{"product":"$nodes/draw/images/0"}}` 后，持久化的 Run 输出如下。

```json
{
  "product": {
    "attachment_id": "10a2cc9d-e194-40ad-95e3-82d018d3e615",
    "revision": "1111111111111111111111111111111111111111111111111111111111111111",
    "media_type": "image", "mime": "image/png", "mime_type": "image/png",
    "file_size": 42800, "width": 640, "height": 480
  }
}
```

将 `product` 中的 `attachment_id`、`revision` 发给 `POST /api/v1/workflows/media_resolve`。旧结果可只传 ID。返回信封的 `data` 示例使用占位符，真实临时链接不得复制进图、日志或工单。

```json
{
  "attachment_id": "10a2cc9d-e194-40ad-95e3-82d018d3e615",
  "revision": "1111111111111111111111111111111111111111111111111111111111111111",
  "media_type": "image", "mime": "image/png", "mime_type": "image/png",
  "file_size": 42800, "thumb_available": true,
  "url": "<原文件短期下载地址>", "url_expires_at": "2027-01-05T09:15:00Z",
  "original_url": null, "original_url_expires_at": null,
  "original_url_reason": "供应商仅返回文件或无法重新提供原始地址"
}
```

- 每次解析都要求 `workflow.run_get` 和当前附件下载权。跨租户、已撤权、版本不符或未就绪都不能签发。下载有效期和已签发链接的撤销边界见[附件协议](./attachments.md)。结构化树中的链接按钮只在点击时申请，复制后显示过期时间。过期后重新点击或重调 API。
- 原文件 `url` 使用已配置的 HTTPS 后端规范地址（`mcp.base_url` 的 origin）。缺少 HTTPS 公网配置时返回 API 相对路径，由客户端按后端地址解析。第三方交付前应确认该配置指向当前平台，网关访问日志必须省略查询字符串。没有新增环境变量或表迁移。
- `original_url` 只允许可信协议实现 `workflow.OriginalURLProvider` 后为当前授权版本即时取得。仅图片、明确允许外传、有效 HTTPS 地址和未来到期时间同时成立才返回。现有图片适配器仅交付字节，视频协议禁止交付供应商 URL。无来源、过期或禁止时两项地址信息均为 null，原因见 `original_url_reason`。
- 交付 Action 不向智能体或工作流动作节点开放。变量树、普通插值、脚本、连接器、结束映射和迭代只处理持久字段，不能直接读 `/url` 或 `/original_url`。NodeRun、Run、历史、调试预填、检查点和导出均无需持有凭据。模型调用摘要也不记录交付地址。
- 需要把原文件交给第三方时，在 HTTP 节点使用固定 HTTPS 目标、`body_type=json` 和顶层请求字段，例如 `{"file":{"$media_url":"${$nodes/draw/media}"}}`。字段值必须是单个引用表达式，支持 `images/0`、`$item` 或旧附件 ID。只有保存的配置能声明该操作。运行时分别校验创建者和触发者的当前访问权及版本，发送前才把 `file` 换成平台原文件链接。没有 HTTPS 后端地址时停止交付。该模式拒绝重定向，忽略响应头和正文，仅保留状态码、耗时，避免回显签名。编辑态 HTTP 预览不签发，可使用实际节点调试。请只交付给可信接收方，持有地址的人在有效期内可下载。

#### 工作流生成参数矩阵

表中“无”表示适配器不传该字段或该模式尚未接入。显式传入时工作流拒绝，即使值为 false。图像和视频均要求文本输入、对应媒体输出及生成能力。参考素材仅接受有权限且版本匹配的图片，数量还受 Deployment 的 `max_input_images` 限制，缺图片输入模态时只提供文本模式。

| 图片字段 | generations 默认档 | 方舟兼容档 | 百炼兼容档 | OpenRouter 图像 |
| --- | --- | --- | --- | --- |
| `size` 字符串 | 正整数宽x高，兼容 * | 同左 | 同左 | 目录 `resolution` 枚举 |
| `aspect_ratio` 字符串 | 无 | 无 | 无 | 目录同名枚举 |
| `n` 整数 | 1–4，默认 1 | 无，只产一张 | 1–4，默认 1 | 目录范围与 1–16 取交集，默认 1；未声明时只省略 |
| `output_format` 字符串 | png、jpeg、webp | png、jpeg | 无，固定 png | 目录枚举与可存储的 png、jpeg、webp 取交集 |
| `background` 字符串 | auto、transparent、opaque | 同左 | 无 | 无 |
| `watermark` 布尔 | 无 | 默认 false | 默认 false | 无 |
| `references` 图片列表 | 官方 openai 无 edits；兼容 generations 最多 4 张 | 最多 4 张 | 最多 4 张 | `input_references` 范围与 1–16 取交集 |

OpenRouter 缺少 `image_parameters` 或声明的数量无法满足默认请求时不投影该模型。未知枚举和缺失范围不推测。图片输出保留顶层首张 `attachment_id`，可按 `images[i].attachment_id` 读取各张，`count` 为实际保存数量。单图或视频下游原有的 `$nodes/<节点>/attachment_id` 仍有效。

| 视频字段 | 方舟 2.0 / 2.5 | 百炼 |
| --- | --- | --- |
| `resolution` 字符串 | 480p、720p、1080p、4k；flash、fast、mini 仅前两档 | 720P、1080P，默认 1080P |
| `duration` 整数秒 | 4–15 / 4–30，另支持 -1 智能时长 | 2–15，默认 5 |
| `ratio` 字符串 | 16:9、4:3、1:1、3:4、9:16、21:9、adaptive；2.5 首帧模式限 adaptive 或省略 | 文生支持前五种，默认 16:9；有首帧必须省略 |
| `generate_audio` 布尔 | 默认 true | 无，协议未接入显式音频开关 |
| `watermark` 布尔 | 默认 false | 默认 false |
| `references` 图片列表 | 首帧、首尾帧或 1–9 张有序参考图，受部署 max_input_images 限制 | 首帧或首尾帧，不支持独立参考图 |

#### MediaRef 与有序绑定（图版本 1）

[可往返加载的 v1 示例](../../platform/tests/testdata/workflow/media-v1.json) 使用合成 UUID、摘要和模型别名。导入后须在目标租户重新选择可访问的附件和模型。复制图或导出 JSON 不转移文件或权限。附件不存在、无权访问或版本变化时，保存会失败，不能自动替换为同名文件或最新版本。

![参考图片字段，依次选入固定图片、运行输入列表和上游单图](images/workflow-media-field-v1.png)

截图取自使用合成数据挂载的选择器，第一行显示缩略图尚未就绪的占位图标。点击文件名预览，右侧按钮分别替换、上移、下移、移除。只读状态可预览，不能写入。选择「添加变量」可以按行组合。使用字段旁的链接按钮可整体绑定，解绑后恢复保留的配置。

| 场景 | 写法或行为 |
| --- | --- |
| 单值 | `MediaRef` 含 `attachment_id`（UUID）、`revision`（原始附件 SHA-256 小写十六进制）、`media_type`（image、video、audio 或 file），可附 `mime`。中文标题及列表 Schema 由 `workflow.MediaSchema` 生成。生成参考图只允许 image，格式为 JPEG、PNG、GIF、WebP；手动输入素材另支持 video、audio、file。 |
| 输入 | 手动触发字段声明 `{"type":"array","title":"商品图片","x-ainp-media":"image"}`，单项用 `object`；`x-ainp-media` 可为 image/video/audio/file，列表可附 `minItems`/`maxItems`/`x-ainp-max-bytes`。媒体输入没有固定默认值。运行表单在确认选择时固定版本，入队前按触发者身份核对真实附件。 |
| 生成结果 | `$nodes/draw/media` 为首项，`$nodes/draw/images` 为有序图片列表，`$nodes/draw/images/0` 为首图，尾接 `/attachment_id` 或 `/revision` 可读取单字段。旧版 `attachment_id`、`count` 保留。 |
| 整体绑定 | `"mapping":{"references":"$nodes/draw/images"}` 优先于同名常量，也可指向单个对象或旧 ID。旧字符串 ID 或仅有 `attachment_id` 的旧对象在节点输入落库前通过授权查询固定版本。旧对象若已携带 revision，必须匹配。 |
| 有序组合 | `"arguments":{"references":[{"path":"$input/photos/0"},{"path":"$nodes/draw/images"}]}` 按行展开一层，保留重复项和组内顺序。固定图片直接插入 MediaRef。视频在展开后检查重复附件。路径只解释一次，来源值中的 path 不会再次执行。布尔、数字与数组维持原始 JSON 类型。 |
| 循环 | 图片列表的当前项用 `{"path":"$item"}`，分镜中的图片用 `{"path":"$item/photo"}`。体内只允许当前项和直接前驱，主图只允许运行输入和可达上游。数组下标从 0 开始。 |
| 视频角色 | `{"path":"$nodes/draw/media","role":"first_frame"}`。首帧、尾帧各限一张，按 first_frame、last_frame 排列。多图槽把每项标为 reference_image，可绑定整个 images 数组并按原顺序展开。同一附件不得重复，参考图不能与首尾帧混用。整组绑定视频帧时来源需带角色。展开后按当前模型再次校验数量、角色和画幅。 |

**授权与失败边界**

| 条件 | 结果 |
| --- | --- |
| 保存本人上传的 ready 图片 | 按版本绑定，替换草稿只释放该草稿移除的图片。发布沿用该版本的引用。新草稿、历史已发布版本互不覆盖。删除工作流时释放所有版本引用。 |
| 同租户，创建者和触发者各自有权读取 | 按两人的当前身份独立检查附件授权和相同版本。执行时 AssetResolver 再次验证原始文件、格式、大小与像素。保留既有付费授权、模型能力和权限交集检查。 |
| 异租户、任一方无权、撤权、附件删除或未就绪 | 拒绝访问，不向调用方区分隐藏资源是否存在。工作流绑定本身不授予下载权。 |
| 版本不符、伪造 MIME、视频或音频用作图片、列表超限、越界、来源不可达 | 在模型调用前失败，错误关联节点和 references 字段，逐项错误标出从 0 开始的下标。显式空数组无效，无参考图时省略字段。 |
| 直接填入 URL、传输令牌、Base64 或额外字段 | 拒绝作为 MediaRef。未找到面向工作流且带授权的外链导入入口，编辑器禁用 URL 来源。需先通过附件上传得到授权引用。 |

仅运行时读取字节。生成节点不记录临时链接、对象键和媒体字节，媒体图还会在运行输入、调试模拟值和节点快照写入前拦截传输字段、数据 URI 和带签名的链接。工作流不构造对话消息，助手工具仍使用原有会话检查。未新增数据库迁移或环境变量。

**结构化分镜样例与素材生命周期**

完整的[商品图到三段视频操作手册](../guides/workflow-product-video.md)提供可导入的 v1 图、三条分镜、合成正面图和细节图。每轮从当前项取有序参考图，将生成图片作为首帧。结束节点按下标对齐视频、首帧和时长。验证范围、故障计数和待复验项见[一期验收记录](../guides/workflow-product-acceptance.md)。

[分镜 v1 样例](../../platform/tests/testdata/workflow/storyboard-v1.json) 声明共同商品图（`product`，image 单项）与有序分镜数组（`shots`，`items` 含画面/运镜/时长/图片引用）。主图 `cover` 节点用 `$input/product` 消费共同商品图；迭代节点按 `$input/shots` 逐轮执行，循环体保留原有作用域，用 `$item/photo` 取当前分镜图片（上传一次的商品图可选入各分镜的 `photo`），并以 `${$item/scene}`、`${$item/camera}`、`${$item/duration}` 投影画面/运镜/时长，数字保留类型。循环体只引用 `$item`/`$index` 与体内直接前驱，不引用体外节点。该样例可直接导入编辑器并通过编译，作为 J（#253）模板的最小结构化输入。

素材上传复用公共附件选择器与上传队列：上传中/失败重试/取消由上传组件处理，只有 `ready` 附件能确认选入，未完成上传不会写入残缺值；运行表单支持预览、替换、上移/下移、移除与取消。运行输入中的素材引用只是 Run 快照里的稳定 MediaRef，不创建 `attachment_links` 资源绑定（只有图版本里的固定生成参考图经 `syncMedia` 绑定/释放）。因此取消或校验失败的运行不会留下永久孤儿引用；已上传但未选入的附件仍归用户附件中心，按既有临时附件清理策略（默认 24 小时）回收，不新增清理逻辑。运行开始后引用版本固定，附件被删除或撤权时消费节点重新鉴权失败并给出可定位原因，不静默切换最新版本。默认附件上传策略新增常见音频格式（mp3/wav/ogg/m4a/flac），租户自定义策略沿用其原有配置。

图片组件等待图片落库。视频组件在当前工作流 worker 内提交任务、按间隔轮询至终态并获取附件；工作流在附件可用后进入下游节点，轮询不另派 worker job。视频使用租户视频任务超时设置（60–3600 秒），取消和失败会终止等待。节点运行标识作为生成附件的稳定任务标识，worker 恢复时不会重新提交结果未知的付费任务。

可导入[上游图片接视频示例](../../platform/tests/testdata/workflow/image-to-video-v1.json)。它使用租户默认模型，视频模型需支持图片输入。在「首帧 → 添加变量」选择 `$nodes/draw/media`（或 `$nodes/draw/images/0`），结束节点映射 `$nodes/clip/media` 和实测时长。示例结果中的 `clip.attachment_id` 与 `clip.revision` 可用于 `media_resolve`，返回当前用户有权获取的 `url`。批量分镜可在迭代体绑定 `$item`；方舟多图参考槽可直接绑定 `$nodes/draw/images`。执行前勾选付费授权，运行详情可检查任务阶段并从有权限的结果视图打开原文件。

### 串行迭代（图版本 1）

主图的 `iteration` 节点通过默认端口接入 DAG。每次编译为循环体创建一个独立的 Eino 子图，按输入数组顺序调用。下面的配置可将账号列表映射为详情 ID 数组。可导入的完整图见 [iteration.json](../../platform/tests/testdata/workflow/iteration.json)。

```json
{
  "input": "$nodes/accounts/items",
  "output": {"details": "$nodes/detail/id"},
  "max_iterations": 100,
  "on_item_error": "fail",
  "graph": {
    "nodes": [{
      "id": "detail", "type": "action", "position": {"x": 0, "y": 0},
      "config": {"action_id": "system.account_get", "mapping": {"id": "$item/id"}}
    }],
    "edges": []
  }
}
```

- 体内 ID 在容器内唯一，唯一无入边节点为入口。绑定可读取当前值 `$item`、从零开始的 `$index` 和体内直接前驱 `$nodes/<id>`。主图通过 `$nodes/<容器ID>/<输出字段>/<下标>` 读取聚合值。体内禁用触发器、`end` 与嵌套迭代。体内脚本沿用主图沙箱动作授权，在主图 `sandbox.nodes` 中显式绑定容器 ID。
- `max_iterations` 默认为 100，可设为 1 至 1000。输入过长在运行第一项前失败。每个输出字段对应一个数组，元素类型由体内来源推导，来源未知时接受任意 JSON。空输入产生空数组。
- `iteration.continue` 和 `iteration.break` 都是体内无出边的终端。本轮各字段保留一个 null；break 还停止剩余轮次。同轮多个终端的控制优先级为 break、continue、正常完成。单轮错误默认令父节点失败，错误包含下标。选择 `on_item_error: "skip"` 时，当前位写 null 并继续。
- 父节点的终态输入快照包含 `input_length`、`executed`、`completed`、`continued`、`broken` 和 `skip_errors`（下标、原因）。运行历史中的体内节点带 `parent_run_id` 和 `item_index`。节点调试以容器为目标，在现有 `upstream` 中传入模拟的直接前驱输出。
- 检查点和重试的粒度是整个迭代节点。恢复时从第 0 项重新计算聚合，沿用父运行、轮次和节点 ID 定位既有执行记录，已提交的成功动作复用原结果。生产、草稿和节点调试各自保留原有事件策略。
- 升级开发库时手动执行内置迁移 up 至 0099。回退脚本位于 `platform/migrations/down/0099_workflow_iteration.sql`。数据库已有迭代子记录时，回退会拒绝移除轮次信息；可从升级前的备份恢复。

### 在画布上编辑循环体

从控制分组添加「逐项迭代」，在配置抽屉选择直接上游的列表字段。双击容器或点击「进入循环体」可聚焦子节点。选中容器或体内节点时，节点面板提供「循环控制」分组。点击画布空白处可回到外层添加节点。

从容器左侧入口连接第一个子节点。体内通过「循环项」绑定当前元素的字段，通过「循环序号」读取从零开始的下标。容器的「循环输出」可以为空，纯动作循环仍可发布；也可从体内节点点「添加到循环输出」，或在可达的结束节点、普通下游节点点「从循环体选择输出」，一次写入容器映射和消费端绑定。外层始终只引用 `$nodes/<循环容器>/<公开字段>`，可以继续选数组下标及子字段。移动容器会带动子节点；复制会生成新的节点 ID 并保留体内绑定，删除后可撤销整个循环。

`output` 继续存放字段到体内路径的映射。新增的 `output_modes` 可按字段选择 `collect`、`flatten`、`first_non_null`、`last_non_null`；缺省为 `collect`，旧图无需迁移。`collect` 逐轮保留值，控制轮与跳错轮占一个 `null`；`flatten` 只展开一层数组，忽略整轮的 `null` 和空数组，保留数组内部的 `null`；首个、最后有效值忽略整轮 `null`，但 `0`、`false`、空串与空数组均有效。空输入的前两种结果是 `[]`，后两种是 `null`。已知非数组来源不能选 `flatten`，未知来源在运行时验证；出错遵循 `on_item_error`，不提交该轮部分字段。媒体输出只保存持久的附件引用和版本元数据，不能保存临时链接或文件内容。

`variables` 可声明当前容器实例的变量：`{ "previous_image": { "type": "object", "initial": null, "nullable": true } }`。类型为 `string`、`number`、`boolean`、`object`、`array`；初值也可以用 `source` 绑定合法的主图输入或上游来源，进入容器时仅求值一次。体内用 `$vars/<变量名>` 及合法子路径读取。`iteration.set_variable` 仅在循环体内使用，配置 `target`、`operation`、`value` 或 `source`，并输出更新后的 `value`。操作有覆盖 `set`、字符串拼接 `concat`、数字 `add` / `subtract`、对象浅合并 `merge`、数组追加 `append` / 一层合并 `extend` / 清空 `clear`。`variable_outputs` 把最终变量公开为容器字段，例如 `{ "last_image": "previous_image" }`，不能与 `output` 重名。零轮导出初值。

每轮从上轮已提交值拷贝独立工作集，顺序后继读到本轮新值；正常完成才提交。`continue`、`break`、`skip` 与失败轮回滚写入，`break` 保留此前轮次的提交值。编译时拒绝无序读写和写写冲突。worker 重投从初值按轮确定性重建，已成功的设置节点恢复保存的 `value`，避免重复累加和追加；付费节点沿用原有成功结果复用机制。可导入样例见 [iteration_modes_variables.json](../../platform/tests/testdata/workflow/iteration_modes_variables.json)。回退旧版本前，先识别并停用依赖 `output_modes`、`variables`、`variable_outputs` 或 `iteration.set_variable` 的图，旧版不能静默忽略这些字段。

运行时容器显示已执行轮数和输入项数；分母未知（无 `input_length` 且绑定值不是数组）时只显示已执行数，不显示虚假总数。在运行详情或节点检查器展开「逐轮记录」可查看该轮执行的节点、输入与输出。轮次状态按执行事实区分：完成、失败、失败跳过、继续、终止、运行中、用户取消（轮内存在 cancelled 记录）与未执行（无任何记录）；继续、终止和失败跳过的轮次显示占位原因，保留与输入相同的下标。轮内节点快照的媒体预览与复制事件转发到同一查看器，逐轮检查不触发额外生成请求。

### 分支汇合的变量聚合

在汇合处添加控制节点「变量聚合」（`aggregate`），将各条分支连接到它。在抽屉中为每个输出字段添加有序上游候选。下游可以绑定 `$nodes/merge/username` 等字段，数组下标和对象子字段沿用现有选择器。示例配置如下。

```json
{
  "groups": [
    {"name": "username", "sources": ["$nodes/detail/username", "$nodes/backup/username"]},
    {"name": "display_name", "sources": ["$nodes/detail/display_name"]}
  ]
}
```

每个节点可设置 1 至 16 组，每组可选 1 至 8 条路径。组名非空、唯一，最长 128 字节，沿用映射键的保留名规则。首候选决定该字段的输出类型和嵌套结构，未知类型可继续绑定。编译会检查候选来源可达性，并指出同组中已知类型不一致的候选位置。

只要一条活路径到达，汇合节点就会在各入边状态确定后执行一次。每组按配置顺序选取首个已执行且值非 null 的候选，包含空字符串、零和 false。全组均为 null 或来源被跳过时，输出仍包含该字段，值为 null。节点输入快照按组记录 `name`、从 1 开始的命中序号 `matched`（全空为 null）和被跳过的候选序号 `skipped`，检查器可直接查看各组命中原因。

### 智能体节点的执行记录

在草稿、节点调试、运行历史和迭代项中展开节点，可查看当前 NodeRun 的智能体步骤、状态、开始时间、耗时与模型调用明细。服务端通过工作流 Run ID 和数据库 NodeRun ID 联查；同一画布节点的不同轮次各自绑定独立 Agent Run。读取走原有 `node_run_latest` / `node_run_list` 权限，并在租户内匹配触发者与主体类型。

可选的 `agent` 投影包含 Agent Run ID、状态、压缩次数及两组事实。步骤来自 AgentStep；模型明细每个 Invocation 一行，含可见别名、状态、起止时间和可用计量，包含独立的摘要调用。计算模型次数时只数 Invocation。模型别名受 `ai.alias_list` 权限控制。Token 与 USD 费用缺失时按未知展示；新的节点输出仅在该 Token 维度的账本完整时写入对应累计值。无关联的旧节点继续显示原始快照。接口仅返回列出的摘要字段。模型回答的结构化业务结果在节点输出中查看。

[商品图与宣传要求生成三段视频：导入、测试素材和验收记录](../guides/workflow-product-agent.md)

## Copilot catalog and local inspection

The editor's `workflow.node_catalog` remains the shared source for node types, actor-visible Actions, generated models, and Agent release candidates. Global Copilot discovery uses three read-only Actions, `workflow.catalog_search`, `workflow.catalog_describe`, and `workflow.inspect`. They use the existing `workflow` Capability and builtin `system.operations@1.0.0` ToolScope. The first two reuse node-catalog permission. `inspect` reuses `workflow.get`.

Search accepts `query`, optional `kinds`, `limit` (default 20, maximum 50), and an opaque cursor. Cursor continuation is bound to tenant, principal, realm, surface, permissions, query, and kinds. Descriptions accept one kind and up to eight IDs from search. Business Action DTO schemas are returned separately from the shared Action-node config schema. Connectors are drawn from enabled tenant connector snapshots and require the same list and capability-preview permissions as their existing Actions. Candidate visibility does not grant node execution, external access, or paid generation.

`workflow.inspect` accepts a workflow `code`, `view` (`outline` or `node`), optional `node_ids`, and an `include` allowlist. A locator is `{ "scope": ["outer-iteration"], "node_id": "local-node" }`. Scope entries identify nested iteration containers from the root, while the node ID is local to that graph. Output references use the existing workflow paths `$nodes/<id>`, `$input`, `$item`, `$index`, and `$vars/<name>`. Draft input schema and the published runtime input schema are reported separately. Schemas are inferred using the engine's existing graph output resolver and actor-filtered Action output contracts.

Copilot responses redact credentials, headers, attachment IDs, base64 fields, body payloads, and URLs, omit schema examples/default values, and bound arrays, strings, nesting depth, and total response bytes. Unknown output structure remains explicitly unknown. Configuration samples are checked against the registered node config validator, with generation candidates also checked against the tenant model capability resolver. No example call executes the node.

下面是公开节点的精简协议示例，省略配置 Schema 的具体字段。模型别名应取当前租户的搜索结果。

| 调用 | 请求 | 返回节选 |
| --- | --- | --- |
| 搜索视频节点 | `{"query":"视频","kinds":["node"],"limit":5}` | `{"items":[{"kind":"node","id":"video.generate","title":"生成视频"}]}` |
| 查看配置 | `{"kind":"node","ids":["video.generate"]}` | `{"items":[{"id":"video.generate","example_status":"validated","minimal_config":{"waive_confirmation":false,"arguments":{"prompt":"Hello"}}}]}` |
| 查询循环体节点 | `{"code":"orders","view":"node","node_ids":[{"scope":["loop"],"node_id":"make"}],"include":["outputs"]}` | `{"revision":2,"status":"draft","nodes":[{"scope":["loop"],"node_id":"make","available_outputs":[{"path":"$index","known":true,"schema":{"type":"integer"}}]}]}` |

### Workflow Copilot 预检与静态准入

`workflow.validate` 接收固定 `code`、`revision` 和 `mode`。`draft` 允许拓扑尚未接通，并以 `warnings` 标记待补入口、连接或分支。`run` 与 `publish` 必须通过编译、字段绑定、节点权限、模型与连接器配置、媒体版本检查。发布额外检查事件触发器。静态无法确认的外部连接、动态节点输出、输入值和计费条件进入 `deferred`，真实入口仍会按当前身份、版本和资源重新校验。

返回值固定为 `revision`、`mode`、`valid`、`errors`、`warnings`、`deferred`、`ready_for` 和 `truncated`。诊断使用稳定 `code`，并携带 `scope`、`node_id`、`field`、`message`、`suggestion` 和有限 `candidates`。候选只来自当前账号可见的同级输出字段，统一排序、去重和限长，不包含凭据、供应商原文、堆栈或未授权资源。

`workflow.apply` 在候选图写入前执行同一套草稿预检并返回 `preflight`。`workflow.draft_run` 、发布和手动运行在持锁事务中复核准入条件，读操作不会同步媒体绑定、触发器或工作流版本。版本修订冲突继续返回 `revision_conflict`，调用方应先 `workflow.inspect` 再重新提交。

例如，修订 7 的商品图流程把结束节点的结果绑定到了未声明的字段。调用 `workflow.validate`，输入 `{"code":"product","revision":7,"mode":"publish"}`，得到以下脱敏结果。

```json
{"revision":7,"mode":"publish","valid":false,"errors":[{"code":"binding","scope":[],"node_id":"finish","field":"config.mapping.result","message":"引用字段不存在、类型不兼容或来源不可达。","suggestion":"根据字段检查局部节点，必要时 apply 修订后重新 validate。","candidates":["$nodes/analyze/structured/video_prompt"]}],"warnings":[],"deferred":[],"ready_for":[],"truncated":false}
```

用同一修订调用 `workflow.apply`，提交 `{"op":"set_output","node":"finish","field":"result","source":{"node":"analyze","field":"/structured/video_prompt"}}`。从保存结果取下一修订号，再次预检。每次只报告已经检查的目标，实际输入、外部服务和模型运行结果在执行时确认。

| 场景 | 静态结果 |
| --- | --- |
| 空图、缺少分支出口或待连接节点 | draft 返回 warning，run/publish 返回 error |
| 边指向不存在的节点、闭环或循环内引用非前驱 | 拒绝保存或执行，返回局部定位 |
| 已声明对象缺少目标属性 | 返回 binding 和权限内的同级候选 |
| 动态输出缺少静态结构 | 延后确认，候选留空 |
| 模型不支持选择的参数、固定素材失效或节点执行授权撤销 | 当前目标失败，修正配置或重新授权后再检查 |
| revision 漂移或无目标操作权限 | 返回平台冲突或鉴权错误 |

### Workflow Copilot 草稿写入

列表和隐藏的编辑页共用 [ai.workflows 页面帮助](../../platform/modules/workflow/studio/ai.workflows.zh-CN.md)。编辑页仅向可访问列表的账号推荐 `navigation.help` 查询，读取时仍按菜单权限鉴权。完整的首帧视频示例、绑定写法和操作字段表维护在该帮助中。修改时递增版本，并按 [#313 回归步骤](../../platform/tests/README.md#313-工作流页面帮助) 核对默认工具结果预算和示例。帮助编译进二进制，回退到上一版本即可恢复旧帮助和提示，无数据库迁移。

交互式租户账号可以确认两项写工具。用 `workflow.create` 提交 `{"code":"story","name":"分镜草稿","description":"视频制作"}`，创建停用的空草稿。返回的 `code`、`revision` 用于后续编辑，`edit_path` 可直接打开画布。原编辑器 HTTP create 继续接受 `enabled`、`graph_json`，并返回完整 Detail。助手的 create 只接受上述三个业务字段。

用 `workflow.inspect` 读取编辑版本和修订号，从 `catalog_describe` 获取节点配置。以下请求演示一次编排。示例里的模型别名应替换为当前租户目录中用户选择的别名。

```json
{
  "code": "story",
  "revision": 1,
  "operations": [
    {"op":"add_node","alias":"start","type":"trigger.manual"},
    {"op":"set_input","node":"start","value":{"type":"object","properties":{"topic":{"type":"string","title":"主题"}}}},
    {"op":"add_node","alias":"writer","type":"agent","config":{"mode":"custom","arguments":{"model_alias":"chat","message":"Write"}}},
    {"op":"set_binding","node":"writer","field":"message","source":{"root":"input","field":"topic"}},
    {"op":"add_node","alias":"movie","type":"video.generate","config":{"waive_confirmation":true,"arguments":{"model_alias":"video-default","duration":5}}},
    {"op":"set_binding","node":"movie","mode":"template","field":"prompt","source":{"node":"writer","field":"text"}},
    {"op":"add_node","alias":"finish","type":"end"},
    {"op":"set_output","node":"finish","field":"video","source":{"node":"movie","field":"media"}},
    {"op":"connect","path":["start","writer","movie","finish"]}
  ]
}
```

| 操作 | 用法 |
| --- | --- |
| add_node / duplicate_node / remove_node | 新节点的 alias 就是持久化 ID。同批别名唯一。复制节点及其配置，连线另建。删除前须断开相关边、移除数据引用。已绑定脚本的循环可连同子图删除，摘要计入体内节点和连线。普通循环须先清空循环体，同批临时添加脚本不解除此限制。 |
| update_node | name、description 单独更新。patch.set 以配置根为起点，按 JSON Pointer 设置字段，patch.unset 显式删除。父对象须存在，数组整体替换。空字符串、false、0 均保留。 |
| connect / disconnect | from、to、可选 handle。分支端口为 true、false 字符串。connect 也接受节点 ID 数组 path。 |
| insert_between | from、to、handle 精确定位已有边，alias、type 和可选 config 定义新节点。原端口保留在第一段。 |
| set_input / set_output | 手动触发器的 value 定义输入 Schema，null 清除。一般节点用 field、value 改单个 arguments 值。set_output 用 field、source 定义 end 的返回字段或 iteration 的逐项收集字段。 |
| set_binding / remove_binding | 默认写 mapping。template 模式把来源编译成参数模板。media 模式的 field 为 references 下标字符串，可在末尾追加，视频可给 role。循环变量写入节点可用 field=source，容器可用 variables/变量名 定义变量初值来源。 |
| set_branch / set_iteration / set_trigger | 前两项可用结构化 source 设条件或输入数组，也可局部 patch。触发器支持 type 切换和 patch。循环体只能通过子操作的 scope 编辑。 |
| set_metadata / auto_layout | 工作流元数据限 name 与 description。默认仅摆放新增节点。auto_layout 操作的 mode=all 会重排所在作用域及其循环体。请求级 auto_layout=all 重排整图。 |

`operations` 每批 1–64 项，按请求顺序在副本上执行。循环内用 `"scope":["loop"]` 和局部节点 ID。结构化来源选择 `node` 或 `root`（input、item、index、vars），可选 field 为单个字段名或相对 JSON Pointer。绑定遵循引擎的祖先、循环直接前驱、变量与输出 Schema 约束。

`workflow.apply` 需要 `workflow.update` 和 `workflow.get`。HTTP 保存携带 Idempotency-Key，助手确认后由 Tool Runtime 提供。编辑已发布图时，首次保存创建下一草稿，发布指针与启用状态保持原值。冲突携带 `refresh_action=workflow.inspect`，读取新草稿后再决定如何编辑。

`dry_run=true` 只返回预期的变更摘要，revision 为读取值。预览不写草稿、附件关系、幂等记录，也不发动作完成事件。保存整批只升一次 revision。两者均返回 aliases、summary、diagnostics、edit_path 和 `validation=basic`。候选图的检查结果见 preflight。只有可继续补齐的拓扑问题允许随草稿保存。

**脚本与沙箱授权（#327）**。预览和保存都在草稿副本上处理授权。`add_node`、`insert_between` 和 `duplicate_node` 新增 `script` 时将 ID 加入根图 `sandbox.nodes`。循环体只绑定容器 ID，多个脚本共用一项，复制含脚本的容器会绑定副本 ID。`remove_node` 自动清理已删除节点的绑定，删除最后一个体内脚本时清理容器绑定。整批完成后清单为空才移除 `sandbox`，同批替换脚本保留原动作清单。

新建授权的 `actions` 为空数组，已有动作对全部绑定节点生效。助手没有 `set_sandbox`，需要修改时由维护者通过编辑器保存接口 `POST /api/v1/workflows/update` 提交当前 code、revision 和完整 `graph_json`，核对 `sandbox.actions` 后重新预检。节点目录仍按 `workflow.script_execute` 过滤，预检、发布和运行按[沙箱运行身份](#沙箱运行身份)检查权限。执行时还须有匹配的在线运行器，预览和保存不会派发脚本。

本次无数据库迁移或环境变量变化。回退 API 与 Worker 到上一版即可，已保存的授权沿用原图格式。回退后用画布增删脚本节点。

局部修改示例：在上述 revision 2 的草稿上，仅提交 `{"op":"update_node","node":"movie","patch":{"set":{"/arguments/duration":8}}}`。结果差异如下，节点 ID、边和手调位置均沿用原值。

```diff
- movie.config.arguments.duration = 5
+ movie.config.arguments.duration = 8
```

### Copilot 发布与启停状态矩阵

| 确认前 | 用户动作 | 确认生效后 |
| --- | --- | --- |
| 首个停用草稿，无线上版本 | 发布 | 草稿转为线上 v1，工作流保持停用 |
| v1 已启用，另有 v2 草稿 | 发布 | 后续正式运行立即使用 v2，在途运行继续使用原版本 |
| v1 已停用，另有 v2 草稿 | 发布 | 线上指针切至 v2，仍需单独启用 |
| 已发布事件流程，最新草稿改为手动 | 发布 | 删除该流程的动作事件绑定 |
| 事件草稿，保留的最早绑定已停用 | 发布 | 刷新该绑定并启用，移除其余旧绑定；仅工作流启用时可接收事件 |
| 线上 v1 与 v2 草稿并存 | 启用或停用 | 仅改变工作流开关，保留 v1 指针、v2 草稿与所有绑定开关 |
| 无线上版本 | 助手请求启用 | 拒绝；先确认发布，再确认启用 |

从 `workflow.inspect` 取 `code`、`revision`，用 `workflow.validate` 的 publish 模式修复准入错误后，请求 `workflow.publish {"code":"orders","revision":7}`。确认卡会列出线上和编辑版本、开关、节点增改删、业务写入、外调、试跑与绑定变化。发布复用原有事务，线上指针、冻结的图、附件关系与事件绑定一起提交。编辑器原发布仍返回 revision。助手发布另外返回实际线上版本号、绑定的 enabled 和 active、编辑器入口。

脱敏确认卡示例（启用的动作事件流程，已有一个停用绑定）：

| 项目 | 展示值 |
| --- | --- |
| 操作 | 发布 orders 的修订 7，后续正式运行立即切换至 v2 |
| 线上 / 编辑 | v1 / v2 草稿 |
| 业务影响 | 新增 1 个节点，写入 demo.doc_create，无外调 |
| 目标版本的整图试跑 | 同修订测试成功 |
| 动作事件 | 原绑定已停用，覆盖为 demo.doc_create 并重新启用。刷新生效时间，删除其余 0 项 |
| 事件条件 | 过滤条件 1，输入映射 0，禁止嵌套工作流事件 |

`workflow.set_enabled {"code":"orders","revision":8,"enabled":false}` 需单独确认。发布沿用 workflow.publish，启停沿用 workflow.update；助手预览需要 workflow.get，有事件绑定时还需 workflow.trigger_list。缺少 workflow.run_list 时试跑显示未知。迁移 `0105_workflow_draft_revision.sql` 为新整图试跑记录其真实草稿修订；旧记录保留 NULL。节点调试及其他修订的成功都不能证明当前修订。ask、auto、full 均逐次询问。确认被拒绝、超时、撤权或影响变化时，重新读取状态并生成新卡。确认和审计只保留必要摘要与关联标识，不展示过滤值、节点入参或凭据。

需要止损时在工作流列表停用，并从运行历史检查仍在执行的任务，按需单独取消。恢复历史版本时，先在版本历史核对旧图，将其内容保存到当前编辑修订，形成新草稿。核对模型、凭据、附件及事件绑定，预检并试跑该修订，再分别确认发布与启用。数据库结构回退时先回退 API 和 Worker；可保留可空列，确需删除时执行 `down/0105_workflow_draft_revision.sql`，同修订试跑证据随之删除。

### Copilot 试跑与运行诊断

从 `workflow.inspect` 取草稿的 `code`、`revision` 和输入结构。当前会话图片可直接传 `{"attachment_id":"<附件 ID>","revision":"<SHA-256>"}`。服务端核对会话来源、读取权限、就绪状态及版本，补充媒体类型后再按草稿 schema 校验。正式运行按已启用发布版的 schema 校验。

| 调用 | 执行和返回 |
| --- | --- |
| `workflow.debug_node {"code":"story","revision":7,"node_id":"draw","input":{"photos":[{"attachment_id":"…","revision":"…"}]},"upstream":{"brief":{"text":"商品说明"}}}` | 执行选中的节点；选中迭代节点时执行其循环体。模拟输出只接受可达上游。可传 `source_run_id`，服务端按运行详情与节点历史权限读取本人、同工作流和同草稿修订的成功上游输出。显式模拟值优先。 |
| `workflow.test_run {"code":"story","revision":7,"input":{"photos":[…]}}` | 在入队事务中复核当前草稿、执行预检并保存独立图快照。试跑可以产生费用和业务写入。 |
| `workflow.run {"code":"story","input":{…}}` | 默认返回运行标识、版本与排队状态。助手显式传 `background:true` 可收到后台通知。 |
| `workflow.run_get {"run_id":"…"}` | 助手读取来源、固定版本、耗时、终态和有界的最终 `output_json`。具备节点历史权限时才能看到失败节点。 |
| `workflow.run_trace {"run_id":"…","scope":"detail","node_id":"draw","limit":5}` | 默认只给节点摘要；详情包含脱敏输入输出、错误字段、循环父节点和轮次。翻页沿用返回的 `next_cursor`。素材引用按当前权限和版本核对。 |
| `workflow.run_cancel {"run_id":"…"}` | 按取消权限结束运行，已发往外部系统的写入和已发生费用仍需核对。 |

助手先展示节点、外部服务、写入与费用影响，逐次确认。确认、工作流入队与结果交付的脱敏时序如下。

1. Tool Invocation 等待批准。拒绝时到此结束。
2. 批准后在工作流事务内复核目标版本和影响；试跑快照、执行 Outbox、关联同一 Invocation 的观察任务及对话暂停状态一起提交。
3. 工作流 Worker 运行选定节点或整图。观察任务只读取关联 Run；等待期间释放 Worker，通过延迟 Job 再检查。到达一小时观察期限时结束等待，原工作流仍按自身状态机执行。
4. 终态回填原 Invocation，并通过 Outbox 唤醒原会话。从 `workflow_run:<id>` 取得 `run_id`，读取结果与 trace。权限不足、费用未知且未获授权、非幂等写入结果不明时停止。每轮同一工作流最多初测一次、修正后复测一次。修复需读取最新 revision、局部 apply、validate，再次确认后新建测试记录。

发布时同步更新 API 和 Worker。回退时先使在途观察任务收口，再回退两端版本；本次沿用既有表结构。

## 从全局助手编排工作流

在顶部 AI 助手中附上素材并描述目标。助手查询当前租户可用的节点、模型和时长范围，创建草稿、试跑并展示结果。展开工具活动，可从创建或提交回执点击「打开工作流」；运行查询回执的同一入口定位到对应运行报告。费用、发布和启用按各自确认卡授权。若可用能力只能交付多段素材，先确认分段方案。

在编辑器中选中节点或连线，可在同一助手中描述局部修改。脏画布、保存中和版本冲突会阻止带画布上下文的发送。助手提交后，原页面按修订号重读工作流，保留视口及仍有效的选择。刷新期间若已有手工编辑，则暂停自动保存；可保留本地内容供核对，或明确选择重新载入服务端版本。切页、切换身份后旧回执失效。关闭浏览器后，已经提交的任务仍由 Worker 执行；从运行报告查看终态、取消和产物。验收入口见 `frontend/tests/workflow/copilot-acceptance.md`。


### #314 参数诊断与 Schema 钻取契约

`workflow.apply` 的预览与提交都在 `EditDraft` 后调用 `preflight(..., "draft", false)`。预览返回前的检查覆盖模型静态参数与付费授权，正式持久化沿用版本事务、revision 条件更新与附件关系同步。执行期的模型响应、动态参数、费用与外部条件通过 `deferred` 暴露。

诊断按 `model_capability`、`model_parameters`、`model_configuration`、`policy`、`permission` 分类。模型参数失败使用 `aimodelruntime.MediaFailure` 的白名单参数、可见 Alias、本地化原因与建议；字段包装保留错误链。运行时实现的任意错误正文不会进入预检诊断。策略错误给出付费授权字段、执行设置键或角色权限配置入口。

批次字段归属以每次操作实际修改的配置叶子为依据，数组作为整体字段追踪。后续名称、其他参数或连线修改无法覆盖既有错误字段的归属。绑定错误沿用 `BindingError.Field`，嵌套循环使用各自作用域的来源记录。

`workflow.catalog_describe` 新增可选 `schema_path`，要求单个资源 ID。路径为以 `/input_schema`、`/action_input_schema` 或 `/output_schema` 开始的 JSON Pointer，支持对象、数组和 `~0`、`~1` 转义。响应将选定子结构放到浅层 `schema` 字段，保留 `schema_path`。例如 `/input_schema/properties/arguments/properties/references/items` 可完整查看 image、video、agent 的素材格式。可在原路径追加 `/properties/字段名` 继续钻取。每次请求复用目录授权、脱敏和 64 KiB 服务端上限，再经 Tool Runtime 的字节预算及深度限制处理。

本次使用既有数据结构。发布同步更新 API 与 Worker，回退时恢复两端旧二进制。已有图和版本无需数据迁移。新客户端传 `schema_path` 需与支持该参数的服务端配套发布。

### 媒体种类注册表

工作流媒体节点由 `framework/workflow` 的 `MediaKind` 描述符注册。描述符同时定义节点类型、模型需求、输入字段、参考素材规则、输出媒体标记和预检代码。当前内置 `image.generate`、`video.generate`、`speech.synthesize` 和 `audio.generate`。新增媒体种类必须注册描述符并接入统一 Schema、绑定、预检、执行和前端目录，不得在业务入口复制媒体类型 switch。
