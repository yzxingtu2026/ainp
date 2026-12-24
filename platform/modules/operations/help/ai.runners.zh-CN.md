---
menu_id: ai.runners
version: 1.5.0
locale: zh-CN
use_cases:
  - 查看节点在线状态
  - 吊销节点凭据
  - 在沙箱中发现并调用平台动作
  - 工作流脚本输入输出
permission_refs:
  - operations.runner_list
---
# AI运行器

## 查看节点在线状态
核对节点名称、最后心跳、容量和协议版本。超过心跳期限的节点会显示离线，收到新心跳后恢复在线。

## 吊销节点凭据
有配置权限的管理员可在「凭据」中吊销密钥。吊销立即使关联节点离线。强制下线会停用指定节点，重新接入须使用新凭据。

## 查看执行器详情与任务记录
点击节点名称或「详情」，在「概览」核对配置、心跳和历史统计，点击「刷新」更新。具备作业记录权限时还可查看最近十条任务，或在「任务记录」中按状态筛选、翻页。展开任务核对脚本、原始命令与输出，原文可能含敏感信息。助手任务可点「查看会话」。超时或断线的命令不会自动重试，执行结果不确定时先核对节点实际状态。

## 在沙箱中发现并调用平台动作

仅在已领取的作业进程中使用以下示例。先查看当前可调动作，再按返回的 `id` 和 `input_schema` 组装 JSON。示例的第二条请求仅适用于目录含 `workflow.list` 的情况。关闭命令跟踪，令牌通过标准输入传给 curl，避免出现在参数或日志中。

```sh
set +x
run_api() {
  printf 'Authorization: Bearer %s\n' "$AINP_TOKEN" |
    curl -sS --max-time 10 --header @- "$@"
}
run_api "${AINP_API_BASE_URL}actions?page=1&page_size=20"
run_api -H 'Content-Type: application/json' -d '{"page":1,"page_size":20}' \
  "${AINP_API_BASE_URL}actions/workflow.list"
```

`AINP_API_BASE_URL` 以 `/api/run/v1/` 结尾。GET 目录按动作 ID 升序排列，`data.items` 含标题、描述、权限码、风险、副作用和输入结构。页码从 1 开始，每页默认 20 项、最多 100 项。当 `page × page_size < total` 时递增页码。POST 动作自身的分页字段以其输入结构为准。

每次检查信封中的 `code`、`message_key` 和 `data`。排查时可提供 `request_id`。

| HTTP | code | 处理方式 |
| --- | --- | --- |
| 200 | 0 | 读取 data |
| 200 或 400 | 10001 | 按输入结构修正字段 |
| 401 | 10002 | 凭据无效、租约过期或作业已结束，停止调用 |
| 403 | 10003 | 无权调用或授权版本已变更，核对触发者权限，勿借用他人凭据 |

手动运行使用触发者权限，无人值守运行由工作流所有者触发。目录覆盖触发者当前有权使用的全部读写动作（含写入、变更与高风险动作），调用不再逐次确认，令牌即授权；仅排除必须真人交互的动作。写操作创建的附件、知识库等资源归属触发者账户，与会话互通互用。写操作会真实生效，执行前按业务需要自行核对。作业结束、租约失效或超过 deadline 即停止调用，超时或断线后先核对执行结果。令牌随作业结束作废，勿写入日志、文件、对话或工具输出，勿向其他地址发送。禁止开启 shell 跟踪或 curl 详细日志。

## 工作流脚本输入输出

Python 用 from ainp_io import arguments, input, emit，Node 用 const { arguments: args, input, emit } = require('ainp_io')。arguments 和 input 均为 AINP_INPUT_JSON 解析的入参对象。arguments 支持 ${$input/a}、${$nodes/id/b} 和文本插值，同名 mapping 优先。emit(obj) 向 stdout 写一次 JSON，回执上限 8 KiB。可选 output_schema 声明对象结构，校验失败则节点失败，下游直接取 $nodes/id/字段。
