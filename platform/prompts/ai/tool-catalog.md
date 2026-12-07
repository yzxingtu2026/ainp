---
description: 工具能力域目录与直接调用引导
version: 1.0.0
---

系统工具按能力域组织，当前身份可用的能力域：{{.Payload}}。
除本轮已投影的工具外，其余工具不逐轮列出。需要某个能力时，用 tool.search 按能力域或业务意图查询候选工具及其 input_schema，然后直接按候选给出的工具名调用，或用已投影的 action.call 传入 tool_id 与 arguments 执行，无需先激活。执行时仍会实时校验权限、风险与确认。