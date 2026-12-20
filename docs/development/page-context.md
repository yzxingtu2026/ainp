# Page Context 协议

Page Context 描述用户发送消息时所在页面的受限语义。它是服务端重新解析的**可选增强**上下文与工具推荐信号，不是权限事实，不进入 canonical Conversation Message，也不替代 Action、ToolScope、AccessPolicy 或执行重鉴权。

通用页面视觉感知基线由系统强制自带的 `builtin:page.capture` 工具兜底（Agent 按需截取 AdminLayout 业务主内容区画面，覆盖未注册 Provider 的下游页面、打开弹窗、可见校验错误与向导步骤）；Page Context 保留用于提供服务端重查的可信 `trusted_refs`/revision 与确定性 `tool_hints`，不要求业务逐页全量注册。

## 数据流

```text
页面 Provider -> Envelope -> Run Start -> Resolver Registry
  -> tenant/user/permission/revision 校验 -> 不可变安全 Snapshot
  -> Prompt 临时注入 + Tool Search 候选排序
```

前端应用壳调用 `capturePageContext(router.currentRoute.value)`。业务页面通过 `usePageContextProvider()` 注册类型化 Provider。Provider 在 mounted/activated 注册，在 deactivated/unmount 注销，捕获时校验 `route_name` 与当前激活路由一致。专属 Provider 优先，工具反馈绑定原 Provider 实例和资源。

其余页面发送最小 Envelope，包含 `schema_version`、`route_name`、`mode=list` 和由路由名的下划线替换为点号得到的 `page_type`。页面身份通过服务端菜单重新匹配，业务状态由专属 Resolver 验证。

## Envelope 边界

- 当前 Schema 为 `1.0`，总大小最多 8 KiB。
- `page_type` 与 `route_name` 必须是稳定代码；mode 只允许 list/detail/create/edit。
- resource refs 最多 8 个，只包含 type/id/revision。
- UI state 最多 16 个字段，只允许短字符串、数字、布尔、null 或最多 8 项的一维标量数组。
- capability/tags/query hints 各最多 8 项；客户端 title、summary、refs 与 hints 全部不可信。
- 字段由 Action JSON decoder 严格解码，Registry 验证 Schema、类型与路由关系、字段预算和 UI state 层级。
- 禁止 DOM、隐藏字段、Secret、Credential、完整表单、未提交草稿、Prompt、模型响应和工具结果。

## Resolver

资源型 page type 显式注册 Resolver。Resolver 从 AuthContext 取得 tenant/user/realm/permission，通过 TenantDB/Repository 重查资源并校验 revision，输出 `trusted_refs`、`safe_summary`、server-owned `tool_hints` 与稳定 `warnings`。

`app.New` 通过 `pagecontext.NewMenuRegistry` 接入菜单、帮助和动作三个实时注册表。已注册类型与历史 alias 始终交给专属 Resolver，解析失败直接返回。其余类型走通用兜底，要求 `page_type == route_name.replaceAll('_', '.')` 且 refs 和 UI state 为空。客户端的 title、summary 和 hints 在服务端重新生成。

`menu.Registry.RouteName` 与管理端 `toViewKey`、`toFirstLevelName` 共用路由契约。组件支持 `system/accounts`、`view.example_orders` 等已注册页面 key，缺少 Component 时使用菜单 ID。无下划线的 key 按菜单根级目录补前缀。下游 owner namespace、动态菜单与平台菜单遵循同一算法。跨语言夹具位于 `frontend/tests/fixtures/page-context-routes.json`。

菜单匹配验证唯一性、完整父链、当前 realm、菜单权限和绑定 Action 的 actor 条件。兜底复用 `menu.SearchService.AuthorizedMenus` 的可搜索目录。未知路由、撤权、隐藏或关闭搜索的页面产生仅含 `page_unavailable` 警告的最小快照，助手仍可继续通用对话。

`pagecontext.Registry.PageTypes()` 提供稳定排序的专属 page type manifest，供下游 CI 与前端 Provider Registry 声明做集合校验。通用页面在请求时从菜单派生，其覆盖由路由契约测试验证。

资源不存在、跨租户、撤权或 revision 冲突统一返回 page context unavailable，不泄露资源是否存在。当前 Resolver 包括 `system.accounts`、`system.roles` 和 `operations.audit-logs`，覆盖 list/detail/create/edit。

## Run 与 Prompt

Run Start 只捕获一次 Envelope 并同步解析。安全 Snapshot 以 JSONB 固定在 Agent Run；恢复、重试、确认继续和同一 Run 的所有模型调用复用原快照。Prompt 使用独立 developer section，插在触发 user message 附近；Conversation Message 不被修改。

Run Event 只记录 status/page type/bytes。ContextSnapshot 只附加 schema、page type、mode 与 trusted refs，不复制 safe summary。日志、审计和 Telemetry 禁止记录页面正文。

## 工具推荐

默认 hints 从页面 `BindAction` 对应的 Capability 和 PermissionGroup 推导。缺省 PermissionGroup 时按 Capability 关联。候选只包含 `AI.ExposeTool=true` 且通过 `action.AllowsActor` 的 Action，复用 realm、主体类型、Client Surface、AdditionalPermissions 和主权限检查。按 Action ID 排序后收集 capability、合法稳定 tag 和可直接用于搜索的 Action ID 查询词，各组最多 8 项。账号、角色、审计三个专属页面复用该逻辑。已有专属 hints 的 Resolver 保留其服务端投影。

Tool Runtime 先执行原有 Registry 投影、Agent Scope、当前 permission、realm、enabled 与 AccessPolicy 过滤，再用 Snapshot hints 对最多 10 个可见候选加权，最后按调用方 limit 截断。Hints 不修改 allowed sources/capabilities/tools，不自动 load，不改变 Handle/确认/execute 重鉴权。

## 帮助指针

Host 装配的 Registry 在资源解析后从 `menu.HelpRegistry` 附加可选 `help_ref`，包含 `menu_id`、`use_cases`、SemVer `version` 和实际命中的 `locale`。语言选择沿用 HelpRegistry 的中文回退。正文通过 `navigation.help` 按现有实时授权读取。

专属隐藏编辑页可继承同模块中路径为其完整路径段前缀的最长可搜索菜单。工作流编辑器因此指向 `ai.workflows`，读取仍要求当前 actor 具有该列表菜单权限。

指针参与 Snapshot 字段验证和整体 8 KiB 校验。HelpRegistry 最多允许 20 个 use case，元数据过大时按文档顺序保留能放入快照的前缀。提示词 `ai/page-context` 1.1.0 指导助手在复杂创建或编辑前先读取帮助。

## 发布与回退

先部署新版后端，再更新管理端基线。下游同步相同版本的后端和前端即可继承已注册页面的兜底。页面和工具关联继续消费菜单、动作与帮助的既有注册。

Schema `1.0` 中 HelpRef 为可选字段，快照写入 AgentRun JSONB 列。已有快照与新快照通过同一 Run 持久化、重试和恢复链路。发布与回退通过平台二进制及前端资源版本切换执行。旧二进制读取新快照时按 JSON 的可选扩展兼容行为处理 HelpRef。

轻量测试、真实模型行为、浏览器和数据库验收步骤见 `platform/tests/page-context-315.md`。

## 资源型专属页面接入

普通页面通过既有菜单、动作和帮助注册自动继承通用快照。需要资源版本或页面内定位的页面按以下步骤接入专属 Resolver。

1. 定义稳定 page type 和资源类型。
2. 在所属后端模块注册 Resolver，并声明权限、Tenant 查询、安全摘要和 server-owned hints。
3. 页面用 `usePageContextProvider()` 返回受限 Envelope；编辑/创建不得包含表单值。
4. 增加预算、权限、跨租户、revision、生命周期和无敏感字段测试。
5. 同步本文档与 `.agents/rules/page-context.md`。

工作流编辑器注册 `workflow.editor`。发送消息时捕获工作流编码、实体 ID、revision、保存状态、单选节点或连线的局部定位、循环容器与当前运行引用。Resolver 用 `workflow.get` 权限和当前租户的可编辑图验证实体、revision 与定位，运行引用另查 `workflow.run_get` 及流程归属。多选只提示澄清。保存中、存在本地修改或冲突时，助手保留输入并提示先处理画布。
