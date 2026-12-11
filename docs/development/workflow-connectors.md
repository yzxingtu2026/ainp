# 工作流连接器

商户可在工作流列表的「连接器」页签登记服务。MCP 填 Streamable HTTP 服务地址。OpenAPI 填实际调用的 base URL，再选择 spec URL 或上传 JSON/YAML。连接器编码在同一租户内唯一，编辑时沿用原编码。服务地址使用 HTTP 或 HTTPS，认证信息通过已有的工作流凭据名称配置。凭据创建、服务源绑定与加密契约见[工作流 HTTP 节点](workflow.md)。

| Action | 输入和结果 |
| --- | --- |
| `workflow.connector_save` | 登记或替换配置，首次省略 revision，编辑带上列表修订号。成功时原子替换能力快照。可以禁用已离线的连接器。 |
| `workflow.connector_list` | 返回当前租户的分页列表、启用状态、修订号和快照版本。 |
| `workflow.capability_preview` | 按 code 读取最近成功的快照。每项包含能力名、说明、带中文字段标题的 input_schema、风险、副作用与能力签名。 |
| `workflow.connector_refresh` | 按 code、revision 重新发现 MCP 工具或从 URL 导入文档。上传模式复核已导入的能力。更新上传文档时使用保存接口提交新文件。 |

## 协议与认证

MCP 客户端用官方 Go SDK 建立短会话，协商 initialize，分页读取 tools/list。执行节点时重新初始化并发送一次 tools/call，最后关闭会话。外部服务声明的只读提示不能免除确认。连接超时、目标不可达和协议错误各有独立中文摘要。协议端点的请求保持在配置的服务源，复用工作流 HTTP 的 DNS、实际对端 IP 检查和凭据注入。

OpenAPI 支持 3.0 和 3.1 的 JSON/YAML 文档，最多 1 MiB。发现器读取有 operationId 的 GET、HEAD、POST、PUT、PATCH、DELETE。支持 path、query、header 标量参数、JSON requestBody，以及有界的文档内组件引用。HTTP 方法、路径和参数位置取自版本化快照，调用地址取自租户配置的 base URL。标量参数用原名传递，JSON 请求体用 `body`。各能力的输入在发送前按 Schema 校验。

每个已认证操作使用一个 bearer 或 apiKey（header/query）凭据。注册时核对操作所需的模式与键名，执行时重新解析当前租户的凭据并核对服务源。显式公开的操作按匿名方式调用。文档 URL 与凭据同源时使用该凭据下载，异源文档按匿名方式读取。多个认证组合、OAuth、无法映射的参数位置或请求体格式不进入目录。导入结果只保存执行所需的操作和参数定义，上传原文、示例值及默认值均不保存。单个快照上限为 256 项、1 MiB。

## 画布与运行

在编辑器左侧选择连接器进行预览，再点击或拖入其中一项能力。配置抽屉支持参数字面量和上游字段映射。图中的引用可按下列形式导出，服务地址与凭据由目标租户配置。

```json
{
  "type": "connector.call",
  "config": {
    "connector_code": "merchant",
    "capability": "lookup",
    "fingerprint": "<预览返回的能力签名>",
    "mapping": {"code": "$input/order"},
    "waive_confirmation": true
  }
}
```

所有节点的副作用为 external，发布时必须显式勾选允许工作流执行外部调用。发布、手动运行入队、worker 开始执行图以及实际调用前都检查启用状态与能力签名。刷新失败保留前一快照；增添其他能力不会使既有引用失效。移除能力、改变输入契约或操作绑定、禁用连接器会阻止旧节点执行，并提示重新预览和发布。上传同一图到另一租户时，需要该租户具有相同编码及兼容的能力。

MCP 输出为 `{"content": [...]}`，HTTP 输出沿用 `{status_code, headers, body, duration_ms}`。节点输入快照仅记录连接器编码和能力名，输出经脱敏后写入节点和运行记录。Worker 恢复到结果未知的外部调用时终止该运行，由操作者核对外部结果。

在 `platform` 下运行 `go test ./tests -run '^TestWorkflowHTTP$' -count=1 -v` 可验证 MCP 和 OpenAPI 的进程内协议服务、失败分类及出站地址检查。注入标准 PostgreSQL 和 Redis 测试变量后，同一命令还覆盖注册、发布、独立 worker、落库、租户隔离和失效拒绝。前端在 `frontend` 下运行 `pnpm test:workflow`。
