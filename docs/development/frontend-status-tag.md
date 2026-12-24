# 状态/类型标签统一契约（StatusTag / renderStatusTag）

Issue #393 引入的框架共享状态/类型标签组件与语义映射，是状态/类型/枚举/健康/风险标签的唯一视觉入口。与 #390 `useTableActions`（行操作）同属设计系统收口；全量列表迁移见 #391，契约门禁见 #392（本单提供标签门禁 `check-status-tag.mjs`）。

## 样式契约（对照 Issue 效果图基线）

- 形态：**浅底 + 前置实心圆点 + 同色半粗文字**的圆角 pill，**无边框**（round-full）。圆点 6px、文字 12px（small）、行内高度 22px、水平 padding 9px。
- 语义色板 token 化，明/暗两套（`html.dark` 切换）：浅底 = 主色低透明度 tint（明 0.12 / 暗 0.18），文字 = 主色加深/提亮，圆点 = 主色实心。
- **双通道表意**：圆点 + 文字，不靠颜色单独传达（色盲可达）；圆点 `aria-hidden`，语义由文字承载。
- **AA 对比度**：每个 kind 的文字色对其 tint 叠加容器背景（明 `#fff` / 暗 `#1c1c1c`）的 WCAG 对比度 ≥ 4.5:1，单元测试逐 kind 校验明暗两态。
- 尺寸：默认 `small`，`size` 透传 `tiny/small/medium/large`（`tiny` 18px/12px/7px 用于通知等紧凑元信息）；`color/bordered/type` 裸 prop **不开放**给页面。
- 描边变体仅保留给可交互筛选 tag（如 models 别名 closable chip）与代码元信息（code-viewer 语言 tag），状态/类型一律软 pill。

## 语义色板 token（冻结为兼容契约）

token 落于 `frontend/src/styles/css/status-tag.css`（`:root` 明 / `html.dark` 暗），命名为 `--status-tag-{kind}-color`（圆点+tint 基色 RGB 三元组）与 `--status-tag-{kind}-text-color`（文字 RGB 三元组），tint 透明度 `--status-tag-tint-alpha`。

自 #394 起，`.dark-mode-container--inverted`（深色侧边栏等 inverted 容器）追加与 `html.dark` 逐项一致的暗色板作用域，保证 inverted 下 AA 对比；主题面语义色收敛与门禁见 `docs/development/frontend-theme-contract.md`。

| kind | 明基色 | 明文字 | 暗基色 | 暗文字 |
|---|---|---|---|---|
| success | `#52c41a` | `#237804` | `#73d13d` | `#95de64` |
| warning | `#faad14` | `#874d00` | `#ffc53d` | `#ffd666` |
| info | `#2080f0` | `#0958d9` | `#4096ff` | `#91caff` |
| danger | `#f5222d` | `#a8071a` | `#ff4d4f` | `#ffa39e` |
| neutral | `#8c8c8c` | `#434343` | `#8c8c8c` | `#d9d9d9` |
| processing | `#13c2c2` | `#006d75` | `#36cfc9` | `#5cdbd3` |

kind 集合 `success/warning/info/neutral/danger/processing` 与 token 命名/取值自本单起冻结；变更走评审。

## 公开 API

入口：`components/common/status-tag.vue`（组件）、`components/common/status-tag.ts`（类型/纯函数/映射）、`hooks/common/status-tag.ts`（hook + 列渲染工厂）。

```ts
import StatusTag from '@/components/common/status-tag.vue';
import { statusKindOf, renderStatusTag, useStatusTag } from '@/hooks/common/status-tag';
import type { StatusKind, StatusDomain } from '@/hooks/common/status-tag';

// 组件 props（不暴露 color/bordered/type）
type StatusTagProps = {
  kind: 'success' | 'warning' | 'info' | 'neutral' | 'danger' | 'processing';
  label?: string;        // 与 i18nKey 二选一，label 优先；支持默认插槽覆盖
  i18nKey?: string;      // 翻译 key（经 $t 解析）
  dot?: boolean;         // 默认 true
  size?: 'tiny' | 'small' | 'medium' | 'large';  // 默认 small
  icon?: string;         // 可选 Iconify 图标
};

// 列渲染工厂：按行解析 kind 与 label
const render = renderStatusTag(
  row => statusKindOf('activation', row.status),
  row => $t(`page.account.${row.status}`)
);

// 绑定业务域
const { kindOf, renderTag } = useStatusTag('presence');
```

- `statusKindOf(domain, value)`：业务域映射纯函数，未知值回退 `neutral`。
- `renderStatusTag(kindOf, labelOf, { size?, dot? })`：返回 `(row) => VNode`，供列定义复用。
- `useStatusTag(domain)`：返回 `{ kindOf(value), renderTag(value, label) }`。
- `CodeTag`（CodeSet 适配器）内部经 `codeSetItemKind` 解析 kind 后渲染 StatusTag：后端 semantic 映射 `success/warning/danger/info`，`default/muted → neutral`；进行态值（running/processing/retrying/building/indexing/ingesting/observing/streaming）一律 `processing`。保留 deprecated 半透明与加载 spin。

## 语义映射表（基线）

| 业务值 | kind |
|---|---|
| 已启用 / 已发布 / 在线 / 健康 / 成功 / 已配置 | success |
| 待审核 / 待处理 / 排队 / 警告 / 版本落后 / 草稿 / 中风险 | warning |
| 内置 / 来源租户 / 低风险 / 新鲜引用 / 正常优先级 | info |
| 运行中 / 处理中 / 重试中 / 构建中 / 观察中 / 流式 | processing |
| 自定义 / 已停止 / 停用 / 离线 / 归档 / 已取消 / 已撤销 / 中性枚举 | neutral |
| 失败 / 不可用 / 高风险 / 严重风险 / 错误 / 死信 | danger |

域映射详见 `STATUS_KIND_MAP`（activation/agentStatus/presence/health/credential/protocolVersion/runnerToken/run/delivery/logLevel/auditResult/risk/sideEffect/priority/source/visibility/memoryStatus/experienceKind/confidence/indexState/citation/metadataSource/workflowRound/runSource/versionStatus）。

## 已定默认（按 Issue 推荐采纳）

- 停用/离线/已停止 → `neutral`（非错误态）。
- 内置 → `info`（突出来源）。
- 进行态单列 `processing` kind。
- 圆点默认开、尺寸默认 `small`。
- 代码元信息例外：`code-viewer.vue` 语言 tag 保留白名单（非业务状态/类型）；`code-tag.vue` 实为通用 CodeSet 适配器，已改经 StatusTag 渲染（单一视觉入口），不再列入裸 NTag 例外。

## 迁移范围与例外白名单

清单内列表状态/类型列与非列表状态/类型/风险处均已迁移至 StatusTag/renderStatusTag/CodeTag。保留的合法非状态 NTag（门禁白名单，新增需评审）：

- `components/common/code-viewer.vue`：代码语言元信息 tag。
- `views/ai/models/index.vue`：别名 closable chip（可交互）。
- `views/notification/list/index.vue`：未读计数 badge。
- `views/operations/notification-deliveries/index.vue`：错误消息正文块（非标签）。
- `views/system/profile/index.vue`：角色名实体 chip。

## 门禁

`frontend/scripts/check-status-tag.mjs` 扫描 `src/` 与 `examples/` 中的 Vue 与 JS/TS（含 JSX/TSX），禁止白名单外的裸 `NTag`（状态/类型必须经 StatusTag）。白名单按路径和用途豁免，新增条目须评审。该检查已接入[后台视觉与扩展契约](./frontend-visual-contract.md)门禁。

## 测试

```bash
cd frontend && pnpm test:status-tag
```

覆盖：kind→class、圆点+文字双通道、dot=false、size 透传、i18n label、插槽覆盖、不暴露 color/bordered/type、基线映射与未知回退、CodeSet semantic/processing 映射、列工厂/useStatusTag、明暗逐 kind AA 对比度、kind 集合冻结；门禁脚本单测（违例红/合规绿/白名单豁免）。
