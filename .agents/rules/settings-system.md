# 统一设置系统

- 分类/设置组/字段 Schema 与默认值由代码注册；数据库只存 tenant/user scope 覆盖值与 revision。
- 租户隔离 fail-closed；禁止信任 Body/Query `tenant_id`；禁止用可空 tenant 混装平台设置。
- **管理端读写**必须走 `system.SettingService`（Action：`system.setting_list|get|update|reset`）；禁止业务/Handler 直接写 `tenant_setting_values` 或绕过校验与审计。
- **业务只读**经 `setting.Provider.Get` 或模块类型化封装（如 `SettingService.Preferences(ctx)`）；禁止散落字符串 key + 手工 JSON；业务侧不自行 Save，写操作统一走管理 Action。
- 用户可见设置用统一动态表单；禁止后端下发组件路径/脚本。
- `richtext` 存储纯 Markdown，沿用字符串长度校验并由公共 `MarkdownEditor` 渲染；图片/文件必须走附件体系，禁止 base64 写入设置值。
- user scope 只允许 authenticated self Action；tenant/user 只能来自 AuthContext，管理员也不得代读代改私人偏好。
- `profile.runtime_preferences` 经类型化 `UserSettingService.Preferences` 读取；IANA 时区服务端校验，审计只记 key/revision，不记值。
- `general.runtime_defaults` 只承载租户 timezone/locale 回退；可信 Runtime Context 必须按 user → tenant → system 解析来源。
- `multi_select` 自定义值必须由字段显式开启 `allow_custom_values`，并优先配置 `custom_value_pattern`；禁止全局放开任意选项。
- `remote_select` 必须声明同源 `/api/v1/...` endpoint、固定参数与 label/value 映射；选项接口自行执行 Action 权限和租户隔离，禁止前端按 Setting key 写业务分支。
- 字段关联显隐只用声明式 `visible_when`（同组兄弟字段 + `eq`/`in`）；禁止表达式/脚本；隐藏字段跳过必填校验且保留值。
- `secret` 仅允许 tenant scope、空默认值和普通字段显隐依赖；其他字段禁止依赖 Secret。密文经公共 Credential Cipher + 完整 AAD 写 `value_json`，Provider 仅向受信后端解密。
- 含 Secret 的 Definition 只能由复用 update 权限且 `AIExcludeSensitiveCredential` 的 `system.setting_secret_update` 原子修改；普通 Update fail-closed。API 只返回 `secret_configured`，不得返回明文、密文或掩码。
- 管理端 Secret 不回填、不持久化，留空保留、非空替换、可选值二次确认清除，保存后立即清空；审计/日志/Change Hook 禁止记录值或长度。
- 平台根密钥由 `CREDENTIAL_ENCRYPTION_KEY` 注入并由部署 Secret Manager 备份；旧 AI key 仅兼容一个弃用周期，禁止把根密钥放入 Setting，禁止无轮换方案直接替换。
- 启动配置（DSN/JWT/端口）不得纳入设置系统；Setting 不承载状态/业务字典。
- `ai.memory_policy` 只由 Settings Action 管理；Agent 模块经类型化 Provider 读取并在发布时冻结，禁止直接读写设置表或散落 JSON。
- `ai.agent_runtime_budget` 只由 Settings Action 管理；Agent 模块经类型化 Provider 读取并在 Run 创建时冻结，读取/类型/范围异常 fail-closed，客户端不得覆盖。
- 设置提交后的模块派生刷新必须订阅 `setting.ChangeRegistry`；Hook 只接收 tenant/user/key/operation，失败不得伪装设置已回滚，模块需提供状态与恢复入口。
- `workflow.execution_policy` 由租户系统设置维护。工作流写入、删除调用前经类型化读取检查已提交值；删除必须同时开启写入与删除开关。
- `general.brand` 仅保存名称与 Logo attachment ID；Logo 必须绑定当前 tenant 的 `system.tenant_brand` / `logo`，禁止保存 Object Key、永久 URL 或图片数据。
- 变更同步 `docs/development/settings-system.md` 并 `agent-rules sync`。

详规：`docs/development/settings-system.md`
