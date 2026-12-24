# 主题面受控契约（语义 token 锁定 + 品牌预设包 + 布局/圆角 knob）

Issue #394 引入的主题配置收敛契约：主题抽屉从"全量自由个性化"收敛为**受控个性化 + 品牌预设**。语义色 token 为框架设计系统所有（与 #393 StatusTag 色板同源），租户/下游不可单色覆盖；布局宽度与圆角对齐 #389 契约。契约门禁 `check-theme-contract.mjs` 并入 #392。

## 受控范围（已按 Issue 推荐拍板）

| 配置项 | 策略 |
|---|---|
| 主色 primary（品牌色） | **可编辑**（唯一可取色项，`NColorPicker` + 推荐算法开关保留） |
| info | 锁定；保留"跟随主色"checkbox（跟随态显示主色，非跟随态显示受控 token） |
| success / warning / error | 锁定；UI 为只读色芯片 + 锁图标 + 说明文案 |
| 主题模式 light/dark/auto、灰色/色弱、布局模式、通用（水印等）、预设页签 | 保留 |
| 深色侧边栏 sider inverted | 保留（inverted 对比度须达标，见下） |
| vertical 侧栏宽度 / 收起宽度 | **锁定 232 / 64**（#389 契约）；mix/hybrid 专属 knob 仅对应模式显示 |
| 圆角 themeRadius | **锁定 6**；预设包整套携带圆角，不开放自由步进 |

## 语义 token 单一来源

- 受控色板注册于 `frontend/src/theme/semantic.ts`：`THEME_SEMANTIC_PALETTES`（当前唯一 `default` 板：info `#2080f0`、success `#52c41a`、warning `#faad14`、error `#f5222d`），与 #393 `status-tag.css` 明色基色逐一对齐（单测校验）。kind 集合与取值冻结为兼容契约，变更走评审。
- 锁定常量：`LOCKED_THEME_RADIUS = 6`、`LOCKED_SIDER_WIDTH = 232`、`LOCKED_SIDER_COLLAPSED_WIDTH = 64`。

## Store 双保险与持久化迁移

- `useThemeStore().updateThemeColors(key, color)`：语义 key（info/success/warning/error）写入被 guard **拒绝/忽略**，仅 `primary` 生效。
- `normalizeThemeSettings(settings)`（`theme/semantic.ts`）：语义散改回落受控色板（精确匹配受控板则保留，否则回落 `default`），圆角/vertical 宽度回退锁定值；幂等。
- `initThemeSettings()`（store/shared.ts）在 defu 合并本地持久化与 override 后统一归一化——**旧持久化含语义散改/自由宽度/自由圆角时自动迁移回落**；primary、明暗、灰色/色弱等合法个性化保留。
- 预设应用走 store：`applyThemePreset(preset)`（完整预设，受控字段归一化）、`applyThemePresetPack(packId)`（品牌预设包整套应用）。UI 不得绕过 store 直写 `otherColor`。

## 品牌预设包契约

- 结构：`ThemePresetPack = { id, name, i18nkey, primary, semantic（整套）, radius? }`，注册于 `frontend/src/theme/preset/packs.ts` 的受控清单 `THEME_PRESET_PACKS`（default/ocean/forest/magenta）。**仅框架可注册**，下游扩展不得新增语义色编辑入口或散改预设。
- 整套应用：primary + 语义整套 + 可选圆角一次生效，不开放单色散改。
- 每包须通过 `validateThemePresetPack`：
  - primary 对明容器 `#ffffff` 与暗容器 `#1c1c1c` 对比度 ≥ 3:1（WCAG AA UI 组件，明暗双态可用）；
  - 语义整套必须精确匹配受控色板（AA 文字对比由 #393 StatusTag 文字 token 保证）；
  - 语义色两两可区分（colord 归一化 CIEDE2000 ≥ 0.25，即 ΔE2000 ≥ 25）；
  - radius 若携带必须等于锁定值 6。
- 校验失败的包拒绝应用（store 返回 false，UI 提示 `preset.applyFailed`）。
- 既有完整预设 JSON（default/dark/compact/azir）保留，但语义色/圆角/vertical 宽度已归一化到契约值；`naiveui` override 不得携带 `borderRadius` 类覆盖（单测校验）。

## inverted 侧边栏对比度

- `DarkModeContainer` inverted 态挂 `dark-mode-container--inverted` 类，继承文字改为浅色 `#e0e0e0`（对 inverted 背景 `rgb(0,20,40)` ≥ 4.5:1），菜单/行文字继承达标；NMenu 自身 inverted 主题负责菜单项配色。
- `status-tag.css` 新增 `.dark-mode-container--inverted` 作用域，取值与 `html.dark` 暗色板**逐项一致**（单测做漂移守卫），保证 StatusTag 在 inverted 容器内对 tint 叠加 inverted 背景 ≥ 4.5:1。
- 品牌包 primary 对 inverted 背景 ≥ 3:1（单测逐包校验）。

## 门禁（并入 #392）

`frontend/scripts/check-theme-contract.mjs` 扫描 `src/` 和 `examples/`（排除测试与类型声明），违例即红：

1. `updateThemeColors` 以语义 key 或非 `'primary'` 字面量调用（框架 store 实现自身白名单豁免）；
2. 启用态 `NColorPicker` 绑定语义色 / 遍历全部 `themeColors` key 渲染取色器（锁定 disabled 展示豁免）;
3. 在 `status-tag.css` 之外定义冻结的 `--status-tag-*` token；
4. 业务层直写 `otherColor`、语义 `themeColors` 或覆盖语义色变量。

白名单即豁免机制（`THEME_CONTRACT_ALLOWLIST`，框架内部实现），新增条目须评审。

## 下游接入指引

- 下游可改 primary（品牌色，经 `adminApplication.brand.themeColor` 或主题抽屉）与整套切换受控品牌预设包；**不得**新增语义色取色入口、直写 `otherColor`、覆盖 `--status-tag-*` token 或绕过 store guard。
- 需要新品牌预设包时向框架受控清单提 PR（须过 AA/语义区分校验），不得在下游私注册。

## 测试

```bash
cd frontend && pnpm test:theme-contract
```

覆盖：store guard 拒绝语义写入、primary 编辑 + info 跟随、持久化迁移回落（含幂等）、预设包整套应用与 AA/语义区分校验（违例红）、完整预设归一化、预设 JSON 合规、外观 UI 只读锁定（仅 primary 可编辑、语义芯片、圆角/宽度锁定、mix knob 按模式显示）、明暗/灰色/色弱保留、inverted 对比度与暗色板漂移守卫、门禁脚本违例红/合规绿/白名单豁免。
