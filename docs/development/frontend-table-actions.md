# 表格行操作统一契约（useTableActions / TableActions）

Issue #390 引入的框架共享行操作列工厂与渲染组件，是列表页"操作"列的唯一入口。全量迁移见 #391，权限门禁收口见 #392，状态标签收口见 #393（同设计系统）。

## 样式契约（owner 12-24 已确认基线）

- 主/次操作为无边框文字链接（`NButton text`；`kind: 'primary'` 用品牌色），危险操作为红字文字链接，不再使用红色实心按钮。
- 动作间细分隔线 + 8px 等间距，行内垂直居中；disabled 动作可选通过 Tooltip 提供禁用原因；明暗模式跟随 Naive UI 主题 token（分隔线 `dividerColor`、危险红 `errorColor`、focus 环 `primaryColor`）。
- 危险操作点击触发 Popconfirm 二次确认，气泡内确认按钮保留红色实心（`positiveButtonProps.type = 'error'`）；未确认不执行 `onClick`。
- 可见动作数超过 `maxVisible`（默认 3）时，展示前 `maxVisible - 1` 个文字链接 + "⋯"下拉收纳其余；下拉内危险项红字，选中后同样走 Popconfirm 确认（锚定 ⋯ 按钮）。
- 工具栏"新建/导入"等主按钮不在本契约内，保持实心 primary。
- 键盘可达：文字链接 `focus-visible` 显示主题色外环。

## 公开 API

入口：`frontend/src/hooks/common/table-actions.ts`（hook + 类型）、`frontend/src/components/common/table-actions.vue`（渲染组件）、`frontend/src/components/common/table-actions.ts`（类型与纯函数）。

```ts
import { useTableActions } from '@/hooks/common/table-actions';
import type { TableAction, TableActionConfirm, TableActionKind } from '@/hooks/common/table-actions';

type TableAction<R> = {
  key: string;
  label?: string;                  // 与 i18nKey 二选一，label 优先；都缺省回退 key
  i18nKey?: App.I18n.I18nKey;
  onClick: (row: R) => void;
  permission?: string;             // 内置 can() 语义：buttons 含该码或 '*'；不通过不渲染
  kind?: 'primary' | 'default' | 'danger';  // 默认 default；danger 自动 Popconfirm
  confirm?: TableActionConfirm;    // { title?, content?, i18nKey?, positiveText?, negativeText? }
  visible?: (row: R) => boolean;   // 行级显隐，与权限叠加后再计算溢出
  disabled?: (row: R) => boolean;
};

const { column, render, isEmpty } = useTableActions<R>(actions, {
  maxVisible: 3,        // 默认 3；可见数 > maxVisible 时前 maxVisible-1 个 + ⋯
  hideWhenEmpty: true,  // 默认 true：权限过滤后无任何动作时隐藏整列
  width: 180            // 操作列统一宽度，默认 180
});
```

- `column`：标准操作列（`key: 'actions'`、`title: $t('common.operate')`（getter，随语言切换）、`fixed: 'right'`、统一宽度/左对齐）。页面只声明动作清单，不手写 render。
- `render(row)`：单独渲染行操作（组件 `TableActions` 的函数式入口）。
- `isEmpty`：响应式布尔。`hideWhenEmpty: true` 且权限过滤后无动作时为 true，页面用条件拼接隐藏整列；行级 `visible` 不参与整列判空（逐行不同）。行内全不可见时该单元格留空。
- 确认文案默认 `$t('common.confirmDelete')` / `$t('common.delete')` / `$t('common.cancel')`，可经 `confirm` 覆盖；`confirm.title` 渲染为气泡首行加粗标题。

## 页面接入示例（试点 ai/models）

```ts
const modelActions = useTableActions<Api.AI.Deployment>([
  {
    key: 'edit',
    i18nKey: 'common.edit',
    kind: 'primary',
    permission: AI_ACTIONS.deploymentUpdate,
    onClick: openEditor
  },
  {
    key: 'bindAlias',
    i18nKey: 'aiModel.bindAlias',
    kind: 'primary',
    permission: AI_ACTIONS.aliasUpsert,
    onClick: openAlias
  },
  {
    key: 'disable',
    i18nKey: 'aiModel.disabled',
    kind: 'primary',
    permission: AI_ACTIONS.deploymentStatus,
    visible: row => row.status === 'enabled',
    onClick: toggle
  },
  {
    key: 'enable',
    i18nKey: 'aiModel.enabled',
    kind: 'primary',
    permission: AI_ACTIONS.deploymentStatus,
    visible: row => row.status !== 'enabled',
    onClick: toggle
  },
  {
    key: 'delete',
    i18nKey: 'common.delete',
    kind: 'danger',
    permission: AI_ACTIONS.deploymentDelete,
    confirm: { i18nKey: 'aiModel.deleteConfirm' },
    onClick: removeDeployment
  }
]);

const columns = computed<DataTableColumns<Api.AI.Deployment>>(() => [
  // ...业务列
  ...(modelActions.isEmpty.value ? [] : [modelActions.column])
]);
```

行级互斥动作（如 停用/启用）声明为两个动作并用 `visible(row)` 区分，不使用函数式 label。

## 全量迁移（#391）

主仓全部列表页操作列已经列工厂渲染，不再存在手写操作列 render（`frontend/tests/table-actions-migration.test.ts` 静态回归锁定，#392 门禁兜底）：

- ai/providers、ai/models、ai/knowledge（文档表）
- system/attachments、system/accounts（账号表 + 外部身份表）、system/roles、system/notification-templates
- operations/notification-deliveries、jobs、outbox、logs、audit-logs（后四页原 `key:'action'` 统一为工厂 `key:'actions'`）

迁移映射约定：

- 原 `can(...)`/`hasAuth(...)` 门禁映射为动作 `permission`；组合权限（roles 的权限分配需 roleGet + permissionCatalog + rolePermissionsUpdate）以 `permission` 承载主权限、`visible` 叠加其余权限。
- 危险动作（删除/停用/解绑/重置覆盖/取消任务/重试投递或任务）统一 `kind:'danger'` + Popconfirm；原有二次确认全部保留，原 `window.$dialog` 删除确认改为组件内 Popconfirm。非删除类确认的确认按钮文案用 `confirm.positiveText = $t('common.confirm')`。
- 启用为恢复性操作，统一 primary 文字链接、不再二次确认（与 ai/models 试点一致）；停用则一律 danger + 确认（`common.confirmDisable`，账号页沿用专属文案）。
- 供应商删除确认文案不再插值名称（`aiModel.deleteProviderConfirm` 去掉 `{name}`），因 `confirm` 为静态契约、不支持行级插值。
- 工厂返回列类型收窄为 `DataTableBaseColumn<R> & { key: 'actions' }`（值形状不变，向后兼容），以兼容 `NaiveUI.TableColumn` 的字符串 key 约束（accounts/roles 列设置与导出依赖）。

## 已定默认与待拍板

- `maxVisible` 默认 3（>3 收前 2 + ⋯），按 Issue 推荐默认执行，可按页覆盖。
- 全不可见默认隐藏整列（`hideWhenEmpty: true`），可切 `false` 留空占位。
- 特殊行内操作（开关/下拉）的 `customRender` 扩展槽待拍板，未实现；如后续批准，以新增可选字段向后兼容扩展，不回退手写。

## 兼容契约

`TableAction` 字段与 `useTableActions` 返回结构自本单起冻结为兼容契约（#392 门禁依赖）；只允许向后兼容的新增可选字段，不得改名/删除或改语义。

## 测试

```bash
cd frontend && pnpm test:table-actions
```

覆盖：权限门禁（含 '*' 与响应式）、行级 visible、danger 确认拦截（未确认不执行、取消不执行）、溢出阈值与 ⋯ 收纳、⋯ 内危险红字 + 确认、全不可见隐藏/占位、i18n label、disabled、列契约。

同一入口还运行 `tests/table-actions-migration.test.ts`：校验 12 个迁移页面均经 `useTableActions` 渲染操作列，且 `src/views` 下不再出现手写 `key: 'actions'` / `key: 'action'` 操作列。
