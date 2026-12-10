# 工作流领域与节点目录

工作流由 Host 为 API 和 Worker 注册。AI 中心下的列表入口是 `/ai/workflows`，隐藏的沉浸式编辑路由是 `/ai/workflows/:code/edit`。运行历史在编辑器中查询，连接器管理预留在列表页。画布和执行内核由后续工单实现。

## 租户与版本

| 记录 | 约束与用途 |
| --- | --- |
| Workflow | 租户内编码唯一。保存名称、描述、启用标志、修订号及当前发布版本指针。 |
| WorkflowVersion | 同一工作流的版本号递增，最多一个草稿。新建时产生版本 1。发布在同一事务内冻结草稿并切换指针。再次修改图会创建下一版草稿；只改名称、说明或启用标志只更新工作流本身。 |
| WorkflowRun | 关联本租户工作流及确切版本，保存触发来源、触发者和运行快照。 |
| WorkflowNodeRun | 关联本租户运行与画布节点标识，保存节点状态、输入、输出、错误与起止时间。触发来源和触发者来自所属运行。 |

四个模型均登记进 tenant Registry。建库和存量升级复用迁移 `0090_workflow.sql`。复合外键校验版本、工作流和运行的归属。已发布版本的 UPDATE 由数据库拒绝。存在运行记录时禁止删除工作流；其余工作流可连同版本一起删除。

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

节点配置使用逻辑引用：Action 使用 `action_id`，Agent 使用 agent_code 与 agent_version，凭据使用 `credential_name`。执行时由运行环境解析引用并重新鉴权。图内禁止保存租户或资源的物理主键、明文密钥和环境 URL。校验会递归检查对象、数组中的引用字段、凭据字段、UUID 和地址；扩展类型仍须用 ConfigSchema 明确限制各字段的用途。节点参数中的大整数按 JSON 数字保留。

`schema_version` 单调递增。缺失或未知版本会被拒绝。扩展格式时必须保留已发布版本的读取与校验路径，或提供显式迁移函数；用版本 1 的样例验证历史文件可加载。执行策略、环境凭据、数据库 ID 和运行记录均位于导出图之外。

## 节点类型注册

下游模块在装配时调用 `application.WorkflowNodes.Register(workflow.NodeType{…})`（包路径为 `framework/workflow`）。声明稳定 ID、名称与 TitleKey、分类、ConfigSchema、OutputSchema 和 ExecutorRef。两个 Schema 均以对象为根，注册时编译校验，外部 Schema 引用被拒绝。重复 ID 或错误 Schema 会中止装配。`List` 提供按 ID 排序的快照，`ValidateConfig` 校验节点输入；`LoadGraph` 校验完整的图文件。

| 内置 ID | 配置 |
| --- | --- |
| action | 必填 action_id，可选 arguments 对象 |
| trigger.manual | 空对象 |
| trigger.action_event | 必填 action_id，表示事件来源 |
| branch | 必填 condition 条件字符串 |

ExecutorRef 为后续执行内核解析节点实现时使用的稳定标识。

## 管理 Action 与目录

HTTP 入口为 `POST /api/v1/workflows/<动词>`。各 Action 的权限码等于 Action ID。所有修改均经平台审计链，支持可选 Idempotency-Key。管理 Action 的 AI 分类为 pending-safety-review。

| Action | 参数与结果 |
| --- | --- |
| workflow.create / get | 以 code 创建或读取，返回工作流及最新编辑版本。创建还需 name。 |
| workflow.update / publish / delete | 传 code 和当前 revision，成功返回新修订号。更新可传名称、说明、启用标志或完整 graph_json。过期修订号产生冲突。 |
| workflow.list / version_list | 使用标准分页结果；版本列表还需 code，按版本号倒序。 |
| workflow.run_list / node_run_list | 按 code 查运行历史，按 run_id 查节点历史。只读，数据由执行内核产生。 |
| workflow.node_catalog | 返回 node_types 和 actions。Action 按 ID 排序，含本地化名称、capability、输入输出 Schema、风险、副作用及确认要求。 |

目录在读请求中枚举当前应用的 Action Registry，并逐项检查 realm、主体、客户端和权限。下游注册 Action 即进入目录，裁剪模块不会留下条目。目录可见性与 AI 工具暴露分别由各自契约决定。仅声明 write 或 destructive 副作用的 Action 带有 event_trigger_candidate 标记。存量 Action 未声明的风险与副作用返回空字符串，缺少的 Schema 为 null。

## 中文 title 契约

新工作流 Action 的输入字段以及节点 ConfigSchema 的每个属性均声明中文 title。Go DTO 用 `title:"工作流编码"`，经 `action.InputSchemaFor` 或 `action.SchemaFor` 投影到属性的 JSON Schema title。英文 description 继续用于模型说明。响应 DTO 同样支持 title。目录保留输入输出 Schema 的字段标题；无 title 的存量字段由画布显示字段名，并将 description 作为辅助说明。节点类型、菜单和 Action 的名称由 zh-CN / en 语言包翻译。
