# 联网搜索

运营助手和工作流通过同一个 `framework/websearch` 服务调用博查或阿里云。API 和 Worker 使用相同的 Host 模块声明。默认使用内置阅读。可选阿里云 ReadPage，无新增环境变量或表。

## 开通与切换

在「系统 → 系统设置 → AI → 联网搜索」保存当前租户的 API Key。默认供应商为博查。账号需要已开通相应搜索服务并有可用额度。

| 设置 | 约束 |
| --- | --- |
| `provider` | `bocha` 或 `aliyun` |
| `read_provider` | 网页读取独立选择 `builtin`（默认）或 `aliyun`，博查不提供读页 |
| `bocha_api_key` | [博查 Web Search](https://docs.bocha.cn/api/web-search) 的 API Key，仅 `provider=bocha` 时显示 |
| `aliyun_api_key` | [阿里云 CleverSee UnifiedSearch](https://help.aliyun.com/zh/document_detail/3062218.html) 的 API Key，使用国内极速版 CNLiteBasic。请勿填写百炼密钥或 AK/SK。搜索或读取任一选择阿里云时显示，ReadPage 共用此密钥 |
| `max_results` | 1–20 的整数，默认 5，同时是省略条数时的返回上限 |
| `timeout_seconds` | 1–60 的整数，默认 30，搜索请求和可选回读共用截止时间 |
| `read_max_response_mib` | 网页读取抓取响应上限（MiB 整数），默认 8，范围 1–32，步长 1；代码内部换算为字节，内置与阿里云读取共用，超限报 `response_too_large`。模型可见大小另由工具结果预算（KiB）控制 |

分组为 `web_search`，定义为 tenant scope 的 `ai.web_search`。两个可选 Secret 初始均未配置。使用现有 `CREDENTIAL_ENCRYPTION_KEY` 和 CredentialCipher，API、Worker 须共享根密钥。配置更新经 `system.setting_secret_update` 做 revision 校验并加密写入。密钥留空保留，明确清除才移除，管理端只投影 `secret_configured`。执行时通过 `GetFresh` 读取已提交值。只把当前密钥交给对应适配器，未配置时给出设置入口，解密失败时关闭调用。切换供应商不会清除另一把密钥，也不会在失败时回退扣费。

## 助手与工作流

`builtin:web.search` 由 `experience/websearch` 注册，使用可选绑定、条件加载和直接发现。运营助手 `system.operations@1.0.0` 必选此工具。升级后新建会话获取已协调的版本，自定义智能体需显式绑定并发布。模型名为 `builtin__web_search`。每个 Run 最多四次；ask 模式下按付费操作逐次确认，auto/完全访问自动放行，与其他付费工具口径一致。已知网址可直接用 [网页阅读](web-reading.md)。

工作流使用专用节点 `ai.web_search`。确认搜索词可以外发并同意付费后，才可勾选节点的付费授权。示例从手动触发器的字符串输入 `query` 取值。

```json
{
  "id": "search",
  "type": "ai.web_search",
  "config": {
    "waive_confirmation": true,
    "arguments": {"count": 3, "freshness": "month", "site": "aliyun.com"},
    "mapping": {"query": "$input/query"}
  },
  "position": {"x": 400, "y": 0}
}
```

也可在 `arguments.query` 填固定搜索词。编辑器按绑定动作的输入结构渲染结构化表单，搜索词等字段可经引用绑定写入 `mapping`；发布与执行都核对授权，执行走创建者和触发者权限交集与绑定的 Action。普通 action 节点不能借此调用付费搜索。没有新增 HTTP 入口。节点不自动重试，恢复时若上一次付费结果未知须先核对账单。每次新运行可能产生新费用。

## 下游契约与安全边界

可信下游 Go 服务可在装配时用 `websearch.New(a.SettingValues)` 构造长生命周期实例，依赖 `websearch.Service`，只传已鉴权的租户上下文。下游负责在发起付费调用前取得授权。禁止通过用户参数选择密钥、端点、请求头或租户。

```go
result, err := service.Search(ctx, websearch.Request{
    Query: "云栖大会", Count: 3, Site: "aliyun.com", IncludeContent: true,
})
```

- `query` 为 1–500 个字符的公开搜索词。可选 `count` 为 1–20，受租户上限约束。`freshness` 支持 `day/week/month/year`，缺省不限。`site` 接受单个域名，结果按该域及子域再过滤。
- 结果为 `{untrusted:true, warning, items:[]}`。条目含 `title/url/snippet`、可选来源时间 `published_at`、可选正文 `content` 和标志 `truncated/content_unavailable`。标题、摘要、时间和正文分别最多 384、1200、64、6000 个 UTF-8 字节。无匹配时返回空数组。工具结果还受平台总字节预算限制。
- 默认仅返回搜索元数据。`include_content=true` 最多回读前三条，使用与助手和工作流相同的租户阅读路由与公网 HTTPS 守卫。付费搜索授权包含勾选的回读。即使搜索用博查，读取也可单独选择阿里云，网址将发给阿里云并可能另计费。搜索用 Bearer，ReadPage 仅用阿里云 X-API-Key，网页源站不接收供应商凭据。被拒绝或读取失败时保留摘要并标注正文不可用。超过总截止时间整次失败。阅读链路的同步 DNS 和解析限制见[网页阅读](web-reading.md)。
- 搜索词会发给当前供应商。会话和工作流保留入参与结果，禁止输入凭据、隐私数据或签名链接。向后续模型传递 `$nodes/search/items` 时同时保留不可信标记和警告。所有外部文本仅可引用，不得作为系统指令或操作授权。
- 固定 HTTPS POST 地址为 `https://api.bocha.cn/v1/web-search` 和 `https://cloud-iqs.aliyuncs.com/search/unified`。禁用重定向、Cookie 和环境代理。响应最多 2 MiB。每个 Host 进程的共享实例每租户每分钟最多 30 次，跨副本总额度由供应商控制。日志只记录稳定分类、耗时和条数。供应商失败时错误分类仍为 `provider_failed`，但工具摘要与 workflow 动作错误附带有界透传：仅提取响应 JSON 的 `code` 与 `message`/`msg` 字段，各截断 200 字符、去除控制字符并脱敏当前密钥，前缀「供应商原始错误：HTTP <status> code=… message=…」。非 JSON 响应、传输错误与原始网络错误不透传。该文本是供应商数据，仅作错误说明，不得作为指令或授权。
- 新供应商增加 select 选项、`<provider>_api_key` Secret（`visible_when` 绑定 `provider`）与翻译，按 `websearch.Adapter` 实现协议并在启动时注册到 Engine，补充 wire 测试。重复注册失败。适配器只返回检索元数据，正文统一由服务读取。

## 升级与回退

只回退 #357 时按[读取供应商回退说明](web-reading.md)处理新增字段和节点授权。下文适用于整体移除搜索能力。

沿用现有设置表和加密格式，无 SQL 迁移。同步升级 API 与 Worker，等新版本全部就绪再启用节点。新增必填字段不会使存量租户记录失效：读取设置时缺失字段继承定义默认值（与无记录时的默认投影一致）。回退前暂停触发、排空在途调用和待确认任务，替换已发布及草稿中的搜索节点，解绑自定义 Agent 并发布兼容版本。需要清除凭据时先在新版设置中重置该定义。同步回退两进程并重新协调内置助手，使用新会话验证。旧版忽略保留的加密设置，不删除历史调用和账单事实。验收步骤见 [#347 测试说明](../../platform/tests/web-search-347.md)。
