# 后台视觉与扩展契约

下游 Vue 管理后台在编译期注册页面。后端决定用户可以看到的菜单和按钮，页面复用框架的列工厂、状态标签和主题。示例代码见 [配送列表](../../frontend/examples/downstream-admin/src/delivery-list.vue)，组合过程见 [模拟下游扩展](../../frontend/tests/visual-contract.test.ts)。

## 从菜单注册到侧栏

在业务模块先注册 Action，再通过 `RegisterMenu` 声明目录、页面和按钮。下例假定列表与详情的权限码和 Action ID 相同。实际注册时逐项检查返回错误，补齐翻译和页面帮助，详见 [Action 与菜单](./action-metadata.md)。

```go
entries := []menu.Menu{
    {ID: "example.root", Type: menu.TypeDirectory, Module: "example.orders",
        Title: "履约", Icon: "mdi:truck-outline", Order: 800},
    {ID: "example.deliveries", ParentID: "example.root", Type: menu.TypeMenu,
        Module: "example.orders", Title: "配送", Order: 10,
        Path: "/example/deliveries", Component: "view.example_deliveries",
        Permission: "example.delivery_list", BindAction: "example.delivery_list"},
    {ID: "example.delivery_detail_btn", ParentID: "example.deliveries", Type: menu.TypeButton,
        Module: "example.orders", Title: "详情", HideInMenu: true,
        Permission: "example.delivery_detail", BindAction: "example.delivery_detail"},
}
for _, entry := range entries {
    if err := application.RegisterMenu(entry); err != nil {
        return err
    }
}
```

`ParentID` 决定层级，同级依次按 `Zone` 的 rank、`Order`、ID 排序。子节点省略分区时沿父链继承，顶级省略时默认 `business`。后端拒绝非法分区。标题来自返回的本地化菜单，空目录随权限过滤隐藏。

| Zone | rank | 位置与行为 |
| --- | ---: | --- |
| `overview` | 0 | 框架首页钉顶 |
| `business` | 1 | 下游业务组置于内置三组之前，即使示例的 Order 为 800 |
| `platform` | 2 | AI 中心、运维、系统三组相对业务组钉底，内部顺序由注册值决定 |
| `demo` | 3 | 演示位于末尾，默认折叠 |

默认 vertical 侧栏把有可见子项的顶级目录映射成常展开分组。禁止前端按组名、ID 或路径重建目录、维护局部权重表、指定业务 zone 或用超大 Order 模拟钉底。AI 工作台使用框架保留的 `global_ai_launcher` 钉底槽，在滚动区外，仍由授权控制。下游不得覆盖、移除或注入同名入口。

## 布局模式与子菜单样式

布局模式收敛为两个：`vertical`（左侧单列分组树，呈现锁定）与 `top-hybrid-header-first`（顶层标签分割：顶栏为图标+文字标签，侧栏承载当前标签的子菜单）。旧模式 `vertical-mix`、`vertical-hybrid-header-first`、`horizontal`、`top-hybrid-sidebar-first` 已删除，持久化旧值经 `normalizeThemeSettings` 回落 `vertical`；门禁禁止在前端源码复活这些模式字面量。

子菜单样式开关按模式独立存储于 `layout.submenu`：`showIcons`（子菜单项图标，两模式默认关）、`showGroupIcons`（分组标题图标，独立开关，vertical 默认开、标签分割默认关）、`collapsibleGroups`（分组可折叠，默认关；开启后分组为可折叠目录、默认仅展开选中路径）与 `twoColumn`（vertical 默认开、标签分割默认关，叶子项两列紧凑、分组标题与可折叠目录跨两列）。顶级标签/条目与侧栏收起态始终保留图标；收起态回落单列图标树。标签分割侧栏固定宽度 232、不可折叠；无子菜单的顶级项隐藏侧栏并直接导航。下游不得新增布局模式或绕过开关手写子菜单呈现。

生产组合不启用后端 `host.WithDemo`，前端从 `modules`、页面导入和构建模块清单中排除 `demo`。仅在展示组合显式启用。不要靠隐藏菜单或调整排序排除演示代码。见[下游装配](./frontend-downstream-composition.md)。

## 接入列表与行操作

在 `defineAdminApp` 的 `pages` 中追加 `{ id: 'example_deliveries', owner: 'example.orders', component: DeliveriesPage }`。页面 key 对应菜单里的 `view.example_deliveries`。业务页负责从授权接口获取行数据和本地化标签，再交给配送列表。模拟测试直接挂载列表并传入这些参数，无需注册生产菜单。

```ts
import { useTableActions } from '@/hooks/common/table-actions';
import { renderStatusTag, statusKindOf } from '@/hooks/common/status-tag';

const actions = useTableActions<Delivery>([{
  key: 'detail', i18nKey: 'common.detail', kind: 'primary',
  permission: 'example.delivery_detail',
  onClick: row => emit('detail', row.reference)
}]);

const columns = computed<DataTableColumns<Delivery>>(() => [
  {
    key: 'status', title: props.statusTitle,
    render: renderStatusTag<Delivery>(
      row => statusKindOf('delivery', row.status),
      row => row.statusLabel
    )
  },
  ...(actions.isEmpty.value ? [] : [actions.column])
]);
```

- 列表操作统一由 `useTableActions` 建列，`TableActions` 渲染。禁止手写 `key: 'action'/'actions'` 的 render，或改成其他 key 后在右侧固定列拼装 `NButton`。工具栏按钮与普通固定数据列可保留。
- 动作按权限和行级 `visible` 过滤。文字链接间有细分隔线，默认最多 3 项，超过时保留前 2 项，其余收进 ⋯。`danger` 使用红字，行内和下拉都经 Popconfirm 确认，取消不执行。默认无权限时隐藏整列。
- **兼容性冻结**覆盖 [TableAction 动作模型、选项和返回值](./frontend-table-actions.md)。保留 `column/render/isEmpty`，列形状为 `DataTableBaseColumn<R> & { key: 'actions' }`，默认右固定、左对齐、宽 180，标题跟随语言。变更须评审并复测下游，仅允许向后兼容的可选扩展。禁止改名、删字段或改变既有语义。

## 状态与主题

状态、类型、枚举、健康和风险使用 `StatusTag` 或 `renderStatusTag`，CodeSet 经 `CodeTag` 适配。使用 `statusKindOf(domain, value)` 选择语义，未知值回落 `neutral`。软底、前置实心圆点、同色系文字、无边框圆角 pill 统一由组件绘制，明暗两态保留文字和 AA 对比度。

| kind | 典型语义 |
| --- | --- |
| `success` | 启用、健康、在线、已送达 |
| `warning` | 待处理、排队、中风险 |
| `info` | 内置、低风险 |
| `processing` | 运行中、重试中 |
| `neutral` | 停用、离线、自定义、未知 |
| `danger` | 失败、不可用、高风险 |

禁止裸 `NTag` 表达业务语义，交互筛选与代码语言等非状态用途依[标签白名单](./frontend-status-tag.md)逐处评审。仅 `primary` 可自由取色，可用 `brand.themeColor` 或整套受控品牌预设包。禁止单独改写 success、warning、error、info、`otherColor` 及冻结的 CSS token，禁止提供语义色取色器。info 仅可切换是否跟随主色。圆角 6、vertical 宽度 232/64 由[主题契约](./frontend-theme-contract.md)锁定。

## 门禁与升级

在 `frontend/` 执行 `pnpm test:visual-contract`。PR 的 frontend CI 同步运行脚本正反例、源码检查、组件与模拟下游测试。只检查源码可运行 `node scripts/check-visual-contract.mjs`，也可传入另一份前端根目录。扫描 `src/` 和 `examples/` 内的 Vue、JS/TS、JSX/TSX，主题检查额外覆盖 CSS、SCSS、Sass 和 Less。排除测试、类型声明、依赖和构建产物。

检查按文件报告违规。列工厂、首页 overview、框架分区表和 demo 折叠规则只获对应规则的例外。新增豁免需写明具体路径、用途及正反例并经评审。静态检查识别常见声明和调用形式，无法判定任意跨文件包装或运行时拼装，评审仍需核对权限、视觉和实际菜单。升级时先将旧页面迁到上述入口，再启用门禁。本次只增加开发期检查和示例，无数据库或持久化迁移。回退该变更可恢复原 CI 和独立检查，不改变已有组件或用户设置。
