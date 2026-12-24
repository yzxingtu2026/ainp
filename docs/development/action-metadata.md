# Action / Capability / Metadata / 菜单注册规范

Agent 只读要点：`.agents/rules/action-metadata.md`。本文档为 Phase 1 字段设计与注册约定。

## 主体与访问面约束

认证型 Action 经过 `PrincipalKinds` 与 `ClientSurfaces` 双重约束。新增下游 Action 必须显式声明；空字段只为历史 Account Action 归一化为 `ainp.account` / `ainp.tenant-console`。

注册期验证引用的 Kind/Surface；执行期使用可信 `AuthContext.Principal` 与 `ClientSurface` 复核。`authenticated` 和 `permission` 均不得跨 Kind/Surface；permission 只使用对应 Principal Provider 返回的实时权限。

同一 canonical Action 需要投影到多个 Client Surface path 时使用 `RegisterActionHTTPRoute`。HTTP Route 不创建第二个 Action ID、permission、目录项或兼容告警；`ActionAlias` 只保留给真正的历史兼容入口，不得用于首等多 Surface 路由。

对话运行面由 Host 在全部模块注册完成后调用 `action.ProjectRuntimeSurfaces`：只投影显式白名单（Conversation / Message / Run 控制面 / 确认 / Slot 自助 get 与 preference / 本人附件自助），按 Surface `PathPrefix` 把 `/api/v1/...` 改写为 `{prefix}/...`，并合并该 Surface 声明的 `PrincipalKinds`。禁止投影 Agent、模型、知识库、Slot 管理、索引重建与 SSE `subscribe`。白名单 Action 必须是 `authenticated`，社区主体不得使用 `permission` Access。原 `/api/v1/ai/*` 对 `ainp.account + ainp.tenant-console` 保持不变；交叉 audience/path fail-closed，且不泄露未投影的内部路由。

## 目标

- Capability、Action、Menu 职责分离，后端代码定义导航与权限。
- HTTP / 工作流 / Agent / MCP 共用同一 Action 入口。
- 与图标（Iconify）、API 信封、运行日志 / 审计规范对齐。

## AI 暴露分类

所有非 `demo` 的生产 Action 在注册处必须完成且只能完成一种 AI 分类：

- `exposed`：`Metadata.AI.ExposeTool=true`，并完整声明风险、side effect、输入 Schema、用户说明和结果摘要；可稳定建模时补充输出 Schema。
- `excluded`：`Metadata.AI.ExposeTool=false`，并通过 `ExclusionReason` 声明非空、稳定的原因代码。统一使用 `action.ExcludeFromAI(...)` 和框架原因常量。

两种状态互斥。暴露项同时填写排除原因、排除项缺少原因、或生产 Action 完全缺少 `AI` 元数据，注册与架构测试都会 fail closed。Action Registry 是唯一事实源，禁止另建 Action ID switch 或平行 AI 暴露清单。

该约束由底层 `action.Registry.Register` 强制执行，不依赖业务模块通过 `App.RegisterAction` 接入；仅 `capability=demo` 保留未分类豁免。测试夹具若不用于验证 AI 契约，应使用 demo capability 或显式 `ExcludeFromAI`，不得用测试专用旁路弱化生产注册规则。

远程 MCP 只能从同一 `Metadata.AI.ExposeTool` 投影，并复用 ID、Schema、描述、风险、副作用、permission refs 和 `ActionRegistry.Invoke`，不得新增 MCP 专用元数据或 DTO。MCP scope 由 `SideEffect/Risk` 自动映射；敏感 Action 在逐次确认链完成前保持不可见、不可执行。

`risk=high|critical`，或 `side_effect=write|external|paid|destructive` 的暴露 Action 必须显式设置 `RequiresConfirmation=true`，否则注册失败。内部 Agent Tool Runtime 按风险和副作用执行逐次确认；MCP 按 scope 分支执行，ordinary write 仅需 `actions:write`，sensitive 分支才执行逐次确认。注册元数据必须完整表达安全契约，但不能当作 MCP 已执行确认的证据。

包含密码、Provider 密钥等凭证的现有请求 DTO 不能直接用作 Tool 输入 Schema。接收明文凭证的 Action 必须使用 `sensitive-credential-boundary` 排除；仅签发短时、一次性且绑定当前主体的传输令牌，可在完整声明风险与 `RequiresConfirmation` 元数据并验证隔离边界后暴露，例如 `system.attachment_upload_prepare`。该元数据契约本身不代表 MCP ordinary write 已执行逐次确认：其 `actions:write` scope 调用会直接执行，MCP 逐次确认由 sensitive scope 分支触发。其下载对应项 `system.attachment_download_prepare` 仍保持排除。MCP 仅向已授权调用者原样返回上传令牌以完成独立 HTTP 传输；内部 Agent 结果经 `aitool.SanitizeData` 脱敏为 `[REDACTED]`，且内部 Agent 无法传输字节，因此提示用户通过界面上传。

运维状态变更 Action 必须使用最小引用输入：Job 取消/重试只接受 `id`，Outbox 重试只接受 `event_id`，通知投递重试只接受 `id`。禁止把原始 Job/Event payload、metadata、任务类型或通知正文放入 mutation 输入 Schema；重试必须由领域服务读取并复用已持久化事实。Job 状态变更至少为 `medium/write`，可能重新发布事件或触达外部渠道的重试使用 `high/write|external`，全部强制单次确认。运维只读 Action 仍需保持租户隔离，不能因 Tool 投影扩大日志、事件、投递或审计记录的可见范围。

AI 管理后台必须明确区分管理面与运行面。Agent、版本、业务 Slot、工具绑定、知识库、知识文档、Agent 知识绑定、会话治理及用户记忆治理可使用原生产 Action 投影；所有 mutation 均按风险确认。Tool Runtime、Agent Runtime、目录/导航索引维护、诊断恢复、内置资源 Reconcile 和预览物化属于内部运行面，不得递归暴露为 Action Tool。

Provider 列表和详情只有在响应经过统一脱敏后才可暴露。接收明文 `credential` 的创建、更新 Action 必须使用 `sensitive-credential-boundary` 排除，不能把原 DTO 投影给模型。远端模型发现只允许传递 `provider_id` 等非敏感引用，由领域服务读取已加密凭证，并声明 `high/external` 和一次性确认。Deployment 与 Alias 不接收凭证时可按普通 AI 管理 mutation 暴露，但不得扩展 DTO 以携带 Provider 密钥。

所有暴露 Action 的业务模块必须在 AI 模块刷新 Tool Registry 之前完成注册。生产启动顺序保持 `system → operations → ai`；请求路径不得通过再次 Refresh 临时补注册，新增后置业务模块时必须先调整显式启动聚合顺序。

`ExposeTool=true` 只完成“Action 可以被投影为 Tool”这一层，不代表具体 Agent 可以发现它。新增模块或新的 Action Capability 时，必须明确哪些 Agent Contract 可以使用，并同步检查 `AllowedToolSources` 与 `AllowedToolCapabilities`。交付测试必须从目标 Contract 创建的 ToolScope 发起搜索，验证 Action 能通过 Scope 且仍受当前用户 permission 过滤；仅断言 `ActionProvider.List()` 包含该 Action 不算完成接入。

当前稳定排除原因包括：

- `pending-safety-review`：等待对应批次完成强类型 DTO、风险和确认评审；
- `public-authentication-entry`：登录、挑战、刷新等公共认证入口；
- `installation-operation`：安装状态、环境检查、数据库测试和初始化；
- `internal-runtime-operation`：Tool / Agent / 索引 / 恢复等内部运行时能力；
- `sensitive-credential-boundary`：会接收明文密码、Token、Provider 密钥等敏感凭证，或签发但未建立短时、一次性、主体绑定及调用者授权边界的令牌。

新增原因必须表达稳定的架构边界，不能使用临时 Issue 编号或个人备注。`platform/tests/action_ai_architecture_test.go` 扫描生产模块的元数据声明，并按模块汇总漏分类位置；`demo` 与测试夹具按明确规则不进入生产清单。

## 分层关系

```text
Capability
  └── Action（唯一执行入口）+ Metadata
Menu（独立注册）
  ├── directory  目录
  ├── menu       页面叶子
  └── button     按钮级权限（无独立路由）
```

- 不是每个 Action 都有菜单（如审批动作）。
- 不是每个菜单都有 Action（如目录节点）。
- 按钮通过 `permission`（通常 = 某 `action.id`）控制显隐/可点。

## Capability

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `id` | string | 是 | 能力域，如 `purchase` |
| `name` | string | 是 | 展示名 |
| `description` | string | 否 | 人或 AI 可读说明 |
| `module` | string | 否 | 应用模块，如 `erp` |
| `icon` | string | 否 | Iconify 名（与菜单图标同格式，如 `mdi:cog-outline`）；工作流节点面板能力组头展示，内置能力与其模块菜单图标一致，未填兜底 `mdi:puzzle-outline` |
| `order` | int | 否 | 排序，默认 0 |

```go
RegisterCapability(Capability{
  ID: "purchase", Name: "采购", Module: "erp",
})
```

## Action

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `id` | string | 是 | 全局唯一，见命名约定 |
| `handler` | func | 是 | 执行函数 |
| `meta` | Metadata | 是 | 至少含 `capability` |

### `action.id` 命名（已拍板）

格式：`{capability}.{verb}`

- `capability`：与 Capability.id 一致，单段小写（可含下划线，如 `purchase`）。
- `verb`：动作名；需要资源语义时用**下划线**，**不要**再叠一层点分。

合法：

```text
purchase.create
purchase.order_create
purchase.order_approve
inventory.stock_in
```

非法：

```text
purchase.order.create    # 禁止多层点分
Purchase.Create          # 禁止大写
purchase_order_create    # 禁止缺少 capability 点分前缀（除非 capability 本身如此且已注册）
```

### 权限默认值（已拍板）

- Action 的 `access` 只有 `public`、`authenticated`、`permission` 三种；省略时默认 `permission`，保持 fail-closed。
- `public` 允许匿名调用；`authenticated` 要求有效登录上下文但不校验角色 permission；`permission` 要求有效登录且通过 permission 校验。
- `access` 属于 Action 语义，与 HTTP/MCP 等执行入口无关；禁止在 `HTTPMeta` 维护第二套公开访问配置。
- `permission` 模式的**默认权限码 = `action.id`**。
- 仅在确需聚合/别名时填写 `meta.permission` 覆盖；一般不覆盖。
- `public` / `authenticated` Action 不得声明可分配 permission，也不进入角色权限目录。

## Metadata（挂在 Action 上）

### 核心

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `capability` | string | 是 | 所属 Capability.id |
| `surface` | string | 否 | `tenant` / `platform`；省略兼容为 `tenant` |
| `permission` | string | 否 | 默认等于 `action.id` |
| `access` | enum | 否 | `public` / `authenticated` / `permission`，默认 `permission` |
| `permission_group` | string | 否 | 权限树功能组稳定 key，如 `system.role_management` |
| `permission_group_name` / `permission_group_name_key` | string | 否 | 功能组 fallback 名称与 i18n key |
| `name` | string | 否 | 展示名 |
| `description` | string | 否 | OpenAPI / AI 说明 |
| `audit` | bool | 否 | 建议写操作 `true`；只读 list/get 可 `false`；默认建议 `true` |
| `http` | HTTPMeta | 否 | 暴露 HTTP 时填 |
| `ai` | AIMeta | 否 | Action Tool 的唯一暴露声明；`nil` 默认不暴露 |

**不在** Metadata 内嵌菜单树；菜单一律 `RegisterMenu`。

权限目录的展示层级固定为 `Capability → PermissionGroup → Permission/Action`。同一功能的一组 Action 应声明相同的 `permission_group`；未声明时进入 Capability 的 `other` 组，禁止前端根据 action.id 文本临时猜分组。

菜单按用户工作场景组织，PermissionGroup 按授权边界组织，两者不要求一一对应。配置类权限与运行运维类权限必须拆分，例如通知模板配置与通知投递运维即使位于相邻导航，也不得共用权限组。禁止将 Job、Outbox、通知投递合并为单一宽泛的运维权限组。

应用壳级特殊入口仍由菜单 Metadata 驱动。`placement=global_ai_launcher` 表示该 `menu` 不进入普通滚动菜单，而由应用壳在垂直侧栏底部、水平顶栏或移动导航中自适应投影；它仍必须通过 `permission` / `bind_action` 服从后端权限过滤。`immersive=true` 表示路由隐藏普通页签、内容边距和 Footer。前端禁止根据菜单 ID、标题或 URL 猜测这些行为。

安全敏感只读能力可显式启用审计，例如审计日志列表/详情使用独立 `system.operations.audit` PermissionGroup 且 `audit=true`；普通高频列表仍应显式 `audit=false`，避免审计噪声。

### HTTPMeta

| 字段 | 类型 | 说明 |
|------|------|------|
| `method` | string | `GET` / `POST` / `PUT` / `PATCH` / `DELETE` |
| `path` | string | 如 `/api/v1/purchase/orders`；统一 `/api/v1` 前缀 |
| `enabled` | bool | 默认 true |

### AIMeta

`Metadata.AI` 是 Action Tool 暴露的唯一事实源。`AI=nil` 默认不暴露；只有 `ExposeTool=true` 才由 `ActionProvider` 自动投影，并继续复用 Action permission。禁止维护独立 Action ID 暴露清单。

| 字段 | 类型 | 说明 |
|------|------|------|
| `expose_tool` | bool | 是否作为 Agent/MCP Tool |
| `operation` | enum | 可选的显式业务操作语义；当前受控值为 `create`，禁止从 Action ID/路径/标题推断 |
| `batch` | AIBatchMeta | `operation=create` 时必填；声明 `atomic` / `preview_commit` / `async_job` / `single_only` |
| `risk` | string | `low` / `medium` / `high` / `critical` |
| `side_effect` | string | `none` / `read` / `write` / `external` / `paid` / `destructive` |
| `requires_confirmation` | bool | 是否强制单次确认 |
| `summary` | string | 面向模型的安全用途描述 |
| `human_description` | string | 面向用户的工具说明 |
| `tags` | []string | 用于检索的稳定业务词 |
| `result_summary` | string | 不含参数与正文的安全结果摘要 |
| `input_schema` | JSON Schema | 由 `action.InputSchemaFor[Request]()` 生成；字段 required/optional 必须显式声明 |
| `output_schema` | JSON Schema | 暴露为工具的动作必填，使用 `action.SchemaFor[Response]()` 描述 handler 成功时返回的 JSON，标量和数组也按实际类型声明 |

工作流目录和助手工具共享动作的输出契约。响应字段通过 `title:"中文名称"` 标注，嵌套对象与列表项也可标注。始终输出且允许 JSON null 的字段可用 `nullable:"true"` 声明，例如通知的已读时间。分页结果复用 `pagination.Result[T]`；返回游标或自定义对象的动作使用与其 JSON 字段一致的响应类型。

#### AI 创建与批量契约

新注册或修改的、面向 AI 且可重复创建同类资源的 Action 必须显式声明 `Operation: action.AIOperationCreate`，并选择一个受控 `AIBatchMeta.Mode`。Action Registry 只根据该元数据启用门禁，不根据 `_create`、HTTP 路径或展示文案猜测；未迁移存量暂不阻断，应在后续业务改动时显式分类。

`Registry.AIContractInventory()` 从真实注册元数据生成稳定排序的审查清单：显式 operation/batch 原样报告，未声明 operation 的 exposed Action 标记为 `legacy=true`，但不会因名称包含 create 而被自动分类。CI 契约测试应消费该清单验证渐进策略，不维护 Action ID 白名单或第二份 inventory。

| Mode | 适用场景 | 注册契约 |
|------|----------|----------|
| `atomic` | 同类资源可在同步事务内全成全败 | 推荐默认；必须声明 `ItemsPath`、required 幂等和一次确认 |
| `preview_commit` | 文件解析、大批量预检或人工修正后的两阶段提交 | 预览与提交 Action、预览令牌和提交幂等按领域契约实现 |
| `async_job` | 超出同步事务或响应预算的长任务 | 通过 Outbox → Job，返回稳定 Job 引用；不得宣称数据库同步原子 |
| `single_only` | 天然单例或领域明确禁止一次创建多条 | 仅允许 `singleton-resource` / `domain-single-item` 原因代码，禁止自由文本豁免 |

`atomic` 输入必须来自 `action.InputSchemaFor[Request]()`，顶层为 closed object，`ItemsPath`（通常为 `items`）沿途字段全部 required，叶节点为 array；array 必须有 `minItems >= 1` 与有限 `maxItems <= action.AIMaxAtomicBatchItems`（当前为 100），item 必须为拒绝额外字段的 object。领域可把上限设得更小。

`atomic` Action 必须为 `side_effect=write`、`RequiresConfirmation=true`、`Metadata.Idempotency.Mode=required`。输出必须是 closed object，并至少包含 integer `created_count` 与按请求顺序返回的 object-array `items`。HTTP、Action Tool 与 MCP 复用同一 DTO、Handler 和 Service；tenant、actor、realm、社区等可信范围不得放入 `items`。

```go
type OrderBatchCreateRequest struct {
  Items []OrderCreateRequest `json:"items" validate:"required,min=1,max=50,dive"`
}

type OrderBatchCreateResponse struct {
  CreatedCount int         `json:"created_count"`
  Items        []OrderView `json:"items"`
}

AI: &action.AIMeta{
  ExposeTool: true,
  Operation: action.AIOperationCreate,
  Batch: &action.AIBatchMeta{Mode: action.AIBatchAtomic, ItemsPath: "items"},
  Risk: "high", SideEffect: "write", RequiresConfirmation: true,
  ToolTitle: "批量创建采购订单",
  Summary: "在一个事务内创建一至多张采购订单",
  HumanDescription: "整批校验并按请求顺序返回结果，任一项失败时全部回滚",
  ResultSummary: "采购订单已批量创建",
  InputSchema: action.InputSchemaFor[OrderBatchCreateRequest](),
  OutputSchema: action.SchemaFor[OrderBatchCreateResponse](),
},
Idempotency: &action.IdempotencyMeta{Mode: "required", TTL: 24 * time.Hour},
```

#### Dynamic Reference Contract

当输入值必须来自当前 tenant/actor 下的实时目录时，在 `AIMeta.DynamicReferences` 显式声明字段 JSON Path（数组使用 `permissions[]`）、稳定 Resolver ID、只读 Discovery Action 与 `require_evidence`。Action Registry 在 Tool Provider 刷新前校验字段类型、Resolver、Discovery Action 暴露/只读/同 realm 契约并 fail closed。

Resolver 是候选与版本摘要的领域事实源；Discovery Action、HTTP 写入和 Action Tool 最终校验必须复用它。候选值不得写入 Input Schema `enum`、Catalog 搜索文档、日志、审计或长期运行事实。Tool Runtime 只消费通用元数据，禁止维护 Action ID 映射。

### 工作流面板候选

`Metadata.WorkflowExcluded` 是可选的编排适用性 opt-out，默认 `false`，注册时无需额外声明或校验。`Metadata.WorkflowCandidate()` 要求动作已暴露为 AI 工具、未设置 `WorkflowExcluded`，且风险为 `low` 或 `medium`。面板与节点执行共用 `Metadata.WorkflowRiskAllowed()` 判断风险。候选资格不依赖租户执行策略或 `RequiresConfirmation`，因此需要确认的中风险写入动作仍可进入面板。

`workflow.node_catalog` 先按 `AllowsActor` 过滤权限，再为每个动作返回显式布尔值 `workflow_candidate`；候选为 false 的动作仍保留完整目录信息和 Schema。该字段仅治理编辑器面板、搜索和计数，不参与图校验、发布、执行、授权、确认或审计。需要编排适用性排除时，在原动作注册处设置 `WorkflowExcluded: true`，保留原 AI 暴露契约。

AI 模块首批排除智能体创建/更新/复制/状态、版本创建/发布、工具绑定/解绑，业务功能和个人默认智能体配置/恢复，会话更新/归档/恢复及后台任务取消；对应读查询仍为候选。内部 Agent Run、诊断、同步、预览物化等动作沿用 AI 暴露底线排除。

### 预留（Phase 1 不强制）

`ui`、更细的 MCP 开关等：结构可先占位，业务可不填。

## Menu（独立注册）

目录节点只表达导航结构，原则上不声明额外 permission。目录是否可见由权限过滤后是否仍有可见子菜单决定；无可见子菜单时必须隐藏整个目录。`HideInMenu` 子路由只用于路由注册或应用壳特殊入口，不能单独使父目录出现在侧栏；前端菜单投影必须递归裁剪仅含隐藏子路由的空目录。侧栏最多两级，新增顶层工作区时直接注册其二级页面，不通过系统管理制造三级菜单。

### Zone 分区排序（跨组顺序契约）

跨组顺序由 `Zone` 决定，区内顺序由 `Order` 决定；禁止用"内置组权重设最大"等数值 hack 表达位置语义。

| zone | rank | 用途 |
|------|------|------|
| `overview` | 0 | 首页等总览入口，钉顶（前端 home 静态路由声明） |
| `business` | 1 | 业务/域菜单，**默认值**；下游新顶级菜单不声明即落此区，自动位于内置组之上 |
| `platform` | 2 | 框架内置组（AI 中心 / 运维 / 系统），相对 business 永远钉底 |
| `demo` | 3 | 演示，仅 showcase 组合存在，置末且侧栏默认折叠 |

- 注册期校验非法 zone fail-closed；子节点未声明 zone 时沿父链继承（`Registry.List` 输出已解析的有效 zone）。
- 排序 = zone rank 优先，区内再按 `Order`（同序按 ID）；前端只做"顶级→分组"呈现映射与 zone 排序，不硬编码组名/组顺序。
- 演示不进下游靠模块组合排除（`host.WithDemo` 显式 opt-in），不靠 `Order` 或 `HideInMenu` 兜底。
- 管理端侧栏默认 `vertical` 单列分组树：有子项的顶级节点渲染为常展开分组，demo zone 渲染为默认折叠 submenu；左下角 AI Workspace 为框架保留钉底槽，下游不可覆盖或移除。

与 `docs/development/icon-library.md` 一致。

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| `id` | string | 是 | 稳定键，如 `erp.purchase`、`erp.purchase.order_list` |
| `parent_id` | string | 否 | 空为顶级 |
| `title` | string | 是 | 标题 |
| `title_key` | string | 否 | i18n；有则优先 |
| `icon` | string | 否 | Iconify `collection:name` |
| `local_icon` | string | 否 | 本地 SVG；有则覆盖 `icon` |
| `order` | int | 否 | 同级排序 |
| `zone` | string | 否 | `overview` / `business` / `platform` / `demo`；缺省 `business`，子节点继承父链 |
| `type` | string | 是 | `directory` \| `menu` \| `button` |
| `path` | string | 条件 | `menu` 叶子建议必填（前端路由） |
| `component` | string | 否 | 动态路由组件约定 |
| `permission` | string | 否 | permission Action 的可见/可点权限；authenticated 基础入口不得填写 |
| `bind_action` | string | 否 | 关联主 Action（文档/审计）；按钮常与 `permission` 相同 |
| `hide_in_menu` | bool | 否 | 默认 false；按钮通常不出现在侧栏 |
| `keepalive` | bool | 否 | 仅 `menu` 有意义 |
| `module` | string | 否 | 如 `erp` |
| `surface` | string | 否 | `tenant` / `platform`；省略兼容为 `tenant` |

Action 执行时先校验 AuthContext realm 与 surface，再按 access 执行认证/permission 策略。菜单与 CodeSet 接口为 authenticated 基础能力，但返回内容仍先按 surface、再按业务 permission 过滤。`Module` 不得用于推断 realm。

### 类型约定

| type | 用途 | path / component | permission |
|------|------|------------------|------------|
| `directory` | 侧栏目录 | 无 | 可选（有子且可见时由子决定，或目录本身要求） |
| `menu` | 页面 | 建议有 path | 建议有，控制菜单可见 |
| `button` | 页内按钮/操作 | 无 path | **必填**，等于可执行的 `action.id` |

按钮不进入侧栏树展示（`hide_in_menu=true` 或组装菜单树时过滤 `type=button`）；permission Action 的按钮按权限列表显隐，authenticated Action 的按钮只依赖有效登录状态并必须 `bind_action`。

### 示例

```go
RegisterMenu(Menu{
  ID: "erp.purchase", Type: "directory", Title: "采购",
  Icon: "mdi:cart-outline", Module: "erp", Order: 10,
})

RegisterMenu(Menu{
  ID: "erp.purchase.order_list", ParentID: "erp.purchase", Type: "menu",
  Title: "采购单", Icon: "mdi:file-document-outline",
  Path: "/erp/purchase/orders", Component: "erp/purchase/order-list",
  Permission: "purchase.order_list", BindAction: "purchase.order_list", Order: 1,
})

RegisterMenu(Menu{
  ID: "erp.purchase.order_create_btn", ParentID: "erp.purchase.order_list",
  Type: "button", Title: "新建采购单",
  Permission: "purchase.order_create", BindAction: "purchase.order_create",
  HideInMenu: true,
})
```

```go
RegisterAction(Action{
  ID: "purchase.order_batch_create",
  Handler: action.JSON(CreatePurchaseOrders),
  Meta: Metadata{
    Capability: "purchase",
    Audit: true,
    HTTP: &HTTPMeta{Method: "POST", Path: "/api/v1/purchase/orders"},
    AI: &AIMeta{
      ExposeTool: true,
      Operation: action.AIOperationCreate,
      Batch: &action.AIBatchMeta{Mode: action.AIBatchAtomic, ItemsPath: "items"},
      Risk: "high", SideEffect: "write",
      RequiresConfirmation: true,
      ToolTitle: "批量创建采购订单",
      Summary: "在一个事务内创建采购订单", HumanDescription: "整批校验并按请求顺序返回结果",
      ResultSummary: "采购订单已批量创建",
      InputSchema: action.InputSchemaFor[OrderBatchCreateRequest](),
      OutputSchema: action.SchemaFor[OrderBatchCreateResponse](),
    },
    Idempotency: &action.IdempotencyMeta{Mode: "required"},
  },
})
```

暴露为 Tool 的 Action 必须显式声明 `ToolTitle`，用于 Agent/MCP 工具过程中的 `Definition.TitleForHuman`。标题使用简短、准确的“动作 + 对象”语义；`Metadata.Name` 继续服务通用 Action 展示，`Summary` 与 `HumanDescription` 分别服务模型说明和用户补充说明。`SideEffect` 是治理分类，不能用来自动拼接查询、创建、更新、预览、归档等动作标题。

## 注册顺序建议

1. `RegisterCapability`
2. `RegisterAction`（及其 Metadata）
3. `RegisterMenu`（directory → menu → button）

启动时校验：`action.meta.capability` 已存在；`menu.permission` / `bind_action` 若填写则 Action 已注册；`icon` 格式合法。

## 检查清单

- [ ] Action.id 为 `{capability}.{verb}`，无多层点分
- [ ] 未随意覆盖 permission（默认即 action.id）
- [ ] 菜单独立注册；按钮有 permission 且对应 Action
- [ ] 图标为 Iconify `collection:name`
- [ ] 需审计的写操作 `audit=true`

## 变更

调整字段或命名规则时，同步更新本文档与 `.agents/rules/action-metadata.md`，并 `agent-rules sync`。
