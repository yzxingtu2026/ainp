# 前端技术栈（Soybean Admin + Naive UI）

本文档是 AINP 管理端与 AI Workspace 的前端选型详规。Agent 只读要点：`.agents/rules/frontend-stack.md`。

管理后台下游装配、页面注册、模块裁剪与升级见 [frontend-downstream-composition.md](frontend-downstream-composition.md)。该契约只适用于 Vue 管理后台，不适用于 Taro、React Native 或其他客户端。

## 选型结论

| 项 | 选择 | 原因 |
|----|------|------|
| 脚手架 | [Soybean Admin](https://github.com/soybeanjs/soybean-admin) | 起壳快、目录浅、对编程智能体更友好；原生 Naive UI |
| UI 库 | Naive UI | MIT、现代化、易主题扩展，与 AI Workspace 产品形态匹配 |
| 基础 | Vue 3、TypeScript、Vite、Pinia、Vue Router | 与 README 技术选型一致 |

未选 Vben Admin 的主要原因：monorepo 与适配层更重，Agent 改页面成本更高；AINP 菜单/权限将由 Metadata 驱动，不宜深绑厚脚手架。

## 标准技术组合

```text
Soybean Admin（壳）
├── Vue 3 + TypeScript + Vite
├── Pinia + Vue Router
├── Naive UI
├── Iconify（菜单图标，默认 mdi）
├── TanStack Table（复杂表格）
├── Monaco Editor / Tiptap / ECharts（按模块接入）
└── 业务菜单 ← 平台 Metadata / 后端动态路由（icon 为 Iconify 字符串）
```

## 助手输入区运行选项

工作台、全局助手和 Builder 预览共用 `components/ai/run-model-options.vue`。输入胶囊底部工具栏右侧显示模型名及当前推理强度；模型列表优先使用 `display_name`，强度弹层按当前模型 `available_efforts` 提供离散档位与默认档。不支持调整强度时展示 `reasoningUnavailable` 提示。控件只更新 `modelAlias` 和 `reasoningEffort`，会话记忆和请求投影继续由 `useRunModelOptions` 负责；运行中由调用方传入 `disabled`。

## Markdown 富文本编辑器

- 公共组件：`components/common/markdown-editor.vue`，基于 Milkdown Crepe，`v-model` 始终为纯 Markdown 字符串。
- 样式必须同时导入 `@milkdown/crepe/theme/common/style.css`（结构/工具栏样式）与主题 CSS（如 `theme/classic.css`，仅颜色变量）；只导主题会导致编辑器完全无样式。
- `--crepe-color-outline` 被 Crepe 实心用于工具栏/块手柄/悬浮条图标的 color/fill/stroke（边框用途均混 80% 透明），必须映射文本级灰（亮色 #767c82、暗色 #a7abb3），不得映射边框色，否则图标几乎不可见。
- 支持 `placeholder`、`disabled`、`maxlength`、`height`；主题实时跟随 `themeStore.darkMode`，调用方不得自行初始化 Crepe 或复制生命周期逻辑。
- 当前禁用 Crepe ImageBlock。图片和文件只能接入统一附件体系，禁止将 base64、Object Key 或永久 URL 直接写入 Markdown 设置值。
- AI 提示词源码编辑继续使用 `markdown-prompt-editor.vue`，只读聊天渲染继续使用 `markdown-renderer.vue`，不因本组件替换。

## Select 空值契约

业务单选优先使用 `AppSelect`，可选值在 UI 模型中使用 `null` 表示未选择；API 请求边界再根据 DTO 需要显式转换为 `undefined` 或 `''`。禁止使用 `value || fallback` 转换 Select 值，因为 `0` 与合法空字符串都可能是业务值。

`AppSelect` 默认使用 `empty-string-policy="auto"` 兼容历史模型：仅当当前 options 中不存在合法 `value: ''` 时，视图才把 `''` 作为未选择并展示 placeholder，且初次渲染不会回写业务模型。options 包含空字符串时保留其选项语义；异步 options 到达后自动重新判断。确需在无对应 option 时保留空字符串显示语义，可显式设置 `empty-string-policy="preserve"`。多选数组、数字 `0`、非空历史值均不归一化。

`CodeSelect` 与 `RemoteSelect` 必须复用 `AppSelect`。筛选器中的“全部”若使用 `{ label: '全部', value: '' }`，保持该 option 即可，不得在全局请求层或组件层无条件把空字符串转换为 `null`。新增或迁移表单时必须测试初始化、清空、异步 options、合法空字符串和 API DTO 转换。

`frontend/src` 的业务页面、公共业务组件和应用壳设置禁止直接导入或渲染 Naive UI `NSelect`；只有 `components/common/app-select.vue` 及其白盒测试可以访问底层组件。`pnpm test:app-select-architecture` 会扫描源码并阻止旁路，新增 Select 场景必须通过 `AppSelect`、`CodeSelect` 或 `RemoteSelect` 接入。

## 请求错误展示边界

统一 Axios 客户端默认是 HTTP/业务信封失败的唯一全局展示方。后端信封的已本地化 `message` 优先；信封没有安全文案时使用前端 `request.failed`，禁止把 `Request failed with status code ...` 等 Axios `error.message` 展示给用户。401 等身份失效仍执行会话清理，错误展示模式不能绕过安全处理。

每个请求通过 `errorMode` 明确展示所有权：

| 模式 | 展示方 | 调用方约束 |
|------|--------|------------|
| `global` | 请求层全局 toast（默认） | 收到 `{ data, error }` 后只终止流程或回滚状态，不再提示错误 |
| `silent` | 无 | 仅用于明确允许静默降级的后台刷新、探测等场景 |
| `inline` | 页面内联区域 | 请求必须显式声明；使用 `getRequestErrorMessage(error, fallback)` 获取安全文案 |
| `custom` | 页面或公共组件 | 请求必须显式声明；本地 toast/dialog 与请求层不能同时展示 |

```ts
const { data, error } = await request<Item[]>({ url: '/api/v1/items' });
if (error) return;

const result = await request<Item[]>({ url: '/api/v1/items', errorMode: 'inline' });
if (result.error) {
  inlineError.value = getRequestErrorMessage(result.error, $t('request.failed'));
}
```

原生 `fetch`、附件 Transfer、SSE 等非统一请求链路可以本地展示，但必须通过 `getStandaloneErrorMessage(error, fallback)` 过滤 Axios 技术文案。统一请求失败不得经 `throw error` 后在外层 catch 再次显示；必须区分 Axios 请求错误与本地异常，确保只有一个展示方。

乐观锁冲突统一用 `isRevisionConflictError(error)`（`src/service/request/error.ts`，信封 code 40004）识别，禁止各页面散落硬编码数字比较；冲突分支保留本地草稿并提示刷新重试。

`pnpm test:request-error-boundary` 同时执行错误模式单测、静态扫描正反例和全仓扫描。门禁会追踪 `await` 返回的解构 `error`、别名以及 `result.error`，阻止其 `.message` 流入 toast 或内联状态；无需展示文案的默认失败分支直接返回即可。

## 列表页滚动容器

`AdminLayout` 的 `scrollMode=content` 已由主内容区提供唯一纵向滚动；`scrollMode=wrapper` 则由外层 wrapper 负责。业务列表页必须保持根内容流自然增长，不得在页面根容器使用 `overflow-hidden`、`overflow-auto`、`overflow-y-auto` 或响应式等价类裁剪/接管纵向滚动，否则长表格底部与分页器会永久不可达。

宽表继续通过 `NDataTable :scroll-x` 或等价表格容器处理局部横向滚动，不给页面根容器增加横向滚动来代替。弹窗、抽屉、图片预览及明确固定高度的局部面板仍可独立使用 overflow；其滚动边界不得包住页面主内容流。`pnpm test:list-page-overflow` 使用 Vue SFC/Template AST 扫描 `src/views`，阻止标准列表页根节点重新引入纵向 overflow。

下游升级时应固定到包含本修复的正式版本，删除针对列表页根容器的临时补丁，并在 10/20/50 条分页、100%/125%/150% 缩放和常见窄屏宽度下验证分页器可达；禁止正式环境长期消费 `main` 或临时分支。

## 起壳与裁剪建议

1. 以 Soybean Admin 的 Naive UI 版为起点初始化 `frontend/`。
2. 保留：Layout、登录/鉴权、主题、动态路由、请求客户端、基础错误页。
3. 移除或停用：与 AINP 无关的演示页、示例 Mock 业务。
4. 业务路由以**后端动态路由 / Metadata** 注入为主；Elegant Router 仅作本地开发辅助，不作为权限菜单的唯一真相源。
5. 后续公共组件、主题 token、请求拦截等抽到 `frontend/packages/`（或等价公共包），业务 app 只消费公共能力。

## 工作流运行动效

- 运行态动效（节点呼吸 ring、徽章 pop/shake、活跃边渐变虚线流）的 keyframes 与颜色 token 收敛在 `frontend/src/styles/scss/workflow-motion.scss`，颜色一律挂主题 CSS 变量（`--primary-color` / `--success-color` / `--error-color`），由 `plugins/assets.ts` 全局引入一次；禁止在业务组件内另写 keyframes。卡片皮肤 token（#180）合入后并入其 token 文件。
- 状态 class 映射、活跃边判定、跟随运行相机决策等纯逻辑放在 `src/utils/workflow/run-motion.ts`，组件只消费结果；测试见 `frontend/tests/workflow/run-motion*.test.ts`。
- 动效仅运行中 + 结束瞬间存在，静置编辑器零常驻动画；`prefers-reduced-motion: reduce` 下全部降级为静态徽章/变色。
- 运行期间快照轮询间隔 1000ms（run-panel 与 node-inspector），结束即停；跟随运行默认开，用户手动平移/缩放自动暂停，每次新运行重置为开。

## Agent / 开发者检查清单

分页表格统一使用 `hooks/common/table.ts`：API 请求为 `page/page_size`，可选排序为 `sort_by/sort_dir`，响应为 `items/total/page/page_size`；筛选提交、重置、页大小或排序变化回到第一页。可排序列声明 `sortField`，公共 hook 配置远程表头排序，页面绑定 `remote` 和 `@update:sorter`；取消排序时省略排序参数，恢复模块默认顺序。类型化筛选定义只描述控件和序列化，不包含 SQL 字段、操作符或授权逻辑。

列表页"操作"列统一使用 `useTableActions`（`hooks/common/table-actions.ts`）+ `TableActions`（`components/common/table-actions.vue`）：页面只声明动作清单（label/i18nKey、permission、kind、confirm、visible、disabled），列工厂内置权限门禁、危险 Popconfirm、⋯ 溢出收纳与统一列契约；禁止业务页手写行操作 render。样式与 API 详规见 [表格行操作统一契约](./frontend-table-actions.md)。

状态/类型/枚举/健康/风险标签统一使用 `StatusTag`（`components/common/status-tag.vue`）+ `statusKindOf`/`renderStatusTag`/`useStatusTag`（`hooks/common/status-tag.ts`）：软底+前置圆点+同色半粗文字的无边框 pill，语义色板 token 化（明/暗），文字达 AA 对比度，圆点+文字双通道表意；页面经语义映射解析 kind，不传裸 color/bordered/type。CodeSet 标签经 `CodeTag` 内部委托 StatusTag。禁止业务页随手 `NTag` 表状态/类型（门禁 `check-status-tag.mjs`，白名单豁免交互筛选 tag 与代码元信息）。语义映射与 API 详规见 [状态/类型标签统一契约](./frontend-status-tag.md)。

业务页面通过 `src/composables/page-context.ts` 的 `usePageContextProvider()` 注册当前页面的受限语义；全局 AI 发送时只调用 `capturePageContext()` 获取一次快照。禁止全局组件读取 DOM/组件实例或按路由字符串维护业务分支，禁止 Provider 上传未提交表单、密码、Token 或隐藏状态。Provider 必须正确处理 mounted/activated/deactivated/unmount 生命周期。完整协议见 `page-context.md`。

智能体形象统一使用 `AgentAvatar`：只传 `avatar_attachment_id`、名称与稳定尺寸。组件经附件 download prepare/transfer 加载，按 attachment ID 去重并限制并发，在最后一个消费者卸载时回收 Object URL；业务页面禁止直接拼图片地址。

全局 AI 侧边栏与 Workspace 必须复用应用级 `useAiConversationController()` 和 `AiConversationSurface`；应用壳 Store 只管理面板与二级视图，不持有第二套 Conversation/Run/SSE 状态。完整边界见 `global-ai-assistant.md`。

普通 API 请求使用统一 Axios 客户端，由客户端处理 Service Base URL。必须使用原生 `fetch` 的流式或特殊请求，通过 `src/utils/service.ts` 的 `buildServiceURL()` 构造地址；调用方只传受控的应用内绝对路径，查询参数使用 `URLSearchParams`，禁止用模板字符串直接拼接 Base URL、API 路径或未编码查询参数。

开始前端任务前确认：

- [ ] 未引入其他后台脚手架作为主壳
- [ ] 页面组件基于 Naive UI，而非其他主 UI 库
- [ ] 菜单图标为 Iconify `collection:name`（默认 `mdi`），见 [图标库规范](./icon-library.md)
- [ ] 未在业务页复制 Layout / 请求 / 权限逻辑
- [ ] 原生 `fetch` 使用 `buildServiceURL()`，未直接拼接 Service Base URL
- [ ] 统一请求失败只有一个展示方，接管时已显式声明 `errorMode`，未展示 Axios 原始文案
- [ ] 复杂表格优先 TanStack Table
- [ ] 用户可见时间使用 `formatDateTime` / `DateTimeText`，见 [时间展示规范](./datetime-display.md)
- [ ] 新增公共 UI 约定已写入本文档或 `.agents/rules/frontend-stack.md`

## 变更流程

更换脚手架或主 UI 库前，须同步更新：

1. `.agents/rules/frontend-stack.md`
2. 本文档
3. `README.md` 技术选型
4. 运行 `agent-rules sync` 刷新本地 Agent 规则
