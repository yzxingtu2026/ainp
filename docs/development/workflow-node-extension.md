# 下游工作流节点扩展

示例把一次文本回显和一次前缀变换串成工作流。输入 `{"text":" hello "}`，第一个节点保留空格返回 `{"message":" hello "}`，第二个节点去除首尾空格并返回 `{"message":"收到：hello"}`。[后端示例](../../platform/examples/workflowdemo/module.go) · [完整图](../../platform/examples/workflowdemo/graph.json) · [前端入口](../../frontend/examples/workflow-admin/application.ts)

## 1. 将业务 Action 加入目录

在下游的 `host.Module.Register` 中注册 Capability，再注册 `demo.echo_text`。用同一份模块列表装配 API 与 Worker，例如 `host.New(host.WithModules(workflowdemo.Module{}))`。示例占用 `demo` 命名空间，请在下游组合中单独装配；平台内置展示模块也使用该命名空间。

在 Action 的 `Meta.AI` 中设置输入、输出 Schema 和风险级别。目录读取此元数据，并按当前用户、租户访问面和 Capability 投影。输入 DTO 使用 `action.InputSchemaFor[T]()`，输出 DTO 使用 `action.SchemaFor[T]()`。为字段标注中文 `title` 和英文 `description`。

字符串字段可加 `x-ainp-multiline:"true"` tag，投影为 Schema 的 `x-ainp-multiline` 标记，编辑器据此启用多行智能输入（保留换行/空行/缩进、放大编辑与字数提示），详见[工作流 · 多行提示词编辑](./workflow.md#多行提示词编辑)。

```go
type EchoInput struct {
    Text string `json:"text" validate:"required" title:"输入文本" description:"Text to echo."`
}
```

在编辑器的 `demo` 分组将“回显文本”拖到画布，连接手动触发器，在“输入文本”的来源栏填写 `$input/text`。引擎保存通用 `action` 节点及其 `config.action_id`。缺少字段标题时，输入表单和输出快照显示字段名与已有描述。[Action 与节点的完整注册代码](../../platform/examples/workflowdemo/echo/register.go)

## 2. 注册节点类型与执行器

对于需要变换数据或专用配置的节点，在模块注册阶段成对提交类型和执行函数。

```go
return a.WorkflowNodes.RegisterExtension(owner, workflow.NodeType{
    ID: "demo.echo_transform", Title: "前缀变换",
    ConfigSchema: action.SchemaFor[transformConfig](),
    OutputSchema: action.SchemaFor[echoOutput](),
}, workflow.Extension{ActionID: "demo.echo_text", Execute: transform})
```

- ID 使用完整模块前缀，如模块 `example.orders` 下的 `example.orders.calculate`。`trigger.*` 由引擎保留。重复 ID、越界命名、缺少执行函数或非法 Schema 会导致注册失败。配置和输出使用对象 Schema，配置属性需要中文标题。
- 注册时 `ExecutorRef` 自动取节点 ID。`Category` 默认使用模块 ID，也可填写业务 Capability 分组。编辑器从 `workflow.node_catalog` 读取目录。
- 执行函数接收当前尝试的 `context.Context`、画布节点、已解析的 JSON 输入和 `workflow.InvokeAction`。将只读配置放在 `node.Config`。需要上游输入时，在配置 Schema 中声明 `mapping` 或 `arguments`。示例的 `mapping.text` 指向 `$nodes/echo/message`，函数读取 `prefix` 后将文本交给绑定的 Action。输出须符合注册的 `OutputSchema`。

## 3. 保持执行治理

业务操作经回调 `invoke(args)` 进入注册时声明的 Action。执行器可直接做纯数据变换，此时省略 `ActionID`。禁止在节点中直接调用 Handler、访问业务数据库或另起后台业务任务。一次节点尝试内的业务工作应在返回前完成，并响应 `ctx.Done()`。多个独立业务操作分别编排成节点，以便分别审计与重试。

发布时按工作流创建者校验绑定的 Action 权限与风险。扩展通过执行器提供的回调调用声明的动作，适用租户工作流双开关与 low/medium 风险条件。节点无人值守执行，详见[工作流执行身份](./workflow.md#发布与执行身份)。运行时逐次重载触发者授权并沿用租户、身份、请求与 Run Trace。调用结果计入 Action 审计，节点输入、输出和状态保存在节点运行记录中。

配置需要让用户调整超时或重试时，将整数 `timeout_seconds`（1–600，默认 60）和 `retries`（0–5，默认 0）纳入配置 Schema。超时和普通执行错误走统一重试策略；取消、权限拒绝和已持久化的成功节点均沿用内置 Action 节点语义。

付费扩展须在注册时声明 `Extension.Paid=true` 并绑定要求确认的 low/medium、非公开、`paid` Action。配置 Schema 须声明布尔字段 `waive_confirmation`，仅在用户显式授权后设为 true。授权只在绑定动作回调内生效，普通 action 节点和沙箱继续拒绝付费调用。付费扩展禁止自动重试和未知结果重放。示例见 [联网搜索](web-search.md)。

同时支持免费本地执行的付费扩展可声明 `RequiresPayment(ctx)`。发布和执行均通过 `HasRequiredConsent` 检查，省略回调的付费扩展始终要求授权。只有专用节点显式勾选后，执行器才向绑定的 Action 传入 `PaidAuthorized(ctx, actionID)` 授权。Action 必须用该值约束最终路由，防止设置在校验后切换导致额外扣费。参见[网页阅读](web-reading.md)。

## 4. 装配 Vue 卡片与配置面板

在包含 `workflow` 的应用入口将节点页面和 `workflowNodes` 一起交给 `defineAdminApp`。示例导出以下条目。

```ts
{
  owner: 'demo',
  id: 'demo.echo_transform',
  card: () => import('./echo-card.vue'),
  panel: () => import('./echo-panel.vue')
}
```

卡片接收 `title` 和 `config`；画布外框负责连线端口、选中态及运行状态。配置面板接收 `schema`、`value`、`disabled`，通过 `change` 提交完整配置对象。卡片和面板分别可选，缺少对应组件时使用通用卡片或 Schema 表单。示例面板保留其他配置字段并支持只读模式。[组件注册](../../frontend/examples/workflow-admin/nodes.ts)

在示例图中拖入“前缀变换”，连接“回显文本”，填写前缀和上游路径。保存并发布后用手动输入运行，在运行详情查看两个节点的输出。

## 5. 构建与验收

在 `frontend/` 执行以下命令分别验证扩展、裁剪产物并构建含扩展的示例应用。

```bash
pnpm test:composition
pnpm test:downstream-build
AINP_ADMIN_APPLICATION=./examples/workflow-admin/application.ts AINP_ADMIN_MODULES=core,system,ai,workflow pnpm build
```

裁剪版前端使用独立的应用入口，模块和页面清单都省略 workflow，也无需导入示例组件。后端可用 `-tags ainp_no_workflow` 构建 API 与 Worker，以排除 Workflow Studio。默认构建继续装配工作流。裁剪版仍可注册业务模块并调用其 Action；没有工作流目录、执行任务或工作流菜单。

在 `platform/` 运行注册、目录和独立 Worker 测试。Worker 用例使用仓库现有的 `AINP_TEST_DATABASE_DSN` 和 `AINP_TEST_REDIS_ADDR`，缺少任一变量会跳过。用例读取上述示例图，断言两个输出、触发者审计链以及扩展的权限、重试和超时行为。

```bash
go test ./tests -run 'TestWorkflow(ExtensionRegistration|ExampleCatalog|ExampleWorker)$' -v
go test ./...
```
